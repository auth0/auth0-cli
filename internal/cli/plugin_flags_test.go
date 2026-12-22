package cli

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/plugins"
)

// metadataFixtureCommands returns a plugin with a command whose flags have the
// metadata of the manifest, and flags that have none.
func metadataFixtureCommands() []plugins.Command {
	return []plugins.Command{
		{
			Name:        pluginTestBin,
			Description: "Check a tenant",
			Flags:       []plugins.Flag{{Name: "validators", Shorthand: "v", Type: plugins.FlagTypeString, Description: "The validators to run"}},
			Permissions: fixturePermissions([]string{"read:clients"}),
		},
		{
			Name:        "scan",
			Description: "Scan the users",
			Flags: []plugins.Flag{
				{Name: "format", Shorthand: "f", Type: plugins.FlagTypeString, Description: "Output format", Default: "table", Enum: []string{"table", "json"}},
				{Name: "level", Type: plugins.FlagTypeString, Description: "The level", Required: true, Enum: []string{"low", "high"}},
				{Name: "name", Type: plugins.FlagTypeString, Description: "The name", Required: true},
				{Name: "depth", Type: plugins.FlagTypeInt, Description: "How deep", Default: "3"},
				{Name: "ratio", Type: plugins.FlagTypeFloat, Description: "The ratio", Default: "0.5"},
				{Name: "verbose", Type: plugins.FlagTypeBool, Description: "Say more", Default: "true"},
				{Name: "quiet", Type: plugins.FlagTypeBool, Description: "Say less"},
				{Name: "tag", Type: plugins.FlagTypeStringArray, Description: "A tag", Enum: []string{"a", "b"}},
				{Name: "plain", Type: plugins.FlagTypeString, Description: "A plain flag"},
				{Name: "count", Type: plugins.FlagTypeInt, Description: "A plain number"},
			},
			Permissions: fixturePermissions([]string{"read:users"}),
		},
	}
}

// helpLineOf returns the line of a flag in the help, with its spaces made single.
func helpLineOf(help, name string) string {
	for line := range strings.SplitSeq(help, "\n") {
		if strings.Contains(line, "--"+name+" ") || strings.HasSuffix(line, "--"+name) {
			return strings.Join(strings.Fields(line), " ")
		}
	}

	return ""
}

func TestPluginFlags_Help(t *testing.T) {
	r := newRunEnv(t, metadataFixtureCommands())

	require.NoError(t, r.exec("checkmate", "scan", "--help"))

	help := r.stdout.String()

	tests := []struct {
		name string
		flag string
		want string
	}{
		{"default and allowed values", "format", `-f, --format string Output format (one of: table, json) (default "table")`},
		{"required and allowed values", "level", "--level string The level (required) (one of: low, high)"},
		{"required", "name", "--name string The name (required)"},
		{"default of a number", "depth", "--depth int How deep (default 3)"},
		{"default of a float", "ratio", "--ratio float The ratio (default 0.5)"},
		{"default of a bool that is true", "verbose", "--verbose Say more (default true)"},
		{"bool without a default", "quiet", "--quiet Say less"},
		{"allowed values of an array", "tag", "--tag stringArray A tag (one of: a, b)"},
		{"no metadata", "plain", "--plain string A plain flag"},
		{"no metadata for a number", "count", "--count int A plain number"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, helpLineOf(help, test.flag), help)
		})
	}

	t.Run("a command without metadata keeps its help", func(t *testing.T) {
		require.NoError(t, r.exec("checkmate", "--help"))

		root := r.stdout.String()

		assert.Equal(t, "-v, --validators string The validators to run", helpLineOf(root, "validators"), root)
		assert.NotContains(t, root, "(one of")
		assert.NotContains(t, root, "(required)")
	})
}

func TestPluginFlags_Completion(t *testing.T) {
	r := newRunEnv(t, metadataFixtureCommands())

	complete := func(t *testing.T, words ...string) ([]string, string) {
		t.Helper()

		require.NoError(t, r.exec(append([]string{"__complete"}, words...)...))

		var offered []string

		directive := ""

		for line := range strings.SplitSeq(r.stdout.String(), "\n") {
			if line == "" {
				continue
			}

			if line[0] == ':' {
				directive = line

				continue
			}

			name, _, _ := strings.Cut(line, "\t")
			offered = append(offered, name)
		}

		assert.False(t, r.started())
		assert.Zero(t, r.logins)

		return offered, directive
	}

	noFiles := fmt.Sprintf(":%d", cobra.ShellCompDirectiveNoFileComp)

	tests := []struct {
		name          string
		words         []string
		want          []string
		wantDirective string
	}{
		{"the values after the flag", []string{"checkmate", "scan", "--format", ""}, []string{"table", "json"}, noFiles},
		{"the values that start as typed", []string{"checkmate", "scan", "--format", "j"}, []string{"json"}, noFiles},
		{"the values after the shorthand", []string{"checkmate", "scan", "-f", ""}, []string{"table", "json"}, noFiles},
		{"the values after the flag and an equals sign", []string{"checkmate", "scan", "--format="}, []string{"table", "json"}, noFiles},
		{"the values of a flag that is required", []string{"checkmate", "scan", "--level", ""}, []string{"low", "high"}, noFiles},
		{"the values of an array flag", []string{"checkmate", "scan", "--tag", ""}, []string{"a", "b"}, noFiles},
		{"no value for a flag without allowed values", []string{"checkmate", "scan", "--plain", ""}, nil, ""},
		{"no value for a number", []string{"checkmate", "scan", "--depth", ""}, nil, ""},
		{"no value after a value", []string{"checkmate", "scan", "--format", "json", ""}, nil, ""},
		{"no value after a double dash", []string{"checkmate", "scan", "--", "--format", ""}, nil, ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			offered, directive := complete(t, test.words...)

			assert.Equal(t, test.want, offered)

			if test.wantDirective != "" {
				assert.Equal(t, test.wantDirective, directive)
			}
		})
	}

	t.Run("the names of the flags are still offered", func(t *testing.T) {
		offered, _ := complete(t, "checkmate", "scan", "--for")

		assert.Equal(t, []string{"--format"}, offered)
	})
}

func TestPluginFlags_CompletionIsTheSameWithAndWithoutAllowedValues(t *testing.T) {
	t.Setenv(agentModeEnvVar, "false")

	r := newRunEnv(t, metadataFixtureCommands())
	tree := r.tree()

	// The command of the plugin has no allowed values, and scan has. A flag of the CLI
	// that is marked the way the CLI marks them makes cobra leave the flags of a
	// plugin out, and both must offer them.
	require.NoError(t, tree.PersistentFlags().SetAnnotation("debug", cobra.BashCompOneRequiredFlag, []string{"false"}))

	plain, _, err := tree.Find([]string{"checkmate"})
	require.NoError(t, err)

	enum, _, err := tree.Find([]string{"checkmate", "scan"})
	require.NoError(t, err)

	for _, cmd := range []*cobra.Command{plain, enum} {
		cmd.InitDefaultHelpFlag()
		require.NotNil(t, cmd.ValidArgsFunction, cmd.CommandPath())
	}

	t.Run("the flags that cobra left out", func(t *testing.T) {
		offered, directive := enum.ValidArgsFunction(enum, nil, "--")

		assert.Equal(t, cobra.ShellCompDirectiveNoFileComp, directive)
		assert.Contains(t, offered, "--format\tOutput format (one of: table, json)")
		assert.Contains(t, offered, "--depth\tHow deep")

		offered, directive = plain.ValidArgsFunction(plain, nil, "--")

		assert.Equal(t, cobra.ShellCompDirectiveNoFileComp, directive)
		assert.Contains(t, offered, "--validators\tThe validators to run")
	})

	t.Run("the values still come first", func(t *testing.T) {
		offered, directive := enum.ValidArgsFunction(enum, []string{"--format"}, "")

		assert.Equal(t, []cobra.Completion{"table", "json"}, offered)
		assert.Equal(t, cobra.ShellCompDirectiveNoFileComp, directive)
	})

	t.Run("an argument of the plugin falls back the same way", func(t *testing.T) {
		for _, cmd := range []*cobra.Command{plain, enum} {
			offered, directive := cmd.ValidArgsFunction(cmd, []string{"first"}, "sec")

			assert.Empty(t, offered, cmd.CommandPath())
			assert.Equal(t, cobra.ShellCompDirectiveDefault, directive, cmd.CommandPath())
		}
	})

	t.Run("the names of subcommands are not completed with files", func(t *testing.T) {
		_, directive := plain.ValidArgsFunction(plain, nil, "")

		assert.Equal(t, cobra.ShellCompDirectiveNoFileComp, directive)
	})
}

func TestPluginFlags_CommandsJSON(t *testing.T) {
	r := newRunEnv(t, metadataFixtureCommands())

	var err error

	out := captureOutput(t, func() { err = r.exec("commands", "checkmate", "scan", "--flat", "--detailed", "--json") })
	require.NoError(t, err)

	var nodes []map[string]any

	require.NoError(t, json.Unmarshal([]byte(out), &nodes), out)
	require.Len(t, nodes, 1, out)

	flags := map[string]map[string]any{}

	for _, flag := range nodes[0]["flags"].([]any) {
		entry := flag.(map[string]any)
		flags[entry["name"].(string)] = entry
	}

	tests := []struct {
		name string
		flag string
		want map[string]any
		not  []string
	}{
		{"default and allowed values", "format", map[string]any{"usage": "Output format", "default": "table", "enum": []any{"table", "json"}}, []string{"required"}},
		{"required and allowed values", "level", map[string]any{"usage": "The level", "required": true, "enum": []any{"low", "high"}}, nil},
		{"required", "name", map[string]any{"usage": "The name", "required": true}, []string{"enum"}},
		{"default of a number", "depth", map[string]any{"default": "3", "type": "int"}, []string{"enum", "required"}},
		{"default of a bool", "verbose", map[string]any{"default": "true", "type": "bool"}, []string{"enum", "required"}},
		{"no metadata", "plain", map[string]any{"usage": "A plain flag", "type": "string"}, []string{"enum", "required", "default"}},
		{"no metadata for a number", "count", map[string]any{"default": "0"}, []string{"enum", "required"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			entry, ok := flags[test.flag]
			require.True(t, ok, out)

			for key, want := range test.want {
				assert.Equal(t, want, entry[key], key)
			}

			for _, key := range test.not {
				assert.NotContains(t, entry, key)
			}
		})
	}
}

func TestPluginFlags_CommandsJSONOfCoreCommandsHaveNoNewKeys(t *testing.T) {
	r := newRunEnv(t, metadataFixtureCommands())

	var err error

	out := captureOutput(t, func() { err = r.exec("commands", "apps", "--flat", "--detailed", "--json") })
	require.NoError(t, err)

	assert.NotContains(t, out, `"enum"`)
	assert.NotContains(t, out, `"required"`)
}

func TestPluginFlags_TheCLIDoesNotCheckThem(t *testing.T) {
	r := newRunEnv(t, metadataFixtureCommands())
	r.approve()

	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"a flag with a default that is not typed adds nothing", []string{"checkmate", "scan"}, []string{"scan"}},
		{"a required flag that is missing", []string{"checkmate", "scan", "--plain", "x"}, []string{"scan", "--plain", "x"}},
		{"a value outside the allowed values", []string{"checkmate", "scan", "--format", "xml", "--level=medium"}, []string{"scan", "--format", "xml", "--level=medium"}},
		{"a value that is typed stays as it was", []string{"checkmate", "scan", "--format", "table", "--depth", "3"}, []string{"scan", "--format", "table", "--depth", "3"}},
		{"a bool with a default is not added", []string{"checkmate", "scan", "--quiet"}, []string{"scan", "--quiet"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require.NoError(t, r.exec(test.args...))

			report := r.report(t)

			assert.Equal(t, test.want, report.Args)

			for name, value := range report.Env {
				assert.NotEqual(t, "table", value, "the default is not passed in the environment: %s", name)
				assert.NotContains(t, name, "FORMAT")
			}
		})
	}
}
