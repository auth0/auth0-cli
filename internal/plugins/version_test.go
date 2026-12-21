package plugins

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseVersion(t *testing.T) {
	tests := []struct {
		input string
		want  Version
		ok    bool
	}{
		{"1.39.0", Version{1, 39, 0}, true},
		{"v1.39.0", Version{1, 39, 0}, true},
		{"1.39.0-beta.3", Version{1, 39, 0}, true},
		{"1.39.0+build.5", Version{1, 39, 0}, true},
		{"0.0.0", Version{}, true},
		{"", Version{}, false},
		{"dev", Version{}, false},
		{"1.39", Version{}, false},
		{"1.39.0.1", Version{}, false},
		{"01.39.0", Version{}, false},
		{"1.-3.0", Version{}, false},
		{"1.39.x", Version{}, false},
		{"99999999999999999999.0.0", Version{}, false},
		{"1..0", Version{}, false},
		{"1.0.", Version{}, false},
		{"1_0.0.0", Version{}, false},
		{"1.0.0_1", Version{}, false},
		{"0x1.0.0", Version{}, false},
		{"1.0.00", Version{}, false},
	}

	for _, test := range tests {
		t.Run(test.input, func(t *testing.T) {
			got, ok := ParseVersion(test.input)

			assert.Equal(t, test.ok, ok)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestVersion_String(t *testing.T) {
	assert.Equal(t, "1.39.0", Version{1, 39, 0}.String())
}

func TestVersion_Compare(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"1.0.1", "1.0.0", 1},
		{"1.10.0", "1.9.0", 1},
		{"2.0.0", "10.0.0", -1},
		{"1.2.3-beta.1", "1.2.3", 0},
	}

	for _, test := range tests {
		a, ok := ParseVersion(test.a)
		require.True(t, ok)

		b, ok := ParseVersion(test.b)
		require.True(t, ok)

		assert.Equal(t, test.want, a.Compare(b), "%s against %s", test.a, test.b)
	}
}

func TestIsPrereleaseAndFeatureEnabled(t *testing.T) {
	tests := []struct {
		version    string
		prerelease bool
		enabled    bool
	}{
		{"", false, true},
		{"dev", false, true},
		{"1.39.0", false, false},
		{"v1.39.0", false, false},
		{"1.39.0-beta.1", true, true},
		{"v1.39.0-beta.1", true, true},
		{"1.39.0-rc.2+build", true, true},
		{"1.39.0+build", false, false},
		{"1.39.0-", false, false},
		{"1.39.0-+build", false, false},
		{"1.39-beta.1", false, false},
		{"-beta.1", false, false},
		{"Dev", false, false},
		{"garbage", false, false},
	}

	for _, test := range tests {
		t.Run(test.version, func(t *testing.T) {
			assert.Equal(t, test.prerelease, isPrerelease(test.version))
			assert.Equal(t, test.enabled, FeatureEnabled(test.version))
		})
	}
}

func TestEnginesSatisfied(t *testing.T) {
	tests := []struct {
		name       string
		constraint string
		cli        string
		want       bool
	}{
		{"meets a lower bound", ">=1.38.0", "1.38.0", true},
		{"is below a lower bound", ">=1.38.0", "1.37.2", false},
		{"meets a lower bound on a beta build", ">=1.39.0", "1.39.0-beta.4", true},
		{"is below the lower bound on a beta of an older core", ">=1.39.0", "1.38.9-beta.1", false},
		{"every comparator must match", ">=1.39.0 <2.0.0", "2.0.0", false},
		{"inside a range", ">=1.39.0 <2.0.0", "1.99.99", true},
		{"strictly greater", ">1.39.0", "1.39.0", false},
		{"strictly less", "<1.39.0", "1.38.99", true},
		{"at most", "<=1.39.0", "1.39.0", true},
		{"exact", "=1.39.0", "1.39.1", false},
		{"a dev build skips the check", ">=99.0.0", "dev", true},
		{"an empty version skips the check", ">=99.0.0", "", true},

		{"a beta below a prerelease bound", ">=1.41.0-beta.3", "1.41.0-beta.2", false},
		{"a beta at a prerelease bound", ">=1.41.0-beta.3", "1.41.0-beta.3", true},
		{"a numeric identifier is compared as a number", ">=1.41.0-beta.3", "1.41.0-beta.10", true},
		{"a numeric identifier is not compared as text", ">=1.41.0-beta.10", "1.41.0-beta.3", false},
		{"an rc is above a beta", ">=1.41.0-beta.3", "1.41.0-rc.1", true},
		{"the release is above a beta", ">=1.41.0-beta.3", "1.41.0", true},
		{"an older core is below a prerelease bound", ">=1.41.0-beta.3", "1.40.9", false},
		{"a newer core is above a prerelease bound", ">=1.41.0-beta.3", "1.42.0-beta.1", true},
		{"a beta below a strict upper prerelease bound", "<1.41.0-beta.3", "1.41.0-beta.2", true},
		{"a beta at a strict upper prerelease bound", "<1.41.0-beta.3", "1.41.0-beta.3", false},
		{"the release is above an upper prerelease bound", "<=1.41.0-beta.3", "1.41.0", false},
		{"a plain bound still ignores the prerelease", ">=1.41.0", "1.41.0-beta.1", true},
		{"a plain upper bound still ignores the prerelease", "<1.41.0", "1.41.0-beta.1", false},
		{"a prerelease bound with a plain upper bound excludes a beta of the upper core", ">=1.41.0-beta.3 <2.0.0", "2.0.0-beta.1", false},
		{"a prerelease bound with a plain upper bound", ">=1.41.0-beta.3 <2.0.0", "1.41.0-beta.3", true},
		{"a prerelease bound with a plain upper bound and a lower beta", ">=1.41.0-beta.3 <2.0.0", "1.41.0-beta.1", false},
		{"build metadata is ignored", "=1.41.0-beta.3", "1.41.0-beta.3+build", true},
		{"build metadata with a hyphen is ignored", "=1.41.0", "1.41.0+build-5", true},
		{"a leading v is accepted", ">=1.41.0-beta.3", "v1.41.0-beta.3", true},
		{"a leading v is accepted below the bound", ">=1.41.0-beta.3", "v1.41.0-beta.2", false},
		{"a dev build skips a prerelease check", ">=99.0.0-beta.1", "dev", true},
		{"an empty version skips a prerelease check", ">=99.0.0-beta.1", "", true},
		{"a number is below an alphanumeric identifier", "<1.0.0-alpha", "1.0.0-1", true},
		{"an alphanumeric identifier is above a number", ">1.0.0-1", "1.0.0-alpha", true},
		{"a shorter prerelease is below a longer one", "<1.0.0-alpha.1", "1.0.0-alpha", true},
		{"a longer prerelease is above a shorter one", ">1.0.0-alpha", "1.0.0-alpha.1", true},
		{"a number in a later identifier is below text", ">1.0.0-alpha.1", "1.0.0-alpha.beta", true},
		{"identifiers are compared in ASCII order", ">1.0.0-alpha", "1.0.0-beta", true},
		{"an uppercase identifier is below a lowercase one", "<1.0.0-a", "1.0.0-B", true},
		{"a hyphen in an identifier", "=1.0.0-a-b.1", "1.0.0-a-b.1", true},
		{"a very long number does not overflow", ">1.0.0-99999999999999999998", "1.0.0-99999999999999999999", true},
		{"a very long number is below text", "<1.0.0-alpha", "1.0.0-99999999999999999999", true},
		{"a prerelease with a leading zero in text", "=1.0.0-01a", "1.0.0-01a", true},
		{"a prerelease cli that is not valid skips a prerelease bound", ">=1.41.0-beta.3", "1.41.0-", true},
		{"a prerelease cli that is not valid still compares the core", ">=1.42.0", "1.41.0-", false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := EnginesSatisfied(test.constraint, test.cli)

			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}

	t.Run("rejects a constraint that does not follow the grammar, also for a dev build", func(t *testing.T) {
		for _, constraint := range []string{"", "1.39.0", "^1.39.0", ">=1.39", ">=1.41.0-", ">=1.41.0+build", ">=1.41.0-beta.3+build", ">=1.41.0-beta..3", ">=1.41.0-beta.", ">=1.41.0-.beta", ">=1.41.0-01", ">=1.41.0-beta.01", ">=1.41.0-be ta", ">=1.41.0-beta_3", ">=1.41-beta.1", ">=-beta.1", ">=1.41.0-beta.3 <2.0.0-", ">=1.39.0  <2.0.0", ">= 1.39.0", ">=1.39.0 ", "~>1.0.0", ">=+1.0.0", ">=-1.0.0", ">=1.-1.0", ">=1_0.0.0", ">=01.0.0", ">=1..0", ">=99999999999999999999.0.0"} {
			for _, cli := range []string{"1.40.0", "dev"} {
				got, err := EnginesSatisfied(constraint, cli)

				require.ErrorIs(t, err, errInvalidConstraint, "constraint %q for %q", constraint, cli)
				assert.False(t, got)
			}
		}
	})
}

func TestParsePluginVersion(t *testing.T) {
	accepted := []string{
		"0.0.0", "1.0.0", "1.39.0", "10.20.30",
		"1.0.0-alpha", "1.0.0-beta.1", "1.0.0-rc.1", "1.0.0-0", "1.0.0-0.alpha-1.7", "1.0.0-x-y-z", "1.0.0-0a", "1.0.0-a0",
		"1.0.0-beta.10", "1.0.0-" + strings.Repeat("a", 58),
	}

	for _, input := range accepted {
		t.Run("accepts "+input, func(t *testing.T) {
			got, ok := ParsePluginVersion(input)

			require.True(t, ok)
			assert.Equal(t, input, got.String(), "the parsed value reads back as the input")
		})
	}

	rejected := map[string]string{
		"empty":                        "",
		"a leading v":                  "v1.0.0",
		"two numbers":                  "1.0",
		"four numbers":                 "1.0.0.0",
		"a leading zero":               "01.0.0",
		"a leading zero in the minor":  "1.00.0",
		"a negative number":            "1.-1.0",
		"a sign":                       "+1.0.0",
		"a number that overflows":      "99999999999999999999.0.0",
		"a trailing space":             "1.0.0 ",
		"a leading space":              " 1.0.0",
		"a newline":                    "1.0.0\n",
		"a path":                       "../1.0.0",
		"a slash in the prerelease":    "1.0.0-beta/1",
		"a backslash in a prerelease":  "1.0.0-beta\\1",
		"build metadata":               "1.0.0+build.1",
		"a prerelease and build":       "1.0.0-beta.1+build.1",
		"an empty prerelease":          "1.0.0-",
		"an empty identifier":          "1.0.0-a..b",
		"a trailing dot":               "1.0.0-beta.",
		"a leading dot":                "1.0.0-.beta",
		"a numeric leading zero":       "1.0.0-01",
		"a leading zero identifier":    "1.0.0-beta.01",
		"uppercase letters":            "1.0.0-RC.1",
		"one uppercase letter":         "1.0.0-rC.1",
		"an underscore":                "1.0.0-beta_1",
		"a non ASCII letter":           "1.0.0-b\xc3\xa9ta",
		"a non ASCII digit":            "1.0.0-\xd9\xa1",
		"a version of 65 characters":   "1.0.0-" + strings.Repeat("a", 59),
		"a version that is not a core": "dev",
	}

	for name, input := range rejected {
		t.Run("rejects "+name, func(t *testing.T) {
			_, ok := ParsePluginVersion(input)

			assert.False(t, ok, "%q", input)
		})
	}
}

func TestPluginVersion_Compare(t *testing.T) {
	// Each row lists versions from the lowest to the highest, following the
	// precedence rules of semantic versioning.
	chains := [][]string{
		{"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0"},
		{"1.0.0-0", "1.0.0-1", "1.0.0-9", "1.0.0-10", "1.0.0-a"},
		{"1.0.0-beta.2", "1.0.0-beta.10"},
		{"1.0.0-1.2", "1.0.0-1.2.0", "1.0.0-1.3"},
		{"0.9.9", "1.0.0-alpha", "1.0.0", "1.0.1-alpha", "1.0.1", "1.1.0-alpha", "1.1.0", "2.0.0-rc.1", "2.0.0", "10.0.0"},
		{"1.0.0-x-1", "1.0.0-x-2", "1.0.0-y"},
	}

	for _, chain := range chains {
		for low := 0; low < len(chain); low++ {
			for high := low; high < len(chain); high++ {
				want := 0
				if high > low {
					want = -1
				}

				t.Run(chain[low]+" against "+chain[high], func(t *testing.T) {
					a, ok := ParsePluginVersion(chain[low])
					require.True(t, ok)

					b, ok := ParsePluginVersion(chain[high])
					require.True(t, ok)

					assert.Equal(t, want, a.Compare(b))
					assert.Equal(t, -want, b.Compare(a))
					assert.Equal(t, want, ComparePluginVersions(chain[low], chain[high]))
				})
			}
		}
	}
}

func TestComparePluginVersions_InvalidTextIsLowest(t *testing.T) {
	assert.Equal(t, -1, ComparePluginVersions("1.0.0-RC.1", "0.0.1"))
	assert.Equal(t, 1, ComparePluginVersions("0.0.1", "v1.0.0"))
	assert.Equal(t, 0, ComparePluginVersions("1.0.0+a", "1.0.0+b"))
}

func TestPluginVersion_Tag(t *testing.T) {
	tests := []struct {
		version       string
		wantTag       string
		wantStability string
		prerelease    bool
	}{
		{"1.0.0", "", "stable", false},
		{"0.1.0", "", "stable", false},
		{"1.0.0-beta.1", "beta", "beta", true},
		{"1.0.0-beta", "beta", "beta", true},
		{"1.0.0-alpha.3", "alpha", "alpha", true},
		{"1.0.0-rc.1", "rc", "rc", true},
		{"1.0.0-snapshot", "snapshot", "snapshot", true},
		{"1.0.0-0", "prerelease", "prerelease", true},
		{"1.0.0-1.beta", "prerelease", "prerelease", true},
		{"1.0.0-beta-1", "prerelease", "prerelease", true},
		{"1.0.0-rc1", "prerelease", "prerelease", true},
		{"1.0.0-0beta", "prerelease", "prerelease", true},
		{"1.0.0-stable", "prerelease", "prerelease", true},
		{"1.0.0-stable.1", "prerelease", "prerelease", true},
		{"1.0.0-stables", "stables", "stables", true},
	}

	for _, test := range tests {
		t.Run(test.version, func(t *testing.T) {
			parsed, ok := ParsePluginVersion(test.version)
			require.True(t, ok)

			assert.Equal(t, test.wantTag, parsed.Tag())
			assert.Equal(t, test.wantStability, parsed.Stability())
			assert.Equal(t, test.prerelease, parsed.IsPrerelease())
			assert.Equal(t, test.wantTag, VersionTag(test.version))
			assert.Equal(t, test.wantStability, VersionStability(test.version))
		})
	}

	t.Run("text that is not a plugin version has no tag", func(t *testing.T) {
		assert.Empty(t, VersionTag("1.0.0-BETA.1"))
		assert.Empty(t, VersionStability("not a version"))
		assert.Empty(t, VersionStability(""))
	})
}

func TestParseVersion_StillIgnoresThePrerelease(t *testing.T) {
	got, ok := ParseVersion("1.0.0-beta.1")

	require.True(t, ok)
	assert.Equal(t, Version{1, 0, 0}, got)
}
