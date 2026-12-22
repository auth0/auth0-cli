package approvals

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/auth0/auth0-cli/internal/ansi"
	"github.com/auth0/auth0-cli/internal/plugins"
)

const (
	// The most runes of one value from a manifest that the screen shows.
	maxValueRunes = 200

	// The line that tells the person what the CLI does not check.
	notEnforced = "Each command runs with only the permissions it needs. Hosts and files are declared by the publisher and are not enforced by the CLI."

	// The indent of an item below the heading of its section, of the lines that
	// follow the first line of an item, and of the reason of an item.
	itemIndent       = 2
	itemContinuation = itemIndent + 2
	reasonIndent     = 6

	// The narrowest that a line of text is wrapped to, however far it is indented.
	minLineWidth = 20
)

// style is how a piece of text looks on the screen.
type style int

const (
	plain style = iota
	bold
	cyan
	faint
)

// apply returns text in the style, where cyan is the default of the styles that
// color text. The ansi package formats its input, so a percent sign is doubled
// to survive it.
func (st style) apply(text string) string {
	if st == plain {
		return text
	}

	text = strings.ReplaceAll(text, "%", "%%")

	switch st {
	case bold:
		return ansi.Bold(text)
	case faint:
		return ansi.Faint(text)
	default:
		return ansi.Cyan(text)
	}
}

// span is a piece of text with a style, and the spaces that come before it when
// it follows other text on the same line. The text of a span is free when it is
// prose, such as a reason, and a word of it that is wider than a line is cut to
// fit. Any other text is a name, such as a scope or a path, and is never cut.
type span struct {
	text  string
	style style
	gap   int
	free  bool
}

func plainSpan(text string) span { return span{text, plain, 1, false} }
func cyanSpan(text string) span  { return span{text, cyan, 1, false} }
func faintSpan(text string) span { return span{text, faint, 1, false} }

// freeSpan returns faint prose, whose words are cut when they are wider than a
// line.
func freeSpan(text string) span { return span{text, faint, 1, true} }

// apart returns the span with two spaces before it instead of one.
func (sp span) apart() span {
	sp.gap = 2

	return sp
}

// cutCells splits text after the most runes that fit in cells columns, and
// always after at least one rune, so that a rune is never split and a loop that
// cuts a text always ends.
func cutCells(text string, cells int) (head, rest string) {
	used := 0

	for n, r := range text {
		size := plugins.Cells(string(r))
		if n > 0 && used+size > cells {
			return text[:n], text[n:]
		}

		used += size
	}

	return text, ""
}

// flow lays out the spans as one paragraph. The text is cleaned first, so that
// text from a manifest cannot move the cursor or rewrite earlier lines, and
// breaks into lines of at most width columns, between words. A word of a free
// span that is wider than a line is cut into pieces that fill a line each, so
// that a text without spaces cannot run past the edge of the screen and wrap to
// the first column of the next line. Any other word that is wider than a line,
// such as a secret path or a scope, is never cut. The first line follows first
// columns that the caller writes, and every other line is indented by indent
// spaces. A width of 0 or less means no wrapping. Every line is styled on its
// own, so that a style never runs over a line break.
func flow(spans []span, width, first, indent int) string {
	type word struct {
		text  string
		style style
		gap   int
		free  bool
	}

	var words []word

	for _, sp := range spans {
		for n, text := range strings.Fields(plugins.SafeText(sp.text)) {
			gap := 1
			if n == 0 {
				gap = sp.gap
			}

			words = append(words, word{text, sp.style, gap, sp.free})
		}
	}

	var (
		lines [][]word
		line  []word
		used  int
	)

	limit := func() int {
		if width <= 0 {
			return 0
		}

		if len(lines) == 0 {
			return max(width-first, minLineWidth)
		}

		return max(width-indent, minLineWidth)
	}

	// The most that a word can take when it starts a line, which is the line that
	// is open when it has no words yet, and the next line otherwise.
	fresh := func() int {
		if len(line) == 0 {
			return limit()
		}

		return max(width-indent, minLineWidth)
	}

	for _, w := range words {
		// A free word that cannot fit on a line of its own is cut. The line that is
		// open is closed, so that the cut pieces start at the edge of a line.
		for w.free && width > 0 && plugins.Cells(w.text) > fresh() {
			if len(line) > 0 {
				lines, line, used = append(lines, line), nil, 0
			}

			head, rest := cutCells(w.text, limit())
			lines = append(lines, []word{{head, w.style, 0, true}})
			w.text, w.gap = rest, 1
		}

		cells := plugins.Cells(w.text)

		if len(line) > 0 && limit() > 0 && used+w.gap+cells > limit() {
			lines, line, used = append(lines, line), nil, 0
		}

		if len(line) == 0 {
			w.gap, used = 0, cells
		} else {
			used += w.gap + cells
		}

		line = append(line, w)
	}

	if len(line) > 0 {
		lines = append(lines, line)
	}

	out := make([]string, 0, len(lines))

	for _, line := range lines {
		var text strings.Builder

		for n := 0; n < len(line); {
			// A run is the words in a row that have one style.
			end, run := n+1, line[n].text

			for ; end < len(line) && line[end].style == line[n].style; end++ {
				run += strings.Repeat(" ", line[end].gap) + line[end].text
			}

			text.WriteString(strings.Repeat(" ", line[n].gap) + line[n].style.apply(run))

			n = end
		}

		out = append(out, text.String())
	}

	return strings.Join(out, "\n"+strings.Repeat(" ", indent))
}

// entry is an item of a section: the name of what the plugin asks for, a note
// that follows the name, and the reason that the publisher gives.
type entry struct {
	// The kind of the item, which comes before its name, when the section lists
	// items of more than one kind.
	kind   string
	name   string
	marker string
	reason string

	// Whether the name is text of the publisher that has no fixed form, such as a
	// file path. A word of it that is wider than a line is cut, as one of a
	// reason is, so that it cannot run past the edge of the screen.
	freeName bool
}

// nameSpan returns the span of the name of the entry.
func (e entry) nameSpan() span {
	sp := cyanSpan(e.name)
	sp.free = e.freeName

	return sp
}

// screen builds a consent screen.
type screen struct {
	text strings.Builder

	// The width that the text wraps at, and 0 for no wrapping.
	width int

	// How many items were added.
	rows int
}

// paragraph adds the spans as wrapped lines, after the prefix that the caller
// writes first, which takes prefixCells columns. The continuation lines are
// indented by indent.
func (s *screen) paragraph(prefix string, prefixCells, indent int, spans ...span) {
	s.text.WriteString(prefix + flow(spans, s.width, prefixCells, indent) + "\n")
}

// heading adds the label of a section, and the note after it when there is one.
// The label has a line of its own when it has no note.
func (s *screen) heading(label, note string) {
	cells := plugins.Cells(label) + 2

	if note == "" {
		s.text.WriteString(bold.apply(label) + "\n")

		return
	}

	s.paragraph(bold.apply(label)+"  ", cells, cells, freeSpan(note))
}

// item adds an entry of a section: its name, then its reason indented below.
func (s *screen) item(e entry) {
	var spans []span
	if e.kind != "" {
		spans = append(spans, faintSpan(e.kind))
	}

	spans = append(spans, e.nameSpan())
	if e.marker != "" {
		spans = append(spans, faintSpan(e.marker).apart())
	}

	s.paragraph(strings.Repeat(" ", itemIndent), itemIndent, itemContinuation, spans...)

	if e.reason != "" {
		s.paragraph(strings.Repeat(" ", reasonIndent), reasonIndent, reasonIndent, freeSpan(e.reason))
	}

	s.rows++
}

// section adds a heading and its entries, and a blank line after them.
func (s *screen) section(label, note string, entries []entry) {
	if len(entries) == 0 {
		return
	}

	s.heading(label, note)

	for _, e := range entries {
		s.item(e)
	}

	s.text.WriteString("\n")
}

// line adds a section that is a label and a value on one line.
func (s *screen) line(label, value string) {
	cells := plugins.Cells(label) + 2

	s.paragraph(bold.apply(label)+"  ", cells, cells, plainSpan(value))
	s.text.WriteString("\n")

	s.rows++
}

// changeLabelCells is the width of the widest label of a change, "Removed" and
// "Changed".
const changeLabelCells = 7

// change adds an item of the screen of an update: the kind of change, the kind of
// item and its name on a line, then the reason indented below.
func (s *screen) change(label, kind string, e entry, trail string) {
	spans := []span{faintSpan(kind), e.nameSpan()}
	if e.marker != "" {
		spans = append(spans, faintSpan(e.marker).apart())
	}

	if trail != "" {
		spans = append(spans, plainSpan(trail))
	}

	// The labels are padded to the widest, so that the kinds and the names line up,
	// and a line that wraps continues under the name.
	padding := strings.Repeat(" ", max(changeLabelCells-plugins.Cells(label), 0))
	cells := changeLabelCells + 2

	s.paragraph(bold.apply(label)+padding+"  ", cells, cells, spans...)

	if e.reason != "" {
		s.paragraph(strings.Repeat(" ", reasonIndent), reasonIndent, reasonIndent, freeSpan(e.reason))
	}

	s.rows++
}

// footer adds the line about what the CLI does not check, and the blank line that
// the prompt follows.
func (s *screen) footer() {
	s.paragraph("", 0, 0, faintSpan(notEnforced))
	s.text.WriteString("\n")
}

// render returns the screen for the request, which is the screen of an update
// when the plugin is installed already and the first screen otherwise. Its text
// wraps at width columns, and does not wrap when width is 0.
func render(tenant string, req Request, width int) string {
	if req.Old != nil {
		return renderChange(tenant, req, width)
	}

	return renderFirst(tenant, req, width)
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

// secretPathText cleans a secret path or a file path for the screen. Unlike
// freeText it never cuts the path, because the person has to see all of the field
// or file they allow, and a manifest already limits a path to 300 characters for
// a secret and 1024 for a file.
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

// secretItemKind names a secret path in the added and removed items of the exact
// view, which also list scopes, so that it is not taken for a scope.
const secretItemKind = "secret field"

// exactEntries returns the entries of the exact view for the scope names, where
// the optional mark of a name is the marker of its entry.
func exactEntries(names []string) []entry {
	entries := make([]entry, 0, len(names))

	for _, name := range names {
		name, optional := strings.CutSuffix(name, optionalMark)

		e := entry{name: name}
		if optional {
			e.marker = strings.TrimSpace(optionalMark)
		}

		entries = append(entries, e)
	}

	return entries
}

// secretEntries returns the entries of the exact view for the secret paths.
func secretEntries(paths []string) []entry {
	entries := make([]entry, 0, len(paths))
	for _, path := range paths {
		entries = append(entries, entry{name: path})
	}

	return entries
}

// renderExactScopes returns the block that shows the scopes and the secret paths
// as they are, for the person who wants to see them without the reasons: all of
// them on a first screen, and the ones that were added and removed on the screen
// of an update, where the secret paths come first, in sections of their own, and
// are named. It is set off from the lines around it by a blank line before and
// after, wraps at width columns, and is empty when there is nothing to show.
func renderExactScopes(req Request, width int) string {
	s := &screen{width: width}
	permissions := plugins.NormalizePermissions(req.New)
	current := exactScopes(permissions.Scopes)

	if req.Old == nil {
		s.section("Secret paths", "", secretEntries(secretPaths(permissions.Secrets)))
		s.section("Exact scopes", "", exactEntries(current))
	} else {
		old := plugins.NormalizePermissions(*req.Old)

		// A scope whose optional value changed is the same scope, which the rows above
		// show as changed, so it is compared by its name without the optional mark.
		added, removed, _ := diffBy(exactScopes(old.Scopes), current, func(scope string) string { return strings.TrimSuffix(scope, optionalMark) })
		addedPaths, removedPaths := secretPathChanges(req)

		// The secret paths come first, and each one is named, so that a list never
		// mixes them with scopes.
		for _, group := range []struct {
			label   string
			paths   []string
			entries []entry
		}{{"Added", addedPaths, exactEntries(added)}, {"Removed", removedPaths, exactEntries(removed)}} {
			var entries []entry

			for _, path := range group.paths {
				entries = append(entries, entry{kind: secretItemKind, name: path})
			}

			s.section(group.label, "", append(entries, group.entries...))
		}
	}

	if s.rows == 0 {
		return ""
	}

	return "\n" + s.text.String()
}

// addedSecretsHeading introduces the secret fields that an update adds.
const addedSecretsHeading = "This version can read more secret fields, which the CLI otherwise removes from responses:"

// secretsHeading introduces the secret fields on a first screen.
const secretsHeading = "This plugin can read these secret fields, which the CLI otherwise removes from responses:"

// renderFirst returns the screen for permissions that were not approved on the
// tenant before. A plugin that asks for secret fields has them first, set off
// from the rest.
func renderFirst(tenant string, req Request, width int) string {
	s := &screen{width: width}
	permissions := plugins.NormalizePermissions(req.New)

	s.paragraph("", 0, 0, plainSpan("This plugin asks to use your Auth0 tenant "+tenant+":"))
	s.text.WriteString("\n")

	// Secret fields come first because they are experimental and the CLI removes
	// them for every other plugin, so they must not be missed.
	s.section("Secret fields", secretsHeading, entriesOf(permissions.Secrets, secretEntry))

	var regular, fields []plugins.ScopePermission

	for _, scope := range permissions.Scopes {
		if _, found := req.FieldScopes[scope.Name]; found {
			fields = append(fields, scope)
		} else {
			regular = append(regular, scope)
		}
	}

	if len(regular) == 0 {
		s.line("Auth0 API scopes", "none")
	} else {
		s.section("Auth0 API scopes", "", entriesOf(regular, scopeEntry))
	}

	s.section("More fields", "", entriesOf(fields, scopeEntry))
	s.section("Hosts", "", entriesOf(permissions.Hosts, hostEntry))
	s.section("Files", "", entriesOf(permissions.Files, fileEntry))
	s.section("Environment", "", entriesOf(permissions.Env, envEntry))

	interactive := "no"
	if slices.ContainsFunc(req.NewCommands, func(c plugins.ConsentCommand) bool { return c.Interactive }) {
		interactive = "yes"
	}

	s.line("Interactive", interactive)

	// A command that can run with no time limit can hold a session open for days,
	// so the screen says which ones can.
	var unlimited []string

	for _, command := range req.NewCommands {
		if command.Unlimited {
			unlimited = append(unlimited, command.Name)
		}
	}

	if len(unlimited) > 0 {
		slices.Sort(unlimited)
		s.line("Time limit", strings.Join(unlimited, ", ")+" can run with no time limit.")
	}

	s.stability(req)
	s.footer()

	return s.text.String()
}

// renderChange returns the screen for an update: only what was added, removed
// or changed compared with the permissions of the installed version.
func renderChange(tenant string, req Request, width int) string {
	s := &screen{width: width}

	s.paragraph("", 0, 0, cyanSpan(req.ID), plainSpan(req.Version), plainSpan("asks for different permissions on tenant "+tenant))
	s.text.WriteString("\n")

	// An update that adds secret fields says so before any item, as the first
	// screen does.
	if added, _ := secretPathChanges(req); len(added) > 0 {
		s.paragraph("", 0, 0, faintSpan(addedSecretsHeading))
		s.text.WriteString("\n")
	}

	s.changes(req)

	s.text.WriteString("\n")
	s.stability(req)
	s.footer()

	return s.text.String()
}

// stability adds the line that tells a prerelease from a release, and adds
// nothing for a stable version. The line is information, not a question: it does
// not change what the person is asked to approve.
func (s *screen) stability(req Request) {
	if tag := plugins.VersionTag(req.Version); tag != "" {
		s.line("Stability", tag+", not a stable release")
	}
}

// showsChange reports whether the screen of an update has anything to show.
func showsChange(req Request) bool {
	s := &screen{}
	s.changes(req)

	return s.rows > 0
}

// changes adds an item for each permission and command that was added, removed or
// changed compared with the installed version.
func (s *screen) changes(req Request) {
	old, current := plugins.NormalizePermissions(*req.Old), plugins.NormalizePermissions(req.New)

	oldSecrets, currentSecrets := alignSecrets(old.Secrets, current.Secrets)

	changeRows(s, "secret field", oldSecrets, currentSecrets, func(p plugins.SecretPermission) string { return secretKey(p.Path) }, secretEntry)
	scopeRows(s, old.Scopes, current.Scopes, req.FieldScopes)
	changeRows(s, "host", old.Hosts, current.Hosts, func(h plugins.HostPermission) string { return h.Host }, hostEntry)
	changeRows(s, "file", old.Files, current.Files, func(f plugins.FilePermission) string { return f.Path + "\x00" + string(f.Access) }, fileEntry)
	changeRows(s, "variable", old.Env, current.Env, func(e plugins.EnvPermission) string { return e.Name }, envEntry)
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

// changeRows adds an item for each item that was added, removed or changed. Two
// items are the same item when they have the same key, and the item changed
// when anything else about it differs.
func changeRows[T comparable](s *screen, kind string, old, current []T, key func(T) string, toEntry func(T) entry) {
	added, removed, changed := diffBy(old, current, key)

	for _, group := range []struct {
		label string
		items []T
	}{{"Added", added}, {"Removed", removed}, {"Changed", changed}} {
		for _, item := range group.items {
			s.change(group.label, kind, toEntry(item), "")
		}
	}
}

// scopeRows adds an item for each scope that was added or removed. A scope is the
// same scope when its name and reason are the same, so one that changed has a
// different optional value, and its item says which one it is now. A scope in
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
			s.change(group.label, kind(scope.Name), scopeEntry(scope), "")
		}
	}

	for _, scope := range changed {
		now := "required"
		if scope.Optional {
			now = "optional " + optionalMarker
		}

		s.change("Changed", kind(scope.Name), entry{name: scope.Name}, "is now "+now)
	}
}

// commandRows adds an item for each command that was added or removed, or whose
// interactive or unlimited value changed.
func commandRows(s *screen, old, current []plugins.ConsentCommand) {
	added, removed, changed := diffBy(old, current, func(c plugins.ConsentCommand) string { return c.Name })

	for _, command := range added {
		s.change("Added", "command", entry{name: command.Name, marker: "(" + commandText(command) + ")"}, "")
	}

	for _, command := range removed {
		s.change("Removed", "command", entry{name: command.Name}, "")
	}

	for _, command := range changed {
		s.change("Changed", "command", entry{name: command.Name}, "is now "+commandText(command))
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

// optionalMarker follows the name of an optional scope.
const optionalMarker = "(used if available)"

func scopeEntry(sc plugins.ScopePermission) entry {
	e := entry{name: sc.Name, reason: freeText(sc.Reason)}
	if sc.Optional {
		e.marker = optionalMarker
	}

	return e
}

// secretEntry returns the entry of a secret field, which can have several
// reasons that joinSecrets joined.
func secretEntry(p plugins.SecretPermission) entry {
	reasons := strings.Split(p.Reason, reasonSeparator)
	for n, reason := range reasons {
		reasons[n] = freeText(reason)
	}

	return entry{name: secretPathText(p.Path), reason: strings.Join(reasons, "; ")}
}

func hostEntry(h plugins.HostPermission) entry {
	return entry{name: h.Host, reason: freeText(h.Reason)}
}

// fileEntry returns the entry of a file. The path is never cut, because the
// person has to see all of the path they allow, and the end of it is what says
// which file it is. A manifest already limits a path to 1024 characters.
func fileEntry(f plugins.FilePermission) entry {
	return entry{name: secretPathText(f.Path), marker: "(" + string(f.Access) + ")", reason: freeText(f.Reason), freeName: true}
}

func envEntry(e plugins.EnvPermission) entry {
	return entry{name: e.Name, reason: freeText(e.Reason)}
}

// entriesOf converts items to the entries of a section.
func entriesOf[T any](items []T, toEntry func(T) entry) []entry {
	entries := make([]entry, 0, len(items))
	for _, item := range items {
		entries = append(entries, toEntry(item))
	}

	return entries
}

// commandText describes the interactive and unlimited values of a command.
func commandText(command plugins.ConsentCommand) string {
	text := interactiveText(command.Interactive)
	if command.Unlimited {
		text += ", can run with no time limit"
	}

	return text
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
