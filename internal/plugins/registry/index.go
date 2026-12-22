// Package registry fetches, verifies and caches the signed index of an Auth0
// CLI plugin registry.
//
// The index lists the plugins of a registry, the versions of each plugin, the
// permissions each version asks for, and where to download it. A registry is a
// TUF repository whose one target is the index. The CLI only ever uses an index
// that signed metadata vouches for, verified against a root that is embedded in
// the CLI, and it fails closed in every other case.
package registry

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/auth0/auth0-cli/internal/plugins"
)

// supportedFormatVersion is the newest index format this CLI understands.
const supportedFormatVersion = 1

// ArtifactFormat is how a plugin artifact is packaged.
type ArtifactFormat string

// The packaging formats of a plugin artifact.
const (
	ArtifactFormatRaw   ArtifactFormat = "raw"
	ArtifactFormatTarGz ArtifactFormat = "tar.gz"
	ArtifactFormatZip   ArtifactFormat = "zip"
)

// Index is the content of a registry's index.json. Fields that this version of
// the CLI does not know are ignored.
type Index struct {
	FormatVersion int           `json:"formatVersion"`
	Version       int           `json:"version"`
	Expires       time.Time     `json:"expires"`
	Plugins       []Plugin      `json:"plugins,omitempty"`
	Revocations   []Revocation  `json:"revoked,omitempty"`
	Deprecations  []Deprecation `json:"deprecated,omitempty"`
	Policy        Policy        `json:"policy,omitzero"`

	// ScopeTable and SecretFields are the data the plugin proxy enforces. They
	// are zero when the registry publishes none, and the proxy refuses to run a
	// plugin then.
	ScopeTable   ScopeTable   `json:"scopeTable,omitzero"`
	SecretFields SecretFields `json:"secretFields,omitzero"`
}

// ScopeTable lists the Management API calls that the plugin proxy knows a scope
// for. A call that no rule matches is denied.
type ScopeTable struct {
	FormatVersion int         `json:"formatVersion"`
	Rules         []ScopeRule `json:"rules"`
}

// ScopeRule says which scopes allow one Management API call.
type ScopeRule struct {
	// Method is the HTTP method, one of GET, POST, PUT, PATCH and DELETE.
	Method string `json:"method"`

	// Path is the path template, such as /api/v2/clients/{id}. A segment in
	// braces matches any one segment.
	Path string `json:"path"`

	// AnyOf lists the scopes that allow the call. A plugin that declared at least
	// one of them may make it.
	AnyOf []string `json:"anyOf"`

	// FieldScopes lists the scopes that also allow the call because they show more
	// fields of the answer. A plugin that declared at least one of them, or one of
	// the AnyOf scopes, may make the call. A field scope allows only the routes that
	// list it.
	FieldScopes []string `json:"fieldScopes,omitempty"`
}

// FieldScopeNames returns the scopes that some rule lists in FieldScopes and no
// rule lists in AnyOf. These scopes only show more fields of calls that other
// scopes already allow, so a consent screen can present them apart from the
// scopes that open calls on their own.
func (t ScopeTable) FieldScopeNames() map[string]struct{} {
	names := make(map[string]struct{})
	opening := make(map[string]struct{})

	for _, rule := range t.Rules {
		for _, scope := range rule.FieldScopes {
			names[scope] = struct{}{}
		}

		for _, scope := range rule.AnyOf {
			opening[scope] = struct{}{}
		}
	}

	for scope := range opening {
		delete(names, scope)
	}

	return names
}

// SecretFields lists the fields that the plugin proxy removes from every
// response before the plugin sees it. The only format version is
// SecretFieldsFormatVersion.
type SecretFields struct {
	FormatVersion int `json:"formatVersion"`

	// Anywhere lists names of fields that are removed at any depth, without
	// regard to case. A name that also means something harmless, such as
	// password, does not belong here but in Paths.
	Anywhere []string `json:"anywhere,omitempty"`

	// Paths lists patterns of the members that are removed, without regard to
	// case. A pattern is relative to the root of the response: $ is the root,
	// .name is a member and [*] is any item of an array, as in
	// $[*].options.bindPassword. A pattern matches the whole path of a member and
	// nothing deeper or shallower. A step ..name, in place of .name, is a
	// descendant step: it is a member called name at any depth below the step
	// before it, as in $.actions[*]..params.basic.password, for members that
	// hold themselves, such as the nested actions of a flow.
	Paths []string `json:"paths,omitempty"`
}

// SecretFieldsFormatVersion is the format version of the secret fields that this
// package reads.
const SecretFieldsFormatVersion = 2

// Limits of the secret fields.
const (
	maxSecretNameLength  = 100
	maxSecretAnywhere    = 200
	maxSecretPaths       = 500
	maxSecretPathLength  = 300
	maxSecretPathSegment = 12

	// A path can have this many descendant steps at most.
	maxSecretDescendants = 2
)

// MaxSecretPathSegment is how many segments a secret path can have at most.
const MaxSecretPathSegment = maxSecretPathSegment

// The places of a pattern that a path has reached are kept in the bits of a
// uint32, one more than the segments, so a pattern can have 31 segments at most.
// This fails to compile if the limit is raised beyond that.
const _ = uint(31 - maxSecretPathSegment)

// AnySecretItem is the segment of a secret path that stands for any item of an
// array.
const AnySecretItem = "[*]"

// DescendantPrefix is what ParseSecretPath puts in front of the name of a
// descendant segment, which is a member at any depth below the segment before
// it. A plain name never starts with a dot, so a descendant segment is never
// mistaken for one.
const DescendantPrefix = ".."

// IsDescendantSegment reports whether a segment that ParseSecretPath returned is
// a descendant segment.
func IsDescendantSegment(segment string) bool {
	return strings.HasPrefix(segment, DescendantPrefix)
}

// CutDescendant returns the name of a descendant segment and true, or the
// segment and false for any other segment.
func CutDescendant(segment string) (string, bool) {
	name, ok := strings.CutPrefix(segment, DescendantPrefix)
	if !ok {
		return segment, false
	}

	return name, true
}

// ambiguousSecretNames are names that mean something harmless in too many
// places to be removed at any depth. They can still be part of a path.
var ambiguousSecretNames = []string{"password", "token", "key", "secret", "authentication_methods"}

// Plugin is a plugin listed in the index. The versions of a plugin are either
// listed in the index itself, or in a separate file that Ref points to. Use
// Client.Versions to get them in both cases.
type Plugin struct {
	ID          string          `json:"id"`
	Description string          `json:"description"`
	Owner       plugins.Owner   `json:"owner"`
	Homepage    string          `json:"homepage,omitempty"`
	Latest      string          `json:"latest"`
	Versions    []VersionRecord `json:"versions,omitempty"`
	Ref         *Ref            `json:"ref,omitempty"`
}

// Ref points to a file that holds the versions of a plugin. The file is pinned
// by its hash, so it does not have to be trusted.
type Ref struct {
	// Path is relative to the URL of the registry.
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// VersionRecord describes one version of a plugin.
//
// The permissions must be normalized the way plugins.Manifest.Permissions
// returns them, because PermissionsHash is checked against them as they are.
type VersionRecord struct {
	Version         string                   `json:"version"`
	Engines         *plugins.Engines         `json:"engines,omitempty"`
	Platforms       []plugins.Platform       `json:"platforms"`
	PermissionsHash string                   `json:"permissionsHash"`
	Permissions     plugins.Permissions      `json:"permissions"`
	Commands        []plugins.ConsentCommand `json:"commands"`
	Artifacts       []Artifact               `json:"artifacts"`
}

// Artifact is a downloadable build of a plugin version for one platform.
type Artifact struct {
	OS     string         `json:"os"`
	Arch   string         `json:"arch"`
	Libc   string         `json:"libc,omitempty"`
	URL    string         `json:"url"`
	SHA256 string         `json:"sha256"`
	Size   int64          `json:"size"`
	Format ArtifactFormat `json:"format"`

	// Bin is the file name of the executable inside the artifact. For the raw
	// format it is the name the downloaded file is saved as.
	Bin string `json:"bin"`
}

// Revocation marks a plugin version that must no longer run.
type Revocation struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Reason  string `json:"reason"`
}

// Deprecation marks a plugin, or one version of it, as one that should no
// longer be used.
type Deprecation struct {
	ID string `json:"id"`

	// Version is empty when the whole plugin is deprecated.
	Version     string `json:"version,omitempty"`
	Message     string `json:"message"`
	Replacement string `json:"replacement,omitempty"`
}

// The defaults for the settings that a registry leaves out of its policy.
const (
	defaultOfflineGraceDays   = 7
	defaultCheckIntervalHours = 24
	defaultMaxDownloadBytes   = 256 << 20
	defaultCommandTimeout     = "10m"
)

// Policy holds the settings that a registry hands to the CLI. A setting that is
// left out is zero, and WithDefaults replaces it with the default.
type Policy struct {
	// OfflineGraceDays is how many days after the last refresh installed plugins
	// keep running without a reachable registry.
	OfflineGraceDays int `json:"offlineGraceDays,omitempty"`

	// CheckIntervalHours is how many hours after the last refresh the index is
	// considered stale.
	CheckIntervalHours int `json:"checkIntervalHours,omitempty"`

	// MaxDownloadBytes is the largest artifact that the CLI downloads.
	MaxDownloadBytes int64 `json:"maxDownloadBytes,omitempty"`

	// DefaultTimeout is the Go duration that applies to commands that declare
	// no timeout.
	DefaultTimeout string `json:"defaultTimeout,omitempty"`

	// VersionRetention is how many old versions of a plugin to keep on disk,
	// where zero keeps all of them. It is a registry setting so that pruning can
	// start later without a change to the index, and the CLI reads it nowhere yet.
	VersionRetention int `json:"versionRetention,omitempty"`
}

// WithDefaults returns the policy with every setting that was left out set to
// its default: 7 days of offline grace, a 24 hour check interval, 256 MiB for
// downloads and a 10 minute command timeout. A version retention of zero is
// kept, as it means keeping all versions.
func (p Policy) WithDefaults() Policy {
	if p.OfflineGraceDays == 0 {
		p.OfflineGraceDays = defaultOfflineGraceDays
	}

	if p.CheckIntervalHours == 0 {
		p.CheckIntervalHours = defaultCheckIntervalHours
	}

	if p.MaxDownloadBytes == 0 {
		p.MaxDownloadBytes = defaultMaxDownloadBytes
	}

	if p.DefaultTimeout == "" {
		p.DefaultTimeout = defaultCommandTimeout
	}

	return p
}

// FindPlugin returns the plugin with the given ID.
func (i *Index) FindPlugin(id string) (Plugin, bool) {
	for _, plugin := range i.Plugins {
		if plugin.ID == id {
			return plugin, true
		}
	}

	return Plugin{}, false
}

// Revoked returns the revocation of the given plugin version, if there is one.
func (i *Index) Revoked(id, version string) (Revocation, bool) {
	for _, revocation := range i.Revocations {
		if revocation.ID == id && revocation.Version == version {
			return revocation, true
		}
	}

	return Revocation{}, false
}

// Deprecation returns the deprecation that applies to the given plugin
// version, if there is one. A deprecation of that exact version wins over a
// deprecation of the whole plugin.
func (i *Index) Deprecation(id, version string) (Deprecation, bool) {
	var whole *Deprecation

	for n, deprecation := range i.Deprecations {
		switch {
		case deprecation.ID != id:
		case deprecation.Version == version:
			return deprecation, true
		case deprecation.Version == "":
			whole = &i.Deprecations[n]
		}
	}

	if whole == nil {
		return Deprecation{}, false
	}

	return *whole, true
}

// Version returns the record of the given version from the versions listed in
// the index. It finds nothing for a plugin whose versions are in a file that Ref
// points to, so use Client.Versions for those.
func (p Plugin) Version(version string) (VersionRecord, bool) {
	for _, record := range p.Versions {
		if record.Version == version {
			return record, true
		}
	}

	return VersionRecord{}, false
}

// Platform returns the platform that the artifact is built for. It reports
// false when the OS, architecture and C library are not a supported platform.
func (a Artifact) Platform() (plugins.Platform, bool) {
	return plugins.PlatformFor(a.OS, a.Arch, a.Libc)
}

// ParseIndex validates data as an index.json and returns it. It does not check
// the signed metadata that vouches for it or the expiry, which Client does.
//
// Validation runs in these steps: the format version check, validation against
// IndexSchema, and the checks that JSON Schema cannot express. An index with a
// format version newer than this CLI understands is rejected with
// ErrUnsupportedFormat. Any other problem is returned as an error that wraps
// ErrInvalidIndex and a *plugins.ValidationError.
func ParseIndex(data []byte) (*Index, error) {
	var header struct {
		FormatVersion int `json:"formatVersion"`
	}

	if json.Unmarshal(data, &header) == nil && header.FormatVersion > supportedFormatVersion {
		return nil, fmt.Errorf("%w (the index has format version %d and this CLI understands version %d)",
			ErrUnsupportedFormat, header.FormatVersion, supportedFormatVersion)
	}

	schemas, err := compileSchemas()
	if err != nil {
		return nil, err
	}

	index, err := decode[Index](schemas.index, data, "index.json")
	if err != nil {
		return nil, err
	}

	if problems := index.semanticErrors(); len(problems) > 0 {
		return nil, newInvalidError("index.json", problems)
	}

	return &index, nil
}

// parseVersionsFile validates data as the file that a Ref points to and returns
// its versions. The latest version of the plugin must be among them.
func parseVersionsFile(data []byte, latest, what string) ([]VersionRecord, error) {
	schemas, err := compileSchemas()
	if err != nil {
		return nil, err
	}

	type versionsFile struct {
		Versions []VersionRecord `json:"versions"`
	}

	file, err := decode[versionsFile](schemas.versionsFile, data, what)
	if err != nil {
		return nil, err
	}

	problems := checkVersions("versions", file.Versions)
	if !slices.ContainsFunc(file.Versions, func(record VersionRecord) bool { return record.Version == latest }) {
		problems.Addf("versions: the latest version %q of the plugin is not listed", latest)
	}

	if len(problems) > 0 {
		return nil, newInvalidError(what, problems)
	}

	return file.Versions, nil
}

// semanticErrors runs the checks that JSON Schema cannot express.
func (i *Index) semanticErrors() plugins.ProblemList {
	var found plugins.ProblemList

	pluginPaths := make(map[string]string, len(i.Plugins))

	for n, plugin := range i.Plugins {
		path := fmt.Sprintf("plugins[%d]", n)

		found.CheckUnique(pluginPaths, plugin.ID, path, "id", "plugin id")
		found.CheckID(plugin.ID, path+".id")

		// The versions of a plugin with a ref are checked once they are fetched.
		if plugin.Ref != nil {
			continue
		}

		found = append(found, checkVersions(path+".versions", plugin.Versions)...)

		if _, ok := plugin.Version(plugin.Latest); !ok {
			found.Addf("%s.latest: version %q is not listed in versions", path, plugin.Latest)
		}
	}

	for n, revocation := range i.Revocations {
		found.CheckID(revocation.ID, fmt.Sprintf("revoked[%d].id", n))
	}

	for n, deprecation := range i.Deprecations {
		path := fmt.Sprintf("deprecated[%d]", n)

		found.CheckID(deprecation.ID, path+".id")

		if deprecation.Replacement != "" {
			found.CheckID(deprecation.Replacement, path+".replacement")
		}
	}

	// The sections are optional in the index, and the zero value stands for a
	// section that is not there. A section that is there has format version 1.
	if i.ScopeTable.FormatVersion != 0 {
		found = append(found, i.ScopeTable.problems()...)
	}

	if i.SecretFields.FormatVersion != 0 {
		found = append(found, i.SecretFields.problems()...)
	}

	if timeout := i.Policy.DefaultTimeout; timeout != "" {
		if err := plugins.CheckTimeout(timeout); err != nil {
			found.Addf("policy.defaultTimeout: %v", err)
		}
	}

	return found
}

// checkRegistry returns a problem for every plugin, revocation and deprecation
// whose ID is in a registry other than the one the index was served by. The
// registry that an ID names is the part before the slash, and an index may only
// speak for its own registry.
func (i *Index) checkRegistry(name string) plugins.ProblemList {
	var found plugins.ProblemList

	check := func(id, path string) {
		if registry, _, _ := strings.Cut(id, "/"); registry != name {
			found.Addf("%s: %q is in the registry %q, but the index comes from the registry %q", path, id, registry, name)
		}
	}

	for n, plugin := range i.Plugins {
		check(plugin.ID, fmt.Sprintf("plugins[%d].id", n))
	}

	for n, revocation := range i.Revocations {
		check(revocation.ID, fmt.Sprintf("revoked[%d].id", n))
	}

	for n, deprecation := range i.Deprecations {
		check(deprecation.ID, fmt.Sprintf("deprecated[%d].id", n))
	}

	return found
}

// Validate checks the scope table with the schema of the index and with the
// checks that the schema cannot express, which are the checks that ParseIndex
// makes. It returns an error that wraps ErrInvalidIndex and names the JSON path
// of every problem, as seen from the index. Code that gets a table from
// anywhere but ParseIndex must call it before it relies on the table.
func (t ScopeTable) Validate() error {
	if problems := t.problems(); len(problems) > 0 {
		return newInvalidError("scopeTable", problems)
	}

	return nil
}

// problems returns the problems found by the schema or, when the schema has
// none, by the checks that it cannot express.
func (t ScopeTable) problems() plugins.ProblemList {
	found, err := schemaProblems("scopeTable", func(s schemas) *jsonschema.Schema { return s.scopeTable }, t)
	if err != nil {
		return plugins.ProblemList{err.Error()}
	}

	if len(found) > 0 {
		return found
	}

	return t.extraProblems()
}

// extraProblems runs the checks on the scope table that JSON Schema cannot
// express: no dot segments, no two rules for the same call, and no scope that is
// both an alternative and a field scope of one rule.
func (t ScopeTable) extraProblems() plugins.ProblemList {
	var found plugins.ProblemList

	// Rules that only differ in the names of their parameters match the same
	// calls, so they count as the same rule.
	shapes := make(map[string]string, len(t.Rules))

	for n, rule := range t.Rules {
		rulePath := fmt.Sprintf("scopeTable.rules[%d]", n)

		segments := strings.Split(strings.TrimPrefix(rule.Path, "/api/v2/"), "/")
		for m, segment := range segments {
			if segment == "." || segment == ".." {
				found.Addf("%s.path: segment %d must not be %q", rulePath, m+1, segment)
			}

			if strings.HasPrefix(segment, "{") {
				segments[m] = "{}"
			}
		}

		for m, scope := range rule.FieldScopes {
			if slices.Contains(rule.AnyOf, scope) {
				found.Addf("%s.fieldScopes[%d]: scope %q is also in anyOf, list it in only one of them", rulePath, m, scope)
			}
		}

		shape := rule.Method + " " + strings.Join(segments, "/")
		if first, duplicate := shapes[shape]; duplicate {
			found.Addf("%s: duplicate rule for %s %s, already defined by %s", rulePath, rule.Method, rule.Path, first)
		}

		shapes[shape] = rulePath
	}

	return found
}

// Validate checks the secret fields: the format version, the shape of the names
// and of the paths, and the bounds. It is the check that ParseIndex makes. It
// returns an error that wraps ErrInvalidIndex and names the JSON path of every
// problem, as seen from the index.
func (f SecretFields) Validate() error {
	if problems := f.problems(); len(problems) > 0 {
		return newInvalidError("secretFields", problems)
	}

	return nil
}

// problems returns the problems with the secret fields. The shape and the bounds
// are checked here and not by the schema, because they decide which responses a
// plugin gets to see.
func (f SecretFields) problems() plugins.ProblemList {
	var found plugins.ProblemList

	if f.FormatVersion != SecretFieldsFormatVersion {
		found.Addf("secretFields.formatVersion: unsupported format version %d, only version %d is supported", f.FormatVersion, SecretFieldsFormatVersion)

		return found
	}

	if len(f.Anywhere) == 0 && len(f.Paths) == 0 {
		found.Addf("secretFields: lists no field, anywhere or paths must hold at least one entry")

		return found
	}

	found = append(found, f.anywhereProblems()...)
	found = append(found, f.pathProblems()...)

	return found
}

// anywhereProblems checks the names that are removed at any depth. Names are
// compared without regard to case, so two names that only differ in case are
// duplicates.
func (f SecretFields) anywhereProblems() plugins.ProblemList {
	var found plugins.ProblemList

	if len(f.Anywhere) > maxSecretAnywhere {
		found.Addf("secretFields.anywhere: has %d entries, at most %d are allowed", len(f.Anywhere), maxSecretAnywhere)
	}

	for n, name := range f.Anywhere {
		namePath := fmt.Sprintf("secretFields.anywhere[%d]", n)

		if problem := secretNameProblem(name); problem != "" {
			found.Addf("%s: %s", namePath, problem)

			continue
		}

		if isAmbiguousSecretName(name) {
			found.Addf("%s: name %q is too ambiguous to be removed at any depth, list the paths that hold it in secretFields.paths", namePath, name)
		}

		for m, earlier := range f.Anywhere[:n] {
			if strings.EqualFold(earlier, name) {
				found.Addf("%s: duplicate name %q, already used by secretFields.anywhere[%d]", namePath, name, m)

				break
			}
		}
	}

	return found
}

// pathProblems checks the patterns of the members that are removed.
func (f SecretFields) pathProblems() plugins.ProblemList {
	var found plugins.ProblemList

	if len(f.Paths) > maxSecretPaths {
		found.Addf("secretFields.paths: has %d entries, at most %d are allowed", len(f.Paths), maxSecretPaths)
	}

	for n, pattern := range f.Paths {
		patternPath := fmt.Sprintf("secretFields.paths[%d]", n)

		if _, err := ParseSecretPath(pattern); err != nil {
			found.Addf("%s: %v", patternPath, err)

			continue
		}

		for m, earlier := range f.Paths[:n] {
			if strings.EqualFold(earlier, pattern) {
				found.Addf("%s: duplicate path %q, already used by secretFields.paths[%d]", patternPath, pattern, m)

				break
			}
		}
	}

	return found
}

// isAmbiguousSecretName reports whether a name is one of ambiguousSecretNames,
// without regard to case.
func isAmbiguousSecretName(name string) bool {
	return slices.ContainsFunc(ambiguousSecretNames, func(ambiguous string) bool { return strings.EqualFold(ambiguous, name) })
}

// secretNameProblem returns what is wrong with a member name in secret fields,
// or the empty string when it is fine. A name never holds what the syntax of a
// path uses, so it cannot be mistaken for more than one member.
func secretNameProblem(name string) string {
	switch {
	case name == "":
		return "name must not be empty"
	case utf8.RuneCountInString(name) > maxSecretNameLength:
		return fmt.Sprintf("name is longer than %d characters", maxSecretNameLength)
	case !utf8.ValidString(name):
		return "name is not valid UTF-8"
	}

	for _, r := range name {
		if strings.ContainsRune(".[]$", r) || unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Sprintf("name %q must not hold %q, a space or a control character", name, ".[]$")
		}
	}

	return ""
}

// ParseSecretPath parses a pattern of secretFields.paths into its segments, in
// the order of the path from the root of the response. A segment is the name of
// a member, as written, AnySecretItem for any item of an array, or the name of a
// descendant step with DescendantPrefix in front of it. A name never equals
// AnySecretItem, because a name cannot hold brackets. The pattern is $ followed
// by one or more segments, each a dot and a name, [*], or two dots and a name,
// and it must end in a name, because a pattern points at a member.
//
// A descendant step ..name takes the place of .name and matches a member called
// name at any depth below the step before it, through any objects and arrays,
// including a direct child. A pattern can have two of them at most, it cannot
// start with one because the same is what anywhere is for, and what follows the
// last one must not be a single ambiguous name, because that would remove every
// such member below one place: it holds at least two names, or its last name is
// not one of the ambiguous names.
func ParseSecretPath(pattern string) ([]string, error) {
	if len(pattern) > maxSecretPathLength {
		return nil, fmt.Errorf("path is longer than %d characters", maxSecretPathLength)
	}

	rest, ok := strings.CutPrefix(pattern, "$")
	if !ok {
		return nil, fmt.Errorf("path %q must start with $", pattern)
	}

	var (
		segments    []string
		descendants int
	)

	for rest != "" {
		if after, isItem := strings.CutPrefix(rest, AnySecretItem); isItem {
			segments = append(segments, AnySecretItem)
			rest = after

			continue
		}

		prefix := "."
		isDescendant := strings.HasPrefix(rest, DescendantPrefix)

		if isDescendant {
			prefix = DescendantPrefix

			switch {
			case len(segments) == 0:
				return nil, fmt.Errorf("path %q starts with a descendant step, use anywhere for a name at any depth", pattern)
			case descendants == maxSecretDescendants:
				return nil, fmt.Errorf("path %q has more than %d descendant steps, at most %d are allowed", pattern, maxSecretDescendants, maxSecretDescendants)
			}

			descendants++
		}

		after, isMember := strings.CutPrefix(rest, prefix)
		if !isMember {
			return nil, fmt.Errorf("path %q has an unexpected character at %q, a segment is .name, ..name or [*]", pattern, rest[:1])
		}

		if isDescendant && (after == "" || after[0] == '.' || after[0] == '[') {
			return nil, fmt.Errorf("path %q has a descendant step that is not followed by a name, it is ..name", pattern)
		}

		// The name ends where the next segment starts.
		end := strings.IndexAny(after, ".[")
		if end < 0 {
			end = len(after)
		}

		if problem := secretNameProblem(after[:end]); problem != "" {
			return nil, fmt.Errorf("path %q has a bad segment: %s", pattern, problem)
		}

		if isDescendant {
			segments = append(segments, DescendantPrefix+after[:end])
		} else {
			segments = append(segments, after[:end])
		}

		rest = after[end:]
	}

	switch {
	case len(segments) == 0:
		return nil, fmt.Errorf("path %q has no segment, it must end in a member name", pattern)
	case len(segments) > maxSecretPathSegment:
		return nil, fmt.Errorf("path %q has %d segments, at most %d are allowed", pattern, len(segments), maxSecretPathSegment)
	case segments[len(segments)-1] == AnySecretItem:
		return nil, fmt.Errorf("path %q ends in [*], it must end in a member name", pattern)
	}

	if err := checkDescendantTail(pattern, segments); err != nil {
		return nil, err
	}

	return segments, nil
}

// checkDescendantTail checks what follows the last descendant step of a path,
// that step included: it holds at least two names, or its last name is not
// ambiguous. The last segment of the path is a name.
func checkDescendantTail(pattern string, segments []string) error {
	last := -1

	for n, segment := range segments {
		if IsDescendantSegment(segment) {
			last = n
		}
	}

	if last < 0 {
		return nil
	}

	names := 0

	for _, segment := range segments[last:] {
		if segment != AnySecretItem {
			names++
		}
	}

	name, _ := CutDescendant(segments[len(segments)-1])
	if names < 2 && isAmbiguousSecretName(name) {
		return fmt.Errorf("path %q ends in the ambiguous name %q right after a descendant step, add the member that holds it, as in ..params.%s, or use a name that is not ambiguous", pattern, name, name)
	}

	return nil
}

// MatchSecretPath reports whether a pattern, as ParseSecretPath returned it,
// matches the path of a member. The path holds one string for every step from
// the root of the response: the name of a member, as written, or AnySecretItem
// for an array item. Names are compared without regard to case. A pattern
// matches the whole path and nothing deeper or shallower, and a descendant
// segment matches one or more steps of the path, the last of which is the
// member it names.
//
// It follows the pattern with the set of the places in it that the steps so far
// can have reached, so the work is bound by the length of the path times the
// length of the pattern, whatever the number of descendant steps.
//
// The path holds strings, so a member that is called "[*]" cannot be told from
// an array item. The proxy tells them apart, because it reads the body, so it
// does not use this function.
func MatchSecretPath(pattern, path []string) bool {
	// A pattern that ParseSecretPath returned is never longer than this.
	if len(pattern) > maxSecretPathSegment {
		return false
	}

	// Bit n is set when the first n segments of the pattern match the steps that
	// were read.
	reached := uint32(1)

	for _, step := range path {
		var next uint32

		for n, segment := range pattern {
			if reached&(1<<n) == 0 {
				continue
			}

			if name, isDescendant := CutDescendant(segment); isDescendant {
				// A descendant step may also be passed through.
				next |= 1 << n

				if strings.EqualFold(name, step) {
					next |= 1 << (n + 1)
				}
			} else if strings.EqualFold(segment, step) {
				next |= 1 << (n + 1)
			}
		}

		if next == 0 {
			return false
		}

		reached = next
	}

	return reached&(1<<len(pattern)) != 0
}

// checkVersions runs the checks that JSON Schema cannot express on the version
// records found at path.
func checkVersions(path string, versions []VersionRecord) plugins.ProblemList {
	var found plugins.ProblemList

	versionPaths := make(map[string]string, len(versions))

	for n, record := range versions {
		recordPath := fmt.Sprintf("%s[%d]", path, n)

		found.CheckUnique(versionPaths, record.Version, recordPath, "version", "version")
		found = append(found, checkArtifacts(recordPath, record)...)

		commandPaths := make(map[string]string, len(record.Commands))
		for c, command := range record.Commands {
			found.CheckUnique(commandPaths, command.Name, fmt.Sprintf("%s.commands[%d]", recordPath, c), "name", "command name")
		}

		normalized := plugins.NormalizePermissions(record.Permissions)
		permissionsPath := recordPath + ".permissions"
		checkNormalized(&found, permissionsPath+".scopes", record.Permissions.Scopes, normalized.Scopes)
		checkNormalized(&found, permissionsPath+".hosts", record.Permissions.Hosts, normalized.Hosts)
		checkNormalized(&found, permissionsPath+".files", record.Permissions.Files, normalized.Files)
		checkNormalized(&found, permissionsPath+".env", record.Permissions.Env, normalized.Env)
		checkNormalized(&found, permissionsPath+".secrets", record.Permissions.Secrets, normalized.Secrets)

		found = append(found, checkRecordSecrets(permissionsPath, record.Permissions.Secrets)...)

		if want := plugins.ConsentHash(record.Permissions, record.Commands); record.PermissionsHash != want {
			found.Addf("%s.permissionsHash: %q does not match %q, the hash of permissions and commands", recordPath, record.PermissionsHash, want)
		}
	}

	return found
}

// checkRecordSecrets checks the secret paths that a version record asks to keep,
// which are listed at permissionsPath. Every path must be one that
// ParseSecretPath accepts, because the proxy compiles it with the same grammar
// as secretFields.paths. The JSON schema only checks the shape of a path. A path
// can be listed more than once, because the record is the union of all commands
// and two commands can ask for the same path with different reasons or in
// another case.
func checkRecordSecrets(permissionsPath string, secrets []plugins.SecretPermission) plugins.ProblemList {
	var found plugins.ProblemList

	for n, secret := range secrets {
		secretPath := fmt.Sprintf("%s.secrets[%d]", permissionsPath, n)

		if _, err := ParseSecretPath(secret.Path); err != nil {
			found.Addf("%s.path: %v", secretPath, err)
		}
	}

	return found
}

// checkArtifacts checks that every artifact of a version record is for a
// supported platform that the record lists, that no platform has two artifacts,
// and that the executable of a Windows artifact is an .exe file. The record is
// at recordPath.
func checkArtifacts(recordPath string, record VersionRecord) plugins.ProblemList {
	var found plugins.ProblemList

	artifactPaths := make(map[plugins.Platform]string, len(record.Artifacts))

	for n, artifact := range record.Artifacts {
		artifactPath := fmt.Sprintf("%s.artifacts[%d]", recordPath, n)

		platform, ok := artifact.Platform()

		switch first, duplicate := artifactPaths[platform]; {
		case !ok:
			found.Addf("%s: os %q, arch %q and libc %q are not a supported platform", artifactPath, artifact.OS, artifact.Arch, artifact.Libc)
		case !slices.Contains(record.Platforms, platform):
			found.Addf("%s: platform %q is not listed in platforms", artifactPath, platform)
		case duplicate:
			found.Addf("%s: duplicate artifact for platform %q, already used by %s", artifactPath, platform, first)
		}

		// A script cannot be a plugin: Windows runs .bat and .cmd files through the
		// command interpreter, which does not read the arguments the way a program
		// does.
		if ok && platform.OS() == "windows" && !strings.HasSuffix(strings.ToLower(artifact.Bin), ".exe") {
			found.Addf("%s.bin: %q must end in .exe, because a plugin on Windows is a program and not a .bat or .cmd script", artifactPath, artifact.Bin)
		}

		artifactPaths[platform] = artifactPath
	}

	return found
}

// checkNormalized adds a problem when a list of permissions is not the same as
// its normalized form, which is sorted and free of exact duplicates. Two scopes
// with the same name and a different reason or optional value are different
// entries and both stay. The consent hash is calculated from the normalized
// form, so the list that people are shown must be the same list.
func checkNormalized[T comparable](found *plugins.ProblemList, path string, got, normalized []T) {
	if !slices.Equal(got, normalized) {
		found.Addf("%s: not normalized, must be sorted and free of exact duplicates, as plugins.Manifest.Permissions returns them", path)
	}
}

// rejectCaseVariants reports every object key that is only a case variant of a
// field of typ, sorted. The standard library decoder matches field names without
// regard to case while the schema does not, so a key such as "Homepage" would be
// decoded without ever being validated. Fields that typ does not know at all
// are left alone, because the index ignores them on purpose.
func rejectCaseVariants(value any, typ reflect.Type) []string {
	var problems []string

	collectCaseVariants(&problems, "", value, typ)
	slices.Sort(problems)

	return problems
}

// collectCaseVariants adds the problems that rejectCaseVariants reports to
// problems.
func collectCaseVariants(problems *[]string, path string, value any, typ reflect.Type) {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}

	switch value := value.(type) {
	case []any:
		if typ.Kind() != reflect.Slice {
			return
		}

		for n, item := range value {
			collectCaseVariants(problems, fmt.Sprintf("%s[%d]", path, n), item, typ.Elem())
		}
	case map[string]any:
		if typ.Kind() != reflect.Struct {
			return
		}

		fields := make(map[string]reflect.Type, typ.NumField())
		for field := range typ.Fields() {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if name != "" && name != "-" {
				fields[name] = field.Type
			}
		}

		for key, child := range value {
			childPath := key
			if path != "" {
				childPath = path + "." + key
			}

			if fieldType, ok := fields[key]; ok {
				collectCaseVariants(problems, childPath, child, fieldType)
				continue
			}

			for name := range fields {
				if strings.EqualFold(name, key) {
					*problems = append(*problems, fmt.Sprintf("%s: field name must be written as %q", childPath, name))
				}
			}
		}
	}
}
