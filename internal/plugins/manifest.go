// Package plugins defines the plugin.json manifest contract that Auth0 CLI
// plugins ship with, and the validation shared by the CLI, the plugin catalog
// and the plugin developer tooling.
package plugins

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// schemaURL identifies the embedded schema. The schema is only ever loaded
// from ManifestSchema and is never fetched from this address.
const schemaURL = "https://raw.githubusercontent.com/auth0/cli-plugins-registry/main/schema/plugin.v1.schema.json"

// manifestSchema holds the embedded JSON Schema.
//
//go:embed schema/plugin.schema.json
var manifestSchema []byte

// ManifestSchema returns the JSON Schema (draft 2020-12) that describes
// plugin.json. It is embedded so that the CLI, `plugin dev validate` and the
// plugin catalog can all publish and enforce the exact same file. The caller
// gets its own copy of the bytes, so changing them cannot affect validation.
func ManifestSchema() []byte {
	return slices.Clone(manifestSchema)
}

// Platform is a platform that a plugin ships a binary for.
type Platform string

// The platforms a plugin can ship binaries for.
const (
	PlatformDarwinArm64    Platform = "darwin-arm64"
	PlatformDarwinX64      Platform = "darwin-x64"
	PlatformLinuxX64       Platform = "linux-x64"
	PlatformLinuxArm64     Platform = "linux-arm64"
	PlatformLinuxX64Musl   Platform = "linux-x64-musl"
	PlatformLinuxArm64Musl Platform = "linux-arm64-musl"
	PlatformWindowsX64     Platform = "windows-x64"
)

// The C libraries that Libc can report for a Linux platform.
const (
	libcGlibc = "glibc"
	libcMusl  = "musl"
)

// platformInfo describes the parts of a platform.
type platformInfo struct {
	platform Platform
	os       string
	arch     string
	libc     string
}

// knownPlatforms lists every platform in a stable order.
var knownPlatforms = []platformInfo{
	{PlatformDarwinArm64, "darwin", "arm64", ""},
	{PlatformDarwinX64, "darwin", "x64", ""},
	{PlatformLinuxX64, "linux", "x64", libcGlibc},
	{PlatformLinuxArm64, "linux", "arm64", libcGlibc},
	{PlatformLinuxX64Musl, "linux", "x64", libcMusl},
	{PlatformLinuxArm64Musl, "linux", "arm64", libcMusl},
	{PlatformWindowsX64, "windows", "x64", ""},
}

// AllPlatforms returns every platform a plugin can ship a binary for.
func AllPlatforms() []Platform {
	platforms := make([]Platform, 0, len(knownPlatforms))
	for _, info := range knownPlatforms {
		platforms = append(platforms, info.platform)
	}

	return platforms
}

// PlatformFor returns the platform with the given operating system, CPU
// architecture and C library, written the way the manifest names them. The C
// library is empty for every platform that is not a Linux one. It reports false
// when there is no such platform.
func PlatformFor(os, arch, libc string) (Platform, bool) {
	for _, info := range knownPlatforms {
		if info.os == os && info.arch == arch && info.libc == libc {
			return info.platform, true
		}
	}

	return "", false
}

// info returns the parts of the platform, or the zero value for an unknown one.
func (p Platform) info() platformInfo {
	for _, info := range knownPlatforms {
		if info.platform == p {
			return info
		}
	}

	return platformInfo{}
}

// OS returns the operating system of the platform, such as "darwin", "linux" or
// "windows". It is empty for an unknown platform.
func (p Platform) OS() string {
	return p.info().os
}

// Arch returns the CPU architecture of the platform as the manifest names it,
// which is "arm64" or "x64". It is empty for an unknown platform.
func (p Platform) Arch() string {
	return p.info().arch
}

// Libc returns the C library of a Linux platform, either "glibc" or "musl". It
// is empty for every other platform.
func (p Platform) Libc() string {
	return p.info().libc
}

// FlagType is the type of value a plugin flag accepts.
type FlagType string

// The flag types a plugin can declare.
const (
	FlagTypeString      FlagType = "string"
	FlagTypeBool        FlagType = "bool"
	FlagTypeInt         FlagType = "int"
	FlagTypeFloat       FlagType = "float"
	FlagTypeStringArray FlagType = "stringArray"
)

// FileAccess is the kind of access a plugin asks for on a file system location.
type FileAccess string

// The file accesses a plugin can ask for.
const (
	FileAccessRead  FileAccess = "read"
	FileAccessWrite FileAccess = "write"
)

// reservedFlagNames lists the flags owned by the CLI itself. A plugin command
// cannot declare a flag with one of these names.
//
// The list is static because the manifest validator cannot see the commands of
// the CLI. A test in internal/cli fails when a persistent flag of the root
// command, an output flag or help is missing from it.
var reservedFlagNames = []string{
	"tenant",
	"json",
	"json-compact",
	"csv",
	"agent-mode",
	"no-input",
	"no-color",
	"debug",
	"help",
}

// reservedFlagShorthands lists the single letter flags owned by the CLI
// itself. A plugin command cannot declare a flag with one of these shorthands.
// The CLI's persistent flags have no shorthand, so the only reserved one comes
// from cobra's built-in help flag. A test in internal/cli fails when a flag of
// the CLI gets another shorthand.
var reservedFlagShorthands = []string{
	"h",
}

// reservedEnvPrefixes lists the environment variable prefixes that the CLI
// owns, so a plugin cannot ask for variables that start with them. AUTH0_ covers
// the credentials of the CLI (AUTH0_DOMAIN, AUTH0_CLIENT_ID, AUTH0_CLIENT_SECRET,
// AUTH0_API_TOKEN), the settings it reads (AUTH0_CLI_) and the variables it sets
// for plugins (AUTH0_PLUGIN_). The comparison ignores case.
var reservedEnvPrefixes = []string{
	"AUTH0_",
}

// Manifest is the parsed content of a plugin.json file.
//
// A plugin adds commands to the CLI under its own name. The command whose name
// equals the plugin name (see RootCommand) is the root command and runs as
// `auth0 <plugin>`. Every other command name is relative to the plugin, so a
// command named "scan secrets" runs as `auth0 <plugin> scan secrets`. The
// command list is flat, see Command.
type Manifest struct {
	Schema      string     `json:"$schema,omitempty"`
	ID          string     `json:"id"`
	Version     string     `json:"version"`
	APIVersion  int        `json:"apiVersion"`
	Description string     `json:"description"`
	Owner       Owner      `json:"owner"`
	Homepage    string     `json:"homepage,omitempty"`
	Engines     *Engines   `json:"engines,omitempty"`
	Platforms   []Platform `json:"platforms"`
	Commands    []Command  `json:"commands"`
}

// Owner identifies who maintains a plugin and where to report problems.
type Owner struct {
	Team string `json:"team"`
	Bugs string `json:"bugs"`
}

// Engines holds version constraints on the environment a plugin runs in.
//
// Auth0CLI is one or more space separated comparators that must all match, for
// example ">=1.39.0 <2.0.0". Each comparator is an operator (>=, <=, >, < or =)
// followed by MAJOR.MINOR.PATCH and an optional semver prerelease. Build
// metadata is not allowed.
//
// A comparator without a prerelease, such as ">=1.41.0", compares only
// MAJOR.MINOR.PATCH, so a beta build of 1.41.0 satisfies it. A comparator with
// a prerelease, such as ">=1.41.0-beta.3", compares the full version including
// the prerelease. The grammar is checked here but evaluating the constraint is
// left to the code that installs plugins.
type Engines struct {
	Auth0CLI string `json:"auth0-cli"`
}

// Command is a single command that a plugin adds to the CLI.
//
// Name has 1 to 3 words separated by exactly one space, for example "scan" or
// "scan secrets", and each word is a lowercase letter followed by lowercase
// letters, digits or hyphens. The list of commands is flat: every command has
// its own flags, permissions, timeout, output and interactive value, and full
// names are unique. A name can be the start of another name, so "scan" and
// "scan secrets" can both exist, and no entry is needed for a parent that
// only groups other commands. The name of the root command is a single word,
// the plugin name.
type Command struct {
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Flags       []Flag       `json:"flags,omitempty"`
	ExitCodes   []ExitCode   `json:"exitCodes,omitempty"`
	Interactive bool         `json:"interactive"`
	Timeout     string       `json:"timeout,omitempty"`
	GracePeriod string       `json:"gracePeriod,omitempty"`
	Output      *Output      `json:"output,omitempty"`
	Permissions *Permissions `json:"permissions,omitempty"`
}

// Unlimited reports whether the command declares that it may run with no time
// limit, which is a timeout of TimeoutNone.
func (c Command) Unlimited() bool {
	return c.Timeout == TimeoutNone
}

// Grace returns how long the plugin of the command gets between the request to
// stop and the kill: its gracePeriod, or DefaultGracePeriod when it sets none or
// the value is not a duration. It is not part of the consent hash.
func (c Command) Grace() time.Duration {
	if c.GracePeriod == "" {
		return DefaultGracePeriod
	}

	grace, err := time.ParseDuration(c.GracePeriod)
	if err != nil || grace <= 0 {
		return DefaultGracePeriod
	}

	return grace
}

// Flag describes a flag that a plugin command accepts.
//
// Default, Enum and Required are metadata. The CLI shows them in help, shell
// completion and the agent schema, and `plugin dev validate` checks them, but
// the CLI does not enforce them: the plugin receives the flags exactly as the
// user typed them and is responsible for applying its own default and for
// rejecting a value that is not allowed.
//
// Default is the text form of the default value, so a bool is "true" or
// "false" and a number is written in decimal form, such as "10", "-3", "0.5" or
// "1e3", without a plus sign, leading zeros, another base or digit separators.
// Enum lists the values the
// flag allows, and two int or float values that are the same number, such as
// "1" and "1.0", count as a duplicate. For a stringArray flag it applies to
// each element. Required marks a
// flag the user must pass.
type Flag struct {
	Name        string   `json:"name"`
	Shorthand   string   `json:"shorthand,omitempty"`
	Type        FlagType `json:"type"`
	Description string   `json:"description"`
	Default     string   `json:"default,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	Required    bool     `json:"required,omitempty"`
}

// ExitCode documents one exit code of a plugin command.
//
// Exit codes are documentation only. The CLI shows them in plugin info, help
// and the agent schema. They do not decide whether the exit code of the plugin
// is passed on to the caller, and they are not part of the consent hash.
type ExitCode struct {
	Code    int    `json:"code"`
	Meaning string `json:"meaning"`
}

// Output declares the output modes a plugin command supports.
type Output struct {
	JSON      bool `json:"json"`
	CSV       bool `json:"csv"`
	AgentMode bool `json:"agentMode"`
}

// compileSchema compiles the embedded schema on first use and reuses the result.
var compileSchema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(manifestSchema))
	if err != nil {
		return nil, fmt.Errorf("failed to read the plugin manifest schema: %w", err)
	}

	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(schemaURL, doc); err != nil {
		return nil, fmt.Errorf("failed to load the plugin manifest schema: %w", err)
	}

	schema, err := compiler.Compile(schemaURL)
	if err != nil {
		return nil, fmt.Errorf("failed to compile the plugin manifest schema: %w", err)
	}

	return schema, nil
})

// decodeDocument decodes data into generic values, with numbers kept as
// json.Number, or reports that data is not valid JSON or has a duplicate key.
func decodeDocument(data []byte) (any, error) {
	document, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return nil, &ValidationError{Errors: []string{fmt.Sprintf("manifest is not valid JSON: %v", err)}}
	}

	if err := RejectDuplicateKeys(data); err != nil {
		return nil, &ValidationError{Errors: []string{err.Error()}}
	}

	return document, nil
}

// ParseManifest validates data as a plugin.json manifest and returns it.
//
// It is strict: any field that this version of the package does not know, and
// any apiVersion other than 1, is rejected. Use it where a manifest is being
// authored or published, such as `plugin dev validate` and the plugin catalog.
// Use ParseInstalledManifest to read a manifest that is already installed.
//
// Validation runs in three steps: a JSON syntax check, validation against
// ManifestSchema, and the checks that JSON Schema cannot express (positive
// timeouts, unique names, names reserved by the CLI, and flag defaults and
// allowed values that fit the flag type). Problems are returned
// as a *ValidationError that lists all of the problems found in the schema step
// and, when the schema step passes, all of the Go-only problems.
func ParseManifest(data []byte) (*Manifest, error) {
	instance, err := decodeDocument(data)
	if err != nil {
		return nil, err
	}

	schema, err := compileSchema()
	if err != nil {
		return nil, err
	}

	if err := schema.Validate(instance); err != nil {
		if problems := SchemaProblems(err); problems != nil {
			return nil, &ValidationError{Errors: problems}
		}

		return nil, err
	}

	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, &ValidationError{Errors: []string{fmt.Sprintf("manifest could not be decoded: %v", err)}}
	}

	if problems := manifest.semanticErrors(); len(problems) > 0 {
		return nil, &ValidationError{Errors: problems}
	}

	return &manifest, nil
}

// RootCommand returns the command whose name equals the plugin name, or nil if
// the manifest has no such command. The root command runs as `auth0 <plugin>`
// and its name is a single word, the plugin name. Every other command name is
// relative to the plugin and runs as `auth0 <plugin> <name>`, where the name can
// have up to three words, such as `auth0 <plugin> scan secrets`.
func (m *Manifest) RootCommand() *Command {
	name := m.Name()

	for i := range m.Commands {
		if m.Commands[i].Name == name {
			return &m.Commands[i]
		}
	}

	return nil
}

// NameOf returns the plugin name of a plugin ID, which is the part after the
// registry. An ID without a slash is returned unchanged.
func NameOf(id string) string {
	_, name, found := strings.Cut(id, "/")
	if !found {
		return id
	}

	return name
}

// idPattern is the form of a plugin ID, registry/name. It is the pattern that
// the manifest and index schemas use, and what makes an ID safe to use as a path.
var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*/[a-z0-9][a-z0-9-]*$`)

// windowsDeviceNames are the names that Windows reserves for devices, with or
// without an extension, in any case.
var windowsDeviceNames = []string{
	"con", "prn", "aux", "nul",
	"com1", "com2", "com3", "com4", "com5", "com6", "com7", "com8", "com9",
	"lpt1", "lpt2", "lpt3", "lpt4", "lpt5", "lpt6", "lpt7", "lpt8", "lpt9",
}

// IsWindowsDeviceName reports whether name is one that Windows reserves for a
// device: con, prn, aux, nul, com1 to com9 and lpt1 to lpt9, in any case, with or
// without an extension (such as con.txt), and with spaces before the extension
// or the end. Windows does not allow such a name for a file or a directory, so
// the rule applies on every system, which lets what installs on one system
// install on all of them.
func IsWindowsDeviceName(name string) bool {
	stem, _, _ := strings.Cut(name, ".")

	return slices.Contains(windowsDeviceNames, strings.ToLower(strings.TrimRight(stem, " ")))
}

// ValidateID returns an error when id is not a plugin ID that can be used on
// every system. A plugin ID is registry/name: both parts use lowercase letters,
// digits and hyphens and start with a letter or a digit, which leaves no dot, no
// space and no separator to trip over. Both parts also become directory names,
// so neither may be a name that Windows reserves for a device, even on a system
// where that would work. Every place that accepts a plugin ID, from a manifest, a
// registry index, a lock file, an approval or the command line, uses this one
// check.
func ValidateID(id string) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("%q is not a plugin ID in the form registry/name", id)
	}

	for part := range strings.SplitSeq(id, "/") {
		if IsWindowsDeviceName(part) {
			return fmt.Errorf("%q is not a plugin ID in the form registry/name: %q cannot be a directory name because it is a device name on Windows", id, part)
		}
	}

	return nil
}

// Name returns the plugin name, which is the part of the ID after the registry.
func (m *Manifest) Name() string {
	return NameOf(m.ID)
}

// semanticErrors runs the checks that JSON Schema cannot express.
func (m *Manifest) semanticErrors() []string {
	var found ProblemList

	// The schema checks the form of the ID. The names that Windows reserves
	// are refused here, because the pattern cannot say it.
	if err := ValidateID(m.ID); err != nil {
		found.Addf("id: %v", err)
	}

	commandNames := make(map[string]string, len(m.Commands))

	for i, command := range m.Commands {
		commandPath := itemPath("", "commands", i)

		found.CheckUnique(commandNames, command.Name, commandPath, "name", "command name")

		if command.Timeout != "" {
			if err := CheckCommandTimeout(command.Timeout); err != nil {
				found.Addf("%s.timeout: %v", commandPath, err)
			}
		}

		if command.GracePeriod != "" {
			if err := CheckGracePeriod(command.GracePeriod); err != nil {
				found.Addf("%s.gracePeriod: %v", commandPath, err)
			}
		}

		exitCodes := make(map[string]string, len(command.ExitCodes))

		for j, exitCode := range command.ExitCodes {
			found.CheckUnique(exitCodes, strconv.Itoa(exitCode.Code), itemPath(commandPath, "exitCodes", j), "code", "exit code")
		}

		flagNames := make(map[string]string, len(command.Flags))
		flagShorthands := make(map[string]string, len(command.Flags))

		for j, flag := range command.Flags {
			flagPath := itemPath(commandPath, "flags", j)

			if slices.Contains(reservedFlagNames, flag.Name) {
				found.Addf("%s.name: flag %q collides with a flag owned by the CLI", flagPath, flag.Name)
			}
			found.CheckUnique(flagNames, flag.Name, flagPath, "name", "flag name")
			found.checkFlagMetadata(flagPath, flag)

			if flag.Shorthand == "" {
				continue
			}

			if slices.Contains(reservedFlagShorthands, flag.Shorthand) {
				found.Addf("%s.shorthand: shorthand %q collides with a shorthand owned by the CLI", flagPath, flag.Shorthand)
			}
			found.CheckUnique(flagShorthands, flag.Shorthand, flagPath, "shorthand", "shorthand")
		}

		if command.Permissions == nil {
			continue
		}

		scopeNames := make(map[string]string, len(command.Permissions.Scopes))

		for j, scope := range command.Permissions.Scopes {
			found.CheckUnique(scopeNames, scope.Name, itemPath(commandPath+".permissions", "scopes", j), "name", "scope name")
		}

		secretPaths := make(map[string]string, len(command.Permissions.Secrets))

		for j, secret := range command.Permissions.Secrets {
			secretPath := itemPath(commandPath+".permissions", "secrets", j)

			if first, duplicate := secretPaths[strings.ToLower(secret.Path)]; duplicate {
				found.Addf("%s.path: duplicate secret path %q, already used by %s", secretPath, secret.Path, first)
				continue
			}

			secretPaths[strings.ToLower(secret.Path)] = secretPath
		}

		hostNames := make(map[string]string, len(command.Permissions.Hosts))

		for j, host := range command.Permissions.Hosts {
			found.CheckUnique(hostNames, host.Host, itemPath(commandPath+".permissions", "hosts", j), "host", "host")
		}

		filePaths := make(map[string]string, len(command.Permissions.Files))

		for j, file := range command.Permissions.Files {
			filePath := itemPath(commandPath+".permissions", "files", j)
			key := string(file.Access) + " " + file.Path

			if first, duplicate := filePaths[key]; duplicate {
				found.Addf("%s.path: duplicate file path %q with access %q, already used by %s", filePath, file.Path, file.Access, first)
				continue
			}

			filePaths[key] = filePath
		}

		envNames := make(map[string]string, len(command.Permissions.Env))

		for j, env := range command.Permissions.Env {
			found.CheckUnique(envNames, env.Name, itemPath(commandPath+".permissions", "env", j), "name", "environment variable name")

			reserved := slices.ContainsFunc(reservedEnvPrefixes, func(prefix string) bool {
				return strings.HasPrefix(strings.ToUpper(env.Name), prefix)
			})
			if reserved {
				found.Addf("%s.name: %q uses a prefix reserved by the CLI (%s)",
					itemPath(commandPath+".permissions", "env", j), env.Name, strings.Join(reservedEnvPrefixes, ", "))
			}
		}
	}

	return found
}

// decimalIntPattern and decimalFloatPattern are the number forms that a flag
// default or enum value can use. They are the forms that every language parses
// the same way, so they leave out a leading plus sign, leading zeros, hex,
// digit separators, a bare decimal point and the words Inf and NaN, which Go
// accepts but other implementations do not.
var (
	decimalIntPattern   = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)
	decimalFloatPattern = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)
)

// flagValueProblem returns what is wrong with value as a value of a flag of the
// given type, or an empty string when it is fine. Strings and string arrays
// accept any text, which the schema has already limited.
func flagValueProblem(flagType FlagType, value string) string {
	switch flagType {
	case FlagTypeBool:
		if value != "true" && value != "false" {
			return `is not a valid bool, use "true" or "false"`
		}
	case FlagTypeInt:
		if _, ok := parseFlagInt(value); !ok {
			return `is not a valid int, use a decimal whole number that fits in 64 bits such as "10"`
		}
	case FlagTypeFloat:
		if _, ok := parseFlagFloat(value); !ok {
			return `is not a valid float, use a finite decimal number such as "0.5" or "1e3"`
		}
	case FlagTypeString, FlagTypeStringArray:
	}

	return ""
}

// parseFlagInt parses value as an int flag value, which is a decimal whole
// number without a plus sign or leading zeros that fits in 64 bits.
func parseFlagInt(value string) (int64, bool) {
	if !decimalIntPattern.MatchString(value) {
		return 0, false
	}

	number, err := strconv.ParseInt(value, 10, 64)

	return number, err == nil
}

// parseFlagFloat parses value as a float flag value, which is a finite decimal
// number in the plain or exponent form.
func parseFlagFloat(value string) (float64, bool) {
	if !decimalFloatPattern.MatchString(value) {
		return 0, false
	}

	number, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
		return 0, false
	}

	return number, true
}

// flagValueKey returns a text that is the same for every way of writing the
// same number as an int or float flag value, such as "1", "1.0" and "1e0" for a
// float. It returns false when value is not a valid number of that type.
func flagValueKey(flagType FlagType, value string) (string, bool) {
	switch flagType {
	case FlagTypeInt:
		number, ok := parseFlagInt(value)

		return strconv.FormatInt(number, 10), ok
	case FlagTypeFloat:
		number, ok := parseFlagFloat(value)
		if number == 0 {
			number = 0
		}

		return strconv.FormatFloat(number, 'g', -1, 64), ok
	case FlagTypeString, FlagTypeBool, FlagTypeStringArray:
	}

	return "", false
}

// enumHasValue reports whether value is one of the enum values of the flag. An
// int or float value is compared by its number, so the default "1.0" matches the
// enum value "1" of a float flag. Any other value is compared as text.
func enumHasValue(flag Flag, value string) bool {
	if key, numeric := flagValueKey(flag.Type, value); numeric {
		return slices.ContainsFunc(flag.Enum, func(candidate string) bool {
			candidateKey, ok := flagValueKey(flag.Type, candidate)

			return ok && candidateKey == key
		})
	}

	return slices.Contains(flag.Enum, value)
}

// checkFlagMetadata adds a problem for every default, enum or required value of
// the flag at path that does not fit the flag type or contradicts another one.
func (p *ProblemList) checkFlagMetadata(path string, flag Flag) {
	if flag.Required && flag.Default != "" {
		p.Addf("%s.default: flag %q is required, so it cannot also have a default, remove the default or set required to false", path, flag.Name)
	}

	switch flag.Type {
	case FlagTypeBool:
		if flag.Required {
			p.Addf("%s.required: a bool flag cannot be required, remove required or use another flag type", path)
		}

		if len(flag.Enum) > 0 {
			p.Addf("%s.enum: a bool flag cannot have an enum, remove the enum or use another flag type", path)
		}
	case FlagTypeStringArray:
		if flag.Default != "" {
			p.Addf("%s.default: a stringArray flag cannot have a default, remove the default", path)
		}
	case FlagTypeString, FlagTypeInt, FlagTypeFloat:
	}

	if flag.Default != "" && flag.Type != FlagTypeStringArray {
		if problem := flagValueProblem(flag.Type, flag.Default); problem != "" {
			p.Addf("%s.default: %q %s", path, flag.Default, problem)
		}
	}

	if flag.Type == FlagTypeBool {
		return
	}

	// Text enum values are unique as text, which the schema checks. Numbers can
	// be written in more than one way, so they are compared by value here.
	firstWithValue := make(map[string]int, len(flag.Enum))

	for i, value := range flag.Enum {
		if problem := flagValueProblem(flag.Type, value); problem != "" {
			p.Addf("%s.enum[%d]: %q %s", path, i, value, problem)
			continue
		}

		key, numeric := flagValueKey(flag.Type, value)
		if !numeric {
			continue
		}

		if first, duplicate := firstWithValue[key]; duplicate {
			p.Addf("%s.enum[%d]: duplicate enum value %q, it is the same number as %q in %s.enum[%d]", path, i, value, flag.Enum[first], path, first)
			continue
		}

		firstWithValue[key] = i
	}

	if flag.Default != "" && len(flag.Enum) > 0 && !enumHasValue(flag, flag.Default) {
		p.Addf("%s.default: %q is not one of the enum values, add it to the enum or choose one of the listed values", path, flag.Default)
	}
}
