package plugins

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// goldenPermissionsHash pins the hash of testdata/valid-manifest.json. If this
// changes, every consent that users have already granted is invalidated, so
// only update it on purpose.
const goldenPermissionsHash = "sha256:83f7cd9b2605f2d621d25a743f50df5343ff81efc7b9a786f290dfe14cb5c34c"

// encodeWithoutHTMLEscaping encodes value the way encoding/json does when HTML
// escaping is turned off, without the trailing newline.
func encodeWithoutHTMLEscaping(t *testing.T, value any) []byte {
	t.Helper()

	var buffer bytes.Buffer

	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	require.NoError(t, encoder.Encode(value))

	return bytes.TrimSuffix(buffer.Bytes(), []byte("\n"))
}

// scopeEntry returns a scope as it appears in a manifest, with a reason that
// depends on the name.
func scopeEntry(name string) map[string]any {
	return map[string]any{"name": name, "reason": "Needed for " + name}
}

// secretEntry returns a secret as it appears in a manifest, with a reason that
// depends on the path.
func secretEntry(path string) map[string]any {
	return map[string]any{"path": path, "reason": "Needed for " + path}
}

// secretEntries returns count secrets with different paths.
func secretEntries(count int) []any {
	entries := make([]any, 0, count)
	for i := range count {
		entries = append(entries, secretEntry("$.field"+strconv.Itoa(i)))
	}

	return entries
}

// scopeOf returns the ScopePermission that scopeEntry describes.
func scopeOf(name string) ScopePermission {
	return ScopePermission{Name: name, Reason: "Needed for " + name}
}

func TestManifest_Permissions(t *testing.T) {
	t.Run("returns non-nil empty slices when no command asks for permissions", func(t *testing.T) {
		got := parseMutated(t, removeCommand("permissions")).Permissions()

		assert.NotNil(t, got.Scopes)
		assert.NotNil(t, got.Hosts)
		assert.NotNil(t, got.Files)
		assert.NotNil(t, got.Env)
		assert.Empty(t, got.Scopes)
		assert.Empty(t, got.Hosts)
		assert.Empty(t, got.Files)
		assert.Empty(t, got.Env)
	})

	t.Run("keeps secrets nil when no command asks for a secret", func(t *testing.T) {
		assert.Nil(t, parseMutated(t, removeCommand("permissions")).Permissions().Secrets)
		assert.Nil(t, parseMutated(t, setCommand([]any{}, "permissions", "secrets")).Permissions().Secrets)
		assert.Nil(t, parseMutated(t, func(map[string]any) {}).Permissions().Secrets)
	})

	t.Run("merges, sorts and dedupes secrets across commands", func(t *testing.T) {
		manifest := parseMutated(t, setValue([]any{
			map[string]any{
				"name":        "one",
				"description": "One",
				"permissions": map[string]any{"secrets": []any{
					secretEntry("$.zeta"),
					secretEntry("$.alpha"),
				}},
			},
			map[string]any{
				"name":        "two",
				"description": "Two",
				"permissions": map[string]any{"secrets": []any{
					secretEntry("$.zeta"),
					map[string]any{"path": "$.alpha", "reason": "Z reason"},
					secretEntry("$[*].beta"),
				}},
			},
		}, "commands"))

		assert.Equal(t, []SecretPermission{
			{Path: "$.alpha", Reason: "Needed for $.alpha"},
			{Path: "$.alpha", Reason: "Z reason"},
			{Path: "$.zeta", Reason: "Needed for $.zeta"},
			{Path: "$[*].beta", Reason: "Needed for $[*].beta"},
		}, manifest.Permissions().Secrets)
	})

	t.Run("merges, sorts and dedupes permissions across commands", func(t *testing.T) {
		manifest := parseMutated(t, setValue([]any{
			map[string]any{
				"name":        "one",
				"description": "One",
				"permissions": map[string]any{
					"scopes": []any{scopeEntry("read:users"), scopeEntry("read:clients")},
					"hosts": []any{
						map[string]any{"host": "b.example.com", "reason": "B"},
						map[string]any{"host": "a.example.com", "reason": "Z"},
					},
					"files": []any{
						map[string]any{"path": "$HOME", "access": "write", "reason": "Cache"},
						map[string]any{"path": "$CWD", "access": "write", "reason": "Report"},
					},
					"env": []any{map[string]any{"name": "ZED", "reason": "Z"}},
				},
			},
			map[string]any{
				"name":        "two",
				"description": "Two",
				"permissions": map[string]any{
					"scopes": []any{scopeEntry("read:clients"), scopeEntry("create:clients")},
					"hosts": []any{
						map[string]any{"host": "a.example.com", "reason": "A"},
						map[string]any{"host": "b.example.com", "reason": "B"},
					},
					"files": []any{map[string]any{"path": "$CWD", "access": "read", "reason": "Report"}},
					"env":   []any{map[string]any{"name": "ALPHA", "reason": "A"}},
				},
			},
		}, "commands"))

		want := Permissions{
			Scopes: []ScopePermission{scopeOf("create:clients"), scopeOf("read:clients"), scopeOf("read:users")},
			Hosts: []HostPermission{
				{Host: "a.example.com", Reason: "A"},
				{Host: "a.example.com", Reason: "Z"},
				{Host: "b.example.com", Reason: "B"},
			},
			Files: []FilePermission{
				{Path: "$CWD", Access: FileAccessRead, Reason: "Report"},
				{Path: "$CWD", Access: FileAccessWrite, Reason: "Report"},
				{Path: "$HOME", Access: FileAccessWrite, Reason: "Cache"},
			},
			Env: []EnvPermission{
				{Name: "ALPHA", Reason: "A"},
				{Name: "ZED", Reason: "Z"},
			},
		}

		assert.Equal(t, want, manifest.Permissions())
	})

	t.Run("keeps one entry per reason and optional value when commands declare the same scope name", func(t *testing.T) {
		command := func(name string, scopes ...any) map[string]any {
			return map[string]any{"name": name, "description": name, "permissions": map[string]any{"scopes": scopes}}
		}

		manifest := parseMutated(t, setValue([]any{
			command("one",
				map[string]any{"name": "read:clients", "reason": "Reads callbacks", "optional": true},
				map[string]any{"name": "read:hooks", "reason": "Checks Hooks"},
			),
			command("two", map[string]any{"name": "read:clients", "reason": "Reads callbacks"}),
			command("three", map[string]any{"name": "read:clients", "reason": "Reads grant types"}),
			command("four", map[string]any{"name": "read:clients", "reason": "Reads callbacks", "optional": true}),
		}, "commands"))

		assert.Equal(t, []ScopePermission{
			{Name: "read:clients", Reason: "Reads callbacks"},
			{Name: "read:clients", Reason: "Reads callbacks", Optional: true},
			{Name: "read:clients", Reason: "Reads grant types"},
			{Name: "read:hooks", Reason: "Checks Hooks"},
		}, manifest.Permissions().Scopes)
	})
}

func TestNormalizePermissions(t *testing.T) {
	t.Run("sorts, dedupes and never returns a nil slice", func(t *testing.T) {
		got := NormalizePermissions(Permissions{
			Scopes: []ScopePermission{{Name: "b:x", Reason: "B"}, {Name: "a:x", Reason: "A"}, {Name: "b:x", Reason: "B"}},
			Hosts:  []HostPermission{{Host: "b.example.com", Reason: "B"}, {Host: "a.example.com", Reason: "A"}, {Host: "a.example.com", Reason: "A"}},
		})

		assert.Equal(t, []ScopePermission{{Name: "a:x", Reason: "A"}, {Name: "b:x", Reason: "B"}}, got.Scopes)
		assert.Equal(t, []HostPermission{{Host: "a.example.com", Reason: "A"}, {Host: "b.example.com", Reason: "B"}}, got.Hosts)
		assert.NotNil(t, got.Files)
		assert.NotNil(t, got.Env)
	})

	t.Run("does not change its argument", func(t *testing.T) {
		scopes := []ScopePermission{{Name: "b:x", Reason: "B"}, {Name: "a:x", Reason: "A"}}

		NormalizePermissions(Permissions{Scopes: scopes})

		assert.Equal(t, []ScopePermission{{Name: "b:x", Reason: "B"}, {Name: "a:x", Reason: "A"}}, scopes)
	})

	t.Run("is idempotent", func(t *testing.T) {
		once := NormalizePermissions(Permissions{Scopes: []ScopePermission{{Name: "b:x", Reason: "B"}, {Name: "a:x", Reason: "A"}}})

		assert.Equal(t, once, NormalizePermissions(once))
	})
}

func TestManifest_PermissionsHash(t *testing.T) {
	// The base manifest has two commands. Each case replaces it with a variant
	// and says whether the hash must stay the same.
	commandA := func() map[string]any {
		return map[string]any{
			"name":        "alpha",
			"description": "Alpha",
			"permissions": map[string]any{
				"scopes": []any{scopeEntry("read:clients"), scopeEntry("read:users")},
				"hosts": []any{
					map[string]any{"host": "a.example.com", "reason": "A"},
					map[string]any{"host": "b.example.com", "reason": "B"},
				},
			},
		}
	}

	commandB := func() map[string]any {
		return map[string]any{
			"name":        "beta",
			"description": "Beta",
			"permissions": map[string]any{
				"scopes": []any{scopeEntry("read:users"), scopeEntry("read:connections")},
				"env":    []any{map[string]any{"name": "HOME_DIR", "reason": "Find config"}},
			},
		}
	}

	hashOf := func(t *testing.T, commands ...map[string]any) string {
		t.Helper()

		list := make([]any, 0, len(commands))
		for _, command := range commands {
			list = append(list, command)
		}

		return parseMutated(t, setValue(list, "commands")).PermissionsHash()
	}

	// WithPermissions edits the permissions of a command built by commandA or commandB.
	withPermissions := func(command map[string]any, key string, value any) map[string]any {
		command["permissions"].(map[string]any)[key] = value
		return command
	}

	baseHash := hashOf(t, commandA(), commandB())

	t.Run("matches the golden hash for the example manifest", func(t *testing.T) {
		manifest, err := ParseManifest(readValidManifest(t))
		require.NoError(t, err)

		assert.Equal(t, goldenPermissionsHash, manifest.PermissionsHash())
	})

	tests := []struct {
		name     string
		variant  func() []map[string]any
		wantSame bool
	}{
		{
			name:     "is stable when commands are reordered",
			variant:  func() []map[string]any { return []map[string]any{commandB(), commandA()} },
			wantSame: true,
		},
		{
			name: "is stable when scopes and hosts are reordered",
			variant: func() []map[string]any {
				first := withPermissions(commandA(), "scopes", []any{scopeEntry("read:users"), scopeEntry("read:clients")})
				first = withPermissions(first, "hosts", []any{
					map[string]any{"host": "b.example.com", "reason": "B"},
					map[string]any{"host": "a.example.com", "reason": "A"},
				})
				second := withPermissions(commandB(), "scopes", []any{scopeEntry("read:connections"), scopeEntry("read:users")})

				return []map[string]any{second, first}
			},
			wantSame: true,
		},
		{
			name: "is stable when the same scope is requested by several commands",
			variant: func() []map[string]any {
				second := withPermissions(commandB(), "scopes", []any{scopeEntry("read:users"), scopeEntry("read:connections"), scopeEntry("read:clients")})

				return []map[string]any{commandA(), second}
			},
			wantSame: true,
		},
		{
			name: "changes when a scope is added",
			variant: func() []map[string]any {
				second := withPermissions(commandB(), "scopes", []any{scopeEntry("read:users"), scopeEntry("read:connections"), scopeEntry("delete:users")})

				return []map[string]any{commandA(), second}
			},
		},
		{
			name: "changes when only a scope reason changes",
			variant: func() []map[string]any {
				first := withPermissions(commandA(), "scopes", []any{
					map[string]any{"name": "read:clients", "reason": "A new reason"},
					scopeEntry("read:users"),
				})

				return []map[string]any{first, commandB()}
			},
		},
		{
			name: "changes when a scope becomes optional",
			variant: func() []map[string]any {
				first := withPermissions(commandA(), "scopes", []any{
					map[string]any{"name": "read:clients", "reason": "Needed for read:clients", "optional": true},
					scopeEntry("read:users"),
				})

				return []map[string]any{first, commandB()}
			},
		},
		{
			name: "is stable when optional is written as false",
			variant: func() []map[string]any {
				first := withPermissions(commandA(), "scopes", []any{
					map[string]any{"name": "read:clients", "reason": "Needed for read:clients", "optional": false},
					scopeEntry("read:users"),
				})

				return []map[string]any{first, commandB()}
			},
			wantSame: true,
		},
		{
			name: "changes when only a host reason changes",
			variant: func() []map[string]any {
				first := withPermissions(commandA(), "hosts", []any{
					map[string]any{"host": "a.example.com", "reason": "A new reason"},
					map[string]any{"host": "b.example.com", "reason": "B"},
				})

				return []map[string]any{first, commandB()}
			},
		},
		{
			name: "changes when only an env reason changes",
			variant: func() []map[string]any {
				second := withPermissions(commandB(), "env", []any{map[string]any{"name": "HOME_DIR", "reason": "Something else"}})

				return []map[string]any{commandA(), second}
			},
		},
		{
			name: "changes when interactive flips on a command",
			variant: func() []map[string]any {
				first := commandA()
				first["interactive"] = true

				return []map[string]any{first, commandB()}
			},
		},
		{
			name: "is stable when only a description changes",
			variant: func() []map[string]any {
				first := commandA()
				first["description"] = "A completely different description"

				return []map[string]any{first, commandB()}
			},
			wantSame: true,
		},
		{
			name: "is stable when only a timeout changes",
			variant: func() []map[string]any {
				first := commandA()
				first["timeout"] = "45s"

				return []map[string]any{first, commandB()}
			},
			wantSame: true,
		},
		{
			name: "is stable when only flags or output change",
			variant: func() []map[string]any {
				first := commandA()
				first["flags"] = []any{map[string]any{"name": "verbose", "type": "bool", "description": "Be chatty"}}
				first["output"] = map[string]any{"json": true}

				return []map[string]any{first, commandB()}
			},
			wantSame: true,
		},
		{
			name: "is stable when flags gain a default, an enum or required",
			variant: func() []map[string]any {
				first := commandA()
				first["flags"] = []any{
					map[string]any{"name": "format", "type": "string", "description": "Format", "default": "table", "enum": []any{"table", "json"}},
					map[string]any{"name": "limit", "type": "int", "description": "Limit", "required": true},
				}

				return []map[string]any{first, commandB()}
			},
			wantSame: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := hashOf(t, test.variant()...)

			if test.wantSame {
				assert.Equal(t, baseHash, got)
			} else {
				assert.NotEqual(t, baseHash, got)
			}
		})
	}

	t.Run("is stable when commands with nested names are reordered", func(t *testing.T) {
		named := func(name string, interactive bool) map[string]any {
			return map[string]any{"name": name, "description": "Command", "interactive": interactive}
		}

		scan, secrets, deep := named("scan", false), named("scan secrets", true), named("scan secrets deep", false)

		want := hashOf(t, scan, secrets, deep)

		assert.Equal(t, want, hashOf(t, deep, secrets, scan))
		assert.Equal(t, want, hashOf(t, secrets, deep, scan))
	})

	t.Run("changes when interactive flips on a nested command", func(t *testing.T) {
		nested := func(interactive bool) string {
			return hashOf(t,
				map[string]any{"name": "scan", "description": "Scan"},
				map[string]any{"name": "scan secrets", "description": "Secrets", "interactive": interactive},
			)
		}

		assert.NotEqual(t, nested(false), nested(true))
	})

	t.Run("is stable when commands with different interactive values are reordered", func(t *testing.T) {
		interactive := commandA()
		interactive["interactive"] = true

		assert.Equal(t, hashOf(t, interactive, commandB()), hashOf(t, commandB(), interactive))
	})

	t.Run("changes when interactive flips on a command without permissions", func(t *testing.T) {
		plain := func(interactive bool) string {
			return hashOf(t, map[string]any{"name": "plain", "description": "Plain", "interactive": interactive})
		}

		assert.NotEqual(t, plain(false), plain(true))
	})

	t.Run("is stable when exit codes are added, changed or removed", func(t *testing.T) {
		withCodes := func(codes any) string {
			return parseMutated(t, setCommand(codes, "exitCodes")).PermissionsHash()
		}
		withoutCodes := parseMutated(t, removeCommand("exitCodes")).PermissionsHash()

		assert.Equal(t, goldenPermissionsHash, withCodes([]any{exitCodeOf(1, "Findings at or above the threshold"), exitCodeOf(3, "A source was denied with --strict")}))
		assert.Equal(t, withoutCodes, withCodes([]any{exitCodeOf(7, "Something else")}))
		assert.Equal(t, withoutCodes, goldenPermissionsHash)
	})

	t.Run("is stable when only the plugin version changes", func(t *testing.T) {
		manifest := parseMutated(t, combine(setValue("9.9.9", "version"), setValue([]any{commandA(), commandB()}, "commands")))

		assert.Equal(t, baseHash, manifest.PermissionsHash())
	})

	t.Run("secrets", func(t *testing.T) {
		withSecrets := func(secrets ...any) string {
			return hashOf(t, withPermissions(commandA(), "secrets", secrets), commandB())
		}

		oneSecret := withSecrets(secretEntry("$.token_encryption.encryption_key"))

		t.Run("changes when a secret is added", func(t *testing.T) {
			assert.NotEqual(t, baseHash, oneSecret)
		})

		t.Run("changes when only the reason of a secret changes", func(t *testing.T) {
			got := withSecrets(map[string]any{"path": "$.token_encryption.encryption_key", "reason": "Another reason"})

			assert.NotEqual(t, oneSecret, got)
		})

		t.Run("changes when only the path of a secret changes", func(t *testing.T) {
			got := withSecrets(map[string]any{"path": "$.token_encryption.other_key", "reason": "Needed for $.token_encryption.encryption_key"})

			assert.NotEqual(t, oneSecret, got)
		})

		t.Run("changes when a second secret is added", func(t *testing.T) {
			got := withSecrets(secretEntry("$.token_encryption.encryption_key"), secretEntry("$.other"))

			assert.NotEqual(t, oneSecret, got)
		})

		t.Run("is stable when the secrets of a command are listed in another order", func(t *testing.T) {
			first := withSecrets(secretEntry("$.other"), secretEntry("$.token_encryption.encryption_key"))
			second := withSecrets(secretEntry("$.token_encryption.encryption_key"), secretEntry("$.other"))

			assert.Equal(t, first, second)
		})

		t.Run("is stable when commands with secrets are reordered or repeat a secret", func(t *testing.T) {
			first := withPermissions(commandA(), "secrets", []any{secretEntry("$.shared"), secretEntry("$.a")})
			second := withPermissions(commandB(), "secrets", []any{secretEntry("$.shared")})
			third := withPermissions(commandB(), "secrets", []any{secretEntry("$.a"), secretEntry("$.shared")})

			assert.Equal(t, hashOf(t, first, second), hashOf(t, second, first))
			assert.Equal(t, hashOf(t, first, second), hashOf(t, commandA(), third))
		})

		t.Run("writes the secrets between env and commands", func(t *testing.T) {
			manifest := &Manifest{Commands: []Command{{
				Name: "alpha",
				Permissions: &Permissions{Secrets: []SecretPermission{
					{Path: "$.b", Reason: "B"},
					{Path: "$.a", Reason: "A"},
				}},
			}}}

			want := sha256.Sum256([]byte(`{"scopes":[],"hosts":[],"files":[],"env":[],` +
				`"secrets":[{"path":"$.a","reason":"A"},{"path":"$.b","reason":"B"}],` +
				`"commands":[{"name":"alpha","interactive":false}]}`))
			assert.Equal(t, hashPrefix+hex.EncodeToString(want[:]), manifest.PermissionsHash())
		})

		t.Run("keeps the golden hash when the secrets list is empty", func(t *testing.T) {
			manifest := parseMutated(t, setCommand([]any{}, "permissions", "secrets"))

			assert.Equal(t, goldenPermissionsHash, manifest.PermissionsHash())
		})
	})

	t.Run("hashes only the command entries when there are no permissions", func(t *testing.T) {
		manifest := parseMutated(t, removeCommand("permissions"))

		want := sha256.Sum256([]byte(`{"scopes":[],"hosts":[],"files":[],"env":[],"commands":[{"name":"checkmate","interactive":false}]}`))
		assert.Equal(t, hashPrefix+hex.EncodeToString(want[:]), manifest.PermissionsHash())
	})
}

// trickyStrings are strings that need escaping, or that encoding/json treats
// specially.
var trickyStrings = []string{
	"",
	"plain text",
	`say "hi"`,
	`back\slash`,
	"<b> & more",
	"tab\tnew\nline\rreturn",
	"backspace\bform\ffeed",
	"control\x00\x01\x1f",
	"delete\x7f",
	"c1 controls\u0080\u009b\u009f",
	"unicode é世界😀",
	"separators\u2028\u2029",
}

func TestAppendJSONString(t *testing.T) {
	for i, value := range trickyStrings {
		t.Run(fmt.Sprintf("matches encoding/json for string %d", i), func(t *testing.T) {
			assert.Equal(t, string(encodeWithoutHTMLEscaping(t, value)), string(appendJSONString(nil, value)))
		})
	}

	// The consent hash needs one form for invalid UTF-8 that does not depend on
	// the Go version: every bad byte is the escape \ufffd. Go 1.27 writes the
	// replacement character itself in encoding/json, so this is not compared to it.
	t.Run("escapes every invalid byte as the replacement character", func(t *testing.T) {
		assert.Equal(t, `"invalid utf8 \ufffd\ufffd end"`, string(appendJSONString(nil, "invalid utf8 \xff\xfe end")))
	})
}

func TestConsentHash_Unlimited(t *testing.T) {
	sum := func(document string) string {
		digest := sha256.Sum256([]byte(document))

		return "sha256:" + hex.EncodeToString(digest[:])
	}

	const prefix = `{"scopes":[],"hosts":[],"files":[],"env":[],"commands":[`

	empty := Permissions{Scopes: []ScopePermission{}, Hosts: []HostPermission{}, Files: []FilePermission{}, Env: []EnvPermission{}}

	t.Run("a command that is not unlimited keeps the shape of the hash before the key existed", func(t *testing.T) {
		got := ConsentHash(empty, []ConsentCommand{{Name: "run"}, {Name: "scan", Interactive: true}})

		assert.Equal(t, sum(prefix+`{"name":"run","interactive":false},{"name":"scan","interactive":true}]}`), got)
	})

	t.Run("an unlimited command writes the key after the interactive value", func(t *testing.T) {
		got := ConsentHash(empty, []ConsentCommand{{Name: "run", Unlimited: true}, {Name: "scan", Interactive: true, Unlimited: true}})

		assert.Equal(t, sum(prefix+`{"name":"run","interactive":false,"unlimited":true},{"name":"scan","interactive":true,"unlimited":true}]}`), got)
	})

	t.Run("unlimited changes the hash", func(t *testing.T) {
		limited := ConsentHash(empty, []ConsentCommand{{Name: "run"}})
		unlimited := ConsentHash(empty, []ConsentCommand{{Name: "run", Unlimited: true}})

		assert.NotEqual(t, limited, unlimited)
	})
}

func TestManifest_PermissionsHash_TimeoutNone(t *testing.T) {
	plain, err := ParseManifest(readValidManifest(t))
	require.NoError(t, err)

	assert.Equal(t, goldenPermissionsHash, plain.PermissionsHash(), "an existing manifest keeps its hash")

	withTimeout := parseMutated(t, setCommand("45s", "timeout"))
	assert.Equal(t, goldenPermissionsHash, withTimeout.PermissionsHash(), "a duration is still not part of the hash")

	unlimited := parseMutated(t, setCommand(TimeoutNone, "timeout"))
	assert.NotEqual(t, goldenPermissionsHash, unlimited.PermissionsHash(), "none is part of the hash")
	assert.True(t, unlimited.Commands[0].Unlimited())
	assert.True(t, unlimited.ConsentCommands()[0].Unlimited)
	assert.False(t, plain.Commands[0].Unlimited())
}

func TestManifest_PermissionsHash_IgnoresAgentMode(t *testing.T) {
	for _, agentMode := range []bool{true, false} {
		manifest := parseMutated(t, setCommand(agentMode, "output", "agentMode"))

		assert.Equal(t, agentMode, manifest.Commands[0].Output.AgentMode)
		assert.Equal(t, goldenPermissionsHash, manifest.PermissionsHash(), "output.agentMode is not part of the consent hash")
	}
}

func TestManifest_PermissionsHash_MatchesEncodingJSON(t *testing.T) {
	manifest := &Manifest{
		Commands: []Command{
			{Name: "beta", Interactive: true},
			{
				Name: "alpha",
				Permissions: &Permissions{
					Scopes: []ScopePermission{
						{Name: "read:clients", Reason: trickyStrings[2], Optional: true},
						{Name: "read:users", Reason: trickyStrings[9]},
					},
					Hosts: []HostPermission{{Host: "example.com", Reason: trickyStrings[4]}},
					Files: []FilePermission{{Path: trickyStrings[10], Access: FileAccessWrite, Reason: trickyStrings[9]}},
					Env:   []EnvPermission{{Name: "HOME", Reason: trickyStrings[6]}},
				},
			},
		},
	}

	type interactiveCommand struct {
		Name        string `json:"name"`
		Interactive bool   `json:"interactive"`
	}

	// Unlike ScopePermission, the reference writes optional even when it is false.
	type consentScope struct {
		Name     string `json:"name"`
		Reason   string `json:"reason"`
		Optional bool   `json:"optional"`
	}

	union := manifest.Permissions()

	scopes := make([]consentScope, 0, len(union.Scopes))
	for _, scope := range union.Scopes {
		scopes = append(scopes, consentScope(scope))
	}

	reference := struct {
		Scopes   []consentScope       `json:"scopes"`
		Hosts    []HostPermission     `json:"hosts"`
		Files    []FilePermission     `json:"files"`
		Env      []EnvPermission      `json:"env"`
		Commands []interactiveCommand `json:"commands"`
	}{
		Scopes:   scopes,
		Hosts:    union.Hosts,
		Files:    union.Files,
		Env:      union.Env,
		Commands: []interactiveCommand{{Name: "alpha"}, {Name: "beta", Interactive: true}},
	}

	sum := sha256.Sum256(encodeWithoutHTMLEscaping(t, reference))

	assert.Equal(t, hashPrefix+hex.EncodeToString(sum[:]), manifest.PermissionsHash())
}

func TestManifest_PermissionsHash_Vectors(t *testing.T) {
	data, err := os.ReadFile("testdata/consent-hash-vectors.json")
	require.NoError(t, err)

	var file struct {
		Description string `json:"description"`
		Vectors     []struct {
			Name     string    `json:"name"`
			Commands []Command `json:"commands"`
			Hash     string    `json:"hash"`
		} `json:"vectors"`
	}
	require.NoError(t, json.Unmarshal(data, &file))

	assert.NotEmpty(t, file.Description)
	require.GreaterOrEqual(t, len(file.Vectors), 5)

	hashes := make(map[string]string, len(file.Vectors))

	for _, vector := range file.Vectors {
		t.Run(vector.Name, func(t *testing.T) {
			manifest := &Manifest{Commands: vector.Commands}

			assert.Equal(t, vector.Hash, manifest.PermissionsHash())
		})

		assert.NotContains(t, hashes, vector.Hash, "vectors %q and %q have the same hash", hashes[vector.Hash], vector.Name)
		hashes[vector.Hash] = vector.Name
	}

	t.Run("includes the golden hash of the example manifest", func(t *testing.T) {
		assert.Contains(t, hashes, goldenPermissionsHash)
	})
}
