package cli

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/plugins"
)

// nestedFixtureCommands returns the commands of the fixture plugin with commands
// of more than one word: scan runs and has scan secrets below it, report has no
// command of its own and report show runs, and export and export all only group.
// Each command that runs has its own flags and scopes, and scan secrets reads
// clients where scan reads users.
func nestedFixtureCommands() []plugins.Command {
	return []plugins.Command{
		{
			Name:        pluginTestBin,
			Description: "Check a tenant",
			Flags:       []plugins.Flag{{Name: "validators", Type: plugins.FlagTypeString, Description: "The validators to run"}},
			Permissions: fixturePermissions([]string{"read:clients"}),
		},
		{
			Name:        "scan",
			Description: "Scan the users",
			Flags:       []plugins.Flag{{Name: "depth", Type: plugins.FlagTypeInt, Description: "How deep to scan"}},
			Permissions: fixturePermissions([]string{"read:users"}),
		},
		{
			Name:        "scan secrets",
			Description: "Scan the secrets of the applications",
			Flags:       []plugins.Flag{{Name: "x", Type: plugins.FlagTypeInt, Description: "A number"}},
			Permissions: fixturePermissions([]string{"read:clients"}),
		},
		{
			Name:        "report show",
			Description: "Show a report",
			Flags:       []plugins.Flag{{Name: "format", Type: plugins.FlagTypeString, Description: "The format of the report"}},
		},
		{
			Name:        "export all json",
			Description: "Export everything as JSON",
		},
	}
}

func TestRegisterPluginCommands_NestedTree(t *testing.T) {
	const (
		runs       = "a command that runs"
		runsAndHas = "a command that runs and has commands below it"
		onlyGroups = "a command that only shows its help"
	)

	tests := []struct {
		name     string
		path     []string
		kind     string
		children []string
		flags    []string
		noFlags  []string
	}{
		{"the root command of the plugin", []string{pluginTestBin}, runsAndHas, []string{"export", "report", "scan"}, []string{"validators"}, []string{"depth", "x", "format"}},
		{"scan runs and has a command below it", []string{pluginTestBin, "scan"}, runsAndHas, []string{"secrets"}, []string{"depth"}, []string{"x", "validators"}},
		{"scan secrets is below scan with its own flags", []string{pluginTestBin, "scan", "secrets"}, runs, nil, []string{"x"}, []string{"depth", "validators"}},
		{"report has no command and only shows its help", []string{pluginTestBin, "report"}, onlyGroups, []string{"show"}, nil, []string{"format", "depth"}},
		{"report show runs", []string{pluginTestBin, "report", "show"}, runs, nil, []string{"format"}, []string{"depth", "x"}},
		{"export is made for export all json", []string{pluginTestBin, "export"}, onlyGroups, []string{"all"}, nil, nil},
		{"export all is made as well", []string{pluginTestBin, "export", "all"}, onlyGroups, []string{"json"}, nil, nil},
		{"a name of three words runs", []string{pluginTestBin, "export", "all", "json"}, runs, nil, nil, nil},
	}

	kindOf := func(command *cobra.Command) string {
		switch {
		case !command.HasSubCommands():
			return runs
		case command.Annotations[pluginRootAnnotation] == "true":
			return runsAndHas
		default:
			return onlyGroups
		}
	}

	check := func(t *testing.T, root *cobra.Command) {
		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				found, rest, err := root.Find(test.path)
				require.NoError(t, err)
				require.Empty(t, rest, "the whole path is a command")
				require.Equal(t, "auth0 "+strings.Join(test.path, " "), found.CommandPath())

				assert.Equal(t, test.kind, kindOf(found))
				assert.True(t, found.Runnable())
				assert.True(t, found.DisableFlagParsing)
				assert.Equal(t, "true", found.Annotations[skipAuthAnnotation])
				assert.Equal(t, "true", found.Annotations[pluginCommandAnnotation])

				var children []string
				for _, child := range found.Commands() {
					children = append(children, child.Name())
				}

				assert.ElementsMatch(t, test.children, children)

				for _, name := range test.flags {
					assert.NotNil(t, found.Flags().Lookup(name), name)
				}

				for _, name := range test.noFlags {
					assert.Nil(t, found.Flags().Lookup(name), name)
				}
			})
		}
	}

	t.Run("in the order of the manifest", func(t *testing.T) {
		r := newRunEnv(t, nestedFixtureCommands())

		root := &cobra.Command{Use: "auth0"}
		addPersistentFlags(root, r.cli)
		registerPluginCommands(root, r.cli, "dev", nil)

		check(t, root)
	})

	t.Run("with the commands below a command before it", func(t *testing.T) {
		commands := nestedFixtureCommands()
		slices.Reverse(commands)

		r := newRunEnv(t, commands)

		root := &cobra.Command{Use: "auth0"}
		addPersistentFlags(root, r.cli)
		registerPluginCommands(root, r.cli, "dev", nil)

		check(t, root)
	})

	t.Run("the help of a command lists the commands below it", func(t *testing.T) {
		r := newRunEnv(t, nestedFixtureCommands())

		for path, want := range map[string][]string{
			"scan":   {`secrets\s+Scan the secrets of the applications`},
			"report": {`show\s+Show a report`},
			"":       {`export\s+Commands of export`, `report\s+Commands of report`, `scan\s+Scan the users`},
		} {
			args := []string{pluginTestBin, "--help"}
			if path != "" {
				args = []string{pluginTestBin, path, "--help"}
			}

			require.NoError(t, r.exec(args...), path)

			for _, line := range want {
				assert.Regexp(t, line, r.stdout.String(), path)
			}

			assert.Contains(t, r.stdout.String(), "Available Commands:", path)
			assert.False(t, r.started())
			assert.Zero(t, r.logins)
		}
	})

	t.Run("a core command with the name of the plugin wins", func(t *testing.T) {
		r := newRunEnv(t, nestedFixtureCommands())

		root := &cobra.Command{Use: "auth0"}
		addPersistentFlags(root, r.cli)
		root.AddCommand(&cobra.Command{Use: pluginTestBin})
		registerPluginCommands(root, r.cli, "dev", nil)

		found, rest, err := root.Find([]string{pluginTestBin, "scan", "secrets"})
		require.NoError(t, err)

		assert.Equal(t, []string{"scan", "secrets"}, rest, "no command of the plugin is registered under it")
		assert.NotContains(t, found.Annotations, pluginCommandAnnotation)
		assert.Equal(t, map[string]string{pluginTestBin: pluginTestID}, r.cli.shadowedPlugins)
	})
}

func TestPluginRun_NestedCommandArguments(t *testing.T) {
	r := newRunEnv(t, nestedFixtureCommands())
	r.approve()

	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"a command of two words gets both as arguments", []string{"checkmate", "scan", "secrets", "--x", "1"}, []string{"scan", "secrets", "--x", "1"}},
		{"the command above it gets its own word only", []string{"checkmate", "scan", "--depth", "3"}, []string{"scan", "--depth", "3"}},
		{"a command below a command that has no entry", []string{"checkmate", "report", "show", "--format", "csv"}, []string{"report", "show", "--format", "csv"}},
		{"a command of three words", []string{"checkmate", "export", "all", "json"}, []string{"export", "all", "json"}},
		{"the flags of the CLI are taken out", []string{"checkmate", "scan", "secrets", "--debug", "--x", "1"}, []string{"scan", "secrets", "--x", "1"}},
		{"the root command still gets no word", []string{"checkmate", "--validators=a"}, []string{"--validators=a"}},
		{"everything after a double dash stays as it was typed", []string{"checkmate", "scan", "secrets", "--x", "1", "--", "--debug", "--json", "secrets", "--tenant", "other"}, []string{"scan", "secrets", "--x", "1", "--", "--debug", "--json", "secrets", "--tenant", "other"}},
		{"a word after a double dash is not a command", []string{"checkmate", "scan", "--", "secrets"}, []string{"scan", "--", "secrets"}},
		{"a word that is not a command is an argument of the command that runs", []string{"checkmate", "scan", "other"}, []string{"scan", "other"}},
		{"a flag and its value before the command below", []string{"checkmate", "scan", "--depth", "3", "secrets"}, []string{"scan", "secrets", "--depth", "3"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require.NoError(t, r.exec(test.args...))

			assert.Equal(t, test.want, r.report(t).Args)
			assert.Equal(t, 1, r.logins)
		})
	}
}

func TestPluginRun_DoubleDashIsVerbatim(t *testing.T) {
	// The flag x is a flag of scan secrets and not of scan, and unknownbool is the
	// flag of no command at all. The root command declares JSON output, so the
	// flag --json of the CLI is one it can read.
	commands := nestedFixtureCommands()
	commands[0].Output = &plugins.Output{JSON: true}

	r := newRunEnv(t, commands)
	r.approve()

	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"an unknown flag before it, and a command name after it", []string{"checkmate", "--unknownbool", "--", "scan"}, []string{"--unknownbool", "--", "scan"}},
		{"a command name right after the plugin", []string{"checkmate", "--", "scan"}, []string{"--", "scan"}},
		{"a command name below a command that runs, after flags and a double dash", []string{"checkmate", "scan", "--x", "1", "--", "secrets", "--y"}, []string{"scan", "--x", "1", "--", "secrets", "--y"}},
		{"a flag of the CLI after it", []string{"checkmate", "scan", "--", "--json"}, []string{"scan", "--", "--json"}},
		{"a flag of the CLI before it is read", []string{"checkmate", "--json", "--", "scan"}, []string{"--", "scan"}},
		{"a command name that is a command of the command that runs", []string{"checkmate", "scan", "--", "secrets"}, []string{"scan", "--", "secrets"}},
		{"a flag of the plugin and a command name after it", []string{"checkmate", "--validators=a", "--", "report", "show"}, []string{"--validators=a", "--", "report", "show"}},
		{"a flag of the plugin that has no value before it", []string{"checkmate", "--validators", "--", "scan"}, []string{"--validators", "--", "scan"}},
		{"a second double dash", []string{"checkmate", "--", "scan", "--", "x"}, []string{"--", "scan", "--", "x"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require.NoError(t, r.exec(test.args...))

			assert.Equal(t, test.want, r.report(t).Args)
			assert.Equal(t, 1, r.logins)
		})
	}
}

func TestPluginRun_NestedCommandsOnlyHaveTheirOwnScopes(t *testing.T) {
	r := newRunEnv(t, nestedFixtureCommands())
	r.approve()

	tests := []struct {
		name string
		args []string
		path string
		want int
	}{
		{"scan reads users", []string{"checkmate", "scan"}, "/api/v2/users", http.StatusOK},
		{"scan does not get the scopes of the command below it", []string{"checkmate", "scan"}, "/api/v2/clients", http.StatusForbidden},
		{"scan secrets reads clients", []string{"checkmate", "scan", "secrets"}, "/api/v2/clients", http.StatusOK},
		{"scan secrets does not get the scopes of the command above it", []string{"checkmate", "scan", "secrets"}, "/api/v2/users", http.StatusForbidden},
		{"report show has no scopes", []string{"checkmate", "report", "show"}, "/api/v2/clients", http.StatusForbidden},
		{"the root command does not read users", []string{"checkmate"}, "/api/v2/users", http.StatusForbidden},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			before := len(r.tenant.seen())

			require.NoError(t, r.exec(append(test.args, "--mode=call", "--path="+test.path)...))

			assert.Contains(t, r.stdout.String(), "status="+strconv.Itoa(test.want))

			seen := r.tenant.seen()[before:]

			if test.want == http.StatusOK {
				require.Len(t, seen, 1)
				assert.Equal(t, test.path, seen[0].path)

				return
			}

			assert.Empty(t, seen, "a denied call never reaches the tenant")
		})
	}
}

func TestPluginRun_CommandThatOnlyShowsItsHelp(t *testing.T) {
	// The plugin is not approved: a command that only groups runs nothing, so it
	// asks for nothing.
	r := newRunEnv(t, nestedFixtureCommands())

	assertNothingStarted := func(t *testing.T) {
		t.Helper()

		assert.Zero(t, r.logins, "no session is opened")
		assert.False(t, r.started(), "the plugin must not have run")
		assert.Empty(t, r.tenant.seen())
	}

	for _, args := range [][]string{{"checkmate", "report"}, {"checkmate", "report", "--help"}, {"checkmate", "export", "all"}} {
		t.Run("shows its help for "+strings.Join(args, " "), func(t *testing.T) {
			require.NoError(t, r.exec(args...))

			assert.Contains(t, r.stdout.String(), "Available Commands:")
			assert.Empty(t, r.stderr.String())
			assertNothingStarted(t)
		})
	}

	unknown := []struct {
		name string
		args []string
		want string
		list string
	}{
		{"an unknown command below report", []string{"checkmate", "report", "shw"}, `unknown command "shw" for "auth0 checkmate report"`, "show"},
		{"an unknown command below export all", []string{"checkmate", "export", "all", "csv"}, `unknown command "csv" for "auth0 checkmate export all"`, "json"},
		{"an unknown command with a flag before it", []string{"checkmate", "report", "--x", "show"}, `unknown flag "--x" for "auth0 checkmate report"`, ""},
	}

	for _, test := range unknown {
		t.Run("refuses "+test.name, func(t *testing.T) {
			err := r.exec(test.args...)

			require.Error(t, err)

			class, _ := reasonOf(err)
			assert.Equal(t, "usage", class)
			assert.Equal(t, exitGeneric, exitCodeForError(err))
			assert.Equal(t, test.want, err.Error())
			assertNothingStarted(t)

			if test.list != "" {
				assert.Contains(t, r.stderr.String(), "Available Commands:")
				assert.Contains(t, r.stderr.String(), test.list)
			}

			assert.Empty(t, r.stdout.String())
		})
	}

	t.Run("a machine gets the error only", func(t *testing.T) {
		err := r.exec("checkmate", "--agent-mode", "report", "shw")

		require.Error(t, err)

		class, _ := reasonOf(err)
		assert.Equal(t, "usage", class)
		assert.Empty(t, r.stderr.String(), "text before the JSON error would break it")
		assertNothingStarted(t)
	})

	t.Run("a command that runs is still asked for its approval", func(t *testing.T) {
		err := r.exec("checkmate", "report", "show")

		require.Error(t, err)

		_, reason := reasonOf(err)
		assert.Equal(t, "plugin_not_approved", reason)
		assertNothingStarted(t)
	})
}

func TestPluginRun_NestedAmbiguousSubcommand(t *testing.T) {
	// The flags depth and validators take a value, and mode is a switch.
	commands := nestedFixtureCommands()
	commands[1].Flags = append(commands[1].Flags, plugins.Flag{Name: "mode", Type: plugins.FlagTypeBool, Description: "A switch"})

	r := newRunEnv(t, commands)
	r.approve()

	refused := []struct {
		name string
		args []string
		word string
		path string
	}{
		{"a command that runs and has a command below it", []string{"checkmate", "scan", "--unknownbool", "secrets"}, "secrets", "auth0 checkmate scan"},
		{"a switch before the command below", []string{"checkmate", "scan", "--mode", "call", "secrets"}, "secrets", "auth0 checkmate scan"},
		{"a command that only shows its help, below the root command", []string{"checkmate", "--unknownbool", "report"}, "report", "auth0 checkmate"},
		{"the root command and the first word of a command below it", []string{"checkmate", "--unknownbool", "scan", "secrets"}, "scan", "auth0 checkmate"},
	}

	for _, test := range refused {
		t.Run("refuses "+test.name, func(t *testing.T) {
			err := r.exec(test.args...)

			require.Error(t, err)

			class, reason := reasonOf(err)
			assert.Equal(t, "usage", class)
			assert.Equal(t, "plugin_ambiguous_subcommand", reason)
			assert.Contains(t, err.Error(), strconv.Quote(test.word)+" is a command of "+test.path+",")
			assert.Zero(t, r.logins, "nothing starts before the call is refused")
			assert.False(t, r.started())
			assert.Empty(t, r.tenant.seen())
		})
	}

	allowed := []struct {
		name string
		args []string
		want []string
	}{
		{"the declared command, whatever follows it", []string{"checkmate", "scan", "secrets", "--unknownbool", "secrets"}, []string{"scan", "secrets", "--unknownbool", "secrets"}},
		{"the command below, whatever the command above had before it", []string{"checkmate", "scan", "secrets", "--mode"}, []string{"scan", "secrets", "--mode"}},
		{"a word that is not a command of the command that runs", []string{"checkmate", "scan", "--unknownbool", "other"}, []string{"scan", "--unknownbool", "other"}},
		{"a word of a command that is not directly below", []string{"checkmate", "--unknownbool", "secrets"}, []string{"--unknownbool", "secrets"}},
		{"a double dash before the word", []string{"checkmate", "scan", "--", "--unknownbool", "secrets"}, []string{"scan", "--", "--unknownbool", "secrets"}},
		{"a command without commands below it", []string{"checkmate", "report", "show", "--unknownbool", "show"}, []string{"report", "show", "--unknownbool", "show"}},
	}

	for _, test := range allowed {
		t.Run("allows "+test.name, func(t *testing.T) {
			require.NoError(t, r.exec(test.args...))

			assert.Equal(t, test.want, r.report(t).Args)
			assert.Equal(t, 1, r.logins)
		})
	}

	t.Run("help is not refused", func(t *testing.T) {
		require.NoError(t, r.exec("checkmate", "scan", "--unknownbool", "secrets", "--help"))

		assert.Zero(t, r.logins)
		assert.False(t, r.started())
	})
}

func TestPluginCompletion_NestedCommands(t *testing.T) {
	r := newRunEnv(t, nestedFixtureCommands())

	complete := func(t *testing.T, words ...string) []string {
		t.Helper()

		require.NoError(t, r.exec(append([]string{"__complete"}, words...)...))

		var offered []string

		for line := range strings.SplitSeq(r.stdout.String(), "\n") {
			// The last line is the directive, and a candidate may have a tab and a description.
			if line == "" || line[0] == ':' {
				continue
			}

			name, _, _ := strings.Cut(line, "\t")
			offered = append(offered, name)
		}

		assert.False(t, r.started())
		assert.Zero(t, r.logins)

		return offered
	}

	t.Run("the commands below a command", func(t *testing.T) {
		assert.Contains(t, complete(t, "checkmate", "scan", ""), "secrets")
		assert.Contains(t, complete(t, "checkmate", "report", ""), "show")
		assert.Contains(t, complete(t, "checkmate", "export", "all", ""), "json")
	})

	t.Run("the commands of the plugin", func(t *testing.T) {
		offered := complete(t, "checkmate", "")

		for _, name := range []string{"scan", "report", "export"} {
			assert.Contains(t, offered, name)
		}

		assert.NotContains(t, offered, "secrets", "a command below another is not offered at the top")
		assert.NotContains(t, offered, "show")
	})

	t.Run("the flags of the command", func(t *testing.T) {
		// A flag is offered from its first letters, and only for the command that
		// declares it.
		assert.Equal(t, []string{"--x"}, complete(t, "checkmate", "scan", "secrets", "--x"))
		assert.Empty(t, complete(t, "checkmate", "scan", "secrets", "--dep"))
		assert.Equal(t, []string{"--depth"}, complete(t, "checkmate", "scan", "--dep"))
		assert.Empty(t, complete(t, "checkmate", "scan", "--x"))
		assert.Equal(t, []string{"--format"}, complete(t, "checkmate", "report", "show", "--f"))
		assert.Equal(t, []string{"--validators"}, complete(t, "checkmate", "--va"))
	})
}

func TestCommandsJSON_NestedPluginCommands(t *testing.T) {
	r := newRunEnv(t, nestedFixtureCommands())

	var err error

	out := captureOutput(t, func() { err = r.exec("commands", "checkmate", "--flat", "--json") })
	require.NoError(t, err)

	var nodes []commandNode

	require.NoError(t, json.Unmarshal([]byte(out), &nodes), out)

	var paths []string
	for _, node := range nodes {
		paths = append(paths, node.Path)

		assert.True(t, node.Runnable, node.Path)
	}

	// There is an entry for each command that runs, and none for the ones that
	// only show their help.
	assert.ElementsMatch(t, []string{
		"auth0 checkmate",
		"auth0 checkmate scan",
		"auth0 checkmate scan secrets",
		"auth0 checkmate report show",
		"auth0 checkmate export all json",
	}, paths)
}
