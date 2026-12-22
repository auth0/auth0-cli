package display

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/auth0/auth0-cli/internal/ansi"
	"github.com/auth0/auth0-cli/internal/plugins"
)

// The plugin data types below are what the plugin commands hand to the renderer.
// They are exported because the commands build them from the registry, the
// store and the approvals, which the display package does not read, and their
// JSON tags are the JSON output of the commands. They hold the text as the
// registry supplied it. The views that wrap them print it as plain text.

// PluginDeprecation says why a plugin should no longer be used.
type PluginDeprecation struct {
	Message     string `json:"message"`
	Replacement string `json:"replacement,omitempty"`
}

// text returns the deprecation as one sentence for a person.
func (d *PluginDeprecation) text() string {
	if d.Replacement == "" {
		return d.Message
	}

	return fmt.Sprintf("%s (use %s instead)", d.Message, d.Replacement)
}

// PluginSearchResult is one plugin found in the registry.
type PluginSearchResult struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`

	// Stability is "stable", or the tag of a prerelease version such as beta. The
	// renderer works it out from the version.
	Stability   string             `json:"stability"`
	Installed   bool               `json:"installed"`
	Description string             `json:"description"`
	Deprecated  *PluginDeprecation `json:"deprecated"`
}

// PluginListEntry is one installed plugin, or a plugin that is only linked from a
// local build. Linked is true when a local build runs in place of the installed
// copy, or when there is no installed copy.
type PluginListEntry struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`

	// Stability is "stable", or the tag of a prerelease version such as beta. The
	// renderer works it out from the version.
	Stability string `json:"stability"`
	Pinned    bool   `json:"pinned"`
	Previous  string `json:"previous"`
	SizeBytes int64  `json:"sizeBytes"`
	Linked    bool   `json:"linked"`
}

// PluginChangeResult is the result of an install or an update of one plugin.
// ApproveCommand is the command that approves the plugin, and is only set when
// ApprovalRequired is true and there is a tenant. Available and Error are only
// set for a plugin that update --all skipped or could not update.
type PluginChangeResult struct {
	ID               string `json:"id"`
	Version          string `json:"version"`
	PreviousVersion  string `json:"previousVersion"`
	Action           string `json:"action"`
	Pinned           bool   `json:"pinned"`
	ApprovalRequired bool   `json:"approvalRequired"`
	ApproveCommand   string `json:"approveCommand,omitempty"`
	Available        string `json:"available,omitempty"`
	Error            string `json:"error,omitempty"`
}

// PluginPermissions counts what a plugin version asks to be allowed. The
// consent screen of the install lists the details.
type PluginPermissions struct {
	Scopes  int `json:"scopes"`
	Hosts   int `json:"hosts"`
	Files   int `json:"files"`
	Env     int `json:"env"`
	Secrets int `json:"secrets"`
}

func (p PluginPermissions) text() string {
	counts := []string{
		pluralize(p.Scopes, "scope", "scopes"),
		pluralize(p.Hosts, "host", "hosts"),
		pluralize(p.Files, "file path", "file paths"),
		pluralize(p.Env, "environment variable", "environment variables"),
	}

	// Most plugins ask for no secret fields, so the count is only worth a mention
	// when there is one.
	if p.Secrets > 0 {
		counts = append(counts, pluralize(p.Secrets, "secret field", "secret fields"))
	}

	return strings.Join(counts, ", ")
}

// PluginVersion is one version of a plugin in the registry.
type PluginVersion struct {
	Version string `json:"version"`
	Latest  bool   `json:"latest"`
	Revoked bool   `json:"revoked"`
}

// PluginInstalled is the installed copy of a plugin. When it failed
// verification, Error says why and nothing else about it is vouched for.
type PluginInstalled struct {
	Version         string `json:"version"`
	Verified        bool   `json:"verified"`
	PermissionsHash string `json:"permissionsHash,omitempty"`
	Error           string `json:"error,omitempty"`
}

// PluginApproval is a tenant where a person approved the plugin.
type PluginApproval struct {
	Tenant          string    `json:"tenant"`
	PermissionsHash string    `json:"permissionsHash"`
	ApprovedAt      time.Time `json:"approvedAt"`
}

// PluginRemovedFields lists the fields that the registry makes the plugin proxy
// remove from every response of the Management API. Anywhere has names that are
// removed at any depth, and Paths has patterns of members.
type PluginRemovedFields struct {
	Anywhere []string `json:"anywhere"`
	Paths    []string `json:"paths"`
}

// PluginCommand is a command of a plugin version. Its exit codes are only known
// from the plugin.json of an installed copy, so they are empty for a version
// that is not installed.
type PluginCommand struct {
	Name        string             `json:"name"`
	Interactive bool               `json:"interactive"`
	ExitCodes   []plugins.ExitCode `json:"exitCodes"`

	// Timeout and GracePeriod are those of the plugin.json of an installed copy, so
	// they are empty for a version that is not installed and for a command that sets
	// none. Unlimited is true for a command that may run with no time limit, which
	// the registry knows too.
	Timeout     string `json:"timeout,omitempty"`
	Unlimited   bool   `json:"unlimited,omitempty"`
	GracePeriod string `json:"gracePeriod,omitempty"`
}

// PluginDetails is the detail of one version of a plugin.
type PluginDetails struct {
	ID      string `json:"id"`
	Version string `json:"version"`

	// Stability is "stable", or the tag of a prerelease version such as beta. The
	// renderer works it out from the version.
	Stability       string             `json:"stability"`
	Description     string             `json:"description"`
	Owner           plugins.Owner      `json:"owner"`
	Homepage        string             `json:"homepage"`
	Requires        string             `json:"requires"`
	Platforms       []plugins.Platform `json:"platforms"`
	Permissions     PluginPermissions  `json:"permissions"`
	PermissionsHash string             `json:"permissionsHash"`
	Versions        []PluginVersion    `json:"versions"`
	Installed       *PluginInstalled   `json:"installed"`
	Deprecated      *PluginDeprecation `json:"deprecated"`
	ApprovedTenants []PluginApproval   `json:"approvedTenants"`

	// Linked is true when a local build of the plugin runs, whatever else is
	// installed.
	Linked bool `json:"linked"`

	// Secrets are the secret fields that the version asks to keep in responses,
	// RemovedFields what the registry removes otherwise, and Commands the commands
	// of the version.
	Secrets       []plugins.SecretPermission `json:"secrets"`
	RemovedFields PluginRemovedFields        `json:"removedFields"`
	Commands      []PluginCommand            `json:"commands"`
}

// taggedVersion returns the version as a person reads it: a prerelease has its
// tag after it, as in 1.0.0-beta.1 [beta], and a stable version is as it is.
func taggedVersion(version string) string {
	text := plugins.SafeText(version)
	if tag := plugins.VersionTag(version); tag != "" {
		text += " [" + tag + "]"
	}

	return text
}

// pluginSearchView shows a table with the tag after the version. In CSV the
// version stays as it is and the stability has a column of its own, so that a
// script reads the same version as before.
type pluginSearchView struct {
	PluginSearchResult

	csv bool
}

func (v *pluginSearchView) AsTableHeader() []string {
	header := []string{"ID", "Version", "Installed", "Description"}
	if v.csv {
		header = append(header, "Stability")
	}

	return header
}

func (v *pluginSearchView) AsTableRow() []string {
	description := v.Description
	if v.Deprecated != nil {
		description = "(deprecated) " + description
	}

	if v.csv {
		return []string{plugins.SafeText(v.ID), plugins.SafeText(v.Version), yesNo(v.Installed), plugins.SafeText(description), v.Stability}
	}

	return []string{plugins.SafeText(v.ID), taggedVersion(v.Version), yesNo(v.Installed), plugins.SafeText(description)}
}

func (v *pluginSearchView) Object() any {
	return &v.PluginSearchResult
}

// pluginListView shows a table with the tag after the version. In CSV the version
// stays as it is and the stability has a column of its own.
type pluginListView struct {
	PluginListEntry

	// Csv says that the output is CSV, where the version stays as it is and the
	// stability has a column of its own.
	csv bool

	// WithLinked adds the column that marks the linked plugins. Without a linked
	// plugin in the list the column would only ever say no.
	withLinked bool
}

func (v *pluginListView) AsTableHeader() []string {
	header := []string{"ID", "Version", "Pinned", "Previous", "Size"}

	if v.withLinked {
		header = append(header, "Linked")
	}

	if v.csv {
		header = append(header, "Stability")
	}

	return header
}

func (v *pluginListView) AsTableRow() []string {
	version := taggedVersion(v.Version)
	if v.csv {
		version = plugins.SafeText(v.Version)
	}

	row := []string{plugins.SafeText(v.ID), version, yesNo(v.Pinned), plugins.SafeText(v.Previous), formatSize(v.SizeBytes)}

	if v.withLinked {
		row = append(row, yesNo(v.Linked))
	}

	if v.csv {
		row = append(row, v.Stability)
	}

	return row
}

func (v *pluginListView) Object() any {
	return &v.PluginListEntry
}

type pluginChangeView struct {
	PluginChangeResult
}

func (v *pluginChangeView) AsTableHeader() []string {
	return []string{"Name", "Version", "Action"}
}

func (v *pluginChangeView) AsTableRow() []string {
	return []string{plugins.SafeText(v.ID), plugins.SafeText(v.Version), plugins.SafeText(v.Action)}
}

func (v *pluginChangeView) Object() any {
	return &v.PluginChangeResult
}

// pluginInfoView is the text of plugin info. The width is the number of cells that
// a line may take, or 0 when the lines are not wrapped.
type pluginInfoView struct {
	PluginDetails

	width int
}

const (
	// The label gap is the number of cells that the table adds around the
	// column of the labels and to the right of the column of the values: two before
	// the labels, two between the columns and two of padding after the values. The
	// padding counts, because a terminal wraps a line of spaces that is too long.
	pluginInfoLabelGap = 6

	// The minimum value width is the narrowest that a value is wrapped.
	pluginInfoMinValueWidth = 20
)

// pluginInfoRow is a row of plugin info. Its value is made for the number of cells
// that it may take, because the width of the labels is only known once every row
// is known.
type pluginInfoRow struct {
	label string
	value func(width int) string
}

func (v *pluginInfoView) AsTableHeader() []string {
	return []string{"Name", "Version", "Description"}
}

func (v *pluginInfoView) AsTableRow() []string {
	return []string{plugins.SafeText(v.ID), plugins.SafeText(v.Version), plugins.SafeText(v.Description)}
}

// styled applies a style to text that is not a format string, as the functions of
// the ansi package take it.
func styled(style func(string) string, text string) string {
	return style(strings.ReplaceAll(text, "%", "%%"))
}

// styledLines wraps text to width cells and styles each line, because a style does
// not carry over to the next line of a table cell.
func styledLines(style func(string) string, text string, width int) []string {
	lines := plugins.Wrap(text, width)
	for i, line := range lines {
		lines[i] = styled(style, line)
	}

	return lines
}

// plainRow is a row whose value is plain text that is wrapped.
func plainRow(label, text string) pluginInfoRow {
	return pluginInfoRow{label, func(width int) string {
		return strings.Join(plugins.Wrap(plugins.SafeText(text), width), "\n")
	}}
}

// pluginInfoShortHash is the number of hex digits of a hash that are kept when the
// hash does not fit on the line.
const pluginInfoShortHash = 12

// hashRow is a row whose value is a hash. A hash is one long word, so a hash that
// does not fit on the line is cut short, as git does, instead of making every line
// of the table wider than the terminal. The JSON keeps the whole hash.
func hashRow(label, hash string) pluginInfoRow {
	return pluginInfoRow{label, func(width int) string {
		text := plugins.SafeText(hash)
		if width <= 0 || plugins.Cells(text) <= width {
			return text
		}

		algorithm, digest, found := strings.Cut(text, ":")
		if !found || len(digest) <= pluginInfoShortHash {
			return text
		}

		return algorithm + ":" + digest[:pluginInfoShortHash] + "... " + styled(ansi.Faint, "(whole hash with --json)")
	}}
}

func (v *pluginInfoView) KeyValues() [][]string {
	platforms := make([]string, 0, len(v.Platforms))
	for _, platform := range v.Platforms {
		platforms = append(platforms, string(platform))
	}

	versions := make([]string, 0, len(v.Versions))

	for _, version := range v.Versions {
		entry := taggedVersion(version.Version)

		switch {
		case version.Latest && version.Revoked:
			entry += " (latest, revoked)"
		case version.Latest:
			entry += " (latest)"
		case version.Revoked:
			entry += " (revoked)"
		}

		versions = append(versions, entry)
	}

	requires := "none"
	if v.Requires != "" {
		requires = "auth0-cli " + v.Requires
	}

	installed := "no"

	if v.Installed != nil {
		installed = taggedVersion(v.Installed.Version)
		if !v.Installed.Verified {
			installed += " (failed verification)"
		}
	}

	rows := []pluginInfoRow{
		{"ID", func(width int) string {
			return strings.Join(styledLines(ansi.Cyan, plugins.SafeText(v.ID), width), "\n")
		}},
		plainRow("VERSION", taggedVersion(v.Version)),
		plainRow("DESCRIPTION", v.Description),
		plainRow("OWNER", v.Owner.Team+" "+v.Owner.Bugs),
	}

	if v.Homepage != "" {
		rows = append(rows, plainRow("HOMEPAGE", v.Homepage))
	}

	rows = append(rows,
		plainRow("REQUIRES", requires),
		plainRow("PLATFORMS", strings.Join(platforms, ", ")),
		plainRow("PERMISSIONS", v.Permissions.text()),
		hashRow("PERMISSIONS HASH", v.PermissionsHash),
		plainRow("VERSIONS", strings.Join(versions, ", ")),
		plainRow("INSTALLED", installed),
	)

	if v.Deprecated != nil {
		rows = append(rows, plainRow("DEPRECATED", v.Deprecated.text()))
	}

	approved := "none"

	if len(v.ApprovedTenants) > 0 {
		tenants := make([]string, 0, len(v.ApprovedTenants))

		for _, approval := range v.ApprovedTenants {
			entry := approval.Tenant

			// An approval holds for the permissions it was given for. A tenant that
			// approved other permissions than the ones shown is not approved for them.
			if approval.PermissionsHash != v.PermissionsHash {
				entry += " (different permissions)"
			}

			tenants = append(tenants, entry)
		}

		approved = strings.Join(tenants, ", ")
	}

	rows = append(rows, plainRow("APPROVED TENANTS", approved))

	if v.Linked {
		rows = append(rows, plainRow("LINKED", "yes, a local build runs in place of any installed copy"))
	}

	rows = append(rows, v.detailRows()...)

	// A value may take what is left of the line after the column of the labels.
	// Everything the registry supplied is printed as plain text.
	width := 0

	if v.width > 0 {
		widest := 0
		for _, row := range rows {
			widest = max(widest, plugins.Cells(row.label))
		}

		width = max(v.width-widest-pluginInfoLabelGap, pluginInfoMinValueWidth)
	}

	keyValues := make([][]string, 0, len(rows))
	for _, row := range rows {
		keyValues = append(keyValues, []string{styled(ansi.Bold, row.label), row.value(width)})
	}

	return keyValues
}

// detailRows returns the rows for the secret fields, the fields that the registry
// removes and the commands, for the parts that the version has.
func (v *pluginInfoView) detailRows() []pluginInfoRow {
	var rows []pluginInfoRow

	if len(v.Secrets) > 0 {
		rows = append(rows, pluginInfoRow{"SECRET FIELDS", v.secretLines})
	}

	if len(v.RemovedFields.Anywhere) > 0 || len(v.RemovedFields.Paths) > 0 {
		rows = append(rows, pluginInfoRow{"REMOVED FIELDS", v.removedLines})
	}

	if len(v.Commands) > 0 {
		rows = append(rows, pluginInfoRow{"COMMANDS", v.commandLines})
	}

	return rows
}

// secretLines lists the secret fields. The first line says that they are
// experimental, then each field has its path on a line and its reason indented
// below it.
func (v *pluginInfoView) secretLines(width int) string {
	lines := styledLines(ansi.Faint, "Experimental. The plugin can read these fields, which the CLI otherwise removes:", width)

	for _, secret := range v.Secrets {
		lines = append(lines, styled(ansi.Cyan, plugins.SafeText(secret.Path)))

		if reason := plugins.SafeText(secret.Reason); reason != "" {
			for _, line := range styledLines(ansi.Faint, reason, max(width-2, 0)) {
				lines = append(lines, "  "+line)
			}
		}
	}

	return strings.Join(lines, "\n")
}

// removedLines counts the fields that the registry removes. The names and the
// paths are in the JSON output, and would not fit on a line here.
func (v *pluginInfoView) removedLines(width int) string {
	var counts []string

	if n := len(v.RemovedFields.Anywhere); n > 0 {
		counts = append(counts, pluralize(n, "name", "names")+" at any depth")
	}

	if n := len(v.RemovedFields.Paths); n > 0 {
		counts = append(counts, pluralize(n, "path", "paths"))
	}

	return strings.Join(plugins.Wrap(strings.Join(counts, ", ")+" (listed with --json)", width), "\n")
}

// commandLines lists the commands with their exit codes. An exit code is on a
// line of its own, and the lines of what it means start under the first.
func (v *pluginInfoView) commandLines(width int) string {
	var lines []string

	for _, command := range v.Commands {
		name := styled(ansi.Bold, plugins.SafeText(command.Name))
		if command.Interactive {
			name += " " + styled(ansi.Faint, "(interactive)")
		}

		if command.Unlimited {
			name += " " + styled(ansi.Faint, "(no time limit)")
		}

		if command.GracePeriod != "" {
			name += " " + styled(ansi.Faint, "(stops within "+plugins.SafeText(command.GracePeriod)+")")
		}

		lines = append(lines, name)

		// The codes are padded to the longest one, so that the meanings line up.
		digits := 0
		for _, exitCode := range command.ExitCodes {
			digits = max(digits, len(strconv.Itoa(exitCode.Code)))
		}

		for _, exitCode := range command.ExitCodes {
			code := strconv.Itoa(exitCode.Code)
			prefix := "  " + styled(ansi.Cyan, code) + strings.Repeat(" ", digits-len(code)) + "  "

			lines = append(lines, prefix+plugins.Hang(plugins.SafeText(exitCode.Meaning), width, 4+digits))
		}
	}

	// The exit codes are in the plugin.json of an installed copy, not in the
	// registry, so the shown version has to be the one that is installed.
	if !v.Linked && (v.Installed == nil || !v.Installed.Verified || v.Installed.Version != v.Version) {
		lines = append(lines, styledLines(ansi.Faint, "Exit codes are shown once this version is installed.", width)...)
	}

	return strings.Join(lines, "\n")
}

func (v *pluginInfoView) Object() any {
	return &v.PluginDetails
}

// PluginSearchList prints the plugins found in the registry.
func (r *Renderer) PluginSearchList(found []PluginSearchResult) {
	if len(found) == 0 {
		r.EmptyState("plugins", "Try a different search, or run: auth0 plugin search")
		return
	}

	results := make([]View, 0, len(found))
	for _, plugin := range found {
		plugin.Stability = plugins.VersionStability(plugin.Version)
		results = append(results, &pluginSearchView{PluginSearchResult: plugin, csv: r.Format == OutputFormatCSV})
	}

	r.Results(results)
}

// PluginList prints the installed plugins.
func (r *Renderer) PluginList(installed []PluginListEntry) {
	if len(installed) == 0 {
		r.EmptyState("installed plugins", "Find one with: auth0 plugin search")
		return
	}

	withLinked := slices.ContainsFunc(installed, func(plugin PluginListEntry) bool { return plugin.Linked })

	results := make([]View, 0, len(installed))
	for _, plugin := range installed {
		plugin.Stability = plugins.VersionStability(plugin.Version)
		results = append(results, &pluginListView{PluginListEntry: plugin, csv: r.Format == OutputFormatCSV, withLinked: withLinked})
	}

	r.Results(results)
}

// PluginInfo prints the detail of one version of a plugin.
func (r *Renderer) PluginInfo(details PluginDetails) {
	details.Stability = plugins.VersionStability(details.Version)

	r.Result(&pluginInfoView{PluginDetails: details, width: plugins.TextWidth(r.ResultWriter)})
}

// PluginChange prints the result of an install or an update of one plugin as
// JSON. In the other formats it prints nothing, because the command already told
// the person what it did.
func (r *Renderer) PluginChange(change PluginChangeResult) {
	if !r.jsonFormat() {
		return
	}

	r.Result(&pluginChangeView{change})
}

// PluginChanges prints the results of update --all, one entry for each plugin, as
// JSON. In the other formats it prints nothing, for the reason of PluginChange.
func (r *Renderer) PluginChanges(changes []PluginChangeResult) {
	if !r.jsonFormat() {
		return
	}

	results := make([]View, 0, len(changes))
	for _, change := range changes {
		results = append(results, &pluginChangeView{change})
	}

	r.Results(results)
}

func (r *Renderer) jsonFormat() bool {
	return r.Format == OutputFormatJSON || r.Format == OutputFormatJSONCompact
}

// PluginSummary prints the line that names a plugin: its ID, version and
// description.
func (r *Renderer) PluginSummary(id, version, description string) {
	r.Infof("%s %s  %s", plugins.SafeText(id), plugins.SafeText(version), plugins.SafeText(description))
}

// PluginDownload prints the size of the download of a plugin for a platform.
func (r *Renderer) PluginDownload(bytes int64, platform plugins.Platform) {
	r.Infof("Download: %s (%s)", formatSize(bytes), platform)
}

// PluginUninstalled prints that a plugin was uninstalled and how much space that
// freed.
func (r *Renderer) PluginUninstalled(id string, freedBytes int64) {
	r.Infof("Uninstalled %s and freed %s.", id, formatSize(freedBytes))
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}

	return "no"
}

// formatSize writes a number of bytes the way a person reads a file size.
func formatSize(bytes int64) string {
	const unit = 1000

	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}

	size, suffix := float64(bytes), 0

	for ; size >= unit && suffix < 3; suffix++ {
		size /= unit
	}

	return fmt.Sprintf("%.1f %s", size, []string{"B", "kB", "MB", "GB"}[suffix])
}

// pluralize writes a count with the singular or the plural of what is counted.
func pluralize(n int, singular, plural string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", singular)
	}

	return fmt.Sprintf("%d %s", n, plural)
}
