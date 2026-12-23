package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/auth0/auth0-cli/internal/analytics"
	"github.com/auth0/auth0-cli/internal/ansi"
	"github.com/auth0/auth0-cli/internal/buildinfo"
	"github.com/auth0/auth0-cli/internal/config"
	"github.com/auth0/auth0-cli/internal/display"
	"github.com/auth0/auth0-cli/internal/iostream"
	"github.com/auth0/auth0-cli/internal/plugins"
	"github.com/auth0/auth0-cli/internal/plugins/approvals"
	"github.com/auth0/auth0-cli/internal/plugins/devlink"
	"github.com/auth0/auth0-cli/internal/plugins/devpolicy"
	"github.com/auth0/auth0-cli/internal/plugins/registry"
	"github.com/auth0/auth0-cli/internal/plugins/store"
	"github.com/auth0/auth0-cli/internal/prompt"
)

// pluginCommandPath is the command path of the plugin group, which every plugin
// command starts with. It is built from the name of the group, never from an
// alias.
const pluginCommandPath = "auth0 plugin"

var pluginUpdateAll = Flag{
	Name:     "All",
	LongForm: "all",
	Help:     "Update every installed plugin that is not pinned.",
}

// registerPluginCmd adds the plugin command to the root when a CLI build with
// the given version has the plugin feature. A stable release carries the code
// but not the feature. Graduating the feature means removing this check.
func registerPluginCmd(rootCmd *cobra.Command, cli *cli, version string) {
	if plugins.FeatureEnabled(version) {
		rootCmd.AddCommand(pluginCmd(cli))
	}
}

func pluginCmd(cli *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "plugin",
		Aliases: []string{"plugins"},
		Short:   "(Experimental) Search, inspect and manage Auth0 CLI plugins",
		Long: "(Experimental) Search the signed Auth0 plugin registry, install, update and remove plugins, and approve what a plugin may do on a tenant." +
			"\n\nPlugin commands do not need you to be logged in." +
			"\n\n**Warning:** This command is experimental and is subject to change in future versions.",
		// The plugin commands stay out of the generated docs until the feature
		// graduates.
		Annotations: map[string]string{skipDocsAnnotation: "true"},
	}

	cmd.SetUsageTemplate(resourceUsageTemplate())
	cmd.AddCommand(searchPluginCmd(cli))
	cmd.AddCommand(listPluginCmd(cli))
	cmd.AddCommand(infoPluginCmd(cli))
	cmd.AddCommand(installPluginCmd(cli))
	cmd.AddCommand(updatePluginCmd(cli))
	cmd.AddCommand(uninstallPluginCmd(cli))
	cmd.AddCommand(approvePluginCmd(cli))
	cmd.AddCommand(pluginDevCmd(cli))

	return cmd
}

func searchPluginCmd(cli *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "search [query]",
		Args:  cobra.MaximumNArgs(1),
		Short: "Search the plugin registry",
		Long: "Search the signed plugin registry. The query is matched against the plugin ID and description, ignoring case. " +
			"Without a query, every plugin is listed.\n\n" +
			"The registry index is checked for a newer copy when it is due. When the registry cannot be reached, the last verified copy is used.",
		Example: `  auth0 plugin search
  auth0 plugin search security
  auth0 plugin search security --json
  auth0 plugin search --csv`,
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := cli.getPlugins()
			if err != nil {
				return err
			}

			index, err := loadPluginIndex(cmd.Context(), cli, svc)
			if err != nil {
				return err
			}

			installed, err := svc.store.List()
			if err != nil {
				return err
			}

			query := ""
			if len(args) == 1 {
				query = strings.ToLower(args[0])
			}

			var results []display.PluginSearchResult

			for _, plugin := range sortedPlugins(index.Plugins) {
				if !strings.Contains(strings.ToLower(plugin.ID), query) && !strings.Contains(strings.ToLower(plugin.Description), query) {
					continue
				}

				view := display.PluginSearchResult{
					ID:          plugin.ID,
					Name:        plugins.NameOf(plugin.ID),
					Version:     plugin.Latest,
					Installed:   isInstalled(installed, plugin.ID),
					Description: plugin.Description,
					Deprecated:  pluginDeprecation(index, plugin.ID, plugin.Latest),
				}

				results = append(results, view)
			}

			cli.renderer.PluginSearchList(results)

			return nil
		},
	}

	cmd.Flags().BoolVar(&cli.json, "json", false, "Output in json format.")
	cmd.Flags().BoolVar(&cli.jsonCompact, "json-compact", false, "Output in compact json format.")
	cmd.Flags().BoolVar(&cli.csv, "csv", false, "Output in csv format.")
	cmd.MarkFlagsMutuallyExclusive("json", "json-compact", "csv")

	return cmd
}

// pluginDeprecation returns the view of the deprecation of a version of a plugin,
// or nil when the version is not deprecated.
func pluginDeprecation(index *registry.Index, id, version string) *display.PluginDeprecation {
	deprecation, ok := index.Deprecation(id, version)
	if !ok {
		return nil
	}

	return &display.PluginDeprecation{Message: deprecation.Message, Replacement: deprecation.Replacement}
}

// sortedPlugins returns the plugins ordered by ID, without changing the index.
func sortedPlugins(list []registry.Plugin) []registry.Plugin {
	sorted := slices.Clone(list)
	slices.SortFunc(sorted, func(a, b registry.Plugin) int { return strings.Compare(a.ID, b.ID) })

	return sorted
}

func listPluginCmd(cli *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Args:  cobra.NoArgs,
		Short: "List installed plugins",
		Long:  "List the installed plugins with their active version, whether the version is pinned, the version kept for going back, and the space they use on disk.",
		Example: `  auth0 plugin list
  auth0 plugin list --json
  auth0 plugin list --csv`,
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := cli.getPlugins()
			if err != nil {
				return err
			}

			installed, err := svc.store.List()
			if err != nil {
				return err
			}

			sizes, err := svc.store.Sizes()
			if err != nil {
				return err
			}

			// A file of links that cannot be read lists no link, and says so.
			links, err := devLinks(svc.store.Dir)
			if err != nil && !cli.wantsJSONError() {
				cli.renderer.Warnf("No linked plugin is listed: %v", linksError(err))
			}

			results := make([]display.PluginListEntry, 0, len(installed)+len(links))
			for _, plugin := range installed {
				_, linked := links[plugin.ID]

				results = append(results, display.PluginListEntry{
					ID:        plugin.ID,
					Name:      plugins.NameOf(plugin.ID),
					Version:   plugin.Active,
					Pinned:    plugin.Pinned,
					Previous:  plugin.Previous,
					SizeBytes: sizes[plugin.ID],
					Linked:    linked,
				})
			}

			results = append(results, linkedOnlyEntries(cli, installed, links)...)

			cli.renderer.PluginList(results)

			return nil
		},
	}

	cmd.Flags().BoolVar(&cli.json, "json", false, "Output in json format.")
	cmd.Flags().BoolVar(&cli.jsonCompact, "json-compact", false, "Output in compact json format.")
	cmd.Flags().BoolVar(&cli.csv, "csv", false, "Output in csv format.")
	cmd.MarkFlagsMutuallyExclusive("json", "json-compact", "csv")

	return cmd
}

// linkedOnlyEntries returns the entries of the linked plugins that are not
// installed, in the order of their IDs, with the version of the manifest in the
// directory of the build. A link that cannot be used is listed without a version,
// and a warning says why.
func linkedOnlyEntries(cli *cli, installed []store.Installed, links map[string]devlink.Link) []display.PluginListEntry {
	var entries []display.PluginListEntry

	for _, id := range slices.Sorted(maps.Keys(links)) {
		build, err := links[id].Open(id)
		if err != nil && !cli.wantsJSONError() {
			cli.renderer.Warnf("%v", unusableLink(id, links[id], err))
		}

		if isInstalled(installed, id) {
			continue
		}

		entry := display.PluginListEntry{ID: id, Name: plugins.NameOf(id), Linked: true}
		if err == nil {
			entry.Version = build.Manifest.Version
		}

		entries = append(entries, entry)
	}

	return entries
}

func infoPluginCmd(cli *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "info [plugin]",
		Args:  cobra.MaximumNArgs(1),
		Short: "Show what a plugin is and what it asks to do",
		Long: "Show the owner, requirements, platforms, permissions and versions of a plugin, whether it is installed, and the tenants where it is approved. " +
			"It also shows the secret fields that the plugin asks to read, the fields that the registry removes from responses, and the commands of the plugin.\n\n" +
			"The exit codes of each command come from the plugin.json of the installed copy, so they are shown when the shown version is installed.\n\n" +
			"The plugin can be given as `name`, `auth0/name` or `name@version`. Without a version, the latest one is shown. " +
			"In a terminal, leaving the plugin out shows a list of the plugins in the registry to choose from.",
		Example: `  auth0 plugin info checkmate
  auth0 plugin info auth0/checkmate
  auth0 plugin info checkmate@1.0.0
  auth0 plugin info checkmate --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			var ref pluginRef

			if len(args) == 1 {
				var err error
				if ref, err = parsePluginRef(args[0]); err != nil {
					return validationError{err: err, reason: "plugin_reference"}
				}
			}

			svc, err := cli.getPlugins()
			if err != nil {
				return err
			}

			if len(args) == 0 && !svc.canPick(cmd, cli) {
				return missingPluginError("auth0 plugin info checkmate", needsSearch)
			}

			// A linked plugin is described by its manifest, which needs no registry. A
			// version that was asked for is a version of the registry.
			showLinked := func() (bool, error) {
				build, linked, err := linkedPlugin(cli, svc, ref.ID)
				if err != nil || !linked {
					return false, err
				}

				view, err := linkedPluginInfo(cli, svc, build)
				if err != nil {
					return false, err
				}

				cli.renderer.PluginInfo(*view)

				return true, nil
			}

			if len(args) == 1 && ref.Version == "" {
				if done, err := showLinked(); err != nil || done {
					return err
				}
			}

			index, err := loadPluginIndex(cmd.Context(), cli, svc)
			if err != nil {
				return err
			}

			if len(args) == 0 {
				picked, ok, err := pickInfoPlugin(cli, svc, index)
				if err != nil || !ok {
					return err
				}

				ref = picked

				// The picker offers the linked plugins too, and a linked plugin is
				// described by its manifest.
				if done, err := showLinked(); err != nil || done {
					return err
				}
			}

			view, err := buildPluginInfo(cmd, cli, svc, index, ref)
			if err != nil {
				return err
			}

			cli.renderer.PluginInfo(*view)

			return nil
		},
	}

	cmd.Flags().BoolVar(&cli.json, "json", false, "Output in json format.")
	cmd.Flags().BoolVar(&cli.jsonCompact, "json-compact", false, "Output in compact json format.")
	cmd.MarkFlagsMutuallyExclusive("json", "json-compact")

	return cmd
}

// buildPluginInfo gathers everything info shows about the plugin of the
// reference: the index, the installed copy and the approvals.
func buildPluginInfo(cmd *cobra.Command, cli *cli, svc *pluginService, index *registry.Index, ref pluginRef) (*display.PluginDetails, error) {
	plugin, ok := index.FindPlugin(ref.ID)
	if !ok {
		return nil, &store.NotAvailableError{ID: ref.ID}
	}

	// A plugin whose versions are in a separate file needs the registry, even when
	// the index came from the cache. There is nothing safe to show without them,
	// so the error says what to run once the registry can be reached.
	records, err := svc.client.Versions(cmd.Context(), plugin)
	if err != nil {
		return nil, withRegistryNextAction(err, "auth0 plugin info "+ref.String())
	}

	sortVersionRecords(records)

	shown := ref.Version
	if shown == "" {
		shown = plugin.Latest
	}

	n := slices.IndexFunc(records, func(r registry.VersionRecord) bool { return r.Version == shown })
	if n < 0 {
		available := make([]string, 0, len(records))
		for _, record := range records {
			available = append(available, record.Version)
		}

		return nil, &store.NotAvailableError{ID: ref.ID, Version: ref.Version, Latest: plugin.Latest, Available: available}
	}

	record := records[n]

	view := &display.PluginDetails{
		ID:              plugin.ID,
		Version:         record.Version,
		Description:     plugin.Description,
		Owner:           plugin.Owner,
		Homepage:        plugin.Homepage,
		Platforms:       record.Platforms,
		Permissions:     permissionCounts(record.Permissions),
		PermissionsHash: record.PermissionsHash,
		Versions:        make([]display.PluginVersion, 0, len(records)),
		ApprovedTenants: []display.PluginApproval{},
		Secrets:         append([]plugins.SecretPermission{}, record.Permissions.Secrets...),
		RemovedFields: display.PluginRemovedFields{
			Anywhere: append([]string{}, index.SecretFields.Anywhere...),
			Paths:    append([]string{}, index.SecretFields.Paths...),
		},
	}

	if record.Engines != nil {
		view.Requires = record.Engines.Auth0CLI
	}

	for _, other := range records {
		_, revoked := index.Revoked(plugin.ID, other.Version)
		view.Versions = append(view.Versions, display.PluginVersion{Version: other.Version, Latest: other.Version == plugin.Latest, Revoked: revoked})
	}

	view.Deprecated = pluginDeprecation(index, plugin.ID, record.Version)

	verified, err := addInstallState(cli, svc, view)
	if err != nil {
		return nil, err
	}

	view.Commands = pluginCommandViews(record, verified)

	return view, nil
}

// linkedPluginInfo gathers everything info shows about a linked plugin, which is
// what its manifest says, whether a copy is installed too, and the approvals.
// The manifest is the one that runs, so its commands show their exit codes. The
// fields that are removed depend on the dev policy of the run, so none are
// listed.
func linkedPluginInfo(cli *cli, svc *pluginService, build *devlink.Build) (*display.PluginDetails, error) {
	manifest := build.Manifest
	permissions := manifest.Permissions()

	// The approval of a linked build covers its dev policy, so that is the hash to
	// compare with the approvals.
	hash, _ := linkedHash(build)

	view := &display.PluginDetails{
		ID:              manifest.ID,
		Version:         manifest.Version,
		Description:     manifest.Description,
		Owner:           manifest.Owner,
		Homepage:        manifest.Homepage,
		Platforms:       manifest.Platforms,
		Permissions:     permissionCounts(permissions),
		PermissionsHash: hash,
		Versions:        []display.PluginVersion{},
		ApprovedTenants: []display.PluginApproval{},
		Linked:          true,
		Secrets:         append([]plugins.SecretPermission{}, permissions.Secrets...),
		RemovedFields:   display.PluginRemovedFields{Anywhere: []string{}, Paths: []string{}},
		Commands:        make([]display.PluginCommand, 0, len(manifest.Commands)),
	}

	if manifest.Engines != nil {
		view.Requires = manifest.Engines.Auth0CLI
	}

	for _, command := range manifest.Commands {
		view.Commands = append(view.Commands, display.PluginCommand{
			Name:        command.Name,
			Interactive: command.Interactive,
			ExitCodes:   append([]plugins.ExitCode{}, command.ExitCodes...),
		})
	}

	if _, err := addInstallState(cli, svc, view); err != nil {
		return nil, err
	}

	return view, nil
}

// permissionCounts counts what a plugin asks to be allowed.
func permissionCounts(permissions plugins.Permissions) display.PluginPermissions {
	return display.PluginPermissions{
		Scopes:  len(permissions.Scopes),
		Hosts:   len(permissions.Hosts),
		Files:   len(permissions.Files),
		Env:     len(permissions.Env),
		Secrets: len(permissions.Secrets),
	}
}

// addInstallState adds to the view of a plugin whether a copy is installed, and
// the tenants where it is approved. It returns the installed copy when it passed
// verification, and nil otherwise.
func addInstallState(cli *cli, svc *pluginService, view *display.PluginDetails) (*store.Verified, error) {
	installed, err := installedPluginView(cli, svc, view.ID)
	if err != nil {
		return nil, err
	}

	view.Installed = installed.view

	approved, err := svc.approvals.List(view.ID)
	if err != nil {
		return nil, err
	}

	for _, approval := range approved {
		view.ApprovedTenants = append(view.ApprovedTenants, display.PluginApproval{
			Tenant:          approval.Tenant,
			PermissionsHash: approval.PermissionsHash,
			ApprovedAt:      approval.ApprovedAt,
		})
	}

	return installed.verified, nil
}

// installedPlugin is the installed copy of a plugin as info shows it. The view is
// nil when the plugin is not installed, and the verified copy is nil unless the
// copy passed verification.
type installedPlugin struct {
	view     *display.PluginInstalled
	verified *store.Verified
}

// pluginCommandViews lists the commands of a version. The exit codes are not in
// the registry but in the plugin.json of an installed copy, so they are only
// filled in when the verified copy is the shown version. The same goes for the
// timeout and the grace period.
func pluginCommandViews(record registry.VersionRecord, verified *store.Verified) []display.PluginCommand {
	commands := make([]display.PluginCommand, 0, len(record.Commands))

	for _, command := range record.Commands {
		view := display.PluginCommand{Name: command.Name, Interactive: command.Interactive, Unlimited: command.Unlimited, ExitCodes: []plugins.ExitCode{}}

		if verified != nil && verified.Version == record.Version && verified.Manifest != nil {
			for _, declared := range verified.Manifest.Commands {
				if declared.Name == command.Name {
					view.ExitCodes = append(view.ExitCodes, declared.ExitCodes...)
					view.GracePeriod = declared.GracePeriod

					if !declared.Unlimited() {
						view.Timeout = declared.Timeout
					}
				}
			}
		}

		commands = append(commands, view)
	}

	return commands
}

// installedPluginView describes the installed copy of a plugin, with an empty
// view when it is not installed. A copy that fails verification is reported with
// the reason and a warning, never hidden.
func installedPluginView(cli *cli, svc *pluginService, id string) (installedPlugin, error) {
	installed, err := svc.store.List()
	if err != nil {
		return installedPlugin{}, err
	}

	entry, ok := findInstalled(installed, id)
	if !ok {
		return installedPlugin{}, nil
	}

	verified, err := svc.store.Verify(id)
	if err != nil {
		if !cli.wantsJSONError() {
			cli.renderer.Warnf("The installed copy of %s failed verification: %v", id, err)
			cli.renderer.Warnf("Reinstall it with: auth0 plugin install %s", plugins.NameOf(id))
		}

		return installedPlugin{view: &display.PluginInstalled{Version: entry.Active, Error: err.Error()}}, nil
	}

	return installedPlugin{
		view:     &display.PluginInstalled{Version: verified.Version, Verified: true, PermissionsHash: verified.PermissionsHash},
		verified: &verified,
	}, nil
}

// sortVersionRecords orders versions from the highest to the lowest by semantic
// version precedence, so a prerelease comes after the release with the same
// numbers.
func sortVersionRecords(records []registry.VersionRecord) {
	slices.SortStableFunc(records, func(a, b registry.VersionRecord) int {
		if order := plugins.ComparePluginVersions(b.Version, a.Version); order != 0 {
			return order
		}

		return strings.Compare(b.Version, a.Version)
	})
}

func installPluginCmd(cli *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "install [plugin]",
		Args:  cobra.MaximumNArgs(1),
		Short: "Install a plugin",
		Long: "Install a plugin from the signed registry. The plugin can be given as `name`, `auth0/name` or `name@version`. " +
			"Installing an exact version pins the plugin, so that `auth0 plugin update --all` leaves it alone.\n\n" +
			"In a terminal, the permissions that the plugin asks for are shown first, and the plugin is approved for the tenant when you agree. " +
			"Without a terminal, with `--no-input` and in agent mode, the plugin is installed without an approval, and the command to approve it in a terminal is printed. " +
			"Only a person approves a plugin.\n\n" +
			"In a terminal, leaving the plugin out shows a list of the plugins in the registry to choose from.\n\n" +
			"Installing needs a current copy of the registry index, so it fails when the registry cannot be reached and the saved copy is out of date.",
		Example: `  auth0 plugin install checkmate
  auth0 plugin install auth0/checkmate
  auth0 plugin install checkmate@1.0.0 --tenant acme.us.auth0.com
  auth0 plugin install checkmate --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			var (
				ref pluginRef
				svc *pluginService
			)

			retry := "auth0 plugin install"

			if len(args) == 1 {
				var err error
				if ref, err = parsePluginRef(args[0]); err != nil {
					return validationError{err: err, reason: "plugin_reference"}
				}

				if err := checkPluginNameAvailable(cmd.Root(), ref.Name); err != nil {
					return err
				}

				retry += " " + args[0]
			} else {
				picked, canPick, err := canPickPlugin(cmd, cli)
				if err != nil {
					return err
				}

				if !canPick {
					return missingPluginError("auth0 plugin install checkmate", needsSearch)
				}

				svc = picked
			}

			svc, err := changePluginService(cmd, cli, svc)
			if err != nil {
				return err
			}

			index, err := freshPluginIndex(cmd.Context(), svc, "installing a plugin", retry)
			if err != nil {
				return err
			}

			if len(args) == 0 {
				picked, ok, err := pickInstallPlugin(cmd, cli, svc, index)
				if err != nil || !ok {
					return err
				}

				ref = picked
			}

			op := newPluginOperation(cmd, cli, svc, index)

			result, err := svc.store.Install(cmd.Context(), index, ref.ID, ref.Version, store.Options{Consent: op.consent(false)})
			if declinedByPerson(err) {
				cli.renderer.Infof("%s was not approved, so nothing was installed. To review the permissions again, run: auth0 plugin install %s", ref.ID, ref.Name)
				return op.declined(ref.ID)
			}

			if err != nil {
				return err
			}

			view, err := op.finish(cmd.Context(), result)
			if err != nil {
				return err
			}

			cli.trackPluginChange(analytics.PluginActionInstall, result)

			op.say(result, view, false)
			cli.renderer.PluginChange(*view)

			return nil
		},
	}

	cmd.Flags().BoolVar(&cli.json, "json", false, "Output in json format.")
	cmd.Flags().BoolVar(&cli.jsonCompact, "json-compact", false, "Output in compact json format.")
	cmd.MarkFlagsMutuallyExclusive("json", "json-compact")

	return cmd
}

func updatePluginCmd(cli *cli) *cobra.Command {
	var all bool

	cmd := &cobra.Command{
		Use:   "update [plugin]",
		Args:  cobra.MaximumNArgs(1),
		Short: "Update a plugin, or every plugin",
		Long: "Update an installed plugin to the latest version of the registry, and clear its pin. " +
			"With `--all`, every installed plugin is updated, except the ones that are pinned to a version. " +
			"The pinned ones are listed with the newer version that is available.\n\n" +
			"When the new version asks for other permissions than the installed one, you are asked to approve what changed. " +
			"Without a terminal, with `--no-input` and in agent mode, the installed version stays active, and the command says why. " +
			"The update of a named plugin fails then, and `--all` fails when some plugin could not be updated.\n\n" +
			"In a terminal, leaving the plugin out without `--all` shows a list of the installed plugins to choose from.\n\n" +
			"Updating needs a current copy of the registry index, so it fails when the registry cannot be reached and the saved copy is out of date.",
		Example: `  auth0 plugin update checkmate
  auth0 plugin update --all
  auth0 plugin update --all --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// With a name and with --all, and with neither when no picker can be shown,
			// the command says what to give.
			targetError := validationError{err: errors.New("give the name of one plugin, or use --all to update every plugin"), reason: "plugin_update_target"}

			if all && len(args) == 1 {
				return targetError
			}

			var svc *pluginService

			if !all && len(args) == 0 {
				picked, canPick, err := canPickPlugin(cmd, cli)
				if err != nil {
					return err
				}

				if !canPick {
					return targetError
				}

				svc = picked
			}

			var ref pluginRef

			if len(args) == 1 {
				var err error
				if ref, err = parsePluginName(args[0], "update"); err != nil {
					return err
				}
			}

			svc, err := changePluginService(cmd, cli, svc)
			if err != nil {
				return err
			}

			if !all && len(args) == 0 {
				picked, ok, err := pickInstalledPlugin(cli, svc, "There are no installed plugins to update.")
				if err != nil || !ok {
					return err
				}

				ref = picked
			}

			retry := "auth0 plugin update --all"
			if !all {
				retry = "auth0 plugin update " + ref.Name
			}

			index, err := freshPluginIndex(cmd.Context(), svc, "updating plugins", retry)
			if err != nil {
				return err
			}

			op := newPluginOperation(cmd, cli, svc, index)
			opts := store.Options{Consent: op.consent(true)}

			if all {
				return op.updateAll(cmd.Context(), opts)
			}

			return op.updateOne(cmd.Context(), ref, opts)
		},
	}

	pluginUpdateAll.RegisterBool(cmd, &all, false)
	cmd.Flags().BoolVar(&cli.json, "json", false, "Output in json format.")
	cmd.Flags().BoolVar(&cli.jsonCompact, "json-compact", false, "Output in compact json format.")
	cmd.MarkFlagsMutuallyExclusive("json", "json-compact")

	return cmd
}

func uninstallPluginCmd(cli *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "uninstall [plugin]",
		Aliases: []string{"remove"},
		Args:    cobra.MaximumNArgs(1),
		Short:   "Uninstall a plugin",
		Long: "Uninstall a plugin: every version of it, its entry in the lockfile and the approvals on every tenant are removed, and the space that was freed is printed.\n\n" +
			"In a terminal, leaving the plugin out shows a list of the installed plugins to choose from.\n\n" +
			"This works without the registry. To uninstall without being asked to confirm, use the `--force` flag.",
		Example: `  auth0 plugin uninstall checkmate
  auth0 plugin remove checkmate
  auth0 plugin uninstall checkmate --force`,
		RunE: func(cmd *cobra.Command, args []string) error {
			var ref pluginRef

			if len(args) == 1 {
				var err error
				if ref, err = parsePluginName(args[0], "uninstall"); err != nil {
					return err
				}
			}

			// Uninstalling must work on a machine where plugins are turned off, where
			// the registry cannot be reached and where the approval pins are wrong.
			svc, err := cli.getPlugins()
			if err != nil {
				return err
			}

			if len(args) == 0 {
				if !svc.canPick(cmd, cli) {
					return missingPluginError("auth0 plugin uninstall checkmate", needsList)
				}

				picked, ok, err := pickInstalledPlugin(cli, svc, "There are no installed plugins to uninstall.")
				if err != nil || !ok {
					return err
				}

				ref = picked
			}

			installed, err := requireInstalled(svc.store, ref)
			if err != nil {
				return err
			}

			// The version that is active now is the one that goes away, so it is read
			// before the plugin is removed.
			removed := installed.Active

			if !cli.force && cli.agentMode {
				return errDestructiveNoConfirm
			}

			if !cli.force && svc.canPrompt(cmd) {
				if !svc.confirm(fmt.Sprintf("Are you sure you want to uninstall %s? This removes every version and its approvals.", ref.ID)) {
					cli.renderer.Infof("%s was not uninstalled.", ref.ID)
					return nil
				}
			}

			freed, err := svc.store.Remove(cmd.Context(), ref.ID)
			if err != nil {
				return err
			}

			cli.trackPlugin(analytics.PluginActionUninstall, ref.ID, analytics.PluginEvent{Version: removed})

			cli.renderer.PluginUninstalled(ref.ID, freed)

			return nil
		},
	}

	cmd.Flags().BoolVar(&cli.force, "force", false, "Skip confirmation.")

	return cmd
}

func approvePluginCmd(cli *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "approve <plugin>",
		Args:  cobra.ExactArgs(1),
		Short: "Approve what an installed or linked plugin may do on a tenant",
		Long: "Show the permissions of an installed plugin, or of a plugin linked in dev mode, and, when you agree, approve them for a tenant. " +
			"A plugin runs on a tenant only after a person approved its permissions there. " +
			"The approval holds for later versions that ask for the same permissions.\n\n" +
			"This needs a terminal. It cannot run with `--no-input`, in agent mode or in a script, because only a person approves a plugin. " +
			"To approve a plugin in CI, pin its permissions with the AUTH0_CLI_PLUGIN_APPROVALS environment variable instead.",
		Example: `  auth0 plugin approve checkmate --tenant acme.us.auth0.com
  auth0 plugin approve auth0/checkmate`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, err := parsePluginName(args[0], "approve")
			if err != nil {
				return err
			}

			svc, err := changePluginService(cmd, cli, nil)
			if err != nil {
				return err
			}

			tenant := pluginTenant(cli)
			if tenant == "" {
				return validationError{err: errPluginNoTenant, reason: "plugin_no_tenant"}
			}

			verified, policy, err := approvalSubject(cli, svc, ref)
			if err != nil {
				return err
			}

			cli.renderer.PluginSummary(verified.ID, verified.Version, verified.Manifest.Description)

			if policy != nil {
				sayDevPolicy(cli, policy)
			}

			op := newPluginOperation(cmd, cli, svc, nil)

			// The cached index tells which scopes only show more fields. Without it, which is not an error here, every scope is listed under "Auth0 API".
			if cached, _, err := svc.client.Load(cmd.Context()); err == nil && cached != nil {
				op.consenter.FieldScopes = cached.ScopeTable.FieldScopeNames()
			}

			request := approvals.Request{
				ID:          verified.ID,
				Version:     verified.Version,
				New:         verified.Manifest.Permissions(),
				NewCommands: verified.Manifest.ConsentCommands(),
			}

			err = op.consenter.Ask(cmd.Context(), request)

			switch {
			case errors.Is(err, approvals.ErrAgentMode), errors.Is(err, approvals.ErrNotInteractive):
				return validationError{
					err:    fmt.Errorf("only a person can approve a plugin. Run this in a terminal: %s", approveCommand(ref.ID, tenant)),
					reason: "interactive_approval_required",
				}
			case errors.Is(err, approvals.ErrDeclined):
				cli.renderer.Infof("%s was not approved for %s.", ref.ID, tenant)
				return nil
			case err != nil:
				return err
			}

			// The consent screen records the hash of the permissions. The approval of a
			// linked build covers its dev policy as well, so it replaces that one, and
			// it is made from the same file that was shown above.
			if policy != nil && policy.file != nil {
				if err := svc.approvals.Approve(cmd.Context(), tenant, verified.ID, verified.PermissionsHash); err != nil {
					return err
				}
			}

			cli.renderer.Infof("Approved %s %s for %s.", verified.ID, verified.Version, tenant)

			// An install with --no-input, or with an installer, never showed which scopes
			// to log in with, so the approval says it.
			op.warnScopes(request.New.Scopes)

			return nil
		},
	}

	return cmd
}

// linkedPolicy is the dev policy of the linked build that approve shows: the file
// that was read once, which is also the one the approval is made from, or why it
// could not be read.
type linkedPolicy struct {
	path string
	file *devpolicy.File
	err  error
}

// approvalSubject returns the plugin that approve shows and approves. It is the
// linked build when the plugin is linked, because that is what runs, and
// otherwise the installed copy, after it was verified. For a linked build it also
// returns its dev policy, and the permissions hash of the plugin covers that file.
func approvalSubject(cli *cli, svc *pluginService, ref pluginRef) (store.Verified, *linkedPolicy, error) {
	build, linked, err := linkedPlugin(cli, svc, ref.ID)
	if err != nil {
		return store.Verified{}, nil, err
	}

	if linked {
		path := devpolicy.PathFor(build.Dir, build.Policy)
		policy := &linkedPolicy{path: path}
		policy.file, policy.err = devpolicy.Load(path)

		if policy.err == nil {
			_, policy.err = policy.file.Index()
		}

		// A dev policy that the run would refuse is not approved: the hash is that of
		// the manifest alone, and there is no file.
		hash := build.Manifest.PermissionsHash()
		if policy.err == nil {
			hash = devpolicy.ConsentHash(hash, policy.file)
		} else {
			policy.file = nil
		}

		return verifiedLinkedWith(build, hash), policy, nil
	}

	if _, err := requireInstalled(svc.store, ref); err != nil {
		return store.Verified{}, nil, err
	}

	verified, err := svc.store.Verify(ref.ID)

	if _, failed := errors.AsType[*store.VerificationError](err); failed {
		return store.Verified{}, nil, fmt.Errorf("the installed copy of %s failed verification, so it cannot be approved: %w. Reinstall it with: auth0 plugin install %s", ref.ID, err, ref.Name)
	}

	return verified, nil, err
}

// sayDevPolicy shows the person the dev policy that their approval of a linked
// build covers: which Management API calls each scope allows, the fields that are
// removed from responses besides the default ones, and a warning for a rule that
// can match a call on any resource and for a rule that lets a call that changes
// something through with read scopes only. The scopes of a rule are the
// alternatives and the field scopes, because the proxy allows a call for either.
func sayDevPolicy(cli *cli, policy *linkedPolicy) {
	r := cli.renderer
	path := plugins.SafeText(policy.path)

	if policy.err != nil {
		r.Warnf("This plugin is linked in dev mode, and its dev policy at %s cannot be used: %s. It will not run until that is fixed. Approving it now approves its permissions only.", path, plugins.SafeText(policy.err.Error()))

		return
	}

	r.Infof("This plugin is linked in dev mode. The dev policy at %s is not signed, and it decides which Management API calls each scope allows. Your approval covers its exact content, so any change to it needs a new approval.", path)

	for _, rule := range policy.file.CopyRules() {
		line := fmt.Sprintf("  %s %s  allows: %s", plugins.SafeText(rule.Method), plugins.SafeText(rule.Path), safeList(rule.AnyOf))
		if len(rule.FieldScopes) > 0 {
			line += "  field scopes: " + safeList(rule.FieldScopes)
		}

		r.Infof("%s", line)
	}

	if fields := policy.file.SecretFields; !fields.IsZero() {
		if len(fields.Anywhere) > 0 {
			r.Infof("  Removed from every response, at any depth, besides the default fields: %s", safeList(fields.Anywhere))
		}

		if len(fields.Paths) > 0 {
			r.Infof("  Removed from every response, at these paths, besides the default fields: %s", safeList(fields.Paths))
		}
	}

	for _, rule := range policy.file.BroadRules() {
		r.Warnf("The rule %s %s matches any resource, so it would let the plugin make any %s call with the scopes %s.",
			plugins.SafeText(rule.Method), plugins.SafeText(rule.Path), plugins.SafeText(rule.Method), safeList(devpolicy.AllowingScopes(rule)))
	}

	for _, rule := range policy.file.WriteWithReadScopes() {
		r.Warnf("The rule %s %s lets the plugin make a %s call with only read scopes (%s). Check that this is what you expect.",
			plugins.SafeText(rule.Method), plugins.SafeText(rule.Path), plugins.SafeText(rule.Method), safeList(devpolicy.ReadScopes(rule)))
	}
}

// safeList joins the items for display, each one made safe to print.
func safeList(items []string) string {
	safe := make([]string, 0, len(items))
	for _, item := range items {
		safe = append(safe, plugins.SafeText(item))
	}

	return strings.Join(safe, ", ")
}

// pluginsDisabledEnv turns off the plugin commands that bring plugins onto a
// machine or approve them, for managed machines where plugins are not wanted.
const pluginsDisabledEnv = "AUTH0_CLI_PLUGINS_DISABLED"

// errPluginNoTenant is what a command says when it has no tenant to approve a
// plugin for.
var errPluginNoTenant = errors.New("there is no tenant to approve the plugin for. Pass --tenant <tenant>, or log in with: auth0 login")

// changePluginService returns the plugin service for a command that installs,
// updates or approves a plugin. Those commands fail when plugins are turned off,
// when --tenant contradicts the tenant that env auth mode fixes, when the
// approval pins are not valid, and when the tenant or the approvals file cannot
// be used. All of that is checked before the registry is asked for anything, so
// a command that fails leaves nothing installed. The commands that only read or
// only remove need none of it. A command that built the service already passes
// it, so that it is built once, and the others pass nil.
func changePluginService(cmd *cobra.Command, cli *cli, svc *pluginService) (*pluginService, error) {
	if err := checkPluginsEnabled(cmd); err != nil {
		return nil, err
	}

	if err := checkPluginTenantFlag(cmd, cli); err != nil {
		return nil, err
	}

	if svc == nil {
		var err error
		if svc, err = cli.getPlugins(); err != nil {
			return nil, err
		}
	}

	if err := svc.usePins(); err != nil {
		return nil, err
	}

	if err := svc.checkApprovals(pluginTenant(cli)); err != nil {
		return nil, err
	}

	return svc, nil
}

// checkPluginsEnabled returns an error when plugins are turned off by
// AUTH0_CLI_PLUGINS_DISABLED. The variable is read as a boolean. A value that is
// not one turns plugins off as well, because a managed machine that mistyped the
// switch must not end up with plugins on.
func checkPluginsEnabled(cmd *cobra.Command) error {
	value := strings.TrimSpace(os.Getenv(pluginsDisabledEnv))
	if value == "" {
		return nil
	}

	disabled, err := strconv.ParseBool(value)

	switch {
	case err != nil:
		return fmt.Errorf("%s is set to %q, which is not true or false, so plugins are turned off on this machine and %s is not available. Set it to true to keep plugins off, or unset it to allow them. Searching, listing and uninstalling still work",
			pluginsDisabledEnv, value, cmd.CommandPath())
	case disabled:
		return fmt.Errorf("plugins are turned off on this machine by %s=true, so %s is not available. Searching, listing and uninstalling still work", pluginsDisabledEnv, cmd.CommandPath())
	}

	return nil
}

// pluginsDisabled reports whether plugins are turned off, for what the list of
// commands says about the commands of a plugin. It is the same test as
// checkPluginsEnabled makes before a command runs.
func pluginsDisabled() bool {
	return checkPluginsEnabled(&cobra.Command{}) != nil
}

// checkPluginTenantFlag fails when env auth mode fixes the tenant with
// AUTH0_DOMAIN and --tenant names another one, as the commands that call the API
// do, rather than approving a plugin for a tenant that was not meant.
func checkPluginTenantFlag(cmd *cobra.Command, cli *cli) error {
	if !envAuthEnabled(os.Getenv) || !cmd.Flags().Changed("tenant") {
		return nil
	}

	domain := strings.TrimSpace(os.Getenv(envDomain))
	if domain == "" || strings.EqualFold(strings.TrimSpace(cli.tenant), domain) {
		return nil
	}

	return envTenantConflictError(cli.tenant, domain)
}

// parsePluginName reads the name of an installed plugin, which has no version.
func parsePluginName(value, command string) (pluginRef, error) {
	ref, err := parsePluginRef(value)
	if err != nil {
		return pluginRef{}, validationError{err: err, reason: "plugin_reference"}
	}

	if ref.Version != "" {
		return pluginRef{}, validationError{
			err:    fmt.Errorf("%s takes the name of a plugin, without a version. To install an exact version, run: auth0 plugin install %s@%s", command, ref.Name, ref.Version),
			reason: "plugin_reference",
		}
	}

	return ref, nil
}

// freshPluginIndex returns the verified registry index for a command that
// changes what is installed. Such a command needs an index that is current, so
// a saved copy that could not be refreshed is not good enough. The retry
// command is what to run once the registry can be reached.
func freshPluginIndex(ctx context.Context, svc *pluginService, what, retry string) (*registry.Index, error) {
	index, status, err := svc.client.EnsureFresh(ctx)
	if err != nil {
		return nil, withRegistryNextAction(err, retry)
	}

	if status.Stale {
		return nil, fmt.Errorf("%s needs a current registry index, but the registry at %s could not be refreshed: %s. Reconnect and run: %s",
			what, svc.client.Registry.URL, status.Warning, retry)
	}

	return index, nil
}

// pluginTenant returns the tenant a plugin is approved for: the one that was
// asked for with --tenant, else AUTH0_DOMAIN in env auth mode, else the default
// tenant. It is trimmed and in lower case, the form that the config, the
// approvals and the printed commands use. It needs no session, and it is empty
// when there is none of them.
func pluginTenant(cli *cli) string {
	tenant := strings.TrimSpace(cli.tenant)

	switch {
	case tenant != "":
	case envAuthEnabled(os.Getenv):
		tenant = os.Getenv(envDomain)
	default:
		tenant = cli.Config.DefaultTenant
	}

	return strings.ToLower(strings.TrimSpace(tenant))
}

// declinedByPerson reports whether an install or update stopped because the
// person answered no at the consent screen, which is not a failure.
func declinedByPerson(err error) bool {
	declined, ok := errors.AsType[*store.DeclinedError](err)

	return ok && errors.Is(declined.Err, approvals.ErrDeclined)
}

// approveCommand returns the command that approves a plugin on a tenant.
func approveCommand(id, tenant string) string {
	return fmt.Sprintf("auth0 plugin approve %s --tenant %s", id, tenant)
}

// findInstalled returns the installed plugin with the ID.
func findInstalled(installed []store.Installed, id string) (store.Installed, bool) {
	n := slices.IndexFunc(installed, func(i store.Installed) bool { return i.ID == id })
	if n < 0 {
		return store.Installed{}, false
	}

	return installed[n], true
}

// isInstalled reports whether the plugin with the ID is installed.
func isInstalled(installed []store.Installed, id string) bool {
	_, ok := findInstalled(installed, id)

	return ok
}

// requireInstalled returns the installed plugin of the reference, or the error
// that says it is not installed and which plugins are.
func requireInstalled(st *store.Store, ref pluginRef) (store.Installed, error) {
	installed, err := st.List()
	if err != nil {
		return store.Installed{}, err
	}

	entry, ok := findInstalled(installed, ref.ID)
	if !ok {
		return store.Installed{}, notInstalledError(ref, installed)
	}

	return entry, nil
}

// notInstalledError says that a plugin is not installed, and which plugins are.
func notInstalledError(ref pluginRef, installed []store.Installed) error {
	if len(installed) == 0 {
		return validationError{
			err:    fmt.Errorf("the plugin %s is not installed, and no plugin is. Find one with: auth0 plugin search", ref.ID),
			reason: "plugin_not_installed",
		}
	}

	ids := make([]string, 0, len(installed))
	for _, plugin := range installed {
		ids = append(ids, plugin.ID)
	}

	return validationError{
		err:    fmt.Errorf("the plugin %s is not installed. Installed plugins: %s", ref.ID, strings.Join(ids, ", ")),
		reason: "plugin_not_installed",
	}
}

// pluginOperation is one install, update or approval for one tenant. It holds
// the consenter of the operation, which remembers what the person approved until
// the plugins are installed.
type pluginOperation struct {
	cli   *cli
	svc   *pluginService
	index *registry.Index

	// Tenant is the tenant the plugins are approved for, or empty.
	tenant string

	// Asks is true when a person at a terminal can be asked to approve. An agent
	// is never asked, even at a terminal.
	asks bool

	consenter *approvals.Consenter
}

func newPluginOperation(cmd *cobra.Command, cli *cli, svc *pluginService, index *registry.Index) *pluginOperation {
	tenant := pluginTenant(cli)
	interactive := svc.canPrompt(cmd)

	op := &pluginOperation{
		cli:    cli,
		svc:    svc,
		index:  index,
		tenant: tenant,
		asks:   interactive && !cli.agentMode,
		consenter: &approvals.Consenter{
			Tenant:    tenant,
			Approvals: svc.approvals,
			Session:   approvals.Session{Interactive: interactive, Agent: cli.agentMode},
			Prompter:  svc.prompter,
			Out:       cli.renderer.MessageWriter,
		},
	}

	if index != nil {
		op.consenter.FieldScopes = index.ScopeTable.FieldScopeNames()
	}

	return op
}

// consent returns the Consent of the install or update. It names the plugin
// before anything else is shown, because the consent screen does not, and checks
// the scopes of the session once the person agreed.
//
// An install of a plugin the person cannot approve now goes ahead without an
// approval, which is recorded by nobody. An update must not: new permissions
// need an approval first, so when the person cannot give it the update fails and
// the installed version stays active.
func (o *pluginOperation) consent(mustApprove bool) store.ConsentFunc {
	var approve store.ConsentFunc

	switch {
	case o.tenant == "" && mustApprove:
		approve = func(context.Context, store.Change) error { return errPluginNoTenant }
	case o.tenant != "" && (o.asks || mustApprove):
		approve = o.consenter.ConsentFunc()
	}

	return func(ctx context.Context, change store.Change) error {
		o.announce(ctx, change)

		if approve != nil {
			if err := approve(ctx, change); err != nil {
				return err
			}
		}

		o.warnScopes(change.New.Scopes)

		return nil
	}
}

// announce prints the plugin line: its ID, version and description, and the size
// of the download for this machine.
func (o *pluginOperation) announce(ctx context.Context, change store.Change) {
	plugin, ok := o.index.FindPlugin(change.ID)
	if !ok {
		return
	}

	o.cli.renderer.PluginSummary(change.ID, change.NewVersion, plugin.Description)

	records, err := o.svc.client.Versions(ctx, plugin)
	if err != nil {
		return
	}

	machine := plugins.CurrentPlatform()

	n := slices.IndexFunc(records, func(r registry.VersionRecord) bool { return r.Version == change.NewVersion })
	if n < 0 {
		return
	}

	for _, artifact := range records[n].Artifacts {
		if built, ok := artifact.Platform(); ok && built == machine {
			o.cli.renderer.PluginDownload(artifact.Size, machine)
		}
	}
}

// requiredScopeNames returns the sorted names of the scopes that a plugin cannot
// work without. A name is required when any entry for it is not optional.
// Optional scopes are left out because a missing grant for one is not a gap.
func requiredScopeNames(scopes []plugins.ScopePermission) []string {
	names := make([]string, 0, len(scopes))

	for _, scope := range scopes {
		if !scope.Optional {
			names = append(names, scope.Name)
		}
	}

	slices.Sort(names)

	return slices.Compact(names)
}

// scopeNames returns the sorted names of the scopes, optional ones included,
// each once.
func scopeNames(scopes []plugins.ScopePermission) []string {
	names := make([]string, 0, len(scopes))

	for _, scope := range scopes {
		names = append(names, scope.Name)
	}

	slices.Sort(names)

	return slices.Compact(names)
}

// optionalScopeNames returns the sorted names of the scopes that a plugin can
// work without, which are the names that are not required.
func optionalScopeNames(scopes []plugins.ScopePermission) []string {
	required := requiredScopeNames(scopes)

	return slices.DeleteFunc(scopeNames(scopes), func(name string) bool { return slices.Contains(required, name) })
}

// warnScopes warns when the session of the tenant may not have the scopes that
// the plugin asks for. A missing required scope is a warning that its calls are
// denied. A missing optional scope only adds a hint, because the plugin works
// without it, and the hint is given only where a login can add the scope. It
// never stops the install and never starts a login.
func (o *pluginOperation) warnScopes(scopes []plugins.ScopePermission) {
	declared, optional := requiredScopeNames(scopes), optionalScopeNames(scopes)

	if o.tenant == "" || len(declared)+len(optional) == 0 {
		return
	}

	list := strings.Join(declared, ", ")
	tenant, recorded := o.cli.Config.Tenants[o.tenant]

	switch {
	case len(declared) == 0 && (envAuthEnabled(os.Getenv) || !recorded || tenant.IsAuthenticatedWithClientCredentials()):
		// Only optional scopes, and a session that a login cannot change.
		return
	case envAuthEnabled(os.Getenv) || !recorded:
		o.cli.renderer.Warnf("The plugin asks for the scopes %s. The scopes of your session could not be checked, so make sure it has them.", list)
	case tenant.IsAuthenticatedWithClientCredentials():
		o.cli.renderer.Warnf("The plugin asks for the scopes %s. The application you are logged in with needs a grant for them on the Auth0 Management API, or the calls of the plugin are denied.", list)
	default:
		notGranted := func(names []string) []string {
			return slices.DeleteFunc(slices.Clone(names), func(scope string) bool { return slices.Contains(tenant.Scopes, scope) })
		}

		missing, missingOptional := notGranted(declared), notGranted(optional)
		if len(missing)+len(missingOptional) == 0 {
			return
		}

		// A login asks for exactly the scopes it is given, so the extra scopes
		// that the session has now must be asked for again. The login line asks
		// for the optional scopes too, so one login covers everything.
		request := slices.Concat(tenant.GetExtraRequestedScopes(), missing, missingOptional)
		slices.Sort(request)

		login := fmt.Sprintf("auth0 login --domain %s --scopes %q", o.tenant, strings.Join(request, ","))

		if len(missing) == 0 {
			o.cli.renderer.Warnf("%s", o.scopeWarning(
				fmt.Sprintf("The plugin can use %s that your login lacks, and it works without %s:",
					countScopes(len(missingOptional), "optional scope", "optional scopes"), pronoun(len(missingOptional))),
				missingOptional, "To add "+pronoun(len(missingOptional))+", log in again with:", login, ""))

			return
		}

		note := ""
		if len(missingOptional) > 0 {
			note = fmt.Sprintf("The login line also asks for the optional %s %s.",
				pick(len(missingOptional), "scope", "scopes"), strings.Join(missingOptional, ", "))
		}

		o.cli.renderer.Warnf("%s", o.scopeWarning(
			fmt.Sprintf("Your login lacks %s that the plugin asks for, so its calls that need them are denied:",
				countScopes(len(missing), "scope", "scopes")),
			missing, "Log in again with:", login, note))
	}
}

// warnPrefixCells is the width of the prefix that Warnf writes before a message.
const warnPrefixCells = 6

// scopeWarning lays out a warning about the scopes that a login lacks: what is
// missing, the scopes wrapped below it, and the login command on a line of its
// own, which is never wrapped so that it can be copied whole. The lines after the
// first are indented under the text of the first, because Warnf prefixes only the
// first line. Nothing is wrapped when the messages do not go to a terminal.
func (o *pluginOperation) scopeWarning(intro string, scopes []string, ask, login, note string) string {
	width := plugins.TextWidth(o.cli.renderer.MessageWriter)
	if width > 0 {
		width = max(width-warnPrefixCells, 20)
	}

	lines := plugins.Wrap(intro, width)

	for _, line := range plugins.Wrap(strings.Join(scopes, ", "), max(width-2, 0)) {
		lines = append(lines, "  "+line)
	}

	lines = append(lines, plugins.Wrap(ask, width)...)
	lines = append(lines, "", "  "+ansi.Bold(strings.ReplaceAll(login, "%", "%%")))

	if note != "" {
		lines = append(lines, "")
		lines = append(lines, plugins.Wrap(note, width)...)
	}

	indent := strings.Repeat(" ", warnPrefixCells)

	var text strings.Builder

	for i, line := range lines {
		if i > 0 {
			text.WriteString("\n")

			if line != "" {
				text.WriteString(indent)
			}
		}

		text.WriteString(line)
	}

	return text.String()
}

// pick returns the singular or the plural form for a count.
func pick(count int, singular, many string) string {
	if count == 1 {
		return singular
	}

	return many
}

// countScopes returns the count with the singular or the plural form of a noun.
func countScopes(count int, singular, many string) string {
	return fmt.Sprintf("%d %s", count, pick(count, singular, many))
}

// pronoun returns the pronoun for one scope or for several.
func pronoun(count int) string {
	return pick(count, "it", "them")
}

// finish records the approval the person gave for what was installed, and works
// out whether the plugin still needs one. It is called only after the install
// succeeded.
func (o *pluginOperation) finish(ctx context.Context, result store.Result) (*display.PluginChangeResult, error) {
	if err := o.consenter.Record(ctx, result); err != nil {
		return nil, fmt.Errorf("%s %s was installed, but its approval could not be saved: %w", result.ID, result.Version, err)
	}

	return o.changeView(result)
}

// changeView returns the view of what was installed, with whether the plugin
// still needs an approval.
func (o *pluginOperation) changeView(result store.Result) (*display.PluginChangeResult, error) {
	required, err := o.approvalRequired(result.ID)
	if err != nil {
		return nil, err
	}

	view := &display.PluginChangeResult{
		ID:               result.ID,
		Version:          result.Version,
		PreviousVersion:  result.Previous,
		Action:           string(result.Action),
		Pinned:           result.Pinned,
		ApprovalRequired: required,
	}

	// The command is data for the agent that cannot approve. Without a tenant,
	// there is no command to give.
	if required && o.tenant != "" {
		view.ApproveCommand = approveCommand(result.ID, o.tenant)
	}

	return view, nil
}

// approvalRequired reports whether the active version of the plugin is not
// approved for the tenant, by an approval or by a pin. Without a tenant it is
// always not approved.
func (o *pluginOperation) approvalRequired(id string) (bool, error) {
	if o.tenant == "" {
		return true, nil
	}

	verified, err := o.svc.store.Verify(id)
	if err != nil {
		return false, fmt.Errorf("%s was installed, but it failed verification: %w", id, err)
	}

	approved, err := o.svc.approvals.Approved(o.tenant, id, verified.PermissionsHash)
	if err != nil {
		return false, err
	}

	return !approved, nil
}

// say tells the person what the install or update did, and how to approve the
// plugin when it still needs an approval.
func (o *pluginOperation) say(result store.Result, view *display.PluginChangeResult, updated bool) {
	r := o.cli.renderer

	switch {
	case result.Action == store.ActionUnchanged && updated:
		r.Infof("%s %s is up to date.", result.ID, result.Version)
	case result.Action == store.ActionUnchanged:
		r.Infof("%s %s is already installed.", result.ID, result.Version)
	case result.Previous == "":
		r.Infof("Installed %s %s.", result.ID, result.Version)
	case updated:
		r.Infof("Updated %s from %s to %s.", result.ID, result.Previous, result.Version)
	default:
		r.Infof("Switched %s from %s to %s.", result.ID, result.Previous, result.Version)
	}

	if result.Pinned {
		r.Infof("%s is pinned to %s, so `auth0 plugin update --all` leaves it alone. Move it to the latest version with: auth0 plugin update %s", result.ID, result.Version, plugins.NameOf(result.ID))
	}

	o.sayApproval(view)
}

// sayApproval prints the command that approves the plugin of the view, when it
// needs an approval.
func (o *pluginOperation) sayApproval(view *display.PluginChangeResult) {
	switch {
	case !view.ApprovalRequired:
	case o.tenant == "":
		o.cli.renderer.Infof("%s is not approved on any tenant. Log in with auth0 login, then approve it in a terminal with: auth0 plugin approve %s --tenant <tenant>", view.ID, view.ID)
	default:
		o.cli.renderer.Infof("%s is not approved for %s yet. Approve it in a terminal with: %s", view.ID, o.tenant, view.ApproveCommand)
	}
}

// declined prints the view of an install or update that the person declined, as
// update --all does for a plugin it left alone: the version that stays active,
// which is empty when nothing is installed, and the action declined. The human
// message was printed already, and declining is not a failure.
func (o *pluginOperation) declined(id string) error {
	installed, err := o.svc.store.List()
	if err != nil {
		return err
	}

	view := &display.PluginChangeResult{ID: id, Action: "declined"}

	if entry, ok := findInstalled(installed, id); ok {
		view.Version, view.Pinned = entry.Active, entry.Pinned
	}

	o.cli.renderer.PluginChange(*view)

	return nil
}

// updateOne updates the plugin of the reference.
func (o *pluginOperation) updateOne(ctx context.Context, ref pluginRef, opts store.Options) error {
	installed, err := requireInstalled(o.svc.store, ref)
	if err != nil {
		return err
	}

	result, err := o.svc.store.Update(ctx, o.index, ref.ID, opts)
	if declinedByPerson(err) {
		o.cli.renderer.Infof("%s was not updated, because the new permissions were not approved. %s stays active.", ref.ID, installed.Active)
		return o.declined(ref.ID)
	}

	if err != nil {
		return notUpdatedError(err, installed.Active)
	}

	view, err := o.finish(ctx, result)
	if err != nil {
		return err
	}

	o.cli.trackPluginChange(analytics.PluginActionUpdate, result)

	o.say(result, view, true)
	o.cli.renderer.PluginChange(*view)

	return nil
}

// updateAll updates every plugin that is not pinned and reports each of them. It
// fails when some update failed, but not for a pinned plugin or a person who
// declined the new permissions of one.
func (o *pluginOperation) updateAll(ctx context.Context, opts store.Options) error {
	results, err := o.svc.store.UpdateAll(ctx, o.index, opts)

	// Only the plugins that were updated can be approved: never a skipped one,
	// a declined one or one that failed. All of them are recorded in one call,
	// because a call discards the approvals of the plugins that it is not given.
	var done []store.Result

	for _, entry := range results {
		if entry.Err == nil && !entry.Skipped {
			done = append(done, entry.Result)
		}
	}

	recordErr := o.consenter.Record(ctx, done...)

	// Only the plugins that were updated are counted, and only when their approval
	// was saved.
	if recordErr == nil {
		for _, result := range done {
			o.cli.trackPluginChange(analytics.PluginActionUpdate, result)
		}
	}

	var (
		views  []display.PluginChangeResult
		failed []string
	)

	for _, entry := range results {
		view, failure := o.reportEntry(entry)
		views = append(views, view)

		if failure {
			failed = append(failed, plugins.NameOf(entry.ID))
		}
	}

	if len(views) == 0 {
		o.cli.renderer.EmptyState("installed plugins", "Find one with: auth0 plugin search")
	} else {
		o.cli.renderer.PluginChanges(views)
	}

	switch {
	case err != nil:
		return err
	case recordErr != nil:
		return fmt.Errorf("the plugins were updated, but their approvals could not be saved: %w", recordErr)
	case len(failed) > 0:
		return fmt.Errorf("%s could not be updated: %s", pluralize(len(failed), "plugin", "plugins"), strings.Join(failed, ", "))
	}

	return nil
}

// reportEntry prints the line of one plugin of update --all and returns its
// result. The second value is true when the update failed.
func (o *pluginOperation) reportEntry(entry store.UpdateResult) (display.PluginChangeResult, bool) {
	r := o.cli.renderer

	view := display.PluginChangeResult{ID: entry.ID, Version: entry.Active}

	var failure error

	switch {
	case entry.Skipped:
		view.Action, view.Pinned, view.Available = "skipped", true, entry.Available

		if entry.Available == "" {
			r.Infof("%s is pinned to %s, which is the newest version.", entry.ID, entry.Active)
		} else {
			r.Infof("%s is pinned to %s and was skipped. Version %s is available: auth0 plugin update %s", entry.ID, entry.Active, entry.Available, plugins.NameOf(entry.ID))
		}
	case declinedByPerson(entry.Err):
		view.Action = "declined"
		r.Infof("%s was not updated, because the new permissions were not approved. %s stays active.", entry.ID, entry.Active)
	case entry.Err != nil:
		failure = notUpdatedError(entry.Err, entry.Active)
	default:
		done, err := o.changeView(entry.Result)
		failure = err

		if err == nil {
			view = *done
			o.say(entry.Result, done, true)
		}
	}

	if failure != nil {
		view.Action, view.Error = "failed", failure.Error()
		r.Errorf("%s: %v", entry.ID, failure)

		return view, true
	}

	return view, false
}

// notUpdatedError says why an update did not happen when the person could not
// approve the new permissions, and leaves every other error as it is.
func notUpdatedError(err error, active string) error {
	declined, ok := errors.AsType[*store.DeclinedError](err)
	if !ok {
		return err
	}

	why := declined.Err.Error()

	switch {
	case errors.Is(declined.Err, approvals.ErrAgentMode):
		why = "an agent cannot approve plugins"
	case errors.Is(declined.Err, approvals.ErrNotInteractive):
		why = "there is no terminal to ask in"
	case errors.Is(declined.Err, errPluginNoTenant):
		why = "there is no tenant to approve them for"
	}

	name := plugins.NameOf(declined.ID)

	return fmt.Errorf("%s %s asks for permissions that are not approved, and %s. %s was not updated, and %s stays active. Run this in a terminal to review them: auth0 plugin update %s",
		name, declined.Version, strings.TrimRight(why, "."), name, active, name)
}

// pluginService is what the plugin commands work with: the registry client, the
// store of installed plugins, the approvals, and the way to ask the person.
type pluginService struct {
	client    *registry.Client
	store     *store.Store
	approvals *approvals.Approvals
	prompter  approvals.Prompter

	// Interactive says whether a person can answer at the terminal of the
	// command. When it is nil, canPrompt decides. Tests set it, because they have
	// no terminal.
	interactive func(cmd *cobra.Command) bool

	// Terminals says which of stdin, stdout and stderr are terminals. When it is
	// nil, the streams of the process are checked. Tests set it, because they have
	// no terminal.
	terminals func() (stdin, stdout, stderr bool)

	// OutputTerminals says whether stdout and stderr are terminals, which the hint
	// about plugin updates needs. When it is nil, the real streams are checked.
	// Tests set it, because they have no terminal.
	outputTerminals func() bool

	// Confirmer asks the person a yes or no question. When it is nil, the prompt
	// of the CLI is used. Tests set it for the same reason.
	confirmer func(message string) bool

	// Picker asks the person to choose one of the lines of a plugin picker, and
	// returns the line that was chosen. When it is nil, the select prompt of the
	// CLI is used. Tests set it for the same reason.
	picker func(labels []string) (string, error)

	// Login opens the session that a plugin runs with. When it is nil, the
	// authentication of the CLI is used. Tests set it, because they have no tenant
	// to log in to.
	login func(ctx context.Context, c *cli) error

	// Transport carries the calls that the proxy of a plugin makes to the tenant.
	// When it is nil, the default transport is used. Tests set it, because they
	// have no tenant.
	transport http.RoundTripper
}

// canPrompt reports whether a person can answer at the terminal of the command.
// Like the other prompts of the CLI, it needs stdin and stdout to be terminals
// and no --no-input. It also needs stderr to be a terminal, because the
// permissions and the questions are written there: a person who cannot see the
// screen must not be asked to approve it.
func (s *pluginService) canPrompt(cmd *cobra.Command) bool {
	if s.interactive != nil {
		return s.interactive(cmd)
	}

	noInput, err := cmd.Root().Flags().GetBool("no-input")
	if err != nil || noInput {
		return false
	}

	terminals := s.terminals
	if terminals == nil {
		terminals = processTerminals
	}

	stdin, stdout, stderr := terminals()

	return stdin && stdout && stderr
}

// processTerminals says which of stdin, stdout and stderr of the process are
// terminals.
func processTerminals() (stdin, stdout, stderr bool) {
	return iostream.IsInputTerminal(), iostream.IsOutputTerminal(), iostream.IsErrorTerminal()
}

// confirm asks the person to confirm something.
func (s *pluginService) confirm(message string) bool {
	if s.confirmer != nil {
		return s.confirmer(message)
	}

	return prompt.Confirm(message)
}

// usePins reads the approval pins from AUTH0_CLI_PLUGIN_APPROVALS. Only the
// commands that approve, install and update need them, so a value that cannot be
// read fails those and leaves the commands that only read or remove working. It
// is an error and is never ignored.
func (s *pluginService) usePins() error {
	pins, err := approvals.ParsePins(os.Getenv(approvals.PinsEnv))
	if err != nil {
		return validationError{err: err}
	}

	s.approvals.Pins = pins

	return nil
}

// checkApprovals fails when the approvals cannot be used for the tenant: the
// tenant is not a tenant domain, or the approvals file is damaged. It runs before
// anything is downloaded, so an install or update that would fail at the end
// fails at the start and leaves nothing behind. Without a tenant nothing is
// approved, so there is nothing to check.
func (s *pluginService) checkApprovals(tenant string) error {
	if tenant == "" {
		return nil
	}

	return s.approvals.Usable(tenant)
}

// getPlugins returns the plugin service. It is built when a command asks for it,
// not when the CLI starts, so that commands that never ask read no configuration.
// Each call builds a new service, unless one was injected.
func (c *cli) getPlugins() (*pluginService, error) {
	if c.plugins != nil {
		return c.plugins()
	}

	return newPluginService(c)
}

// newPluginService builds the plugin service for the plugins directory next to
// the config file. It does not read the approval pins, see usePins.
func newPluginService(c *cli) (*pluginService, error) {
	// A relative plugins directory is refused before the config is read, because
	// the config would be read from the current directory as well.
	if err := (&store.Store{Dir: c.Config.PluginsDir()}).CheckDir(); err != nil {
		return nil, validationError{err: err, reason: "plugin_store_path"}
	}

	// Env auth mode promises not to read the config file, so it is left out and
	// the built-in registry is used.
	if !envAuthEnabled(os.Getenv) {
		if err := c.Config.Initialize(); err != nil && !errors.Is(err, config.ErrConfigFileMissing) {
			return nil, fmt.Errorf("failed to read the config: %w", err)
		}
	}

	configured, err := registry.ResolveRegistries(c.Config.Registries)
	if err != nil {
		return nil, validationError{err: err}
	}

	dir := c.Config.PluginsDir()

	client := registry.NewClient(configured, filepath.Join(dir, "registries", configured.Name))
	approved := &approvals.Approvals{Dir: dir}

	return &pluginService{
		client:    client,
		approvals: approved,
		store:     &store.Store{Dir: dir, CLIVersion: buildinfo.EnginesVersion(), Approvals: approved, Versions: client},
		prompter:  newPluginPrompter(iostream.Input, iostream.Messages),
	}, nil
}

// loadPluginIndex returns the verified index of the registry for a command that
// only reads it. The index is refreshed when it is due, and a copy that could
// not be refreshed is used with a warning, unless the output is for a machine.
// When the registry cannot be used the error says what to run next.
func loadPluginIndex(ctx context.Context, cli *cli, svc *pluginService) (*registry.Index, error) {
	index, status, err := svc.client.EnsureFresh(ctx)
	if err != nil {
		return nil, withRegistryNextAction(err, "auth0 plugin search")
	}

	if status.Warning != "" && !cli.wantsJSONError() {
		cli.renderer.Warnf("%s", status.Warning)
	}

	return index, nil
}

// withRegistryNextAction adds what to do next to the registry errors that
// reconnecting fixes, and classifies the one that only an update of the CLI fixes.
func withRegistryNextAction(err error, command string) error {
	if errors.Is(err, registry.ErrNoTrustedKeys) {
		return noRegistryRootError(err)
	}

	if errors.Is(err, registry.ErrExpired) || errors.Is(err, registry.ErrOffline) {
		return fmt.Errorf("%w. Reconnect and run: %s", err, command)
	}

	return err
}

// noRegistryRootError is the error for a build of the CLI that embeds no trusted
// registry root, so that no registry index can be verified. Reconnecting does not
// help, and the plugin commands cannot work until the CLI is a release that has
// the root.
func noRegistryRootError(err error) error {
	return validationError{
		err:    fmt.Errorf("this build of the auth0 CLI cannot use the plugin registry yet. Update the auth0 CLI to a release that supports plugins: %w", err),
		reason: "plugin_registry_no_root",
	}
}

// pluginPrompter reads the answers of the person from one reader, so that
// nothing that was buffered for one question is lost before the next.
type pluginPrompter struct {
	in  *bufio.Reader
	out io.Writer
}

func newPluginPrompter(in io.Reader, out io.Writer) *pluginPrompter {
	return &pluginPrompter{in: bufio.NewReader(in), out: out}
}

// ReadLine writes the prompt and returns the next line without its line break.
// It returns io.EOF when the input ends before anything was typed. A last line
// that has no line break is still an answer.
func (p *pluginPrompter) ReadLine(prompt string) (string, error) {
	if _, err := io.WriteString(p.out, prompt); err != nil {
		return "", err
	}

	line, err := p.in.ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		return "", err
	}

	return strings.TrimRight(line, "\r\n"), nil
}

// pluginRef is a reference to a plugin, as typed on the command line.
type pluginRef struct {
	// ID is the plugin ID, such as auth0/checkmate.
	ID string

	// Name is the part of the ID after the registry, which is the name of the
	// command that the plugin adds.
	Name string

	// Version is the exact version that was asked for, or empty.
	Version string
}

// String returns the reference the way it is typed in a command: the name, and
// the version after an at sign when there is one.
func (r pluginRef) String() string {
	if r.Version == "" {
		return r.Name
	}

	return r.Name + "@" + r.Version
}

// parsePluginRef reads [registry/]name[@version]. The registry can only be the
// built-in one, the name must be a valid plugin name, and the version must be
// MAJOR.MINOR.PATCH with an optional lowercase prerelease such as -beta.1, written
// the way the registry writes it.
func parsePluginRef(value string) (pluginRef, error) {
	if value == "" {
		return pluginRef{}, errors.New("a plugin name is required, for example: auth0 plugin info checkmate")
	}

	rest, version, hasVersion := strings.Cut(value, "@")

	registryName, name, hasRegistry := strings.Cut(rest, "/")
	if !hasRegistry {
		registryName, name = registry.DefaultRegistryName, rest
	}

	if registryName != registry.DefaultRegistryName {
		return pluginRef{}, fmt.Errorf("%q is not a registry this CLI knows: the only available registry is %q", registryName, registry.DefaultRegistryName)
	}

	id := registryName + "/" + name
	if err := plugins.ValidateID(id); err != nil {
		if plugins.IsWindowsDeviceName(name) {
			return pluginRef{}, fmt.Errorf("%q is not a valid plugin name: it is a device name on Windows", name)
		}

		return pluginRef{}, fmt.Errorf("%q is not a valid plugin name: use lowercase letters, digits and hyphens, starting with a letter or digit", name)
	}

	if hasVersion {
		if _, ok := plugins.ParsePluginVersion(version); !ok {
			return pluginRef{}, fmt.Errorf("%q is not a valid version: use MAJOR.MINOR.PATCH with an optional lowercase prerelease, for example %s@1.0.0 or %s@1.0.0-beta.1", version, name, name)
		}
	}

	return pluginRef{ID: id, Name: name, Version: version}, nil
}

// checkPluginNameAvailable refuses a plugin name that the running CLI already
// uses for one of its own commands. The names come from the command tree of the
// root at run time, hidden commands and aliases included, plus the help and
// completion commands that Cobra adds itself.
func checkPluginNameAvailable(root *cobra.Command, name string) error {
	reserved := name == "help" || name == "completion"

	for _, command := range root.Commands() {
		// The commands of installed plugins do not count: a plugin can be installed
		// again, and an update replaces it.
		if command.Annotations[pluginCommandAnnotation] == "true" {
			continue
		}

		if command.Name() == name || slices.Contains(command.Aliases, name) {
			reserved = true
		}
	}

	if reserved {
		// The error renderer adds the final period.
		return validationError{
			err:    fmt.Errorf("auth0 already has a command named %q. Plugin names cannot shadow core commands", name),
			reason: "plugin_name_reserved",
		}
	}

	return nil
}
