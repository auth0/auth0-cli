package cli

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/plugins"
	"github.com/auth0/auth0-cli/internal/plugins/proxy"
)

// keptSecretCommands returns a plugin with two commands that can read clients.
// Only the root command asks to keep the secret of a client, with the given path.
func keptSecretCommands(path string) []plugins.Command {
	keeping := fixturePermissions([]string{"read:clients"})
	keeping.Secrets = []plugins.SecretPermission{{Path: path, Reason: "Compares the secret."}}

	return []plugins.Command{
		{Name: pluginTestBin, Description: "Check a tenant", Permissions: keeping},
		{Name: "other", Description: "Check another thing", Permissions: fixturePermissions([]string{"read:clients"})},
	}
}

func TestPluginRun_KeptSecrets(t *testing.T) {
	r := newRunEnv(t, keptSecretCommands("$.clients[*].client_secret"))
	r.approve()

	t.Run("the command that asked for it gets the value", func(t *testing.T) {
		require.NoError(t, r.exec("checkmate", "--mode=call", "--path=/api/v2/clients"))

		assert.Contains(t, r.stdout.String(), "status=200")
		assert.Contains(t, r.stdout.String(), `"client_secret":"shh"`)
	})

	t.Run("another command of the plugin does not", func(t *testing.T) {
		require.NoError(t, r.exec("checkmate", "other", "--mode=call", "--path=/api/v2/clients"))

		assert.Contains(t, r.stdout.String(), "status=200")
		assert.Contains(t, r.stdout.String(), `"name":"app"`)
		assert.NotContains(t, r.stdout.String(), "shh")
		assert.NotContains(t, r.stdout.String(), "client_secret")
	})

	t.Run("a run after another command does not keep what it kept", func(t *testing.T) {
		require.NoError(t, r.exec("checkmate", "other", "--mode=call", "--path=/api/v2/clients"))
		require.NoError(t, r.exec("checkmate", "--mode=call", "--path=/api/v2/clients"))

		assert.Contains(t, r.stdout.String(), `"client_secret":"shh"`)
	})
}

// The index and the manifest are checked when a plugin is installed, so a path
// that cannot be kept never gets as far as a run. The check of the run is the last
// line of defence, and it is tested on its own.
func TestPluginCommand_KeepSecretsThatAreNotValid(t *testing.T) {
	r := newRunEnv(t, keptSecretCommands("$.clients[*].client_secret"))

	index, _, err := r.svc.client.Load(context.Background())
	require.NoError(t, err)

	policy, err := proxy.NewPolicy(index)
	require.NoError(t, err)

	p := &pluginCommand{cli: r.cli, id: pluginTestID, version: "1.0.0"}

	t.Run("a path that is not a secret path", func(t *testing.T) {
		command := plugins.Command{Name: pluginTestBin, Permissions: fixturePermissions(nil)}
		command.Permissions.Secrets = []plugins.SecretPermission{{Path: "clients.client_secret", Reason: "Compares the secret."}}

		kept, err := p.keepSecrets(policy, command)

		require.Error(t, err)
		assert.Nil(t, kept)

		class, reason := reasonOf(err)
		assert.Equal(t, "validation", class)
		assert.Equal(t, "plugin_secret_invalid", reason)
		assert.ErrorIs(t, err, proxy.ErrInvalidKeptSecret)
		assert.Contains(t, err.Error(), "checkmate")
		assert.Contains(t, err.Error(), `"checkmate"`, "the command is named")
		assert.NotContains(t, err.Error(), "client_secret", "the path is not repeated")
	})

	t.Run("too many paths", func(t *testing.T) {
		command := plugins.Command{Name: "scan", Permissions: fixturePermissions(nil)}

		for n := range 11 {
			command.Permissions.Secrets = append(command.Permissions.Secrets, plugins.SecretPermission{Path: "$.field" + strconv.Itoa(n), Reason: "Needed."})
		}

		_, err := p.keepSecrets(policy, command)

		require.Error(t, err)
		assert.Equal(t, "plugin_secret_invalid", errorReason(err))
		assert.Contains(t, err.Error(), `"scan"`)
	})

	t.Run("no secrets, the policy as it is", func(t *testing.T) {
		kept, err := p.keepSecrets(policy, plugins.Command{Name: pluginTestBin})

		require.NoError(t, err)
		assert.Same(t, policy, kept)
	})
}

func TestPluginHelp_ExitCodes(t *testing.T) {
	manifest := func(codes []plugins.ExitCode) *plugins.Manifest {
		return &plugins.Manifest{ID: pluginTestID, Version: "1.0.0", Description: "Checks", Commands: []plugins.Command{
			{Name: pluginTestBin, Description: "Check a tenant", ExitCodes: codes},
			{Name: "scan", Description: "Scan", ExitCodes: codes},
		}}
	}

	tests := []struct {
		name  string
		codes []plugins.ExitCode
		want  string
	}{
		{
			name:  "sorted by code",
			codes: []plugins.ExitCode{{Code: 10, Meaning: "Findings were reported."}, {Code: 2, Meaning: "The tenant could not be reached."}, {Code: 1, Meaning: "Failed."}},
			want:  "Exit codes:\n  1   Failed.\n  2   The tenant could not be reached.\n  10  Findings were reported.",
		},
		{
			name:  "a meaning is cleaned",
			codes: []plugins.ExitCode{{Code: 3, Meaning: "bad\x1b[2Jmeaning\nfake line\r  0  fake\u202e"}},
			want:  "Exit codes:\n  3  bad\ufffd[2Jmeaning\ufffdfake line\ufffd  0  fake\ufffd",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := &cobra.Command{Use: "auth0"}
			top := newPluginCommand(&cli{}, root, pluginTestID, manifest(test.codes))
			scan, _, err := top.Find([]string{"scan"})
			require.NoError(t, err)

			for _, command := range []*cobra.Command{top, scan} {
				assert.Contains(t, command.Long, test.want)
				assert.Equal(t, 1, strings.Count(command.Long, "Exit codes:"), "one section, and the text of a meaning cannot add a line")
				assert.NotContains(t, command.Long, "\x1b")
			}
		})
	}

	t.Run("none, no section", func(t *testing.T) {
		root := &cobra.Command{Use: "auth0"}
		top := newPluginCommand(&cli{}, root, pluginTestID, manifest(nil))
		scan, _, err := top.Find([]string{"scan"})
		require.NoError(t, err)

		assert.NotContains(t, top.Long, "Exit codes")
		assert.NotContains(t, scan.Long, "Exit codes")
	})

	t.Run("only the command that has them", func(t *testing.T) {
		m := manifest(nil)
		m.Commands[1].ExitCodes = []plugins.ExitCode{{Code: 4, Meaning: "Nothing found."}}

		root := &cobra.Command{Use: "auth0"}
		top := newPluginCommand(&cli{}, root, pluginTestID, m)
		scan, _, err := top.Find([]string{"scan"})
		require.NoError(t, err)

		assert.NotContains(t, top.Long, "Exit codes")
		assert.Contains(t, scan.Long, "Exit codes:\n  4  Nothing found.")
	})
}
