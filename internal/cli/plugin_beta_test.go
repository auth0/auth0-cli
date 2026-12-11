package cli

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/plugins/registry"
)

// TestPluginCommands_ShowTheStabilityOfAPrerelease checks the tag in the text of
// search, info and list, and the stability in their JSON and CSV output.
func TestPluginCommands_ShowTheStabilityOfAPrerelease(t *testing.T) {
	newEnv := func(t *testing.T) *pluginEnv {
		t.Helper()

		e := newPluginEnv(t)
		e.publish(e.index(e.release("1.0.0"), e.release("1.1.0-beta.1")))
		e.install("1.1.0-beta.1")

		return e
	}

	t.Run("search", func(t *testing.T) {
		e := newEnv(t)

		require.NoError(t, e.run("plugin", "search"))
		assert.Regexp(t, `auth0/checkmate\s+1\.1\.0-beta\.1 \[beta\]\s+yes`, e.stdout.String())

		require.NoError(t, e.run("plugin", "search", "--csv"))
		assert.Equal(t, "ID,Version,Installed,Description,Stability\nauth0/checkmate,1.1.0-beta.1,yes,Test plugin auth0/checkmate,beta\n", e.stdout.String())

		require.NoError(t, e.run("plugin", "search", "--json-compact"))

		var found []map[string]any
		require.NoError(t, json.Unmarshal(e.stdout.Bytes(), &found))
		require.Len(t, found, 1)
		assert.Equal(t, "1.1.0-beta.1", found[0]["version"])
		assert.Equal(t, "beta", found[0]["stability"])
	})

	t.Run("list", func(t *testing.T) {
		e := newEnv(t)

		require.NoError(t, e.run("plugin", "list"))
		assert.Regexp(t, `auth0/checkmate\s+1\.1\.0-beta\.1 \[beta\]\s+yes`, e.stdout.String())

		require.NoError(t, e.run("plugin", "list", "--csv"))
		assert.Regexp(t, `^ID,Version,Pinned,Previous,Size,Stability\nauth0/checkmate,1\.1\.0-beta\.1,yes,,[^,]+,beta\n$`, e.stdout.String())

		require.NoError(t, e.run("plugin", "list", "--json-compact"))

		var listed []map[string]any
		require.NoError(t, json.Unmarshal(e.stdout.Bytes(), &listed))
		require.Len(t, listed, 1)
		assert.Equal(t, "beta", listed[0]["stability"])
	})

	t.Run("info of the beta and of the release", func(t *testing.T) {
		e := newEnv(t)

		require.NoError(t, e.run("plugin", "info", "checkmate"))
		assert.Regexp(t, `VERSION\s+1\.1\.0-beta\.1 \[beta\]`, e.stdout.String())
		assert.Regexp(t, `VERSIONS\s+1\.1\.0-beta\.1 \[beta\] \(latest\), 1\.0\.0`, e.stdout.String())
		assert.Regexp(t, `INSTALLED\s+1\.1\.0-beta\.1 \[beta\]`, e.stdout.String())

		require.NoError(t, e.run("plugin", "info", "checkmate@1.0.0", "--json-compact"))
		assert.Equal(t, "stable", e.jsonObject()["stability"])

		require.NoError(t, e.run("plugin", "info", "checkmate@1.1.0-beta.1", "--json-compact"))
		assert.Equal(t, "beta", e.jsonObject()["stability"])
	})

	t.Run("a stable plugin has no tag", func(t *testing.T) {
		e := newPluginEnv(t)
		e.publish(e.index(e.release("1.0.0")))

		require.NoError(t, e.run("plugin", "search"))
		assert.NotContains(t, e.stdout.String(), "[")
	})
}

// TestUpdatePluginCmd_Prereleases checks the update decisions through the command.
func TestUpdatePluginCmd_Prereleases(t *testing.T) {
	tests := []struct {
		name      string
		installed string
		listed    []string
		want      string
	}{
		{"one beta to the next", "1.0.0-beta.1", []string{"1.0.0-beta.1", "1.0.0-beta.2"}, "1.0.0-beta.2"},
		{"a beta to the release", "1.0.0-beta.2", []string{"1.0.0-beta.2", "1.0.0"}, "1.0.0"},
		{"a release never goes to a lower prerelease", "1.0.0", []string{"1.0.0", "1.0.0-rc.1"}, "1.0.0"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			e := newPluginEnv(t)

			first := e.release(test.installed)
			e.publish(e.index(first))
			e.install(test.installed)

			listed := make([]registry.VersionRecord, 0, len(test.listed))
			for _, version := range test.listed {
				listed = append(listed, e.release(version))
			}

			e.republish(e.index(listed...))

			require.NoError(t, e.run("plugin", "update", "checkmate", "--tenant", pluginTestTenant))
			assert.Equal(t, test.want, e.activeVersion(pluginTestID))
		})
	}
}
