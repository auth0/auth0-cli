package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/auth0/auth0-cli/internal/ansi"
	"github.com/auth0/auth0-cli/internal/buildinfo"
	"github.com/auth0/auth0-cli/internal/config"
	"github.com/auth0/auth0-cli/internal/plugins"
	"github.com/auth0/auth0-cli/internal/plugins/approvals"
	"github.com/auth0/auth0-cli/internal/plugins/devlink"
	"github.com/auth0/auth0-cli/internal/plugins/devpolicy"
	"github.com/auth0/auth0-cli/internal/plugins/proxy"
	"github.com/auth0/auth0-cli/internal/plugins/registry"
	"github.com/auth0/auth0-cli/internal/plugins/runner"
	"github.com/auth0/auth0-cli/internal/plugins/store"
)

const (
	// PluginRootAnnotation marks a command of a plugin that runs and has
	// subcommands, the command of a plugin whose manifest has a root command or one
	// such as scan with scan secrets below it, so that its usage shows that it can
	// run without a subcommand.
	pluginRootAnnotation = "pluginRoot"

	// PluginCommandAnnotation marks the commands that installed plugins add.
	pluginCommandAnnotation = "plugin"

	// PluginInfoAnnotation holds, as JSON, what the list of commands says about a
	// command of a plugin, see pluginInfo.
	pluginInfoAnnotation = "pluginInfo"

	// The groups of the root command in the help, once a plugin adds commands. A
	// root command that has a group for the plugin commands needs one for the core
	// commands too.
	coreGroupID   = "core"
	pluginGroupID = "plugins"

	coreGroupTitle   = "Available Resources:"
	pluginGroupTitle = "Plugin Commands:"

	// PluginRefreshTimeout bounds the refresh of a stale registry index before a
	// plugin runs, so that a slow network does not hold up a plugin that may run
	// from the saved index.
	pluginRefreshTimeout = 10 * time.Second
)

// pluginOutputFlags are the output flags of the commands. A plugin command can
// support them next to the persistent flags of the root command.
var pluginOutputFlags = [...]string{"json", "json-compact", "csv"}

// The annotations of the flags of a plugin command that carry the metadata of
// the manifest. The help, the completion and the agent schema of the commands
// read them. They are not Cobra annotations, so Cobra does not act on them: the
// CLI never requires a flag or checks a value, the plugin does.
const (
	// PluginFlagEnumAnnotation holds the allowed values of the flag.
	pluginFlagEnumAnnotation = "auth0_plugin_enum"

	// PluginFlagRequiredAnnotation is "true" when the manifest marks the flag as required.
	pluginFlagRequiredAnnotation = "auth0_plugin_required"

	// PluginFlagDescriptionAnnotation holds the description of the manifest on its
	// own, as the usage text of the flag in the help also has the metadata.
	pluginFlagDescriptionAnnotation = "auth0_plugin_description"
)

// registerPluginCommands adds the commands of the installed plugins to the root,
// as auth0 <plugin> and auth0 <plugin> <command>. A CLI build whose version does
// not have the plugin feature adds none.
//
// It runs on every start of the CLI, so it is cheap and never fails: it reads the
// lockfile once and the small manifest of each plugin, checked against the hash in
// the lockfile, and neither hashes the executables nor reaches the network. It
// returns at once when no plugin is installed. A lockfile or manifest that cannot
// be read registers nothing for that plugin, silently, because every other command
// of the CLI must keep working. Whether a plugin may run is decided when it is
// run, see pluginCommand.run.
//
// In dev mode, and only then, the plugins that an author linked are added first,
// and take the place of an installed plugin with the same name. Outside dev mode
// the file of the links is not read.
//
// The core commands win over the plugins. A plugin that has the name of a core
// command or alias is not registered, and the core command says so when it runs,
// see warnShadowedPlugin. The trailing commands are the core commands that are
// added to the root after the plugins.
func registerPluginCommands(rootCmd *cobra.Command, cli *cli, version string, trailing []*cobra.Command) {
	if !plugins.FeatureEnabled(version) {
		return
	}

	installedStore := cli.pluginStore()
	if installedStore == nil {
		return
	}

	var manifests map[string]*plugins.Manifest

	if installed, err := installedStore.Manifests(); err == nil {
		manifests = installed
	}

	// A file of links that cannot be read registers no link. The run of a plugin
	// says so, see warnDamagedLinks.
	links, linksErr := devLinks(installedStore.Dir)

	cli.shadowedLinks = nil
	cli.devLinksPath, cli.devLinksErr = "", nil

	if linksErr != nil {
		cli.devLinksPath, cli.devLinksErr = filepath.Join(installedStore.Dir, devlink.FileName), linksErr
	}

	if len(manifests) == 0 && len(links) == 0 {
		return
	}

	cli.shadowedPlugins = nil

	core := map[string]bool{"help": true, "completion": true}
	registered := false

	for _, command := range slices.Concat(rootCmd.Commands(), trailing) {
		core[command.Name()] = true

		for _, alias := range command.Aliases {
			core[alias] = true
		}
	}

	// The linked plugins come first, so that the check for a name in use below
	// leaves an installed plugin with the name of a linked one out.
	for _, id := range slices.Sorted(maps.Keys(links)) {
		name := plugins.NameOf(id)

		if core[name] {
			if cli.shadowedLinks == nil {
				cli.shadowedLinks = map[string]string{}
			}

			cli.shadowedLinks[name] = id

			continue
		}

		if slices.ContainsFunc(rootCmd.Commands(), func(c *cobra.Command) bool { return c.Name() == name }) {
			continue
		}

		rootCmd.AddCommand(newLinkedCommand(cli, rootCmd, id, links[id]))

		registered = true
	}

	for _, id := range slices.Sorted(maps.Keys(manifests)) {
		name := plugins.NameOf(id)

		if core[name] {
			if cli.shadowedPlugins == nil {
				cli.shadowedPlugins = map[string]string{}
			}

			cli.shadowedPlugins[name] = id

			continue
		}

		// Two registries could have a plugin of the same name. The first one stays.
		if slices.ContainsFunc(rootCmd.Commands(), func(c *cobra.Command) bool { return c.Name() == name }) {
			continue
		}

		command := newPluginCommand(cli, rootCmd, id, manifests[id])
		command.GroupID = pluginGroupID

		rootCmd.AddCommand(command)

		registered = true
	}

	if registered {
		groupPluginCommands(rootCmd, trailing)
	}
}

// newLinkedCommand returns the command of a linked plugin, built from the
// manifest in the directory of the build as it is now. A link whose manifest or
// executable cannot be used is not registered as a plugin: its command only says
// why when it is run, and never runs the build or an installed plugin of the
// same name.
func newLinkedCommand(cli *cli, rootCmd *cobra.Command, id string, link devlink.Link) *cobra.Command {
	build, err := link.Open(id)

	var command *cobra.Command

	if err != nil {
		p := &pluginCommand{cli: cli, id: id, link: &link}

		command = &cobra.Command{
			Use:                plugins.NameOf(id),
			Short:              "(Linked, cannot be used) " + plugins.SafeText(link.Path),
			Args:               cobra.ArbitraryArgs,
			DisableFlagParsing: true,
			Annotations:        pluginAnnotations(id, "", nil, true),
			PersistentPreRunE:  p.preRun,
			RunE:               func(*cobra.Command, []string) error { return unusableLink(id, link, err) },
		}

		addPluginFlags(command, cli, rootCmd, plugins.Command{})
	} else {
		command = buildPluginCommand(rootCmd, &pluginCommand{cli: cli, id: id, version: build.Manifest.Version, link: &link}, build.Manifest)
	}

	command.GroupID = pluginGroupID

	return command
}

// groupPluginCommands shows the commands of the plugins in the help of the root
// under their own heading. The root help lists the commands under one heading, so
// the core commands, which are the ones that are not a plugin command, get a group
// of their own with the heading they have without plugins, and the usage template
// of the root lists the groups. It is only called when a plugin added a command,
// so the help of a CLI without plugins is not touched.
func groupPluginCommands(rootCmd *cobra.Command, trailing []*cobra.Command) {
	rootCmd.AddGroup(
		&cobra.Group{ID: coreGroupID, Title: coreGroupTitle},
		&cobra.Group{ID: pluginGroupID, Title: pluginGroupTitle},
	)

	for _, command := range slices.Concat(rootCmd.Commands(), trailing) {
		if command.GroupID == "" {
			command.GroupID = coreGroupID
		}
	}

	rootCmd.SetUsageTemplate(groupedRootUsageTemplate())
}

// groupedRootUsageTemplate is the usage template of the root with the commands
// listed by group: the core commands, and then the commands of the plugins. The
// list of the template is replaced as it is, so when the template of the root
// changes and the list is not found, the template stays as it is and the commands
// are listed together.
func groupedRootUsageTemplate() string {
	const list = `{{range .Commands}}{{if (.IsAvailableCommand)}}
  {{rpad .Name .NamePadding }} {{.Short}} {{WrappedAliases .}}{{end}}{{end}}`

	grouped := func(match string) string {
		return `{{range .Commands}}{{if (and .IsAvailableCommand ` + match + `)}}
  {{rpad .Name .NamePadding }} {{.Short}} {{WrappedAliases .}}{{end}}{{end}}`
	}

	return strings.Replace(namespaceUsageTemplate(),
		ansi.Bold(coreGroupTitle)+list,
		ansi.Bold(coreGroupTitle)+grouped(`(ne .GroupID "`+pluginGroupID+`")`)+"\n\n"+ansi.Bold(pluginGroupTitle)+grouped(`(eq .GroupID "`+pluginGroupID+`")`),
		1)
}

// pluginStore returns the store of the installed plugins, for registering their
// commands. It reads no configuration: the plugins directory is a path next to
// the config file, whether or not the config is read, as it is not in env auth
// mode. It returns nil when that path is not absolute, which is when the home
// directory is not known: a relative path would read a store from the current
// directory, where a checked out repository could have put one.
func (c *cli) pluginStore() *store.Store {
	if c.plugins != nil {
		svc, err := c.plugins()
		if err != nil {
			return nil
		}

		return svc.store
	}

	dir := c.Config.PluginsDir()

	installed := &store.Store{Dir: dir, CLIVersion: buildinfo.EnginesVersion(), Approvals: &approvals.Approvals{Dir: dir}}
	if installed.CheckDir() != nil {
		return nil
	}

	return installed
}

// warnShadowedPlugin warns when the command that runs is a core command that an
// installed plugin or a linked one has the name of, and says how to remove the
// plugin or the link. It is silent in agent mode and for every other command. The name that counts is the
// one that was typed, so an alias of a core command is covered.
func (c *cli) warnShadowedPlugin(cmd *cobra.Command) {
	if len(c.shadowedPlugins) == 0 && len(c.shadowedLinks) == 0 {
		return
	}

	top := cmd
	for top.HasParent() && top.Parent() != top.Root() {
		top = top.Parent()
	}

	typed := top.CalledAs()

	if id, shadowed := c.shadowedPlugins[typed]; shadowed {
		c.renderer.Warnf("The installed plugin %s has the name of the core command %q, so the core command runs and the plugin is not available. Remove the plugin with: auth0 plugin uninstall %s", id, typed, typed)
	}

	// A linked plugin is shadowed the same way, which can happen after an update of
	// the CLI that adds a core command with the name of the build.
	if id, shadowed := c.shadowedLinks[typed]; shadowed {
		c.renderer.Warnf("The linked plugin %s has the name of the core command %q, so the core command runs and the linked build is not available. Remove the link with: auth0 plugin dev unlink %s", id, typed, typed)
	}
}

// warnDamagedLinks warns, when a plugin runs in dev mode, that the file of the
// links could not be read. No link is registered then, so the plugin that runs is
// the installed one, and the author, who may have meant a linked build, would not
// see why. It is silent when the file is fine and when dev mode is off, as the file
// is not read then. A command for a machine gets no text on stderr, like the
// banner of a linked build.
func (c *cli) warnDamagedLinks(p *pluginCommand) {
	if c.devLinksErr == nil || c.wantsJSONError() {
		return
	}

	c.renderer.Warnf("%s cannot be used, so the linked builds are being ignored and the installed plugin %s runs. %s Repair the file, or delete it to start again with no links.",
		plugins.SafeText(c.devLinksPath), plugins.SafeText(p.id), plugins.SafeText(c.devLinksErr.Error()))
}

// pluginCommand is an installed plugin as the command tree sees it, or a plugin
// that an author linked from a local build.
type pluginCommand struct {
	cli *cli

	id      string
	version string

	// Link is set for a linked plugin, and is nil for an installed one. It is the
	// only thing that makes a run skip the checks of the files of an installed
	// plugin, see verify.
	link *devlink.Link

	// Scanned is what the pre-run hook made of the arguments of the command that
	// runs, for the run that follows it.
	scanned runner.Scanned
}

// newPluginCommand returns the command of a plugin, with a subcommand for each
// command of the manifest that is not the root command. A name of more than one
// word is a command below the command of its first words, see addCommands.
//
// Cobra does not read the flags of these commands. Everything after the name of
// the command goes to the pre-run hook, which takes out the flags of the CLI and
// leaves the rest for the plugin. The flags that the manifest declares are
// registered for help and completion only, and the CLI never checks them.
func newPluginCommand(cli *cli, rootCmd *cobra.Command, id string, manifest *plugins.Manifest) *cobra.Command {
	return buildPluginCommand(rootCmd, &pluginCommand{cli: cli, id: id, version: manifest.Version}, manifest)
}

// buildPluginCommand is newPluginCommand for a plugin command that is already
// made, which tells whether the plugin is installed or linked.
func buildPluginCommand(rootCmd *cobra.Command, p *pluginCommand, manifest *plugins.Manifest) *cobra.Command {
	cli, id := p.cli, p.id

	rootSpec := manifest.RootCommand()

	top := &cobra.Command{
		Use:                plugins.NameOf(id),
		Short:              plugins.SafeText(manifest.Description),
		Args:               cobra.ArbitraryArgs,
		DisableFlagParsing: true,
		Annotations:        pluginAnnotations(id, manifest.Version, nil, p.link != nil),
		PersistentPreRunE:  p.preRun,
	}

	top.SetUsageTemplate(pluginUsageTemplate())

	if rootSpec != nil {
		top.Short = plugins.SafeText(rootSpec.Description)
		top.Annotations = pluginAnnotations(id, manifest.Version, rootSpec, p.link != nil)
		top.Annotations[pluginRootAnnotation] = "true"
		top.RunE = func(cmd *cobra.Command, _ []string) error { return p.run(cmd, *rootSpec, nil) }

		addPluginFlags(top, cli, rootCmd, *rootSpec)
	} else {
		top.RunE = func(cmd *cobra.Command, _ []string) error { return p.namespace(cmd) }

		addPluginFlags(top, cli, rootCmd, plugins.Command{})
	}

	owned := ownedFlags(rootCmd)

	top.Long = pluginLong(id, manifest, rootSpec, owned)
	top.SetHelpFunc(p.helpFunc(pluginHelp{id: id, manifest: manifest, command: rootSpec, owned: owned}))

	p.addCommands(top, rootCmd, manifest, rootSpec)

	return top
}

// addCommands adds the commands of the manifest to the top command of the plugin
// as a tree, built from the words of their names: "scan secrets" is the command
// secrets of the command scan. A command can have commands below it and still
// run, and a name that no command of the manifest has but that is the start of the
// name of another one, such as "report" for "report show", becomes a command that
// only shows its help. Every command that runs has its own flags and scopes: the
// ones of a command are never the ones of the commands below it, or above it.
func (p *pluginCommand) addCommands(top, rootCmd *cobra.Command, manifest *plugins.Manifest, rootSpec *plugins.Command) {
	// The commands are keyed by their full name, and the top command by an empty
	// one. The commands of the manifest are all built before any is added, so that
	// a command that comes after the commands below it is found and not replaced
	// by a command that only shows its help.
	tree := map[string]*cobra.Command{"": top}
	declared := map[string]bool{}
	owned := ownedFlags(rootCmd)

	var specs []plugins.Command

	for _, spec := range manifest.Commands {
		if rootSpec != nil && spec.Name == rootSpec.Name {
			continue
		}

		words := strings.Fields(spec.Name)
		if len(words) == 0 {
			continue
		}

		sub := &cobra.Command{
			Use:                words[len(words)-1],
			Short:              plugins.SafeText(spec.Description),
			Long:               pluginLong(p.id, manifest, &spec, owned),
			Args:               cobra.ArbitraryArgs,
			DisableFlagParsing: true,
			Annotations:        pluginAnnotations(p.id, p.version, &spec, p.link != nil),
			// The plugin gets every word of the name of the command, as it would if
			// they were typed after the name of the plugin.
			RunE: func(cmd *cobra.Command, _ []string) error { return p.run(cmd, spec, words) },
		}

		sub.SetHelpFunc(p.helpFunc(pluginHelp{id: p.id, manifest: manifest, command: &spec, owned: owned}))

		addPluginFlags(sub, p.cli, rootCmd, spec)

		key := strings.Join(words, " ")
		tree[key] = sub
		declared[key] = true

		specs = append(specs, spec)
	}

	// Parent returns the command that the words belong under, and makes it when
	// the manifest has none for them.
	var parent func(words []string) *cobra.Command

	parent = func(words []string) *cobra.Command {
		key := strings.Join(words, " ")
		if found, ok := tree[key]; ok {
			return found
		}

		group := &cobra.Command{
			Use:                words[len(words)-1],
			Short:              "Commands of " + key,
			Long:               "This command only groups the commands below it. Run one of them.",
			Args:               cobra.ArbitraryArgs,
			DisableFlagParsing: true,
			Annotations:        pluginAnnotations(p.id, p.version, nil, p.link != nil),
			RunE:               func(cmd *cobra.Command, _ []string) error { return p.namespace(cmd) },
		}

		// A group shows its own long help. Without a help function of its own it
		// would get the one of the top command, which shows the help of the plugin.
		group.SetHelpFunc(func(cmd *cobra.Command, args []string) { parentHelpFunc(cmd)(cmd, args) })

		addPluginFlags(group, p.cli, rootCmd, plugins.Command{})

		tree[key] = group
		parent(words[:len(words)-1]).AddCommand(group)

		return group
	}

	for _, spec := range specs {
		words := strings.Fields(spec.Name)
		above := words[:len(words)-1]

		owner := parent(above)

		// A command that runs and has commands below it shows that it can run
		// without one, like the top command of a plugin that has a root command.
		if owner != top && declared[strings.Join(above, " ")] {
			owner.Annotations[pluginRootAnnotation] = "true"
		}

		owner.AddCommand(tree[strings.Join(words, " ")])
	}
}

// pluginAnnotations returns the annotations of a plugin command: it is a plugin
// command, it stays out of the generated docs while the feature is gated, the root
// pre-run hook does not log in for it, and the list of commands finds out about
// the plugin from pluginInfo. The spec is nil for the top command of a plugin that
// has no root command, which only groups the others. Linked is true for a command
// of a plugin that an author linked, and the list of commands says so.
func pluginAnnotations(id, version string, spec *plugins.Command, linked bool) map[string]string {
	annotations := map[string]string{
		pluginCommandAnnotation: "true",
		skipDocsAnnotation:      "true",
		skipAuthAnnotation:      "true",
	}

	info := pluginInfo{ID: id, Version: version, Linked: linked, Unavailable: pluginsDisabled()}

	if spec != nil {
		info.Interactive = spec.Interactive
		info.Timeout = plugins.SafeText(spec.Timeout)
		info.GracePeriod = plugins.SafeText(spec.GracePeriod)
		info.Output = &commandOutput{}

		if spec.Output != nil {
			*info.Output = commandOutput{JSON: spec.Output.JSON, CSV: spec.Output.CSV, AgentMode: spec.Output.AgentMode}
		}

		if spec.Permissions != nil && len(spec.Permissions.Scopes) > 0 {
			info.Scopes = scopeNames(spec.Permissions.Scopes)
		}

		info.ExitCodes = exitCodesOf(spec.ExitCodes)
	}

	if data, err := json.Marshal(info); err == nil {
		annotations[pluginInfoAnnotation] = string(data)
	}

	return annotations
}

// exitCodesOf returns the documented exit codes of a command for the list of
// commands: the meanings are cleaned the way the other text of the manifest is,
// and the codes are sorted. It returns nil when the command documents none.
func exitCodesOf(declared []plugins.ExitCode) []commandExitCode {
	if len(declared) == 0 {
		return nil
	}

	exitCodes := make([]commandExitCode, 0, len(declared))
	for _, exitCode := range declared {
		exitCodes = append(exitCodes, commandExitCode{Code: exitCode.Code, Meaning: plugins.SafeText(exitCode.Meaning)})
	}

	slices.SortStableFunc(exitCodes, func(a, b commandExitCode) int { return cmp.Compare(a.Code, b.Code) })

	return exitCodes
}

// pluginInfo is what the list of commands says about a command of a plugin, which
// is kept in an annotation of the command. The scopes, the output and whether it
// is interactive are those of the command that the call runs, and are not set for
// the top command of a plugin that has no root command.
type pluginInfo struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Linked  bool   `json:"linked,omitempty"`

	Scopes      []string       `json:"scopes,omitempty"`
	Interactive bool           `json:"interactive,omitempty"`
	Timeout     string         `json:"timeout,omitempty"`
	GracePeriod string         `json:"gracePeriod,omitempty"`
	Output      *commandOutput `json:"output,omitempty"`

	// Unavailable is true when plugins are turned off on this machine, see
	// pluginsDisabledEnv. The command is still listed and its help works, but it
	// cannot be run.
	Unavailable bool `json:"unavailable,omitempty"`

	// ExitCodes are the documented exit codes of the command, cleaned and sorted by
	// code. An annotation that cannot be decoded gives no information at all, so the
	// command is listed without exit codes.
	ExitCodes []commandExitCode `json:"exitCodes,omitempty"`
}

// pluginInfoOf returns the information about a command of a plugin, and reports
// false for every other command.
func pluginInfoOf(cmd *cobra.Command) (pluginInfo, bool) {
	var info pluginInfo

	data, ok := cmd.Annotations[pluginInfoAnnotation]
	if !ok || json.Unmarshal([]byte(data), &info) != nil {
		return pluginInfo{}, false
	}

	return info, true
}

// completePluginFlags completes the flags that the manifest declares, and the
// output flags that the command supports. The value of a flag is not completed.
//
// Cobra completes the flags of a command by itself, but it first looks for flags
// that are marked as required, and lists only those when it finds any. The CLI
// marks its own flags that way before a command runs, and that includes the
// completion command, so a flag of a plugin is left out whenever a flag of the CLI
// starts with what was typed. This adds the flags that cobra left out, and nothing
// else, so that no flag is listed twice.
func completePluginFlags(cmd *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if !strings.HasPrefix(toComplete, "-") {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	// This is the test that cobra makes for the flags of the CLI, see
	// completeRequireFlags in cobra.
	var onlyRequired bool

	cmd.InheritedFlags().VisitAll(func(flag *pflag.Flag) {
		_, required := flag.Annotations[cobra.BashCompOneRequiredFlag]

		onlyRequired = onlyRequired || (required && !flag.Changed && !flag.Hidden && flag.Deprecated == "" &&
			(strings.HasPrefix("--"+flag.Name, toComplete) || (flag.Shorthand != "" && strings.HasPrefix("-"+flag.Shorthand, toComplete))))
	})

	if !onlyRequired {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	var completions []string

	cmd.LocalFlags().VisitAll(func(flag *pflag.Flag) {
		if flag.Hidden || flag.Name == "help" || !strings.HasPrefix("--"+flag.Name, toComplete) {
			return
		}

		completions = append(completions, cobra.CompletionWithDesc("--"+flag.Name, flag.Usage))
	})

	return completions, cobra.ShellCompDirectiveNoFileComp
}

// addPluginFlags registers the flags of a command of the manifest, and the output
// flags, on the cobra command. They show in the help and in completion and are
// used for nothing else.
//
// The output flags that the command does not support are hidden. They are
// registered all the same, so that the pre-run hook sets every output flag the
// same way and the run can then refuse the ones that are not supported.
func addPluginFlags(cmd *cobra.Command, cli *cli, rootCmd *cobra.Command, spec plugins.Command) {
	cmd.Flags().BoolVar(&cli.json, "json", false, "Output in json format.")
	cmd.Flags().BoolVar(&cli.jsonCompact, "json-compact", false, "Output in compact json format.")
	cmd.Flags().BoolVar(&cli.csv, "csv", false, "Output in csv format.")

	output := plugins.Output{}
	if spec.Output != nil {
		output = *spec.Output
	}

	for name, supported := range map[string]bool{"json": output.JSON, "json-compact": output.JSON, "csv": output.CSV} {
		if !supported {
			_ = cmd.Flags().MarkHidden(name)
		}
	}

	enums := map[string][]string{}
	shorthands := map[string]string{}

	for _, flag := range spec.Flags {
		// The manifest cannot declare a flag of the CLI. This keeps a manifest that
		// slipped through from making pflag panic when the CLI starts.
		if cmd.Flags().Lookup(flag.Name) != nil || rootCmd.PersistentFlags().Lookup(flag.Name) != nil {
			continue
		}

		short := flag.Shorthand
		if len(short) != 1 || short == "h" || cmd.Flags().ShorthandLookup(short) != nil || rootCmd.PersistentFlags().ShorthandLookup(short) != nil {
			short = ""
		}

		description := plugins.SafeText(flag.Description)
		enum := safeValues(flag.Enum)
		usage := pluginFlagUsage(description, flag.Required, enum)

		switch flag.Type {
		case plugins.FlagTypeBool:
			cmd.Flags().BoolP(flag.Name, short, false, usage)
		case plugins.FlagTypeInt:
			cmd.Flags().IntP(flag.Name, short, 0, usage)
		case plugins.FlagTypeFloat:
			cmd.Flags().Float64P(flag.Name, short, 0, usage)
		case plugins.FlagTypeStringArray:
			cmd.Flags().StringArrayP(flag.Name, short, nil, usage)
		default:
			cmd.Flags().StringP(flag.Name, short, "", usage)
		}

		registered := cmd.Flags().Lookup(flag.Name)

		// The default is for the help and the agent schema only: pflag prints it
		// from DefValue. The value of the flag stays what it was, and Cobra never
		// reads the flags of these commands, so the plugin still gets only what the
		// user typed.
		if flag.Default != "" {
			registered.DefValue = plugins.SafeText(flag.Default)
		}

		_ = cmd.Flags().SetAnnotation(flag.Name, pluginFlagDescriptionAnnotation, []string{description})

		if flag.Required {
			_ = cmd.Flags().SetAnnotation(flag.Name, pluginFlagRequiredAnnotation, []string{"true"})
		}

		if len(enum) > 0 {
			_ = cmd.Flags().SetAnnotation(flag.Name, pluginFlagEnumAnnotation, enum)

			enums[flag.Name] = enum

			if short != "" {
				shorthands[short] = flag.Name
			}
		}
	}

	cmd.ValidArgsFunction = pluginCompletion(enums, shorthands)
}

// safeValues returns the values with the characters that must not be printed
// replaced, and nothing for no values.
func safeValues(values []string) []string {
	if len(values) == 0 {
		return nil
	}

	safe := make([]string, len(values))
	for i, value := range values {
		safe[i] = plugins.SafeText(value)
	}

	return safe
}

// pluginFlagUsage returns the usage text of a flag in the help: the description
// of the manifest, and then whether the flag is required and which values it
// takes. The help adds the default after it. A backquote would make pflag take the
// words between two of them as the name of the value, so it is not kept.
func pluginFlagUsage(description string, required bool, enum []string) string {
	usage := description

	if required {
		usage += " (required)"
	}

	if len(enum) > 0 {
		usage += " (one of: " + strings.ReplaceAll(strings.Join(enum, ", "), "`", "'") + ")"
	}

	return usage
}

// pluginCompletion is the completion of every command of a plugin. It completes
// the value of a flag that has allowed values, and then the flags that cobra left
// out, see completePluginFlags. Cobra does not read the flags of these commands,
// so it does not complete their values by itself: this is called for every word
// that is typed after the name of the command, and offers the values when the word
// before is the flag, or when the word is the flag with an equals sign. When there
// is nothing to offer, the words are the arguments of the plugin, which may be
// files, and the names of its flags and of its subcommands are not completed with
// files.
func pluginCompletion(enums map[string][]string, shorthands map[string]string) cobra.CompletionFunc {
	nameOf := func(word string) string {
		switch {
		case strings.HasPrefix(word, "--"):
			return word[2:]
		case len(word) == 2 && word[0] == '-':
			return shorthands[word[1:]]
		default:
			return ""
		}
	}

	return func(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
		// What the other completions of the command would be: the name of a flag
		// is not completed with files, and neither is the name of a subcommand.
		fallback := cobra.ShellCompDirectiveDefault
		if strings.HasPrefix(toComplete, "-") || (cmd.HasAvailableSubCommands() && len(args) == 0) {
			fallback = cobra.ShellCompDirectiveNoFileComp
		}

		if slices.Contains(args, "--") {
			return nil, fallback
		}

		var name string

		prefix := toComplete

		if flagWord, value, found := strings.Cut(toComplete, "="); found && strings.HasPrefix(flagWord, "-") {
			// Cobra gives the shell the values alone for a flag with an equals sign.
			name, prefix = nameOf(flagWord), value
		} else if !strings.HasPrefix(toComplete, "-") && len(args) > 0 && !strings.Contains(args[len(args)-1], "=") {
			name = nameOf(args[len(args)-1])
		}

		values, found := enums[name]
		if !found {
			if completions, _ := completePluginFlags(cmd, args, toComplete); len(completions) > 0 {
				return completions, cobra.ShellCompDirectiveNoFileComp
			}

			return nil, fallback
		}

		var offered []cobra.Completion

		for _, value := range values {
			if strings.HasPrefix(value, prefix) {
				offered = append(offered, value)
			}
		}

		return offered, cobra.ShellCompDirectiveNoFileComp
	}
}

// pluginUsageTemplate is the usage of a plugin command. The usage template of the
// root assumes core commands, which have an operation after the resource.
func pluginUsageTemplate() string {
	return fmt.Sprintf(`%s{{if .HasAvailableSubCommands}}{{if eq (index .Annotations "pluginRoot") "true"}}
  {{.UseLine}}{{end}}
  {{.CommandPath}} <command> [flags]{{else}}
  {{.UseLine}}{{end}}{{if .HasAvailableSubCommands}}

%s{{range .Commands}}{{if .IsAvailableCommand}}
  {{rpad .Name .NamePadding }} {{.Short}}{{end}}{{end}}{{end}}{{if .HasAvailableLocalFlags}}

%s
{{WrappedLocalFlagUsages . | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableInheritedFlags}}

%s
{{WrappedInheritedFlagUsages . | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableSubCommands}}

Use "{{.CommandPath}} <command> --help" for more information about a command.{{end}}
`,
		ansi.Bold("Usage:"),
		ansi.Bold("Available Commands:"),
		ansi.Bold("Flags:"),
		ansi.Bold("Global Flags:"),
	)
}

// pluginStyle styles the pieces of the help of a command of a plugin. The plain
// style leaves the text as it is, for the long help that the commands listing and
// the agent schema carry; the terminal style is the colors of the CLI, which the
// ansi package turns off with --no-color, in agent mode and when the output is not
// a terminal.
type pluginStyle struct {
	bold  func(string) string
	cyan  func(string) string
	faint func(string) string
}

var (
	plainPluginStyle    = pluginStyle{bold: asIs, cyan: asIs, faint: asIs}
	terminalPluginStyle = pluginStyle{bold: ansi.Bold, cyan: ansi.Cyan, faint: ansi.Faint}
)

func asIs(text string) string { return text }

// pluginHelp is what the help of a command of a plugin is made from. The command
// is nil for the top command of a plugin that has no root command, which only
// groups the others.
type pluginHelp struct {
	id       string
	manifest *plugins.Manifest
	command  *plugins.Command

	// Owned are the flags of the CLI that the arguments of the command are read
	// for, see ownedFlags.
	owned []runner.OwnedFlag
}

// pluginLong returns the long help of a command of a plugin, from its manifest, as
// plain text without wrapping: what it does, what it may do, how long it may run,
// and how its arguments are read. It is the text of the command for the commands
// listing and the agent schema. The help of the command itself shows the same
// pieces styled and wrapped to the terminal, see render.
func pluginLong(id string, manifest *plugins.Manifest, command *plugins.Command, owned []runner.OwnedFlag) string {
	return pluginHelp{id: id, manifest: manifest, command: command, owned: owned}.render(0, plainPluginStyle)
}

// render returns the help with the style and the wrapping of the width, which is 0
// for no wrapping. Everything that a plugin or its registry wrote goes through
// SafeText before it is wrapped or styled.
func (h pluginHelp) render(width int, style pluginStyle) string {
	var text strings.Builder

	if h.command == nil {
		text.WriteString(hangText(plugins.SafeText(h.manifest.Description), width, 0, asIs))
		text.WriteString("\n\n")
		text.WriteString(hangText("This plugin has no command of its own. Run one of the commands below.", width, 0, asIs))
	} else {
		text.WriteString(hangText(plugins.SafeText(h.command.Description), width, 0, asIs))
		text.WriteString("\n\n")
		text.WriteString(pluginFacts(h.command, width, style))

		if codes := pluginExitCodes(h.command, width, style); codes != "" {
			text.WriteString("\n\n")
			text.WriteString(codes)
		}
	}

	origin := fmt.Sprintf("This command comes from the plugin %s %s. It runs only on a tenant where you approved the permissions of the plugin: see them and approve them with `auth0 plugin approve %s`.", h.id, h.manifest.Version, plugins.NameOf(h.id))

	text.WriteString("\n\n")
	text.WriteString(hangText(origin, width, 0, style.faint))

	text.WriteString("\n\n")
	text.WriteString(pluginArgumentNotes(width, h.owned))

	return text.String()
}

// pluginArgumentNotes says how the CLI reads the arguments of a command of a
// plugin, as a list of three notes. The flags that the first one lists are the
// owned flags and the help flag, so the note follows the flags the CLI has.
func pluginArgumentNotes(width int, owned []runner.OwnedFlag) string {
	flags := make([]string, 0, len(owned)+1)
	for _, flag := range owned {
		flags = append(flags, "--"+flag.Name)
	}

	flags = append(flags, "--help")

	list := strings.Join(flags[:len(flags)-1], ", ")
	if len(flags) > 1 {
		list += " and "
	}

	list += flags[len(flags)-1]

	notes := []string{
		"The CLI reads its own flags (" + list + ") wherever they are.",
		"Every other argument goes to the plugin as it was typed. The CLI does not check the flags of the plugin.",
		"Everything after a bare -- goes to the plugin untouched. Type a subcommand directly after the name of the plugin.",
	}

	lines := make([]string, 0, len(notes))

	for _, note := range notes {
		lines = append(lines, "- "+hangText(note, width, 2, asIs))
	}

	return strings.Join(lines, "\n")
}

// hangText wraps text to the width, with every line after the first indented by
// the given number of spaces, and styles each line on its own so that a style
// never runs across a line break. The caller writes what comes before the first
// line.
func hangText(text string, width, indent int, style func(string) string) string {
	lines := strings.Split(plugins.Hang(text, width, indent), "\n")

	for i, line := range lines {
		if i == 0 {
			lines[i] = style(line)
		} else {
			lines[i] = line[:indent] + style(line[indent:])
		}
	}

	return strings.Join(lines, "\n")
}

// pluginFacts describes what a command of a plugin may do, in lines: the scopes,
// one on each line, then the timeout and the output it supports.
func pluginFacts(command *plugins.Command, width int, style pluginStyle) string {
	var lines []string

	label := func(name, value string) string {
		return style.bold(name) + " " + hangText(value, width, len(name)+1, asIs)
	}

	if command.Permissions != nil && len(command.Permissions.Scopes) > 0 {
		required := requiredScopeNames(command.Permissions.Scopes)

		lines = append(lines, style.bold("Management API scopes:"))

		for _, name := range scopeNames(command.Permissions.Scopes) {
			line := "  " + style.cyan(plugins.SafeText(name))
			if !slices.Contains(required, name) {
				line += " " + style.faint("(optional)")
			}

			lines = append(lines, line)
		}
	} else {
		lines = append(lines, label("Management API scopes:", "none, so it cannot call the Management API"))
	}

	timeout := "the default of the registry"

	switch {
	case command.Unlimited():
		timeout = "none, it can run with no time limit"
	case command.Timeout != "":
		timeout = plugins.SafeText(command.Timeout)
	}

	lines = append(lines, label("Timeout:", timeout))

	if command.GracePeriod != "" {
		lines = append(lines, label("Grace period:", plugins.SafeText(command.GracePeriod)+", the time the plugin gets to stop after Ctrl-C or SIGTERM before it is killed"))
	}

	if command.Interactive {
		lines = append(lines, label("Interactive:", "it needs a terminal, and does not run with --no-input or in agent mode."))
	}

	if output := command.Output; output != nil {
		var supported []string

		if output.JSON {
			supported = append(supported, "--json", "--json-compact")
		}

		if output.CSV {
			supported = append(supported, "--csv")
		}

		if output.AgentMode {
			supported = append(supported, "agent mode")
		}

		if len(supported) > 0 {
			lines = append(lines, label("Output:", strings.Join(supported, ", ")))
		}
	}

	return strings.Join(lines, "\n")
}

// pluginExitCodes returns the exit codes that a command documents, as a section
// of the help with a line for each code in the order of the codes, and nothing
// when it documents none. The codes are padded to the widest, so that the meanings
// line up, and a meaning hangs under itself when it wraps.
func pluginExitCodes(command *plugins.Command, width int, style pluginStyle) string {
	if len(command.ExitCodes) == 0 {
		return ""
	}

	codes := slices.Clone(command.ExitCodes)
	slices.SortStableFunc(codes, func(a, b plugins.ExitCode) int { return a.Code - b.Code })

	widest := 0
	for _, code := range codes {
		widest = max(widest, len(strconv.Itoa(code.Code)))
	}

	var text strings.Builder

	text.WriteString(style.bold("Exit codes:"))

	for _, code := range codes {
		number := strconv.Itoa(code.Code)
		padding := strings.Repeat(" ", widest-len(number))

		text.WriteString("\n  " + style.cyan(number) + padding + "  " + hangText(plugins.SafeText(code.Meaning), width, 2+widest+2, asIs))
	}

	return text.String()
}

// parentHelpFunc returns the help function that the first command above a
// command of a plugin has, which is the one of the root once the plugin is added
// to it, and the default of cobra for a tree that has no help function.
func parentHelpFunc(cmd *cobra.Command) func(*cobra.Command, []string) {
	parent := cmd.Parent()
	for parent != nil && parent.Annotations[pluginCommandAnnotation] != "" {
		parent = parent.Parent()
	}

	if parent == nil {
		return (&cobra.Command{}).HelpFunc()
	}

	return parent.HelpFunc()
}

// helpFunc returns the help function of a command of a plugin. It shows the long
// help styled and wrapped to the terminal that the help is written to, and leaves
// the rest of the help, the usage and the flags, to the help function of the
// root. The long help of the command itself stays the plain text. The JSON help
// of agent mode and of the JSON output flags is the root's too.
func (p *pluginCommand) helpFunc(help pluginHelp) func(cmd *cobra.Command, args []string) {
	return func(cmd *cobra.Command, args []string) {
		root := parentHelpFunc(cmd)

		if p.cli.wantsJSONHelp() {
			root(cmd, args)
			return
		}

		plain := cmd.Long
		cmd.Long = help.render(plugins.TextWidth(cmd.OutOrStdout()), terminalPluginStyle)

		defer func() { cmd.Long = plain }()

		root(cmd, args)
	}
}

// ownedFlags returns the flags that the CLI keeps for itself and takes out of
// the arguments of a plugin: the persistent flags of the root, which are a bool
// or a string, and the output flags. The list is read from the root command, so
// it follows the flags the CLI has.
func ownedFlags(root *cobra.Command) []runner.OwnedFlag {
	var owned []runner.OwnedFlag

	root.PersistentFlags().VisitAll(func(flag *pflag.Flag) {
		if kind := flag.Value.Type(); kind == "bool" || kind == "string" {
			owned = append(owned, runner.OwnedFlag{Name: flag.Name, Short: flag.Shorthand, Bool: kind == "bool"})
		}
	})

	for _, name := range pluginOutputFlags {
		owned = append(owned, runner.OwnedFlag{Name: name, Bool: true})
	}

	return owned
}

// preRun is the pre-run hook of every command of a plugin. Cobra did not read
// the flags, so it takes the flags of the CLI out of the arguments and applies
// them as cobra would have, and then runs the hook of the root, which does not
// log in for these commands.
func (p *pluginCommand) preRun(cmd *cobra.Command, args []string) error {
	// The second double dash that guardDoubleDash added is not the plugin's.
	if p.cli.doubleDashGuarded {
		if at := slices.Index(args, "--"); at >= 0 {
			args = slices.Delete(slices.Clone(args), at, at+1)
		}
	}

	// From here on the command is a plugin run, even when it fails before the
	// plugin is known, so that it never sends the event of a core command.
	p.cli.pluginRun = &pluginRunIdentity{id: p.id, linked: p.link != nil}

	scanned, err := runner.Scan(args, ownedFlags(cmd.Root()))
	if err != nil {
		return usageError{err: err}
	}

	p.scanned = scanned

	for name, value := range scanned.Values {
		flags := cmd.Flags()
		if cmd.Root().PersistentFlags().Lookup(name) != nil {
			flags = cmd.Root().PersistentFlags()
		}

		if err := flags.Set(name, value); err != nil {
			return usageError{err: err}
		}
	}

	_, p.cli.tenantExplicit = scanned.Values["tenant"]

	return cmd.Root().PersistentPreRunE(cmd, args)
}

// guardDoubleDash returns the arguments to give to cobra, so that everything after
// a bare "--" stays what the plugin gets and is never taken as a command. Cobra
// routes by the words it finds before a "--", but it takes the next argument as the
// value of a flag it does not know, and in "checkmate --unknownbool -- scan" that
// argument is the "--", so cobra would go on to route "scan" to the command scan. A
// second "--" put there is the value of that flag, and the one after it ends the
// words that name a command. The pre-run hook of the plugin command takes the
// extra one out again (see doubleDashGuarded). Nothing is changed unless cobra
// would route to a plugin command that the words before the "--" do not name.
func (c *cli) guardDoubleDash(rootCmd *cobra.Command, args []string) []string {
	c.doubleDashGuarded = false

	dash := slices.Index(args, "--")
	if dash <= 0 {
		return args
	}

	full, _, err := rootCmd.Find(args)
	if err != nil || full.Annotations[pluginCommandAnnotation] != "true" {
		return args
	}

	named, _, err := rootCmd.Find(args[:dash])
	if err != nil || named == full {
		return args
	}

	guarded := slices.Insert(slices.Clone(args), dash, "--")

	if routed, _, err := rootCmd.Find(guarded); err != nil || routed != named {
		return args
	}

	c.doubleDashGuarded = true

	return guarded
}

// checkSubcommandOrder refuses a call of a command that runs and has commands
// below it, the root command of a plugin or a command such as scan that has scan
// secrets below it, when it has the name of one of those commands among its
// arguments before a bare double dash. Cobra looks for the subcommand after the
// flags it knows. An unknown flag takes the next word as its value, so in
// "--flag scan" the word "scan" is not found as a subcommand and the root command
// runs with it, and a plugin could then run its scan command with the scopes of
// the root command. The call is refused, as it is not clear which command was
// meant. Only the commands directly below count, as the ones deeper down have a
// command between them and this one that the words would have to name first.
func (p *pluginCommand) checkSubcommandOrder(cmd *cobra.Command) error {
	for _, token := range p.scanned.Rest {
		if token == "--" {
			return nil
		}

		if !slices.ContainsFunc(cmd.Commands(), func(sub *cobra.Command) bool { return sub.Name() == token }) {
			continue
		}

		return usageError{
			err: fmt.Errorf("%q is a command of %s, but it comes after a flag, so it cannot be told from the value of that flag. "+
				"Type the command first (%s %s ...), write the value of the flag as --flag=value, or put the argument after --",
				token, cmd.CommandPath(), cmd.CommandPath(), token),
			reason: "plugin_ambiguous_subcommand",
		}
	}

	return nil
}

// namespace is what a command of a plugin that only groups other commands does,
// the top command of a plugin without a root command or a name such as report for
// "report show": it shows its help, or rejects an argument the way a group of
// core commands does. It runs nothing, so it needs no approval.
func (p *pluginCommand) namespace(cmd *cobra.Command) error {
	if p.scanned.Help || len(p.scanned.Rest) == 0 {
		return cmd.Help()
	}

	token := p.scanned.Rest[0]

	if strings.HasPrefix(token, "-") {
		return usageError{err: fmt.Errorf("unknown flag %q for %q", token, cmd.CommandPath())}
	}

	// A person gets the commands to choose from. The JSON error of a machine has
	// the suggestions, and text before it would not be JSON any more.
	if !p.cli.wantsJSONError() {
		fmt.Fprint(cmd.ErrOrStderr(), cmd.UsageString())
	}

	return unknownCommandError{token: token, parent: cmd.CommandPath(), suggestions: commandSuggestions(cmd, p.scanned.Rest)}
}

// run runs a command of the plugin. The checks come first, and every one of them
// fails closed: the plugin is run only when everything holds, in this order.
//
//  1. Plugins are not turned off on this machine.
//  2. The installed files are the ones that were installed (Store.Verify). For a
//     linked plugin there is nothing to compare with, so its manifest and
//     executable are read and checked as they are, and it needs dev mode.
//  3. The registry index is current enough, and does not revoke this version. A
//     linked plugin is not in the index, so it cannot be revoked, and it runs
//     against its dev policy instead of the registry index.
//  4. The command can run the way it was called: a terminal when it is
//     interactive, and the output it was asked for.
//  5. The tenant approved the permissions of the plugin.
//  6. Only then a session is opened, which can log in or refresh a token, and it
//     must be for the tenant that approved.
//
// The plugin gets the scopes of the command that was called, not of the whole
// plugin. Verify and the start of the process cannot be one step: the files are
// hashed, and the runner then starts what is at the path. A process of the same
// user that can write there in between could swap the file, which the
// permissions that Verify checks make hard but do not rule out. Verify is
// repeated after the session is open, as that can take as long as a person needs
// to log in. For a linked plugin that second check reads the manifest again and
// compares its permissions with the ones that were approved, so that a build that
// is edited in between cannot run with more than the person approved.
func (p *pluginCommand) run(cmd *cobra.Command, spec plugins.Command, lead []string) error {
	if p.scanned.Help {
		return cmd.Help()
	}

	// A command that has commands below it can be mixed up with them. A command
	// that has none has nothing to check.
	if cmd.HasSubCommands() {
		if err := p.checkSubcommandOrder(cmd); err != nil {
			return err
		}
	}

	c := p.cli
	ctx := cmd.Context()

	if err := checkPluginsEnabled(cmd); err != nil {
		return err
	}

	if err := checkPluginTenantFlag(cmd, c); err != nil {
		return err
	}

	c.warnDamagedLinks(p)

	svc, err := c.getPlugins()
	if err != nil {
		return err
	}

	if err := svc.usePins(); err != nil {
		return err
	}

	verified, err := p.verify(svc)
	if err != nil {
		return err
	}

	// The plugin and its version are known now. A run that got this far is counted,
	// unless the plugin is linked, see trackPluginRun.
	c.pluginRun = &pluginRunIdentity{id: p.id, version: verified.Version, linked: p.link != nil}

	if p.link != nil && !c.wantsJSONError() {
		c.renderer.Warnf("%s", linkedBanner(p.id, verified.Version, verified.Dir))
	}

	command, ok := commandOf(verified.Manifest, spec.Name)
	if !ok {
		return validationError{
			err:    fmt.Errorf("%s %s has no command %q any more. Run it again", p.id, verified.Version, spec.Name),
			reason: "plugin_command_missing",
		}
	}

	// The CLI may have changed since the plugin was installed, so the engines of the
	// installed version are checked on every run, before anyone logs in. A linked
	// build is not held to them, as it is in no registry.
	if p.link == nil {
		if err := store.CheckEngines(p.id, verified.Version, verified.Manifest.Engines, svc.store.CLIVersion); err != nil {
			if _, unmet := errors.AsType[*store.EnginesError](err); unmet {
				err = fmt.Errorf("%w Use a version of the auth0 CLI in that range, or look for another version of the plugin with: auth0 plugin update %s", err, plugins.NameOf(p.id))
			}

			return validationError{err: err, reason: "plugin_engines_unmet"}
		}
	}

	// A linked build is in no registry, so the rules it runs against come from its
	// dev policy and the registry is not asked.
	var index *registry.Index
	if p.link != nil {
		index, err = p.devIndex(verified)
	} else {
		index, err = p.loadIndex(ctx, svc, verified.Version)
	}

	if err != nil {
		return err
	}

	if err := p.checkRevoked(index, verified.Version); err != nil {
		return err
	}

	if err := p.checkCall(cmd, svc, command); err != nil {
		return err
	}

	tenant := pluginTenant(c)

	if err := p.checkApproval(svc, tenant, verified); err != nil {
		return err
	}

	// The timeout is read again from the second check, below. Reading it here
	// refuses a command whose timeout is not usable before anyone logs in.
	if _, err := pluginTimeout(command, index); err != nil {
		return err
	}

	login := svc.login
	if login == nil {
		login = func(ctx context.Context, c *cli) error { return c.setupWithAuthentication(ctx) }
	}

	if err := login(ctx, c); err != nil {
		return err
	}

	if !strings.EqualFold(c.sessionDomain, tenant) {
		return authError{
			err:    fmt.Errorf("the session is for %s, but %s is approved for %s. Use --tenant %s to run it there, or approve it for %s with: %s", c.sessionDomain, plugins.NameOf(p.id), tenant, tenant, c.sessionDomain, approveCommand(p.id, c.sessionDomain)),
			reason: "plugin_tenant_mismatch",
		}
	}

	session, err := c.newPluginSession()
	if err != nil {
		return err
	}

	again, err := p.verify(svc)
	if err != nil {
		return err
	}

	if again.Version != verified.Version || again.PermissionsHash != verified.PermissionsHash ||
		again.Bin != verified.Bin || again.Dir != verified.Dir || again.ManifestPath != verified.ManifestPath {
		return validationError{err: fmt.Errorf("%s changed while the session was opened. Run it again", p.id), reason: "plugin_changed"}
	}

	// What runs is what the second check found, so the command is taken from its
	// manifest and not from the first one.
	command, ok = commandOf(again.Manifest, spec.Name)
	if !ok {
		return validationError{
			err:    fmt.Errorf("%s %s has no command %q any more. Run it again", p.id, again.Version, spec.Name),
			reason: "plugin_command_missing",
		}
	}

	if err := p.checkCall(cmd, svc, command); err != nil {
		return err
	}

	timeout, err := pluginTimeout(command, index)
	if err != nil {
		return err
	}

	// A session that cannot be renewed may end before the plugin does. The run goes
	// on, because the plugin may not need the session for as long as it may run.
	note := sessionLifetimeNote(session.expiresAt, time.Now(), timeout)
	if note != "" {
		c.renderer.Warnf("%s", note)
	}

	policy, err := proxy.NewPolicy(index)
	if err != nil {
		return err
	}

	// The fields that the invoked command asked to keep are kept for this run
	// only. The secrets of the other commands of the plugin are not.
	policy, err = p.keepSecrets(policy, command)
	if err != nil {
		return err
	}

	// From here on an interrupt stops the plugin and the proxy before the CLI exits.
	release := holdInterrupt(ctx)
	defer release()

	// SIGHUP, which a terminal sends when it is closed, stops a plugin that runs in
	// its own process group, as it would not get the signal from the terminal.
	// A second Ctrl-C does not wait for this: the CLI kills the plugins that are
	// running with runner.KillAll and exits at once.
	runCtx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	// Optional scopes are allowed as well. A call that needs one the session was
	// not granted is answered by the API with insufficient_scope.
	var scopes []string
	if command.Permissions != nil {
		scopes = scopeNames(command.Permissions.Scopes)
	}

	// The plugin is told which of its own scopes the session has, when that is
	// known, and nothing about the other scopes of the user.
	granted, grantedKnown := grantedScopes(runCtx, session, scopes)

	cfg := proxy.Config{PluginID: p.id, Domain: tenant, Tokens: session, Policy: policy, Scopes: scopes, Transport: svc.transport, LongRun: command.Unlimited()}
	if p.link != nil {
		cfg.DevPolicyFile = devpolicy.PathFor(p.link.Path, p.link.Policy)
	}

	// The proxy does not stop with the run context. An interrupt, SIGTERM or SIGHUP
	// asks the plugin to stop, and it gets its grace period for that, in which it
	// may still call the API to save its work. The proxy is closed after the
	// runner has returned, by the deferred Close below.
	gate, err := proxy.Start(context.WithoutCancel(runCtx), cfg)
	if err != nil {
		return err
	}

	defer gate.Close()

	err = runner.Run(runCtx, runner.Spec{
		Bin:         again.Bin,
		Args:        slices.Concat(lead, p.scanned.Rest),
		Env:         environment(cmd, command, tenant, gate.Env(), granted, grantedKnown),
		Timeout:     timeout,
		Grace:       command.Grace(),
		Stdin:       cmd.InOrStdin(),
		Stdout:      cmd.OutOrStdout(),
		Stderr:      cmd.ErrOrStderr(),
		Interactive: command.Interactive,
	})

	// In agent mode the renderer prints nothing, and a failed run carries the
	// summary in its error instead.
	if summary := warningSummary(gate, c.renderer.MessageWriter); summary != "" {
		c.renderer.Warnf("%s", summary)
	}

	if err != nil {
		failed := p.failure(err, again.Version, gate.DeniedCalls())

		// In agent mode the renderer printed nothing, so the note goes with the error.
		if note != "" && c.agentMode {
			return withNote(failed, note)
		}

		return failed
	}

	// The hint compares the version that is installed with the registry. A linked
	// build is not installed.
	if p.link == nil {
		p.hintUpdate(svc, index, again.Version)
	}

	return nil
}

// sessionLifetimeNote returns the warning for a run that may outlast a login
// session that cannot be renewed, or an empty string when there is nothing to say:
// the end of the session is not known, which is the case for a session that can be
// renewed, or the session lasts longer than the command may run. A timeout of 0 is
// no time limit, and then the session can always end while the plugin runs.
func sessionLifetimeNote(expiresAt, now time.Time, timeout time.Duration) string {
	if expiresAt.IsZero() {
		return ""
	}

	remaining := expiresAt.Sub(now)

	switch {
	case remaining <= 0:
		return ""
	case timeout == 0:
		return fmt.Sprintf("The login session ends in %s and cannot be renewed while the plugin runs. This command has no time limit, so the session can end during the run, and the plugin then gets a session_expired error. To start with a new session, run: auth0 login", shortDuration(remaining))
	case remaining < timeout:
		return fmt.Sprintf("The login session ends in %s and cannot be renewed while the plugin runs. This command may run for %s, so the session can end during the run, and the plugin then gets a session_expired error. To start with a new session, run: auth0 login", shortDuration(remaining), shortDuration(timeout))
	}

	return ""
}

// shortDuration returns a duration as 2h, 1h30m, 5m or 30s: rounded to minutes
// from a minute on, and to seconds below it.
func shortDuration(d time.Duration) string {
	if d.Round(time.Second) < time.Minute {
		return d.Round(time.Second).String()
	}

	d = d.Round(time.Minute)

	hours, minutes := int(d/time.Hour), int(d%time.Hour/time.Minute)

	switch {
	case hours > 0 && minutes > 0:
		return fmt.Sprintf("%dh%dm", hours, minutes)
	case hours > 0:
		return fmt.Sprintf("%dh", hours)
	}

	return fmt.Sprintf("%dm", minutes)
}

// withNote adds a sentence to the message of a failed run of a plugin, and returns
// any other error as it is.
func withNote(err error, note string) error {
	failed, ok := errors.AsType[pluginError](err)
	if !ok {
		return err
	}

	failed.err = fmt.Errorf("%w. %s", failed.err, note)

	return failed
}

// summarizer is what the proxy has to say about the calls it denied.
type summarizer interface {
	SummaryAt(width int) string
}

// warningSummary returns the summary of the denied calls for the warning that
// ends a run. It is wrapped to the terminal that the warning goes to, less the
// prefix of the warning. The lines after the first are indented under the text of
// the first, because Warnf prefixes only the first line.
func warningSummary(gate summarizer, w io.Writer) string {
	width := plugins.TextWidth(w)
	if width > 0 {
		width -= warnPrefixCells
	}

	return strings.ReplaceAll(gate.SummaryAt(width), "\n", "\n"+strings.Repeat(" ", warnPrefixCells))
}

// keepSecrets returns the policy with the secret fields that the command asked to
// keep, and the policy itself when it asked for none. The manifest and the index
// are checked when the plugin is installed, so a path that cannot be kept is not
// expected here, and the run does not start when there is one. The error names
// the plugin and the command and not the path.
func (p *pluginCommand) keepSecrets(policy *proxy.Policy, command plugins.Command) (*proxy.Policy, error) {
	if command.Permissions == nil || len(command.Permissions.Secrets) == 0 {
		return policy, nil
	}

	paths := make([]string, 0, len(command.Permissions.Secrets))
	for _, secret := range command.Permissions.Secrets {
		paths = append(paths, secret.Path)
	}

	kept, err := policy.KeepSecrets(paths)
	if err != nil {
		return nil, validationError{
			err:    fmt.Errorf("%s was not run, because the secret fields that the command %q asks to keep are not valid: %w", plugins.NameOf(p.id), command.Name, err),
			reason: "plugin_secret_invalid",
		}
	}

	return kept, nil
}

// verify checks the installed files of the plugin against the lockfile. For a
// linked plugin it reads the build instead, see verifyLinked.
func (p *pluginCommand) verify(svc *pluginService) (store.Verified, error) {
	if p.link != nil {
		return p.verifyLinked()
	}

	verified, err := svc.store.Verify(p.id)
	if err == nil {
		return verified, nil
	}

	if _, failed := errors.AsType[*store.VerificationError](err); failed {
		return store.Verified{}, validationError{err: err, reason: "plugin_verification_failed"}
	}

	return store.Verified{}, err
}

// verifyLinked is verify for a linked plugin, and the one place where a plugin
// runs without Store.Verify. It needs dev mode. The manifest is read and validated
// as it is on disk now, it must be for this plugin, and the executable must exist
// and be a regular file that can be run. Nothing is hashed, because a build
// changes all the time, and nothing is compared with a lockfile. The permissions
// hash is that of the manifest just read, which the caller compares with the
// approval, and again after the session is open.
func (p *pluginCommand) verifyLinked() (store.Verified, error) {
	if err := requirePluginDevMode(); err != nil {
		return store.Verified{}, err
	}

	build, err := p.link.Open(p.id)
	if err != nil {
		return store.Verified{}, unusableLink(p.id, *p.link, err)
	}

	return verifiedLinked(build), nil
}

// commandOf returns the command of the manifest with the given name.
func commandOf(manifest *plugins.Manifest, name string) (plugins.Command, bool) {
	n := slices.IndexFunc(manifest.Commands, func(c plugins.Command) bool { return c.Name == name })
	if n < 0 {
		return plugins.Command{}, false
	}

	return manifest.Commands[n], true
}

// loadIndex returns the registry index that the plugin runs against. A plugin
// runs only with an index that was verified and has not expired, and whose age is
// within the grace of its policy. An index that is due for a refresh is
// refreshed for a few seconds, and when that fails the saved copy is used with a
// warning, as long as it is still good enough.
func (p *pluginCommand) loadIndex(ctx context.Context, svc *pluginService, version string) (*registry.Index, error) {
	unusable := func(why error) error {
		if errors.Is(why, registry.ErrNoTrustedKeys) {
			return noRegistryRootError(why)
		}

		return validationError{
			err:    fmt.Errorf("%s %s was not run, because the registry index cannot be trusted: %w. Reconnect and run: auth0 plugin search", plugins.NameOf(p.id), version, why),
			reason: "plugin_registry_unavailable",
		}
	}

	index, status, err := svc.client.Load(ctx)

	// A saved index that is due for a refresh is refreshed. So is one that cannot be
	// used as it is, because it expired, is older than one that was accepted before,
	// fails its signature, cannot be read or is not there: a registry that can be reached may have
	// a new one, and a person who is online would otherwise be told to reconnect.
	// When the refresh fails, the error says why the run was refused.
	if (err == nil && status.Stale) || errors.Is(err, registry.ErrExpired) || errors.Is(err, registry.ErrRollback) ||
		errors.Is(err, registry.ErrSignatureInvalid) || errors.Is(err, registry.ErrNotCached) ||
		errors.Is(err, registry.ErrInvalidIndex) || errors.Is(err, registry.ErrUnsupportedFormat) {
		fresh, cancel := context.WithTimeout(ctx, pluginRefreshTimeout)
		index, status, err = svc.client.EnsureFresh(fresh)

		cancel()
	}

	if err != nil {
		return nil, unusable(err)
	}

	if !status.Runnable {
		return nil, unusable(errors.New(strings.TrimRight(status.Warning, ". ")))
	}

	if status.Warning != "" && !p.cli.wantsJSONError() {
		p.cli.renderer.Warnf("%s", status.Warning)
	}

	return index, nil
}

// devIndex returns the index that a linked build runs against, made from its dev
// policy: the scope rules and secret fields that the proxy enforces, and nothing
// else. It is not signed, and it is read only for a linked build, which needs dev
// mode. A build with no dev policy, or with one that cannot be used, does not run,
// and there is no fallback to a looser policy.
func (p *pluginCommand) devIndex(verified store.Verified) (*registry.Index, error) {
	path := devpolicy.PathFor(p.link.Path, p.link.Policy)

	refuse := func(reason string, err error) error {
		return validationError{
			err:    fmt.Errorf("%s %s was not run, because its dev policy cannot be used: %w", plugins.NameOf(p.id), plugins.SafeText(verified.Version), err),
			reason: reason,
		}
	}

	file, err := devpolicy.Load(path)
	if errors.Is(err, devpolicy.ErrMissing) {
		return nil, refuse("plugin_dev_policy_missing", err)
	}

	if err != nil {
		return nil, refuse("plugin_dev_policy_invalid", err)
	}

	index, err := file.Index()
	if err != nil {
		return nil, refuse("plugin_dev_policy_invalid", err)
	}

	// The approval covers the exact bytes of the dev policy. The file that was just
	// read must be the one that the checks of the run saw, or it changed in between
	// and the rules in hand were never approved.
	if devpolicy.ConsentHash(verified.Manifest.PermissionsHash(), file) != verified.PermissionsHash {
		return nil, validationError{
			err:    fmt.Errorf("%s changed while the plugin was starting. Run it again", plugins.SafeText(filepath.Base(path))),
			reason: "plugin_changed",
		}
	}

	if !p.cli.wantsJSONError() {
		p.cli.renderer.Warnf("Using the dev policy at %s. It is not signed and applies to this linked build only.", plugins.SafeText(path))
	}

	return index, nil
}

// checkRevoked fails when the registry revoked this version of the plugin. A
// linked build is not in the index, so there is nothing to revoke.
func (p *pluginCommand) checkRevoked(index *registry.Index, version string) error {
	if p.link != nil {
		return nil
	}

	revocation, revoked := index.Revoked(p.id, version)
	if !revoked {
		return nil
	}

	return validationError{
		err: fmt.Errorf("%s %s was revoked: %s. Run: auth0 plugin update %s",
			plugins.NameOf(p.id), version, strings.TrimRight(plugins.SafeText(revocation.Reason), ". "), plugins.NameOf(p.id)),
		reason: "plugin_revoked",
	}
}

// checkCall refuses a command that cannot run the way it was called: an
// interactive command needs a person at a terminal, and the output flags and
// agent mode need the matching declaration in the manifest.
func (p *pluginCommand) checkCall(cmd *cobra.Command, svc *pluginService, command plugins.Command) error {
	c := p.cli
	name := cmd.CommandPath()

	if command.Interactive && (c.agentMode || c.noInput || !svc.canPrompt(cmd)) {
		return usageError{
			err:    fmt.Errorf("%s is interactive, so it needs a terminal. It cannot run in agent mode, with --no-input, or when input or output is not a terminal", name),
			reason: "plugin_interactive",
		}
	}

	output := plugins.Output{}
	if command.Output != nil {
		output = *command.Output
	}

	unsupported := func(flag, declaration string) error {
		return usageError{
			err:    fmt.Errorf("%s does not support %s, because its manifest does not declare %s", name, flag, declaration),
			reason: "plugin_output_unsupported",
		}
	}

	// Cobra checks this for the commands of the CLI, but it does not read the flags
	// of a plugin command, so it is checked here, before anything else is.
	var formats []string

	for _, name := range pluginOutputFlags {
		if p.scanned.Values[name] == "true" {
			formats = append(formats, name)
		}
	}

	if len(formats) > 1 {
		return usageError{
			err: fmt.Errorf("if any flags in the group [%s] are set none of the others can be; [%s] were all set",
				strings.Join(pluginOutputFlags[:], " "), strings.Join(formats, " ")),
			reason: "plugin_output_conflict",
		}
	}

	for _, flag := range []struct {
		name        string
		declaration string
		supported   bool
	}{
		{"json", "output.json", output.JSON},
		{"json-compact", "output.json", output.JSON},
		{"csv", "output.csv", output.CSV},
	} {
		if p.scanned.Values[flag.name] == "true" && !flag.supported {
			return unsupported("--"+flag.name, flag.declaration)
		}
	}

	if c.agentMode && !output.AgentMode {
		return unsupported("agent mode (turn it off with --agent-mode=false)", "output.agentMode")
	}

	return nil
}

// checkApproval fails unless the permissions of the plugin are approved for the
// tenant, by a recorded approval or by a pin. A damaged approvals file is an
// error and is never read as no approvals.
func (p *pluginCommand) checkApproval(svc *pluginService, tenant string, verified store.Verified) error {
	if tenant == "" {
		return validationError{err: errPluginNoTenant, reason: "plugin_no_tenant"}
	}

	err := svc.approvals.Check(tenant, p.id, verified.PermissionsHash)

	if _, notApproved := errors.AsType[*approvals.NotApprovedError](err); notApproved {
		if p.link != nil {
			err = fmt.Errorf("%w. A linked plugin needs a new approval when its permissions or its %s change. Approving a linked build replaces the approval of an installed copy of the same plugin on this tenant", err, devpolicy.FileName)
		}

		return validationError{err: err, reason: "plugin_not_approved"}
	}

	if errors.Is(err, approvals.ErrDamaged) {
		return validationError{err: err, reason: "plugin_approvals_damaged"}
	}

	if err != nil {
		return validationError{err: err, reason: "plugin_approval_check"}
	}

	return nil
}

// pluginTimeout returns how long the command may run: its own timeout, or the
// default of the registry. A command that declares no time limit gets 0, which
// the runner reads as no timer. A value that is not a timeout is an error rather
// than no limit.
func pluginTimeout(command plugins.Command, index *registry.Index) (time.Duration, error) {
	if command.Unlimited() {
		return 0, nil
	}

	value := command.Timeout
	if value == "" {
		value = index.Policy.WithDefaults().DefaultTimeout
	}

	if err := plugins.CheckTimeout(value); err != nil {
		return 0, validationError{err: fmt.Errorf("the timeout of %s is not usable: %w", command.Name, err), reason: "plugin_timeout_invalid"}
	}

	timeout, _ := time.ParseDuration(value)

	return timeout, nil
}

// environment returns the environment of the plugin, and nothing else is
// inherited: a short allowlist of the environment of the user, the variables
// that the command declared, the proxy, and the CLI-owned flags. The variables of
// the CLI itself, which start with AUTH0_, are never passed on, even when the
// command declared them. The granted scopes are the scopes of the command that the
// session has, and are known or not: when they are not known the variable is not
// set at all, and when they are known but there are none it is set and empty. The
// loopback addresses are always exempt from the proxy of the user, so a plugin
// behind a corporate proxy still reaches the proxy of the CLI directly. The
// environment of the proxy of the CLI is proxyEnv.
func environment(cmd *cobra.Command, command plugins.Command, tenant string, proxyEnv []string, granted []string, grantedKnown bool) []string {
	var declared []string
	if command.Permissions != nil {
		for _, variable := range command.Permissions.Env {
			declared = append(declared, variable.Name)
		}
	}

	owned := map[string]string{}

	for _, flag := range ownedFlags(cmd.Root()) {
		if found := cmd.Flags().Lookup(flag.Name); found != nil {
			owned[flag.Name] = found.Value.String()
		}
	}

	owned["tenant"] = tenant

	plugin := runner.PluginVars(owned)
	if grantedKnown {
		plugin = append(plugin, grantedScopesVariable+"="+strings.Join(granted, " "))
	}

	return runner.Env(runtime.GOOS, runner.EnvSources{
		Base:           runner.BaseEnv(os.Getenv, runtime.GOOS),
		Declared:       runner.DeclaredEnv(declared, os.Getenv),
		Proxy:          proxyEnv,
		Plugin:         plugin,
		ExemptLoopback: true,
	})
}

// failure turns how the plugin ended into the error of the command. The plugin
// did not end well: err is not nil. The version is the one that was verified for
// this run, which is the one that ran. The denied calls are those of the proxy of
// the run, which has ended, and go into the details of the error.
func (p *pluginCommand) failure(err error, version string, denied []proxy.DeniedCall) error {
	name := plugins.NameOf(p.id)
	failed := pluginError{err: err, pluginID: p.id, version: version, deniedCalls: denied}

	// A run that was started always lists its denied calls, even none.
	if failed.deniedCalls == nil {
		failed.deniedCalls = []proxy.DeniedCall{}
	}

	if exit, ok := errors.AsType[*runner.ExitError](err); ok {
		failed.reason, failed.exitCode = "plugin_exit", exit.Code
		failed.err = fmt.Errorf("%s %s exited with code %d", name, version, exit.Code)

		return failed
	}

	if timeout, ok := errors.AsType[*runner.TimeoutError](err); ok {
		failed.reason = "plugin_timeout"
		failed.err = fmt.Errorf("%s %s did not finish within %s and was stopped", name, version, timeout.After)

		return failed
	}

	if _, ok := errors.AsType[*runner.InterruptedError](err); ok {
		failed.reason = "plugin_interrupted"
		failed.err = fmt.Errorf("%s %s was interrupted", name, version)

		return failed
	}

	failed.reason = "plugin_start_failed"
	failed.err = fmt.Errorf("%s %s could not be run: %w", name, version, err)

	return failed
}

// pluginSession is the session of a plugin run as the proxy sees it. It holds the
// access token that setupWithAuthentication resolved, and can renew it where the
// session allows. The token is never printed or logged.
type pluginSession struct {
	mu    sync.RWMutex
	token string

	// Renew gets a new token, or is nil when the session cannot be renewed
	// without the user.
	renew func(ctx context.Context) (string, error)

	// Renewing lets one renewal run at a time, and lets a caller give up on
	// waiting for it when its context ends.
	renewing chan struct{}

	// ExpiresAt is when a session that cannot be renewed ends, and is the zero
	// time when the session can be renewed or when the end is not known.
	expiresAt time.Time
}

// newPluginSession returns the session that setupWithAuthentication opened. A
// session logged in with a user, and a token given in AUTH0_API_TOKEN, cannot be
// renewed silently. A client credentials login, saved or from the environment,
// can.
func (c *cli) newPluginSession() (*pluginSession, error) {
	if c.accessToken == "" {
		return nil, authError{err: errors.New("there is no session to run the plugin with. Run: auth0 login"), reason: "plugin_session_unavailable"}
	}

	session := &pluginSession{token: c.accessToken, renewing: make(chan struct{}, 1)}

	domain := c.sessionDomain

	if envAuthEnabled(os.Getenv) {
		apiToken := strings.TrimSpace(os.Getenv(envAPIToken))
		clientID := strings.TrimSpace(os.Getenv(envClientID))
		clientSecret := strings.TrimSpace(os.Getenv(envClientSecret))

		if apiToken == "" && clientID != "" && clientSecret != "" {
			session.renew = func(ctx context.Context) (string, error) {
				return c.resolveEnvAccessToken(ctx, domain, "", clientID, clientSecret)
			}
		}

		return session, nil
	}

	tenant, err := c.Config.GetTenant(domain)
	if err != nil {
		return nil, authError{err: err, reason: "plugin_session_unavailable"}
	}

	if tenant.IsAuthenticatedWithClientCredentials() {
		session.renew = c.savedCredentialsRenewal(tenant, func(ctx context.Context, tenant *config.Tenant) error {
			return tenant.FetchAccessToken(ctx)
		})
	} else {
		session.expiresAt = tenant.ExpiresAt
	}

	return session, nil
}

// savedCredentialsRenewal returns how to renew the token of a tenant that is
// logged in with client credentials: it gets a new token with the saved secret
// and saves it, as setupWithAuthentication does when the token has expired.
//
// The renewal runs on a goroutine of the proxy while the run goes on, so other
// commands may have changed the config file since this run read it. Only the
// token of this tenant is saved, with Config.UpdateTenantToken, and not the whole
// config that this run holds. When the tenant logged out or logged in as someone
// else in the meantime, also while the token was fetched, the keyring and the
// config are left alone and the plugin gets session_expired.
func (c *cli) savedCredentialsRenewal(tenant config.Tenant, fetch func(ctx context.Context, tenant *config.Tenant) error) func(ctx context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		if err := c.Config.EnsureLoginOnDisk(tenant); err != nil {
			return "", renewalConfigError(tenant.Domain, err)
		}

		if err := fetch(ctx, &tenant); err != nil {
			return "", authError{err: fmt.Errorf("failed to fetch access token using client credentials: %w", err), reason: "credentials_refresh_failed"}
		}

		token := tenant.AccessToken

		if err := c.Config.EnsureLoginOnDisk(tenant); err != nil {
			return "", renewalConfigError(tenant.Domain, err)
		}

		tenant.StoreAccessToken()

		if err := c.Config.UpdateTenantToken(tenant); err != nil {
			return "", renewalConfigError(tenant.Domain, err)
		}

		return token, nil
	}
}

// renewalConfigError is the error of a renewal that could not use the config
// file. A tenant that is no longer in the file logged out, and only the user can
// start a session again, so the proxy is told to answer session_expired.
func renewalConfigError(domain string, err error) error {
	if errors.Is(err, config.ErrTenantNotFound) {
		return fmt.Errorf("%w (%s is no longer logged in)", proxy.ErrReloginRequired, domain)
	}

	return configPersistError(err)
}

// Token returns the current access token.
func (s *pluginSession) Token(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.token, nil
}

// Refresh gets a new access token after the current one was rejected. It returns
// proxy.ErrReloginRequired for a session that only the user can renew.
func (s *pluginSession) Refresh(ctx context.Context) (string, error) {
	if s.renew == nil {
		return "", proxy.ErrReloginRequired
	}

	select {
	case s.renewing <- struct{}{}:
		defer func() { <-s.renewing }()
	case <-ctx.Done():
		return "", ctx.Err()
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}

	token, err := s.renew(ctx)
	if err != nil {
		return "", err
	}

	s.mu.Lock()
	s.token = token
	s.mu.Unlock()

	return token, nil
}
