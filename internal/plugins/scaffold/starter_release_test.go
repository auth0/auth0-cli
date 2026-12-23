package scaffold

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v2"

	"github.com/auth0/auth0-cli/internal/plugins"
)

func TestGoStarter_WorkflowsFollowTheLatestPatchOfTheGoVersion(t *testing.T) {
	opts := goodOptions(filepath.Join(t.TempDir(), "demo"))

	_, err := Create(opts, Embedded())
	require.NoError(t, err)

	goMod, err := os.ReadFile(filepath.Join(opts.Dir, "go.mod"))
	require.NoError(t, err)

	directive := regexp.MustCompile(`(?m)^go (\d+\.\d+)\.\d+$`).FindSubmatch(goMod)
	require.NotNil(t, directive, "go.mod has a go directive")

	// The go directive is the oldest Go that builds the project. A release is built
	// with the newest patch of that minor version, not with the first one.
	want := string(directive[1]) + ".x"

	workflows, err := filepath.Glob(filepath.Join(opts.Dir, ".github", "workflows", "*.yml"))
	require.NoError(t, err)
	require.NotEmpty(t, workflows)

	setups := 0

	for _, path := range workflows {
		content, err := os.ReadFile(path)
		require.NoError(t, err)

		var workflow struct {
			Jobs map[string]struct {
				Steps []struct {
					Uses string                 `yaml:"uses"`
					With map[string]interface{} `yaml:"with"`
				} `yaml:"steps"`
			} `yaml:"jobs"`
		}

		require.NoError(t, yaml.Unmarshal(content, &workflow), path)

		for job, definition := range workflow.Jobs {
			for _, step := range definition.Steps {
				if !strings.HasPrefix(step.Uses, "actions/setup-go@") {
					continue
				}

				setups++

				name := filepath.Base(path) + " " + job
				assert.Equal(t, want, step.With["go-version"], name)
				assert.Equal(t, true, step.With["check-latest"], name)
				assert.NotContains(t, step.With, "go-version-file", name)
			}
		}
	}

	assert.GreaterOrEqual(t, setups, 3, "the CI jobs and the release job set up Go")
}

// releaseVersionPatterns returns the pattern that each release tool of the
// starters uses to accept a plugin version, by template path.
func releaseVersionPatterns(t *testing.T) map[string]string {
	t.Helper()

	finders := map[string]*regexp.Regexp{
		"go/scripts/release/version.go.tmpl":      regexp.MustCompile("regexp\\.MustCompile\\(`(.+)`\\)"),
		"ts/scripts/version.ts.tmpl":              regexp.MustCompile(`const semver =\s*/(.+)/;`),
		"go/.github/scripts/read-version.sh.tmpl": regexp.MustCompile(`(?m)^semver='(.+)'$`),
		"ts/.github/scripts/lib.sh.tmpl":          regexp.MustCompile(`(?m)^SEMVER_RE='(.+)'$`),
	}

	patterns := map[string]string{}

	for path, finder := range finders {
		content, err := fs.ReadFile(Embedded(), path)
		require.NoError(t, err, path)

		found := finder.FindSubmatch(content)
		require.NotNil(t, found, path)

		// JavaScript and the shell tools write a digit the same way as the schema,
		// except that JavaScript has the \d shorthand.
		patterns[path] = strings.ReplaceAll(string(found[1]), `\d`, "[0-9]")
	}

	return patterns
}

func TestStarters_ReleaseToolsAcceptTheVersionsOfTheSchema(t *testing.T) {
	var schema struct {
		Properties struct {
			Version struct {
				Pattern string `json:"pattern"`
			} `json:"version"`
		} `json:"properties"`
	}

	require.NoError(t, json.Unmarshal(plugins.ManifestSchema(), &schema))
	require.NotEmpty(t, schema.Properties.Version.Pattern)

	compiled := map[string]*regexp.Regexp{"the plugin schema": regexp.MustCompile(schema.Properties.Version.Pattern)}

	for path, pattern := range releaseVersionPatterns(t) {
		compiled[path] = regexp.MustCompile(pattern)
	}

	tests := []struct {
		version string
		valid   bool
	}{
		{"0.0.0", true},
		{"1.2.3", true},
		{"1.0.0-rc.1", true},
		{"1.0.0-beta.1", true},
		{"1.0.0-0", true},
		{"1.0.0-rc-1", true},
		{"1.0.0-0a", true},
		{"9999999999999999999.0.0", true},
		{"1.0.0-RC.1", false},
		{"1.0.0-rc.RC", false},
		{"1.0.0-Beta", false},
		{"1.0.0+build", false},
		{"1.0.0-rc.1+build", false},
		{"v1.0.0", false},
		{"01.0.0", false},
		{"1.0", false},
		{"1.0.0-", false},
		{"1.0.0-rc..1", false},
		{"1.0.0-01", false},
		{"1.0.0\n", false},
		{"99999999999999999999.0.0", false},
		{"", false},
	}

	for _, test := range tests {
		t.Run(test.version, func(t *testing.T) {
			// The table is right only if the CLI agrees with it.
			_, ok := plugins.ParsePluginVersion(test.version)
			require.Equal(t, test.valid, ok, "the CLI")

			for name, pattern := range compiled {
				assert.Equal(t, test.valid, pattern.MatchString(test.version), name)
			}
		})
	}
}
