package buildinfo

import (
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/auth0/auth0-cli/internal/plugins"
)

func TestNewDefaultBuildInfo(t *testing.T) {
	assert.Contains(t, NewDefaultBuildInfo().GoVersion, "go1.")
}

func TestNewBuildInfo(t *testing.T) {
	mockBuildInfo := NewBuildInfo("mock-version", "mock-branch", "mock-build-date", "mock-build-user", "mock-go-version", "mock-revision")

	assert.Equal(t, mockBuildInfo, BuildInfo{
		Version:   "mock-version",
		Branch:    "mock-branch",
		BuildDate: "mock-build-date",
		BuildUser: "mock-build-user",
		GoVersion: "mock-go-version",
		Revision:  "mock-revision",
	})
}

func TestFeatureVersion(t *testing.T) {
	reader := func(version string) func() (*debug.BuildInfo, bool) {
		return func() (*debug.BuildInfo, bool) {
			return &debug.BuildInfo{Main: debug.Module{Version: version}}, true
		}
	}

	tests := []struct {
		name        string
		version     string
		read        func() (*debug.BuildInfo, bool)
		want        string
		pluginsOpen bool
	}{
		{"a version from the linker", "1.43.0", reader("v9.9.9"), "1.43.0", false},
		{"a development version from the linker", "dev", reader("v9.9.9"), "dev", true},
		{"a stable tag from go install", "", reader("v1.43.0"), "v1.43.0", false},
		{"a prerelease from go install", "", reader("v1.44.0-beta.1"), "v1.44.0-beta.1", true},
		{"a pseudo version from go install", "", reader("v1.43.1-0.20261223085312-00eacf5ec1da"), "v1.43.1-0.20261223085312-00eacf5ec1da", true},
		{"a pseudo version of a dirty tree", "", reader("v1.43.1-0.20261223085312-00eacf5ec1da+dirty"), "", true},
		{"a stable tag of a dirty tree", "", reader("v1.43.0+dirty"), "", true},
		{"go run and go test", "", reader("(devel)"), "", true},
		{"no version in the information", "", reader(""), "", true},
		{"no build information", "", func() (*debug.BuildInfo, bool) { return nil, false }, "", true},
		{"build information that is not there", "", func() (*debug.BuildInfo, bool) { return nil, true }, "", true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := featureVersion(test.version, test.read)

			assert.Equal(t, test.want, got)
			assert.Equal(t, test.pluginsOpen, plugins.FeatureEnabled(got), "the plugin commands")
		})
	}

	t.Run("a test binary is a development build", func(t *testing.T) {
		previous := Version
		Version = ""

		t.Cleanup(func() { Version = previous })

		assert.True(t, plugins.FeatureEnabled(FeatureVersion()))
	})
}

func TestEnginesVersion(t *testing.T) {
	for version, want := range map[string]string{
		"1.43.0":                                "1.43.0",
		"v1.44.0-beta.1":                        "v1.44.0-beta.1",
		"dev":                                   "dev",
		"":                                      "",
		"v1.43.1-0.20261223085312-00eacf5ec1da": "",
		"v1.44.0-beta.1.0.20261223085312-00eacf5ec1da": "",
		"v0.0.0-20261223085312-00eacf5ec1da":           "",
	} {
		t.Run(version, func(t *testing.T) {
			assert.Equal(t, want, enginesVersion(version))
		})
	}
}
