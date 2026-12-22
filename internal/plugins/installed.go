package plugins

import (
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"slices"
	"strings"
)

// ParseInstalledManifest validates data as the plugin.json of an installed
// plugin, for the CLI runtime. It is forward compatible where that is safe, so
// that a plugin built against a slightly newer manifest still runs on an older
// CLI, and it fails closed where it is not.
//
// It behaves as follows:
//   - An apiVersion greater than 1 is rejected with an error saying that the
//     plugin needs a newer auth0 CLI.
//   - An unknown field inside any permissions object, including the entries of
//     the scopes, hosts, files and env lists, is rejected with an error that
//     names the field and says that the plugin needs a newer auth0 CLI. A
//     permission this CLI does not understand must never be silently ignored.
//   - A key that differs from a field this version knows only in letter case,
//     such as "Interactive" for "interactive", is rejected at every level.
//     encoding/json matches keys without regard to case, so such a key would
//     otherwise silently replace the known field.
//   - Unknown fields anywhere else are ignored. The manifest is decoded without
//     rejecting unknown fields, encoded again, and the result goes through
//     ParseManifest, so all of the normal validation still applies to every
//     field this version knows about.
//
// Because the second step validates the manifest as re-encoded, a field that is
// missing or has the wrong type may be reported as an invalid value instead of
// a missing field. When the manifest cannot be decoded at all, the errors of
// ParseManifest are returned instead.
//
// Problems are returned as a *ValidationError.
func ParseInstalledManifest(data []byte) (*Manifest, error) {
	document, err := decodeDocument(data)
	if err != nil {
		return nil, err
	}

	root, ok := document.(map[string]any)
	if !ok {
		return ParseManifest(data)
	}

	if version, ok := root["apiVersion"].(json.Number); ok {
		if number, ok := new(big.Rat).SetString(version.String()); ok && number.IsInt() && number.Cmp(big.NewRat(1, 1)) > 0 {
			return nil, &ValidationError{Errors: []string{fmt.Sprintf(
				"apiVersion: the plugin targets plugin API version %s, which needs a newer auth0 CLI", version,
			)}}
		}
	}

	problems := append(unknownPermissionFields(root), caseCollisions("", root, reflect.TypeFor[Manifest]())...)
	if len(problems) > 0 {
		slices.Sort(problems)

		return nil, &ValidationError{Errors: problems}
	}

	var lenient Manifest
	if err := json.Unmarshal(data, &lenient); err != nil {
		return ParseManifest(data)
	}

	fillMissingPermissionLists(&lenient)

	normalized, err := json.Marshal(lenient)
	if err != nil {
		return nil, fmt.Errorf("failed to encode the plugin manifest: %w", err)
	}

	return ParseManifest(normalized)
}

// fillMissingPermissionLists turns a permission list that the manifest leaves
// out into an empty list. The lists have no omitempty, so a missing one would be
// encoded as null and the schema, which accepts a missing list, would reject
// that null.
func fillMissingPermissionLists(manifest *Manifest) {
	for i := range manifest.Commands {
		permissions := manifest.Commands[i].Permissions
		if permissions == nil {
			continue
		}

		if permissions.Scopes == nil {
			permissions.Scopes = []ScopePermission{}
		}

		if permissions.Hosts == nil {
			permissions.Hosts = []HostPermission{}
		}

		if permissions.Files == nil {
			permissions.Files = []FilePermission{}
		}

		if permissions.Env == nil {
			permissions.Env = []EnvPermission{}
		}
	}
}

// jsonFieldNames returns the JSON field names of a struct type.
func jsonFieldNames(structType reflect.Type) map[string]bool {
	names := make(map[string]bool, structType.NumField())

	for field := range structType.Fields() {
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name != "" && name != "-" {
			names[name] = true
		}
	}

	return names
}

// unknownKeys reports every key of object that is not in known.
func unknownKeys(path string, object map[string]any, known map[string]bool) []string {
	var problems []string

	for key := range object {
		if !known[key] {
			problems = append(problems, fmt.Sprintf("%s.%s: unknown permission field, the plugin needs a newer auth0 CLI", path, key))
		}
	}

	return problems
}

// unknownPermissionFields reports every field this version does not know inside
// the permissions of any command, including the entries of the scopes, hosts,
// files and env lists. The document is the manifest decoded into generic
// values. The problems are sorted so that the result does not depend on map
// order.
func unknownPermissionFields(root map[string]any) []string {
	permissionFields := jsonFieldNames(reflect.TypeFor[Permissions]())
	entryFields := map[string]map[string]bool{
		"scopes":  jsonFieldNames(reflect.TypeFor[ScopePermission]()),
		"hosts":   jsonFieldNames(reflect.TypeFor[HostPermission]()),
		"files":   jsonFieldNames(reflect.TypeFor[FilePermission]()),
		"env":     jsonFieldNames(reflect.TypeFor[EnvPermission]()),
		"secrets": jsonFieldNames(reflect.TypeFor[SecretPermission]()),
	}

	var problems []string

	// The lenient decode matches keys case-insensitively, so the lookups here
	// must as well. Otherwise a key such as "Permissions" would skip this check
	// and still be decoded.
	for _, commandList := range valuesIgnoringCase(root, "commands") {
		commands, _ := commandList.([]any)
		for i, item := range commands {
			command, ok := item.(map[string]any)
			if !ok {
				continue
			}

			for _, value := range valuesIgnoringCase(command, "permissions") {
				permissions, ok := value.(map[string]any)
				if !ok {
					continue
				}

				permissionsPath := itemPath("", "commands", i) + ".permissions"
				problems = append(problems, unknownKeys(permissionsPath, permissions, permissionFields)...)

				for list, fields := range entryFields {
					entries, _ := permissions[list].([]any)
					for j, entry := range entries {
						if object, ok := entry.(map[string]any); ok {
							problems = append(problems, unknownKeys(itemPath(permissionsPath, list, j), object, fields)...)
						}
					}
				}
			}
		}
	}

	slices.Sort(problems)

	return problems
}

// caseCollisions reports every key of value that matches a field of the Go type
// t only when case is ignored, at every level of the document. A key that
// matches no field in any case is not reported, so a field that a newer version
// adds is still ignored. The value is the manifest decoded into generic values,
// and path is the path of value, which is empty for the manifest root. The
// problems are not sorted.
func caseCollisions(path string, value any, t reflect.Type) []string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	var problems []string

	switch t.Kind() {
	case reflect.Slice:
		items, _ := value.([]any)
		for i, item := range items {
			problems = append(problems, caseCollisions(fmt.Sprintf("%s[%d]", path, i), item, t.Elem())...)
		}
	case reflect.Struct:
		object, _ := value.(map[string]any)
		fields := make(map[string]reflect.Type, t.NumField())

		for field := range t.Fields() {
			if name, _, _ := strings.Cut(field.Tag.Get("json"), ","); name != "" && name != "-" {
				fields[name] = field.Type
			}
		}

		for key, item := range object {
			keyPath := key
			if path != "" {
				keyPath = path + "." + key
			}

			if fieldType, exact := fields[key]; exact {
				problems = append(problems, caseCollisions(keyPath, item, fieldType)...)
				continue
			}

			for name := range fields {
				if strings.EqualFold(key, name) {
					problems = append(problems, fmt.Sprintf("%s: the field name differs from %q only in letter case, write it exactly as %q", keyPath, name, name))
				}
			}
		}
	default:
	}

	return problems
}

// valuesIgnoringCase returns the values of every key of object that equals name
// when case is ignored.
func valuesIgnoringCase(object map[string]any, name string) []any {
	var values []any

	for key, value := range object {
		if strings.EqualFold(key, name) {
			values = append(values, value)
		}
	}

	return values
}
