package registry_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/plugins"
	"github.com/auth0/auth0-cli/internal/plugins/registry"
	"github.com/auth0/auth0-cli/internal/plugins/registry/registrytest"
)

// schemaEnum returns the enum found at path in the embedded schema.
func schemaEnum(t *testing.T, path ...any) []string {
	t.Helper()

	var schema map[string]any
	require.NoError(t, json.Unmarshal(registry.IndexSchema(), &schema))

	var values []string
	for _, value := range follow(schema, path).([]any) {
		values = append(values, value.(string))
	}

	return values
}

func TestIndexSchema(t *testing.T) {
	t.Run("targets draft 2020-12", func(t *testing.T) {
		var schema map[string]any
		require.NoError(t, json.Unmarshal(registry.IndexSchema(), &schema))
		assert.Equal(t, "https://json-schema.org/draft/2020-12/schema", schema["$schema"])
	})

	t.Run("lets the index grow new fields", func(t *testing.T) {
		var schema map[string]any
		require.NoError(t, json.Unmarshal(registry.IndexSchema(), &schema))

		assert.NotContains(t, schema, "additionalProperties")

		for _, name := range []string{"plugin", "versionRecord", "artifact"} {
			assert.NotContains(t, follow(schema, []any{"$defs", name}), "additionalProperties", name)
		}
	})

	t.Run("never lets a permission go unnoticed", func(t *testing.T) {
		var schema map[string]any
		require.NoError(t, json.Unmarshal(registry.IndexSchema(), &schema))

		assert.Equal(t, false, follow(schema, []any{"$defs", "permissions", "additionalProperties"}))
	})

	t.Run("returns a copy that cannot change the embedded schema", func(t *testing.T) {
		first := registry.IndexSchema()
		original := string(first)
		first[0] = 'X'

		assert.Equal(t, original, string(registry.IndexSchema()))

		_, err := registry.ParseIndex(registrytest.NewIndexBuilder().Build())
		assert.NoError(t, err)
	})

	t.Run("lists the same platforms as the manifest", func(t *testing.T) {
		var got []string
		for _, platform := range plugins.AllPlatforms() {
			got = append(got, string(platform))
		}

		assert.Equal(t, schemaEnum(t, "$defs", "platform", "enum"), got)
	})

	t.Run("lists the same artifact formats as the constants", func(t *testing.T) {
		got := []string{
			string(registry.ArtifactFormatRaw), string(registry.ArtifactFormatTarGz), string(registry.ArtifactFormatZip),
		}

		assert.Equal(t, schemaEnum(t, "$defs", "artifact", "properties", "format", "enum"), got)
	})

	t.Run("describes permissions like the manifest schema", func(t *testing.T) {
		var index, manifest map[string]any
		require.NoError(t, json.Unmarshal(registry.IndexSchema(), &index))
		require.NoError(t, json.Unmarshal(plugins.ManifestSchema(), &manifest))

		for _, property := range []string{"scopes", "hosts", "files", "env"} {
			path := []any{"$defs", "permissions", "properties", property}
			assert.Equal(t, follow(manifest, path), follow(index, path), property)
		}
	})

	t.Run("shares the text, command name and engines rules with the manifest schema", func(t *testing.T) {
		var index, manifest map[string]any
		require.NoError(t, json.Unmarshal(registry.IndexSchema(), &index))
		require.NoError(t, json.Unmarshal(plugins.ManifestSchema(), &manifest))

		for _, name := range []string{"text", "commandName", "httpsURL"} {
			path := []any{"$defs", name}
			assert.Equal(t, follow(manifest, path), follow(index, path), name)
		}

		for _, keyword := range []string{"type", "pattern", "maxLength"} {
			assert.Equal(t, follow(manifest, []any{"properties", "version", keyword}), follow(index, []any{"$defs", "version", keyword}), "version "+keyword)
		}

		manifestEngines := follow(manifest, []any{"properties", "engines", "properties", "auth0-cli"})
		indexEngines := follow(index, []any{"$defs", "versionRecord", "properties", "engines", "properties", "auth0-cli"})
		assert.Equal(t, manifestEngines, indexEngines)

		assert.Equal(t, map[string]any{"$ref": "#/$defs/commandName"},
			follow(index, []any{"$defs", "versionRecord", "properties", "commands", "items", "properties", "name"}))
	})
}

func TestParseIndex(t *testing.T) {
	data := registrytest.NewIndexBuilder().
		SetVersion(12).
		SetExpires(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)).
		AddPlugin(registrytest.NewPlugin(testPluginID, registrytest.NewVersion("1.0.0"))).
		Build()

	index, err := registry.ParseIndex(data)

	require.NoError(t, err)
	assert.Equal(t, 1, index.FormatVersion)
	assert.Equal(t, 12, index.Version)
	assert.Equal(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), index.Expires)
	assert.Len(t, index.Plugins, 1)
}

func TestIndex_Lookups(t *testing.T) {
	data := registrytest.NewIndexBuilder().
		AddPlugin(registrytest.NewPlugin("auth0/one", registrytest.NewVersion("1.0.0"), registrytest.NewVersion("1.1.0"))).
		AddRefPlugin(registrytest.NewPlugin("auth0/two", registrytest.NewVersion("3.0.0"))).
		Revoke("auth0/one", "1.0.0", "Leaks tokens").
		Deprecate(registry.Deprecation{ID: "auth0/one", Message: "Use the new plugin", Replacement: "auth0/two"}).
		Deprecate(registry.Deprecation{ID: "auth0/one", Version: "1.1.0", Message: "Has a known issue"}).
		Deprecate(registry.Deprecation{ID: "auth0/two", Version: "3.0.0", Message: "Too old"}).
		Build()

	index, err := registry.ParseIndex(data)
	require.NoError(t, err)

	t.Run("FindPlugin", func(t *testing.T) {
		plugin, found := index.FindPlugin("auth0/one")
		require.True(t, found)
		assert.Equal(t, "auth0/one", plugin.ID)

		_, found = index.FindPlugin("auth0/missing")
		assert.False(t, found)
	})

	t.Run("Plugin.Version", func(t *testing.T) {
		plugin, _ := index.FindPlugin("auth0/one")

		record, found := plugin.Version("1.1.0")
		require.True(t, found)
		assert.Equal(t, "1.1.0", record.Version)

		_, found = plugin.Version("2.0.0")
		assert.False(t, found)

		ref, _ := index.FindPlugin("auth0/two")
		_, found = ref.Version("3.0.0")
		assert.False(t, found, "the versions of a ref plugin come from Client.Versions")
	})

	t.Run("Revoked", func(t *testing.T) {
		tests := []struct {
			id, version string
			want        bool
		}{
			{id: "auth0/one", version: "1.0.0", want: true},
			{id: "auth0/one", version: "1.1.0"},
			{id: "auth0/two", version: "1.0.0"},
		}

		for _, test := range tests {
			revocation, found := index.Revoked(test.id, test.version)
			assert.Equal(t, test.want, found, "%s %s", test.id, test.version)

			if test.want {
				assert.Equal(t, "Leaks tokens", revocation.Reason)
			}
		}
	})

	t.Run("Deprecation", func(t *testing.T) {
		tests := []struct {
			name        string
			id, version string
			wantMessage string
		}{
			{name: "the whole plugin", id: "auth0/one", version: "1.0.0", wantMessage: "Use the new plugin"},
			{name: "a version wins over the whole plugin", id: "auth0/one", version: "1.1.0", wantMessage: "Has a known issue"},
			{name: "only one version", id: "auth0/two", version: "3.0.0", wantMessage: "Too old"},
			{name: "another version of that plugin", id: "auth0/two", version: "3.1.0"},
			{name: "an unknown plugin", id: "auth0/missing", version: "1.0.0"},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				deprecation, found := index.Deprecation(test.id, test.version)

				assert.Equal(t, test.wantMessage != "", found)
				assert.Equal(t, test.wantMessage, deprecation.Message)
			})
		}

		deprecation, _ := index.Deprecation("auth0/one", "1.0.0")
		assert.Equal(t, "auth0/two", deprecation.Replacement)
	})
}

func TestPolicy_WithDefaults(t *testing.T) {
	tests := []struct {
		name   string
		policy registry.Policy
		want   registry.Policy
	}{
		{
			name:   "fills in everything for an empty policy",
			policy: registry.Policy{},
			want: registry.Policy{
				OfflineGraceDays: 7, CheckIntervalHours: 24, MaxDownloadBytes: 256 << 20, DefaultTimeout: "10m", VersionRetention: 0,
			},
		},
		{
			name: "keeps the settings that are set",
			policy: registry.Policy{
				OfflineGraceDays: 7, CheckIntervalHours: 6, MaxDownloadBytes: 1024, DefaultTimeout: "30s", VersionRetention: 3,
			},
			want: registry.Policy{
				OfflineGraceDays: 7, CheckIntervalHours: 6, MaxDownloadBytes: 1024, DefaultTimeout: "30s", VersionRetention: 3,
			},
		},
		{
			name:   "fills in only what is missing",
			policy: registry.Policy{CheckIntervalHours: 1, VersionRetention: 2},
			want: registry.Policy{
				OfflineGraceDays: 7, CheckIntervalHours: 1, MaxDownloadBytes: 256 << 20, DefaultTimeout: "10m", VersionRetention: 2,
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, test.policy.WithDefaults())
		})
	}
}

func TestArtifact_Platform(t *testing.T) {
	tests := []struct {
		artifact registry.Artifact
		want     plugins.Platform
		wantOK   bool
	}{
		{artifact: registry.Artifact{OS: "darwin", Arch: "arm64"}, want: plugins.PlatformDarwinArm64, wantOK: true},
		{artifact: registry.Artifact{OS: "linux", Arch: "x64", Libc: "glibc"}, want: plugins.PlatformLinuxX64, wantOK: true},
		{artifact: registry.Artifact{OS: "linux", Arch: "arm64", Libc: "musl"}, want: plugins.PlatformLinuxArm64Musl, wantOK: true},
		{artifact: registry.Artifact{OS: "windows", Arch: "x64"}, want: plugins.PlatformWindowsX64, wantOK: true},
		{artifact: registry.Artifact{OS: "linux", Arch: "x64"}},
		{artifact: registry.Artifact{OS: "darwin", Arch: "arm64", Libc: "glibc"}},
		{artifact: registry.Artifact{OS: "windows", Arch: "arm64"}},
	}

	for _, test := range tests {
		got, ok := test.artifact.Platform()

		assert.Equal(t, test.wantOK, ok, "%+v", test.artifact)
		assert.Equal(t, test.want, got, "%+v", test.artifact)
	}
}

// scope returns a scope permission that is not optional.
func scope(name, reason string) plugins.ScopePermission {
	return plugins.ScopePermission{Name: name, Reason: reason}
}

func TestRegistrytest_HashesMatchTheManifestAlgorithm(t *testing.T) {
	record := registrytest.NewVersion("1.0.0")
	record.Permissions.Scopes = []plugins.ScopePermission{scope("read:clients", "Lists the clients")}
	record.Permissions.Hosts = []plugins.HostPermission{{Host: "api.example.com", Reason: "Fetch data"}}
	record = registrytest.Seal(record)

	manifest := &plugins.Manifest{
		ID:       testPluginID,
		Commands: []plugins.Command{{Name: "run", Permissions: &plugins.Permissions{Scopes: record.Permissions.Scopes, Hosts: record.Permissions.Hosts}}},
	}

	assert.Equal(t, manifest.PermissionsHash(), record.PermissionsHash)
}

// combine returns a mutation that applies all of the given mutations.
func combine(mutations ...func(index map[string]any)) func(index map[string]any) {
	return func(index map[string]any) {
		for _, mutate := range mutations {
			mutate(index)
		}
	}
}

// parseMutated parses the index of testBuilder after the mutation was applied to
// its generic form.
func parseMutated(t *testing.T, mutate func(index map[string]any)) (*registry.Index, error) {
	t.Helper()

	return registry.ParseIndex(mutateIndex(t, testBuilder().Build(), mutate))
}

// requireInvalid checks that err says the index is invalid and lists every
// wanted problem.
func requireInvalid(t *testing.T, err error, wantErrs ...string) {
	t.Helper()

	require.ErrorIs(t, err, registry.ErrInvalidIndex)

	var validation *plugins.ValidationError
	require.ErrorAs(t, err, &validation)

	for _, want := range wantErrs {
		assert.Contains(t, err.Error(), want)
	}
}

func TestParseIndex_Invalid(t *testing.T) {
	hash := string(bytes.Repeat([]byte("a"), 64))

	tests := []struct {
		name     string
		mutate   func(index map[string]any)
		wantErrs []string
	}{
		{name: "a plugin without an id", mutate: removeValue("plugins", 0, "id"), wantErrs: []string{"plugins[0].id: required field is missing"}},
		{name: "a plugin id without a registry", mutate: setValue("checkmate", "plugins", 0, "id"), wantErrs: []string{"plugins[0].id:"}},
		{name: "a plugin id that is a device name on Windows", mutate: setValue("auth0/con", "plugins", 0, "id"), wantErrs: []string{"plugins[0].id:", "device name on Windows"}},
		{name: "a plugin registry that is a device name on Windows", mutate: setValue("nul/checkmate", "plugins", 0, "id"), wantErrs: []string{"plugins[0].id:", "device name on Windows"}},
		{
			name:     "a revocation of a device name on Windows",
			mutate:   setValue([]any{map[string]any{"id": "auth0/lpt1", "version": "1.0.0", "reason": "Bad"}}, "revoked"),
			wantErrs: []string{"revoked[0].id:", "device name on Windows"},
		},
		{
			name:     "a deprecation of a device name on Windows",
			mutate:   setValue([]any{map[string]any{"id": "auth0/com9", "message": "Old"}}, "deprecated"),
			wantErrs: []string{"deprecated[0].id:", "device name on Windows"},
		},
		{
			name:     "a replacement that is a device name on Windows",
			mutate:   setValue([]any{map[string]any{"id": testPluginID, "message": "Old", "replacement": "auth0/aux"}}, "deprecated"),
			wantErrs: []string{"deprecated[0].replacement:", "device name on Windows"},
		},
		{name: "a version that is not semver", mutate: setValue("1.0", versionPath("version")...), wantErrs: []string{"plugins[0].versions[0].version:"}},
		{name: "a core number of 20 digits", mutate: setValue("1.0.18446744073709551616", versionPath("version")...), wantErrs: []string{"plugins[0].versions[0].version:"}},
		{name: "a prerelease version in uppercase", mutate: setValue("1.0.0-BETA.1", versionPath("version")...), wantErrs: []string{"plugins[0].versions[0].version:"}},
		{name: "a prerelease version with a leading zero identifier", mutate: setValue("1.0.0-beta.01", versionPath("version")...), wantErrs: []string{"plugins[0].versions[0].version:"}},
		{name: "a prerelease version with an empty identifier", mutate: setValue("1.0.0-beta..1", versionPath("version")...), wantErrs: []string{"plugins[0].versions[0].version:"}},
		{name: "a prerelease version with build metadata", mutate: setValue("1.0.0-beta.1+abc", versionPath("version")...), wantErrs: []string{"plugins[0].versions[0].version:"}},
		{name: "a version of 65 characters", mutate: setValue("1.0.0-"+strings.Repeat("a", 59), versionPath("version")...), wantErrs: []string{"plugins[0].versions[0].version:", "maxLength"}},
		{name: "a version with build metadata", mutate: setValue("1.0.0+abc", versionPath("version")...), wantErrs: []string{"plugins[0].versions[0].version:"}},
		{name: "a linux artifact without libc", mutate: removeValue(versionPath("artifacts", 1, "libc")...), wantErrs: []string{"plugins[0].versions[0].artifacts[1].libc: required field is missing"}},
		{name: "a macOS artifact with libc", mutate: setValue("glibc", versionPath("artifacts", 0, "libc")...), wantErrs: []string{"plugins[0].versions[0].artifacts[0].libc:"}},
		{name: "an artifact URL that is not https", mutate: setValue("http://downloads.example.com/plugin", versionPath("artifacts", 0, "url")...), wantErrs: []string{"plugins[0].versions[0].artifacts[0].url:"}},
		{name: "a sha256 with a prefix", mutate: setValue("sha256:"+hash, versionPath("artifacts", 0, "sha256")...), wantErrs: []string{"plugins[0].versions[0].artifacts[0].sha256:"}},
		{name: "a sha256 in uppercase", mutate: setValue(strings.ToUpper(hash), versionPath("artifacts", 0, "sha256")...), wantErrs: []string{"plugins[0].versions[0].artifacts[0].sha256:"}},
		{name: "an artifact without size", mutate: setValue(0, versionPath("artifacts", 0, "size")...), wantErrs: []string{"plugins[0].versions[0].artifacts[0].size:"}},
		{name: "an unknown artifact format", mutate: setValue("7z", versionPath("artifacts", 0, "format")...), wantErrs: []string{"plugins[0].versions[0].artifacts[0].format:"}},
		{name: "a bin with a path", mutate: setValue("bin/plugin", versionPath("artifacts", 0, "bin")...), wantErrs: []string{"plugins[0].versions[0].artifacts[0].bin:"}},
		{name: "a description that is too long", mutate: setValue(strings.Repeat("a", 121), "plugins", 0, "description"), wantErrs: []string{"plugins[0].description:"}},
		{name: "a description with a control character", mutate: setValue("Line one\x1b[31m", "plugins", 0, "description"), wantErrs: []string{"plugins[0].description:"}},
		{name: "a description with an 8-bit CSI escape", mutate: setValue("Harmless\u009b31m", "plugins", 0, "description"), wantErrs: []string{"plugins[0].description:"}},
		{
			name:     "a revocation reason with a C1 control",
			mutate:   setValue([]any{map[string]any{"id": testPluginID, "version": "1.0.0", "reason": "Bad\u0085news"}}, "revoked"),
			wantErrs: []string{"revoked[0].reason:"},
		},
		{name: "a homepage that is not https", mutate: setValue("http://example.com", "plugins", 0, "homepage"), wantErrs: []string{"plugins[0].homepage:"}},
		{
			name:     "a homepage written in another case",
			mutate:   setValue("http://example.com", "plugins", 0, "Homepage"),
			wantErrs: []string{`plugins[0].Homepage: field name must be written as "homepage"`},
		},
		{name: "a plugin with neither versions nor ref", mutate: removeValue("plugins", 0, "versions"), wantErrs: []string{"plugins[0]"}},
		{
			name:     "a plugin with both versions and ref",
			mutate:   setValue(map[string]any{"path": "plugins/checkmate.json", "sha256": hash}, "plugins", 0, "ref"),
			wantErrs: []string{"plugins[0]"},
		},
		{
			name:     "a ref path that leaves the registry",
			mutate:   combine(removeValue("plugins", 0, "versions"), setValue(map[string]any{"path": "../x.json", "sha256": hash}, "plugins", 0, "ref")),
			wantErrs: []string{"plugins[0].ref.path:"},
		},
		{
			name:     "a ref path that is a URL",
			mutate:   combine(removeValue("plugins", 0, "versions"), setValue(map[string]any{"path": "https://evil.example.com/x.json", "sha256": hash}, "plugins", 0, "ref")),
			wantErrs: []string{"plugins[0].ref.path:"},
		},
		{name: "an index without a version", mutate: removeValue("version"), wantErrs: []string{"version: required field is missing"}},
		{name: "an index version of zero", mutate: setValue(0, "version"), wantErrs: []string{"version:"}},
		{name: "an expiry that is not UTC", mutate: setValue("2026-12-01T00:00:00+02:00", "expires"), wantErrs: []string{"expires:"}},
		{name: "an expiry that is not a date", mutate: setValue("2026-13-45T00:00:00Z", "expires"), wantErrs: []string{"could not be decoded"}},
		{name: "a permissions hash without a prefix", mutate: setValue(hash, versionPath("permissionsHash")...), wantErrs: []string{"plugins[0].versions[0].permissionsHash:"}},
		{
			name:     "a revocation without a reason",
			mutate:   setValue([]any{map[string]any{"id": testPluginID, "version": "1.0.0"}}, "revoked"),
			wantErrs: []string{"revoked[0].reason: required field is missing"},
		},
		{name: "a default timeout that is not a duration", mutate: setValue(map[string]any{"defaultTimeout": "soon"}, "policy"), wantErrs: []string{"policy.defaultTimeout:"}},
		{name: "a default timeout of none", mutate: setValue(map[string]any{"defaultTimeout": "none"}, "policy"), wantErrs: []string{"policy.defaultTimeout:"}},
		{name: "a default timeout of zero", mutate: setValue(map[string]any{"defaultTimeout": "0s"}, "policy"), wantErrs: []string{"policy.defaultTimeout:", "greater than zero"}},
		{name: "a check interval of zero", mutate: setValue(map[string]any{"checkIntervalHours": 0}, "policy"), wantErrs: []string{"policy.checkIntervalHours:"}},
		{
			name:     "an unknown permission in a host entry",
			mutate:   setValue([]any{map[string]any{"host": "example.com", "reason": "Why", "port": 443}}, versionPath("permissions", "hosts")...),
			wantErrs: []string{"plugins[0].versions[0].permissions.hosts[0].port: unknown field"},
		},
		{
			name:     "an unknown permission",
			mutate:   setValue([]any{}, append(versionPath("permissions"), "network")...),
			wantErrs: []string{"plugins[0].versions[0].permissions.network: unknown field"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			index, err := parseMutated(t, test.mutate)

			assert.Nil(t, index)
			requireInvalid(t, err, test.wantErrs...)
		})
	}

	t.Run("an index that is not JSON", func(t *testing.T) {
		_, err := registry.ParseIndex([]byte("not json"))

		requireInvalid(t, err, "not valid JSON")
	})
}

func TestParseIndex_Format(t *testing.T) {
	t.Run("rejects a newer format version and says to update the CLI", func(t *testing.T) {
		_, err := parseMutated(t, setValue(2, "formatVersion"))

		require.ErrorIs(t, err, registry.ErrUnsupportedFormat)
		assert.Contains(t, err.Error(), "Update the auth0 CLI")
	})

	t.Run("ignores fields it does not know", func(t *testing.T) {
		index, err := parseMutated(t, func(index map[string]any) {
			index["futureField"] = map[string]any{"a": 1}
			setValue("x", "plugins", 0, "futureField")(index)
			setValue("x", "plugins", 0, "owner", "slack")(index)
			setValue("x", append(versionPath(), "futureField")...)(index)
			setValue("x", append(versionPath("artifacts", 0), "futureField")...)(index)
			setValue("x", append(versionPath("commands", 0), "futureField")...)(index)
			index["policy"] = map[string]any{"futureSetting": true, "checkIntervalHours": 12}
			index["revoked"] = []any{map[string]any{"id": testPluginID, "version": "1.0.0", "reason": "Bad", "futureField": 1}}
		})

		require.NoError(t, err)
		assert.Equal(t, 12, index.Policy.CheckIntervalHours)
	})

	t.Run("round trips the scope table and the secret fields", func(t *testing.T) {
		table := registry.ScopeTable{FormatVersion: 1, Rules: []registry.ScopeRule{
			{Method: "GET", Path: "/api/v2/clients/{id}", AnyOf: []string{"read:clients", "read:client_keys"}},
			{Method: "GET", Path: "/api/v2/connections/{id}", AnyOf: []string{"read:connections"}, FieldScopes: []string{"read:connections_options"}},
		}}
		fields := registry.SecretFields{FormatVersion: 2, Anywhere: []string{"client_secret"}, Paths: []string{"$[*].options.bindPassword"}}

		index, err := registry.ParseIndex(testBuilder().SetScopeTable(table).SetSecretFields(fields).Build())

		require.NoError(t, err)
		assert.Equal(t, table, index.ScopeTable)
		assert.Equal(t, fields, index.SecretFields)
	})

	t.Run("leaves the scope table and the secret fields zero when the index has none", func(t *testing.T) {
		index, err := registry.ParseIndex(testBuilder().Build())

		require.NoError(t, err)
		assert.Zero(t, index.ScopeTable)
		assert.Zero(t, index.SecretFields)
	})
}

func TestParseIndex_ScopeTable(t *testing.T) {
	rule := func(method, path string, anyOf ...any) map[string]any {
		return map[string]any{"method": method, "path": path, "anyOf": anyOf}
	}
	table := func(rules ...any) map[string]any {
		return map[string]any{"formatVersion": 1, "rules": append([]any{}, rules...)}
	}
	segments := func(n int) string { return "/api/v2" + strings.Repeat("/a", n) }
	generate := func(n int, item func(i string) any) []any {
		list := make([]any, 0, n)
		for i := range n {
			list = append(list, item(strconv.Itoa(i)))
		}

		return list
	}
	scopes := func(n int) []any { return generate(n, func(i string) any { return "read:s" + i }) }
	withFields := func(anyOf []any, fieldScopes ...any) map[string]any {
		return map[string]any{"method": "GET", "path": "/api/v2/a", "anyOf": anyOf, "fieldScopes": append([]any{}, fieldScopes...)}
	}
	many := func(n int) []any {
		return generate(n, func(i string) any { return rule("GET", "/api/v2/r"+i, "read:clients") })
	}

	valid := []struct {
		name   string
		mutate func(index map[string]any)
	}{
		{name: "a parameter in camel case", mutate: setValue(table(rule("GET", "/api/v2/actions/actions/{actionId}/versions/{id}", "read:actions")), "scopeTable")},
		{name: "a rule with a parameter", mutate: setValue(table(rule("GET", "/api/v2/clients/{id}", "read:clients")), "scopeTable")},
		{name: "every method", mutate: setValue(table(
			rule("GET", "/api/v2/a", "read:a"), rule("POST", "/api/v2/a", "create:a"), rule("PUT", "/api/v2/a", "update:a"),
			rule("PATCH", "/api/v2/a", "update:a"), rule("DELETE", "/api/v2/a", "delete:a"),
		), "scopeTable")},
		{name: "16 segments", mutate: setValue(table(rule("GET", segments(16), "read:a")), "scopeTable")},
		{name: "8 alternatives", mutate: setValue(table(rule("GET", "/api/v2/a", scopes(8)...)), "scopeTable")},
		{name: "5000 rules", mutate: setValue(table(many(5000)...), "scopeTable")},
		{name: "a table without rules", mutate: setValue(table(), "scopeTable")},
		{name: "a field scope", mutate: setValue(table(withFields([]any{"read:a"}, "read:a_options")), "scopeTable")},
		{name: "two field scopes", mutate: setValue(table(withFields([]any{"read:a"}, "read:a_options", "read:a_extra")), "scopeTable")},
		{name: "an empty list of field scopes", mutate: setValue(table(withFields([]any{"read:a"})), "scopeTable")},
		{name: "20 field scopes", mutate: setValue(table(withFields([]any{"read:a"}, scopes(20)...)), "scopeTable")},
		{name: "the same field scope in two rules", mutate: setValue(table(
			withFields([]any{"read:a"}, "read:x_options"),
			map[string]any{"method": "GET", "path": "/api/v2/b", "anyOf": []any{"read:b"}, "fieldScopes": []any{"read:x_options"}},
		), "scopeTable")},
		{name: "a scope that is a field scope of one rule and an alternative of another", mutate: setValue(table(
			withFields([]any{"read:a"}, "read:b"),
			rule("GET", "/api/v2/b", "read:b"),
		), "scopeTable")},
	}

	for _, test := range valid {
		t.Run("accepts "+test.name, func(t *testing.T) {
			_, err := parseMutated(t, test.mutate)
			assert.NoError(t, err)
		})
	}

	tests := []struct {
		name     string
		mutate   func(index map[string]any)
		wantErrs []string
	}{
		{name: "a newer scope table format", mutate: setValue(map[string]any{"formatVersion": 2, "rules": []any{}}, "scopeTable"), wantErrs: []string{"scopeTable.formatVersion:"}},
		{name: "a scope table without rules", mutate: setValue(map[string]any{"formatVersion": 1}, "scopeTable"), wantErrs: []string{"scopeTable.rules: required field is missing"}},
		{name: "an unknown field in the scope table", mutate: setValue(map[string]any{"formatVersion": 1, "rules": []any{}, "extra": 1}, "scopeTable"), wantErrs: []string{"scopeTable.extra: unknown field"}},
		{name: "an unknown field in a rule", mutate: setValue(table(map[string]any{"method": "GET", "path": "/api/v2/a", "anyOf": []any{"read:a"}, "extra": 1}), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].extra: unknown field"}},
		{name: "a rule field written in another case", mutate: setValue(table(map[string]any{"Method": "GET", "method": "GET", "path": "/api/v2/a", "anyOf": []any{"read:a"}}), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].Method: unknown field"}},
		{name: "a method in lowercase", mutate: setValue(table(rule("get", "/api/v2/a", "read:a")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].method:"}},
		{name: "a method that is not allowed", mutate: setValue(table(rule("HEAD", "/api/v2/a", "read:a")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].method:"}},
		{name: "a path outside the Management API", mutate: setValue(table(rule("GET", "/oauth/token", "read:a")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].path:"}},
		{name: "the prefix in another case", mutate: setValue(table(rule("GET", "/API/v2/a", "read:a")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].path:"}},
		{name: "a path with no resource", mutate: setValue(table(rule("GET", "/api/v2", "read:a")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].path:"}},
		{name: "a trailing slash", mutate: setValue(table(rule("GET", "/api/v2/a/", "read:a")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].path:"}},
		{name: "an empty segment", mutate: setValue(table(rule("GET", "/api/v2/a//b", "read:a")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].path:"}},
		{name: "17 segments", mutate: setValue(table(rule("GET", segments(17), "read:a")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].path:"}},
		{name: "a dot segment", mutate: setValue(table(rule("GET", "/api/v2/a/./b", "read:a")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].path: segment 2 must not be"}},
		{name: "a dot dot segment", mutate: setValue(table(rule("GET", "/api/v2/a/../b", "read:a")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].path: segment 2 must not be"}},
		{name: "an encoded segment", mutate: setValue(table(rule("GET", "/api/v2/a%2fb", "read:a")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].path:"}},
		{name: "a parameter that starts with a digit", mutate: setValue(table(rule("GET", "/api/v2/a/{1id}", "read:a")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].path:"}},
		{name: "a parameter with a dash", mutate: setValue(table(rule("GET", "/api/v2/a/{client-id}", "read:a")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].path:"}},
		{name: "a parameter mixed with text", mutate: setValue(table(rule("GET", "/api/v2/a/x{id}", "read:a")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].path:"}},
		{name: "a rule without alternatives", mutate: setValue(table(rule("GET", "/api/v2/a")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].anyOf:"}},
		{name: "a rule with an empty list of alternatives", mutate: setValue(table(map[string]any{"method": "GET", "path": "/api/v2/a", "anyOf": []any{}}), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].anyOf:"}},
		{name: "9 alternatives", mutate: setValue(table(rule("GET", "/api/v2/a", scopes(9)...)), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].anyOf:"}},
		{name: "a scope that is not a scope", mutate: setValue(table(rule("GET", "/api/v2/a", "read-clients")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].anyOf[0]:"}},
		{name: "the same alternative twice", mutate: setValue(table(rule("GET", "/api/v2/a", "read:a", "read:a")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].anyOf:"}},
		{name: "5001 rules", mutate: setValue(table(many(5001)...), "scopeTable"), wantErrs: []string{"scopeTable.rules:"}},
		{name: "a field scope that is not a scope", mutate: setValue(table(withFields([]any{"read:a"}, "read-a")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].fieldScopes[0]:"}},
		{name: "a field scope in capitals", mutate: setValue(table(withFields([]any{"read:a"}, "READ:A")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].fieldScopes[0]:"}},
		{name: "a field scope that is not text", mutate: setValue(table(withFields([]any{"read:a"}, 1)), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].fieldScopes[0]:"}},
		{name: "21 field scopes", mutate: setValue(table(withFields([]any{"read:a"}, scopes(21)...)), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].fieldScopes:"}},
		{name: "the same field scope twice", mutate: setValue(table(withFields([]any{"read:a"}, "read:a_options", "read:a_options")), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].fieldScopes:"}},
		{
			name:     "a scope in both lists",
			mutate:   setValue(table(rule("GET", "/api/v2/z", "read:z"), withFields([]any{"read:a", "read:b"}, "read:c", "read:b")), "scopeTable"),
			wantErrs: []string{`scopeTable.rules[1].fieldScopes[1]: scope "read:b" is also in anyOf`},
		},
		{name: "field scopes that are not a list", mutate: setValue(table(map[string]any{"method": "GET", "path": "/api/v2/a", "anyOf": []any{"read:a"}, "fieldScopes": "read:a_options"}), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].fieldScopes:"}},
		{name: "field scopes without alternatives", mutate: setValue(table(map[string]any{"method": "GET", "path": "/api/v2/a", "fieldScopes": []any{"read:a_options"}}), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].anyOf:"}},
		{name: "field scopes with an empty list of alternatives", mutate: setValue(table(map[string]any{"method": "GET", "path": "/api/v2/a", "anyOf": []any{}, "fieldScopes": []any{"read:a_options"}}), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].anyOf:"}},
		{name: "field scopes written in another case", mutate: setValue(table(map[string]any{"method": "GET", "path": "/api/v2/a", "anyOf": []any{"read:a"}, "fieldscopes": []any{"read:a_options"}}), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].fieldscopes: unknown field"}},
		{name: "field scopes with a capital", mutate: setValue(table(map[string]any{"method": "GET", "path": "/api/v2/a", "anyOf": []any{"read:a"}, "FieldScopes": []any{"read:a_options"}}), "scopeTable"), wantErrs: []string{"scopeTable.rules[0].FieldScopes: unknown field"}},
		{
			name:     "the same rule twice",
			mutate:   setValue(table(rule("GET", "/api/v2/a/{id}", "read:a"), rule("GET", "/api/v2/a/{id}", "read:b")), "scopeTable"),
			wantErrs: []string{"scopeTable.rules[1]: duplicate rule for GET /api/v2/a/{id}, already defined by scopeTable.rules[0]"},
		},
		{
			name:     "rules that only differ in the name of a parameter",
			mutate:   setValue(table(rule("GET", "/api/v2/a/{id}", "read:a"), rule("GET", "/api/v2/a/{client_id}", "read:b")), "scopeTable"),
			wantErrs: []string{"scopeTable.rules[1]: duplicate rule"},
		},
		{name: "a null scope table", mutate: setValue(nil, "scopeTable"), wantErrs: []string{"scopeTable:"}},
	}

	for _, test := range tests {
		t.Run("rejects "+test.name, func(t *testing.T) {
			index, err := parseMutated(t, test.mutate)

			assert.Nil(t, index)
			requireInvalid(t, err, test.wantErrs...)
		})
	}
}

func TestValidate_ScopeTableAndSecretFields(t *testing.T) {
	good := registry.ScopeRule{Method: "GET", Path: "/api/v2/clients/{clientId}", AnyOf: []string{"read:clients"}}
	table := func(rules ...registry.ScopeRule) registry.ScopeTable {
		return registry.ScopeTable{FormatVersion: 1, Rules: rules}
	}

	assert.NoError(t, table(good).Validate())
	assert.NoError(t, registry.SecretFields{FormatVersion: 2, Anywhere: []string{"client_secret", "private_key"}}.Validate())

	tests := []struct {
		name     string
		err      error
		wantPart string
	}{
		{name: "an empty scope", err: table(registry.ScopeRule{Method: "GET", Path: "/api/v2/a", AnyOf: []string{""}}).Validate(), wantPart: "scopeTable.rules[0].anyOf[0]:"},
		{name: "no scope", err: table(registry.ScopeRule{Method: "GET", Path: "/api/v2/a"}).Validate(), wantPart: "scopeTable.rules[0].anyOf:"},
		{name: "an empty field scope", err: table(registry.ScopeRule{Method: "GET", Path: "/api/v2/a", AnyOf: []string{"read:a"}, FieldScopes: []string{""}}).Validate(), wantPart: "scopeTable.rules[0].fieldScopes[0]:"},
		{name: "a field scope without alternatives", err: table(registry.ScopeRule{Method: "GET", Path: "/api/v2/a", FieldScopes: []string{"read:a_options"}}).Validate(), wantPart: "scopeTable.rules[0].anyOf:"},
		{name: "a field scope twice", err: table(registry.ScopeRule{Method: "GET", Path: "/api/v2/a", AnyOf: []string{"read:a"}, FieldScopes: []string{"read:b", "read:b"}}).Validate(), wantPart: "scopeTable.rules[0].fieldScopes:"},
		{name: "a scope in both lists", err: table(good, registry.ScopeRule{Method: "GET", Path: "/api/v2/a", AnyOf: []string{"read:a"}, FieldScopes: []string{"read:a"}}).Validate(), wantPart: `scopeTable.rules[1].fieldScopes[0]: scope "read:a" is also in anyOf`},
		{name: "the same rule twice", err: table(good, good).Validate(), wantPart: "scopeTable.rules[1]: duplicate rule"},
		{name: "a dot dot segment", err: table(registry.ScopeRule{Method: "GET", Path: "/api/v2/a/../b", AnyOf: []string{"read:a"}}).Validate(), wantPart: "scopeTable.rules[0].path: segment 2 must not be"},
		{name: "a table of another format", err: registry.ScopeTable{FormatVersion: 2, Rules: []registry.ScopeRule{good}}.Validate(), wantPart: "scopeTable.formatVersion:"},
		{name: "a name with a dot", err: registry.SecretFields{FormatVersion: 2, Anywhere: []string{"a.b"}}.Validate(), wantPart: "secretFields.anywhere[0]:"},
		{name: "names that differ in case", err: registry.SecretFields{FormatVersion: 2, Anywhere: []string{"a", "A"}}.Validate(), wantPart: "secretFields.anywhere[1]: duplicate name"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require.ErrorIs(t, test.err, registry.ErrInvalidIndex)
			assert.Contains(t, test.err.Error(), test.wantPart)
		})
	}
}

func TestScopeTable_FieldScopeNames(t *testing.T) {
	tests := []struct {
		name  string
		rules []registry.ScopeRule
		want  map[string]struct{}
	}{
		{name: "no rules", want: map[string]struct{}{}},
		{name: "no field scopes", rules: []registry.ScopeRule{{Method: "GET", Path: "/api/v2/a", AnyOf: []string{"read:a"}}}, want: map[string]struct{}{}},
		{
			name: "a field scope",
			rules: []registry.ScopeRule{
				{Method: "GET", Path: "/api/v2/a", AnyOf: []string{"read:a"}, FieldScopes: []string{"read:a_options"}},
			},
			want: map[string]struct{}{"read:a_options": {}},
		},
		{
			name: "the same field scope in two rules counts once",
			rules: []registry.ScopeRule{
				{Method: "GET", Path: "/api/v2/a", AnyOf: []string{"read:a"}, FieldScopes: []string{"read:a_options"}},
				{Method: "GET", Path: "/api/v2/b", AnyOf: []string{"read:b"}, FieldScopes: []string{"read:a_options", "read:b_options"}},
			},
			want: map[string]struct{}{"read:a_options": {}, "read:b_options": {}},
		},
		{
			name: "a scope that is an alternative of another rule is not only a field scope",
			rules: []registry.ScopeRule{
				{Method: "GET", Path: "/api/v2/a", AnyOf: []string{"read:a"}, FieldScopes: []string{"read:b", "read:a_options"}},
				{Method: "GET", Path: "/api/v2/b", AnyOf: []string{"read:b"}},
			},
			want: map[string]struct{}{"read:a_options": {}},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			table := registry.ScopeTable{FormatVersion: 1, Rules: test.rules}

			assert.Equal(t, test.want, table.FieldScopeNames())
		})
	}
}

func TestSecretFields_Validate(t *testing.T) {
	fields := func(anywhere []string, paths ...string) registry.SecretFields {
		return registry.SecretFields{FormatVersion: 2, Anywhere: anywhere, Paths: paths}
	}
	generate := func(n int, prefix string) []string {
		list := make([]string, 0, n)
		for i := range n {
			list = append(list, prefix+strconv.Itoa(i))
		}

		return list
	}
	chain := func(segments int) string { return "$" + strings.Repeat(".a", segments-1) + ".b" }

	valid := []struct {
		name   string
		fields registry.SecretFields
	}{
		{name: "names that are removed at any depth", fields: fields([]string{"client_secret", "signing_keys", "encryption_key", "private_key", "access_token", "refresh_token"})},
		{name: "only paths", fields: fields(nil, "$[*].options.bindPassword")},
		{name: "paths and names", fields: fields([]string{"client_secret"}, "$.options.bindPassword", "$.credentials.password", "$[*].options.bindPassword")},
		{name: "an ambiguous name inside a path", fields: fields(nil, "$[*].options.bindPassword", "$.password", "$.a.token", "$.key", "$.authentication_methods.secret")},
		{name: "a name that only contains an ambiguous name", fields: fields([]string{"password_hash", "secret_key", "tokens"})},
		{name: "a name of 100 characters", fields: fields([]string{strings.Repeat("a", 100)})},
		{name: "200 names", fields: fields(generate(200, "n"))},
		{name: "500 paths", fields: fields(nil, generate(500, "$.p")...)},
		{name: "12 segments", fields: fields(nil, chain(12))},
		{name: "items in the middle of a path", fields: fields(nil, "$[*][*].a[*].b")},
		{name: "a descendant step", fields: fields(nil, "$.actions[*]..params.basic.password", "$.actions[*]..params.token", "$.a..client_secret", "$.a..b..c.d")},
		{name: "a path of 300 characters", fields: fields(nil, "$"+strings.Repeat("."+strings.Repeat("a", 26), 11)+".a")},
		{name: "a star, which is a name like any other and not a wildcard", fields: fields(nil, "$.*.b")},
		{name: "a name with a dash and a digit", fields: fields([]string{"x-api-key-2"}, "$.x-api-key-2")},
	}

	for _, test := range valid {
		t.Run("accepts "+test.name, func(t *testing.T) {
			assert.NoError(t, test.fields.Validate())
		})
	}

	tests := []struct {
		name     string
		fields   registry.SecretFields
		wantErrs []string
	}{
		{name: "the first format version", fields: registry.SecretFields{FormatVersion: 1, Anywhere: []string{"client_secret"}}, wantErrs: []string{"secretFields.formatVersion: unsupported format version 1, only version 2 is supported"}},
		{name: "a newer format version", fields: registry.SecretFields{FormatVersion: 3, Anywhere: []string{"client_secret"}}, wantErrs: []string{"secretFields.formatVersion: unsupported format version 3, only version 2 is supported"}},
		{name: "no format version", fields: registry.SecretFields{Anywhere: []string{"client_secret"}}, wantErrs: []string{"secretFields.formatVersion: unsupported format version 0"}},
		{name: "neither names nor paths", fields: fields(nil), wantErrs: []string{"secretFields: lists no field"}},
		{name: "empty lists", fields: fields([]string{}, []string{}...), wantErrs: []string{"secretFields: lists no field"}},
		{name: "an empty name", fields: fields([]string{""}), wantErrs: []string{"secretFields.anywhere[0]: name must not be empty"}},
		{name: "a name of 101 characters", fields: fields([]string{strings.Repeat("a", 101)}), wantErrs: []string{"secretFields.anywhere[0]: name is longer than 100 characters"}},
		{name: "a name with a dot", fields: fields([]string{"options.client_secret"}), wantErrs: []string{"secretFields.anywhere[0]:"}},
		{name: "a name with an opening bracket", fields: fields([]string{"a[0"}), wantErrs: []string{"secretFields.anywhere[0]:"}},
		{name: "a name with a closing bracket", fields: fields([]string{"a]"}), wantErrs: []string{"secretFields.anywhere[0]:"}},
		{name: "a name with a dollar", fields: fields([]string{"$a"}), wantErrs: []string{"secretFields.anywhere[0]:"}},
		{name: "a name with a space", fields: fields([]string{"client secret"}), wantErrs: []string{"secretFields.anywhere[0]:"}},
		{name: "a name with a tab", fields: fields([]string{"client\tsecret"}), wantErrs: []string{"secretFields.anywhere[0]:"}},
		{name: "a name with a control character", fields: fields([]string{"client\x00secret"}), wantErrs: []string{"secretFields.anywhere[0]:"}},
		{name: "a name that is not UTF-8", fields: fields([]string{"client\xffsecret"}), wantErrs: []string{"secretFields.anywhere[0]:"}},
		{name: "ambiguous password", fields: fields([]string{"password"}), wantErrs: []string{`secretFields.anywhere[0]: name "password" is too ambiguous`}},
		{name: "ambiguous token", fields: fields([]string{"token"}), wantErrs: []string{`secretFields.anywhere[0]: name "token" is too ambiguous`}},
		{name: "ambiguous key", fields: fields([]string{"key"}), wantErrs: []string{`secretFields.anywhere[0]: name "key" is too ambiguous`}},
		{name: "ambiguous secret", fields: fields([]string{"secret"}), wantErrs: []string{`secretFields.anywhere[0]: name "secret" is too ambiguous`}},
		{name: "ambiguous authentication_methods", fields: fields([]string{"authentication_methods"}), wantErrs: []string{`secretFields.anywhere[0]: name "authentication_methods" is too ambiguous`}},
		{name: "an ambiguous name in capitals", fields: fields([]string{"PASSWORD"}), wantErrs: []string{`secretFields.anywhere[0]: name "PASSWORD" is too ambiguous`}},
		{name: "an ambiguous name that only equals one when case is folded", fields: fields([]string{"pas\u017fword"}), wantErrs: []string{"secretFields.anywhere[0]: name \"pas\u017fword\" is too ambiguous"}},
		{name: "an ambiguous name after a good one", fields: fields([]string{"client_secret", "Token"}), wantErrs: []string{"secretFields.anywhere[1]:"}},
		{name: "201 names", fields: fields(generate(201, "n")), wantErrs: []string{"secretFields.anywhere: has 201 entries, at most 200 are allowed"}},
		{name: "names that only differ in case", fields: fields([]string{"client_secret", "Client_Secret"}), wantErrs: []string{`secretFields.anywhere[1]: duplicate name "Client_Secret", already used by secretFields.anywhere[0]`}},
		{name: "names that only differ in case, the capitalized one first", fields: fields([]string{"Client_Secret", "client_secret"}), wantErrs: []string{`secretFields.anywhere[1]: duplicate name "client_secret", already used by secretFields.anywhere[0]`}},
		{name: "the same name twice", fields: fields([]string{"a", "b", "a"}), wantErrs: []string{"secretFields.anywhere[2]: duplicate name"}},
		{name: "a path without the root", fields: fields(nil, "options.bindPassword"), wantErrs: []string{`secretFields.paths[0]: path "options.bindPassword" must start with $`}},
		{name: "an empty path", fields: fields(nil, ""), wantErrs: []string{`secretFields.paths[0]: path "" must start with $`}},
		{name: "the root alone", fields: fields(nil, "$"), wantErrs: []string{`secretFields.paths[0]: path "$" has no segment`}},
		{name: "a path that ends in an item", fields: fields(nil, "$.a[*]"), wantErrs: []string{`secretFields.paths[0]: path "$.a[*]" ends in [*]`}},
		{name: "the root and an item", fields: fields(nil, "$[*]"), wantErrs: []string{`secretFields.paths[0]: path "$[*]" ends in [*]`}},
		{name: "a path with an empty name", fields: fields(nil, "$.a.[*]"), wantErrs: []string{"secretFields.paths[0]:"}},
		{name: "a path that ends in a dot", fields: fields(nil, "$.a."), wantErrs: []string{"secretFields.paths[0]:"}},
		{name: "a path with a name and no dot", fields: fields(nil, "$a"), wantErrs: []string{"secretFields.paths[0]:"}},
		{name: "a path with a bracket and no item", fields: fields(nil, "$.a[]"), wantErrs: []string{"secretFields.paths[0]:"}},
		{name: "a path with an index", fields: fields(nil, "$.a[0].b"), wantErrs: []string{"secretFields.paths[0]:"}},
		{name: "a path with a quoted name", fields: fields(nil, "$['a'].b"), wantErrs: []string{"secretFields.paths[0]:"}},
		{name: "a path that starts with a descendant step", fields: fields(nil, "$..b"), wantErrs: []string{`secretFields.paths[0]: path "$..b" starts with a descendant step, use anywhere for a name at any depth`}},
		{name: "a descendant step without a name", fields: fields(nil, "$.a.."), wantErrs: []string{"secretFields.paths[0]: path \"$.a..\" has a descendant step that is not followed by a name"}},
		{name: "a descendant step and an ambiguous name", fields: fields(nil, "$.actions[*]..token"), wantErrs: []string{"secretFields.paths[0]: path \"$.actions[*]..token\" ends in the ambiguous name \"token\" right after a descendant step"}},
		{name: "three descendant steps", fields: fields(nil, "$.a..b..c..d"), wantErrs: []string{"secretFields.paths[0]: path \"$.a..b..c..d\" has more than 2 descendant steps"}},
		{name: "descendant paths that only differ in case", fields: fields(nil, "$.a..b", "$.A..B"), wantErrs: []string{"secretFields.paths[1]: duplicate path"}},
		{name: "a path with a second root", fields: fields(nil, "$.a.$.b"), wantErrs: []string{"secretFields.paths[0]:"}},
		{name: "a path with a space", fields: fields(nil, "$.a b"), wantErrs: []string{"secretFields.paths[0]:"}},
		{name: "a path with a control character", fields: fields(nil, "$.a\nb"), wantErrs: []string{"secretFields.paths[0]:"}},
		{name: "a path with a name of 101 characters", fields: fields(nil, "$."+strings.Repeat("a", 101)), wantErrs: []string{"secretFields.paths[0]: path"}},
		{name: "13 segments", fields: fields(nil, chain(13)), wantErrs: []string{"secretFields.paths[0]: path"}},
		{name: "a path of 301 characters", fields: fields(nil, "$"+strings.Repeat("."+strings.Repeat("a", 26), 11)+".aa"), wantErrs: []string{"secretFields.paths[0]: path is longer than 300 characters"}},
		{name: "501 paths", fields: fields(nil, generate(501, "$.p")...), wantErrs: []string{"secretFields.paths: has 501 entries, at most 500 are allowed"}},
		{name: "the same path twice", fields: fields(nil, "$.a.b", "$.c", "$.a.b"), wantErrs: []string{`secretFields.paths[2]: duplicate path "$.a.b", already used by secretFields.paths[0]`}},
		{name: "paths that only differ in case", fields: fields(nil, "$.a.b", "$.A.B"), wantErrs: []string{"secretFields.paths[1]: duplicate path"}},
		{
			name:   "every problem is listed",
			fields: fields([]string{"password", "ok"}, "$", "$.a[*]"),
			wantErrs: []string{
				"secretFields.anywhere[0]:", "secretFields.paths[0]:", "secretFields.paths[1]:",
			},
		},
	}

	for _, test := range tests {
		t.Run("rejects "+test.name, func(t *testing.T) {
			err := test.fields.Validate()

			requireInvalid(t, err, test.wantErrs...)
		})
	}
}

func TestParseSecretPath(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		want    []string
	}{
		{name: "a member of the root", pattern: "$.a", want: []string{"a"}},
		{name: "a nested member", pattern: "$.options.bindPassword", want: []string{"options", "bindPassword"}},
		{name: "an array of the root", pattern: "$[*].options.bindPassword", want: []string{"[*]", "options", "bindPassword"}},
		{name: "arrays of arrays", pattern: "$[*][*].a", want: []string{"[*]", "[*]", "a"}},
		{name: "an array inside", pattern: "$.a[*].b", want: []string{"a", "[*]", "b"}},
		{name: "a name as written", pattern: "$.Bind_Password-2", want: []string{"Bind_Password-2"}},
		{name: "a descendant step", pattern: "$.a..b", want: []string{"a", "..b"}},
		{name: "a descendant step after an item", pattern: "$.actions[*]..params.basic.password", want: []string{"actions", "[*]", "..params", "basic", "password"}},
		{name: "a descendant step with two names", pattern: "$.actions[*]..params.token", want: []string{"actions", "[*]", "..params", "token"}},
		{name: "a descendant step and a name that is not ambiguous", pattern: "$.a..client_secret", want: []string{"a", "..client_secret"}},
		{name: "a descendant step and a name that only contains an ambiguous one", pattern: "$.a..secret_key", want: []string{"a", "..secret_key"}},
		{name: "a descendant step right after an item", pattern: "$[*]..a", want: []string{"[*]", "..a"}},
		{name: "two descendant steps", pattern: "$.a..b..c.d", want: []string{"a", "..b", "..c", "d"}},
		{name: "an ambiguous name before the last descendant step", pattern: "$.a..token.b..c", want: []string{"a", "..token", "b", "..c"}},
		{name: "a descendant step and an item in the tail", pattern: "$.a..b[*].token", want: []string{"a", "..b", "[*]", "token"}},
		{name: "the last of two descendant steps", pattern: "$.a..b.c..d", want: []string{"a", "..b", "c", "..d"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := registry.ParseSecretPath(test.pattern)

			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}

	for _, pattern := range []string{"", "$", "a", "$[*]", "$.a[*]", "$.", "$..a", "$.a[0]", "$.a b"} {
		t.Run("rejects "+pattern, func(t *testing.T) {
			got, err := registry.ParseSecretPath(pattern)

			require.Error(t, err)
			assert.Nil(t, got)
		})
	}
}

func TestParseSecretPath_DescendantSteps(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		wantErr string
	}{
		{name: "the start of the path", pattern: "$..password", wantErr: `path "$..password" starts with a descendant step, use anywhere for a name at any depth`},
		{name: "the start of the path, a name that is not ambiguous", pattern: "$..client_secret", wantErr: "starts with a descendant step, use anywhere for a name at any depth"},
		{name: "the start of the path, no name", pattern: "$..", wantErr: "starts with a descendant step"},
		{name: "no name at the end", pattern: "$.a..", wantErr: `path "$.a.." has a descendant step that is not followed by a name, it is ..name`},
		{name: "an item instead of a name", pattern: "$.a..[*]", wantErr: "not followed by a name"},
		{name: "an item instead of a name, in the middle", pattern: "$.a..[*].b", wantErr: "not followed by a name"},
		{name: "a dot instead of a name", pattern: "$.a...b", wantErr: "not followed by a name"},
		{name: "two descendant steps in a row", pattern: "$.a....b", wantErr: "not followed by a name"},
		{name: "a descendant name with a space", pattern: "$.a..b c", wantErr: "has a bad segment"},
		{name: "a descendant name with a bracket", pattern: "$.a..b]c", wantErr: "has a bad segment"},
		{name: "a descendant name of 101 characters", pattern: "$.a.." + strings.Repeat("b", 101), wantErr: "has a bad segment"},
		{name: "three descendant steps", pattern: "$.a..b..c..d", wantErr: `path "$.a..b..c..d" has more than 2 descendant steps, at most 2 are allowed`},
		{name: "three descendant steps, next to each other", pattern: "$.a..b..c..d.e", wantErr: "more than 2 descendant steps"},
		{name: "an ambiguous name alone, token", pattern: "$.actions[*]..token", wantErr: `path "$.actions[*]..token" ends in the ambiguous name "token" right after a descendant step`},
		{name: "an ambiguous name alone, password", pattern: "$.a..password", wantErr: "ambiguous name \"password\""},
		{name: "an ambiguous name alone, key", pattern: "$.a..key", wantErr: "ambiguous name \"key\""},
		{name: "an ambiguous name alone, secret", pattern: "$.a..secret", wantErr: "ambiguous name \"secret\""},
		{name: "an ambiguous name alone, authentication_methods", pattern: "$.a..authentication_methods", wantErr: "ambiguous name \"authentication_methods\""},
		{name: "an ambiguous name alone, in another case", pattern: "$.a..TOKEN", wantErr: "ambiguous name \"TOKEN\""},
		{name: "an ambiguous name alone, after the last descendant step", pattern: "$.a..b.c..token", wantErr: "right after a descendant step"},
		{name: "an ambiguous name alone, after an item", pattern: "$[*]..token", wantErr: "right after a descendant step"},
		{name: "a path that ends in an item", pattern: "$.a..b[*]", wantErr: "ends in [*]"},
		{name: "13 segments, the descendant step counts as one", pattern: "$.a.a.a.a.a.a.a.a.a.a.a..a.a", wantErr: "13 segments, at most 12"},
		{name: "a path of 301 characters", pattern: "$.a.." + strings.Repeat("b", 100) + "." + strings.Repeat("c", 100) + "." + strings.Repeat("d", 90) + ".eeeee", wantErr: "longer than 300 characters"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := registry.ParseSecretPath(test.pattern)

			require.Error(t, err)
			assert.Nil(t, got)
			assert.Contains(t, err.Error(), test.wantErr)
		})
	}

	t.Run("12 segments, the descendant step counts as one", func(t *testing.T) {
		got, err := registry.ParseSecretPath("$.a.a.a.a.a.a.a.a.a.a..a.a")

		require.NoError(t, err)
		assert.Len(t, got, 12)
	})
}

func TestSecretPathSegments(t *testing.T) {
	tests := []struct {
		segment        string
		wantDescendant bool
		wantName       string
	}{
		{segment: "a", wantName: "a"},
		{segment: "[*]", wantName: "[*]"},
		{segment: "..a", wantDescendant: true, wantName: "a"},
		{segment: "..", wantDescendant: true, wantName: ""},
	}

	for _, test := range tests {
		t.Run(test.segment, func(t *testing.T) {
			assert.Equal(t, test.wantDescendant, registry.IsDescendantSegment(test.segment))

			name, isDescendant := registry.CutDescendant(test.segment)
			assert.Equal(t, test.wantDescendant, isDescendant)
			assert.Equal(t, test.wantName, name)
		})
	}
}

func TestMatchSecretPath(t *testing.T) {
	const (
		password = "$.actions[*]..params.basic.password"
		token    = "$.actions[*]..params.token"
	)

	// A flow action nested n levels deep, the way the API nests actions in the
	// branches of another action.
	flow := func(depth int, tail ...string) []string {
		path := []string{"actions", "[*]"}

		for n := range depth {
			branch := "then"
			if n%2 == 0 {
				branch = "else"
			}

			path = append(path, "params", branch, "[*]")
		}

		return append(path, tail...)
	}

	type matchCase struct {
		name    string
		pattern string
		path    []string
		want    bool
	}

	tests := []matchCase{
		{name: "a plain path", pattern: "$.a.b", path: []string{"a", "b"}, want: true},
		{name: "a plain path with an item", pattern: "$[*].options.bindPassword", path: []string{"[*]", "options", "bindPassword"}, want: true},
		{name: "a plain path, one step too deep", pattern: "$.a.b", path: []string{"a", "b", "c"}, want: false},
		{name: "a plain path, one step too shallow", pattern: "$.a.b", path: []string{"a"}, want: false},
		{name: "a plain path, no steps", pattern: "$.a.b", path: nil, want: false},
		{name: "an item where the path has a member", pattern: "$.a[*].b", path: []string{"a", "x", "b"}, want: false},
		{name: "a member where the path has an item", pattern: "$.a.b", path: []string{"a", "[*]", "b"}, want: false},
		{name: "the case of the names", pattern: "$.Actions[*]..PARAMS.basic.PASSWORD", path: []string{"ACTIONS", "[*]", "x", "Params", "BASIC", "password"}, want: true},
		{name: "a descendant step that is the direct child", pattern: "$.a..b", path: []string{"a", "b"}, want: true},
		{name: "a descendant step, three steps down", pattern: "$.a..b", path: []string{"a", "x", "y", "b"}, want: true},
		{name: "a descendant step through arrays", pattern: "$.a..b", path: []string{"a", "[*]", "x", "[*]", "b"}, want: true},
		{name: "a descendant step without its prefix", pattern: "$.a..b", path: []string{"x", "a", "b"}, want: false},
		{name: "a descendant step without its member", pattern: "$.a..b", path: []string{"a", "x"}, want: false},
		{name: "a descendant step, member only", pattern: "$.a..b", path: []string{"b"}, want: false},
		{name: "a descendant step that is not the last step", pattern: "$.a..b", path: []string{"a", "b", "x"}, want: false},
		{name: "a descendant step whose name is an item", pattern: "$.a..b", path: []string{"a", "[*]"}, want: false},
		{name: "a descendant name that repeats", pattern: "$.a..b.c", path: []string{"a", "b", "b", "c"}, want: true},
		{name: "a descendant name that repeats, and a path that goes on", pattern: "$.a..b.c", path: []string{"a", "b", "c", "c"}, want: false},
		{name: "a descendant name that repeats around other members", pattern: "$.a..b.c", path: []string{"a", "b", "x", "b", "c"}, want: true},
		{name: "two descendant steps, next to each other", pattern: "$.a..b..c.d", path: []string{"a", "b", "c", "d"}, want: true},
		{name: "two descendant steps, around other members", pattern: "$.a..b..c.d", path: []string{"a", "x", "b", "y", "c", "d"}, want: true},
		{name: "two descendant steps, the first name twice", pattern: "$.a..b..c.d", path: []string{"a", "b", "b", "c", "d"}, want: true},
		{name: "two descendant steps, in the wrong order", pattern: "$.a..b..c.d", path: []string{"a", "c", "b", "d"}, want: false},
		{name: "two descendant steps, the first one missing", pattern: "$.a..b..c.d", path: []string{"a", "x", "c", "d"}, want: false},
		{name: "two descendant steps, a path that goes on", pattern: "$.a..b..c.d", path: []string{"a", "b", "c", "d", "e"}, want: false},
		{name: "the password of a flow action", pattern: password, path: flow(0, "params", "basic", "password"), want: true},
		{name: "the token of a flow action", pattern: token, path: flow(0, "params", "token"), want: true},
		{name: "the password of the actions that options hold", pattern: password, path: []string{"options", "authentication_methods", "password"}, want: false},
		{name: "the password without the actions", pattern: password, path: []string{"params", "basic", "password"}, want: false},
		{name: "the actions without an item", pattern: password, path: []string{"actions", "params", "basic", "password"}, want: false},
		{name: "the actions below an item", pattern: password, path: append([]string{"[*]"}, flow(1, "params", "basic", "password")...), want: false},
		{name: "a flow action without params", pattern: password, path: flow(0, "basic", "password"), want: false},
		{name: "a flow action whose basic is not below params", pattern: password, path: flow(2, "basic", "password"), want: false},
		{name: "a nested flow action, a token beside the basic", pattern: password, path: flow(2, "params", "token"), want: false},
		{name: "a flow action that goes deeper than the password", pattern: password, path: flow(1, "params", "basic", "password", "x"), want: false},
		{name: "a token that is not below params", pattern: token, path: flow(1, "token"), want: false},
	}

	for depth := 1; depth <= 5; depth++ {
		tests = append(tests,
			matchCase{name: fmt.Sprintf("the password of a flow action nested %d levels deep", depth), pattern: password, path: flow(depth, "params", "basic", "password"), want: true},
			matchCase{name: fmt.Sprintf("the token of a flow action nested %d levels deep", depth), pattern: token, path: flow(depth, "params", "token"), want: true},
		)
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			pattern, err := registry.ParseSecretPath(test.pattern)
			require.NoError(t, err)

			assert.Equal(t, test.want, registry.MatchSecretPath(pattern, test.path))
		})
	}
}

func TestMatchSecretPath_LongPaths(t *testing.T) {
	// A path as deep as the body parser reads, against patterns that could make a
	// matcher that tries every way of placing the descendant steps explode. A
	// matcher that backtracks needs time that grows with the power of the number
	// of descendant steps, this one needs time in proportion to the path, so the
	// bound is far above what it needs and far below what that would.
	const steps = 10000

	path := make([]string, steps)
	for n := range path {
		path[n] = "a"
	}

	tests := []struct {
		name    string
		pattern string
		path    []string
		want    bool
	}{
		{name: "two descendant steps that match", pattern: "$.a..a..a.a", path: path, want: true},
		{name: "two descendant steps that do not match, at the end of the path", pattern: "$.a..a..a.b", path: append(slices.Clone(path), "c"), want: false},
		{name: "two descendant steps that match the last step only", pattern: "$.a..a..a.b", path: append(slices.Clone(path), "b"), want: true},
		{name: "two descendant steps and an item that never comes", pattern: "$.a..a[*]..a.a", path: path, want: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			pattern, err := registry.ParseSecretPath(test.pattern)
			require.NoError(t, err)

			started := time.Now()
			got := registry.MatchSecretPath(pattern, test.path)

			assert.Equal(t, test.want, got)
			assert.Less(t, time.Since(started), 2*time.Second)
		})
	}
}

func TestParseIndex_SemanticFailures(t *testing.T) {
	record := func(version string, change func(record *registry.VersionRecord)) registry.VersionRecord {
		r := registrytest.NewVersion(version)
		change(&r)

		return r
	}
	nothing := func(*registry.VersionRecord) {}

	tests := []struct {
		name    string
		plugins []registry.Plugin
		wantErr string
	}{
		{
			name: "latest is not among the versions",
			plugins: []registry.Plugin{func() registry.Plugin {
				p := registrytest.NewPlugin(testPluginID, registrytest.NewVersion("1.0.0"))
				p.Latest = "9.9.9"

				return p
			}()},
			wantErr: `plugins[0].latest: version "9.9.9" is not listed in versions`,
		},
		{
			name:    "a version is listed twice",
			plugins: []registry.Plugin{registrytest.NewPlugin(testPluginID, record("1.0.0", nothing), record("1.0.0", nothing))},
			wantErr: `plugins[0].versions[1].version: duplicate version "1.0.0", already used by plugins[0].versions[0]`,
		},
		{
			name: "an artifact is for a platform that is not listed",
			plugins: []registry.Plugin{registrytest.NewPlugin(testPluginID, record("1.0.0", func(r *registry.VersionRecord) {
				r.Platforms = []plugins.Platform{plugins.PlatformDarwinArm64}
			}))},
			wantErr: `plugins[0].versions[0].artifacts[1]: platform "linux-x64" is not listed in platforms`,
		},
		{
			name: "an artifact is for a platform that does not exist",
			plugins: []registry.Plugin{registrytest.NewPlugin(testPluginID, record("1.0.0", func(r *registry.VersionRecord) {
				r.Artifacts[0].OS = "windows"
				r.Artifacts[0].Arch = "arm64"
			}))},
			wantErr: "plugins[0].versions[0].artifacts[0]: os \"windows\", arch \"arm64\" and libc \"\" are not a supported platform",
		},
		{
			name: "two artifacts are for the same platform",
			plugins: []registry.Plugin{registrytest.NewPlugin(testPluginID, record("1.0.0", func(r *registry.VersionRecord) {
				r.Artifacts = append(r.Artifacts, r.Artifacts[0])
			}))},
			wantErr: `plugins[0].versions[0].artifacts[2]: duplicate artifact for platform "darwin-arm64"`,
		},
		{
			name: "the permissions hash does not match the permissions",
			plugins: []registry.Plugin{registrytest.NewPlugin(testPluginID, record("1.0.0", func(r *registry.VersionRecord) {
				r.Permissions.Scopes = []plugins.ScopePermission{scope("read:clients", "Lists the clients")}
			}))},
			wantErr: "plugins[0].versions[0].permissionsHash:",
		},
		{
			name: "the permissions hash does not match the commands",
			plugins: []registry.Plugin{registrytest.NewPlugin(testPluginID, record("1.0.0", func(r *registry.VersionRecord) {
				r.Commands[0].Interactive = true
			}))},
			wantErr: "plugins[0].versions[0].permissionsHash:",
		},
		{
			name: "two commands have the same name",
			plugins: []registry.Plugin{registrytest.NewPlugin(testPluginID, record("1.0.0", func(r *registry.VersionRecord) {
				r.Commands = append(r.Commands, r.Commands[0])
				*r = registrytest.Seal(*r)
			}))},
			wantErr: `plugins[0].versions[0].commands[1].name: duplicate command name "run"`,
		},
		{
			name: "a plugin id is used twice",
			plugins: []registry.Plugin{
				registrytest.NewPlugin(testPluginID, registrytest.NewVersion("1.0.0")),
				registrytest.NewPlugin(testPluginID, registrytest.NewVersion("1.0.0")),
			},
			wantErr: `plugins[1].id: duplicate plugin id "auth0/checkmate", already used by plugins[0]`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			builder := registrytest.NewIndexBuilder()
			for _, plugin := range test.plugins {
				builder.AddPlugin(plugin)
			}

			_, err := registry.ParseIndex(builder.Build())

			requireInvalid(t, err, test.wantErr)
		})
	}
}

func TestParseIndex_WindowsExecutable(t *testing.T) {
	tests := []struct {
		name     string
		platform plugins.Platform
		bin      string

		// The expected error, which is empty when the index is valid.
		wantErr string
	}{
		{name: "an exe", platform: plugins.PlatformWindowsX64, bin: "plugin.exe"},
		{name: "an exe in upper case", platform: plugins.PlatformWindowsX64, bin: "PLUGIN.EXE"},
		{name: "a name that holds another extension before the exe", platform: plugins.PlatformWindowsX64, bin: "plugin.cmd.exe"},
		{name: "a name without an extension", platform: plugins.PlatformWindowsX64, bin: "plugin", wantErr: `plugins[0].versions[0].artifacts[2].bin: "plugin" must end in .exe`},
		{name: "a bat script", platform: plugins.PlatformWindowsX64, bin: "plugin.bat", wantErr: `plugins[0].versions[0].artifacts[2].bin: "plugin.bat" must end in .exe`},
		{name: "a cmd script in upper case", platform: plugins.PlatformWindowsX64, bin: "PLUGIN.CMD", wantErr: `plugins[0].versions[0].artifacts[2].bin: "PLUGIN.CMD" must end in .exe`},
		{name: "a script name on a platform that is not Windows", platform: plugins.PlatformLinuxArm64, bin: "plugin.cmd"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			record := registrytest.NewVersion("1.0.0")
			record.Platforms = append(record.Platforms, test.platform)
			record.Artifacts = append(record.Artifacts, registrytest.NewArtifact(test.platform, "https://downloads.example.com/1.0.0/plugin.zip", registry.ArtifactFormatZip, test.bin, []byte("archive")))

			_, err := registry.ParseIndex(registrytest.NewIndexBuilder().AddPlugin(registrytest.NewPlugin(testPluginID, record)).Build())

			if test.wantErr == "" {
				require.NoError(t, err)

				return
			}

			requireInvalid(t, err, test.wantErr)
		})
	}
}

func TestParseIndex_DuplicateKeys(t *testing.T) {
	// The helper "after" adds a key right after the first time the marker
	// appears, which makes the object that the marker opens have that key twice.
	after := func(marker, key string) func(index string) string {
		return func(index string) string {
			require.Contains(t, index, marker)

			return strings.Replace(index, marker, marker+key, 1)
		}
	}
	// The helper "atEnd" adds members to the end of the root object.
	atEnd := func(members string) func(index string) string {
		return func(index string) string {
			return strings.TrimSuffix(index, "}") + "," + members + "}"
		}
	}

	tests := []struct {
		name    string
		corrupt func(index string) string
		wantErr string
	}{
		{name: "at the root", corrupt: after(`{`, `"version":1,`), wantErr: `$: duplicate key "version"`},
		{name: "a second plugins list", corrupt: atEnd(`"plugins":[]`), wantErr: `$: duplicate key "plugins"`},
		{name: "a second policy", corrupt: atEnd(`"policy":{"checkIntervalHours":1},"policy":{}`), wantErr: `$: duplicate key "policy"`},
		{name: "in a plugin", corrupt: after(`"plugins":[{`, `"id":"auth0/other",`), wantErr: `$.plugins[0]: duplicate key "id"`},
		{name: "in an owner", corrupt: after(`"owner":{`, `"team":"Other",`), wantErr: `$.plugins[0].owner: duplicate key "team"`},
		{name: "in a version record", corrupt: after(`"versions":[{`, `"version":"1.0.0",`), wantErr: `$.plugins[0].versions[0]: duplicate key "version"`},
		{name: "in an artifact", corrupt: after(`"artifacts":[{`, `"os":"darwin",`), wantErr: `$.plugins[0].versions[0].artifacts[0]: duplicate key "os"`},
		{name: "in permissions", corrupt: after(`"permissions":{`, `"scopes":["read:users"],`), wantErr: `$.plugins[0].versions[0].permissions: duplicate key "scopes"`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := registry.ParseIndex([]byte(test.corrupt(string(testBuilder().Build()))))

			requireInvalid(t, err, test.wantErr)
		})
	}
}

func TestParseIndex_NormalizedPermissions(t *testing.T) {
	host := func(host string) plugins.HostPermission { return plugins.HostPermission{Host: host, Reason: "Why"} }
	file := func(path string) plugins.FilePermission {
		return plugins.FilePermission{Path: path, Access: plugins.FileAccessRead, Reason: "Why"}
	}
	env := func(name string) plugins.EnvPermission { return plugins.EnvPermission{Name: name, Reason: "Why"} }
	secret := func(path string) plugins.SecretPermission { return plugins.SecretPermission{Path: path, Reason: "Why"} }

	tests := []struct {
		name    string
		change  func(p *plugins.Permissions)
		wantErr string
	}{
		{name: "unsorted scopes", change: func(p *plugins.Permissions) {
			p.Scopes = []plugins.ScopePermission{scope("read:users", "Why"), scope("read:clients", "Why")}
		}, wantErr: ".permissions.scopes:"},
		{name: "scopes with the same name in the wrong order of reasons", change: func(p *plugins.Permissions) {
			p.Scopes = []plugins.ScopePermission{scope("read:clients", "B"), scope("read:clients", "A")}
		}, wantErr: ".permissions.scopes:"},
		{name: "scopes with the same name and reason, with optional first", change: func(p *plugins.Permissions) {
			p.Scopes = []plugins.ScopePermission{{Name: "read:clients", Reason: "Why", Optional: true}, scope("read:clients", "Why")}
		}, wantErr: ".permissions.scopes:"},
		{name: "duplicate scopes", change: func(p *plugins.Permissions) {
			p.Scopes = []plugins.ScopePermission{scope("read:clients", "Why"), scope("read:clients", "Why")}
		}, wantErr: ".permissions.scopes:"},
		{name: "unsorted hosts", change: func(p *plugins.Permissions) {
			p.Hosts = []plugins.HostPermission{host("b.example.com"), host("a.example.com")}
		}, wantErr: ".permissions.hosts:"},
		{name: "duplicate hosts", change: func(p *plugins.Permissions) {
			p.Hosts = []plugins.HostPermission{host("a.example.com"), host("a.example.com")}
		}, wantErr: ".permissions.hosts:"},
		{name: "unsorted files", change: func(p *plugins.Permissions) { p.Files = []plugins.FilePermission{file("b"), file("a")} }, wantErr: ".permissions.files:"},
		{name: "duplicate files", change: func(p *plugins.Permissions) { p.Files = []plugins.FilePermission{file("a"), file("a")} }, wantErr: ".permissions.files:"},
		{name: "unsorted env", change: func(p *plugins.Permissions) { p.Env = []plugins.EnvPermission{env("B"), env("A")} }, wantErr: ".permissions.env:"},
		{name: "duplicate env", change: func(p *plugins.Permissions) { p.Env = []plugins.EnvPermission{env("A"), env("A")} }, wantErr: ".permissions.env:"},
		{name: "unsorted secrets", change: func(p *plugins.Permissions) { p.Secrets = []plugins.SecretPermission{secret("$.b"), secret("$.a")} }, wantErr: ".permissions.secrets:"},
		{name: "secrets with the same path in the wrong order of reasons", change: func(p *plugins.Permissions) {
			p.Secrets = []plugins.SecretPermission{{Path: "$.a", Reason: "B"}, {Path: "$.a", Reason: "A"}}
		}, wantErr: ".permissions.secrets:"},
		{name: "duplicate secrets", change: func(p *plugins.Permissions) { p.Secrets = []plugins.SecretPermission{secret("$.a"), secret("$.a")} }, wantErr: ".permissions.secrets:"},
		{
			name: "sorted and distinct permissions",
			change: func(p *plugins.Permissions) {
				p.Scopes = []plugins.ScopePermission{scope("read:clients", "Why"), scope("read:users", "Why")}
				p.Hosts = []plugins.HostPermission{host("a.example.com"), host("b.example.com")}
				p.Files = []plugins.FilePermission{file("a"), file("b")}
				p.Env = []plugins.EnvPermission{env("A"), env("B")}
				p.Secrets = []plugins.SecretPermission{secret("$.a"), secret("$.b")}
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// The hash is calculated from the permissions exactly as they are
			// written, so only the normalization check can reject them.
			record := registrytest.NewVersion("1.0.0")
			test.change(&record.Permissions)
			record = registrytest.Seal(record)

			_, err := registry.ParseIndex(registrytest.NewIndexBuilder().AddPlugin(registrytest.NewPlugin(testPluginID, record)).Build())

			if test.wantErr == "" {
				require.NoError(t, err)
				return
			}

			requireInvalid(t, err, "plugins[0].versions[0]"+test.wantErr)

			assert.Contains(t, err.Error(), "not normalized, must be sorted and free of exact duplicates")
		})
	}
}

// parseRecord seals the record and parses an index that holds only it.
func parseRecord(record registry.VersionRecord) (*registry.Index, error) {
	return registry.ParseIndex(registrytest.NewIndexBuilder().AddPlugin(registrytest.NewPlugin(testPluginID, registrytest.Seal(record))).Build())
}

func TestParseIndex_ScopeObjects(t *testing.T) {
	scopesPath := versionPath("permissions", "scopes")

	t.Run("accepts scopes that have a reason", func(t *testing.T) {
		record := registrytest.NewVersion("1.0.0")
		record.Permissions.Scopes = []plugins.ScopePermission{
			scope("read:clients", "Lists the clients"),
			{Name: "read:users", Reason: "Reads the users", Optional: true},
		}

		index, err := parseRecord(record)

		require.NoError(t, err)
		assert.Equal(t, record.Permissions.Scopes, index.Plugins[0].Versions[0].Permissions.Scopes)
	})

	t.Run("accepts the same scope with two different reasons", func(t *testing.T) {
		record := registrytest.NewVersion("1.0.0")
		record.Permissions.Scopes = []plugins.ScopePermission{
			scope("read:clients", "Lists the clients"),
			scope("read:clients", "Reads one client before it is changed"),
		}

		index, err := parseRecord(record)

		require.NoError(t, err)
		assert.Len(t, index.Plugins[0].Versions[0].Permissions.Scopes, 2)
	})

	t.Run("accepts the same scope as required and as optional", func(t *testing.T) {
		record := registrytest.NewVersion("1.0.0")
		record.Permissions.Scopes = []plugins.ScopePermission{
			scope("read:clients", "Lists the clients"),
			{Name: "read:clients", Reason: "Lists the clients", Optional: true},
		}

		_, err := parseRecord(record)

		assert.NoError(t, err)
	})

	t.Run("accepts a reason of 200 characters", func(t *testing.T) {
		record := registrytest.NewVersion("1.0.0")
		record.Permissions.Scopes = []plugins.ScopePermission{scope("read:clients", strings.Repeat("a", 200))}

		_, err := parseRecord(record)

		assert.NoError(t, err)
	})

	invalid := []struct {
		name     string
		scopes   any
		wantErrs []string
	}{
		{name: "a scope that is a plain string", scopes: []any{"read:clients"}, wantErrs: []string{"permissions.scopes[0]:"}},
		{name: "a scope without a reason", scopes: []any{map[string]any{"name": "read:clients"}}, wantErrs: []string{"permissions.scopes[0].reason: required field is missing"}},
		{name: "a scope without a name", scopes: []any{map[string]any{"reason": "Why"}}, wantErrs: []string{"permissions.scopes[0].name: required field is missing"}},
		{name: "a scope with an empty reason", scopes: []any{map[string]any{"name": "read:clients", "reason": ""}}, wantErrs: []string{"permissions.scopes[0].reason:"}},
		{name: "a reason with a bidirectional override", scopes: []any{map[string]any{"name": "read:clients", "reason": "Reads \u202eclients"}}, wantErrs: []string{"permissions.scopes[0].reason:"}},
		{name: "a reason with a line break", scopes: []any{map[string]any{"name": "read:clients", "reason": "Line one\nline two"}}, wantErrs: []string{"permissions.scopes[0].reason:"}},
		{name: "a reason of 201 characters", scopes: []any{map[string]any{"name": "read:clients", "reason": strings.Repeat("a", 201)}}, wantErrs: []string{"permissions.scopes[0].reason:", "maxLength"}},
		{name: "a reason that is the optional mark", scopes: []any{map[string]any{"name": "read:clients", "reason": "Lists the clients (used if available)"}}, wantErrs: []string{"permissions.scopes[0].reason:"}},
		{name: "a reason with the optional mark in capitals and extra spaces", scopes: []any{map[string]any{"name": "read:clients", "reason": "Lists (USED  if available )"}}, wantErrs: []string{"permissions.scopes[0].reason:"}},
		{name: "a reason with the optional mark and a no-break space", scopes: []any{map[string]any{"name": "read:clients", "reason": "Lists (used\xc2\xa0if available)"}}, wantErrs: []string{"permissions.scopes[0].reason:"}},
		{name: "an optional that is not a boolean", scopes: []any{map[string]any{"name": "read:clients", "reason": "Why", "optional": "yes"}}, wantErrs: []string{"permissions.scopes[0].optional:"}},
		{name: "a scope with an unknown field", scopes: []any{map[string]any{"name": "read:clients", "reason": "Why", "level": 1}}, wantErrs: []string{"permissions.scopes[0].level: unknown field"}},
		{name: "a scope name that is not a scope", scopes: []any{map[string]any{"name": "Read Clients", "reason": "Why"}}, wantErrs: []string{"permissions.scopes[0].name:"}},
	}

	for _, test := range invalid {
		t.Run("rejects "+test.name, func(t *testing.T) {
			_, err := parseMutated(t, setValue(test.scopes, scopesPath...))

			requireInvalid(t, err, test.wantErrs...)
		})
	}

	sealed := func() []byte {
		record := registrytest.NewVersion("1.0.0")
		record.Permissions.Scopes = []plugins.ScopePermission{scope("read:clients", "Lists the clients")}

		return registrytest.NewIndexBuilder().AddPlugin(registrytest.NewPlugin(testPluginID, registrytest.Seal(record))).Build()
	}

	t.Run("rejects a hash that no longer matches after only the reason changed", func(t *testing.T) {
		_, err := registry.ParseIndex(sealed())
		require.NoError(t, err)

		_, err = registry.ParseIndex(mutateIndex(t, sealed(), setValue("Lists every client", append(scopesPath, 0, "reason")...)))

		requireInvalid(t, err, "plugins[0].versions[0].permissionsHash:", "does not match")
	})

	t.Run("rejects a hash that no longer matches after only optional changed", func(t *testing.T) {
		_, err := registry.ParseIndex(mutateIndex(t, sealed(), setValue(true, append(scopesPath, 0, "optional")...)))

		requireInvalid(t, err, "plugins[0].versions[0].permissionsHash:", "does not match")
	})
}

func TestParseIndex_CommandNames(t *testing.T) {
	parseNames := func(names ...string) error {
		record := registrytest.NewVersion("1.0.0")
		record.Commands = nil

		for _, name := range names {
			record.Commands = append(record.Commands, plugins.ConsentCommand{Name: name})
		}

		_, err := parseRecord(record)

		return err
	}

	t.Run("accepts one to three words", func(t *testing.T) {
		assert.NoError(t, parseNames("scan", "scan secrets", "scan secrets deep"))
	})

	t.Run("accepts words with digits and hyphens", func(t *testing.T) {
		assert.NoError(t, parseNames("scan-2 deep-dive"))
	})

	for _, name := range []string{"scan secrets deep now", "scan  secrets", " scan", "scan ", "Scan", "scan Secrets", "scan\tsecrets", "scan/secrets", "2scan", ""} {
		t.Run("rejects "+strconv.Quote(name), func(t *testing.T) {
			requireInvalid(t, parseNames(name), "plugins[0].versions[0].commands[0].name:")
		})
	}
}

func TestParseIndex_Engines(t *testing.T) {
	parseEngines := func(constraint string) error {
		record := registrytest.NewVersion("1.0.0")
		record.Engines = &plugins.Engines{Auth0CLI: constraint}

		_, err := parseRecord(record)

		return err
	}

	for _, constraint := range []string{">=1.41.0", ">=1.41.0 <2.0.0", ">=1.41.0-beta.3", ">=1.41.0-beta.3 <2.0.0-rc.1", "=1.41.0-0"} {
		t.Run("accepts "+constraint, func(t *testing.T) {
			assert.NoError(t, parseEngines(constraint))
		})
	}

	for _, constraint := range []string{">=1.41.0+build", ">=1.41.0-beta.3+build", ">=1.41.0-", ">=1.41.0-01", ">=1.41", "1.41.0", ">=v1.41.0"} {
		t.Run("rejects "+constraint, func(t *testing.T) {
			requireInvalid(t, parseEngines(constraint), "plugins[0].versions[0].engines.auth0-cli:")
		})
	}
}

func TestParseIndex_PolicyLimits(t *testing.T) {
	tests := []struct {
		setting string
		max     int64
	}{
		{setting: "offlineGraceDays", max: 3650},
		{setting: "checkIntervalHours", max: 8760},
		{setting: "maxDownloadBytes", max: 4294967296},
		{setting: "versionRetention", max: 1000},
	}

	for _, test := range tests {
		t.Run(test.setting+" accepts its maximum", func(t *testing.T) {
			_, err := parseMutated(t, setValue(map[string]any{test.setting: json.Number(strconv.FormatInt(test.max, 10))}, "policy"))
			assert.NoError(t, err)
		})

		t.Run(test.setting+" rejects more than its maximum", func(t *testing.T) {
			_, err := parseMutated(t, setValue(map[string]any{test.setting: json.Number(strconv.FormatInt(test.max+1, 10))}, "policy"))

			requireInvalid(t, err, "policy."+test.setting+":")
		})
	}
}

// contractVector is one document of the index contract vectors, which hold either
// a document or its raw text.
type contractVector struct {
	Name     string          `json:"name"`
	Reason   string          `json:"reason"`
	Names    string          `json:"names"`
	Document json.RawMessage `json:"document"`
	Raw      string          `json:"raw"`
}

// data returns the bytes of the document.
func (v contractVector) data() []byte {
	if v.Raw != "" {
		return []byte(v.Raw)
	}

	return v.Document
}

func TestParseIndex_ContractVectors(t *testing.T) {
	content, err := os.ReadFile("testdata/index-contract-vectors.json")
	require.NoError(t, err)

	var vectors struct {
		Valid   []contractVector `json:"valid"`
		Invalid []contractVector `json:"invalid"`
	}
	require.NoError(t, json.Unmarshal(content, &vectors))
	require.NotEmpty(t, vectors.Valid)
	require.NotEmpty(t, vectors.Invalid)

	for _, vector := range vectors.Valid {
		t.Run("accepts "+vector.Name, func(t *testing.T) {
			_, err := registry.ParseIndex(vector.data())
			assert.NoError(t, err)
		})
	}

	// What the error of each reason says.
	messages := map[string][]string{
		"duplicate-key":             {"duplicate key"},
		"case-variant-key":          {"field name must be written as"},
		"unsorted-permissions":      {"not normalized"},
		"duplicate-permissions":     {"not normalized"},
		"invalid-secret-path":       {"does not match pattern"},
		"refused-secret-path":       {"more than 2 descendant steps"},
		"permissions-hash-mismatch": {"does not match"},
		"unsafe-text":               {"does not match pattern", "maxLength"},
		"invalid-version":           {"does not match pattern"},
		"version-too-long":          {"maxLength: got 65, want 64"},
		"text-too-long":             {"maxLength: got 201, want 200"},
		"optional-mark-in-reason":   {"'not' failed"},
		"windows-device-name":       {"device name on Windows"},
	}

	for _, vector := range vectors.Invalid {
		t.Run("rejects "+vector.Name, func(t *testing.T) {
			wanted, known := messages[vector.Reason]
			require.True(t, known, "unknown reason %q", vector.Reason)

			index, err := registry.ParseIndex(vector.data())

			assert.Nil(t, index)
			require.ErrorIs(t, err, registry.ErrInvalidIndex)
			assert.Contains(t, err.Error(), vector.Names)

			for _, want := range wanted {
				assert.Contains(t, err.Error(), want)
			}
		})
	}
}
