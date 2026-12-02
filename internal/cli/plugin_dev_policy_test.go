package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/display"
	"github.com/auth0/auth0-cli/internal/plugins"
	"github.com/auth0/auth0-cli/internal/plugins/devlink"
	"github.com/auth0/auth0-cli/internal/plugins/devpolicy"
	"github.com/auth0/auth0-cli/internal/plugins/registry"
)

// realScopeFixture returns the scope table and the secret fields that the proxy
// tests use, which are the shape of the real ones.
func realScopeFixture(t *testing.T) (registry.ScopeTable, registry.SecretFields) {
	t.Helper()

	content, err := os.ReadFile(filepath.Join("..", "plugins", "proxy", "testdata", "scope-table.json"))
	require.NoError(t, err)

	var fixture struct {
		ScopeTable   registry.ScopeTable   `json:"scopeTable"`
		SecretFields registry.SecretFields `json:"secretFields"`
	}
	require.NoError(t, json.Unmarshal(content, &fixture))

	return fixture.ScopeTable, fixture.SecretFields
}

// cacheScopeTable publishes an index with the scope table and downloads it, so
// that the commands find it in the cache of the registry.
func (e *pluginEnv) cacheScopeTable(table registry.ScopeTable, fields registry.SecretFields) {
	e.t.Helper()

	e.publish(e.index(e.release("1.0.0")).SetScopeTable(table).SetSecretFields(fields))

	_, _, err := e.svc.client.EnsureFresh(context.Background())
	require.NoError(e.t, err)
}

// declareScopes makes the first command of the build declare exactly these scopes,
// and the others none.
func (b *devBuild) declareScopes(t *testing.T, names ...string) {
	t.Helper()

	scopes := make([]plugins.ScopePermission, 0, len(names))
	for _, name := range names {
		scopes = append(scopes, plugins.ScopePermission{Name: name, Reason: "Used by the test"})
	}

	b.Manifest.Commands[0].Permissions.Scopes = scopes

	for i := 1; i < len(b.Manifest.Commands); i++ {
		if b.Manifest.Commands[i].Permissions != nil {
			b.Manifest.Commands[i].Permissions.Scopes = []plugins.ScopePermission{}
		}
	}

	b.save(t)
}

func rule(method, path string, anyOf []string, fieldScopes ...string) registry.ScopeRule {
	return registry.ScopeRule{Method: method, Path: path, AnyOf: anyOf, FieldScopes: fieldScopes}
}

func TestGeneratePolicyCmd_Rules(t *testing.T) {
	tests := []struct {
		name     string
		declared []string
		want     []registry.ScopeRule
		warnings []string
	}{
		{
			name:     "the routes that the scopes of the call allow, with the declared scopes only",
			declared: []string{"read:users", "read:clients"},
			want: []registry.ScopeRule{
				rule("GET", "/api/v2/clients", []string{"read:clients"}),
				rule("GET", "/api/v2/clients/{id}", []string{"read:clients"}),
				rule("GET", "/api/v2/users", []string{"read:users"}),
				rule("GET", "/api/v2/users/{id}", []string{"read:users"}),
			},
		},
		{
			name:     "a write scope allows the write route and no read route",
			declared: []string{"update:clients"},
			want:     []registry.ScopeRule{rule("PATCH", "/api/v2/clients/{id}", []string{"update:clients"})},
		},
		{
			name:     "a field scope allows only the routes that list it",
			declared: []string{"read:connections_options"},
			want:     []registry.ScopeRule{rule("GET", "/api/v2/connections/{id}", []string{"read:connections_options"})},
		},
		{
			name:     "a field scope next to the scope of the call keeps them apart",
			declared: []string{"read:connections", "read:connections_options"},
			want: []registry.ScopeRule{
				rule("GET", "/api/v2/connections", []string{"read:connections"}),
				rule("GET", "/api/v2/connections/{id}", []string{"read:connections"}, "read:connections_options"),
			},
		},
		{
			name:     "a scope that no route lists is a warning and allows nothing",
			declared: []string{"read:clients", "read:made_up"},
			want: []registry.ScopeRule{
				rule("GET", "/api/v2/clients", []string{"read:clients"}),
				rule("GET", "/api/v2/clients/{id}", []string{"read:clients"}),
			},
			warnings: []string{"scope read:made_up allows no route in the scope table or the dev policy"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			e := newDevEnv(t)
			table, fields := realScopeFixture(t)
			e.cacheScopeTable(table, fields)

			build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)
			build.declareScopes(t, test.declared...)

			require.NoError(t, e.run("plugin", "dev", "policy", "generate", build.Dir, "--json-compact"))

			var got display.PluginPolicyGenerated
			require.NoError(t, json.Unmarshal(e.stdout.Bytes(), &got), e.stdout.String())

			samePath(t, filepath.Join(build.Dir, devpolicy.FileName), got.Path)
			assert.Equal(t, len(test.want), got.Rules)
			assert.Equal(t, append([]string{}, test.warnings...), got.Warnings)

			for _, warning := range test.warnings {
				assert.Contains(t, e.stderr.String(), warning)
			}

			file, err := devpolicy.Load(got.Path)
			require.NoError(t, err)
			assert.Equal(t, test.want, file.Rules)

			// What the command wrote is what a link accepts, and what validate finds
			// nothing wrong with.
			_, err = file.Index()
			require.NoError(t, err)

			// An unknown scope is a warning here and a problem there: the policy
			// has no rule for it, as validate says of any declared scope without one.
			if len(test.warnings) == 0 {
				assert.Empty(t, checkDevPolicyFile(build.Dir, &build.Manifest))
			}
		})
	}
}

// TestGeneratePolicyCmd_DoesNotWiden checks, against the whole scope table, that a
// rule is written exactly for the routes that a declared scope allows with the
// semantic of the proxy, and that no rule names a scope that is not declared.
func TestGeneratePolicyCmd_DoesNotWiden(t *testing.T) {
	table, _ := realScopeFixture(t)

	sets := [][]string{
		{"read:clients"},
		{"read:clients", "read:connections_options"},
		{"read:connections_options"},
		{"create:clients", "delete:clients", "read:stats"},
		{"read:users", "read:roles", "read:tenant_settings"},
	}

	for _, declared := range sets {
		t.Run(strings.Join(declared, " "), func(t *testing.T) {
			got := policyRules(&table, declared)

			for _, source := range table.Rules {
				allowed := slices.ContainsFunc(slices.Concat(source.AnyOf, source.FieldScopes), func(scope string) bool { return slices.Contains(declared, scope) })
				found := slices.ContainsFunc(got, func(r registry.ScopeRule) bool { return r.Method == source.Method && r.Path == source.Path })

				assert.Equal(t, allowed, found, "%s %s", source.Method, source.Path)
			}

			for _, r := range got {
				for _, scope := range slices.Concat(r.AnyOf, r.FieldScopes) {
					assert.Contains(t, declared, scope, "%s %s", r.Method, r.Path)
				}
			}
		})
	}
}

func TestGeneratePolicyCmd_Output(t *testing.T) {
	setup := func(t *testing.T) (*pluginEnv, devBuild) {
		t.Helper()

		e := newDevEnv(t)
		table, fields := realScopeFixture(t)
		e.cacheScopeTable(table, fields)

		build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)
		build.declareScopes(t, "read:clients", "read:users")

		return e, build
	}

	t.Run("the file is sorted, indented by two spaces, and ends with a line break", func(t *testing.T) {
		e, build := setup(t)

		require.NoError(t, e.run("plugin", "dev", "policy", "generate", build.Dir))

		want := `{
  "rules": [
    {
      "method": "GET",
      "path": "/api/v2/clients",
      "anyOf": [
        "read:clients"
      ]
    },
    {
      "method": "GET",
      "path": "/api/v2/clients/{id}",
      "anyOf": [
        "read:clients"
      ]
    },
    {
      "method": "GET",
      "path": "/api/v2/users",
      "anyOf": [
        "read:users"
      ]
    },
    {
      "method": "GET",
      "path": "/api/v2/users/{id}",
      "anyOf": [
        "read:users"
      ]
    }
  ]
}
`

		assert.Equal(t, want, readFile(t, filepath.Join(build.Dir, devpolicy.FileName)))
		assert.Contains(t, e.stderr.String(), "Wrote ")
		assert.Contains(t, e.stderr.String(), "4 rules")
		assert.Empty(t, e.stdout.String(), "a person gets no JSON")
	})

	t.Run("the same input gives the same bytes", func(t *testing.T) {
		e, build := setup(t)
		path := filepath.Join(build.Dir, devpolicy.FileName)

		require.NoError(t, e.run("plugin", "dev", "policy", "generate", build.Dir))
		first := readFile(t, path)

		require.NoError(t, e.run("plugin", "dev", "policy", "generate", build.Dir, "--force"))

		assert.Equal(t, first, readFile(t, path))
	})

	t.Run("the file is private", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("windows has no file modes")
		}

		e, build := setup(t)
		path := filepath.Join(build.Dir, devpolicy.FileName)

		require.NoError(t, e.run("plugin", "dev", "policy", "generate", build.Dir))

		info, err := os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

		require.NoError(t, os.Chmod(path, 0o644))
		require.NoError(t, e.run("plugin", "dev", "policy", "generate", build.Dir, "--force"))

		info, err = os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "a replaced file is private too")
	})

	t.Run("an existing file is not replaced without force", func(t *testing.T) {
		e, build := setup(t)
		build.writePolicy(t, "mine")

		err := e.run("plugin", "dev", "policy", "generate", build.Dir)

		require.Error(t, err)
		assertValidationError(t, err, "plugin_policy_exists")
		assert.Contains(t, err.Error(), "--force")
		assert.Equal(t, "mine", readFile(t, filepath.Join(build.Dir, devpolicy.FileName)))
		assert.Empty(t, e.stdout.String())

		require.NoError(t, e.run("plugin", "dev", "policy", "generate", build.Dir, "--force"))
		assert.Contains(t, readFile(t, filepath.Join(build.Dir, devpolicy.FileName)), `"/api/v2/clients"`)
	})

	t.Run("force does not write through a link", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("links need a privilege on windows")
		}

		e, build := setup(t)

		elsewhere := filepath.Join(t.TempDir(), "elsewhere.json")
		require.NoError(t, os.WriteFile(elsewhere, []byte("keep"), 0o600))
		require.NoError(t, os.Symlink(elsewhere, filepath.Join(build.Dir, devpolicy.FileName)))

		err := e.run("plugin", "dev", "policy", "generate", build.Dir)
		require.Error(t, err)
		assertValidationError(t, err, "plugin_policy_exists")

		require.NoError(t, e.run("plugin", "dev", "policy", "generate", build.Dir, "--force"))
		assert.Equal(t, "keep", readFile(t, elsewhere))
		assert.Contains(t, readFile(t, filepath.Join(build.Dir, devpolicy.FileName)), `"rules"`)
	})

	t.Run("the JSON result has the path, the rule count and the warnings", func(t *testing.T) {
		e, build := setup(t)

		require.NoError(t, e.run("plugin", "dev", "policy", "generate", build.Dir, "--json"))

		object := e.jsonObject()
		assert.ElementsMatch(t, []string{"path", "rules", "warnings"}, mapKeys(object))
		assert.EqualValues(t, 4, object["rules"])
		assert.Equal(t, []any{}, object["warnings"])
	})

	t.Run("takes the file or the current directory", func(t *testing.T) {
		e, build := setup(t)

		require.NoError(t, e.run("plugin", "dev", "policy", "generate", filepath.Join(build.Dir, devlink.ManifestName)))
		assert.FileExists(t, filepath.Join(build.Dir, devpolicy.FileName))

		t.Chdir(build.Dir)

		err := e.run("plugin", "dev", "policy", "generate")
		require.Error(t, err)
		assertValidationError(t, err, "plugin_policy_exists")

		require.NoError(t, e.run("plugin", "dev", "policy", "generate", "--force"))
	})

	t.Run("takes one output format", func(t *testing.T) {
		e, build := setup(t)

		require.Error(t, e.run("plugin", "dev", "policy", "generate", build.Dir, "--json", "--json-compact"))
		assert.NoFileExists(t, filepath.Join(build.Dir, devpolicy.FileName))
	})
}

func mapKeys(object map[string]any) []string {
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}

	return keys
}

func TestGeneratePolicyCmd_Refusals(t *testing.T) {
	t.Run("without a cached registry index it says how to download one", func(t *testing.T) {
		e := newDevEnv(t)
		build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)

		err := e.run("plugin", "dev", "policy", "generate", build.Dir)

		require.Error(t, err)
		assertValidationError(t, err, "plugin_scope_table_unavailable")
		assert.Contains(t, err.Error(), "not available offline")
		assert.Contains(t, err.Error(), "has not been downloaded yet")
		assert.Contains(t, err.Error(), "auth0 plugin search")
		assert.NoFileExists(t, filepath.Join(build.Dir, devpolicy.FileName))
		assert.Empty(t, e.stdout.String())
	})

	t.Run("an index with no scope table is no table", func(t *testing.T) {
		e := newDevEnv(t)
		e.publish(e.index(e.release("1.0.0")))
		_, _, err := e.svc.client.EnsureFresh(context.Background())
		require.NoError(t, err)

		build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)

		err = e.run("plugin", "dev", "policy", "generate", build.Dir)

		require.Error(t, err)
		assertValidationError(t, err, "plugin_scope_table_unavailable")
		assert.Contains(t, err.Error(), "lists no scope table")
		assert.Contains(t, err.Error(), "auth0 plugin search")
	})

	t.Run("scopes that allow no route write nothing", func(t *testing.T) {
		e := newDevEnv(t)
		table, fields := realScopeFixture(t)
		e.cacheScopeTable(table, fields)

		build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)
		build.declareScopes(t, "read:made_up")

		err := e.run("plugin", "dev", "policy", "generate", build.Dir)

		require.Error(t, err)
		assertValidationError(t, err, "plugin_policy_empty")
		assert.Contains(t, err.Error(), "read:made_up")
		assert.NoFileExists(t, filepath.Join(build.Dir, devpolicy.FileName))
	})

	t.Run("a manifest with problems writes nothing", func(t *testing.T) {
		e := newDevEnv(t)
		table, fields := realScopeFixture(t)
		e.cacheScopeTable(table, fields)

		build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)
		build.writeManifestText(t, `{"id":"auth0/checkmate"}`)

		err := e.run("plugin", "dev", "policy", "generate", build.Dir)

		require.Error(t, err)
		assertValidationError(t, err, "plugin_manifest_invalid")
		assert.NoFileExists(t, filepath.Join(build.Dir, devpolicy.FileName))
	})

	t.Run("a directory that cannot be read", func(t *testing.T) {
		e := newDevEnv(t)

		err := e.run("plugin", "dev", "policy", "generate", filepath.Join(t.TempDir(), "missing"))

		require.Error(t, err)
		assertValidationError(t, err, "plugin_manifest_invalid")
	})
}

func TestGeneratePolicyCmd_NeedsDevMode(t *testing.T) {
	for _, value := range devModeValues {
		t.Run("dev mode is "+value, func(t *testing.T) {
			e := newPluginEnv(t)
			t.Setenv(pluginDevModeEnv, value)

			build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)

			err := e.run("plugin", "dev", "policy", "generate", build.Dir)

			require.Error(t, err)
			assertValidationError(t, err, "plugin_dev_mode_required")
			assert.NoFileExists(t, filepath.Join(build.Dir, devpolicy.FileName))
		})
	}
}

// TestGeneratedPolicyLinks checks the way the command is meant to be used: what it
// writes is linked with no warning about the policy.
func TestGeneratedPolicyLinks(t *testing.T) {
	e := newDevEnv(t)
	table, fields := realScopeFixture(t)
	e.cacheScopeTable(table, fields)

	build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)
	build.declareScopes(t, "read:clients", "read:users")

	// The manifest is older than the file that is generated from it.
	past := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(build.Dir, devlink.ManifestName), past, past))

	require.NoError(t, e.run("plugin", "dev", "policy", "generate", build.Dir))
	require.NoError(t, e.run("plugin", "dev", "link", build.Dir, "--tenant", pluginTestTenant))

	assert.NotContains(t, e.stderr.String(), "There is no dev-policy.json")
	assert.NotContains(t, e.stderr.String(), "is older than plugin.json")

	require.NoError(t, e.run("plugin", "dev", "validate", build.Dir, "--json-compact"))
	assert.JSONEq(t, `{"valid":true,"problems":[],"warnings":[]}`, e.stdout.String())
}

func TestLinkPluginCmd_DevPolicyAge(t *testing.T) {
	older := "is older than plugin.json"

	// Sets the time of the last change of the file.
	ageOf := func(t *testing.T, path string, age time.Duration) {
		t.Helper()

		when := time.Now().Add(-age)
		require.NoError(t, os.Chtimes(path, when, when))
	}

	t.Run("a policy older than plugin.json is warned about and the link is made", func(t *testing.T) {
		e := newDevEnv(t)
		build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)
		build.writePolicy(t, fixturePolicy)

		ageOf(t, filepath.Join(build.Dir, devpolicy.FileName), 2*time.Hour)
		ageOf(t, filepath.Join(build.Dir, devlink.ManifestName), time.Hour)

		require.NoError(t, e.run("plugin", "dev", "link", build.Dir, "--tenant", pluginTestTenant))

		out := e.stderr.String()
		assert.Contains(t, out, older)
		assert.Contains(t, out, "auth0 plugin dev policy generate "+build.Dir+" --force")
		assert.Contains(t, e.links(), pluginTestID, "the link is made")
	})

	t.Run("a policy older than plugin.json does not change the JSON result", func(t *testing.T) {
		e := newDevEnv(t)
		build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)
		build.writePolicy(t, fixturePolicy)

		ageOf(t, filepath.Join(build.Dir, devpolicy.FileName), 2*time.Hour)

		require.NoError(t, e.run("plugin", "dev", "link", build.Dir, "--tenant", pluginTestTenant, "--json"))

		assert.Contains(t, e.stderr.String(), older)
		assert.ElementsMatch(t, []string{"id", "version", "path", "bin", "banner", "approvalRequired", "approveCommand", "replacesInstalled"}, mapKeys(e.jsonObject()))
	})

	t.Run("a policy that is not older has no warning", func(t *testing.T) {
		e := newDevEnv(t)
		build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)
		build.writePolicy(t, fixturePolicy)

		ageOf(t, filepath.Join(build.Dir, devlink.ManifestName), 2*time.Hour)
		ageOf(t, filepath.Join(build.Dir, devpolicy.FileName), time.Hour)

		require.NoError(t, e.run("plugin", "dev", "link", build.Dir, "--tenant", pluginTestTenant))

		assert.NotContains(t, e.stderr.String(), older)
	})

	t.Run("a policy file that was given is not compared with plugin.json", func(t *testing.T) {
		e := newDevEnv(t)
		build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)

		other := filepath.Join(t.TempDir(), "policy.json")
		require.NoError(t, os.WriteFile(other, []byte(fixturePolicy), 0o600))
		ageOf(t, other, 2*time.Hour)

		require.NoError(t, e.run("plugin", "dev", "link", build.Dir, "--policy", other))

		assert.NotContains(t, e.stderr.String(), older)
	})

	t.Run("a missing policy says how to generate one and the link is made", func(t *testing.T) {
		e := newDevEnv(t)
		build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)

		require.NoError(t, e.run("plugin", "dev", "link", build.Dir, "--tenant", pluginTestTenant, "--json"))

		assert.Contains(t, e.stderr.String(), "auth0 plugin dev policy generate "+build.Dir)
		assert.Contains(t, e.links(), pluginTestID)
	})

	t.Run("a policy that cannot be used is still a failure", func(t *testing.T) {
		e := newDevEnv(t)
		build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)
		build.writePolicy(t, `{"rules":`)

		ageOf(t, filepath.Join(build.Dir, devpolicy.FileName), 2*time.Hour)

		err := e.run("plugin", "dev", "link", build.Dir)

		require.Error(t, err)
		assertValidationError(t, err, "plugin_link_invalid")
		assert.NotContains(t, e.stderr.String(), older)
	})
}

func TestValidatePluginCmd_FieldScopes(t *testing.T) {
	// The rule allows the call with read:connections, and with read:connections_options too.
	const fieldPolicy = `{"rules":[{"method":"GET","path":"/api/v2/connections/{id}","anyOf":["read:connections"],"fieldScopes":["read:connections_options"]}]}`

	tests := []struct {
		name     string
		declared []string
		policy   string
		want     []display.PluginProblem
	}{
		{name: "a field scope that a rule lists is accepted", declared: []string{"read:connections_options"}, policy: fieldPolicy},
		{name: "the scope of the call and its field scope are accepted", declared: []string{"read:connections", "read:connections_options"}, policy: fieldPolicy},
		{
			name:     "a field scope that no rule lists is a problem",
			declared: []string{"read:connections_options", "read:client_keys"},
			policy:   fieldPolicy,
			want:     []display.PluginProblem{{Path: "dev-policy.json", Message: "scope read:client_keys is declared in plugin.json but no rule allows it"}},
		},
		{
			name:     "a rule whose field scope is not declared allows nothing the plugin uses",
			declared: []string{"read:clients"},
			policy: `{"rules":[
				{"method":"GET","path":"/api/v2/clients","anyOf":["read:clients"]},
				{"method":"GET","path":"/api/v2/connections/{id}","anyOf":["read:connections"],"fieldScopes":["read:connections_options"]}
			]}`,
			want: []display.PluginProblem{{Path: "dev-policy.json", Message: "rule GET /api/v2/connections/{id} allows only scopes that plugin.json does not declare"}},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			e := newDevEnv(t)
			build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)
			build.declareScopes(t, test.declared...)
			build.writePolicy(t, test.policy)

			err := e.run("plugin", "dev", "validate", build.Dir, "--json")

			var got display.PluginValidation
			require.NoError(t, json.Unmarshal(e.stdout.Bytes(), &got), e.stdout.String())

			if len(test.want) == 0 {
				require.NoError(t, err)
				assert.True(t, got.Valid)

				return
			}

			require.Error(t, err)
			assertValidationError(t, err, "plugin_manifest_invalid")
			require.Len(t, got.Problems, len(test.want))

			for n, want := range test.want {
				assert.Equal(t, want.Path, got.Problems[n].Path)
				assert.Contains(t, got.Problems[n].Message, want.Message)
			}
		})
	}
}

func TestValidatePluginCmd_ScopeRouteWarnings(t *testing.T) {
	warning := func(name string) string {
		return "scope " + name + " allows no route in the scope table or the dev policy"
	}

	tests := []struct {
		name     string
		cache    bool
		policy   string
		declared []string
		warnings []string
	}{
		{name: "scopes that the table lists", cache: true, declared: []string{"read:clients", "read:users"}},
		{name: "a field scope that the table lists", cache: true, declared: []string{"read:connections_options"}},
		{name: "a scope that the table lists for no route", cache: true, declared: []string{"read:made_up"}, warnings: []string{warning("read:made_up")}},
		{
			name:     "one warning for each such scope, in the order of the names",
			cache:    true,
			declared: []string{"read:zzz", "read:clients", "read:aaa"},
			warnings: []string{warning("read:aaa"), warning("read:zzz")},
		},
		{name: "no copy of the table, nothing to say", declared: []string{"read:made_up"}},
		{
			name:     "a dev policy that can be used says it with a problem, not a second time with a warning",
			cache:    true,
			policy:   fixturePolicy,
			declared: []string{"read:clients", "read:users"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			e := newDevEnv(t)

			if test.cache {
				table, fields := realScopeFixture(t)
				e.cacheScopeTable(table, fields)
			}

			build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)
			build.declareScopes(t, test.declared...)

			if test.policy != "" {
				build.writePolicy(t, test.policy)
			}

			require.NoError(t, e.run("plugin", "dev", "validate", build.Dir, "--json-compact"), "a warning is not a problem")

			want, err := json.Marshal(map[string]any{"valid": true, "problems": []string{}, "warnings": append([]string{}, test.warnings...)})
			require.NoError(t, err)

			assert.JSONEq(t, string(want), e.stdout.String())
			assert.Equal(t, len(test.warnings), strings.Count(e.stderr.String(), "allows no route"), e.stderr.String())

			for _, w := range test.warnings {
				assert.Contains(t, e.stderr.String(), w)
			}
		})
	}

	t.Run("comes after the warnings about placeholder reasons", func(t *testing.T) {
		e := newDevEnv(t)
		table, fields := realScopeFixture(t)
		e.cacheScopeTable(table, fields)

		build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)
		build.declareScopes(t, "read:clients", "read:made_up")
		build.Manifest.Commands[0].Permissions.Scopes[0].Reason = "Replace this with the reason the plugin needs read:clients."
		build.save(t)

		require.NoError(t, e.run("plugin", "dev", "validate", build.Dir, "--json-compact"))

		var got display.PluginValidation
		require.NoError(t, json.Unmarshal(e.stdout.Bytes(), &got), e.stdout.String())

		require.Len(t, got.Warnings, 2)
		assert.Contains(t, got.Warnings[0], "placeholder reason")
		assert.Equal(t, warning("read:made_up"), got.Warnings[1])
	})

	t.Run("a broken copy of the table is no failure", func(t *testing.T) {
		e := newDevEnv(t)
		table, fields := realScopeFixture(t)
		e.cacheScopeTable(table, fields)

		files, err := os.ReadDir(e.svc.client.Dir)
		require.NoError(t, err)
		require.NotEmpty(t, files)
		require.NoError(t, os.RemoveAll(e.svc.client.Dir))
		require.NoError(t, os.MkdirAll(e.svc.client.Dir, 0o700))

		build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)
		build.declareScopes(t, "read:made_up")

		require.NoError(t, e.run("plugin", "dev", "validate", build.Dir, "--json-compact"))
		assert.JSONEq(t, `{"valid":true,"problems":[],"warnings":[]}`, e.stdout.String())
	})
}

// TestValidatePluginCmd_FlagAndExitCodeRules checks that the rules of flags and of
// exit codes, which the manifest validator owns, are reported by the command with
// the JSON path of the field in plugin.json.
func TestValidatePluginCmd_FlagAndExitCodeRules(t *testing.T) {
	flag := func(mutate func(*plugins.Flag)) func(*plugins.Command) {
		return func(command *plugins.Command) {
			f := plugins.Flag{Name: "mode", Type: plugins.FlagTypeString, Description: "The mode"}
			mutate(&f)
			command.Flags = []plugins.Flag{f}
		}
	}

	codes := func(codes ...plugins.ExitCode) func(*plugins.Command) {
		return func(command *plugins.Command) { command.ExitCodes = codes }
	}

	tests := []struct {
		name   string
		change func(*plugins.Command)
		path   string
		in     string
		count  int // The problems of the field, one unless the schema says more than once.
	}{
		{"a default that is not in the enum", flag(func(f *plugins.Flag) { f.Default = "slow"; f.Enum = []string{"fast", "safe"} }), "commands[0].flags[0].default", "enum", 1},
		{"a default that is not of the type", flag(func(f *plugins.Flag) { f.Type = plugins.FlagTypeInt; f.Default = "many" }), "commands[0].flags[0].default", "many", 1},
		{"a duplicate enum value", flag(func(f *plugins.Flag) { f.Enum = []string{"fast", "fast"} }), "commands[0].flags[0].enum", "are equal", 1},
		{"an empty enum value", flag(func(f *plugins.Flag) { f.Enum = []string{"fast", ""} }), "commands[0].flags[0].enum[1]", "does not match pattern", 2},
		{"a required flag with a default", flag(func(f *plugins.Flag) { f.Required = true; f.Default = "fast" }), "commands[0].flags[0].default", "required", 1},
		{"a bool flag that is required", flag(func(f *plugins.Flag) { f.Type = plugins.FlagTypeBool; f.Required = true }), "commands[0].flags[0].required", "bool", 1},
		{"a bool flag with an enum", flag(func(f *plugins.Flag) { f.Type = plugins.FlagTypeBool; f.Enum = []string{"true"} }), "commands[0].flags[0].enum", "bool", 1},
		{"an exit code of zero", codes(plugins.ExitCode{Code: 0, Meaning: "ok"}), "commands[0].exitCodes[0].code", "", 1},
		{"an exit code above 255", codes(plugins.ExitCode{Code: 256, Meaning: "big"}), "commands[0].exitCodes[0].code", "", 1},
		{"an exit code twice", codes(plugins.ExitCode{Code: 3, Meaning: "a"}, plugins.ExitCode{Code: 3, Meaning: "b"}), "commands[0].exitCodes[1].code", "3", 1},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			e := newDevEnv(t)
			build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)
			test.change(&build.Manifest.Commands[0])
			build.save(t)

			err := e.run("plugin", "dev", "validate", build.Dir, "--json")

			require.Error(t, err)
			assertValidationError(t, err, "plugin_manifest_invalid")

			var got display.PluginValidation
			require.NoError(t, json.Unmarshal(e.stdout.Bytes(), &got), e.stdout.String())

			assert.False(t, got.Valid)
			require.Len(t, got.Problems, max(test.count, 1), e.stdout.String())

			for _, problem := range got.Problems {
				assert.Equal(t, test.path, problem.Path)
			}

			assert.Contains(t, got.Problems[0].Message, test.in)
		})
	}

	t.Run("flags and exit codes that follow the rules are valid", func(t *testing.T) {
		e := newDevEnv(t)
		build := writeDevBuild(t, "1.0.0", fixtureCommands(), stubExecutable)
		build.Manifest.Commands[0].Flags = []plugins.Flag{
			{Name: "mode", Type: plugins.FlagTypeString, Description: "The mode", Default: "fast", Enum: []string{"fast", "safe"}},
			{Name: "depth", Type: plugins.FlagTypeInt, Description: "The depth", Required: true},
		}
		build.Manifest.Commands[0].ExitCodes = []plugins.ExitCode{{Code: 1, Meaning: "a check failed"}, {Code: 255, Meaning: "the plugin crashed"}}
		build.save(t)

		require.NoError(t, e.run("plugin", "dev", "validate", build.Dir, "--json-compact"))
		assert.JSONEq(t, `{"valid":true,"problems":[],"warnings":[]}`, e.stdout.String())
	})
}
