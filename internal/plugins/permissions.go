package plugins

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"unicode/utf8"
)

const hashPrefix = "sha256:"

// Permissions lists what a plugin command asks the user to allow.
//
// In the union returned by Manifest.Permissions, two commands that declare the
// same scope name with a different reason or optional value keep one entry
// each. Code that decides which scopes to request treats a name as required
// when any entry for it is not optional.
type Permissions struct {
	Scopes []ScopePermission `json:"scopes"`
	Hosts  []HostPermission  `json:"hosts"`
	Files  []FilePermission  `json:"files"`
	Env    []EnvPermission   `json:"env"`

	// Secrets is experimental. It lists response fields that a command asks to
	// keep, which the plugin proxy removes as secret. The proxy keeps those
	// fields only for a run of the command that declares them. Unlike the other
	// lists, it is nil in the union when no command asks for a secret, so
	// records and manifests without secrets stay the same.
	Secrets []SecretPermission `json:"secrets,omitempty"`
}

// ScopePermission asks for a Management API scope. An optional scope is one
// that the plugin can work without, so a missing grant is not an error.
type ScopePermission struct {
	Name     string `json:"name"`
	Reason   string `json:"reason"`
	Optional bool   `json:"optional,omitempty"`
}

// HostPermission asks to contact a host.
type HostPermission struct {
	Host   string `json:"host"`
	Reason string `json:"reason"`
}

// FilePermission asks to read or write a file system location.
type FilePermission struct {
	Path   string     `json:"path"`
	Access FileAccess `json:"access"`
	Reason string     `json:"reason"`
}

// EnvPermission asks to read an environment variable.
type EnvPermission struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// SecretPermission asks to keep a response field that the plugin proxy removes
// as secret. Path is a secret path pattern ($ root, .name member, [*] array
// item, ..name member at any depth below the step before it), the same grammar
// as secretFields.paths of the registry index. Reason says why the plugin needs
// the value, and the consent screen shows it.
type SecretPermission struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Permissions returns the normalized union of the permissions requested by all
// commands, as NormalizePermissions returns it.
func (m *Manifest) Permissions() Permissions {
	var union Permissions

	for _, command := range m.Commands {
		if command.Permissions == nil {
			continue
		}

		union.Scopes = append(union.Scopes, command.Permissions.Scopes...)
		union.Hosts = append(union.Hosts, command.Permissions.Hosts...)
		union.Files = append(union.Files, command.Permissions.Files...)
		union.Env = append(union.Env, command.Permissions.Env...)
		union.Secrets = append(union.Secrets, command.Permissions.Secrets...)
	}

	return NormalizePermissions(union)
}

// NormalizePermissions returns a copy of the permissions in the form that the
// consent hash is calculated from. Scopes are sorted by name, then reason, then
// optional (false before true), hosts by host and then reason, files by path,
// access and reason, and env by name and then reason. Strings are compared byte
// by byte in their UTF-8 form, which is how Go compares strings. That is not the
// UTF-16 code unit order that JavaScript uses by default, so another
// implementation has to sort by UTF-8 bytes, or by code point, which gives the
// same order. Secrets are sorted by path and then reason. Exact duplicates are
// dropped, and no slice is ever nil, except Secrets, which is nil when there is
// no secret.
func NormalizePermissions(permissions Permissions) Permissions {
	normalized := Permissions{
		Scopes: append([]ScopePermission{}, permissions.Scopes...),
		Hosts:  append([]HostPermission{}, permissions.Hosts...),
		Files:  append([]FilePermission{}, permissions.Files...),
		Env:    append([]EnvPermission{}, permissions.Env...),
	}

	normalized.Secrets = append([]SecretPermission(nil), permissions.Secrets...)

	normalized.Scopes = sortedUnique(normalized.Scopes, func(a, b ScopePermission) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Reason, b.Reason), compareBool(a.Optional, b.Optional))
	})
	normalized.Hosts = sortedUnique(normalized.Hosts, func(a, b HostPermission) int {
		return cmp.Or(cmp.Compare(a.Host, b.Host), cmp.Compare(a.Reason, b.Reason))
	})
	normalized.Files = sortedUnique(normalized.Files, func(a, b FilePermission) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Access, b.Access), cmp.Compare(a.Reason, b.Reason))
	})
	normalized.Env = sortedUnique(normalized.Env, func(a, b EnvPermission) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Reason, b.Reason))
	})
	normalized.Secrets = sortedUnique(normalized.Secrets, func(a, b SecretPermission) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Reason, b.Reason))
	})

	if len(normalized.Secrets) == 0 {
		normalized.Secrets = nil
	}

	return normalized
}

// compareBool orders false before true.
func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	default:
		return 1
	}
}

// sortedUnique sorts items with compare and drops adjacent duplicates.
func sortedUnique[T comparable](items []T, compare func(a, b T) int) []T {
	slices.SortFunc(items, compare)

	return slices.Compact(items)
}

// ConsentCommand is the per-command part of the consent hash. Unlimited is true
// for a command whose timeout is TimeoutNone, and is left out of the JSON when
// it is false.
//
// It deliberately has no field for output.agentMode. The hash says what a
// plugin can touch, and agentMode only says whether the plugin may be run in
// agent mode, which the user chose when they turned that mode on. A plugin
// that turns agentMode on in an update reaches nothing new, so it does not ask
// for consent again.
type ConsentCommand struct {
	Name        string `json:"name"`
	Interactive bool   `json:"interactive"`
	Unlimited   bool   `json:"unlimited,omitempty"`
}

// PermissionsHash returns the consent hash of the manifest. It is ConsentHash
// applied to the permissions union returned by Permissions and to the name,
// interactive value and unlimited value of every command. Like ConsentHash, it
// does not cover output.agentMode, so flipping that value never changes it.
func (m *Manifest) PermissionsHash() string {
	return ConsentHash(m.Permissions(), m.ConsentCommands())
}

// ConsentCommands returns the name, interactive value and unlimited value of
// every command of the manifest, in the order of the manifest.
func (m *Manifest) ConsentCommands() []ConsentCommand {
	commands := make([]ConsentCommand, 0, len(m.Commands))
	for _, command := range m.Commands {
		commands = append(commands, ConsentCommand{Name: command.Name, Interactive: command.Interactive, Unlimited: command.Unlimited()})
	}

	return commands
}

// ConsentHash returns "sha256:" followed by the lowercase hex SHA-256 of the
// canonical JSON of the consent document for the given permissions and
// commands.
//
// The consent document is the permissions, followed by one entry per command
// holding the command name, its interactive value and, for a command that may run
// with no time limit, its unlimited value, sorted by command name so
// that the order of the commands does not matter. The permissions are hashed as
// given, so they must already be normalized the way Manifest.Permissions
// returns them, with every list sorted and free of duplicates. Every list, and
// the commands, is sorted by the byte order of the UTF-8 form of the strings (Go
// string comparison), not by UTF-16 code units, so U+E000 sorts before U+10000
// here and after it in JavaScript. The canonical JSON has no whitespace, no HTML
// escaping, and this fixed shape:
//
//	{"scopes":[{"name":..,"reason":..,"optional":..}],
//	 "hosts":[{"host":..,"reason":..}],
//	 "files":[{"path":..,"access":..,"reason":..}],
//	 "env":[{"name":..,"reason":..}],
//	 "secrets":[{"path":..,"reason":..}],
//	 "commands":[{"name":..,"interactive":..,"unlimited":true}]}
//
// The "unlimited" key of a command is written only when the command may run with
// no time limit, which is a timeout of "none". It is left out otherwise, so the
// hash of every manifest without such a command, and every approval and record
// made before the key existed, stays the same.
//
// The "secrets" key is written only when at least one command asks for a secret.
// It is left out otherwise, so the hash of a manifest without secrets, and every
// approval and record made before the key existed, stays the same. Every scope
// is written with all three keys in that order, and optional is always written,
// as true or false. Reasons are part of the hash on purpose, so
// a changed reason produces a new hash and asks the user for consent again. The
// same goes for flipping the optional value of a scope and the interactive value
// of any command. Everything else, such as descriptions, flags, output settings
// and the plugin version, is not part of the hash. Timeouts are not part of it
// either, except that the value "none" is, as the unlimited value of its command.
//
// The output setting agentMode is left out of the hash on purpose, and a change
// to it must stay that way. The hash records what a plugin can reach: the
// scopes, hosts, files, environment variables and secrets, and whether a
// command asks questions or runs without a time limit. The setting only decides
// whether the plugin may be launched while the CLI is in agent mode, and the
// user chose that mode for the session. Putting it in the hash would only add
// a consent prompt for an update that can reach nothing new, and would change
// the hash of every approval that exists today.
//
// The JSON is written by hand rather than by encoding/json. That keeps the hash
// free of an error path, and keeps it from depending on the encoding rules of
// the Go version that built the CLI. The string escaping matches what
// encoding/json writes with HTML escaping turned off.
func ConsentHash(union Permissions, commands []ConsentCommand) string {
	commands = slices.SortedFunc(slices.Values(commands), func(a, b ConsentCommand) int {
		return cmp.Compare(a.Name, b.Name)
	})

	document := []byte(`{"scopes":`)
	document = appendList(document, union.Scopes, func(dst []byte, scope ScopePermission) []byte {
		dst = append(dst, `{"name":`...)
		dst = appendJSONString(dst, scope.Name)
		dst = append(dst, `,"reason":`...)
		dst = appendJSONString(dst, scope.Reason)
		dst = append(dst, `,"optional":`...)
		dst = strconv.AppendBool(dst, scope.Optional)

		return append(dst, '}')
	})
	document = append(document, `,"hosts":`...)
	document = appendList(document, union.Hosts, func(dst []byte, host HostPermission) []byte {
		return appendObject(dst, "host", host.Host, "reason", host.Reason)
	})
	document = append(document, `,"files":`...)
	document = appendList(document, union.Files, func(dst []byte, file FilePermission) []byte {
		return appendObject(dst, "path", file.Path, "access", string(file.Access), "reason", file.Reason)
	})
	document = append(document, `,"env":`...)
	document = appendList(document, union.Env, func(dst []byte, env EnvPermission) []byte {
		return appendObject(dst, "name", env.Name, "reason", env.Reason)
	})
	if len(union.Secrets) > 0 {
		document = append(document, `,"secrets":`...)
		document = appendList(document, union.Secrets, func(dst []byte, secret SecretPermission) []byte {
			return appendObject(dst, "path", secret.Path, "reason", secret.Reason)
		})
	}

	document = append(document, `,"commands":`...)
	document = appendList(document, commands, func(dst []byte, command ConsentCommand) []byte {
		dst = append(dst, `{"name":`...)
		dst = appendJSONString(dst, command.Name)
		dst = append(dst, `,"interactive":`...)
		dst = strconv.AppendBool(dst, command.Interactive)

		if command.Unlimited {
			dst = append(dst, `,"unlimited":true`...)
		}

		return append(dst, '}')
	})
	document = append(document, '}')

	sum := sha256.Sum256(document)

	return hashPrefix + hex.EncodeToString(sum[:])
}

// appendList appends items as a JSON array, using appendItem for each one.
func appendList[T any](dst []byte, items []T, appendItem func(dst []byte, item T) []byte) []byte {
	dst = append(dst, '[')
	for i, item := range items {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = appendItem(dst, item)
	}

	return append(dst, ']')
}

// appendObject appends a JSON object with string values from alternating keys
// and values.
func appendObject(dst []byte, keysAndValues ...string) []byte {
	dst = append(dst, '{')
	for i := 0; i < len(keysAndValues); i += 2 {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = appendJSONString(dst, keysAndValues[i])
		dst = append(dst, ':')
		dst = appendJSONString(dst, keysAndValues[i+1])
	}

	return append(dst, '}')
}

const hexDigits = "0123456789abcdef"

// appendJSONString appends s as a JSON string. It escapes exactly what
// encoding/json escapes when HTML escaping is turned off, which is quotes,
// backslashes, control characters, the line and paragraph separators U+2028 and
// U+2029, and bytes that are not valid UTF-8.
//
// It handles every string so that PermissionsHash works on a Manifest that was
// not built by ParseManifest. A manifest that passed validation never contains
// the characters that other JSON encoders write differently, such as control
// characters, DEL and the separators U+2028 and U+2029, because the schema
// rejects them in every field that feeds the hash.
func appendJSONString(dst []byte, s string) []byte {
	dst = append(dst, '"')

	for i := 0; i < len(s); {
		b := s[i]

		if b < utf8.RuneSelf {
			switch b {
			case '"', '\\':
				dst = append(dst, '\\', b)
			case '\b':
				dst = append(dst, '\\', 'b')
			case '\f':
				dst = append(dst, '\\', 'f')
			case '\n':
				dst = append(dst, '\\', 'n')
			case '\r':
				dst = append(dst, '\\', 'r')
			case '\t':
				dst = append(dst, '\\', 't')
			default:
				if b < 0x20 {
					dst = append(dst, '\\', 'u', '0', '0', hexDigits[b>>4], hexDigits[b&0xF])
				} else {
					dst = append(dst, b)
				}
			}
			i++

			continue
		}

		r, size := utf8.DecodeRuneInString(s[i:])

		switch {
		case r == utf8.RuneError && size == 1:
			dst = append(dst, `\ufffd`...)
		case r == '\u2028' || r == '\u2029':
			dst = append(dst, '\\', 'u', '2', '0', '2', hexDigits[r&0xF])
		default:
			dst = append(dst, s[i:i+size]...)
		}
		i += size
	}

	return append(dst, '"')
}
