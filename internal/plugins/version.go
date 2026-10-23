package plugins

import (
	"cmp"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Version is the MAJOR.MINOR.PATCH core of a semantic version. A prerelease or
// build suffix is not part of it, because the plugin framework ships in beta
// builds of the CLI first and a constraint such as ">=1.39.0" must be met by
// 1.39.0-beta.1.
type Version struct {
	Major, Minor, Patch uint64
}

// ParseVersion reads the core of a semantic version. It accepts a leading "v"
// and ignores a prerelease or build suffix. It reports false for anything that
// does not start with MAJOR.MINOR.PATCH, such as an empty string or "dev".
func ParseVersion(s string) (Version, bool) {
	s = strings.TrimPrefix(s, "v")

	if end := strings.IndexAny(s, "-+"); end >= 0 {
		s = s[:end]
	}

	return parseCore(s)
}

// isPrerelease reports whether s is a semantic version with a prerelease suffix,
// such as 1.39.0-beta.1 or v1.39.0-rc.2+build. Build metadata alone, as in
// 1.39.0+build, is not a prerelease. Anything that does not start with
// MAJOR.MINOR.PATCH is not a version, so it is not a prerelease either.
func isPrerelease(s string) bool {
	s = strings.TrimPrefix(s, "v")

	end := strings.IndexAny(s, "-+")
	if end < 0 || s[end] != '-' {
		return false
	}

	if _, ok := parseCore(s[:end]); !ok {
		return false
	}

	prerelease, _, _ := strings.Cut(s[end+1:], "+")

	return prerelease != ""
}

// FeatureEnabled reports whether the plugin commands are available in a CLI
// build with the given version. They are for builds made from source, which have
// an empty version or "dev", and for prerelease builds. A stable release carries
// the code but not the feature.
func FeatureEnabled(version string) bool {
	return version == "" || version == "dev" || isPrerelease(version)
}

// parseCore reads exactly MAJOR.MINOR.PATCH, with no leading zeros.
func parseCore(s string) (Version, bool) {
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return Version{}, false
	}

	var numbers [3]uint64

	for n, part := range parts {
		// ParseUint rejects an empty part, a sign, an underscore, any other
		// character that is not a digit, and a number that overflows.
		number, err := strconv.ParseUint(part, 10, 64)
		if err != nil || (len(part) > 1 && part[0] == '0') {
			return Version{}, false
		}

		numbers[n] = number
	}

	return Version{numbers[0], numbers[1], numbers[2]}, true
}

// String returns the version as MAJOR.MINOR.PATCH.
func (v Version) String() string {
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
}

// Compare returns -1, 0 or 1 when v is lower than, equal to or higher than
// other.
func (v Version) Compare(other Version) int {
	return cmp.Or(cmp.Compare(v.Major, other.Major), cmp.Compare(v.Minor, other.Minor), cmp.Compare(v.Patch, other.Patch))
}

// errInvalidConstraint means an engines constraint does not follow the grammar.
var errInvalidConstraint = errors.New("invalid engines constraint")

// engineVersion is a full semantic version without build metadata: the core and
// the dot separated identifiers of an optional prerelease.
type engineVersion struct {
	core       Version
	prerelease []string
}

// parseEngineVersion reads MAJOR.MINOR.PATCH with an optional -prerelease. It
// reports false when the core is not valid or a prerelease is present but
// empty or malformed. Build metadata is not accepted.
func parseEngineVersion(s string) (engineVersion, bool) {
	coreText, prereleaseText, hasPrerelease := strings.Cut(s, "-")

	core, ok := parseCore(coreText)
	if !ok {
		return engineVersion{}, false
	}

	if !hasPrerelease {
		return engineVersion{core: core}, true
	}

	identifiers := strings.Split(prereleaseText, ".")
	for _, identifier := range identifiers {
		if !validPrereleaseIdentifier(identifier) {
			return engineVersion{}, false
		}
	}

	return engineVersion{core: core, prerelease: identifiers}, true
}

// validPrereleaseIdentifier reports whether the identifier is a number without
// leading zeros or an alphanumeric identifier that has a letter or a hyphen.
func validPrereleaseIdentifier(identifier string) bool {
	if identifier == "" {
		return false
	}

	numeric := true

	for _, r := range identifier {
		switch {
		case r >= '0' && r <= '9':
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '-':
			numeric = false
		default:
			return false
		}
	}

	return !numeric || identifier == "0" || identifier[0] != '0'
}

// parseCLIVersion reads the version of the CLI. Build metadata is ignored and a
// leading "v" is accepted. The first result is false when the core is not a
// semantic version, and the second is false when the version has a prerelease
// that is not valid, so only its core can be compared.
func parseCLIVersion(s string) (version engineVersion, isSemver, fullyValid bool) {
	s = strings.TrimPrefix(s, "v")
	s, _, _ = strings.Cut(s, "+")

	version, fullyValid = parseEngineVersion(s)
	if fullyValid {
		return version, true, true
	}

	core, ok := ParseVersion(s)

	return engineVersion{core: core}, ok, false
}

// comparePrerelease orders two prerelease identifier lists by semantic version
// precedence. No prerelease is higher than any prerelease. Numeric identifiers
// are compared as numbers and are lower than alphanumeric ones, which are
// compared in ASCII order. A shorter list is lower when all earlier
// identifiers are equal.
func comparePrerelease(a, b []string) int {
	switch {
	case len(a) == 0 && len(b) == 0:
		return 0
	case len(a) == 0:
		return 1
	case len(b) == 0:
		return -1
	}

	for n := 0; n < len(a) && n < len(b); n++ {
		if order := compareIdentifier(a[n], b[n]); order != 0 {
			return order
		}
	}

	return cmp.Compare(len(a), len(b))
}

// compareIdentifier orders two valid prerelease identifiers.
func compareIdentifier(a, b string) int {
	aNumeric, bNumeric := isNumeric(a), isNumeric(b)

	switch {
	case aNumeric && bNumeric:
		// Valid numbers have no leading zeros, so a longer number is larger. This
		// also avoids an overflow on a very long number.
		return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b))
	case aNumeric:
		return -1
	case bNumeric:
		return 1
	default:
		return cmp.Compare(a, b)
	}
}

// isNumeric reports whether the identifier has only digits.
func isNumeric(identifier string) bool {
	return strings.Trim(identifier, "0123456789") == ""
}

// EnginesSatisfied reports whether the CLI version meets the constraint of the
// engines.auth0-cli field of a plugin, which is one or more space separated
// comparators (>=, <=, >, < or =) followed by MAJOR.MINOR.PATCH and an optional
// prerelease such as -beta.3. All comparators must match.
//
// Each comparator decides by its own form. A comparator without a prerelease,
// such as ">=1.41.0", compares only the MAJOR.MINOR.PATCH core of the CLI
// version, so the beta build 1.41.0-beta.1 meets it. A comparator with a
// prerelease, such as ">=1.41.0-beta.3", compares the full CLI version by
// semantic version precedence: with an equal core, a version without a
// prerelease is higher than one with a prerelease, and two prereleases are
// compared identifier by identifier. Build metadata of the CLI version is
// ignored, and a leading "v" is accepted.
//
// A CLI version that is not a semantic version, such as the "dev" of a local
// build or an empty string, cannot be compared, so the constraint is treated as
// met. The same holds for a comparator with a prerelease when the CLI version
// has a prerelease that is not valid. A constraint that does not follow the
// grammar is an error and is never treated as met.
func EnginesSatisfied(constraint, cliVersion string) (bool, error) {
	comparators := strings.Split(constraint, " ")

	type check struct {
		operator string
		version  engineVersion
	}

	checks := make([]check, 0, len(comparators))

	for _, comparator := range comparators {
		var parsed check

		for _, operator := range []string{">=", "<=", ">", "<", "="} {
			if rest, ok := strings.CutPrefix(comparator, operator); ok {
				version, valid := parseEngineVersion(rest)
				if !valid {
					return false, fmt.Errorf("%w %q: %q is not MAJOR.MINOR.PATCH with an optional prerelease", errInvalidConstraint, constraint, rest)
				}

				parsed = check{operator, version}

				break
			}
		}

		if parsed.operator == "" {
			return false, fmt.Errorf("%w %q: %q does not start with >=, <=, >, < or =", errInvalidConstraint, constraint, comparator)
		}

		checks = append(checks, parsed)
	}

	current, isSemver, fullyValid := parseCLIVersion(cliVersion)
	if !isSemver {
		return true, nil
	}

	for _, c := range checks {
		order := current.core.Compare(c.version.core)

		if c.version.prerelease != nil {
			if !fullyValid {
				continue
			}

			if order == 0 {
				order = comparePrerelease(current.prerelease, c.version.prerelease)
			}
		}

		var met bool

		switch c.operator {
		case ">=":
			met = order >= 0
		case "<=":
			met = order <= 0
		case ">":
			met = order > 0
		case "<":
			met = order < 0
		case "=":
			met = order == 0
		}

		if !met {
			return false, nil
		}
	}

	return true, nil
}
