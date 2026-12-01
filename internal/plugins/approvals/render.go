package approvals

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/auth0/auth0-cli/internal/plugins"
)

const (
	// The width of the label column of the screen.
	labelWidth = 12

	// The width of what comes before the value of a row: the indent of two columns,
	// the label column and the space after it.
	indentWidth = 2 + labelWidth + 1

	// The most columns that a line of the exact scopes takes.
	maxLineWidth = 80

	// The most runes of one value from a manifest that the screen shows.
	maxValueRunes = 200

	// The line that tells the person what the CLI does not check.
	notEnforced = "Each command runs with only the permissions it needs. Hosts and files are declared by the publisher and are not enforced by the CLI."
)

// screen builds a consent screen.
type screen struct {
	text strings.Builder

	// How many rows were added.
	rows int
}

// row adds one line with a label and a value. The value is cleaned so that text
// from a manifest cannot move the cursor or rewrite earlier lines.
func (s *screen) row(label, value string) {
	fmt.Fprintf(&s.text, "  %-*s %s\n", labelWidth, label, plugins.SafeText(value))

	s.rows++
}

// wrapped adds the rows of a list of items that are shown as they are, with the
// label on the first row only. The items are separated by commas and the list
// wraps between two items, so that a line takes at most maxLineWidth columns and
// no item is split. An item that is wider than a line is alone on its line.
func (s *screen) wrapped(label string, items []string) {
	width := maxLineWidth - indentWidth

	var line string

	for n, item := range items {
		item = plugins.SafeText(item)
		if n < len(items)-1 {
			item += ","
		}

		switch {
		case line == "":
			line = item
		case utf8.RuneCountInString(line)+1+utf8.RuneCountInString(item) <= width:
			line += " " + item
		default:
			s.row(label, line)

			label, line = "", item
		}
	}

	if line != "" {
		s.row(label, line)
	}
}

// pairs adds one row for each pair, with the label on the first row only and
// the reasons aligned.
func (s *screen) pairs(label string, items [][2]string) {
	names := make([]string, len(items))
	width := 0

	for n, item := range items {
		names[n] = plugins.SafeText(item[0])
		width = max(width, utf8.RuneCountInString(names[n]))
	}

	for n, item := range items {
		if n > 0 {
			label = ""
		}

		s.row(label, fmt.Sprintf("%-*s    %s", width, names[n], item[1]))
	}
}

// render returns the screen for the request, which is the screen of an update
// when the plugin is installed already and the first screen otherwise.
func render(tenant string, req Request) string {
	if req.Old != nil {
		return renderChange(tenant, req)
	}

	return renderFirst(tenant, req)
}

// exactScopes returns the scope names as the exact scopes block shows them, each
// name once and in order. A name that is optional in every entry has " (optional)"
// after it.
func exactScopes(scopes []plugins.ScopePermission) []string {
	var names []string

	for _, scope := range scopes {
		if n := slices.IndexFunc(names, func(name string) bool { return strings.TrimSuffix(name, optionalMark) == scope.Name }); n >= 0 {
			if !scope.Optional {
				names[n] = scope.Name
			}

			continue
		}

		if scope.Optional {
			names = append(names, scope.Name+optionalMark)
		} else {
			names = append(names, scope.Name)
		}
	}

	return names
}

// optionalMark follows the name of a scope that is optional in the exact scopes.
const optionalMark = " (optional)"

// secretKey returns the key that two secret paths share when they are the same
// path. The proxy matches the names of a path with strings.EqualFold, so the key
// replaces every letter with the smallest letter that is equal to it when case is
// ignored, as the proxy does for the names it removes anywhere. Two paths get the
// same key exactly when the proxy treats them as the same path, which
// strings.ToLower does not do for letters such as the dotted capital I and the
// long s.
func secretKey(path string) string {
	return strings.Map(func(r rune) rune {
		smallest := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			smallest = min(smallest, next)
		}

		return smallest
	}, path)
}

// secretPathText cleans a secret path for the screen. Unlike freeText it never
// cuts the path, because the person has to see all of the field they allow, and
// a manifest already limits a path to 300 characters.
func secretPathText(path string) string {
	return strings.Join(strings.Fields(plugins.SafeText(path)), " ")
}

// secretPathChanges returns the secret paths that an update adds and removes,
// compared by secretKey, and nil for a first approval.
func secretPathChanges(req Request) (added, removed []string) {
	if req.Old == nil {
		return nil, nil
	}

	added, removed, _ = diffBy(secretPaths(plugins.NormalizePermissions(*req.Old).Secrets), secretPaths(plugins.NormalizePermissions(req.New).Secrets), secretKey)

	return added, removed
}

// exactShowsSecrets reports whether the exact view of the request lists secret
// paths: all of them on a first screen, and the added and removed ones on the
// screen of an update.
func exactShowsSecrets(req Request) bool {
	if req.Old == nil {
		return len(req.New.Secrets) > 0
	}

	added, removed := secretPathChanges(req)

	return len(added)+len(removed) > 0
}

// secretPaths returns the secret paths as the exact view shows them, each path
// once and in order. A path that differs from an earlier one only in case is the
// same path.
func secretPaths(secrets []plugins.SecretPermission) []string {
	var paths []string

	seen := map[string]bool{}

	for _, secret := range secrets {
		if key := secretKey(secret.Path); !seen[key] {
			seen[key] = true

			paths = append(paths, secretPathText(secret.Path))
		}
	}

	return paths
}

// secretItems returns the paths as items of the added and removed rows of the
// exact view, each one named so that it is not taken for a scope.
func secretItems(paths []string) []string {
	items := make([]string, len(paths))
	for n, path := range paths {
		items[n] = secretItemPrefix + path
	}

	return items
}

// secretItemPrefix names a secret path in the added and removed rows of the exact
// view, which also list scopes. The labels are too narrow to carry the name.
const secretItemPrefix = "secret field "

// renderExactScopes returns the block that shows the scopes and the secret paths
// as they are, for the person who wants to see them without the reasons: all of
// them on a first screen, and the ones that were added and removed on the screen
// of an update, where the secret paths come first, in rows of their own, and are
// named. It is set off
// from the lines around it by a blank line before and after, and it is empty
// when there is nothing to show.
func renderExactScopes(req Request) string {
	s := &screen{}
	permissions := plugins.NormalizePermissions(req.New)
	current := exactScopes(permissions.Scopes)

	if req.Old == nil {
		s.wrapped("Secret paths", secretPaths(permissions.Secrets))
		s.wrapped("Exact scopes", current)
	} else {
		old := plugins.NormalizePermissions(*req.Old)

		// A scope whose optional value changed is the same scope, which the rows above
		// show as changed, so it is compared by its name without the optional mark.
		added, removed, _ := diffBy(exactScopes(old.Scopes), current, func(scope string) string { return strings.TrimSuffix(scope, optionalMark) })
		addedPaths, removedPaths := secretPathChanges(req)

		// The secret paths have rows of their own, so that a row never mixes them
		// with scopes.
		for _, group := range []struct {
			label string
			items []string
		}{{"Added", secretItems(addedPaths)}, {"Added", added}, {"Removed", secretItems(removedPaths)}, {"Removed", removed}} {
			if len(group.items) > 0 {
				s.wrapped(group.label, group.items)
			}
		}
	}

	if s.rows == 0 {
		return ""
	}

	return "\n" + s.text.String() + "\n"
}

// addedSecretsHeading introduces the secret fields that an update adds.
const addedSecretsHeading = "This version can read more secret fields, which the CLI otherwise removes from responses:"

// secretsHeading introduces the secret fields on a first screen.
const secretsHeading = "This plugin can read these secret fields, which the CLI otherwise removes from responses:"

// renderFirst returns the screen for permissions that were not approved on the
// tenant before. A plugin that asks for secret fields has them first, set off
// from the rest.
func renderFirst(tenant string, req Request) string {
	s := &screen{}
	permissions := plugins.NormalizePermissions(req.New)

	fmt.Fprintf(&s.text, "This plugin asks to use your Auth0 tenant %s:\n\n", plugins.SafeText(tenant))

	// Secret fields come first because they are experimental and the CLI removes
	// them for every other plugin, so they must not be missed.
	if len(permissions.Secrets) > 0 {
		s.text.WriteString("  " + secretsHeading + "\n")
		s.pairs("Secrets", pairsOf(permissions.Secrets, secretPair))
		s.text.WriteString("\n")
	}

	var regular, fields []plugins.ScopePermission

	for _, scope := range permissions.Scopes {
		if _, found := req.FieldScopes[scope.Name]; found {
			fields = append(fields, scope)
		} else {
			regular = append(regular, scope)
		}
	}

	if len(regular) == 0 {
		s.row("Auth0 API", "none")
	} else {
		s.pairs("Auth0 API", pairsOf(regular, scopePair))
	}

	if len(fields) > 0 {
		s.pairs("More fields", pairsOf(fields, scopePair))
	}

	s.pairs("Hosts", pairsOf(permissions.Hosts, hostPair))
	s.pairs("Files", pairsOf(permissions.Files, filePair))
	s.pairs("Environment", pairsOf(permissions.Env, envPair))

	interactive := "no"
	if slices.ContainsFunc(req.NewCommands, func(c plugins.ConsentCommand) bool { return c.Interactive }) {
		interactive = "yes"
	}

	s.row("Interactive", interactive)

	s.text.WriteString("\n" + notEnforced + "\n\n")

	return s.text.String()
}

// renderChange returns the screen for an update: only what was added, removed
// or changed compared with the permissions of the installed version.
func renderChange(tenant string, req Request) string {
	s := &screen{}

	fmt.Fprintf(&s.text, "%s %s asks for different permissions on tenant %s\n", plugins.SafeText(req.ID), plugins.SafeText(req.Version), plugins.SafeText(tenant))

	// An update that adds secret fields says so before any row, as the first
	// screen does.
	if added, _ := secretPathChanges(req); len(added) > 0 {
		s.text.WriteString("  " + addedSecretsHeading + "\n")
	}

	s.changes(req)

	s.text.WriteString(notEnforced + "\n\n")

	return s.text.String()
}

// showsChange reports whether the screen of an update has anything to show.
func showsChange(req Request) bool {
	s := &screen{}
	s.changes(req)

	return s.rows > 0
}

// changes adds a row for each permission and command that was added, removed or
// changed compared with the installed version.
func (s *screen) changes(req Request) {
	old, current := plugins.NormalizePermissions(*req.Old), plugins.NormalizePermissions(req.New)

	oldSecrets, currentSecrets := alignSecrets(old.Secrets, current.Secrets)

	changeRows(s, "secret field", oldSecrets, currentSecrets, func(p plugins.SecretPermission) string { return secretKey(p.Path) }, secretPair)
	scopeRows(s, old.Scopes, current.Scopes, req.FieldScopes)
	changeRows(s, "host", old.Hosts, current.Hosts, func(h plugins.HostPermission) string { return h.Host }, hostPair)
	changeRows(s, "file", old.Files, current.Files, func(f plugins.FilePermission) string { return f.Path + "\x00" + string(f.Access) }, filePair)
	changeRows(s, "variable", old.Env, current.Env, func(e plugins.EnvPermission) string { return e.Name }, envPair)
	commandRows(s, req.OldCommands, req.NewCommands)
}

// alignSecrets prepares the secret fields of two versions for comparison. The
// entries of one path are joined into one, with their reasons in order, so that
// a path that two commands ask for is one item. A path in both versions takes the
// spelling of the new version, because paths that differ only in case are the
// same path and are not a change.
func alignSecrets(old, current []plugins.SecretPermission) ([]plugins.SecretPermission, []plugins.SecretPermission) {
	old, current = joinSecrets(old), joinSecrets(current)

	spelling := make(map[string]string, len(current))
	for _, secret := range current {
		spelling[secretKey(secret.Path)] = secret.Path
	}

	for n, secret := range old {
		if path, found := spelling[secretKey(secret.Path)]; found {
			old[n].Path = path
		}
	}

	return old, current
}

// joinSecrets returns the secret fields with one entry for each path, where the
// reasons of the entries of a path are sorted and joined with reasonSeparator.
// The separator is a control character, which the schema keeps out of every
// reason, so two different sets of reasons never join to the same text.
func joinSecrets(secrets []plugins.SecretPermission) []plugins.SecretPermission {
	var joined []plugins.SecretPermission

	reasons := map[string][]string{}

	for _, secret := range secrets {
		key := secretKey(secret.Path)
		if _, found := reasons[key]; !found {
			joined = append(joined, secret)
		}

		reasons[key] = append(reasons[key], secret.Reason)
	}

	for n := range joined {
		list := reasons[secretKey(joined[n].Path)]
		slices.Sort(list)
		joined[n].Reason = strings.Join(slices.Compact(list), reasonSeparator)
	}

	return joined
}

// reasonSeparator joins the reasons of one secret path in joinSecrets.
const reasonSeparator = "\x00"

// changeRows adds a row for each item that was added, removed or changed. Two
// items are the same item when they have the same key, and the item changed
// when anything else about it differs.
func changeRows[T comparable](s *screen, kind string, old, current []T, key func(T) string, pair func(T) [2]string) {
	added, removed, changed := diffBy(old, current, key)

	for _, group := range []struct {
		label string
		items []T
	}{{"Added", added}, {"Removed", removed}, {"Changed", changed}} {
		for _, item := range group.items {
			text := pair(item)

			s.row(group.label, strings.TrimSpace(fmt.Sprintf("%s %s    %s", kind, text[0], text[1])))
		}
	}
}

// scopeRows adds a row for each scope that was added or removed. A scope is the
// same scope when its name and reason are the same, so one that changed has a
// different optional value, and its row says which one it is now. A scope in
// fields is called a field scope.
func scopeRows(s *screen, old, current []plugins.ScopePermission, fields map[string]struct{}) {
	kind := func(name string) string {
		if _, found := fields[name]; found {
			return "field scope"
		}

		return "scope"
	}

	added, removed, changed := diffBy(old, current, func(sc plugins.ScopePermission) string { return sc.Name + "\x00" + sc.Reason })

	for _, group := range []struct {
		label string
		items []plugins.ScopePermission
	}{{"Added", added}, {"Removed", removed}} {
		for _, scope := range group.items {
			pair := scopePair(scope)

			s.row(group.label, strings.TrimSpace(fmt.Sprintf("%s %s    %s", kind(scope.Name), pair[0], pair[1])))
		}
	}

	for _, scope := range changed {
		now := "required"
		if scope.Optional {
			now = "optional" + optionalSuffix
		}

		s.row("Changed", kind(scope.Name)+" "+scope.Name+" is now "+now)
	}
}

// commandRows adds a row for each command that was added or removed, or whose
// interactive value changed.
func commandRows(s *screen, old, current []plugins.ConsentCommand) {
	added, removed, changed := diffBy(old, current, func(c plugins.ConsentCommand) string { return c.Name })

	for _, command := range added {
		s.row("Added", "command "+command.Name+" ("+interactiveText(command.Interactive)+")")
	}

	for _, command := range removed {
		s.row("Removed", "command "+command.Name)
	}

	for _, command := range changed {
		s.row("Changed", "command "+command.Name+" is now "+interactiveText(command.Interactive))
	}
}

// diffBy compares two lists of items. An item that is only in current was added,
// one that is only in old was removed, and one that is in both under the same
// key but is not equal changed, in which case the new item is returned.
func diffBy[T comparable](old, current []T, key func(T) string) (added, removed, changed []T) {
	before := make(map[string]T, len(old))
	for _, item := range old {
		before[key(item)] = item
	}

	after := make(map[string]bool, len(current))

	for _, item := range current {
		after[key(item)] = true

		previous, found := before[key(item)]

		switch {
		case !found:
			added = append(added, item)
		case previous != item:
			changed = append(changed, item)
		}
	}

	for _, item := range old {
		if !after[key(item)] {
			removed = append(removed, item)
		}
	}

	return added, removed, changed
}

// optionalSuffix follows the reason of an optional scope.
const optionalSuffix = " (used if available)"

func scopePair(sc plugins.ScopePermission) [2]string {
	reason := freeText(sc.Reason)
	if sc.Optional {
		reason += optionalSuffix
	}

	return [2]string{sc.Name, reason}
}

// secretPair returns the path and the reasons of a secret field, which can be
// several reasons that joinSecrets joined.
func secretPair(p plugins.SecretPermission) [2]string {
	reasons := strings.Split(p.Reason, reasonSeparator)
	for n, reason := range reasons {
		reasons[n] = freeText(reason)
	}

	return [2]string{secretPathText(p.Path), strings.Join(reasons, "; ")}
}

func hostPair(h plugins.HostPermission) [2]string {
	return [2]string{h.Host, freeText(h.Reason)}
}

func filePair(f plugins.FilePermission) [2]string {
	return [2]string{fmt.Sprintf("%s (%s)", freeText(f.Path), f.Access), freeText(f.Reason)}
}

func envPair(e plugins.EnvPermission) [2]string {
	return [2]string{e.Name, freeText(e.Reason)}
}

// pairsOf converts items to the pairs that screen.pairs shows.
func pairsOf[T any](items []T, pair func(T) [2]string) [][2]string {
	pairs := make([][2]string, 0, len(items))
	for _, item := range items {
		pairs = append(pairs, pair(item))
	}

	return pairs
}

func interactiveText(interactive bool) string {
	if interactive {
		return "interactive"
	}

	return "not interactive"
}

// freeText cleans a value that is free text in a manifest, such as a reason or a
// file path, so that it takes a single short line. It collapses every run of
// white space to one space, because a long run could push the rows that follow
// off the screen, or end in text that looks like a row of its own, and it cuts
// the value after maxValueRunes runes.
func freeText(text string) string {
	text = strings.Join(strings.Fields(plugins.SafeText(text)), " ")

	if utf8.RuneCountInString(text) <= maxValueRunes {
		return text
	}

	return string([]rune(text)[:maxValueRunes]) + "…"
}
