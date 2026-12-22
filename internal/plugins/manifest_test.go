package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// manifestTextField describes one free text field of a manifest.
type manifestTextField struct {
	name   string
	path   []any
	want   string
	max    int
	prefix string
}

// manifestTextFields lists every free text field of a manifest, with the path of
// the field in the valid example manifest, the start of the error that names it
// and the longest value it accepts. A field that must hold a URL has the prefix
// that every value of it starts with, and its longest value counts the prefix.
var manifestTextFields = []manifestTextField{
	{name: "a plugin description", path: []any{"description"}, want: "description:", max: 120},
	{name: "an owner team", path: []any{"owner", "team"}, want: "owner.team:", max: 100},
	{name: "a command description", path: []any{"commands", 0, "description"}, want: "commands[0].description:", max: 200},
	{name: "a flag description", path: []any{"commands", 0, "flags", 0, "description"}, want: "commands[0].flags[0].description:", max: 200},
	{name: "a scope reason", path: []any{"commands", 0, "permissions", "scopes", 0, "reason"}, want: "commands[0].permissions.scopes[0].reason:", max: 200},
	{name: "a host reason", path: []any{"commands", 0, "permissions", "hosts", 0, "reason"}, want: "commands[0].permissions.hosts[0].reason:", max: 200},
	{name: "a file reason", path: []any{"commands", 0, "permissions", "files", 0, "reason"}, want: "commands[0].permissions.files[0].reason:", max: 200},
	{name: "a file path", path: []any{"commands", 0, "permissions", "files", 0, "path"}, want: "commands[0].permissions.files[0].path:", max: 1024},
	{name: "an env reason", path: []any{"commands", 0, "permissions", "env", 0, "reason"}, want: "commands[0].permissions.env[0].reason:", max: 200},
	{name: "a flag default", path: []any{"commands", 0, "flags", 0, "default"}, want: "commands[0].flags[0].default:", max: 200},
	{name: "an exit code meaning", path: []any{"commands", 0, "exitCodes", 0, "meaning"}, want: "commands[0].exitCodes[0].meaning:", max: 200},
	{name: "a schema reference", path: []any{"$schema"}, want: "$schema:", max: 2048},
	{name: "a homepage", path: []any{"homepage"}, want: "homepage:", max: 2048, prefix: "https://example.com/"},
	{name: "an owner bugs URL", path: []any{"owner", "bugs"}, want: "owner.bugs:", max: 2048, prefix: "https://example.com/"},
}

// valueOfLength returns a valid value of the field that has exactly length
// characters.
func valueOfLength(field manifestTextField, length int) string {
	return field.prefix + strings.Repeat("a", length-len(field.prefix))
}

// manifestCase mutates the valid example manifest and lists the substrings
// that the resulting error must contain. An empty list means no error.
type manifestCase struct {
	name     string
	mutate   func(manifest map[string]any)
	wantErrs []string
}

func readValidManifest(t *testing.T) []byte {
	t.Helper()

	data, err := os.ReadFile("testdata/valid-manifest.json")
	require.NoError(t, err)

	// A checkout on Windows can turn the line breaks into CRLF, and the tests that
	// edit the text look for the LF.
	return bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
}

// mutateManifest applies fn to the valid manifest and returns the new JSON.
func mutateManifest(t *testing.T, fn func(manifest map[string]any)) []byte {
	t.Helper()

	var manifest map[string]any
	require.NoError(t, json.Unmarshal(readValidManifest(t), &manifest))

	fn(manifest)

	data, err := json.Marshal(manifest)
	require.NoError(t, err)

	return data
}

func parseMutated(t *testing.T, fn func(manifest map[string]any)) *Manifest {
	t.Helper()

	manifest, err := ParseManifest(mutateManifest(t, fn))
	require.NoError(t, err)

	return manifest
}

// follow walks path from root. A string step selects a key of an object and an
// int step selects an element of an array.
func follow(root any, path []any) any {
	current := root

	for _, step := range path {
		switch key := step.(type) {
		case string:
			current = current.(map[string]any)[key]
		case int:
			current = current.([]any)[key]
		}
	}

	return current
}

// setValue returns a mutation that sets the value at path.
func setValue(value any, path ...any) func(manifest map[string]any) {
	return func(manifest map[string]any) {
		parent := follow(manifest, path[:len(path)-1])

		switch last := path[len(path)-1].(type) {
		case string:
			parent.(map[string]any)[last] = value
		case int:
			parent.([]any)[last] = value
		}
	}
}

// removeValue returns a mutation that deletes the object key at path.
func removeValue(path ...any) func(manifest map[string]any) {
	return func(manifest map[string]any) {
		delete(follow(manifest, path[:len(path)-1]).(map[string]any), path[len(path)-1].(string))
	}
}

// setCommand and removeCommand are setValue and removeValue relative to the
// first command of the manifest.
func setCommand(value any, path ...any) func(manifest map[string]any) {
	return setValue(value, append([]any{"commands", 0}, path...)...)
}

func removeCommand(path ...any) func(manifest map[string]any) {
	return removeValue(append([]any{"commands", 0}, path...)...)
}

// combine returns a mutation that applies all of the given mutations.
func combine(mutations ...func(manifest map[string]any)) func(manifest map[string]any) {
	return func(manifest map[string]any) {
		for _, mutate := range mutations {
			mutate(manifest)
		}
	}
}

// requireValidationError asserts that err is a *ValidationError that contains
// all of the wanted substrings.
func requireValidationError(t *testing.T, err error, wantErrs ...string) {
	t.Helper()

	require.Error(t, err)

	var validationErr *ValidationError
	require.True(t, errors.As(err, &validationErr), "want *ValidationError, got %T", err)
	assert.NotEmpty(t, validationErr.Errors)

	for _, want := range wantErrs {
		assert.Contains(t, err.Error(), want)
	}
}

// schemaEnum returns the enum found at path in the embedded schema.
func schemaEnum(t *testing.T, path ...any) []string {
	t.Helper()

	var schema map[string]any
	require.NoError(t, json.Unmarshal(ManifestSchema(), &schema))

	var values []string
	for _, value := range follow(schema, path).([]any) {
		values = append(values, value.(string))
	}

	return values
}

func TestManifestSchema(t *testing.T) {
	t.Run("compiles", func(t *testing.T) {
		schema, err := compileSchema()
		require.NoError(t, err)
		assert.NotNil(t, schema)
	})

	t.Run("targets draft 2020-12", func(t *testing.T) {
		var schema map[string]any
		require.NoError(t, json.Unmarshal(ManifestSchema(), &schema))
		assert.Equal(t, "https://json-schema.org/draft/2020-12/schema", schema["$schema"])
	})

	t.Run("returns a copy that cannot change the embedded schema", func(t *testing.T) {
		first := ManifestSchema()
		original := string(first)
		first[0] = 'X'

		assert.Equal(t, original, string(ManifestSchema()))
		_, err := ParseManifest(readValidManifest(t))
		assert.NoError(t, err)
	})
}

func TestEnumsMatchSchema(t *testing.T) {
	t.Run("platforms", func(t *testing.T) {
		var got []string
		for _, platform := range AllPlatforms() {
			got = append(got, string(platform))
		}

		assert.Equal(t, schemaEnum(t, "properties", "platforms", "items", "enum"), got)
	})

	t.Run("flag types", func(t *testing.T) {
		got := []string{
			string(FlagTypeString), string(FlagTypeBool), string(FlagTypeInt), string(FlagTypeFloat), string(FlagTypeStringArray),
		}

		assert.Equal(t, schemaEnum(t, "$defs", "flag", "properties", "type", "enum"), got)
	})

	t.Run("file accesses", func(t *testing.T) {
		got := []string{string(FileAccessRead), string(FileAccessWrite)}

		assert.Equal(t, schemaEnum(t, "$defs", "permissions", "properties", "files", "items", "properties", "access", "enum"), got)
	})
}

func TestPlatform(t *testing.T) {
	tests := []struct {
		platform Platform
		os       string
		arch     string
		libc     string
	}{
		{platform: PlatformDarwinArm64, os: "darwin", arch: "arm64"},
		{platform: PlatformDarwinX64, os: "darwin", arch: "x64"},
		{platform: PlatformLinuxX64, os: "linux", arch: "x64", libc: "glibc"},
		{platform: PlatformLinuxArm64, os: "linux", arch: "arm64", libc: "glibc"},
		{platform: PlatformLinuxX64Musl, os: "linux", arch: "x64", libc: "musl"},
		{platform: PlatformLinuxArm64Musl, os: "linux", arch: "arm64", libc: "musl"},
		{platform: PlatformWindowsX64, os: "windows", arch: "x64"},
		{platform: Platform("freebsd-x64")},
	}

	for _, test := range tests {
		t.Run("describes "+string(test.platform), func(t *testing.T) {
			assert.Equal(t, test.os, test.platform.OS())
			assert.Equal(t, test.arch, test.platform.Arch())
			assert.Equal(t, test.libc, test.platform.Libc())

			found, ok := PlatformFor(test.os, test.arch, test.libc)
			assert.Equal(t, test.os != "", ok)
			assert.Equal(t, test.platform == found, ok)
		})
	}

	t.Run("finds no platform for a Linux build without a C library", func(t *testing.T) {
		_, ok := PlatformFor("linux", "x64", "")
		assert.False(t, ok)
	})

	t.Run("lists all seven platforms in manifest order", func(t *testing.T) {
		assert.Len(t, AllPlatforms(), 7)
		assert.Equal(t, PlatformDarwinArm64, AllPlatforms()[0])
	})

	t.Run("returns a list that callers can change", func(t *testing.T) {
		platforms := AllPlatforms()
		platforms[0] = "changed"

		assert.Equal(t, PlatformDarwinArm64, AllPlatforms()[0])
	})
}

func TestParseManifest_Valid(t *testing.T) {
	t.Run("parses the example manifest", func(t *testing.T) {
		manifest, err := ParseManifest(readValidManifest(t))
		require.NoError(t, err)

		assert.Equal(t, "https://raw.githubusercontent.com/auth0/cli-plugins-registry/main/schema/plugin.v1.schema.json", manifest.Schema)
		assert.Equal(t, "auth0/checkmate", manifest.ID)
		assert.Equal(t, "checkmate", manifest.Name())
		assert.Equal(t, "1.0.0", manifest.Version)
		assert.Equal(t, 1, manifest.APIVersion)
		assert.Equal(t, "Run a tenant security audit", manifest.Description)
		assert.Equal(t, "CheckMate", manifest.Owner.Team)
		assert.Equal(t, "https://github.com/auth0/auth0-checkmate/issues", manifest.Owner.Bugs)
		assert.Empty(t, manifest.Homepage)
		require.NotNil(t, manifest.Engines)
		assert.Equal(t, ">=1.39.0", manifest.Engines.Auth0CLI)
		assert.Equal(t, AllPlatforms(), manifest.Platforms)

		require.Len(t, manifest.Commands, 1)
		command := manifest.Commands[0]
		assert.Equal(t, "checkmate", command.Name)
		assert.Equal(t, "10m", command.Timeout)
		assert.False(t, command.Interactive)
		assert.Equal(t, []Flag{
			{Name: "validators", Type: FlagTypeString, Description: "Validators to run"},
			{Name: "format", Type: FlagTypeString, Description: "Report format", Default: "table", Enum: []string{"table", "markdown", "sarif"}},
			{Name: "report-name", Type: FlagTypeString, Description: "Name of the saved report", Required: true},
		}, command.Flags)
		assert.Equal(t, []ExitCode{
			{Code: 1, Meaning: "Findings at or above the threshold"},
			{Code: 3, Meaning: "A source was denied with --strict"},
		}, command.ExitCodes)
		assert.Equal(t, &Output{JSON: true, AgentMode: true}, command.Output)
		require.NotNil(t, command.Permissions)
		assert.Equal(t, []ScopePermission{
			{Name: "read:tenant_settings", Reason: "Reads tenant settings to check security defaults."},
			{Name: "read:clients", Reason: "Reads application settings to check callbacks and grant types."},
			{Name: "read:connections", Reason: "Reads connection settings to check password policy and MFA."},
			{Name: "read:hooks", Reason: "Checks for enabled Hooks.", Optional: true},
		}, command.Permissions.Scopes)
		assert.Equal(t, FileAccessWrite, command.Permissions.Files[0].Access)
	})

	flagWithShorthand := func(name, shorthand string) map[string]any {
		return map[string]any{"name": name, "shorthand": shorthand, "type": "string", "description": "A flag"}
	}

	tests := []manifestCase{
		{name: "counts characters, not bytes, in a scope reason", mutate: setValue(strings.Repeat("é", 200), manifestTextFields[4].path...)},
		{name: "accepts a scope reason that has the words used if available without parentheses", mutate: setValue("The data is used if available", manifestTextFields[4].path...)},
		{name: "accepts a scope reason with a parenthesis that is not the optional mark", mutate: setValue("Reads clients (used if possible) and (available if used)", manifestTextFields[4].path...)},
		{name: "accepts a host reason that contains the optional mark", mutate: setValue("Call the API (used if available)", manifestTextFields[5].path...)},
		{name: "accepts a file reason that contains the optional mark", mutate: setValue("Save the report (used if available)", manifestTextFields[6].path...)},
		{name: "accepts an env reason that contains the optional mark", mutate: setValue("Find the config (used if available)", manifestTextFields[8].path...)},
		{name: "accepts a prerelease version", mutate: setValue("1.0.0-rc.1", "version")},
		{name: "accepts a beta prerelease version", mutate: setValue("1.0.0-beta.1", "version")},
		{name: "accepts a prerelease with a numeric and a hyphenated identifier", mutate: setValue("1.0.0-0.alpha-1.7", "version")},
		{name: "accepts the largest core numbers that fit 64 bits", mutate: setValue("9999999999999999999.9999999999999999999.9999999999999999999", "version")},
		{name: "accepts a version of exactly 64 characters", mutate: setValue("1.0.0-"+strings.Repeat("a", 58), "version")},
		{name: "accepts a manifest without engines", mutate: removeValue("engines")},
		{name: "accepts a homepage", mutate: setValue("https://auth0.com/docs/checkmate?ref=cli#top", "homepage")},
		{name: "accepts a description of exactly 120 characters", mutate: setValue(strings.Repeat("a", 120), "description")},
		{
			name:   "accepts a command with only a name and a description",
			mutate: setValue([]any{map[string]any{"name": "hello", "description": "Say hello"}}, "commands"),
		},
		{name: "accepts a one word command name", mutate: setCommand("scan", "name")},
		{name: "accepts a two word command name", mutate: setCommand("scan secrets", "name")},
		{name: "accepts a three word command name", mutate: setCommand("scan secrets deep", "name")},
		{name: "accepts hyphens and digits inside command name words", mutate: setCommand("a-b c-d", "name")},
		{name: "accepts a command name with digits after the first letter of each word", mutate: setCommand("scan2 deep3-x", "name")},
		{
			name: "accepts a command and a nested command that starts with its name",
			mutate: setValue([]any{
				map[string]any{"name": "scan", "description": "Scan"},
				map[string]any{"name": "scan secrets", "description": "Scan for secrets"},
			}, "commands"),
		},
		{name: "accepts a compound timeout", mutate: setCommand("1h30m", "timeout")},
		{name: "accepts none as a timeout", mutate: setCommand("none", "timeout")},
		{name: "accepts the csv output mode", mutate: setCommand(map[string]any{"csv": true}, "output")},
		{name: "accepts empty permissions", mutate: setCommand(map[string]any{}, "permissions")},
		{name: "accepts a shortest secret path", mutate: setCommand([]any{secretEntry("$.a")}, "permissions", "secrets")},
		{name: "accepts a secret path under an array", mutate: setCommand([]any{secretEntry("$[*].options.bindPassword")}, "permissions", "secrets")},
		{name: "accepts a secret path with a deep match", mutate: setCommand([]any{secretEntry("$.actions[*]..params.basic.password")}, "permissions", "secrets")},
		{name: "accepts a secret path with a nested member", mutate: setCommand([]any{secretEntry("$.token_encryption.encryption_key")}, "permissions", "secrets")},
		{name: "accepts ten secrets", mutate: setCommand(secretEntries(10), "permissions", "secrets")},
		{name: "accepts no secrets", mutate: setCommand([]any{}, "permissions", "secrets")},
		{
			name: "accepts a secret reason of 200 characters",
			mutate: setCommand([]any{
				map[string]any{"path": "$.a", "reason": strings.Repeat("a", 200)},
			}, "permissions", "secrets"),
		},
		{
			name: "accepts the same secret path on two different commands",
			mutate: setValue([]any{
				map[string]any{
					"name": "one", "description": "One",
					"permissions": map[string]any{"secrets": []any{map[string]any{"path": "$.a", "reason": "First reason"}}},
				},
				map[string]any{
					"name": "two", "description": "Two",
					"permissions": map[string]any{"secrets": []any{map[string]any{"path": "$.a", "reason": "Second reason"}}},
				},
			}, "commands"),
		},
		{
			name: "accepts a scope name with an underscore before the colon",
			mutate: setValue([]any{
				map[string]any{
					"name": "one", "description": "One",
					"permissions": map[string]any{"scopes": []any{map[string]any{"name": "bulk_import:users", "reason": "Import users"}}},
				},
			}, "commands"),
		},
		{
			name: "accepts the same scope name on two different commands",
			mutate: setValue([]any{
				map[string]any{
					"name": "one", "description": "One",
					"permissions": map[string]any{"scopes": []any{map[string]any{"name": "read:clients", "reason": "First reason"}}},
				},
				map[string]any{
					"name": "two", "description": "Two",
					"permissions": map[string]any{"scopes": []any{map[string]any{"name": "read:clients", "reason": "Second reason", "optional": true}}},
				},
			}, "commands"),
		},
		{
			name:   "accepts a scope with optional set to false",
			mutate: setCommand([]any{map[string]any{"name": "read:clients", "reason": "Reads clients", "optional": false}}, "permissions", "scopes"),
		},
		{
			name: "accepts every flag type",
			mutate: setCommand([]any{
				map[string]any{"name": "a", "type": "string", "description": "A flag"},
				map[string]any{"name": "b", "type": "bool", "description": "A flag"},
				map[string]any{"name": "c", "type": "int", "description": "A flag"},
				map[string]any{"name": "d", "type": "float", "description": "A flag"},
				map[string]any{"name": "e", "type": "stringArray", "description": "A flag"},
			}, "flags"),
		},
		{
			name:   "accepts flag shorthands in both cases",
			mutate: setCommand([]any{flagWithShorthand("format", "f"), flagWithShorthand("force", "F")}, "flags"),
		},
		{name: "accepts several engine comparators", mutate: setValue(map[string]any{"auth0-cli": ">=1.39.0 <2.0.0"}, "engines")},
		{name: "accepts a prerelease engine comparator", mutate: setValue(map[string]any{"auth0-cli": ">=1.41.0-beta.3"}, "engines")},
		{name: "accepts a prerelease engine comparator with an upper bound", mutate: setValue(map[string]any{"auth0-cli": ">=1.41.0-beta.3 <2.0.0"}, "engines")},
		{name: "accepts an equal prerelease engine comparator", mutate: setValue(map[string]any{"auth0-cli": "=1.41.0-rc.1"}, "engines")},
		{name: "accepts a numeric prerelease engine comparator", mutate: setValue(map[string]any{"auth0-cli": ">=1.41.0-0"}, "engines")},
		{name: "accepts a hyphenated prerelease engine comparator", mutate: setValue(map[string]any{"auth0-cli": ">=1.41.0-alpha-1"}, "engines")},
		{name: "accepts a plain engine comparator", mutate: setValue(map[string]any{"auth0-cli": ">=1.41.0"}, "engines")},
		{name: "accepts a prerelease upper bound before a plain lower bound", mutate: setValue(map[string]any{"auth0-cli": "<2.0.0-0 >=1.0.0"}, "engines")},
		{
			name:   "accepts every engine comparator",
			mutate: setValue(map[string]any{"auth0-cli": ">1.0.0 >=1.0.0 <3.0.0 <=2.0.0 =1.2.3"}, "engines"),
		},
		{
			name: "accepts wildcard hosts and single label hosts",
			mutate: setCommand([]any{
				map[string]any{"host": "*.amazonaws.com", "reason": "Call AWS"},
				map[string]any{"host": "*.s3.amazonaws.com", "reason": "Call S3"},
				map[string]any{"host": "localhost", "reason": "Local server"},
			}, "permissions", "hosts"),
		},
	}

	for _, field := range manifestTextFields {
		tests = append(tests, manifestCase{
			name:   "accepts " + field.name + " of exactly " + strconv.Itoa(field.max) + " characters",
			mutate: setValue(valueOfLength(field, field.max), field.path...),
		})
	}

	// Separators next to real characters are fine, and the length limit counts
	// characters, not bytes.
	for _, field := range manifestTextFields {
		if field.prefix != "" {
			continue
		}

		for name, value := range map[string]string{
			"a space inside text":                    "a b",
			"a space on each side":                   " a ",
			"a no-break space around text":           "\u00a0a\u00a0",
			"an ideographic space in text":           "a\u3000b",
			"a single character":                     "a",
			"a single non-ASCII character":           "\u00e9",
			"a private use character alone":          "\ue000",
			"a warning sign with the emoji selector": "Replace \u26a0\ufe0f with care",
			"a check mark with the emoji selector":   "\u2714\ufe0f",
			"a heart with the emoji selector first":  "\u2764\ufe0f done",
			"a text selector after a character":      "a\ufe0e",
		} {
			tests = append(tests, manifestCase{
				name:   "accepts " + field.name + " with " + name,
				mutate: setValue(value, field.path...),
			})
		}

		tests = append(tests, manifestCase{
			name:   "accepts " + field.name + " of " + strconv.Itoa(field.max-1) + " spaces and one more character",
			mutate: setValue(strings.Repeat(" ", field.max-1)+"a", field.path...),
		})
	}

	for name, value := range map[string]string{
		"a bare host":                "https://example.com",
		"a host with a port":         "https://example.com:8443",
		"a path":                     "https://example.com/a/b",
		"a query":                    "https://example.com?a=b",
		"a fragment":                 "https://example.com#top",
		"a path, query and fragment": "https://example.com/a/b?c=d&e=%20f#g",
		"a punycode host":            "https://xn--bcher-kva.example/",
		"percent encoded text":       "https://example.com/caf%C3%A9",
		"userinfo":                   "https://user@example.com/",
		"an IPv6 host":               "https://[::1]:8443/",
		"every printable ASCII mark": "https://example.com/!\"$%&'()*+,-./:;<=>@[\\]^_`{|}~",
	} {
		for _, field := range manifestTextFields {
			if field.prefix == "" {
				continue
			}

			tests = append(tests, manifestCase{
				name:   "accepts " + field.name + " with " + name,
				mutate: setValue(value, field.path...),
			})
		}
	}

	for name, value := range map[string]string{
		"a relative path": "./plugin.schema.json",
		"a parent path":   "../schema/plugin.v1.schema.json",
		"a file name":     "plugin.schema.json",
		"an http URL":     "http://example.com/plugin.schema.json",
	} {
		tests = append(tests, manifestCase{
			name:   "accepts a schema reference that is " + name,
			mutate: setValue(value, "$schema"),
		})
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := ParseManifest(mutateManifest(t, test.mutate))
			assert.NoError(t, err)
		})
	}
}

func TestParseManifest_Invalid(t *testing.T) {
	flag := func(key string) []any { return []any{"commands", 0, "flags", 0, key} }
	host := func(key string) []any { return []any{"commands", 0, "permissions", "hosts", 0, key} }
	file := func(key string) []any { return []any{"commands", 0, "permissions", "files", 0, key} }
	env := func(key string) []any { return []any{"commands", 0, "permissions", "env", 0, key} }
	scope := func(key string) []any { return []any{"commands", 0, "permissions", "scopes", 0, key} }
	engines := func(constraint string) func(manifest map[string]any) {
		return setValue(map[string]any{"auth0-cli": constraint}, "engines")
	}

	tests := []manifestCase{
		// Top level.
		{name: "rejects an unknown top-level field", mutate: setValue(true, "extra"), wantErrs: []string{"extra: unknown field"}},
		{name: "rejects a missing id", mutate: removeValue("id"), wantErrs: []string{"id: required field is missing"}},
		{name: "rejects an id without a registry", mutate: setValue("checkmate", "id"), wantErrs: []string{"id:"}},
		{name: "rejects an id with uppercase letters", mutate: setValue("Auth0/CheckMate", "id"), wantErrs: []string{"id:"}},
		{name: "rejects an id with more than one slash", mutate: setValue("auth0/check/mate", "id"), wantErrs: []string{"id:"}},
		{name: "rejects an id that is a device name on Windows", mutate: setValue("auth0/con", "id"), wantErrs: []string{"id:", "device name on Windows"}},
		{name: "rejects an id with a registry that is a device name on Windows", mutate: setValue("com1/checkmate", "id"), wantErrs: []string{"id:", "device name on Windows"}},
		{name: "rejects a missing version", mutate: removeValue("version"), wantErrs: []string{"version: required field is missing"}},
		{name: "rejects a version with a leading v", mutate: setValue("v1.0.0", "version"), wantErrs: []string{"version:"}},
		{name: "rejects a version that is not full semver", mutate: setValue("1.0", "version"), wantErrs: []string{"version:"}},
		{name: "rejects a version with leading zeros", mutate: setValue("01.0.0", "version"), wantErrs: []string{"version:"}},
		{name: "rejects build metadata", mutate: setValue("1.0.0+build.5", "version"), wantErrs: []string{"version:"}},
		{name: "rejects a prerelease with build metadata", mutate: setValue("1.0.0-rc.1+build.5", "version"), wantErrs: []string{"version:"}},
		{name: "rejects an uppercase prerelease", mutate: setValue("1.0.0-RC.1", "version"), wantErrs: []string{"version:"}},
		{name: "rejects an empty prerelease", mutate: setValue("1.0.0-", "version"), wantErrs: []string{"version:"}},
		{name: "rejects an empty prerelease identifier", mutate: setValue("1.0.0-a..b", "version"), wantErrs: []string{"version:"}},
		{name: "rejects a numeric prerelease identifier with a leading zero", mutate: setValue("1.0.0-01", "version"), wantErrs: []string{"version:"}},
		{name: "rejects a core number of 20 digits", mutate: setValue("1.0.18446744073709551616", "version"), wantErrs: []string{"version:"}},
		{name: "rejects a core number that overflows 64 bits", mutate: setValue("99999999999999999999.0.0", "version"), wantErrs: []string{"version:"}},
		{name: "rejects a version of 65 characters", mutate: setValue("1.0.0-"+strings.Repeat("a", 59), "version"), wantErrs: []string{"version:"}},
		{name: "rejects a missing apiVersion", mutate: removeValue("apiVersion"), wantErrs: []string{"apiVersion: required field is missing"}},
		{name: "rejects an unsupported apiVersion", mutate: setValue(2, "apiVersion"), wantErrs: []string{"apiVersion:"}},
		{name: "rejects an apiVersion that is a string", mutate: setValue("1", "apiVersion"), wantErrs: []string{"apiVersion:"}},
		{name: "rejects a $schema that is not a string", mutate: setValue(1, "$schema"), wantErrs: []string{"$schema:"}},
		{name: "rejects a homepage that is not https", mutate: setValue("http://example.com", "homepage"), wantErrs: []string{"homepage:"}},
		{name: "rejects a homepage that is not a URL", mutate: setValue("example", "homepage"), wantErrs: []string{"homepage:"}},

		// Description.
		{name: "rejects a missing description", mutate: removeValue("description"), wantErrs: []string{"description: required field is missing"}},
		{name: "rejects an empty description", mutate: setValue("", "description"), wantErrs: []string{"description:"}},
		{
			name:     "rejects a description longer than 120 characters",
			mutate:   setValue(strings.Repeat("a", 121), "description"),
			wantErrs: []string{"description:"},
		},
		{
			name:     "rejects a description with a newline",
			mutate:   setValue("First line\nSecond line", "description"),
			wantErrs: []string{"description:"},
		},

		// Owner.
		{name: "rejects a missing owner", mutate: removeValue("owner"), wantErrs: []string{"owner: required field is missing"}},
		{name: "rejects an empty owner team", mutate: setValue("", "owner", "team"), wantErrs: []string{"owner.team:"}},
		{name: "rejects a missing owner team", mutate: removeValue("owner", "team"), wantErrs: []string{"owner.team: required field is missing"}},
		{name: "rejects a missing owner bugs URL", mutate: removeValue("owner", "bugs"), wantErrs: []string{"owner.bugs: required field is missing"}},
		{
			name:     "rejects an owner bugs URL that is not https",
			mutate:   setValue("http://example.com/issues", "owner", "bugs"),
			wantErrs: []string{"owner.bugs:"},
		},
		{name: "rejects an owner bugs value that is not a URL", mutate: setValue("not a url", "owner", "bugs"), wantErrs: []string{"owner.bugs:"}},
		{name: "rejects an unknown owner field", mutate: setValue("a@example.com", "owner", "email"), wantErrs: []string{"owner.email: unknown field"}},

		// Engines.
		{name: "rejects empty engines", mutate: setValue(map[string]any{}, "engines"), wantErrs: []string{"engines.auth0-cli: required field is missing"}},
		{name: "rejects an empty engine constraint", mutate: engines(""), wantErrs: []string{"engines.auth0-cli:"}},
		{name: "rejects an engine constraint without a comparator", mutate: engines("1.39.0"), wantErrs: []string{"engines.auth0-cli:"}},
		{name: "rejects an engine constraint without a patch version", mutate: engines(">=1.39"), wantErrs: []string{"engines.auth0-cli:"}},
		{name: "rejects a caret engine constraint", mutate: engines("^1.39.0"), wantErrs: []string{"engines.auth0-cli:"}},
		{name: "rejects an engine constraint with an or operator", mutate: engines(">=1.39.0 || <1.0.0"), wantErrs: []string{"engines.auth0-cli:"}},
		{name: "rejects an engine constraint with a v prefix", mutate: engines(">=v1.39.0"), wantErrs: []string{"engines.auth0-cli:"}},
		{name: "rejects an engine constraint with an empty prerelease", mutate: engines(">=1.41.0-"), wantErrs: []string{"engines.auth0-cli:"}},
		{name: "rejects an engine constraint with an empty prerelease identifier", mutate: engines(">=1.41.0-beta..1"), wantErrs: []string{"engines.auth0-cli:"}},
		{name: "rejects an engine constraint with a leading zero prerelease identifier", mutate: engines(">=1.41.0-01"), wantErrs: []string{"engines.auth0-cli:"}},
		{name: "rejects an engine constraint with build metadata", mutate: engines(">=1.41.0+build"), wantErrs: []string{"engines.auth0-cli:"}},
		{name: "rejects an engine constraint with a prerelease and build metadata", mutate: engines(">=1.41.0-beta.3+build"), wantErrs: []string{"engines.auth0-cli:"}},
		{name: "rejects an engine constraint with a prerelease and no patch version", mutate: engines(">=1.41-beta"), wantErrs: []string{"engines.auth0-cli:"}},
		{name: "rejects a prerelease engine constraint without a comparator", mutate: engines("1.41.0-beta.3"), wantErrs: []string{"engines.auth0-cli:"}},
		{name: "rejects prerelease engine comparators separated by two spaces", mutate: engines(">=1.41.0-beta.3  <2.0.0"), wantErrs: []string{"engines.auth0-cli:"}},
		{name: "rejects an engine constraint with a trailing space", mutate: engines(">=1.39.0 "), wantErrs: []string{"engines.auth0-cli:"}},
		{name: "rejects an unknown engine", mutate: setValue(">=20", "engines", "node"), wantErrs: []string{"engines.node: unknown field"}},

		// Platforms.
		{name: "rejects a missing platforms list", mutate: removeValue("platforms"), wantErrs: []string{"platforms: required field is missing"}},
		{name: "rejects an empty platforms list", mutate: setValue([]any{}, "platforms"), wantErrs: []string{"platforms:"}},
		{name: "rejects an unknown platform", mutate: setValue([]any{"linux-x64", "freebsd-x64"}, "platforms"), wantErrs: []string{"platforms[1]:"}},
		{name: "rejects duplicate platforms", mutate: setValue([]any{"linux-x64", "linux-x64"}, "platforms"), wantErrs: []string{"platforms:"}},

		// Commands.
		{name: "rejects a missing commands list", mutate: removeValue("commands"), wantErrs: []string{"commands: required field is missing"}},
		{name: "rejects an empty commands list", mutate: setValue([]any{}, "commands"), wantErrs: []string{"commands:"}},
		{name: "rejects a command name with uppercase letters", mutate: setCommand("CheckMate", "name"), wantErrs: []string{"commands[0].name:"}},
		{name: "rejects a command name that starts with a digit", mutate: setCommand("1check", "name"), wantErrs: []string{"commands[0].name:"}},
		{name: "rejects a command name with four words", mutate: setCommand("scan secrets deep now", "name"), wantErrs: []string{"commands[0].name:"}},
		{name: "rejects a command name with a leading space", mutate: setCommand(" scan", "name"), wantErrs: []string{"commands[0].name:"}},
		{name: "rejects a command name with a trailing space", mutate: setCommand("scan ", "name"), wantErrs: []string{"commands[0].name:"}},
		{name: "rejects a command name with two spaces between words", mutate: setCommand("scan  secrets", "name"), wantErrs: []string{"commands[0].name:"}},
		{name: "rejects a command name with a tab between words", mutate: setCommand("scan\tsecrets", "name"), wantErrs: []string{"commands[0].name:"}},
		{name: "rejects a command name with a newline after the last word", mutate: setCommand("scan\n", "name"), wantErrs: []string{"commands[0].name:"}},
		{name: "rejects an uppercase letter in a later command name word", mutate: setCommand("scan Secrets", "name"), wantErrs: []string{"commands[0].name:"}},
		{name: "rejects a later command name word that starts with a digit", mutate: setCommand("scan 2fa", "name"), wantErrs: []string{"commands[0].name:"}},
		{name: "rejects a later command name word that starts with a hyphen", mutate: setCommand("scan -secrets", "name"), wantErrs: []string{"commands[0].name:"}},
		{name: "rejects an empty command name", mutate: setCommand("", "name"), wantErrs: []string{"commands[0].name:"}},
		{name: "rejects a command name with an underscore", mutate: setCommand("scan_secrets", "name"), wantErrs: []string{"commands[0].name:"}},
		{name: "rejects a command name with an underscore in a later word", mutate: setCommand("scan sec_rets", "name"), wantErrs: []string{"commands[0].name:"}},
		{name: "rejects an empty command description", mutate: setCommand("", "description"), wantErrs: []string{"commands[0].description:"}},
		{
			name:     "rejects a missing command description",
			mutate:   removeCommand("description"),
			wantErrs: []string{"commands[0].description: required field is missing"},
		},
		{name: "rejects an interactive value that is not a boolean", mutate: setCommand("yes", "interactive"), wantErrs: []string{"commands[0].interactive:"}},
		{name: "rejects an unknown command field", mutate: setCommand(true, "hidden"), wantErrs: []string{"commands[0].hidden: unknown field"}},
		{
			name: "rejects two commands with the same name",
			mutate: setValue([]any{
				map[string]any{"name": "audit", "description": "First"},
				map[string]any{"name": "audit", "description": "Second"},
			}, "commands"),
			wantErrs: []string{`commands[1].name: duplicate command name "audit", already used by commands[0]`},
		},
		{
			name: "rejects two commands with the same multi word name",
			mutate: setValue([]any{
				map[string]any{"name": "scan", "description": "Scan"},
				map[string]any{"name": "scan secrets", "description": "First"},
				map[string]any{"name": "scan secrets", "description": "Second"},
			}, "commands"),
			wantErrs: []string{`commands[2].name: duplicate command name "scan secrets", already used by commands[1]`},
		},

		// Flags.
		{name: "rejects a flag with an unknown type", mutate: setValue("duration", flag("type")...), wantErrs: []string{"commands[0].flags[0].type:"}},
		{name: "rejects a flag name with uppercase letters", mutate: setValue("Validators", flag("name")...), wantErrs: []string{"commands[0].flags[0].name:"}},
		{name: "rejects a flag name with a leading dash", mutate: setValue("--validators", flag("name")...), wantErrs: []string{"commands[0].flags[0].name:"}},
		{name: "rejects an empty flag description", mutate: setValue("", flag("description")...), wantErrs: []string{"commands[0].flags[0].description:"}},
		{name: "rejects an unknown flag field", mutate: setValue("all", flag("choices")...), wantErrs: []string{"commands[0].flags[0].choices: unknown field"}},
		{
			name: "rejects two flags with the same name on one command",
			mutate: setCommand([]any{
				map[string]any{"name": "format", "type": "string", "description": "First"},
				map[string]any{"name": "format", "type": "string", "description": "Second"},
			}, "flags"),
			wantErrs: []string{`commands[0].flags[1].name: duplicate flag name "format", already used by commands[0].flags[0]`},
		},
		{name: "rejects a shorthand with more than one letter", mutate: setValue("ab", flag("shorthand")...), wantErrs: []string{"commands[0].flags[0].shorthand:"}},
		{name: "rejects a shorthand that is a digit", mutate: setValue("1", flag("shorthand")...), wantErrs: []string{"commands[0].flags[0].shorthand:"}},
		{name: "rejects an empty shorthand", mutate: setValue("", flag("shorthand")...), wantErrs: []string{"commands[0].flags[0].shorthand:"}},
		{name: "rejects a shorthand with a leading dash", mutate: setValue("-v", flag("shorthand")...), wantErrs: []string{"commands[0].flags[0].shorthand:"}},
		{
			name: "rejects two flags with the same shorthand on one command",
			mutate: setCommand([]any{
				map[string]any{"name": "format", "shorthand": "f", "type": "string", "description": "First"},
				map[string]any{"name": "filter", "shorthand": "f", "type": "string", "description": "Second"},
			}, "flags"),
			wantErrs: []string{`commands[0].flags[1].shorthand: duplicate shorthand "f", already used by commands[0].flags[0]`},
		},
		{
			name:     "rejects a shorthand that collides with a CLI-owned shorthand",
			mutate:   setValue("h", flag("shorthand")...),
			wantErrs: []string{`commands[0].flags[0].shorthand: shorthand "h" collides with a shorthand owned by the CLI`},
		},

		// Timeout and output.
		{name: "rejects a timeout that is not a duration", mutate: setCommand("soon", "timeout"), wantErrs: []string{"commands[0].timeout:"}},
		{name: "rejects a zero timeout", mutate: setCommand("0s", "timeout"), wantErrs: []string{"commands[0].timeout:", "greater than zero"}},
		{name: "rejects a bare zero timeout", mutate: setCommand("0", "timeout"), wantErrs: []string{"commands[0].timeout:"}},
		{name: "rejects a negative timeout", mutate: setCommand("-5s", "timeout"), wantErrs: []string{"commands[0].timeout:"}},
		{name: "rejects a timeout that overflows a duration", mutate: setCommand("99999999999h", "timeout"), wantErrs: []string{"commands[0].timeout:"}},
		{name: "rejects a timeout that is a number", mutate: setCommand(30, "timeout"), wantErrs: []string{"commands[0].timeout:"}},
		{name: "rejects None in another letter case", mutate: setCommand("None", "timeout"), wantErrs: []string{"commands[0].timeout:"}},
		{name: "rejects an empty timeout", mutate: setCommand("", "timeout"), wantErrs: []string{"commands[0].timeout:"}},
		{name: "rejects none with white space", mutate: setCommand(" none", "timeout"), wantErrs: []string{"commands[0].timeout:"}},

		// Grace period.
		{name: "rejects a grace period that is not a duration", mutate: setCommand("soon", "gracePeriod"), wantErrs: []string{"commands[0].gracePeriod:"}},
		{name: "rejects none as a grace period", mutate: setCommand("none", "gracePeriod"), wantErrs: []string{"commands[0].gracePeriod:"}},
		{name: "rejects a grace period over a minute", mutate: setCommand("2m", "gracePeriod"), wantErrs: []string{"commands[0].gracePeriod:", "at most 1m0s"}},
		{name: "rejects a zero grace period", mutate: setCommand("0s", "gracePeriod"), wantErrs: []string{"commands[0].gracePeriod:", "greater than zero"}},
		{name: "rejects a grace period that is a number", mutate: setCommand(30, "gracePeriod"), wantErrs: []string{"commands[0].gracePeriod:"}},
		{name: "rejects an empty grace period", mutate: setCommand("", "gracePeriod"), wantErrs: []string{"commands[0].gracePeriod:"}},
		{
			name:     "rejects an output flag that is not a boolean",
			mutate:   setCommand(map[string]any{"json": "yes"}, "output"),
			wantErrs: []string{"commands[0].output.json:"},
		},
		{
			name:     "rejects a csv output flag that is not a boolean",
			mutate:   setCommand(map[string]any{"csv": "yes"}, "output"),
			wantErrs: []string{"commands[0].output.csv:"},
		},
		{
			name:     "rejects an unknown output field",
			mutate:   setCommand(map[string]any{"xml": true}, "output"),
			wantErrs: []string{"commands[0].output.xml: unknown field"},
		},

		// Permissions.
		{
			name:     "rejects an unknown permissions field",
			mutate:   setCommand(true, "permissions", "network"),
			wantErrs: []string{"commands[0].permissions.network: unknown field"},
		},
		{
			name:     "rejects a scope that is a plain string",
			mutate:   setCommand([]any{"read:clients"}, "permissions", "scopes"),
			wantErrs: []string{"commands[0].permissions.scopes[0]:"},
		},
		{
			name:     "rejects a scope name without a colon",
			mutate:   setValue("clients", scope("name")...),
			wantErrs: []string{"commands[0].permissions.scopes[0].name:"},
		},
		{
			name:     "rejects a scope name with uppercase letters",
			mutate:   setValue("Read:clients", scope("name")...),
			wantErrs: []string{"commands[0].permissions.scopes[0].name:"},
		},
		{
			name:     "rejects a scope name that starts with an underscore",
			mutate:   setValue("_bulk:users", scope("name")...),
			wantErrs: []string{"commands[0].permissions.scopes[0].name:"},
		},
		{
			name:     "rejects a scope name with a hyphen before the colon",
			mutate:   setValue("bulk-import:users", scope("name")...),
			wantErrs: []string{"commands[0].permissions.scopes[0].name:"},
		},
		{
			name:     "rejects a scope without a name",
			mutate:   removeValue(scope("name")...),
			wantErrs: []string{"commands[0].permissions.scopes[0].name: required field is missing"},
		},
		{
			name:     "rejects a scope without a reason",
			mutate:   removeValue(scope("reason")...),
			wantErrs: []string{"commands[0].permissions.scopes[0].reason: required field is missing"},
		},
		{
			name:     "rejects a scope reason that is the optional mark",
			mutate:   setValue("(used if available)", scope("reason")...),
			wantErrs: []string{"commands[0].permissions.scopes[0].reason:"},
		},
		{
			name:     "rejects a scope reason that is the optional mark in capitals with extra spaces",
			mutate:   setValue("(USED  if available )", scope("reason")...),
			wantErrs: []string{"commands[0].permissions.scopes[0].reason:"},
		},
		{
			name:     "rejects a scope reason with the optional mark in the middle",
			mutate:   setValue("x (used if available) y", scope("reason")...),
			wantErrs: []string{"commands[0].permissions.scopes[0].reason:"},
		},
		{
			name:     "rejects a scope reason with the optional mark and spaces inside the parentheses",
			mutate:   setValue("Reads clients ( Used If Available )", scope("reason")...),
			wantErrs: []string{"commands[0].permissions.scopes[0].reason:"},
		},
		{
			name:     "rejects a scope reason with the optional mark and a no-break space",
			mutate:   setValue("Reads clients (used\u00a0if available)", scope("reason")...),
			wantErrs: []string{"commands[0].permissions.scopes[0].reason:"},
		},
		{
			name:     "rejects a scope with an optional value that is not a boolean",
			mutate:   setValue("yes", scope("optional")...),
			wantErrs: []string{"commands[0].permissions.scopes[0].optional:"},
		},
		{
			name:     "rejects an unknown scope field",
			mutate:   setValue(true, scope("required")...),
			wantErrs: []string{"commands[0].permissions.scopes[0].required: unknown field"},
		},
		{
			name: "rejects the same scope name twice in one command",
			mutate: setCommand([]any{
				map[string]any{"name": "read:clients", "reason": "First reason"},
				map[string]any{"name": "read:clients", "reason": "Second reason", "optional": true},
			}, "permissions", "scopes"),
			wantErrs: []string{`commands[0].permissions.scopes[1].name: duplicate scope name "read:clients", already used by commands[0].permissions.scopes[0]`},
		},
		{name: "rejects the secret path client_secret", mutate: setCommand([]any{secretEntry("client_secret")}, "permissions", "secrets"), wantErrs: []string{"commands[0].permissions.secrets[0].path:"}},
		{name: "rejects the secret path $", mutate: setCommand([]any{secretEntry("$")}, "permissions", "secrets"), wantErrs: []string{"commands[0].permissions.secrets[0].path:"}},
		{name: "rejects the secret path $.", mutate: setCommand([]any{secretEntry("$.")}, "permissions", "secrets"), wantErrs: []string{"commands[0].permissions.secrets[0].path:"}},
		{name: "rejects a secret path with a name that is not ASCII", mutate: setCommand([]any{secretEntry("$.client_ſecret")}, "permissions", "secrets"), wantErrs: []string{"commands[0].permissions.secrets[0].path:"}},
		{name: "rejects a secret path with a space in a name", mutate: setCommand([]any{secretEntry("$.client secret")}, "permissions", "secrets"), wantErrs: []string{"commands[0].permissions.secrets[0].path:"}},
		{name: "rejects a secret path that ends in an item", mutate: setCommand([]any{secretEntry("$.a[*]")}, "permissions", "secrets"), wantErrs: []string{"commands[0].permissions.secrets[0].path:"}},
		{name: "rejects the secret path $[*]", mutate: setCommand([]any{secretEntry("$[*]")}, "permissions", "secrets"), wantErrs: []string{"commands[0].permissions.secrets[0].path:"}},
		{name: "rejects the secret path $..encryption_key", mutate: setCommand([]any{secretEntry("$..encryption_key")}, "permissions", "secrets"), wantErrs: []string{"commands[0].permissions.secrets[0].path:"}},
		{name: "rejects the secret path $.a.", mutate: setCommand([]any{secretEntry("$.a.")}, "permissions", "secrets"), wantErrs: []string{"commands[0].permissions.secrets[0].path:"}},
		{name: "rejects the secret path $.a[*]", mutate: setCommand([]any{secretEntry("$.a[*]")}, "permissions", "secrets"), wantErrs: []string{"commands[0].permissions.secrets[0].path:"}},
		{name: "rejects the secret path $. a", mutate: setCommand([]any{secretEntry("$. a")}, "permissions", "secrets"), wantErrs: []string{"commands[0].permissions.secrets[0].path:"}},
		{
			name:     "rejects a secret path longer than 300 characters",
			mutate:   setCommand([]any{secretEntry("$." + strings.Repeat("a", 299))}, "permissions", "secrets"),
			wantErrs: []string{"commands[0].permissions.secrets[0].path:"},
		},
		{
			name:     "rejects eleven secrets in one command",
			mutate:   setCommand(secretEntries(11), "permissions", "secrets"),
			wantErrs: []string{"commands[0].permissions.secrets:"},
		},
		{
			name:     "rejects a secret without a reason",
			mutate:   setCommand([]any{map[string]any{"path": "$.a"}}, "permissions", "secrets"),
			wantErrs: []string{"commands[0].permissions.secrets[0].reason: required field is missing"},
		},
		{
			name:     "rejects a secret without a path",
			mutate:   setCommand([]any{map[string]any{"reason": "Needed"}}, "permissions", "secrets"),
			wantErrs: []string{"commands[0].permissions.secrets[0].path: required field is missing"},
		},
		{
			name:     "rejects a secret reason of 201 characters",
			mutate:   setCommand([]any{map[string]any{"path": "$.a", "reason": strings.Repeat("a", 201)}}, "permissions", "secrets"),
			wantErrs: []string{"commands[0].permissions.secrets[0].reason:"},
		},
		{
			name:     "rejects a secret reason with a newline",
			mutate:   setCommand([]any{map[string]any{"path": "$.a", "reason": "First\nSecond"}}, "permissions", "secrets"),
			wantErrs: []string{"commands[0].permissions.secrets[0].reason:"},
		},
		{
			name:     "rejects an unknown key inside a secret",
			mutate:   setCommand([]any{map[string]any{"path": "$.a", "reason": "Needed", "optional": true}}, "permissions", "secrets"),
			wantErrs: []string{"commands[0].permissions.secrets[0].optional: unknown field"},
		},
		{
			name: "rejects the same secret path twice in one command",
			mutate: setCommand([]any{
				map[string]any{"path": "$.token", "reason": "First reason"},
				map[string]any{"path": "$.token", "reason": "Second reason"},
			}, "permissions", "secrets"),
			wantErrs: []string{`commands[0].permissions.secrets[1].path: duplicate secret path "$.token", already used by commands[0].permissions.secrets[0]`},
		},
		{
			name: "rejects secret paths that differ only in letter case",
			mutate: setCommand([]any{
				map[string]any{"path": "$.token", "reason": "First reason"},
				map[string]any{"path": "$.other", "reason": "Other reason"},
				map[string]any{"path": "$.Token", "reason": "Second reason"},
			}, "permissions", "secrets"),
			wantErrs: []string{`commands[0].permissions.secrets[2].path: duplicate secret path "$.Token", already used by commands[0].permissions.secrets[0]`},
		},
		{
			name: "rejects a host with an empty reason",
			mutate: setCommand([]any{
				map[string]any{"host": "api.github.com", "reason": "Check advisories"},
				map[string]any{"host": "example.com", "reason": ""},
			}, "permissions", "hosts"),
			wantErrs: []string{"commands[0].permissions.hosts[1].reason:"},
		},
		{
			name:     "rejects a host without a reason",
			mutate:   setCommand([]any{map[string]any{"host": "example.com"}}, "permissions", "hosts"),
			wantErrs: []string{"commands[0].permissions.hosts[0].reason: required field is missing"},
		},
		{name: "rejects an unknown host field", mutate: setValue(true, host("extra")...), wantErrs: []string{"commands[0].permissions.hosts[0].extra: unknown field"}},
		{name: "rejects a file access that is not read or write", mutate: setValue("execute", file("access")...), wantErrs: []string{"commands[0].permissions.files[0].access:"}},
		{name: "rejects an empty file path", mutate: setValue("", file("path")...), wantErrs: []string{"commands[0].permissions.files[0].path:"}},
		{name: "rejects an empty file reason", mutate: setValue("", file("reason")...), wantErrs: []string{"commands[0].permissions.files[0].reason:"}},
		{
			name:     "rejects an unknown nested field in a file permission",
			mutate:   setValue(true, file("recursive")...),
			wantErrs: []string{"commands[0].permissions.files[0].recursive: unknown field"},
		},
		{name: "rejects a lowercase env name", mutate: setValue("aws_profile", env("name")...), wantErrs: []string{"commands[0].permissions.env[0].name:"}},
		{name: "rejects an env name that starts with a digit", mutate: setValue("1PROFILE", env("name")...), wantErrs: []string{"commands[0].permissions.env[0].name:"}},
		{
			name:     "rejects an env permission without a reason",
			mutate:   removeValue(env("reason")...),
			wantErrs: []string{"commands[0].permissions.env[0].reason: required field is missing"},
		},
		{
			name:     "rejects an env name with the reserved plugin prefix",
			mutate:   setValue("AUTH0_PLUGIN_X", env("name")...),
			wantErrs: []string{"commands[0].permissions.env[0].name:", "AUTH0_PLUGIN_X", "reserved"},
		},
		{
			name:     "rejects an env name with the reserved CLI prefix",
			mutate:   setValue("AUTH0_CLI_ANALYTICS", env("name")...),
			wantErrs: []string{"commands[0].permissions.env[0].name:", "AUTH0_CLI_ANALYTICS", "reserved"},
		},

		// Several problems at once.
		{
			name: "reports every schema problem in one pass",
			mutate: combine(
				setValue("v1", "version"),
				setValue(true, "extra"),
				setCommand("Bad", "name"),
				setValue("", host("reason")...),
			),
			wantErrs: []string{"version:", "extra: unknown field", "commands[0].name:", "commands[0].permissions.hosts[0].reason:"},
		},
	}

	hostTests := map[string]string{
		"a scheme":                 "https://api.github.com",
		"a path":                   "api.github.com/v3",
		"a port":                   "api.github.com:443",
		"uppercase letters":        "API.github.com",
		"a bare wildcard":          "*",
		"a wildcard over a TLD":    "*.com",
		"a wildcard in the middle": "foo.*.com",
		"a double wildcard":        "**.x.com",
		"a wildcard without a dot": "*github.com",
		"a wildcard with a port":   "*.github.com:443",
	}
	for name, value := range hostTests {
		tests = append(tests, manifestCase{
			name:     "rejects a host with " + name,
			mutate:   setValue(value, host("host")...),
			wantErrs: []string{"commands[0].permissions.hosts[0].host:"},
		})
	}

	unsafeCharacters := []struct{ name, value string }{
		{name: "a tab", value: "\t"},
		{name: "a newline", value: "\n"},
		{name: "a carriage return", value: "\r"},
		{name: "a null character", value: "\x00"},
		{name: "a delete character", value: "\u007f"},
		{name: "a next line character", value: "\u0085"},
		{name: "a line separator", value: "\u2028"},
		{name: "a paragraph separator", value: "\u2029"},
		{name: "a bidirectional override", value: "\u202e"},
		{name: "a zero width space", value: "\u200b"},
		{name: "a byte order mark", value: "\ufeff"},
		{name: "an escape character", value: "\x1b"},
		{name: "a C1 control", value: "\u0080"},
		{name: "an 8-bit CSI escape", value: "\u009b"},
		{name: "the last C1 control", value: "\u009f"},
		{name: "a hangul filler", value: "\u3164"},
		{name: "a hangul choseong filler", value: "\u115f"},
		{name: "a hangul jungseong filler", value: "\u1160"},
		{name: "a halfwidth hangul filler", value: "\uffa0"},
		{name: "a khmer inherent vowel", value: "\u17b4"},
		{name: "a braille pattern blank", value: "\u2800"},
		{name: "the first variation selector", value: "\ufe00"},
		{name: "the last variation selector that is rejected", value: "\ufe0d"},
		{name: "the first variation selector of the supplement", value: "\U000e0100"},
		{name: "the last variation selector of the supplement", value: "\U000e01ef"},
	}
	for _, field := range manifestTextFields {
		for _, character := range unsafeCharacters {
			tests = append(tests, manifestCase{
				name:     "rejects " + field.name + " with " + character.name,
				mutate:   setValue(field.prefix+"a"+character.value+"b", field.path...),
				wantErrs: []string{field.want},
			})
		}

		tests = append(tests,
			manifestCase{
				name:     "rejects " + field.name + " that is empty",
				mutate:   setValue("", field.path...),
				wantErrs: []string{field.want},
			},
			manifestCase{
				name:     "rejects " + field.name + " longer than " + strconv.Itoa(field.max) + " characters",
				mutate:   setValue(valueOfLength(field, field.max+1), field.path...),
				wantErrs: []string{field.want},
			},
		)
	}

	// Text made of separators or invisible characters only looks empty on a
	// terminal, so it is rejected.
	// A field that holds a URL fails on its https prefix instead.
	separators := []struct{ name, value string }{
		{name: "spaces", value: "   "},
		{name: "a single space", value: " "},
		{name: "a no-break space", value: "\u00a0"},
		{name: "an ideographic space", value: "\u3000"},
		{name: "an en quad", value: "\u2000"},
		{name: "an ogham space mark", value: "\u1680"},
		{name: "a narrow no-break space", value: "\u202f"},
		{name: "mixed separators", value: " \u00a0\u3000 "},
		{name: "a hangul filler", value: "\u3164"},
		{name: "hangul fillers and spaces", value: " \u3164\u115f\u1160 "},
		{name: "a braille pattern blank", value: "\u2800"},
		{name: "the emoji variation selector", value: "\ufe0f"},
		{name: "the text variation selector", value: "\ufe0e"},
		{name: "emoji variation selectors and spaces", value: " \ufe0f\ufe0e\ufe0f "},
		{name: "a variation selector of the supplement", value: "\U000e0100"},
	}
	for _, field := range manifestTextFields {
		if field.prefix != "" {
			continue
		}

		for _, separator := range separators {
			tests = append(tests, manifestCase{
				name:     "rejects " + field.name + " made only of " + separator.name,
				mutate:   setValue(separator.value, field.path...),
				wantErrs: []string{field.want},
			})
		}

		tests = append(tests, manifestCase{
			name:     "rejects " + field.name + " of " + strconv.Itoa(field.max) + " spaces and one more character",
			mutate:   setValue(strings.Repeat(" ", field.max)+"a", field.path...),
			wantErrs: []string{field.want},
		})
	}

	// A URL is printable ASCII only, starts with https:// and has a host.
	unsafeURLs := map[string]string{
		"an escape sequence":                       "https://example.com/\x1b[31mred",
		"an escape sequence in the host":           "https://exa\x1b[31mmple.com/",
		"an OSC 8 hyperlink sequence":              "https://example.com/\x1b]8;;https://evil.example\x07click\x1b]8;;\x07",
		"a non-ASCII host":                         "https://b\u00fccher.example/",
		"a non-ASCII host in Cyrillic":             "https://\u0430pple.example/",
		"a non-ASCII character in the path":        "https://example.com/caf\u00e9",
		"a bidirectional override":                 "https://example.com/\u202egpj.exe",
		"a zero width space":                       "https://example.com/a\u200bb",
		"a byte order mark":                        "https://example.com/a\ufeffb",
		"a next line character":                    "https://example.com/a\u0085b",
		"a line separator":                         "https://example.com/a\u2028b",
		"a space":                                  "https://example.com/a b",
		"a trailing space":                         "https://example.com/ ",
		"a tab":                                    "https://example.com/a\tb",
		"a trailing newline":                       "https://example.com/\n",
		"a delete character":                       "https://example.com/a\x7fb",
		"no host":                                  "https://",
		"a slash where the host should be":         "https:///path",
		"a question mark where the host should be": "https://?q=1",
		"a hash where the host should be":          "https://#top",
		"an uppercase scheme":                      "HTTPS://example.com/",
		"the http scheme":                          "http://example.com/",
	}
	for name, value := range unsafeURLs {
		for _, field := range manifestTextFields {
			if field.prefix == "" {
				continue
			}

			tests = append(tests, manifestCase{
				name:     "rejects " + field.name + " with " + name,
				mutate:   setValue(value, field.path...),
				wantErrs: []string{field.want},
			})
		}
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manifest, err := ParseManifest(mutateManifest(t, test.mutate))
			assert.Nil(t, manifest)
			requireValidationError(t, err, test.wantErrs...)
		})
	}
}

func TestParseManifest_ReservedFlagNames(t *testing.T) {
	for _, name := range reservedFlagNames {
		t.Run("rejects the CLI-owned flag "+name, func(t *testing.T) {
			_, err := ParseManifest(mutateManifest(t, setCommand(name, "flags", 0, "name")))

			requireValidationError(t, err, "commands[0].flags[0].name:", "collides with a flag owned by the CLI")
		})
	}
}

func TestParseManifest_ReservedEnvNames(t *testing.T) {
	names := []string{
		"AUTH0_CLIENT_SECRET", "AUTH0_API_TOKEN", "AUTH0_CLIENT_ID", "AUTH0_DOMAIN",
		"AUTH0_CLI_X", "AUTH0_PLUGIN_X", "AUTH0_ANYTHING", "auth0_client_secret", "Auth0_Domain",
	}

	for _, name := range names {
		t.Run("rejects "+name, func(t *testing.T) {
			_, err := ParseManifest(mutateManifest(t, setValue(name, "commands", 0, "permissions", "env", 0, "name")))

			requireValidationError(t, err, "commands[0].permissions.env[0].name:", name)
		})

		// The schema only accepts upper case names, so the check of the reserved
		// prefixes on a manifest that skipped the schema is tried on its own.
		t.Run("the check alone rejects "+name, func(t *testing.T) {
			manifest := parseMutated(t, func(map[string]any) {})
			manifest.Commands[0].Permissions.Env[0].Name = name

			problems := manifest.semanticErrors()

			require.Len(t, problems, 1)
			assert.Contains(t, problems[0], "commands[0].permissions.env[0].name:")
			assert.Contains(t, problems[0], "reserved by the CLI")
		})
	}

	t.Run("accepts a name that only looks like it", func(t *testing.T) {
		manifest := parseMutated(t, setValue("AUTH0X_NAME", "commands", 0, "permissions", "env", 0, "name"))

		assert.Equal(t, "AUTH0X_NAME", manifest.Commands[0].Permissions.Env[0].Name)
	})
}

func TestParseManifest_MalformedJSON(t *testing.T) {
	tests := []struct {
		name string
		data string
	}{
		{name: "rejects an empty document", data: ""},
		{name: "rejects truncated JSON", data: `{"id": "auth0/checkmate"`},
		{name: "rejects trailing data after the manifest", data: `{} {}`},
		{name: "rejects a JSON document that is not an object", data: `[]`},
	}

	parsers := map[string]func([]byte) (*Manifest, error){
		"ParseManifest":          ParseManifest,
		"ParseInstalledManifest": ParseInstalledManifest,
	}

	for parserName, parse := range parsers {
		for _, test := range tests {
			t.Run(parserName+" "+test.name, func(t *testing.T) {
				manifest, err := parse([]byte(test.data))
				assert.Nil(t, manifest)
				requireValidationError(t, err)
			})
		}
	}
}

func TestParseManifest_DecodeFailure(t *testing.T) {
	t.Run("rejects an apiVersion that is an integer in JSON Schema but not in Go", func(t *testing.T) {
		data := strings.Replace(string(readValidManifest(t)), `"apiVersion": 1,`, `"apiVersion": 1.0,`, 1)

		_, err := ParseManifest([]byte(data))
		requireValidationError(t, err, "manifest could not be decoded")
	})
}

func TestValidationError(t *testing.T) {
	t.Run("joins errors one per line", func(t *testing.T) {
		err := &ValidationError{Errors: []string{"a: bad", "b: worse"}}
		assert.Equal(t, "a: bad\nb: worse", err.Error())
	})
}

func TestCheckTimeout(t *testing.T) {
	for _, valid := range []string{"30s", "10m", "1h30m", "1ms"} {
		assert.NoError(t, CheckTimeout(valid), valid)
	}

	for _, invalid := range []string{"soon", "0s", "-5s", "10", "1d", "none"} {
		err := CheckTimeout(invalid)

		require.Error(t, err, invalid)
		assert.Equal(t, `"`+invalid+`" must be a Go duration greater than zero, for example "30s" or "10m"`, err.Error())
	}
}

func TestCheckGracePeriod(t *testing.T) {
	for _, valid := range []string{"1s", "5s", "30s", "1m", "59.5s"} {
		assert.NoError(t, CheckGracePeriod(valid), valid)
	}

	for _, invalid := range []string{"", "0s", "-1s", "61s", "1m1s", "none", "soon", "2m"} {
		err := CheckGracePeriod(invalid)

		require.Error(t, err, invalid)
		assert.Equal(t, `"`+invalid+`" must be a Go duration greater than zero and at most 1m0s, for example "30s"`, err.Error())
	}
}

func TestParseManifest_GracePeriod(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(manifest map[string]any)
		want   string
		grace  time.Duration
	}{
		{name: "a grace period is read", mutate: setCommand("30s", "gracePeriod"), want: "30s", grace: 30 * time.Second},
		{name: "the longest grace period is read", mutate: setCommand("1m", "gracePeriod"), want: "1m", grace: time.Minute},
		{name: "a missing grace period gives the default", mutate: removeCommand("gracePeriod"), want: "", grace: DefaultGracePeriod},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			command := parseMutated(t, test.mutate).Commands[0]

			assert.Equal(t, test.want, command.GracePeriod)
			assert.Equal(t, test.grace, command.Grace())
		})
	}

	t.Run("it is not part of the consent hash", func(t *testing.T) {
		without := parseMutated(t, removeCommand("gracePeriod"))
		with := parseMutated(t, setCommand("45s", "gracePeriod"))

		assert.Equal(t, without.PermissionsHash(), with.PermissionsHash())
	})

	t.Run("a value that cannot be read gives the default", func(t *testing.T) {
		assert.Equal(t, DefaultGracePeriod, Command{GracePeriod: "soon"}.Grace())
		assert.Equal(t, DefaultGracePeriod, Command{GracePeriod: "-3s"}.Grace())
	})
}

func TestCheckCommandTimeout(t *testing.T) {
	for _, valid := range []string{"30s", "1h30m", "none"} {
		assert.NoError(t, CheckCommandTimeout(valid), valid)
	}

	for _, invalid := range []string{"", "None", "NONE", "0", "0s", "-1s", "soon", " none"} {
		err := CheckCommandTimeout(invalid)

		require.Error(t, err, invalid)
		assert.Contains(t, err.Error(), `"none" or a Go duration greater than zero`)
	}
}

func TestItemPath(t *testing.T) {
	assert.Equal(t, "commands[2]", itemPath("", "commands", 2))
	assert.Equal(t, "commands[0].flags[1]", itemPath("commands[0]", "flags", 1))
}

func TestNameOf(t *testing.T) {
	tests := []struct {
		name string
		id   string
		want string
	}{
		{name: "returns the part after the slash", id: "auth0/checkmate", want: "checkmate"},
		{name: "returns a hyphenated name", id: "acme/log-viewer", want: "log-viewer"},
		{name: "returns the whole id when there is no slash", id: "checkmate", want: "checkmate"},
		{name: "returns the part after the first slash only", id: "acme/a/b", want: "a/b"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, NameOf(test.id))
			assert.Equal(t, test.want, (&Manifest{ID: test.id}).Name())
		})
	}
}

func TestValidateID(t *testing.T) {
	tests := []struct {
		name  string
		id    string
		fails string
	}{
		{name: "accepts an id", id: "auth0/checkmate"},
		{name: "accepts digits and hyphens", id: "a-1/b-2"},
		{name: "accepts a name that only starts like a device name", id: "auth0/console"},
		{name: "accepts com10", id: "auth0/com10"},
		{name: "accepts com0", id: "auth0/com0"},
		{name: "accepts a registry that only ends like a device name", id: "nulled/checkmate"},
		{name: "accepts lpt without a digit", id: "auth0/lpt"},
		{name: "rejects an empty id", id: "", fails: "in the form registry/name"},
		{name: "rejects an id without a registry", id: "checkmate", fails: "in the form registry/name"},
		{name: "rejects uppercase", id: "auth0/Check", fails: "in the form registry/name"},
		{name: "rejects a parent directory", id: "auth0/..", fails: "in the form registry/name"},
		{name: "rejects an extra part", id: "auth0/a/b", fails: "in the form registry/name"},
		{name: "rejects a trailing dot", id: "auth0/checkmate.", fails: "in the form registry/name"},
		{name: "rejects a trailing space", id: "auth0/checkmate ", fails: "in the form registry/name"},
		{name: "rejects a newline at the end", id: "auth0/checkmate\n", fails: "in the form registry/name"},
		{name: "rejects con", id: "auth0/con", fails: "device name on Windows"},
		{name: "rejects prn", id: "auth0/prn", fails: "device name on Windows"},
		{name: "rejects aux", id: "auth0/aux", fails: "device name on Windows"},
		{name: "rejects nul", id: "auth0/nul", fails: "device name on Windows"},
		{name: "rejects com1", id: "auth0/com1", fails: "device name on Windows"},
		{name: "rejects com9", id: "auth0/com9", fails: "device name on Windows"},
		{name: "rejects lpt1", id: "auth0/lpt1", fails: "device name on Windows"},
		{name: "rejects lpt9", id: "auth0/lpt9", fails: "device name on Windows"},
		{name: "rejects a registry that is a device name", id: "nul/checkmate", fails: "device name on Windows"},
		{name: "rejects both parts being device names", id: "con/aux", fails: "device name on Windows"},
		{name: "rejects uppercase device name as a form problem", id: "auth0/CON", fails: "in the form registry/name"},
		{name: "rejects a device name with an extension as a form problem", id: "auth0/con.txt", fails: "in the form registry/name"},
		{name: "rejects a device name with a trailing space as a form problem", id: "auth0/con ", fails: "in the form registry/name"},
		{name: "rejects a device name with a trailing dot as a form problem", id: "auth0/con.", fails: "in the form registry/name"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateID(test.id)

			if test.fails == "" {
				require.NoError(t, err)

				return
			}

			require.Error(t, err)
			assert.Contains(t, err.Error(), "is not a plugin ID in the form registry/name")
			assert.Contains(t, err.Error(), test.fails)
		})
	}
}

func TestIsWindowsDeviceName(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{name: "con", want: true},
		{name: "CON", want: true},
		{name: "Prn", want: true},
		{name: "aux", want: true},
		{name: "NUL", want: true},
		{name: "com1", want: true},
		{name: "COM9", want: true},
		{name: "lpt1", want: true},
		{name: "Lpt9", want: true},
		{name: "con.txt", want: true},
		{name: "NUL.tar.gz", want: true},
		{name: "aux.", want: true},
		{name: "con ", want: true},
		{name: "con .txt", want: true},
		{name: "con. ", want: true},
		{name: "", want: false},
		{name: "console", want: false},
		{name: "connect.exe", want: false},
		{name: "com0", want: false},
		{name: "com10", want: false},
		{name: "lpt", want: false},
		{name: "lpt10.exe", want: false},
		{name: "nulled", want: false},
		{name: "xcon", want: false},
		{name: ".con", want: false},
		{name: "plugin.con", want: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, IsWindowsDeviceName(test.name))
		})
	}
}

func TestManifest_RootCommand(t *testing.T) {
	tests := []struct {
		name     string
		commands []string
		wantRoot string
	}{
		{name: "returns the command named like the plugin", commands: []string{"report", "checkmate"}, wantRoot: "checkmate"},
		{name: "returns nil when no command is named like the plugin", commands: []string{"report", "run"}},
		{name: "does not match on the registry part of the id", commands: []string{"auth0"}},
		{name: "returns the root command when nested commands exist", commands: []string{"checkmate scan", "checkmate", "scan secrets"}, wantRoot: "checkmate"},
		{name: "does not treat a nested command that starts with the plugin name as the root", commands: []string{"checkmate scan", "scan secrets"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manifest := &Manifest{ID: "auth0/checkmate"}
			for _, name := range test.commands {
				manifest.Commands = append(manifest.Commands, Command{Name: name})
			}

			root := manifest.RootCommand()
			if test.wantRoot == "" {
				assert.Nil(t, root)
				return
			}

			require.NotNil(t, root)
			assert.Equal(t, test.wantRoot, root.Name)
		})
	}
}

// flagOf returns a flag of the given type with the extra fields merged in.
func flagOf(flagType string, extra map[string]any) map[string]any {
	flag := map[string]any{"name": "mode", "type": flagType, "description": "A flag"}
	maps.Copy(flag, extra)

	return flag
}

func TestParseManifest_FlagMetadata_Valid(t *testing.T) {
	tests := []struct {
		name string
		flag map[string]any
	}{
		{name: "a string with a default and an enum that contains it", flag: flagOf("string", map[string]any{"default": "b", "enum": []any{"a", "b"}})},
		{name: "a string with only an enum", flag: flagOf("string", map[string]any{"enum": []any{"a", "b"}})},
		{name: "a string with only a default", flag: flagOf("string", map[string]any{"default": "anything goes"})},
		{name: "a required string", flag: flagOf("string", map[string]any{"required": true})},
		{name: "a required string with an enum", flag: flagOf("string", map[string]any{"required": true, "enum": []any{"a", "b"}})},
		{name: "required set to false next to a default", flag: flagOf("string", map[string]any{"required": false, "default": "a"})},
		{name: "a default of exactly 200 characters", flag: flagOf("string", map[string]any{"default": strings.Repeat("a", 200)})},
		{name: "an enum value of exactly 200 characters", flag: flagOf("string", map[string]any{"enum": []any{strings.Repeat("a", 200)}})},
		{name: "a bool default of true", flag: flagOf("bool", map[string]any{"default": "true"})},
		{name: "a bool default of false", flag: flagOf("bool", map[string]any{"default": "false"})},
		{name: "an int default", flag: flagOf("int", map[string]any{"default": "10"})},
		{name: "a negative int default", flag: flagOf("int", map[string]any{"default": "-5"})},
		{name: "the largest int64 default", flag: flagOf("int", map[string]any{"default": "9223372036854775807"})},
		{name: "an int with an enum that contains the default", flag: flagOf("int", map[string]any{"default": "2", "enum": []any{"1", "2", "3"}})},
		{name: "a required int", flag: flagOf("int", map[string]any{"required": true})},
		{name: "a float default", flag: flagOf("float", map[string]any{"default": "0.5"})},
		{name: "a float default in exponent form", flag: flagOf("float", map[string]any{"default": "1e3"})},
		{name: "an int default of zero", flag: flagOf("int", map[string]any{"default": "0"})},
		{name: "a negative int enum value", flag: flagOf("int", map[string]any{"default": "-3", "enum": []any{"-3", "0", "10"}})},
		{name: "a float default of zero", flag: flagOf("float", map[string]any{"default": "0"})},
		{name: "a negative float default", flag: flagOf("float", map[string]any{"default": "-0.25"})},
		{name: "a float default with an uppercase exponent", flag: flagOf("float", map[string]any{"default": "1E-3"})},
		{name: "a float default with a signed exponent", flag: flagOf("float", map[string]any{"default": "1.5e+3"})},
		{name: "a float enum of different numbers", flag: flagOf("float", map[string]any{"enum": []any{"1", "1.5", "0.5", "1e3", "-1"}})},
		{name: "an int enum of different numbers", flag: flagOf("int", map[string]any{"enum": []any{"1", "-1", "10", "0"}})},
		{name: "a float with an enum that contains the default", flag: flagOf("float", map[string]any{"default": "0.5", "enum": []any{"0.5", "1.5"}})},
		{name: "a float enum that holds whole numbers", flag: flagOf("float", map[string]any{"enum": []any{"1", "2"}})},
		{name: "a float default of 1.0 with a whole number enum", flag: flagOf("float", map[string]any{"default": "1.0", "enum": []any{"1", "2"}})},
		{name: "a float default in exponent form with a whole number enum", flag: flagOf("float", map[string]any{"default": "2e0", "enum": []any{"1", "2"}})},
		{name: "a float default of negative zero with an enum of zero", flag: flagOf("float", map[string]any{"default": "-0.0", "enum": []any{"0", "1"}})},
		{name: "an int default of negative zero with an enum of zero", flag: flagOf("int", map[string]any{"default": "-0", "enum": []any{"0", "1"}})},
		{name: "a stringArray with an enum", flag: flagOf("stringArray", map[string]any{"enum": []any{"a", "b"}})},
		{name: "a required stringArray", flag: flagOf("stringArray", map[string]any{"required": true})},
	}

	for _, test := range tests {
		t.Run("accepts "+test.name, func(t *testing.T) {
			manifest, err := ParseManifest(mutateManifest(t, setCommand([]any{test.flag}, "flags")))
			require.NoError(t, err)
			require.Len(t, manifest.Commands[0].Flags, 1)

			got := manifest.Commands[0].Flags[0]
			assert.Equal(t, test.flag["default"], valueOrNil(got.Default))
			assert.Equal(t, test.flag["required"] == true, got.Required)
		})
	}
}

// valueOrNil returns nil for an empty string, so that a missing default in the
// test data compares equal to an empty Default.
func valueOrNil(value string) any {
	if value == "" {
		return nil
	}

	return value
}

func TestParseManifest_FlagMetadata_Invalid(t *testing.T) {
	const flagPath = "commands[0].flags[0]."

	tests := []struct {
		name     string
		flag     map[string]any
		wantErrs []string
	}{
		// Schema rules.
		{name: "an empty default", flag: flagOf("string", map[string]any{"default": ""}), wantErrs: []string{flagPath + "default:"}},
		{name: "a default longer than 200 characters", flag: flagOf("string", map[string]any{"default": strings.Repeat("a", 201)}), wantErrs: []string{flagPath + "default:"}},
		{name: "a default that is not text", flag: flagOf("int", map[string]any{"default": 10}), wantErrs: []string{flagPath + "default:"}},
		{name: "a default with a control character", flag: flagOf("string", map[string]any{"default": "a\nb"}), wantErrs: []string{flagPath + "default:"}},
		{name: "an empty enum", flag: flagOf("string", map[string]any{"enum": []any{}}), wantErrs: []string{flagPath + "enum:"}},
		{name: "an enum that is not a list", flag: flagOf("string", map[string]any{"enum": "a"}), wantErrs: []string{flagPath + "enum:"}},
		{name: "an enum with duplicate values", flag: flagOf("string", map[string]any{"enum": []any{"a", "b", "a"}}), wantErrs: []string{flagPath + "enum:"}},
		{name: "an enum with an empty value", flag: flagOf("string", map[string]any{"enum": []any{"a", ""}}), wantErrs: []string{flagPath + "enum[1]:"}},
		{name: "an enum value longer than 200 characters", flag: flagOf("string", map[string]any{"enum": []any{strings.Repeat("a", 201)}}), wantErrs: []string{flagPath + "enum[0]:"}},
		{name: "an enum value that is not text", flag: flagOf("int", map[string]any{"enum": []any{1}}), wantErrs: []string{flagPath + "enum[0]:"}},
		{name: "required that is not a boolean", flag: flagOf("string", map[string]any{"required": "yes"}), wantErrs: []string{flagPath + "required:"}},

		// Bool flags.
		{name: "a required bool", flag: flagOf("bool", map[string]any{"required": true}), wantErrs: []string{flagPath + "required:", "a bool flag cannot be required"}},
		{name: "a bool with an enum", flag: flagOf("bool", map[string]any{"enum": []any{"true", "false"}}), wantErrs: []string{flagPath + "enum:", "a bool flag cannot have an enum"}},
		{name: "a bool default of yes", flag: flagOf("bool", map[string]any{"default": "yes"}), wantErrs: []string{flagPath + "default:", `"yes" is not a valid bool`}},
		{name: "a bool default of True", flag: flagOf("bool", map[string]any{"default": "True"}), wantErrs: []string{flagPath + "default:", "is not a valid bool"}},
		{name: "a bool default of 1", flag: flagOf("bool", map[string]any{"default": "1"}), wantErrs: []string{flagPath + "default:", "is not a valid bool"}},

		// Int flags.
		{name: "an int default that is not a number", flag: flagOf("int", map[string]any{"default": "abc"}), wantErrs: []string{flagPath + "default:", `"abc" is not a valid int`}},
		{name: "an int default with a fraction", flag: flagOf("int", map[string]any{"default": "1.5"}), wantErrs: []string{flagPath + "default:", "is not a valid int"}},
		{name: "an int default with spaces", flag: flagOf("int", map[string]any{"default": " 5"}), wantErrs: []string{flagPath + "default:", "is not a valid int"}},
		{name: "an int default that overflows 64 bits", flag: flagOf("int", map[string]any{"default": "9223372036854775808"}), wantErrs: []string{flagPath + "default:", "is not a valid int"}},
		{name: "an int enum value that is not a number", flag: flagOf("int", map[string]any{"enum": []any{"1", "x"}}), wantErrs: []string{flagPath + "enum[1]:", `"x" is not a valid int`}},

		// Float flags.
		{name: "a float default that is not a number", flag: flagOf("float", map[string]any{"default": "abc"}), wantErrs: []string{flagPath + "default:", "is not a valid float"}},
		{name: "a float default of NaN", flag: flagOf("float", map[string]any{"default": "NaN"}), wantErrs: []string{flagPath + "default:", `"NaN" is not a valid float`}},
		{name: "a float default of nan", flag: flagOf("float", map[string]any{"default": "nan"}), wantErrs: []string{flagPath + "default:", "is not a valid float"}},
		{name: "a float default of inf", flag: flagOf("float", map[string]any{"default": "inf"}), wantErrs: []string{flagPath + "default:", "is not a valid float"}},
		{name: "a float default of -Inf", flag: flagOf("float", map[string]any{"default": "-Inf"}), wantErrs: []string{flagPath + "default:", "is not a valid float"}},
		{name: "a float default of Infinity", flag: flagOf("float", map[string]any{"default": "+Infinity"}), wantErrs: []string{flagPath + "default:", "is not a valid float"}},
		{name: "a float default that overflows", flag: flagOf("float", map[string]any{"default": "1e999"}), wantErrs: []string{flagPath + "default:", "is not a valid float"}},
		{name: "a float enum value of NaN", flag: flagOf("float", map[string]any{"enum": []any{"0.5", "NaN"}}), wantErrs: []string{flagPath + "enum[1]:", "is not a valid float"}},

		// StringArray flags.
		{name: "a stringArray default", flag: flagOf("stringArray", map[string]any{"default": "a"}), wantErrs: []string{flagPath + "default:", "a stringArray flag cannot have a default"}},

		// Required and enum rules.
		{name: "a required flag with a default", flag: flagOf("string", map[string]any{"required": true, "default": "a"}), wantErrs: []string{flagPath + "default:", "is required, so it cannot also have a default"}},
		{name: "a string default that is not in the enum", flag: flagOf("string", map[string]any{"default": "c", "enum": []any{"a", "b"}}), wantErrs: []string{flagPath + "default:", `"c" is not one of the enum values`}},
		{name: "a default that differs from the enum value only by case", flag: flagOf("string", map[string]any{"default": "A", "enum": []any{"a"}}), wantErrs: []string{flagPath + "default:", "is not one of the enum values"}},
		{name: "an int default that is not in the enum", flag: flagOf("int", map[string]any{"default": "4", "enum": []any{"1", "2"}}), wantErrs: []string{flagPath + "default:", "is not one of the enum values"}},
		{name: "a float default that is a different number from every enum value", flag: flagOf("float", map[string]any{"default": "3.0", "enum": []any{"1", "2"}}), wantErrs: []string{flagPath + "default:", "is not one of the enum values"}},
		{name: "an int default written differently from the enum value", flag: flagOf("int", map[string]any{"default": "01", "enum": []any{"1"}}), wantErrs: []string{flagPath + "default:", "is not one of the enum values"}},

		// Forms that Go parses and other languages do not.
		{name: "an int default with a plus sign", flag: flagOf("int", map[string]any{"default": "+5"}), wantErrs: []string{flagPath + "default:", "is not a valid int"}},
		{name: "an int default with a leading zero", flag: flagOf("int", map[string]any{"default": "01"}), wantErrs: []string{flagPath + "default:", "is not a valid int"}},
		{name: "an int default of negative zero with a leading zero", flag: flagOf("int", map[string]any{"default": "-00"}), wantErrs: []string{flagPath + "default:", "is not a valid int"}},
		{name: "an int default in hex", flag: flagOf("int", map[string]any{"default": "0x10"}), wantErrs: []string{flagPath + "default:", "is not a valid int"}},
		{name: "an int default in binary", flag: flagOf("int", map[string]any{"default": "0b101"}), wantErrs: []string{flagPath + "default:", "is not a valid int"}},
		{name: "an int default with a digit separator", flag: flagOf("int", map[string]any{"default": "1_000"}), wantErrs: []string{flagPath + "default:", "is not a valid int"}},
		{name: "an int default in exponent form", flag: flagOf("int", map[string]any{"default": "1e3"}), wantErrs: []string{flagPath + "default:", "is not a valid int"}},
		{name: "an int default that is only a minus sign", flag: flagOf("int", map[string]any{"default": "-"}), wantErrs: []string{flagPath + "default:", "is not a valid int"}},
		{name: "an int default that underflows 64 bits", flag: flagOf("int", map[string]any{"default": "-9223372036854775809"}), wantErrs: []string{flagPath + "default:", "is not a valid int"}},
		{name: "an int enum value with a plus sign", flag: flagOf("int", map[string]any{"enum": []any{"1", "+2"}}), wantErrs: []string{flagPath + "enum[1]:", "is not a valid int"}},
		{name: "a float default with a plus sign", flag: flagOf("float", map[string]any{"default": "+5"}), wantErrs: []string{flagPath + "default:", "is not a valid float"}},
		{name: "a float default with a leading zero", flag: flagOf("float", map[string]any{"default": "01"}), wantErrs: []string{flagPath + "default:", "is not a valid float"}},
		{name: "a float default with a leading zero before the point", flag: flagOf("float", map[string]any{"default": "00.5"}), wantErrs: []string{flagPath + "default:", "is not a valid float"}},
		{name: "a float default as a hex float", flag: flagOf("float", map[string]any{"default": "0x1p-2"}), wantErrs: []string{flagPath + "default:", "is not a valid float"}},
		{name: "a float default with a digit separator", flag: flagOf("float", map[string]any{"default": "1_000.5"}), wantErrs: []string{flagPath + "default:", "is not a valid float"}},
		{name: "a float default without a leading digit", flag: flagOf("float", map[string]any{"default": ".5"}), wantErrs: []string{flagPath + "default:", "is not a valid float"}},
		{name: "a float default without digits after the point", flag: flagOf("float", map[string]any{"default": "5."}), wantErrs: []string{flagPath + "default:", "is not a valid float"}},
		{name: "a float default of Inf", flag: flagOf("float", map[string]any{"default": "Inf"}), wantErrs: []string{flagPath + "default:", "is not a valid float"}},
		{name: "a float default with an empty exponent", flag: flagOf("float", map[string]any{"default": "1e"}), wantErrs: []string{flagPath + "default:", "is not a valid float"}},
		{name: "a float default with a space", flag: flagOf("float", map[string]any{"default": "1.5 "}), wantErrs: []string{flagPath + "default:", "is not a valid float"}},
		{name: "a float default that is only a minus sign", flag: flagOf("float", map[string]any{"default": "-"}), wantErrs: []string{flagPath + "default:", "is not a valid float"}},
		{name: "a float enum value with a plus sign", flag: flagOf("float", map[string]any{"enum": []any{"1.5", "+2.5"}}), wantErrs: []string{flagPath + "enum[1]:", "is not a valid float"}},
		{name: "a float enum value as a hex float", flag: flagOf("float", map[string]any{"enum": []any{"0x1p-2"}}), wantErrs: []string{flagPath + "enum[0]:", "is not a valid float"}},

		// Enum values that are the same number written in different ways.
		{
			name:     "a float enum with 1 and 1.0",
			flag:     flagOf("float", map[string]any{"enum": []any{"1", "1.0"}}),
			wantErrs: []string{flagPath + "enum[1]:", `duplicate enum value "1.0"`, `same number as "1" in ` + flagPath + "enum[0]"},
		},
		{
			name:     "a float enum with 1e0 and 1",
			flag:     flagOf("float", map[string]any{"enum": []any{"0.5", "1e0", "1"}}),
			wantErrs: []string{flagPath + "enum[2]:", `duplicate enum value "1"`, `same number as "1e0" in ` + flagPath + "enum[1]"},
		},
		{
			name:     "a float enum with 0.5 and 5E-1",
			flag:     flagOf("float", map[string]any{"enum": []any{"0.5", "5E-1"}}),
			wantErrs: []string{flagPath + "enum[1]:", `same number as "0.5"`},
		},
		{
			name:     "a float enum with zero and negative zero",
			flag:     flagOf("float", map[string]any{"enum": []any{"0", "-0"}}),
			wantErrs: []string{flagPath + "enum[1]:", `same number as "0"`},
		},
		{
			name:     "a float enum with 100 and 1e2",
			flag:     flagOf("float", map[string]any{"enum": []any{"100", "1e2"}}),
			wantErrs: []string{flagPath + "enum[1]:", `same number as "100"`},
		},
		{
			name:     "an int enum with zero and negative zero",
			flag:     flagOf("int", map[string]any{"enum": []any{"0", "-0"}}),
			wantErrs: []string{flagPath + "enum[1]:", `duplicate enum value "-0"`, `same number as "0"`},
		},
		{
			name:     "a float enum that repeats a number twice",
			flag:     flagOf("float", map[string]any{"enum": []any{"2", "2.0", "2e0"}}),
			wantErrs: []string{flagPath + "enum[1]:", flagPath + "enum[2]:", `same number as "2" in ` + flagPath + "enum[0]"},
		},
	}

	for _, test := range tests {
		t.Run("rejects "+test.name, func(t *testing.T) {
			manifest, err := ParseManifest(mutateManifest(t, setCommand([]any{test.flag}, "flags")))
			assert.Nil(t, manifest)
			requireValidationError(t, err, test.wantErrs...)
		})
	}

	t.Run("reports the path of the flag that is wrong", func(t *testing.T) {
		flags := []any{
			flagOf("string", map[string]any{"name": "first", "default": "a"}),
			flagOf("int", map[string]any{"name": "second", "default": "abc", "enum": []any{"1", "x"}}),
		}

		_, err := ParseManifest(mutateManifest(t, setCommand(flags, "flags")))
		requireValidationError(t, err,
			"commands[0].flags[1].default:",
			"commands[0].flags[1].enum[1]:",
			"commands[0].flags[1].default: \"abc\" is not one of the enum values",
		)
		assert.NotContains(t, err.Error(), "commands[0].flags[0]")
	})

	t.Run("reports the path of the flag that has a duplicate number", func(t *testing.T) {
		flags := []any{
			flagOf("float", map[string]any{"name": "first", "enum": []any{"1", "2"}}),
			flagOf("float", map[string]any{"name": "second", "enum": []any{"0.5", "1", "1.0"}}),
		}

		_, err := ParseManifest(mutateManifest(t, setCommand(flags, "flags")))
		requireValidationError(t, err, `commands[0].flags[1].enum[2]: duplicate enum value "1.0", it is the same number as "1" in commands[0].flags[1].enum[1]`)
		assert.NotContains(t, err.Error(), "commands[0].flags[0]")
	})

	t.Run("reports a problem on every command", func(t *testing.T) {
		commands := []any{
			map[string]any{"name": "one", "description": "One", "flags": []any{flagOf("bool", map[string]any{"required": true})}},
			map[string]any{"name": "two", "description": "Two", "flags": []any{flagOf("int", map[string]any{"default": "x"})}},
		}

		_, err := ParseManifest(mutateManifest(t, setValue(commands, "commands")))
		requireValidationError(t, err, "commands[0].flags[0].required:", "commands[1].flags[0].default:")
	})
}

func TestParseManifest_ExitCodes_Valid(t *testing.T) {
	tests := []struct {
		name  string
		codes any
		want  []ExitCode
	}{
		{name: "the lowest code", codes: []any{exitCodeOf(1, "Failed")}, want: []ExitCode{{Code: 1, Meaning: "Failed"}}},
		{name: "the highest code", codes: []any{exitCodeOf(255, "Killed")}, want: []ExitCode{{Code: 255, Meaning: "Killed"}}},
		{name: "several codes in any order", codes: []any{exitCodeOf(5, "Five"), exitCodeOf(2, "Two")}, want: []ExitCode{{Code: 5, Meaning: "Five"}, {Code: 2, Meaning: "Two"}}},
		{name: "an empty list", codes: []any{}},
	}

	for _, test := range tests {
		t.Run("accepts "+test.name, func(t *testing.T) {
			manifest := parseMutated(t, setCommand(test.codes, "exitCodes"))

			if test.want == nil {
				assert.Empty(t, manifest.Commands[0].ExitCodes)
				return
			}

			assert.Equal(t, test.want, manifest.Commands[0].ExitCodes)
		})
	}

	t.Run("accepts a command without exit codes", func(t *testing.T) {
		manifest := parseMutated(t, removeCommand("exitCodes"))

		assert.Empty(t, manifest.Commands[0].ExitCodes)
	})

	t.Run("accepts the same code on different commands", func(t *testing.T) {
		commands := []any{
			map[string]any{"name": "one", "description": "One", "exitCodes": []any{exitCodeOf(2, "Two")}},
			map[string]any{"name": "two", "description": "Two", "exitCodes": []any{exitCodeOf(2, "Two")}},
		}

		parseMutated(t, setValue(commands, "commands"))
	})
}

func TestParseManifest_ExitCodes_Invalid(t *testing.T) {
	const path = "commands[0].exitCodes"

	tests := []struct {
		name     string
		codes    any
		wantErrs []string
	}{
		{name: "code 0", codes: []any{exitCodeOf(0, "Zero")}, wantErrs: []string{path + "[0].code:"}},
		{name: "code 256", codes: []any{exitCodeOf(256, "Too big")}, wantErrs: []string{path + "[0].code:"}},
		{name: "a negative code", codes: []any{exitCodeOf(-1, "Negative")}, wantErrs: []string{path + "[0].code:"}},
		{name: "a code that is not a whole number", codes: []any{exitCodeOf(1.5, "Fraction")}, wantErrs: []string{path + "[0].code:"}},
		{name: "a code that is text", codes: []any{exitCodeOf("3", "Text")}, wantErrs: []string{path + "[0].code:"}},
		{name: "a missing code", codes: []any{map[string]any{"meaning": "No code"}}, wantErrs: []string{path + "[0].code: required field is missing"}},
		{name: "a missing meaning", codes: []any{map[string]any{"code": 2}}, wantErrs: []string{path + "[0].meaning: required field is missing"}},
		{name: "an empty meaning", codes: []any{exitCodeOf(2, "")}, wantErrs: []string{path + "[0].meaning:"}},
		{name: "a meaning with a bidirectional override", codes: []any{exitCodeOf(2, "a"+string(rune(0x202e))+"b")}, wantErrs: []string{path + "[0].meaning:"}},
		{name: "a meaning longer than 200 characters", codes: []any{exitCodeOf(2, strings.Repeat("a", 201))}, wantErrs: []string{path + "[0].meaning:"}},
		{name: "an unknown key in an entry", codes: []any{map[string]any{"code": 2, "meaning": "Two", "fatal": true}}, wantErrs: []string{path + "[0].fatal: unknown field"}},
		{name: "exit codes that are not a list", codes: map[string]any{"code": 2, "meaning": "Two"}, wantErrs: []string{path + ":"}},
		{
			name:     "a duplicate code",
			codes:    []any{exitCodeOf(2, "Two"), exitCodeOf(3, "Three"), exitCodeOf(2, "Again")},
			wantErrs: []string{path + "[2].code: duplicate exit code", "already used by " + path + "[0]"},
		},
	}

	for _, test := range tests {
		t.Run("rejects "+test.name, func(t *testing.T) {
			manifest, err := ParseManifest(mutateManifest(t, setCommand(test.codes, "exitCodes")))
			assert.Nil(t, manifest)
			requireValidationError(t, err, test.wantErrs...)
		})
	}
}

// exitCodeOf returns an exit code entry for a mutation.
func exitCodeOf(code any, meaning string) map[string]any {
	return map[string]any{"code": code, "meaning": meaning}
}

func TestParseManifest_PermissionUniqueness(t *testing.T) {
	tests := []struct {
		name     string
		mutate   func(manifest map[string]any)
		wantErrs []string
	}{
		{
			name: "rejects the same host twice in one command",
			mutate: setCommand([]any{
				map[string]any{"host": "api.github.com", "reason": "First reason"},
				map[string]any{"host": "api.github.com", "reason": "Second reason"},
			}, "permissions", "hosts"),
			wantErrs: []string{`commands[0].permissions.hosts[1].host: duplicate host "api.github.com", already used by commands[0].permissions.hosts[0]`},
		},
		{
			name: "rejects the same environment variable twice in one command",
			mutate: setCommand([]any{
				map[string]any{"name": "AWS_PROFILE", "reason": "First reason"},
				map[string]any{"name": "AWS_REGION", "reason": "Other reason"},
				map[string]any{"name": "AWS_PROFILE", "reason": "Second reason"},
			}, "permissions", "env"),
			wantErrs: []string{`commands[0].permissions.env[2].name: duplicate environment variable name "AWS_PROFILE", already used by commands[0].permissions.env[0]`},
		},
		{
			name: "rejects the same file path with the same access twice in one command",
			mutate: setCommand([]any{
				map[string]any{"path": "~/.aws/config", "access": "read", "reason": "First reason"},
				map[string]any{"path": "~/.aws/config", "access": "read", "reason": "Second reason"},
			}, "permissions", "files"),
			wantErrs: []string{`commands[0].permissions.files[1].path: duplicate file path "~/.aws/config" with access "read", already used by commands[0].permissions.files[0]`},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := ParseManifest(mutateManifest(t, test.mutate))
			requireValidationError(t, err, test.wantErrs...)
		})
	}

	t.Run("accepts the same file path with read and write access", func(t *testing.T) {
		manifest := parseMutated(t, setCommand([]any{
			map[string]any{"path": "~/.aws/config", "access": "read", "reason": "Read it"},
			map[string]any{"path": "~/.aws/config", "access": "write", "reason": "Write it"},
		}, "permissions", "files"))

		assert.Len(t, manifest.Commands[0].Permissions.Files, 2)
	})

	t.Run("accepts the same host, environment variable and file in different commands", func(t *testing.T) {
		command := func(name string) map[string]any {
			return map[string]any{
				"name": name, "description": "A command",
				"permissions": map[string]any{
					"scopes": []any{},
					"hosts":  []any{map[string]any{"host": "api.github.com", "reason": "Check advisories"}},
					"files":  []any{map[string]any{"path": "~/.aws/config", "access": "read", "reason": "Read it"}},
					"env":    []any{map[string]any{"name": "AWS_PROFILE", "reason": "Pick a profile"}},
				},
			}
		}

		manifest := parseMutated(t, setValue([]any{command("one"), command("two")}, "commands"))

		assert.Len(t, manifest.Commands, 2)
		assert.Len(t, manifest.Permissions().Hosts, 1)
	})
}

func TestTextSchemaPatternIsTheSameInTheRegistrySchema(t *testing.T) {
	textPattern := func(path string) string {
		data, err := os.ReadFile(path)
		require.NoError(t, err)

		var schema struct {
			Defs map[string]struct {
				Pattern string `json:"pattern"`
			} `json:"$defs"`
		}
		require.NoError(t, json.Unmarshal(data, &schema))
		require.Contains(t, schema.Defs, "text", path)

		return schema.Defs["text"].Pattern
	}

	pattern := textPattern("schema/plugin.schema.json")

	assert.Equal(t, pattern, textPattern("registry/schema/index.schema.json"))

	compiled, err := regexp.Compile(pattern)
	require.NoError(t, err)

	assert.True(t, compiled.MatchString("Reads clients"))
	assert.True(t, compiled.MatchString("Reads clients \u2801"), "a braille pattern with dots is visible")

	for _, invisible := range []string{"\u3164", "\u115f", "\u1160", "\u2800", "\ufe00", "\ufe0d", "\U000e0100", " \u3164 "} {
		assert.False(t, compiled.MatchString(invisible), "%q has no visible character", invisible)
		assert.False(t, compiled.MatchString("a"+invisible+"b"), "%q must not be inside text", invisible)
	}

	// The emoji variation selectors are allowed after a visible character, but
	// text made only of them shows nothing.
	for _, text := range []string{"Replace \u26a0\ufe0f with care", "\u2714\ufe0f", "\u2764\ufe0f done", "a\ufe0e"} {
		assert.True(t, compiled.MatchString(text), "%q is visible text", text)
	}

	for _, text := range []string{"\ufe0f", "\ufe0e", "\ufe0f\ufe0e", " \ufe0f ", "\ufe0f \ufe0f"} {
		assert.False(t, compiled.MatchString(text), "%q has no visible character", text)
	}
}
