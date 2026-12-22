package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/ansi"
	"github.com/auth0/auth0-cli/internal/plugins"
	"github.com/auth0/auth0-cli/internal/plugins/runner"
)

// setHelpColors turns the colors of the ansi package on or off for one test.
func setHelpColors(t *testing.T, on bool) {
	t.Helper()

	force, disable, override := ansi.ForceColors, ansi.DisableColors, ansi.EnvironmentOverrideColors
	ansi.ForceColors, ansi.EnvironmentOverrideColors = on, false
	ansi.Initialize(!on)
	t.Cleanup(func() {
		ansi.ForceColors, ansi.EnvironmentOverrideColors = force, override
		ansi.Initialize(disable)
	})
}

// helpOwnedFlags returns the flags that the CLI owns, as the help of a plugin
// lists them.
func helpOwnedFlags() []runner.OwnedFlag {
	root := buildRootCmd(&cli{})
	addPersistentFlags(root, &cli{})

	return ownedFlags(root)
}

// helpFixture is a command that has everything the help shows.
func helpFixture() (*plugins.Manifest, *plugins.Command) {
	command := plugins.Command{
		Name:        "scan",
		Description: "Scan the tenant for findings and report each one with the resource that it concerns.",
		Timeout:     "10m",
		Interactive: true,
		Output:      &plugins.Output{JSON: true, CSV: true, AgentMode: true},
		Permissions: &plugins.Permissions{Scopes: []plugins.ScopePermission{
			{Name: "read:clients", Reason: "Reads applications."},
			{Name: "read:hooks", Reason: "Checks for Hooks.", Optional: true},
			{Name: "read:actions", Reason: "Reads actions."},
		}},
		ExitCodes: []plugins.ExitCode{
			{Code: 10, Meaning: "Findings were reported for at least one resource of the tenant, so the scan is not clean."},
			{Code: 1, Meaning: "Failed."},
		},
	}

	return &plugins.Manifest{ID: pluginTestID, Version: "1.2.3", Description: "Checks", Commands: []plugins.Command{command}}, &command
}

func TestPluginHelp_Render(t *testing.T) {
	manifest, command := helpFixture()
	help := pluginHelp{id: manifest.ID, manifest: manifest, command: command, owned: helpOwnedFlags()}

	const rest = "\n\n" +
		"- The CLI reads its own flags (--agent-mode, --debug, --no-color, --no-input, --tenant, --json, --json-compact, --csv and --help) wherever they are.\n" +
		"- Every other argument goes to the plugin as it was typed. The CLI does not check the flags of the plugin.\n" +
		"- Everything after a bare -- goes to the plugin untouched. Type a subcommand directly after the name of the plugin."

	tests := []struct {
		name  string
		width int
		want  string
	}{
		{
			name:  "no wrapping",
			width: 0,
			want: "Scan the tenant for findings and report each one with the resource that it concerns.\n\n" +
				"Management API scopes:\n  read:actions\n  read:clients\n  read:hooks (optional)\n" +
				"Timeout: 10m\n" +
				"Interactive: it needs a terminal, and does not run with --no-input or in agent mode.\n" +
				"Output: --json, --json-compact, --csv, agent mode\n\n" +
				"Exit codes:\n  1   Failed.\n  10  Findings were reported for at least one resource of the tenant, so the scan is not clean.\n\n" +
				"This command comes from the plugin auth0/checkmate 1.2.3. It runs only on a tenant where you approved the permissions of the plugin: see them and approve them with `auth0 plugin approve checkmate`." +
				rest,
		},
		{
			name:  "wrapped at 80 with hanging indents",
			width: 80,
			want: "Scan the tenant for findings and report each one with the resource that it\nconcerns.\n\n" +
				"Management API scopes:\n  read:actions\n  read:clients\n  read:hooks (optional)\n" +
				"Timeout: 10m\n" +
				"Interactive: it needs a terminal, and does not run with --no-input or in agent\n             mode.\n" +
				"Output: --json, --json-compact, --csv, agent mode\n\n" +
				"Exit codes:\n  1   Failed.\n  10  Findings were reported for at least one resource of the tenant, so the\n      scan is not clean.\n\n" +
				"This command comes from the plugin auth0/checkmate 1.2.3. It runs only on a\ntenant where you approved the permissions of the plugin: see them and approve\nthem with `auth0 plugin approve checkmate`.\n\n" +
				"- The CLI reads its own flags (--agent-mode, --debug, --no-color, --no-input,\n" +
				"  --tenant, --json, --json-compact, --csv and --help) wherever they are.\n" +
				"- Every other argument goes to the plugin as it was typed. The CLI does not\n" +
				"  check the flags of the plugin.\n" +
				"- Everything after a bare -- goes to the plugin untouched. Type a subcommand\n" +
				"  directly after the name of the plugin.",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			setHelpColors(t, false)

			got := help.render(test.width, terminalPluginStyle)

			assert.Equal(t, test.want, got)

			for _, line := range strings.Split(got, "\n") {
				if test.width > 0 {
					assert.LessOrEqual(t, plugins.Cells(line), test.width, line)
				}
			}
		})
	}

	t.Run("the plain long help is the unwrapped text, without escapes", func(t *testing.T) {
		setHelpColors(t, true)

		assert.Equal(t, tests[0].want, pluginLong(manifest.ID, manifest, command, helpOwnedFlags()))
		assert.NotContains(t, pluginLong(manifest.ID, manifest, command, helpOwnedFlags()), "\x1b")
	})

	t.Run("a command without scopes", func(t *testing.T) {
		setHelpColors(t, false)

		bare := plugins.Command{Name: "bare", Description: "Bare"}
		got := pluginFacts(&bare, 0, plainPluginStyle)

		assert.Equal(t, "Management API scopes: none, so it cannot call the Management API\nTimeout: the default of the registry", got)
	})

	t.Run("the top command of a plugin without a root command", func(t *testing.T) {
		setHelpColors(t, false)

		got := pluginHelp{id: manifest.ID, manifest: manifest}.render(0, terminalPluginStyle)

		assert.True(t, strings.HasPrefix(got, "Checks\n\nThis plugin has no command of its own. Run one of the commands below.\n\nThis command comes from"), got)
	})

	t.Run("text from the plugin is cleaned before it is styled", func(t *testing.T) {
		setHelpColors(t, true)

		dirty := plugins.Command{
			Name:        "dirty",
			Description: "bad\x1b[2Jtext",
			Permissions: &plugins.Permissions{Scopes: []plugins.ScopePermission{{Name: "read:\x1b[2Jx", Reason: "Reads."}}},
			ExitCodes:   []plugins.ExitCode{{Code: 3, Meaning: "meaning\x1b[2J"}},
		}

		got := pluginHelp{id: manifest.ID, manifest: manifest, command: &dirty}.render(0, terminalPluginStyle)

		assert.NotContains(t, got, "\x1b[2J")
		assert.Contains(t, got, "bad\xef\xbf\xbd[2Jtext")
	})
}

func TestPluginHelp_Styles(t *testing.T) {
	setHelpColors(t, true)

	manifest, command := helpFixture()
	got := pluginHelp{id: manifest.ID, manifest: manifest, command: command, owned: helpOwnedFlags()}.render(80, terminalPluginStyle)

	require.NotEqual(t, "x", ansi.Bold("x"), "colors are on")

	tests := []struct {
		name string
		want string
	}{
		{"bold scopes label, cyan scopes", ansi.Bold("Management API scopes:") + "\n  " + ansi.Cyan("read:actions") + "\n  " + ansi.Cyan("read:clients") + "\n"},
		{"faint optional marker", "  " + ansi.Cyan("read:hooks") + " " + ansi.Faint("(optional)") + "\n"},
		{"bold timeout label", ansi.Bold("Timeout:") + " 10m\n"},
		{"bold output label", ansi.Bold("Output:") + " --json"},
		{"bold interactive label", ansi.Bold("Interactive:") + " it needs"},
		{"bold exit codes label, cyan codes", ansi.Bold("Exit codes:") + "\n  " + ansi.Cyan("1") + "   Failed.\n  " + ansi.Cyan("10") + "  Findings were reported"},
		{"hanging line of a meaning", "\n      scan is not clean."},
		{"faint origin, every line", ansi.Faint("This command comes from the plugin auth0/checkmate 1.2.3. It runs only on a") + "\n" + ansi.Faint("tenant where you approved the permissions of the plugin: see them and approve") + "\n" + ansi.Faint("them with `auth0 plugin approve checkmate`.")},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Contains(t, got, test.want)
		})
	}

	t.Run("the description and the notes are not styled", func(t *testing.T) {
		assert.True(t, strings.HasPrefix(got, "Scan the tenant"), got)
		assert.Contains(t, got, "\n- The CLI reads its own flags")
	})
}

func TestPluginHelp_CommandHelp(t *testing.T) {
	r := newRunEnv(t, fixtureCommands())

	t.Run("the help shows the styled text and the rest of the help as before", func(t *testing.T) {
		setHelpColors(t, true)

		require.NoError(t, r.exec("checkmate", "scan", "--help"))

		help := r.stdout.String()

		assert.Contains(t, help, ansi.Bold("Management API scopes:")+"\n  "+ansi.Cyan("read:users")+"\n")
		assert.Contains(t, help, ansi.Bold("Usage:"))
		assert.Contains(t, help, ansi.Bold("Flags:"))
		assert.Contains(t, help, "--depth int")
		assert.Contains(t, help, "auth0 checkmate scan [flags]")
	})

	t.Run("the top command shows the styled text too", func(t *testing.T) {
		setHelpColors(t, true)

		require.NoError(t, r.exec("checkmate", "--help"))

		help := r.stdout.String()

		assert.Contains(t, help, ansi.Bold("Management API scopes:")+"\n  "+ansi.Cyan("read:clients")+"\n")
		assert.Contains(t, help, "auth0 checkmate <command> [flags]")
	})

	t.Run("without colors the help is the plain text, not wrapped for a pipe", func(t *testing.T) {
		setHelpColors(t, false)

		require.NoError(t, r.exec("checkmate", "scan", "--help"))

		help := r.stdout.String()

		assert.NotContains(t, help, "\x1b")
		assert.Contains(t, help, "Scan the users\n\nManagement API scopes:\n  read:users\nTimeout: 30s\n\nThis command comes from the plugin auth0/checkmate 1.0.0. It runs only on a tenant where you approved the permissions of the plugin: see them and approve them with `auth0 plugin approve checkmate`.\n\n- The CLI reads its own flags")
	})

	t.Run("a command that only groups others shows its own help, not the help of the plugin", func(t *testing.T) {
		setHelpColors(t, false)

		var out strings.Builder

		manifest := &plugins.Manifest{ID: pluginTestID, Version: "1.0.0", Description: "Checks", Commands: []plugins.Command{
			{Name: "scan secrets", Description: "Scan the secrets"},
		}}
		top := newPluginCommand(&cli{}, &cobra.Command{Use: "auth0"}, pluginTestID, manifest)
		top.SetOut(&out)

		group, _, err := top.Find([]string{"scan"})
		require.NoError(t, err)
		require.NoError(t, group.Help())

		assert.Contains(t, out.String(), "This command only groups the commands below it. Run one of them.")
		assert.NotContains(t, out.String(), "This plugin has no command of its own")
		assert.NotContains(t, out.String(), "This command comes from the plugin")
	})

	t.Run("the long text of the command is left as it was after the help", func(t *testing.T) {
		setHelpColors(t, true)

		root := &cobra.Command{Use: "auth0"}
		manifest := &plugins.Manifest{ID: pluginTestID, Version: "1.0.0", Description: "Checks", Commands: fixtureCommands()}
		top := newPluginCommand(&cli{}, root, pluginTestID, manifest)
		top.SetOut(&strings.Builder{})

		before := top.Long

		require.NoError(t, top.Help())
		assert.Equal(t, before, top.Long)
		assert.NotContains(t, top.Long, "\x1b")
	})

	t.Run("when the root wants JSON help, the styled text is not used", func(t *testing.T) {
		setHelpColors(t, true)

		manifest := &plugins.Manifest{ID: pluginTestID, Version: "1.0.0", Description: "Checks", Commands: fixtureCommands()}

		for name, wanted := range map[string]func(*cli){
			"agent mode":   func(c *cli) { c.agentMode = true },
			"json":         func(c *cli) { c.json = true },
			"json compact": func(c *cli) { c.jsonCompact = true },
		} {
			t.Run(name, func(t *testing.T) {
				var out strings.Builder

				c := &cli{}
				top := newPluginCommand(c, &cobra.Command{Use: "auth0"}, pluginTestID, manifest)
				top.SetOut(&out)

				// The flags are bound to the fields when the command is built.
				wanted(c)

				require.NoError(t, top.Help())

				// The tree of the test has no JSON help function on its root, so the
				// help function that runs is cobra's, which shows the plain long text.
				assert.Contains(t, out.String(), "\nManagement API scopes:\n  read:clients\nTimeout:")
				assert.NotContains(t, out.String(), ansi.Cyan("read:clients"))
			})
		}
	})
}

func TestPluginHelp_CommandsListingStaysPlain(t *testing.T) {
	setHelpColors(t, true)

	r := newRunEnv(t, fixtureCommands())

	var err error

	out := captureOutput(t, func() { err = r.exec("commands", "checkmate", "scan", "--flat", "--detailed", "--json") })
	require.NoError(t, err)

	var nodes []map[string]any

	require.NoError(t, json.Unmarshal([]byte(out), &nodes), out)
	require.Len(t, nodes, 1, out)

	description, _ := nodes[0]["description"].(string)

	manifest := &plugins.Manifest{ID: pluginTestID, Version: "1.0.0", Description: "Checks", Commands: fixtureCommands()}
	plain := pluginLong(pluginTestID, manifest, &manifest.Commands[1], ownedFlags(r.tree()))

	assert.NotContains(t, out, "\x1b")
	assert.NotContains(t, description, "\x1b")
	assert.Equal(t, strings.TrimSpace(plain), description, "the description is the plain text")

	longest := func(text string) int {
		most := 0
		for _, line := range strings.Split(text, "\n") {
			most = max(most, len(line))
		}

		return most
	}

	assert.Equal(t, longest(plain), longest(description), "no line is wrapped")
	assert.Greater(t, longest(description), 100, "the paragraph about the plugin is one line")
}
