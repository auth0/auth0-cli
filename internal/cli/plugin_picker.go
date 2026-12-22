package cli

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/auth0/auth0-cli/internal/plugins"
	"github.com/auth0/auth0-cli/internal/plugins/devlink"
	"github.com/auth0/auth0-cli/internal/plugins/registry"
	"github.com/auth0/auth0-cli/internal/plugins/store"
)

// pickerDescriptionRunes is the longest description that a picker line shows.
const pickerDescriptionRunes = 60

// pluginChoice is one line of a plugin picker, and the ID of the plugin that it
// stands for.
type pluginChoice struct {
	label string
	id    string
}

// canPick reports whether a picker can be shown: a person can answer at the
// terminal of the command and the CLI is not in agent mode. Everything else gets
// an error that says what to give instead.
func (s *pluginService) canPick(cmd *cobra.Command, cli *cli) bool {
	return !cli.agentMode && s.canPrompt(cmd)
}

// pick shows the labels and returns the one that the person chose. When no hook
// is set, the select prompt of the CLI is used.
func (s *pluginService) pick(labels []string) (string, error) {
	if s.picker != nil {
		return s.picker(labels)
	}

	var chosen string

	argument := &Argument{Name: "plugin", Help: "Choose a plugin. Type to filter the list."}
	if err := _select(argument, &chosen, labels, nil, false); err != nil {
		return "", err
	}

	return chosen, nil
}

// pickPluginRef lets the person choose one of the choices, and returns the
// reference of the plugin without a version. It reports false, without an error,
// when there is nothing to choose from, after the empty message was printed.
func pickPluginRef(cli *cli, svc *pluginService, choices []pluginChoice, empty string) (pluginRef, bool, error) {
	if len(choices) == 0 {
		cli.renderer.Infof("%s", empty)

		return pluginRef{}, false, nil
	}

	labels := make([]string, 0, len(choices))
	for _, choice := range choices {
		labels = append(labels, choice.label)
	}

	chosen, err := svc.pick(labels)
	if err != nil {
		return pluginRef{}, false, err
	}

	for _, choice := range choices {
		if choice.label == chosen {
			ref, err := parsePluginRef(choice.id)
			if err != nil {
				return pluginRef{}, false, validationError{err: err, reason: "plugin_reference"}
			}

			return ref, true, nil
		}
	}

	return pluginRef{}, false, fmt.Errorf("%q is not one of the plugins that were offered", chosen)
}

// missingPluginError is what a command that needs a plugin says when none was
// given and a picker cannot be shown. The error renderer adds the final period.
func missingPluginError(example, listing string) error {
	return validationError{
		err:    fmt.Errorf("a plugin name or ID is required: for example %s. %s", example, listing),
		reason: "missing_required_args",
	}
}

// needsSearch and needsList say how to find the name of a plugin.
const (
	needsSearch = "List the available plugins with auth0 plugin search"
	needsList   = "List the installed plugins with auth0 plugin list"
)

// pickerLine returns a line of a picker: the plugin ID, the version with its tag,
// a short description and the notes, such as the plugin being installed.
func pickerLine(id, version, description string, notes ...string) string {
	parts := []string{plugins.SafeText(id)}

	if version != "" {
		text := plugins.SafeText(version)
		if tag := plugins.VersionTag(version); tag != "" {
			text += " [" + tag + "]"
		}

		parts = append(parts, text)
	}

	if description = shortDescription(description); description != "" {
		parts = append(parts, description)
	}

	for _, note := range notes {
		parts = append(parts, "("+note+")")
	}

	return strings.Join(parts, "  ")
}

// shortDescription returns the description as plain text of one line that is
// cut after pickerDescriptionRunes characters.
func shortDescription(description string) string {
	description = strings.Join(strings.Fields(plugins.SafeText(description)), " ")
	if utf8.RuneCountInString(description) <= pickerDescriptionRunes {
		return description
	}

	return string([]rune(description)[:pickerDescriptionRunes-1]) + "…"
}

// registryChoices lists the plugins of the registry, by ID, with the latest
// version of each. The installed ones are marked when marked is true.
func registryChoices(index *registry.Index, installed []store.Installed, marked bool) []pluginChoice {
	choices := make([]pluginChoice, 0, len(index.Plugins))

	for _, plugin := range sortedPlugins(index.Plugins) {
		var notes []string

		if marked && isInstalled(installed, plugin.ID) {
			notes = append(notes, "installed")
		}

		if _, deprecated := index.Deprecation(plugin.ID, plugin.Latest); deprecated {
			notes = append(notes, "deprecated")
		}

		choices = append(choices, pluginChoice{label: pickerLine(plugin.ID, plugin.Latest, plugin.Description, notes...), id: plugin.ID})
	}

	return choices
}

// installedChoices lists the installed plugins, by ID, with the active version of
// each. The description comes from the manifest of the installed copy, and is
// left out when that cannot be read.
func installedChoices(installed []store.Installed, manifests map[string]*plugins.Manifest) []pluginChoice {
	choices := make([]pluginChoice, 0, len(installed))

	for _, plugin := range installed {
		var (
			description string
			notes       []string
		)

		if manifest := manifests[plugin.ID]; manifest != nil {
			description = manifest.Description
		}

		if plugin.Pinned {
			notes = append(notes, "pinned")
		}

		choices = append(choices, pluginChoice{label: pickerLine(plugin.ID, plugin.Active, description, notes...), id: plugin.ID})
	}

	return choices
}

// canPickPlugin reports whether a picker can be shown for the command, and
// returns the plugin service that it was decided with, so that the command goes
// on with it and does not build another. A service that cannot be built is the
// error of the command, such as plugins being turned off, so it is returned and
// not hidden behind a message about a missing name.
func canPickPlugin(cmd *cobra.Command, cli *cli) (*pluginService, bool, error) {
	svc, err := cli.getPlugins()
	if err != nil {
		return nil, false, err
	}

	return svc, svc.canPick(cmd, cli), nil
}

// pickInfoPlugin lets the person choose a plugin of the registry to show, or a
// plugin that is linked for development.
func pickInfoPlugin(cli *cli, svc *pluginService, index *registry.Index) (pluginRef, bool, error) {
	choices := registryChoices(index, nil, false)

	// A link that cannot be read is left out here, and the commands that use the
	// link say why it is unusable.
	links, _ := devLinks(svc.store.Dir)

	choices = withLinkedChoices(choices, links)

	return pickPluginRef(cli, svc, choices, "There are no plugins in the registry.")
}

// withLinkedChoices marks the choices that are linked for development, and adds
// the linked plugins that the registry does not list, in the order of their IDs.
func withLinkedChoices(choices []pluginChoice, links map[string]devlink.Link) []pluginChoice {
	listed := make(map[string]bool, len(choices))

	for n, choice := range choices {
		listed[choice.id] = true

		if _, linked := links[choice.id]; linked {
			choices[n].label += "  (linked)"
		}
	}

	for _, id := range slices.Sorted(maps.Keys(links)) {
		if !listed[id] {
			choices = append(choices, pluginChoice{label: pickerLine(id, "", "", "linked"), id: id})
		}
	}

	return choices
}

// pickInstallPlugin lets the person choose a plugin of the registry to install.
// The plugins that are installed already are marked. A plugin that this CLI
// cannot install because a core command has its name is checked as an argument
// is, so choosing it fails the same way.
func pickInstallPlugin(cmd *cobra.Command, cli *cli, svc *pluginService, index *registry.Index) (pluginRef, bool, error) {
	installed, err := svc.store.List()
	if err != nil {
		return pluginRef{}, false, err
	}

	ref, ok, err := pickPluginRef(cli, svc, registryChoices(index, installed, true), "There are no plugins in the registry.")
	if err != nil || !ok {
		return pluginRef{}, false, err
	}

	if err := checkPluginNameAvailable(cmd.Root(), ref.Name); err != nil {
		return pluginRef{}, false, err
	}

	return ref, true, nil
}

// pickInstalledPlugin lets the person choose one of the installed plugins.
func pickInstalledPlugin(cli *cli, svc *pluginService, empty string) (pluginRef, bool, error) {
	installed, err := svc.store.List()
	if err != nil {
		return pluginRef{}, false, err
	}

	// The descriptions are only for the lines of the picker, so a manifest that
	// cannot be read leaves its line without one.
	manifests, _ := svc.store.Manifests()

	return pickPluginRef(cli, svc, installedChoices(installed, manifests), empty)
}
