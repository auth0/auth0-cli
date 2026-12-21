package approvals_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/ansi"
	"github.com/auth0/auth0-cli/internal/plugins"
	"github.com/auth0/auth0-cli/internal/plugins/approvals"
)

// setColors turns the colors of the ansi package on or off for one test.
func setColors(t *testing.T, on bool) {
	t.Helper()

	force, disable, override := ansi.ForceColors, ansi.DisableColors, ansi.EnvironmentOverrideColors
	ansi.ForceColors, ansi.EnvironmentOverrideColors = on, false
	ansi.Initialize(!on)

	t.Cleanup(func() {
		ansi.ForceColors, ansi.EnvironmentOverrideColors = force, override
		ansi.Initialize(disable)
	})
}

// The styles as the ansi package writes them.
func bold(text string) string  { return "\x1b[1m" + text + "\x1b[0m" }
func cyan(text string) string  { return "\x1b[96m" + text + "\x1b[0m" }
func faint(text string) string { return "\x1b[2m" + text + "\x1b[0m" }

// checkmate is a request that looks like the one of a real plugin: a secret field,
// scopes with long reasons, and a file path with spaces in it.
var checkmate = approvals.Request{
	ID:      "auth0/checkmate",
	Version: "1.0.0",
	New: plugins.Permissions{
		Secrets: []plugins.SecretPermission{{
			Path:   "$.resource_servers[*].token_encryption.encryption_key",
			Reason: "The token encryption check needs to see that a public encryption key is configured for an API. It reads only whether the key is present, never its content.",
		}},
		Scopes: []plugins.ScopePermission{
			{Name: "read:actions", Reason: "Reads the Actions of the tenant, to check that none of them runs code that is not reviewed or that uses an outdated runtime."},
			{Name: "read:event_streams", Reason: "Reads the event streams, to check that they deliver to a destination.", Optional: true},
		},
		Hosts: []plugins.HostPermission{{Host: "api.github.com", Reason: "Checks the versions of the SDKs that the applications use."}},
		Files: []plugins.FilePermission{{
			Path:   "./checkmate-report, or the directory given with --output-dir",
			Access: plugins.FileAccessWrite,
			Reason: "Writes the HTML, JSON and PDF report files to this directory.",
		}},
		Env: []plugins.EnvPermission{{Name: "GITHUB_TOKEN", Reason: "Lets the GitHub API calls use your own rate limit."}},
	},
	NewCommands: []plugins.ConsentCommand{{Name: "run"}},
}

func TestScreensWrapAtTheWidth(t *testing.T) {
	const secretPath = "$.resource_servers[*].token_encryption.encryption_key"

	onlySecret := approvals.Request{ID: id, Version: "1.0.0", New: plugins.Permissions{
		Secrets: []plugins.SecretPermission{{Path: secretPath, Reason: "Reads whether the key is present."}},
	}}

	tests := []struct {
		name  string
		req   approvals.Request
		width int
		exact bool // Render the exact view instead of the screen.
		want  string
	}{
		{
			name:  "a first screen at 80 columns",
			req:   checkmate,
			width: 80,
			want: "This plugin asks to use your Auth0 tenant acme.us.auth0.com:\n" +
				"\n" +
				"Secret fields  This plugin can read these secret fields, which the CLI otherwise\n" +
				"               removes from responses:\n" +
				"  $.resource_servers[*].token_encryption.encryption_key\n" +
				"      The token encryption check needs to see that a public encryption key is\n" +
				"      configured for an API. It reads only whether the key is present, never its\n" +
				"      content.\n" +
				"\n" +
				"Auth0 API scopes\n" +
				"  read:actions\n" +
				"      Reads the Actions of the tenant, to check that none of them runs code that\n" +
				"      is not reviewed or that uses an outdated runtime.\n" +
				"  read:event_streams  (used if available)\n" +
				"      Reads the event streams, to check that they deliver to a destination.\n" +
				"\n" +
				"Hosts\n" +
				"  api.github.com\n" +
				"      Checks the versions of the SDKs that the applications use.\n" +
				"\n" +
				"Files\n" +
				"  ./checkmate-report, or the directory given with --output-dir  (write)\n" +
				"      Writes the HTML, JSON and PDF report files to this directory.\n" +
				"\n" +
				"Environment\n" +
				"  GITHUB_TOKEN\n" +
				"      Lets the GitHub API calls use your own rate limit.\n" +
				"\n" +
				"Interactive  no\n" +
				"\n" +
				"Each command runs with only the permissions it needs. Hosts and files are\n" +
				"declared by the publisher and are not enforced by the CLI.\n" +
				"\n",
		},
		{
			name:  "a first screen at width 0 does not wrap",
			req:   checkmate,
			width: 0,
			want: "This plugin asks to use your Auth0 tenant acme.us.auth0.com:\n" +
				"\n" +
				"Secret fields  This plugin can read these secret fields, which the CLI otherwise removes from responses:\n" +
				"  $.resource_servers[*].token_encryption.encryption_key\n" +
				"      The token encryption check needs to see that a public encryption key is configured for an API. It reads only whether the key is present, never its content.\n" +
				"\n" +
				"Auth0 API scopes\n" +
				"  read:actions\n" +
				"      Reads the Actions of the tenant, to check that none of them runs code that is not reviewed or that uses an outdated runtime.\n" +
				"  read:event_streams  (used if available)\n" +
				"      Reads the event streams, to check that they deliver to a destination.\n" +
				"\n" +
				"Hosts\n" +
				"  api.github.com\n" +
				"      Checks the versions of the SDKs that the applications use.\n" +
				"\n" +
				"Files\n" +
				"  ./checkmate-report, or the directory given with --output-dir  (write)\n" +
				"      Writes the HTML, JSON and PDF report files to this directory.\n" +
				"\n" +
				"Environment\n" +
				"  GITHUB_TOKEN\n" +
				"      Lets the GitHub API calls use your own rate limit.\n" +
				"\n" +
				"Interactive  no\n" +
				"\n" +
				"Each command runs with only the permissions it needs. Hosts and files are declared by the publisher and are not enforced by the CLI.\n" +
				"\n",
		},
		{
			name:  "the exact view at 80 columns",
			req:   checkmate,
			width: 80,
			exact: true,
			want: "\n" +
				"Secret paths\n" +
				"  $.resource_servers[*].token_encryption.encryption_key\n" +
				"\n" +
				"Exact scopes\n" +
				"  read:actions\n" +
				"  read:event_streams  (optional)\n" +
				"\n",
		},
		{
			name:  "a secret path that is wider than the screen is never cut",
			req:   onlySecret,
			width: 40,
			want: "This plugin asks to use your Auth0\n" +
				"tenant acme.us.auth0.com:\n" +
				"\n" +
				"Secret fields  This plugin can read\n" +
				"               these secret fields,\n" +
				"               which the CLI otherwise\n" +
				"               removes from responses:\n" +
				"  " + secretPath + "\n" +
				"      Reads whether the key is present.\n" +
				"\n" +
				"Auth0 API scopes  none\n" +
				"\n" +
				"Interactive  no\n" +
				"\n" +
				"Each command runs with only the\n" +
				"permissions it needs. Hosts and files\n" +
				"are declared by the publisher and are\n" +
				"not enforced by the CLI.\n" +
				"\n",
		},
		{
			name:  "the exact view of a secret path that is wider than the screen",
			req:   onlySecret,
			width: 40,
			exact: true,
			want:  "\nSecret paths\n  " + secretPath + "\n\n",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			setColors(t, false)

			var got string
			if test.exact {
				got = approvals.RenderExactScopes(test.req, test.width)
			} else {
				got = approvals.Render(tenant, test.req, test.width)
			}

			assert.Equal(t, test.want, got)
			assert.NotContains(t, got, "\x1b", "no colors when they are off")

			if test.width > 0 {
				for _, line := range strings.Split(got, "\n") {
					if !strings.Contains(line, secretPath) {
						assert.LessOrEqual(t, plugins.Cells(line), test.width, "a line takes at most the width, unless it holds a whole path: %q", line)
					}
				}
			}
		})
	}
}

func TestUpdateScreenWraps(t *testing.T) {
	before := plugins.Permissions{Scopes: requiredScopes("read:clients")}
	update := approvals.Request{ID: id, Version: "1.1.0", Old: &before, New: plugins.Permissions{
		Scopes:  requiredScopes("read:clients"),
		Secrets: []plugins.SecretPermission{{Path: "$.resource_servers[*].token_encryption.encryption_key", Reason: "Reads only whether the key is present, never its content, so that the check can tell."}},
		Files:   []plugins.FilePermission{{Path: "./checkmate-report, or the directory given with --output-dir", Access: plugins.FileAccessWrite, Reason: "Writes the report."}},
	}}

	setColors(t, false)

	assert.Equal(t, "auth0/checkmate 1.1.0 asks for different permissions on tenant acme.us.auth0.com\n"+
		"\n"+
		"This version can read more secret fields, which the CLI otherwise removes from\n"+
		"responses:\n"+
		"\n"+
		"Added    secret field $.resource_servers[*].token_encryption.encryption_key\n"+
		"      Reads only whether the key is present, never its content, so that the\n"+
		"      check can tell.\n"+
		"Added    file ./checkmate-report, or the directory given with --output-dir\n"+
		"         (write)\n"+
		"      Writes the report.\n"+
		"\n"+
		"Each command runs with only the permissions it needs. Hosts and files are\n"+
		"declared by the publisher and are not enforced by the CLI.\n"+
		"\n", approvals.Render(tenant, update, 80))

	assert.Equal(t, "auth0/checkmate 1.1.0 asks for different permissions on tenant acme.us.auth0.com\n"+
		"\n"+
		"This version can read more secret fields, which the CLI otherwise removes from responses:\n"+
		"\n"+
		"Added    secret field $.resource_servers[*].token_encryption.encryption_key\n"+
		"      Reads only whether the key is present, never its content, so that the check can tell.\n"+
		"Added    file ./checkmate-report, or the directory given with --output-dir  (write)\n"+
		"      Writes the report.\n"+
		"\n"+
		"Each command runs with only the permissions it needs. Hosts and files are declared by the publisher and are not enforced by the CLI.\n"+
		"\n", approvals.Render(tenant, update, 0))
}

func TestAskDoesNotWrapForAWriterThatIsNotATerminal(t *testing.T) {
	setColors(t, false)

	reason := strings.Repeat("A reason with many short words. ", 5)
	req := request
	req.New = plugins.Permissions{Hosts: []plugins.HostPermission{{Host: "a.io", Reason: reason}}}
	req.NewCommands = nil

	c, _, out := newConsenter(t, person, "n")
	require.ErrorIs(t, c.Ask(t.Context(), req), approvals.ErrDeclined)

	assert.Contains(t, out.String(), "\n      "+strings.TrimSpace(reason)+"\n", "the reason is one line, as a script wants it")
}

func TestScreensAreStyled(t *testing.T) {
	setColors(t, true)

	req := approvals.Request{ID: "auth0/checkmate", Version: "1.0.0", New: plugins.Permissions{
		Secrets: []plugins.SecretPermission{{Path: "$.client_secret", Reason: "Rotate the secret."}},
		Scopes:  []plugins.ScopePermission{{Name: "read:actions", Reason: "Reads the Actions.", Optional: true}},
		Files:   []plugins.FilePermission{{Path: "./report dir", Access: plugins.FileAccessWrite, Reason: "Writes the report."}},
	}}

	t.Run("a first screen", func(t *testing.T) {
		assert.Equal(t, "This plugin asks to use your Auth0 tenant acme.us.auth0.com:\n"+
			"\n"+
			bold("Secret fields")+"  "+faint("This plugin can read these secret fields, which the CLI otherwise removes from responses:")+"\n"+
			"  "+cyan("$.client_secret")+"\n"+
			"      "+faint("Rotate the secret.")+"\n"+
			"\n"+
			bold("Auth0 API scopes")+"\n"+
			"  "+cyan("read:actions")+"  "+faint("(used if available)")+"\n"+
			"      "+faint("Reads the Actions.")+"\n"+
			"\n"+
			bold("Files")+"\n"+
			"  "+cyan("./report dir")+"  "+faint("(write)")+"\n"+
			"      "+faint("Writes the report.")+"\n"+
			"\n"+
			bold("Interactive")+"  no\n"+
			"\n"+
			faint("Each command runs with only the permissions it needs. Hosts and files are declared by the publisher and are not enforced by the CLI.")+"\n"+
			"\n", approvals.Render(tenant, req, 0))
	})

	t.Run("the exact view", func(t *testing.T) {
		assert.Equal(t, "\n"+
			bold("Secret paths")+"\n"+
			"  "+cyan("$.client_secret")+"\n"+
			"\n"+
			bold("Exact scopes")+"\n"+
			"  "+cyan("read:actions")+"  "+faint("(optional)")+"\n"+
			"\n", approvals.RenderExactScopes(req, 0))
	})

	t.Run("an update", func(t *testing.T) {
		before := plugins.Permissions{Scopes: []plugins.ScopePermission{{Name: "read:clients", Reason: "List."}}}
		update := approvals.Request{ID: "auth0/checkmate", Version: "1.1.0", Old: &before, New: plugins.Permissions{Scopes: []plugins.ScopePermission{{Name: "read:logs", Reason: "Read the logs."}}}}

		assert.Equal(t, cyan("auth0/checkmate")+" 1.1.0 asks for different permissions on tenant acme.us.auth0.com\n"+
			"\n"+
			bold("Added")+"    "+faint("scope")+" "+cyan("read:logs")+"\n"+
			"      "+faint("Read the logs.")+"\n"+
			bold("Removed")+"  "+faint("scope")+" "+cyan("read:clients")+"\n"+
			"      "+faint("List.")+"\n"+
			"\n"+
			faint("Each command runs with only the permissions it needs. Hosts and files are declared by the publisher and are not enforced by the CLI.")+"\n"+
			"\n", approvals.Render(tenant, update, 0))
	})

	t.Run("a style never runs over a line break", func(t *testing.T) {
		got := approvals.Render(tenant, checkmate, 40)

		for _, line := range strings.Split(got, "\n") {
			opened := strings.Count(line, "\x1b[") - strings.Count(line, "\x1b[0m")
			assert.Equal(t, strings.Count(line, "\x1b[0m"), opened, "every style that a line opens, it closes: %q", line)
		}

		assert.Contains(t, got, cyan("./checkmate-report, or the directory")+"\n    "+cyan("given with --output-dir")+"  "+faint("(write)"), "the words of a path are styled on the line they are on")
	})

	t.Run("a percent sign survives the styles", func(t *testing.T) {
		percent := approvals.Request{ID: id, Version: "1.0.0", New: plugins.Permissions{Hosts: []plugins.HostPermission{{Host: "a.io", Reason: "Uses 100% of %s and %d"}}}}

		assert.Contains(t, approvals.Render(tenant, percent, 0), faint("Uses 100% of %s and %d"))
	})

	t.Run("the prompt is bold and its hint is faint", func(t *testing.T) {
		c, prompter, _ := newConsenter(t, person, "d", "n")
		require.ErrorIs(t, c.Ask(t.Context(), request), approvals.ErrDeclined)

		assert.Equal(t, []string{
			bold("Approve for acme.us.auth0.com? [y/N/d]") + "  " + faint("(d shows the exact scopes)") + " ",
			bold("Approve for acme.us.auth0.com? [y/N]") + " ",
		}, prompter.prompts)
	})

	t.Run("the prompt names the secret paths when the exact view has them", func(t *testing.T) {
		c, prompter, _ := newConsenter(t, person, "n")
		require.ErrorIs(t, c.Ask(t.Context(), approvals.Request{ID: id, Version: "1.0.0", New: plugins.Permissions{Secrets: secrets[:1]}}), approvals.ErrDeclined)

		assert.Equal(t, []string{bold("Approve for acme.us.auth0.com? [y/N/d]") + "  " + faint("(d shows the exact scopes and secret paths)") + " "}, prompter.prompts)
	})
}

// reasonLines returns the lines of the reason of an item of a screen, which are
// the lines after the line of the item and before the next blank line.
func reasonLines(t *testing.T, screen, item string) []string {
	t.Helper()

	lines := strings.Split(screen, "\n")
	start := slices.Index(lines, "  "+item)
	require.GreaterOrEqual(t, start, 0, "the screen has the item %q", item)

	var reason []string

	for _, line := range lines[start+1:] {
		if line == "" {
			break
		}

		reason = append(reason, line)
	}

	return reason
}

func TestReasonWithoutSpacesIsCutAtTheWidth(t *testing.T) {
	setColors(t, false)

	reason := strings.Repeat("漢", 200)
	req := approvals.Request{ID: id, Version: "1.0.0", New: plugins.Permissions{
		Hosts: []plugins.HostPermission{{Host: "a.io", Reason: reason}},
	}}

	for _, width := range []int{40, 80} {
		t.Run(fmt.Sprintf("at %d columns", width), func(t *testing.T) {
			got := approvals.Render(tenant, req, width)

			for _, line := range strings.Split(got, "\n") {
				assert.LessOrEqual(t, plugins.Cells(line), width, "a line takes at most the width: %q", line)
			}

			lines := reasonLines(t, got, "a.io")
			require.Greater(t, len(lines), 1, "the reason is on more than one line")

			var joined strings.Builder

			for _, line := range lines {
				assert.True(t, strings.HasPrefix(line, "      "), "a reason line has the reason indent: %q", line)
				assert.NotEqual(t, ' ', []rune(line)[6], "a reason line has no more than the reason indent: %q", line)

				joined.WriteString(strings.TrimPrefix(line, "      "))
			}

			assert.Equal(t, reason, joined.String(), "the pieces make up the whole reason")
		})
	}
}

func TestReasonCannotFakeAHeaderAfterTheSoftWrap(t *testing.T) {
	setColors(t, false)

	// The blank characters are braille patterns, which are not spaces, so the
	// reason is one word that a terminal would wrap to the first column.
	const blank = "\xe2\xa0\x80"

	req := approvals.Request{ID: id, Version: "1.0.0", New: plugins.Permissions{
		Hosts: []plugins.HostPermission{{Host: "a.io", Reason: strings.Repeat("x", 74) + blank + blank + "Hosts"}},
	}}

	got := approvals.Render(tenant, req, 80)
	headers := []string{"This plugin asks", "Hosts", "Auth0 API scopes", "Interactive", "Each command", "declared by"}

	for _, line := range strings.Split(got, "\n") {
		assert.LessOrEqual(t, plugins.Cells(line), 80, "a line takes at most the width: %q", line)

		if line == "" || line[0] == ' ' {
			continue
		}

		assert.True(t, slices.ContainsFunc(headers, func(header string) bool { return strings.HasPrefix(line, header) }), "a line in the first column is a real header: %q", line)
	}

	assert.Equal(t, 1, strings.Count(got, "\nHosts\n"), "there is one header of Hosts")
}

func TestFilePathIsShownInFull(t *testing.T) {
	setColors(t, false)

	const tail = "../../.ssh/authorized_keys"

	// The path is 232 characters, which is more than a reason may show, and has no
	// space that a line could break at.
	path := "$CWD/" + strings.Repeat("a", 232-len("$CWD/")-len(tail)) + tail
	require.Len(t, path, 232)

	first := approvals.Request{ID: id, Version: "1.0.0", New: plugins.Permissions{
		Files: []plugins.FilePermission{{Path: path, Access: plugins.FileAccessWrite, Reason: "Save the report"}},
	}}
	update := approvals.Request{ID: id, Version: "1.1.0", Old: &plugins.Permissions{}, New: first.New}

	// The filesText function returns the Files section, up to the blank line, with
	// all white space removed, so that a path that wraps is one string.
	filesText := func(t *testing.T, screen string) string {
		t.Helper()

		_, after, found := strings.Cut(screen, "Files\n")
		require.True(t, found, "the screen has a Files section: %q", screen)

		section, _, _ := strings.Cut(after, "\n\n")

		return strings.Join(strings.Fields(section), "")
	}

	for _, width := range []int{0, 40, 80, 120} {
		t.Run(fmt.Sprintf("the first screen at %d columns", width), func(t *testing.T) {
			got := approvals.Render(tenant, first, width)

			assert.Contains(t, filesText(t, got), path+"(write)", "the whole path is on the screen, and its end with it")

			if width == 0 {
				assert.Contains(t, got, "  "+path+"  (write)\n")

				return
			}

			for _, line := range strings.Split(got, "\n") {
				assert.LessOrEqual(t, plugins.Cells(line), width, "a line takes at most the width: %q", line)
			}
		})
	}

	t.Run("the screen of an update", func(t *testing.T) {
		got := approvals.Render(tenant, update, 80)

		assert.Contains(t, strings.Join(strings.Fields(got), ""), path+"(write)")

		for _, line := range strings.Split(got, "\n") {
			assert.LessOrEqual(t, plugins.Cells(line), 80, "a line takes at most the width: %q", line)
		}
	})
}
