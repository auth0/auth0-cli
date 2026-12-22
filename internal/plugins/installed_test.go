package plugins

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseInstalledManifest_Accepts(t *testing.T) {
	t.Run("returns the same result as ParseManifest for a valid manifest", func(t *testing.T) {
		data := readValidManifest(t)

		strict, err := ParseManifest(data)
		require.NoError(t, err)

		installed, err := ParseInstalledManifest(data)
		require.NoError(t, err)

		assert.Equal(t, strict, installed)
		assert.Equal(t, strict.PermissionsHash(), installed.PermissionsHash())
	})

	tests := []struct {
		name   string
		mutate func(manifest map[string]any)
	}{
		{name: "an unknown top-level field", mutate: setValue(true, "futureField")},
		{name: "an unknown owner field", mutate: setValue("#checkmate", "owner", "slack")},
		{name: "an unknown engines field", mutate: setValue(">=20.0.0", "engines", "node")},
		{name: "an unknown command field", mutate: setCommand(true, "hidden")},
		{name: "an unknown output field", mutate: setCommand(true, "output", "xml")},
		{name: "an unknown flag field", mutate: setCommand("all", "flags", 0, "choices")},
	}

	for _, test := range tests {
		t.Run("accepts "+test.name+" that ParseManifest rejects", func(t *testing.T) {
			data := mutateManifest(t, test.mutate)

			_, err := ParseManifest(data)
			requireValidationError(t, err, "unknown field")

			installed, err := ParseInstalledManifest(data)
			require.NoError(t, err)

			strict, err := ParseManifest(readValidManifest(t))
			require.NoError(t, err)
			assert.Equal(t, strict, installed)
		})
	}
}

func TestParseInstalledManifest_AcceptsNestedCommandNames(t *testing.T) {
	commands := []any{
		map[string]any{"name": "scan", "description": "Scan"},
		map[string]any{"name": "scan secrets", "description": "Scan for secrets", "interactive": true},
		map[string]any{"name": "scan secrets deep", "description": "Scan deeply"},
	}
	data := mutateManifest(t, setValue(commands, "commands"))

	strict, err := ParseManifest(data)
	require.NoError(t, err)

	installed, err := ParseInstalledManifest(data)
	require.NoError(t, err)

	require.Len(t, installed.Commands, 3)
	assert.Equal(t, "scan secrets", installed.Commands[1].Name)
	assert.Equal(t, "scan secrets deep", installed.Commands[2].Name)
	assert.Equal(t, strict.PermissionsHash(), installed.PermissionsHash())
}

func TestParseInstalledManifest_RejectsInvalidCommandNames(t *testing.T) {
	for _, name := range []string{"scan secrets deep now", "scan  secrets", "Scan"} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseInstalledManifest(mutateManifest(t, setCommand(name, "name")))
			requireValidationError(t, err, "commands[0].name:")
		})
	}
}

func TestParseInstalledManifest_AcceptsFlagMetadata(t *testing.T) {
	flags := []any{
		flagOf("string", map[string]any{"name": "format", "default": "table", "enum": []any{"table", "json"}, "choices": "ignored"}),
		flagOf("int", map[string]any{"name": "limit", "required": true}),
	}
	data := mutateManifest(t, setCommand(flags, "flags"))

	strict, err := ParseManifest(data)
	requireValidationError(t, err, "commands[0].flags[0].choices: unknown field")
	assert.Nil(t, strict)

	installed, err := ParseInstalledManifest(data)
	require.NoError(t, err)

	assert.Equal(t, []Flag{
		{Name: "format", Type: FlagTypeString, Description: "A flag", Default: "table", Enum: []string{"table", "json"}},
		{Name: "limit", Type: FlagTypeInt, Description: "A flag", Required: true},
	}, installed.Commands[0].Flags)

	t.Run("still applies the flag rules", func(t *testing.T) {
		bad := mutateManifest(t, setCommand([]any{flagOf("int", map[string]any{"default": "abc", "choices": "ignored"})}, "flags"))

		manifest, err := ParseInstalledManifest(bad)
		assert.Nil(t, manifest)
		requireValidationError(t, err, "commands[0].flags[0].default:", "is not a valid int")
	})
}

func TestParseInstalledManifest_AppliesFlagNumberRules(t *testing.T) {
	tests := []struct {
		name     string
		flag     map[string]any
		wantErrs []string
	}{
		{name: "rejects an int default with a plus sign", flag: flagOf("int", map[string]any{"default": "+5", "choices": "ignored"}), wantErrs: []string{"commands[0].flags[0].default:", "is not a valid int"}},
		{name: "rejects an int default with a leading zero", flag: flagOf("int", map[string]any{"default": "01"}), wantErrs: []string{"commands[0].flags[0].default:", "is not a valid int"}},
		{name: "rejects a float default as a hex float", flag: flagOf("float", map[string]any{"default": "0x1p-2"}), wantErrs: []string{"commands[0].flags[0].default:", "is not a valid float"}},
		{name: "rejects a float enum value without a leading digit", flag: flagOf("float", map[string]any{"enum": []any{".5"}}), wantErrs: []string{"commands[0].flags[0].enum[0]:", "is not a valid float"}},
		{
			name:     "rejects a float enum that holds 1 and 1.0",
			flag:     flagOf("float", map[string]any{"enum": []any{"1", "1.0"}}),
			wantErrs: []string{"commands[0].flags[0].enum[1]:", "duplicate enum value", `same number as "1"`},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manifest, err := ParseInstalledManifest(mutateManifest(t, setCommand([]any{test.flag}, "flags")))
			assert.Nil(t, manifest)
			requireValidationError(t, err, test.wantErrs...)
		})
	}

	t.Run("accepts the decimal forms", func(t *testing.T) {
		flags := []any{
			flagOf("int", map[string]any{"name": "limit", "default": "-3"}),
			flagOf("float", map[string]any{"name": "ratio", "default": "1E-3", "enum": []any{"1E-3", "0.5", "1e3"}}),
		}

		manifest, err := ParseInstalledManifest(mutateManifest(t, setCommand(flags, "flags")))
		require.NoError(t, err)
		assert.Equal(t, "-3", manifest.Commands[0].Flags[0].Default)
		assert.Equal(t, "1E-3", manifest.Commands[0].Flags[1].Default)
	})
}

func TestParseInstalledManifest_AcceptsExitCodes(t *testing.T) {
	data := mutateManifest(t, setCommand([]any{exitCodeOf(1, "Failed"), exitCodeOf(3, "Denied")}, "exitCodes"))

	installed, err := ParseInstalledManifest(data)
	require.NoError(t, err)

	assert.Equal(t, []ExitCode{{Code: 1, Meaning: "Failed"}, {Code: 3, Meaning: "Denied"}}, installed.Commands[0].ExitCodes)

	t.Run("still applies the exit code rules", func(t *testing.T) {
		bad := mutateManifest(t, setCommand([]any{exitCodeOf(2, "Two"), exitCodeOf(2, "Again")}, "exitCodes"))

		manifest, err := ParseInstalledManifest(bad)
		assert.Nil(t, manifest)
		requireValidationError(t, err, "commands[0].exitCodes[1].code: duplicate exit code")
	})
}

func TestParseInstalledManifest_AcceptsMissingPermissionLists(t *testing.T) {
	for _, list := range []string{"scopes", "hosts", "files", "env"} {
		t.Run("a manifest without "+list, func(t *testing.T) {
			data := mutateManifest(t, removeCommand("permissions", list))

			strict, err := ParseManifest(data)
			require.NoError(t, err)

			installed, err := ParseInstalledManifest(data)
			require.NoError(t, err)

			assert.Equal(t, strict.PermissionsHash(), installed.PermissionsHash())
			assert.Equal(t, strict.Permissions(), installed.Permissions())
		})
	}
}

func TestParseInstalledManifest_KeepsSecrets(t *testing.T) {
	secrets := []any{secretEntry("$.token_encryption.encryption_key"), secretEntry("$[*].options.bindPassword")}
	data := mutateManifest(t, setCommand(secrets, "permissions", "secrets"))

	strict, err := ParseManifest(data)
	require.NoError(t, err)

	installed, err := ParseInstalledManifest(data)
	require.NoError(t, err)

	assert.Equal(t, []SecretPermission{
		{Path: "$.token_encryption.encryption_key", Reason: "Needed for $.token_encryption.encryption_key"},
		{Path: "$[*].options.bindPassword", Reason: "Needed for $[*].options.bindPassword"},
	}, installed.Commands[0].Permissions.Secrets)
	assert.Equal(t, strict.Permissions(), installed.Permissions())
	assert.Equal(t, strict.PermissionsHash(), installed.PermissionsHash())
	assert.NotEqual(t, goldenPermissionsHash, installed.PermissionsHash())
}

func TestParseInstalledManifest_NullListRegression(t *testing.T) {
	tests := []struct {
		name         string
		mutate       func(manifest map[string]any)
		strictAccept bool
	}{
		{name: "hosts, scopes, files and env all omitted", mutate: setCommand(map[string]any{}, "permissions"), strictAccept: true},
		{name: "permissions omitted entirely", mutate: removeCommand("permissions"), strictAccept: true},
		{name: "every list set to null", mutate: setCommand(map[string]any{"scopes": nil, "hosts": nil, "files": nil, "env": nil}, "permissions")},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data := mutateManifest(t, test.mutate)

			strict, err := ParseManifest(data)
			if test.strictAccept {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}

			installed, err := ParseInstalledManifest(data)
			require.NoError(t, err)

			if strict != nil {
				assert.Equal(t, strict.PermissionsHash(), installed.PermissionsHash())
			}

			got := installed.Permissions()
			assert.NotNil(t, got.Scopes)
			assert.NotNil(t, got.Hosts)
			assert.NotNil(t, got.Files)
			assert.NotNil(t, got.Env)
			assert.Empty(t, got.Scopes)
			assert.Empty(t, got.Hosts)
			assert.Empty(t, got.Files)
			assert.Empty(t, got.Env)
		})
	}
}

func TestParseInstalledManifest_StillValidates(t *testing.T) {
	tests := []manifestCase{
		{
			name:     "applies the normal validation to known fields",
			mutate:   combine(setValue(true, "futureField"), setCommand("0s", "timeout")),
			wantErrs: []string{"commands[0].timeout:"},
		},
		{name: "rejects a field of the wrong type", mutate: setValue(1, "version"), wantErrs: []string{"version:"}},
		{name: "rejects a missing required field", mutate: removeValue("id"), wantErrs: []string{"id:"}},
		{
			name:     "rejects a scope written as a plain string",
			mutate:   setCommand([]any{"read:clients"}, "permissions", "scopes"),
			wantErrs: []string{"commands[0].permissions.scopes[0]:"},
		},
		{
			name:     "rejects a scope without a reason",
			mutate:   removeCommand("permissions", "scopes", 0, "reason"),
			wantErrs: []string{"commands[0].permissions.scopes[0].reason:"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manifest, err := ParseInstalledManifest(mutateManifest(t, test.mutate))
			assert.Nil(t, manifest)
			requireValidationError(t, err, test.wantErrs...)
		})
	}
}

func TestParseInstalledManifest_FailsClosedOnUnknownPermissions(t *testing.T) {
	tests := []manifestCase{
		{
			name:     "rejects an unknown field under permissions",
			mutate:   setCommand([]any{}, "permissions", "network"),
			wantErrs: []string{"commands[0].permissions.network:"},
		},
		{
			name:     "rejects an unknown key inside a scopes entry",
			mutate:   setCommand(true, "permissions", "scopes", 0, "required"),
			wantErrs: []string{"commands[0].permissions.scopes[0].required:"},
		},
		{
			name:     "rejects an unknown key inside a hosts entry",
			mutate:   setCommand([]any{443}, "permissions", "hosts", 0, "ports"),
			wantErrs: []string{"commands[0].permissions.hosts[0].ports:"},
		},
		{
			name:     "rejects an unknown key inside a files entry",
			mutate:   setCommand(true, "permissions", "files", 0, "recursive"),
			wantErrs: []string{"commands[0].permissions.files[0].recursive:"},
		},
		{
			name:     "rejects an unknown key inside a secrets entry",
			mutate:   combine(setCommand([]any{secretEntry("$.a")}, "permissions", "secrets"), setCommand(true, "permissions", "secrets", 0, "optional")),
			wantErrs: []string{"commands[0].permissions.secrets[0].optional:"},
		},
		{
			name:     "rejects an unknown key inside an env entry",
			mutate:   setCommand(true, "permissions", "env", 0, "secret"),
			wantErrs: []string{"commands[0].permissions.env[0].secret:"},
		},
		{
			name: "rejects unknown permission fields in every command",
			mutate: setValue([]any{
				map[string]any{"name": "one", "description": "One", "permissions": map[string]any{"camera": true}},
				map[string]any{"name": "two", "description": "Two", "permissions": map[string]any{"microphone": true}},
			}, "commands"),
			wantErrs: []string{"commands[0].permissions.camera:", "commands[1].permissions.microphone:"},
		},
		{
			name: "rejects unknown permission fields under a differently cased permissions key",
			mutate: func(manifest map[string]any) {
				command := manifest["commands"].([]any)[0].(map[string]any)
				command["Permissions"] = command["permissions"]
				delete(command, "permissions")
				command["Permissions"].(map[string]any)["network"] = []any{}
			},
			wantErrs: []string{"commands[0].permissions.network:"},
		},
		{
			name: "rejects unknown permission fields under a differently cased commands key",
			mutate: func(manifest map[string]any) {
				manifest["Commands"] = manifest["commands"]
				delete(manifest, "commands")
				manifest["Commands"].([]any)[0].(map[string]any)["permissions"].(map[string]any)["network"] = []any{}
			},
			wantErrs: []string{"commands[0].permissions.network:"},
		},
		{
			name:     "rejects unknown permission fields when both key cases are present",
			mutate:   setCommand(map[string]any{"network": []any{}}, "PERMISSIONS"),
			wantErrs: []string{"commands[0].permissions.network:"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data := mutateManifest(t, test.mutate)

			if _, err := ParseManifest(data); err == nil {
				t.Fatal("ParseManifest must reject it as well")
			}

			manifest, err := ParseInstalledManifest(data)
			assert.Nil(t, manifest)
			requireValidationError(t, err, append(test.wantErrs, "newer auth0 CLI")...)
		})
	}
}

func TestParseInstalledManifest_APIVersion(t *testing.T) {
	tests := []struct {
		name       string
		apiVersion any
	}{
		{name: "rejects apiVersion 2 as needing a newer CLI", apiVersion: 2},
		{name: "rejects a large apiVersion as needing a newer CLI", apiVersion: 99},
		{name: "rejects apiVersion 2.0 as needing a newer CLI", apiVersion: json.Number("2.0")},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data := mutateManifest(t, combine(setValue(test.apiVersion, "apiVersion"), setValue(true, "futureField")))

			manifest, err := ParseInstalledManifest(data)
			assert.Nil(t, manifest)
			requireValidationError(t, err, "apiVersion:", "newer auth0 CLI", fmt.Sprint(test.apiVersion))
		})
	}

	t.Run("does not report a newer CLI for apiVersion values below 1", func(t *testing.T) {
		_, err := ParseInstalledManifest(mutateManifest(t, setValue(0, "apiVersion")))

		requireValidationError(t, err, "apiVersion:")
		assert.NotContains(t, err.Error(), "newer auth0 CLI")
	})
}

func TestParseInstalledManifest_RejectsKeysThatDifferOnlyInCase(t *testing.T) {
	tests := []manifestCase{
		{
			name:     "a top-level key",
			mutate:   setValue("Shadow description", "Description"),
			wantErrs: []string{`Description: the field name differs from "description" only in letter case`},
		},
		{
			name:     "a key of the owner",
			mutate:   setValue("someone@example.com", "owner", "Bugs"),
			wantErrs: []string{`owner.Bugs: the field name differs from "bugs" only in letter case`},
		},
		{
			name:     "a key of the engines",
			mutate:   setValue(">=99.0.0", "engines", "Auth0-CLI"),
			wantErrs: []string{`engines.Auth0-CLI: the field name differs from "auth0-cli" only in letter case`},
		},
		{
			name:     "a key of a command",
			mutate:   setCommand(true, "Interactive"),
			wantErrs: []string{`commands[0].Interactive: the field name differs from "interactive" only in letter case`},
		},
		{
			name:     "a key of a flag",
			mutate:   setCommand("string", "flags", 0, "Type"),
			wantErrs: []string{`commands[0].flags[0].Type: the field name differs from "type" only in letter case`},
		},
		{
			name:     "a key of the output",
			mutate:   setCommand(true, "output", "AgentMode"),
			wantErrs: []string{`commands[0].output.AgentMode: the field name differs from "agentMode" only in letter case`},
		},
		{
			name:     "a key of a scope",
			mutate:   setCommand("read:everything", "permissions", "scopes", 0, "NAME"),
			wantErrs: []string{`commands[0].permissions.scopes[0].NAME: the field name differs from "name" only in letter case`},
		},
		{
			name:     "a key of an exit code",
			mutate:   setCommand([]any{map[string]any{"code": 2, "meaning": "Failed", "Code": 0}}, "exitCodes"),
			wantErrs: []string{`commands[0].exitCodes[0].Code: the field name differs from "code" only in letter case`},
		},
	}

	for _, test := range tests {
		t.Run("rejects "+test.name, func(t *testing.T) {
			data := mutateManifest(t, test.mutate)

			manifest, err := ParseInstalledManifest(data)

			assert.Nil(t, manifest)
			requireValidationError(t, err, test.wantErrs...)
		})
	}

	t.Run("still ignores a key that matches no field in any case", func(t *testing.T) {
		data := mutateManifest(t, combine(setValue(true, "futureField"), setCommand(true, "futureCommandField")))

		_, err := ParseInstalledManifest(data)

		require.NoError(t, err)
	})
}
