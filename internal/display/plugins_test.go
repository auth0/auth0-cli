package display

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/ansi"
	"github.com/auth0/auth0-cli/internal/plugins"
)

const (
	// A right to left override, a zero width space and a line separator, which
	// could hide text or end a line in a terminal.
	hostilePluginText = "a\u202eb\u200bc\u2028d"

	// What a terminal gets instead of the hostile text.
	cleanPluginText = "a\ufffdb\ufffdc\ufffdd"
)

func TestFormatSize(t *testing.T) {
	tests := []struct {
		bytes int64
		want  string
	}{
		{0, "0 B"},
		{999, "999 B"},
		{1000, "1.0 kB"},
		{1536, "1.5 kB"},
		{1_000_000, "1.0 MB"},
		{90_500_000, "90.5 MB"},
		{1_000_000_000, "1.0 GB"},
	}

	for _, test := range tests {
		assert.Equal(t, test.want, formatSize(test.bytes), test.bytes)
	}
}

func TestPluginPermissions_Text(t *testing.T) {
	tests := []struct {
		name        string
		permissions PluginPermissions
		want        string
	}{
		{"none", PluginPermissions{}, "0 scopes, 0 hosts, 0 file paths, 0 environment variables"},
		{"one of each", PluginPermissions{Scopes: 1, Hosts: 1, Files: 1, Env: 1}, "1 scope, 1 host, 1 file path, 1 environment variable"},
		{"several", PluginPermissions{Scopes: 0, Hosts: 2, Files: 3, Env: 4}, "0 scopes, 2 hosts, 3 file paths, 4 environment variables"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, test.permissions.text())
		})
	}
}

func TestPluginDeprecation_Text(t *testing.T) {
	assert.Equal(t, "Unmaintained", (&PluginDeprecation{Message: "Unmaintained"}).text())
	assert.Equal(t, "Unmaintained (use auth0/other instead)", (&PluginDeprecation{Message: "Unmaintained", Replacement: "auth0/other"}).text())
}

// jsonOf returns the JSON of the object that a view gives for the JSON output.
func jsonOf(t *testing.T, view View) string {
	t.Helper()

	b, err := json.Marshal(view.Object())
	require.NoError(t, err)

	return string(b)
}

func TestPluginSearchView(t *testing.T) {
	tests := []struct {
		name     string
		result   PluginSearchResult
		wantRow  []string
		wantCSV  []string // Nil means the row of the table plus the stability.
		wantJSON string
	}{
		{
			name:     "empty",
			result:   PluginSearchResult{},
			wantRow:  []string{"", "", "no", ""},
			wantJSON: `{"id":"","name":"","version":"","stability":"","installed":false,"description":"","deprecated":null}`,
		},
		{
			name:     "installed",
			result:   PluginSearchResult{ID: "auth0/checkmate", Name: "checkmate", Version: "1.2.0", Stability: "stable", Installed: true, Description: "Audits a tenant"},
			wantRow:  []string{"auth0/checkmate", "1.2.0", "yes", "Audits a tenant"},
			wantJSON: `{"id":"auth0/checkmate","name":"checkmate","version":"1.2.0","stability":"stable","installed":true,"description":"Audits a tenant","deprecated":null}`,
		},
		{
			name:     "a beta has its tag after the version",
			result:   PluginSearchResult{ID: "auth0/checkmate", Name: "checkmate", Version: "1.0.0-beta.1", Stability: "beta", Description: "Audits a tenant"},
			wantRow:  []string{"auth0/checkmate", "1.0.0-beta.1 [beta]", "no", "Audits a tenant"},
			wantCSV:  []string{"auth0/checkmate", "1.0.0-beta.1", "no", "Audits a tenant", "beta"},
			wantJSON: `{"id":"auth0/checkmate","name":"checkmate","version":"1.0.0-beta.1","stability":"beta","installed":false,"description":"Audits a tenant","deprecated":null}`,
		},
		{
			name:    "a prerelease without letters is tagged as a prerelease",
			result:  PluginSearchResult{ID: "auth0/checkmate", Version: "1.0.0-0", Stability: "prerelease"},
			wantRow: []string{"auth0/checkmate", "1.0.0-0 [prerelease]", "no", ""},
			wantCSV: []string{"auth0/checkmate", "1.0.0-0", "no", "", "prerelease"},
		},
		{
			name:     "deprecated with and without a replacement",
			result:   PluginSearchResult{ID: "auth0/old", Name: "old", Version: "1.0.0", Stability: "stable", Description: "Old", Deprecated: &PluginDeprecation{Message: "Gone", Replacement: "auth0/new"}},
			wantRow:  []string{"auth0/old", "1.0.0", "no", "(deprecated) Old"},
			wantJSON: `{"id":"auth0/old","name":"old","version":"1.0.0","stability":"stable","installed":false,"description":"Old","deprecated":{"message":"Gone","replacement":"auth0/new"}}`,
		},
		{
			name:     "deprecated without a replacement",
			result:   PluginSearchResult{ID: "auth0/old", Name: "old", Version: "1.0.0", Stability: "stable", Deprecated: &PluginDeprecation{Message: "Gone"}},
			wantRow:  []string{"auth0/old", "1.0.0", "no", "(deprecated) "},
			wantJSON: `{"id":"auth0/old","name":"old","version":"1.0.0","stability":"stable","installed":false,"description":"","deprecated":{"message":"Gone"}}`,
		},
		{
			name:    "hostile text is cleaned in the row",
			result:  PluginSearchResult{ID: "auth0/" + hostilePluginText, Version: hostilePluginText, Description: hostilePluginText},
			wantRow: []string{"auth0/" + cleanPluginText, cleanPluginText, "no", cleanPluginText},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			view := &pluginSearchView{PluginSearchResult: test.result}

			assert.Equal(t, []string{"ID", "Version", "Installed", "Description"}, view.AsTableHeader())
			assert.Equal(t, test.wantRow, view.AsTableRow())

			// CSV keeps the version as it is and adds the stability as the last column.
			csv := &pluginSearchView{PluginSearchResult: test.result, csv: true}
			wantCSV := test.wantCSV
			if wantCSV == nil {
				wantCSV = append(append([]string{}, test.wantRow...), test.result.Stability)
			}

			assert.Equal(t, []string{"ID", "Version", "Installed", "Description", "Stability"}, csv.AsTableHeader())
			assert.Equal(t, wantCSV, csv.AsTableRow())

			if test.wantJSON != "" {
				assert.JSONEq(t, test.wantJSON, jsonOf(t, view))
			}

			// JSON is data, so it keeps the text as the registry has it.
			var decoded PluginSearchResult
			require.NoError(t, json.Unmarshal([]byte(jsonOf(t, view)), &decoded))
			assert.Equal(t, test.result, decoded)
		})
	}
}

func TestPluginListView(t *testing.T) {
	tests := []struct {
		name     string
		entry    PluginListEntry
		wantRow  []string
		wantCSV  []string // Nil means the row of the table plus the stability.
		wantJSON string
	}{
		{
			name:     "empty",
			entry:    PluginListEntry{},
			wantRow:  []string{"", "", "no", "", "0 B"},
			wantJSON: `{"id":"","name":"","version":"","stability":"","pinned":false,"previous":"","sizeBytes":0,"linked":false}`,
		},
		{
			name:     "pinned with a previous version",
			entry:    PluginListEntry{ID: "auth0/checkmate", Name: "checkmate", Version: "2.0.0", Stability: "stable", Pinned: true, Previous: "1.0.0", SizeBytes: 90_500_000},
			wantRow:  []string{"auth0/checkmate", "2.0.0", "yes", "1.0.0", "90.5 MB"},
			wantJSON: `{"id":"auth0/checkmate","name":"checkmate","version":"2.0.0","stability":"stable","pinned":true,"previous":"1.0.0","sizeBytes":90500000,"linked":false}`,
		},
		{
			name:     "a beta has its tag after the version",
			entry:    PluginListEntry{ID: "auth0/checkmate", Name: "checkmate", Version: "1.0.0-beta.2", Stability: "beta", Previous: "1.0.0-beta.1", SizeBytes: 1536},
			wantRow:  []string{"auth0/checkmate", "1.0.0-beta.2 [beta]", "no", "1.0.0-beta.1", "1.5 kB"},
			wantCSV:  []string{"auth0/checkmate", "1.0.0-beta.2", "no", "1.0.0-beta.1", "1.5 kB", "beta"},
			wantJSON: `{"id":"auth0/checkmate","name":"checkmate","version":"1.0.0-beta.2","stability":"beta","pinned":false,"previous":"1.0.0-beta.1","sizeBytes":1536,"linked":false}`,
		},
		{
			name:    "hostile text is cleaned in the row",
			entry:   PluginListEntry{ID: "auth0/" + hostilePluginText, Version: hostilePluginText, Previous: hostilePluginText, SizeBytes: 1536},
			wantRow: []string{"auth0/" + cleanPluginText, cleanPluginText, "no", cleanPluginText, "1.5 kB"},
		},
		{
			name:     "a linked plugin",
			entry:    PluginListEntry{ID: "auth0/checkmate", Name: "checkmate", Version: "2.0.0", Linked: true},
			wantRow:  []string{"auth0/checkmate", "2.0.0", "no", "", "0 B"},
			wantJSON: `{"id":"auth0/checkmate","name":"checkmate","version":"2.0.0","stability":"","pinned":false,"previous":"","sizeBytes":0,"linked":true}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			view := &pluginListView{PluginListEntry: test.entry}

			assert.Equal(t, []string{"ID", "Version", "Pinned", "Previous", "Size"}, view.AsTableHeader())
			assert.Equal(t, test.wantRow, view.AsTableRow())

			csv := &pluginListView{PluginListEntry: test.entry, csv: true}
			wantCSV := test.wantCSV
			if wantCSV == nil {
				wantCSV = append(append([]string{}, test.wantRow...), test.entry.Stability)
			}

			assert.Equal(t, []string{"ID", "Version", "Pinned", "Previous", "Size", "Stability"}, csv.AsTableHeader())
			assert.Equal(t, wantCSV, csv.AsTableRow())

			if test.wantJSON != "" {
				assert.JSONEq(t, test.wantJSON, jsonOf(t, view))
			}

			var decoded PluginListEntry
			require.NoError(t, json.Unmarshal([]byte(jsonOf(t, view)), &decoded))
			assert.Equal(t, test.entry, decoded)
		})
	}
}

func TestPluginListView_LinkedColumn(t *testing.T) {
	view := &pluginListView{PluginListEntry: PluginListEntry{ID: "auth0/checkmate", Version: "2.0.0", Linked: true}, withLinked: true}

	assert.Equal(t, []string{"ID", "Version", "Pinned", "Previous", "Size", "Linked"}, view.AsTableHeader())
	assert.Equal(t, []string{"auth0/checkmate", "2.0.0", "no", "", "0 B", "yes"}, view.AsTableRow())
}

func TestPluginChangeView(t *testing.T) {
	tests := []struct {
		name     string
		change   PluginChangeResult
		wantRow  []string
		wantJSON string
	}{
		{
			name:     "empty",
			change:   PluginChangeResult{},
			wantRow:  []string{"", "", ""},
			wantJSON: `{"id":"","version":"","previousVersion":"","action":"","pinned":false,"approvalRequired":false}`,
		},
		{
			name: "an update that needs an approval",
			change: PluginChangeResult{
				ID: "auth0/checkmate", Version: "2.0.0", PreviousVersion: "1.0.0", Action: "installed", ApprovalRequired: true,
				ApproveCommand: "auth0 plugin approve auth0/checkmate --tenant acme.us.auth0.com",
			},
			wantRow: []string{"auth0/checkmate", "2.0.0", "installed"},
			wantJSON: `{"id":"auth0/checkmate","version":"2.0.0","previousVersion":"1.0.0","action":"installed","pinned":false,"approvalRequired":true,
				"approveCommand":"auth0 plugin approve auth0/checkmate --tenant acme.us.auth0.com"}`,
		},
		{
			name:     "a skipped plugin and a failed one",
			change:   PluginChangeResult{ID: "auth0/checkmate", Version: "1.0.0", Action: "skipped", Pinned: true, Available: "2.0.0", Error: "boom"},
			wantRow:  []string{"auth0/checkmate", "1.0.0", "skipped"},
			wantJSON: `{"id":"auth0/checkmate","version":"1.0.0","previousVersion":"","action":"skipped","pinned":true,"approvalRequired":false,"available":"2.0.0","error":"boom"}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			view := &pluginChangeView{test.change}

			assert.Equal(t, []string{"Name", "Version", "Action"}, view.AsTableHeader())
			assert.Equal(t, test.wantRow, view.AsTableRow())
			assert.JSONEq(t, test.wantJSON, jsonOf(t, view))
		})
	}
}

func TestPluginChangeView_RowIsSafeText(t *testing.T) {
	view := &pluginChangeView{PluginChangeResult{ID: "auth0/check\x1b[31mmate", Version: "1.0.0\x07", Action: "inst\x1b]0;x\x07alled"}}

	row := view.AsTableRow()

	assert.Equal(t, []string{plugins.SafeText(view.ID), plugins.SafeText(view.Version), plugins.SafeText(view.Action)}, row)

	for _, cell := range row {
		assert.NotContains(t, cell, "\x1b")
		assert.NotContains(t, cell, "\x07")
	}
}

func TestPluginInfoView(t *testing.T) {
	approvedAt := time.Date(2026, time.October, 1, 12, 0, 0, 0, time.UTC)

	full := PluginDetails{
		ID:              "auth0/checkmate",
		Version:         "2.0.0",
		Description:     "Audits a tenant",
		Owner:           plugins.Owner{Team: "Tools", Bugs: "https://example.com/bugs"},
		Homepage:        "https://example.com/checkmate",
		Requires:        ">=1.38.0",
		Platforms:       []plugins.Platform{plugins.PlatformDarwinArm64, plugins.PlatformLinuxX64},
		Permissions:     PluginPermissions{Scopes: 2, Hosts: 1},
		PermissionsHash: "sha256:aaa",
		Versions:        []PluginVersion{{Version: "2.0.0", Latest: true}, {Version: "1.1.0", Revoked: true}, {Version: "1.0.0"}},
		Installed:       &PluginInstalled{Version: "1.0.0", Verified: true, PermissionsHash: "sha256:bbb"},
		Deprecated:      &PluginDeprecation{Message: "Unmaintained", Replacement: "auth0/other"},
		ApprovedTenants: []PluginApproval{
			{Tenant: "acme.us.auth0.com", PermissionsHash: "sha256:aaa", ApprovedAt: approvedAt},
			{Tenant: "other.us.auth0.com", PermissionsHash: "sha256:bbb", ApprovedAt: approvedAt},
		},
	}

	tests := []struct {
		name   string
		mutate func(*PluginDetails)
		want   [][]string
	}{
		{
			name: "everything is known",
			want: [][]string{
				{"ID", ansi.Cyan("auth0/checkmate")},
				{"VERSION", "2.0.0"},
				{"DESCRIPTION", "Audits a tenant"},
				{"OWNER", "Tools https://example.com/bugs"},
				{"HOMEPAGE", "https://example.com/checkmate"},
				{"REQUIRES", "auth0-cli >=1.38.0"},
				{"PLATFORMS", "darwin-arm64, linux-x64"},
				{"PERMISSIONS", "2 scopes, 1 host, 0 file paths, 0 environment variables"},
				{"PERMISSIONS HASH", "sha256:aaa"},
				{"VERSIONS", "2.0.0 (latest), 1.1.0 (revoked), 1.0.0"},
				{"INSTALLED", "1.0.0"},
				{"DEPRECATED", "Unmaintained (use auth0/other instead)"},
				{"APPROVED TENANTS", "acme.us.auth0.com, other.us.auth0.com (different permissions)"},
			},
		},
		{
			name:   "a linked plugin",
			mutate: func(d *PluginDetails) { d.Linked = true },
			want: [][]string{
				{"ID", ansi.Faint("auth0/checkmate")},
				{"VERSION", "2.0.0"},
				{"DESCRIPTION", "Audits a tenant"},
				{"OWNER", "Tools https://example.com/bugs"},
				{"HOMEPAGE", "https://example.com/checkmate"},
				{"REQUIRES", "auth0-cli >=1.38.0"},
				{"PLATFORMS", "darwin-arm64, linux-x64"},
				{"PERMISSIONS", "2 scopes, 1 host, 0 file paths, 0 environment variables"},
				{"PERMISSIONS HASH", "sha256:aaa"},
				{"VERSIONS", "2.0.0 (latest), 1.1.0 (revoked), 1.0.0"},
				{"INSTALLED", "1.0.0"},
				{"DEPRECATED", "Unmaintained (use auth0/other instead)"},
				{"APPROVED TENANTS", "acme.us.auth0.com, other.us.auth0.com (different permissions)"},
				{"LINKED", "yes, a local build runs in place of any installed copy"},
			},
		},
		{
			name:   "nothing is known",
			mutate: func(d *PluginDetails) { *d = PluginDetails{} },
			want: [][]string{
				{"ID", ansi.Cyan("")},
				{"VERSION", ""},
				{"DESCRIPTION", ""},
				{"OWNER", " "},
				{"REQUIRES", "none"},
				{"PLATFORMS", ""},
				{"PERMISSIONS", "0 scopes, 0 hosts, 0 file paths, 0 environment variables"},
				{"PERMISSIONS HASH", ""},
				{"VERSIONS", ""},
				{"INSTALLED", "no"},
				{"APPROVED TENANTS", "none"},
			},
		},
		{
			name: "the latest version is revoked, and the installed copy failed verification",
			mutate: func(d *PluginDetails) {
				d.Versions = []PluginVersion{{Version: "2.0.0", Latest: true, Revoked: true}}
				d.Installed = &PluginInstalled{Version: "2.0.0", Error: "changed"}
				d.Deprecated = &PluginDeprecation{Message: "Unmaintained"}
				d.ApprovedTenants = nil
			},
			want: [][]string{
				{"ID", ansi.Cyan("auth0/checkmate")},
				{"VERSION", "2.0.0"},
				{"DESCRIPTION", "Audits a tenant"},
				{"OWNER", "Tools https://example.com/bugs"},
				{"HOMEPAGE", "https://example.com/checkmate"},
				{"REQUIRES", "auth0-cli >=1.38.0"},
				{"PLATFORMS", "darwin-arm64, linux-x64"},
				{"PERMISSIONS", "2 scopes, 1 host, 0 file paths, 0 environment variables"},
				{"PERMISSIONS HASH", "sha256:aaa"},
				{"VERSIONS", "2.0.0 (latest, revoked)"},
				{"INSTALLED", "2.0.0 (failed verification)"},
				{"DEPRECATED", "Unmaintained"},
				{"APPROVED TENANTS", "none"},
			},
		},
		{
			name: "text from the registry is cleaned",
			mutate: func(d *PluginDetails) {
				d.Description = hostilePluginText
				d.Owner = plugins.Owner{Team: hostilePluginText, Bugs: "https://example.com/" + hostilePluginText}
				d.Homepage = "https://example.com/" + hostilePluginText
				d.Requires = hostilePluginText
				d.Deprecated = &PluginDeprecation{Message: hostilePluginText, Replacement: hostilePluginText}
				d.ApprovedTenants = []PluginApproval{{Tenant: hostilePluginText, PermissionsHash: d.PermissionsHash}}
				d.Installed = &PluginInstalled{Version: hostilePluginText, Verified: true}
			},
			want: [][]string{
				{"ID", ansi.Cyan("auth0/checkmate")},
				{"VERSION", "2.0.0"},
				{"DESCRIPTION", cleanPluginText},
				{"OWNER", cleanPluginText + " https://example.com/" + cleanPluginText},
				{"HOMEPAGE", "https://example.com/" + cleanPluginText},
				{"REQUIRES", "auth0-cli " + cleanPluginText},
				{"PLATFORMS", "darwin-arm64, linux-x64"},
				{"PERMISSIONS", "2 scopes, 1 host, 0 file paths, 0 environment variables"},
				{"PERMISSIONS HASH", "sha256:aaa"},
				{"VERSIONS", "2.0.0 (latest), 1.1.0 (revoked), 1.0.0"},
				{"INSTALLED", cleanPluginText},
				{"DEPRECATED", cleanPluginText + " (use " + cleanPluginText + " instead)"},
				{"APPROVED TENANTS", cleanPluginText},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			details := full
			if test.mutate != nil {
				test.mutate(&details)
			}

			view := &pluginInfoView{PluginDetails: details}

			assert.Equal(t, test.want, view.KeyValues())
			assert.Equal(t, []string{"Name", "Version", "Description"}, view.AsTableHeader())
			assert.Equal(t, []string{details.ID, details.Version, plugins.SafeText(details.Description)}, view.AsTableRow())
		})
	}

	t.Run("the JSON object keeps the text and has every field", func(t *testing.T) {
		details := full
		details.Description = hostilePluginText
		details.Deprecated = &PluginDeprecation{Message: hostilePluginText}

		view := &pluginInfoView{PluginDetails: details}

		var decoded PluginDetails
		require.NoError(t, json.Unmarshal([]byte(jsonOf(t, view)), &decoded))
		assert.Equal(t, details, decoded)
	})

	t.Run("the JSON object of an empty view has null and empty lists as the commands print them", func(t *testing.T) {
		view := &pluginInfoView{PluginDetails: PluginDetails{Versions: []PluginVersion{}, ApprovedTenants: []PluginApproval{}}}

		assert.JSONEq(t, `{"id":"","version":"","stability":"","description":"","owner":{"team":"","bugs":""},"homepage":"","requires":"","platforms":null,
			"permissions":{"scopes":0,"hosts":0,"files":0,"env":0,"secrets":0},"permissionsHash":"","versions":[],"installed":null,"deprecated":null,"approvedTenants":[],"linked":false,
			"secrets":null,"removedFields":{"anywhere":null,"paths":null},"commands":null}`, jsonOf(t, view))
	})

	t.Run("the secret fields, the removed fields and the commands have rows", func(t *testing.T) {
		details := full
		details.Permissions = PluginPermissions{Scopes: 2, Hosts: 1, Secrets: 1}
		details.Installed = &PluginInstalled{Version: "2.0.0", Verified: true}
		details.Secrets = []plugins.SecretPermission{{Path: "$[*].options.bindPassword", Reason: "Binds to the directory."}}
		details.RemovedFields = PluginRemovedFields{Anywhere: []string{"client_secret", "signing_key"}, Paths: []string{"$[*].options.bindPassword", "$.settings.token"}}
		details.Commands = []PluginCommand{
			{Name: "audit", ExitCodes: []plugins.ExitCode{{Code: 2, Meaning: "Nothing was found."}, {Code: 3, Meaning: "Findings were reported."}}},
			{Name: "fix", Interactive: true, ExitCodes: []plugins.ExitCode{}},
		}

		rows := (&pluginInfoView{PluginDetails: details}).KeyValues()

		assert.Contains(t, rows, []string{"PERMISSIONS", "2 scopes, 1 host, 0 file paths, 0 environment variables, 1 secret field"})
		assert.Contains(t, rows, []string{"SECRET FIELDS", "Experimental. The plugin can read these fields, which the CLI otherwise removes:\n$[*].options.bindPassword\n  Binds to the directory."})
		assert.Contains(t, rows, []string{"REMOVED FIELDS", "2 names at any depth, 2 paths (listed with --json)"})
		assert.Contains(t, rows, []string{"COMMANDS", "audit\n  2  Nothing was found.\n  3  Findings were reported.\nfix (interactive)"})
	})

	t.Run("the commands mark a time limit and a grace period", func(t *testing.T) {
		details := full
		details.Commands = []PluginCommand{
			{Name: "audit", Timeout: "30s", ExitCodes: []plugins.ExitCode{}},
			{Name: "sync", Unlimited: true, GracePeriod: "30s", ExitCodes: []plugins.ExitCode{}},
			{Name: "fix", Interactive: true, GracePeriod: "10s", ExitCodes: []plugins.ExitCode{}},
		}

		rows := (&pluginInfoView{PluginDetails: details}).KeyValues()

		assert.Contains(t, rows, []string{"COMMANDS", "audit\nsync (no time limit) (stops within 30s)\nfix (interactive) (stops within 10s)\nExit codes are shown once this version is installed."})
	})

	t.Run("the JSON object of a command has the timeout, unlimited and grace period", func(t *testing.T) {
		details := PluginDetails{Commands: []PluginCommand{
			{Name: "audit", Timeout: "30s", ExitCodes: []plugins.ExitCode{}},
			{Name: "sync", Unlimited: true, GracePeriod: "30s", ExitCodes: []plugins.ExitCode{}},
			{Name: "plain", ExitCodes: []plugins.ExitCode{}},
		}}

		assert.Contains(t, jsonOf(t, &pluginInfoView{PluginDetails: details}), `"commands":[`+
			`{"name":"audit","interactive":false,"exitCodes":[],"timeout":"30s"},`+
			`{"name":"sync","interactive":false,"exitCodes":[],"unlimited":true,"gracePeriod":"30s"},`+
			`{"name":"plain","interactive":false,"exitCodes":[]}]`)
	})

	t.Run("the commands say when the exit codes are not known", func(t *testing.T) {
		const note = "Exit codes are shown once this version is installed."

		details := full
		details.Commands = []PluginCommand{{Name: "audit", ExitCodes: []plugins.ExitCode{}}}

		// Installed at another version, not installed, and failed verification.
		for _, installed := range []*PluginInstalled{full.Installed, nil, {Version: "2.0.0", Error: "changed"}} {
			details.Installed = installed

			assert.Contains(t, (&pluginInfoView{PluginDetails: details}).KeyValues(), []string{"COMMANDS", "audit\n" + note})
		}

		details.Installed = &PluginInstalled{Version: "2.0.0", Verified: true}

		assert.Contains(t, (&pluginInfoView{PluginDetails: details}).KeyValues(), []string{"COMMANDS", "audit"})
	})

	t.Run("the text of the secret fields, the removed fields and the commands is cleaned", func(t *testing.T) {
		details := full
		details.Installed = &PluginInstalled{Version: "2.0.0", Verified: true}
		details.Secrets = []plugins.SecretPermission{{Path: "$.a\x1b[31m", Reason: "Reads \x1b]0;title\x07it."}}
		details.RemovedFields = PluginRemovedFields{Anywhere: []string{"name\x1b[2J"}, Paths: []string{"$.b\x1b[31m"}}
		details.Commands = []PluginCommand{{Name: "run\x1b[31m", ExitCodes: []plugins.ExitCode{{Code: 2, Meaning: "Failed\x1b[0m."}}}}

		for _, row := range (&pluginInfoView{PluginDetails: details}).KeyValues() {
			assert.NotContains(t, row[1], "\x1b", row[0])
			assert.NotContains(t, row[1], "\x07", row[0])
		}

		r, stdout, _ := pluginRenderer("")
		r.PluginInfo(details)

		assert.NotContains(t, stdout.String(), "\x1b")
		assert.Contains(t, stdout.String(), "Reads \xef\xbf\xbd]0;title\xef\xbf\xbdit.")
	})

	t.Run("the JSON object of an approval has its time", func(t *testing.T) {
		view := &pluginInfoView{PluginDetails: PluginDetails{ApprovedTenants: []PluginApproval{{Tenant: "acme.us.auth0.com", PermissionsHash: "sha256:aaa", ApprovedAt: approvedAt}}}}

		assert.Contains(t, jsonOf(t, view), `"approvedTenants":[{"tenant":"acme.us.auth0.com","permissionsHash":"sha256:aaa","approvedAt":"2026-10-01T12:00:00Z"}]`)
	})
}

// checkmatePluginDetails is a plugin as the registry has it: a description that
// needs wrapping, secret fields with reasons, many removed fields, and commands
// with exit codes.
func checkmatePluginDetails() PluginDetails {
	anywhere := make([]string, 35)
	for i := range anywhere {
		anywhere[i] = fmt.Sprintf("field_%d", i)
	}

	return PluginDetails{
		ID:              "auth0/checkmate",
		Version:         "1.2.0",
		Description:     "Audits a tenant against security best practices and reports the findings in a readable way for people.",
		Owner:           plugins.Owner{Team: "Developer Tools", Bugs: "https://example.com/bugs"},
		Homepage:        "https://example.com/checkmate",
		Requires:        ">=1.38.0",
		Platforms:       []plugins.Platform{plugins.PlatformDarwinArm64, plugins.PlatformLinuxX64},
		Permissions:     PluginPermissions{Scopes: 12, Hosts: 1, Env: 2, Secrets: 2},
		PermissionsHash: "sha256:0123456789abcdef0123456789abcdef",
		Versions:        []PluginVersion{{Version: "1.2.0", Latest: true}, {Version: "1.1.0"}, {Version: "1.0.0", Revoked: true}},
		Installed:       &PluginInstalled{Version: "1.2.0", Verified: true},
		ApprovedTenants: []PluginApproval{{Tenant: "acme.us.auth0.com", PermissionsHash: "sha256:0123456789abcdef0123456789abcdef"}},
		Secrets: []plugins.SecretPermission{
			{Path: "$[*].options.bindPassword", Reason: "Binds to the directory so that the audit can check that the connection settings are valid and secure."},
			{Path: "$.settings.token", Reason: "Covers 100% of the checks."},
		},
		RemovedFields: PluginRemovedFields{Anywhere: anywhere, Paths: []string{"$[*].options.bindPassword", "$.settings.token", "$.a", "$.b", "$.c", "$.d"}},
		Commands: []PluginCommand{
			{Name: "audit", ExitCodes: []plugins.ExitCode{
				{Code: 2, Meaning: "Nothing was found in the tenant, so there is nothing to report and the audit stops here."},
				{Code: 10, Meaning: "Findings were reported."},
			}},
			{Name: "fix", Interactive: true, ExitCodes: []plugins.ExitCode{}},
		},
	}
}

// renderPluginInfo returns the text of plugin info for a width, with colors as
// they are set.
func renderPluginInfo(details PluginDetails, width int) string {
	r, stdout, _ := pluginRenderer("")
	r.Result(&pluginInfoView{PluginDetails: details, width: width})

	return stdout.String()
}

// trimLines removes the spaces that the table adds at the end of each line.
func trimLines(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}

	return strings.Join(lines, "\n")
}

// stripANSI removes the color and style sequences from text.
func stripANSI(text string) string {
	return regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(text, "")
}

func TestPluginInfoLayout(t *testing.T) {
	setColors(t, false)

	const unwrapped = `  ID                auth0/checkmate
  VERSION           1.2.0
  DESCRIPTION       Audits a tenant against security best practices and reports the findings in a readable way for people.
  OWNER             Developer Tools https://example.com/bugs
  HOMEPAGE          https://example.com/checkmate
  REQUIRES          auth0-cli >=1.38.0
  PLATFORMS         darwin-arm64, linux-x64
  PERMISSIONS       12 scopes, 1 host, 0 file paths, 2 environment variables, 2 secret fields
  PERMISSIONS HASH  sha256:0123456789abcdef0123456789abcdef
  VERSIONS          1.2.0 (latest), 1.1.0, 1.0.0 (revoked)
  INSTALLED         1.2.0
  APPROVED TENANTS  acme.us.auth0.com
  SECRET FIELDS     Experimental. The plugin can read these fields, which the CLI otherwise removes:
                    $[*].options.bindPassword
                      Binds to the directory so that the audit can check that the connection settings are valid and secure.
                    $.settings.token
                      Covers 100% of the checks.
  REMOVED FIELDS    35 names at any depth, 6 paths (listed with --json)
  COMMANDS          audit
                      2   Nothing was found in the tenant, so there is nothing to report and the audit stops here.
                      10  Findings were reported.
                    fix (interactive)
`

	const wrapped80 = `  ID                auth0/checkmate
  VERSION           1.2.0
  DESCRIPTION       Audits a tenant against security best practices and
                    reports the findings in a readable way for people.
  OWNER             Developer Tools https://example.com/bugs
  HOMEPAGE          https://example.com/checkmate
  REQUIRES          auth0-cli >=1.38.0
  PLATFORMS         darwin-arm64, linux-x64
  PERMISSIONS       12 scopes, 1 host, 0 file paths, 2 environment variables,
                    2 secret fields
  PERMISSIONS HASH  sha256:0123456789abcdef0123456789abcdef
  VERSIONS          1.2.0 (latest), 1.1.0, 1.0.0 (revoked)
  INSTALLED         1.2.0
  APPROVED TENANTS  acme.us.auth0.com
  SECRET FIELDS     Experimental. The plugin can read these fields, which the
                    CLI otherwise removes:
                    $[*].options.bindPassword
                      Binds to the directory so that the audit can check that
                      the connection settings are valid and secure.
                    $.settings.token
                      Covers 100% of the checks.
  REMOVED FIELDS    35 names at any depth, 6 paths (listed with --json)
  COMMANDS          audit
                      2   Nothing was found in the tenant, so there is nothing
                          to report and the audit stops here.
                      10  Findings were reported.
                    fix (interactive)
`

	const wrapped100 = `  ID                auth0/checkmate
  VERSION           1.2.0
  DESCRIPTION       Audits a tenant against security best practices and reports the findings in a
                    readable way for people.
  OWNER             Developer Tools https://example.com/bugs
  HOMEPAGE          https://example.com/checkmate
  REQUIRES          auth0-cli >=1.38.0
  PLATFORMS         darwin-arm64, linux-x64
  PERMISSIONS       12 scopes, 1 host, 0 file paths, 2 environment variables, 2 secret fields
  PERMISSIONS HASH  sha256:0123456789abcdef0123456789abcdef
  VERSIONS          1.2.0 (latest), 1.1.0, 1.0.0 (revoked)
  INSTALLED         1.2.0
  APPROVED TENANTS  acme.us.auth0.com
  SECRET FIELDS     Experimental. The plugin can read these fields, which the CLI otherwise
                    removes:
                    $[*].options.bindPassword
                      Binds to the directory so that the audit can check that the connection
                      settings are valid and secure.
                    $.settings.token
                      Covers 100% of the checks.
  REMOVED FIELDS    35 names at any depth, 6 paths (listed with --json)
  COMMANDS          audit
                      2   Nothing was found in the tenant, so there is nothing to report and the
                          audit stops here.
                      10  Findings were reported.
                    fix (interactive)
`

	tests := []struct {
		name  string
		width int
		want  string
	}{
		{"not wrapped", 0, unwrapped},
		{"80 columns", 80, wrapped80},
		{"100 columns", 100, wrapped100},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			out := renderPluginInfo(checkmatePluginDetails(), test.width)

			assert.Equal(t, test.want, trimLines(out))

			// The table pads every line to its widest, so no line may be wider than the
			// terminal, or the padding wraps into blank lines.
			for _, line := range strings.Split(out, "\n") {
				if test.width > 0 {
					assert.LessOrEqual(t, plugins.Cells(line), test.width, line)
				}
			}
		})
	}

	t.Run("no line is wider than the terminal at any width", func(t *testing.T) {
		for width := 65; width <= 100; width += 5 {
			for _, line := range strings.Split(renderPluginInfo(checkmatePluginDetails(), width), "\n") {
				assert.LessOrEqual(t, plugins.Cells(line), width, "width %d: %q", width, line)
			}
		}
	})

	t.Run("a word that is longer than the line is kept whole", func(t *testing.T) {
		details := checkmatePluginDetails()
		long := strings.Repeat("0123456789abcdef", 6)
		details.Description = "See " + long + " for more."

		assert.Contains(t, renderPluginInfo(details, 60), long)
	})

	t.Run("a real hash is cut short when it does not fit, and is whole when it does", func(t *testing.T) {
		details := checkmatePluginDetails()
		digest := strings.Repeat("0123456789abcdef", 4)
		details.PermissionsHash = "sha256:" + digest

		narrow := renderPluginInfo(details, 80)
		assert.Contains(t, narrow, "PERMISSIONS HASH  sha256:0123456789ab... (whole hash with --json)")
		assert.NotContains(t, narrow, digest)

		for _, line := range strings.Split(narrow, "\n") {
			assert.LessOrEqual(t, plugins.Cells(line), 80, line)
		}

		assert.Contains(t, renderPluginInfo(details, 100), "PERMISSIONS HASH  sha256:"+digest)
		assert.Contains(t, renderPluginInfo(details, 0), "PERMISSIONS HASH  sha256:"+digest)
	})
}

func TestPluginInfoView_RemovedFields(t *testing.T) {
	tests := []struct {
		name    string
		removed PluginRemovedFields
		want    string
	}{
		{"one of each", PluginRemovedFields{Anywhere: []string{"a"}, Paths: []string{"$.b"}}, "1 name at any depth, 1 path (listed with --json)"},
		{"several of each", PluginRemovedFields{Anywhere: []string{"a", "b"}, Paths: []string{"$.a", "$.b", "$.c"}}, "2 names at any depth, 3 paths (listed with --json)"},
		{"only names", PluginRemovedFields{Anywhere: []string{"a", "b"}}, "2 names at any depth (listed with --json)"},
		{"only paths", PluginRemovedFields{Paths: []string{"$.a"}}, "1 path (listed with --json)"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rows := (&pluginInfoView{PluginDetails: PluginDetails{RemovedFields: test.removed}}).KeyValues()

			assert.Contains(t, rows, []string{"REMOVED FIELDS", test.want})
		})
	}

	t.Run("the JSON output keeps the full lists", func(t *testing.T) {
		details := checkmatePluginDetails()

		r, stdout, _ := pluginRenderer(OutputFormatJSONCompact)
		r.PluginInfo(details)

		var decoded PluginDetails
		require.NoError(t, json.Unmarshal(stdout.Bytes(), &decoded))
		assert.Equal(t, details.RemovedFields, decoded.RemovedFields)
		assert.Len(t, decoded.RemovedFields.Anywhere, 35)
	})
}

func TestPluginInfoStyle(t *testing.T) {
	setColors(t, true)

	const (
		bold  = "\x1b[1m"
		faint = "\x1b[2m"
		cyan  = "\x1b[96m"
		reset = "\x1b[0m"
	)

	out := renderPluginInfo(checkmatePluginDetails(), 80)

	// The colors take no cells, so the text lines up exactly as without them.
	setColors(t, false)
	assert.Equal(t, renderPluginInfo(checkmatePluginDetails(), 80), stripANSI(out))

	tests := []struct {
		name string
		want string
	}{
		{"the labels are bold", bold + "DESCRIPTION" + reset},
		{"the labels of the details are bold", bold + "SECRET FIELDS" + reset},
		{"the plugin ID is cyan", cyan + "auth0/checkmate" + reset},
		{"the note about the secret fields is faint, a line at a time", faint + "Experimental. The plugin can read these fields, which the" + reset},
		{"the next line of the note is faint too", faint + "CLI otherwise removes:" + reset},
		{"a secret path is cyan", cyan + "$[*].options.bindPassword" + reset},
		{"a reason is faint and indented", "  " + faint + "Binds to the directory so that the audit can check that" + reset},
		{"the next line of a reason is faint and indented", "  " + faint + "the connection settings are valid and secure." + reset},
		{"a percent sign is kept", "  " + faint + "Covers 100% of the checks." + reset},
		{"a command name is bold", bold + "audit" + reset},
		{"an interactive mark is faint", bold + "fix" + reset + " " + faint + "(interactive)" + reset},
		{"an exit code is cyan and its meaning is not", "  " + cyan + "2" + reset + "   Nothing was found in the tenant, so there is nothing"},
		{"a wrapped meaning starts under the meaning", "\n                          to report and the audit stops here."},
		{"the longer exit code is cyan", "  " + cyan + "10" + reset + "  Findings were reported."},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Contains(t, out, test.want)
		})
	}

	t.Run("the note about the exit codes is faint", func(t *testing.T) {
		setColors(t, true)

		details := checkmatePluginDetails()
		details.Installed = nil

		assert.Contains(t, renderPluginInfo(details, 100), faint+"Exit codes are shown once this version is installed."+reset)
	})

	t.Run("nothing is styled without colors", func(t *testing.T) {
		setColors(t, false)

		assert.NotContains(t, renderPluginInfo(checkmatePluginDetails(), 80), "\x1b")
	})
}

// pluginRenderer returns a renderer that writes to buffers.
func pluginRenderer(format OutputFormat) (*Renderer, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer

	return &Renderer{MessageWriter: &stderr, ResultWriter: &stdout, Format: format}, &stdout, &stderr
}

func TestRenderer_PluginSearchList(t *testing.T) {
	found := []PluginSearchResult{
		{ID: "auth0/checkmate", Name: "checkmate", Version: "1.2.0", Installed: true, Description: "Audits a tenant"},
		{ID: "auth0/old", Name: "old", Version: "1.0.0", Description: hostilePluginText, Deprecated: &PluginDeprecation{Message: "Gone"}},
	}

	t.Run("prints csv", func(t *testing.T) {
		r, stdout, _ := pluginRenderer(OutputFormatCSV)
		r.PluginSearchList(found)

		assert.Equal(t, "ID,Version,Installed,Description,Stability\nauth0/checkmate,1.2.0,yes,Audits a tenant,stable\nauth0/old,1.0.0,no,(deprecated) "+cleanPluginText+",stable\n", stdout.String())
	})

	t.Run("says when there is nothing", func(t *testing.T) {
		r, stdout, stderr := pluginRenderer("")
		r.PluginSearchList(nil)

		assert.Empty(t, stdout.String())
		assert.Contains(t, stderr.String(), "No plugins available. Try a different search, or run: auth0 plugin search")
	})

	t.Run("prints an empty list as JSON", func(t *testing.T) {
		r, stdout, stderr := pluginRenderer(OutputFormatJSONCompact)
		r.PluginSearchList(nil)

		assert.JSONEq(t, `[]`, stdout.String())
		assert.Empty(t, stderr.String())
	})
}

func TestRenderer_PluginList(t *testing.T) {
	installed := []PluginListEntry{{ID: "auth0/checkmate", Name: "checkmate", Version: "2.0.0", Pinned: true, Previous: "1.0.0", SizeBytes: 1536}}

	t.Run("prints csv", func(t *testing.T) {
		r, stdout, _ := pluginRenderer(OutputFormatCSV)
		r.PluginList(installed)

		assert.Equal(t, "ID,Version,Pinned,Previous,Size,Stability\nauth0/checkmate,2.0.0,yes,1.0.0,1.5 kB,stable\n", stdout.String())
	})

	t.Run("has the column of linked plugins only when a plugin is linked", func(t *testing.T) {
		r, stdout, _ := pluginRenderer(OutputFormatCSV)
		r.PluginList(append(slices.Clone(installed), PluginListEntry{ID: "auth0/mine", Version: "0.1.0", Linked: true}))

		assert.Equal(t, "ID,Version,Pinned,Previous,Size,Linked,Stability\nauth0/checkmate,2.0.0,yes,1.0.0,1.5 kB,no,stable\nauth0/mine,0.1.0,no,,0 B,yes,stable\n", stdout.String())
	})

	t.Run("says when nothing is installed", func(t *testing.T) {
		r, stdout, stderr := pluginRenderer("")
		r.PluginList(nil)

		assert.Empty(t, stdout.String())
		assert.Contains(t, stderr.String(), "No installed plugins available. Find one with: auth0 plugin search")
	})
}

func TestRenderer_PluginInfo(t *testing.T) {
	details := PluginDetails{ID: "auth0/checkmate", Version: "1.0.0", Description: hostilePluginText, Versions: []PluginVersion{}, ApprovedTenants: []PluginApproval{}}

	r, stdout, _ := pluginRenderer("")
	r.PluginInfo(details)

	assert.Contains(t, stdout.String(), "DESCRIPTION")
	assert.Contains(t, stdout.String(), cleanPluginText)
	assert.NotContains(t, stdout.String(), "\u202e")
}

func TestRenderer_PluginChange(t *testing.T) {
	change := PluginChangeResult{ID: "auth0/checkmate", Version: "1.0.0", Action: "installed"}

	r, stdout, _ := pluginRenderer(OutputFormatJSONCompact)
	r.PluginChange(change)
	assert.JSONEq(t, `{"id":"auth0/checkmate","version":"1.0.0","previousVersion":"","action":"installed","pinned":false,"approvalRequired":false}`, stdout.String())

	r, stdout, _ = pluginRenderer(OutputFormatJSONCompact)
	r.PluginChanges([]PluginChangeResult{change, {ID: "auth0/other", Action: "skipped", Pinned: true, Available: "2.0.0"}})
	assert.JSONEq(t, `[
		{"id":"auth0/checkmate","version":"1.0.0","previousVersion":"","action":"installed","pinned":false,"approvalRequired":false},
		{"id":"auth0/other","version":"","previousVersion":"","action":"skipped","pinned":true,"approvalRequired":false,"available":"2.0.0"}
	]`, stdout.String())

	// A person gets the lines that the command printed for each plugin, not a table
	// or a CSV file.
	for _, format := range []OutputFormat{"", OutputFormatCSV} {
		r, stdout, stderr := pluginRenderer(format)
		r.PluginChange(change)
		r.PluginChanges([]PluginChangeResult{change})

		assert.Empty(t, stdout.String(), format)
		assert.Empty(t, stderr.String(), format)
	}
}

func TestRenderer_PluginLines(t *testing.T) {
	r, stdout, stderr := pluginRenderer("")

	r.PluginSummary("auth0/"+hostilePluginText, "1.0.0", hostilePluginText)
	r.PluginDownload(90_500_000, plugins.PlatformLinuxX64)
	r.PluginUninstalled("auth0/checkmate", 1536)

	assert.Empty(t, stdout.String())

	lines := bytes.Split(bytes.TrimSpace(stderr.Bytes()), []byte("\n"))
	require.Len(t, lines, 3)
	assert.Contains(t, string(lines[0]), "auth0/"+cleanPluginText+" 1.0.0  "+cleanPluginText)
	assert.NotContains(t, stderr.String(), "\u202e")
	assert.Contains(t, string(lines[1]), "Download: 90.5 MB (linux-x64)")
	assert.Contains(t, string(lines[2]), "Uninstalled auth0/checkmate and freed 1.5 kB.")
}

func TestPluginInfoView_Beta(t *testing.T) {
	details := PluginDetails{
		ID:              "auth0/checkmate",
		Version:         "1.0.0-beta.2",
		Description:     "Audits a tenant",
		Versions:        []PluginVersion{{Version: "1.0.0-beta.2", Latest: true}, {Version: "1.0.0-beta.1", Revoked: true}, {Version: "0.9.0"}},
		Installed:       &PluginInstalled{Version: "1.0.0-beta.1", Verified: true},
		ApprovedTenants: []PluginApproval{},
	}

	rows := map[string]string{}
	for _, row := range (&pluginInfoView{PluginDetails: details}).KeyValues() {
		rows[row[0]] = row[1]
	}

	assert.Equal(t, "1.0.0-beta.2 [beta]", rows["VERSION"])
	assert.Equal(t, "1.0.0-beta.2 [beta] (latest), 1.0.0-beta.1 [beta] (revoked), 0.9.0", rows["VERSIONS"])
	assert.Equal(t, "1.0.0-beta.1 [beta]", rows["INSTALLED"])
}

func TestRenderer_PluginStability(t *testing.T) {
	t.Run("search, list and info say it in JSON", func(t *testing.T) {
		r, stdout, _ := pluginRenderer(OutputFormatJSONCompact)
		r.PluginSearchList([]PluginSearchResult{{ID: "auth0/a", Version: "1.0.0-beta.1"}, {ID: "auth0/b", Version: "2.0.0"}, {ID: "auth0/c", Version: "1.0.0-0"}})
		assert.JSONEq(t, `[
			{"id":"auth0/a","name":"","version":"1.0.0-beta.1","stability":"beta","installed":false,"description":"","deprecated":null},
			{"id":"auth0/b","name":"","version":"2.0.0","stability":"stable","installed":false,"description":"","deprecated":null},
			{"id":"auth0/c","name":"","version":"1.0.0-0","stability":"prerelease","installed":false,"description":"","deprecated":null}]`, stdout.String())

		r, stdout, _ = pluginRenderer(OutputFormatJSONCompact)
		r.PluginList([]PluginListEntry{{ID: "auth0/a", Version: "1.0.0-rc.1"}})
		assert.JSONEq(t, `[{"id":"auth0/a","name":"","version":"1.0.0-rc.1","stability":"rc","pinned":false,"previous":"","sizeBytes":0,"linked":false}]`, stdout.String())

		r, stdout, _ = pluginRenderer(OutputFormatJSON)
		r.PluginInfo(PluginDetails{ID: "auth0/a", Version: "1.0.0-alpha.3", Versions: []PluginVersion{}, ApprovedTenants: []PluginApproval{}})
		assert.Contains(t, stdout.String(), `"stability": "alpha"`)
	})

	t.Run("search and list put the stability in a column of its own in CSV", func(t *testing.T) {
		r, stdout, _ := pluginRenderer(OutputFormatCSV)
		r.PluginSearchList([]PluginSearchResult{{ID: "auth0/a", Version: "1.0.0-beta.1", Description: "A"}})
		assert.Equal(t, "ID,Version,Installed,Description,Stability\nauth0/a,1.0.0-beta.1,no,A,beta\n", stdout.String())

		r, stdout, _ = pluginRenderer(OutputFormatCSV)
		r.PluginList([]PluginListEntry{{ID: "auth0/a", Version: "1.0.0-beta.1"}})
		assert.Equal(t, "ID,Version,Pinned,Previous,Size,Stability\nauth0/a,1.0.0-beta.1,no,,0 B,beta\n", stdout.String())
	})

	t.Run("the table puts the tag after the version", func(t *testing.T) {
		r, stdout, _ := pluginRenderer("")
		r.PluginSearchList([]PluginSearchResult{{ID: "auth0/a", Version: "1.0.0-beta.1", Description: "A"}, {ID: "auth0/b", Version: "2.0.0", Description: "B"}})

		assert.Contains(t, stdout.String(), "1.0.0-beta.1 [beta]")
		assert.NotContains(t, stdout.String(), "2.0.0 [")
	})
}
