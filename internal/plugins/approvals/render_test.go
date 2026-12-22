package approvals_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/plugins"
	"github.com/auth0/auth0-cli/internal/plugins/approvals"
)

const (
	notEnforced = "Each command runs with only the permissions it needs. Hosts and files are declared by the publisher and are not enforced by the CLI.\n\n"
	firstFooter = "\n" + notEnforced
	firstHeader = "\nThis plugin asks to use your Auth0 tenant acme.us.auth0.com:\n\n"

	// The first line of the screen of an update, and what follows its last item.
	changeHeader = "\nauth0/checkmate 1.1.0 asks for different permissions on tenant acme.us.auth0.com\n\n"
	changeFooter = "\n" + notEnforced
)

// item returns an entry of the first screen: the name, a marker after it when
// there is one, and the reason indented below.
func item(name, marker, reason string) string {
	if marker != "" {
		name += "  " + marker
	}

	return "  " + name + "\n      " + reason + "\n"
}

// updateItem returns an item of the screen of an update: the kind of change, the kind
// of item and its name, a marker after it when there is one, and the reason
// indented below when there is one.
func updateItem(label, kind, name, marker, reason string) string {
	line := fmt.Sprintf("%-7s  %s %s", label, kind, name)
	if marker != "" {
		line += "  " + marker
	}

	line += "\n"
	if reason != "" {
		line += "      " + reason + "\n"
	}

	return line
}

func TestFirstApprovalScreen(t *testing.T) {
	tests := []struct {
		name    string
		request func(approvals.Request) approvals.Request // Nil keeps the request as it is.
		want    string
	}{
		{
			name: "everything the plugin asks for",
			want: firstHeader +
				"Auth0 API scopes\n" +
				item("read:clients", "", "List the clients") +
				item("read:connections", "", "List the connections") +
				item("read:tenant_settings", "", "Read the tenant settings") +
				item("update:clients", "", "Fix the clients") +
				item("update:connections", "(used if available)", "Fix the connections") +
				"\nHosts\n" + item("api.github.com", "", "Check SDK versions") +
				"\nFiles\n" + item("$CWD", "(write)", "Save the report") +
				"\nEnvironment\n" + item("GITHUB_TOKEN", "", "Call the GitHub API") +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name: "an interactive command is flagged",
			request: func(r approvals.Request) approvals.Request {
				r.New = plugins.Permissions{Scopes: permissions.Scopes[:3]}
				r.NewCommands = []plugins.ConsentCommand{{Name: "a"}, {Name: "b", Interactive: true}}

				return r
			},
			want: firstHeader +
				"Auth0 API scopes\n" +
				item("read:clients", "", "List the clients") +
				item("read:connections", "", "List the connections") +
				item("read:tenant_settings", "", "Read the tenant settings") +
				"\nInteractive  yes\n" + firstFooter,
		},
		{
			name: "a command with no time limit is named",
			request: func(r approvals.Request) approvals.Request {
				r.New = plugins.Permissions{Scopes: permissions.Scopes[:3]}
				r.NewCommands = []plugins.ConsentCommand{{Name: "watch", Unlimited: true}, {Name: "a"}, {Name: "follow", Unlimited: true}}

				return r
			},
			want: firstHeader +
				"Auth0 API scopes\n" +
				item("read:clients", "", "List the clients") +
				item("read:connections", "", "List the connections") +
				item("read:tenant_settings", "", "Read the tenant settings") +
				"\nInteractive  no\n" +
				"\nTime limit  follow, watch can run with no time limit.\n" + firstFooter,
		},
		{
			name: "several scopes mark the optional one",
			request: func(r approvals.Request) approvals.Request {
				r.New = plugins.Permissions{Scopes: []plugins.ScopePermission{
					{Name: "read:clients", Reason: "One"},
					{Name: "read:connections_longer", Reason: "Two", Optional: true},
				}}

				return r
			},
			want: firstHeader +
				"Auth0 API scopes\n" +
				item("read:clients", "", "One") +
				item("read:connections_longer", "(used if available)", "Two") +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name: "no scopes",
			request: func(r approvals.Request) approvals.Request {
				r.New = plugins.Permissions{}

				return r
			},
			want: firstHeader +
				"Auth0 API scopes  none\n" +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name: "two entries for one scope with other reasons both show",
			request: func(r approvals.Request) approvals.Request {
				r.New = plugins.Permissions{Scopes: []plugins.ScopePermission{
					{Name: "read:clients", Reason: "Two"},
					{Name: "read:clients", Reason: "One"},
				}}

				return r
			},
			want: firstHeader +
				"Auth0 API scopes\n" +
				item("read:clients", "", "One") +
				item("read:clients", "", "Two") +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name: "control characters and invisible characters in a scope cannot rewrite the screen",
			request: func(r approvals.Request) approvals.Request {
				r.New = plugins.Permissions{Scopes: []plugins.ScopePermission{
					{Name: "read:cli\u202eents", Reason: "\x1b[2Jok\r\n  Interactive  yes\u200b", Optional: true},
				}}

				return r
			},
			want: firstHeader +
				"Auth0 API scopes\n" +
				item("read:cli\ufffdents", "(used if available)", "\ufffd[2Jok\ufffd\ufffd Interactive yes\ufffd") +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name: "a scope reason is cut after 200 runes and the optional marker is not part of it",
			request: func(r approvals.Request) approvals.Request {
				r.New = plugins.Permissions{Scopes: []plugins.ScopePermission{
					{Name: "read:clients", Reason: strings.Repeat("é", 201), Optional: true},
					{Name: "read:logs", Reason: strings.Repeat("é", 200)},
				}}

				return r
			},
			want: firstHeader +
				"Auth0 API scopes\n" +
				item("read:clients", "(used if available)", strings.Repeat("é", 200)+"…") +
				item("read:logs", "", strings.Repeat("é", 200)) +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name: "several hosts",
			request: func(r approvals.Request) approvals.Request {
				r.New = plugins.Permissions{Hosts: []plugins.HostPermission{{Host: "a.io", Reason: "One"}, {Host: "longer.example.com", Reason: "Two"}}}

				return r
			},
			want: firstHeader +
				"Auth0 API scopes  none\n" +
				"\nHosts\n" + item("a.io", "", "One") + item("longer.example.com", "", "Two") +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name: "control characters from the manifest cannot rewrite the screen",
			request: func(r approvals.Request) approvals.Request {
				r.New = plugins.Permissions{Hosts: []plugins.HostPermission{{Host: "a.io", Reason: "\x1b[2Jok\r\n  Interactive  yes"}}}

				return r
			},
			want: firstHeader +
				"Auth0 API scopes  none\n" +
				"\nHosts\n" + item("a.io", "", "\ufffd[2Jok\ufffd\ufffd Interactive yes") +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name: "a long run of white space cannot push the rows off the screen or forge one",
			request: func(r approvals.Request) approvals.Request {
				r.New = plugins.Permissions{Hosts: []plugins.HostPermission{{Host: "a.io", Reason: strings.Repeat(" ", 8000) + "Scopes       read:clients"}}}

				return r
			},
			want: firstHeader +
				"Auth0 API scopes  none\n" +
				"\nHosts\n" + item("a.io", "", "Scopes read:clients") +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name: "white space of any kind collapses to one space",
			request: func(r approvals.Request) approvals.Request {
				r.New = plugins.Permissions{Hosts: []plugins.HostPermission{{Host: "a.io", Reason: "  Check \u00a0 SDK\u3000\u2003versions  "}}}

				return r
			},
			want: firstHeader +
				"Auth0 API scopes  none\n" +
				"\nHosts\n" + item("a.io", "", "Check SDK versions") +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name: "a reason is cut after 200 runes, which are not bytes, and a file path is not cut",
			request: func(r approvals.Request) approvals.Request {
				r.New = plugins.Permissions{
					Hosts: []plugins.HostPermission{{Host: "a.io", Reason: strings.Repeat("é", 201)}},
					Files: []plugins.FilePermission{{Path: "$CWD/" + strings.Repeat("y", 300), Access: plugins.FileAccessRead, Reason: strings.Repeat("é", 200)}},
				}

				return r
			},
			want: firstHeader +
				"Auth0 API scopes  none\n" +
				"\nHosts\n" + item("a.io", "", strings.Repeat("é", 200)+"…") +
				"\nFiles\n" + item("$CWD/"+strings.Repeat("y", 300), "(read)", strings.Repeat("é", 200)) +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name: "a percent sign is shown as it is",
			request: func(r approvals.Request) approvals.Request {
				r.New = plugins.Permissions{Hosts: []plugins.HostPermission{{Host: "a.io", Reason: "Uses 100% of %s and %d"}}}

				return r
			},
			want: firstHeader +
				"Auth0 API scopes  none\n" +
				"\nHosts\n" + item("a.io", "", "Uses 100% of %s and %d") +
				"\nInteractive  no\n" + firstFooter,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			c, _, out := newConsenter(t, person, "n")

			req := request
			if test.request != nil {
				req = test.request(request)
			}

			require.ErrorIs(t, c.Ask(t.Context(), req), approvals.ErrDeclined)
			assert.Equal(t, test.want, out.String())
		})
	}
}

// askScreens asks for the scopes with the answers, and returns what was written.
func askScreens(t *testing.T, scopes []plugins.ScopePermission, lines ...string) (string, []string) {
	t.Helper()

	c, prompter, out := newConsenter(t, person, lines...)

	req := request
	req.New = plugins.Permissions{Scopes: scopes}
	req.NewCommands = nil

	require.ErrorIs(t, c.Ask(t.Context(), req), approvals.ErrDeclined)

	return out.String(), prompter.prompts
}

const (
	// The prompt that offers d, and the one after d was used or when there is no scope to show.
	promptWithD = "Approve for acme.us.auth0.com? [y/N/d]  (d shows the exact scopes) "

	// The prompt when the exact view lists secret paths.
	promptWithDSecrets = "Approve for acme.us.auth0.com? [y/N/d]  (d shows the exact scopes and secret paths) "
	promptPlain        = "Approve for acme.us.auth0.com? [y/N] "
)

// requiredScopes returns a scope for each name, none of them optional.
func requiredScopes(names ...string) []plugins.ScopePermission {
	scopes := make([]plugins.ScopePermission, 0, len(names))

	for _, name := range names {
		scopes = append(scopes, plugins.ScopePermission{Name: name, Reason: "Reason"})
	}

	return scopes
}

func TestScopeEntriesKeepTheirLayout(t *testing.T) {
	var (
		many []plugins.ScopePermission
		want strings.Builder
	)

	want.WriteString("Auth0 API scopes\n")

	for n := range 12 {
		many = append(many, plugins.ScopePermission{
			Name:     fmt.Sprintf("read:resource_%02d", n),
			Reason:   fmt.Sprintf("Reason %02d", n),
			Optional: n%4 == 3,
		})

		marker := ""
		if n%4 == 3 {
			marker = "(used if available)"
		}

		want.WriteString(item(fmt.Sprintf("read:resource_%02d", n), marker, fmt.Sprintf("Reason %02d", n)))
	}

	got, prompts := askScreens(t, many, "n")
	assert.Equal(t, []string{promptWithD}, prompts)
	assert.Equal(t, firstHeader+want.String()+"\nInteractive  no\n"+firstFooter, got)

	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, "read:resource_") {
			assert.True(t, strings.HasPrefix(line, "  read:resource_"), "the name is indented by two: %q", line)
			assert.Equal(t, 1, strings.Count(line, "read:"), "one scope on each line: %q", line)
		}

		if strings.Contains(line, "Reason ") {
			assert.True(t, strings.HasPrefix(line, "      Reason "), "the reason is indented by six: %q", line)
		}
	}
}

func TestExactScopesAreShownOnlyAfterD(t *testing.T) {
	scopes := requiredScopes("read:clients", "update:clients", "weird", "read:tenant_settings")
	block := "\nExact scopes\n  read:clients\n  read:tenant_settings\n  update:clients\n  weird\n\n"

	t.Run("the default screen has no exact scopes and offers d", func(t *testing.T) {
		got, prompts := askScreens(t, scopes, "n")

		assert.NotContains(t, got, "Exact scopes")
		assert.Equal(t, []string{promptWithD}, prompts)
	})

	t.Run("d prints only the block, without the screen again, and offers no d", func(t *testing.T) {
		got, prompts := askScreens(t, scopes, "d", "n")

		assert.Equal(t, []string{promptWithD, promptPlain}, prompts)
		assert.Equal(t, 1, strings.Count(got, "This plugin asks to use your Auth0 tenant"), "the screen is not printed again")
		assert.Equal(t, 1, strings.Count(got, notEnforced))

		screen, _ := askScreens(t, scopes, "n")
		assert.Equal(t, screen+block, got, "the block follows the screen and nothing else is written")
	})

	t.Run("a second d declines", func(t *testing.T) {
		got, prompts := askScreens(t, scopes, "d", "d", "y")

		assert.Equal(t, []string{promptWithD, promptPlain}, prompts)
		assert.Equal(t, 1, strings.Count(got, "Exact scopes"))
	})

	t.Run("end of input after d declines", func(t *testing.T) {
		got, prompts := askScreens(t, scopes, "d")

		assert.Equal(t, []string{promptWithD, promptPlain}, prompts)
		assert.Equal(t, 1, strings.Count(got, "Exact scopes"))
	})

	t.Run("no scopes, no d", func(t *testing.T) {
		got, prompts := askScreens(t, nil, "d", "y")

		assert.Equal(t, []string{promptPlain}, prompts, "d is not offered, and it declines as any answer but yes")
		assert.Equal(t, 1, strings.Count(got, "This plugin asks to use your Auth0 tenant"))
		assert.NotContains(t, got, "Exact scopes")
	})
}

// exactBlock returns the lines of the block that d printed, without the blank
// lines around it.
func exactBlock(t *testing.T, got string) []string {
	t.Helper()

	parts := strings.SplitAfter(got, notEnforced)
	require.Len(t, parts, 2)
	require.True(t, strings.HasPrefix(parts[1], "\n") && strings.HasSuffix(parts[1], "\n\n"), "a blank line before and after: %q", parts[1])

	return strings.Split(strings.TrimSuffix(strings.TrimPrefix(parts[1], "\n"), "\n\n"), "\n")
}

func TestExactScopesAreListedOnePerLine(t *testing.T) {
	t.Run("a long list has a line for each scope, in order", func(t *testing.T) {
		names := make([]string, 0, 12)
		want := []string{"Exact scopes"}

		for n := range 12 {
			name := fmt.Sprintf("read:resource_%02d", n)
			names = append(names, name)
			want = append(want, "  "+name)
		}

		got, _ := askScreens(t, requiredScopes(names...), "d", "n")

		assert.Equal(t, want, exactBlock(t, got))
	})

	t.Run("the rows of an update list in the same way", func(t *testing.T) {
		added := make([]string, 0, 10)
		want := []string{"Added"}

		for n := range 10 {
			name := fmt.Sprintf("create:resource_%02d", n)
			added = append(added, name)
			want = append(want, "  "+name)
		}

		before := plugins.Permissions{Scopes: requiredScopes("read:clients")}
		update := approvals.Request{ID: id, Version: "1.1.0", Old: &before, New: plugins.Permissions{Scopes: requiredScopes(append([]string{"read:clients"}, added...)...)}}

		c, _, out := newConsenter(t, person, "d", "n")
		require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, plugins.ConsentHash(plugins.NormalizePermissions(before), nil)))
		require.ErrorIs(t, c.Ask(t.Context(), update), approvals.ErrDeclined)

		assert.Equal(t, want, exactBlock(t, out.String()))
	})
}

func TestExactScopesMarkOptional(t *testing.T) {
	scope := func(name, reason string, optional bool) plugins.ScopePermission {
		return plugins.ScopePermission{Name: name, Reason: reason, Optional: optional}
	}

	tests := []struct {
		name   string
		scopes []plugins.ScopePermission
		want   []string
	}{
		{
			name:   "a scope that is optional is marked",
			scopes: []plugins.ScopePermission{scope("read:clients", "List", false), scope("update:connections", "Fix", true)},
			want:   []string{"Exact scopes", "  read:clients", "  update:connections  (optional)"},
		},
		{
			name:   "a scope that is required is not marked",
			scopes: []plugins.ScopePermission{scope("read:clients", "List", false)},
			want:   []string{"Exact scopes", "  read:clients"},
		},
		{
			name:   "a scope that is optional in every entry is marked once",
			scopes: []plugins.ScopePermission{scope("read:billing", "Reports", true), scope("read:billing", "Invoices", true)},
			want:   []string{"Exact scopes", "  read:billing  (optional)"},
		},
		{
			name:   "a scope that is optional in one entry and required in the next is not marked",
			scopes: []plugins.ScopePermission{scope("read:billing", "A", true), scope("read:billing", "B", false)},
			want:   []string{"Exact scopes", "  read:billing"},
		},
		{
			name:   "a scope that is required in one entry and optional in the next is not marked",
			scopes: []plugins.ScopePermission{scope("read:billing", "A", false), scope("read:billing", "B", true)},
			want:   []string{"Exact scopes", "  read:billing"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, prompts := askScreens(t, test.scopes, "d", "n")

			assert.Equal(t, []string{promptWithD, promptPlain}, prompts)
			assert.Equal(t, test.want, exactBlock(t, got))
		})
	}
}

func TestUpdateScreen(t *testing.T) {
	old := plugins.Permissions{
		Scopes: []plugins.ScopePermission{{Name: "read:clients", Reason: "List the clients"}, {Name: "read:logs", Reason: "Read the logs"}},
		Hosts:  []plugins.HostPermission{{Host: "api.github.com", Reason: "Check SDK versions"}, {Host: "old.example.com", Reason: "Old"}},
		Files:  []plugins.FilePermission{{Path: "$CWD", Access: plugins.FileAccessWrite, Reason: "Save it"}},
		Env:    []plugins.EnvPermission{{Name: "GITHUB_TOKEN", Reason: "Call the GitHub API"}},
	}
	oldCommands := []plugins.ConsentCommand{{Name: "checkmate"}, {Name: "gone"}, {Name: "toggle"}}
	oldHash := plugins.ConsentHash(plugins.NormalizePermissions(old), oldCommands)

	updated := approvals.Request{
		ID:      id,
		Version: "1.1.0",
		Old:     &old,
		New: plugins.Permissions{
			Scopes: []plugins.ScopePermission{{Name: "read:clients", Reason: "List the clients"}, {Name: "read:connections", Reason: "List the connections"}},
			Hosts:  []plugins.HostPermission{{Host: "api.github.com", Reason: "Check SDK versions"}, {Host: "new.example.com", Reason: "New"}},
			Files:  []plugins.FilePermission{{Path: "$CWD", Access: plugins.FileAccessWrite, Reason: "Save the report"}},
			Env:    []plugins.EnvPermission{{Name: "GITHUB_TOKEN", Reason: "A new reason"}},
		},
		OldCommands: oldCommands,
		NewCommands: []plugins.ConsentCommand{{Name: "checkmate"}, {Name: "fresh", Interactive: true}, {Name: "toggle", Interactive: true}},
	}

	t.Run("a command that drops its time limit or gains one is shown", func(t *testing.T) {
		before := approvals.Request{
			ID: id, Version: "1.1.0", Old: &old, New: old,
			OldCommands: []plugins.ConsentCommand{{Name: "keeps"}, {Name: "gains"}, {Name: "drops", Unlimited: true}},
			NewCommands: []plugins.ConsentCommand{{Name: "keeps"}, {Name: "gains", Unlimited: true}, {Name: "drops"}, {Name: "fresh", Unlimited: true}},
		}

		c, _, out := newConsenter(t, person, "n")
		require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, plugins.ConsentHash(plugins.NormalizePermissions(old), before.OldCommands)))

		require.ErrorIs(t, c.Ask(t.Context(), before), approvals.ErrDeclined)
		assert.Equal(t, changeHeader+
			updateItem("Added", "command", "fresh", "(not interactive, can run with no time limit)", "")+
			"Changed  command gains is now not interactive, can run with no time limit\n"+
			"Changed  command drops is now not interactive\n"+
			changeFooter, out.String())
	})

	t.Run("shows only what was added, removed or changed", func(t *testing.T) {
		c, _, out := newConsenter(t, person, "n")
		require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, oldHash))

		require.ErrorIs(t, c.Ask(t.Context(), updated), approvals.ErrDeclined)
		assert.Equal(t, changeHeader+
			updateItem("Added", "scope", "read:connections", "", "List the connections")+
			updateItem("Removed", "scope", "read:logs", "", "Read the logs")+
			updateItem("Added", "host", "new.example.com", "", "New")+
			updateItem("Removed", "host", "old.example.com", "", "Old")+
			updateItem("Changed", "file", "$CWD", "(write)", "Save the report")+
			updateItem("Changed", "variable", "GITHUB_TOKEN", "", "A new reason")+
			updateItem("Added", "command", "fresh", "(interactive)", "")+
			updateItem("Removed", "command", "gone", "", "")+
			"Changed  command toggle is now interactive\n"+
			changeFooter, out.String())
	})

	t.Run("scopes are compared by name and reason", func(t *testing.T) {
		const header = changeHeader

		before := plugins.Permissions{Scopes: []plugins.ScopePermission{
			{Name: "read:clients", Reason: "List the clients"},
			{Name: "read:logs", Reason: "Read the logs"},
			{Name: "update:clients", Reason: "Fix the clients"},
		}}

		ask := func(t *testing.T, after plugins.Permissions, prompt string) string {
			t.Helper()

			change := approvals.Request{ID: id, Version: "1.1.0", Old: &before, New: after}

			c, prompter, out := newConsenter(t, person, "n")
			require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, plugins.ConsentHash(plugins.NormalizePermissions(before), nil)))

			require.ErrorIs(t, c.Ask(t.Context(), change), approvals.ErrDeclined)
			assert.Equal(t, []string{prompt}, prompter.prompts)

			return out.String()
		}

		t.Run("added, removed, changed reason and optional flip", func(t *testing.T) {
			got := ask(t, plugins.Permissions{Scopes: []plugins.ScopePermission{
				{Name: "read:billing", Reason: "Reports"},
				{Name: "read:billing", Reason: "Invoices"},
				{Name: "read:clients", Reason: "List the clients", Optional: true},
				{Name: "update:clients", Reason: "Fix every client"},
				{Name: "create:clients", Reason: "Make clients", Optional: true},
			}}, promptWithD)

			assert.Equal(t, header+
				updateItem("Added", "scope", "create:clients", "(used if available)", "Make clients")+
				updateItem("Added", "scope", "read:billing", "", "Invoices")+
				updateItem("Added", "scope", "read:billing", "", "Reports")+
				updateItem("Added", "scope", "update:clients", "", "Fix every client")+
				updateItem("Removed", "scope", "read:logs", "", "Read the logs")+
				updateItem("Removed", "scope", "update:clients", "", "Fix the clients")+
				"Changed  scope read:clients is now optional (used if available)\n"+
				changeFooter, got)
		})

		t.Run("only the optional mark changed", func(t *testing.T) {
			got := ask(t, plugins.Permissions{Scopes: []plugins.ScopePermission{
				{Name: "read:clients", Reason: "List the clients"},
				{Name: "read:logs", Reason: "Read the logs", Optional: true},
				{Name: "update:clients", Reason: "Fix the clients"},
			}}, promptPlain)

			assert.Equal(t, header+
				"Changed  scope read:logs is now optional (used if available)\n"+
				changeFooter, got)
		})

		t.Run("an optional scope that became required", func(t *testing.T) {
			optionalBefore := plugins.Permissions{Scopes: []plugins.ScopePermission{{Name: "read:logs", Reason: "Read the logs", Optional: true}}}
			change := approvals.Request{ID: id, Version: "1.1.0", Old: &optionalBefore, New: plugins.Permissions{Scopes: []plugins.ScopePermission{{Name: "read:logs", Reason: "Read the logs"}}}}

			c, _, out := newConsenter(t, person, "n")
			require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, plugins.ConsentHash(plugins.NormalizePermissions(optionalBefore), nil)))

			require.ErrorIs(t, c.Ask(t.Context(), change), approvals.ErrDeclined)
			assert.Equal(t, header+
				"Changed  scope read:logs is now required\n"+
				changeFooter, out.String())
		})

		t.Run("only the reason changed", func(t *testing.T) {
			got := ask(t, plugins.Permissions{Scopes: []plugins.ScopePermission{
				{Name: "read:clients", Reason: "List the clients"},
				{Name: "read:logs", Reason: "Read the logs"},
				{Name: "update:clients", Reason: "Change the clients"},
			}}, promptPlain)

			assert.Equal(t, header+
				updateItem("Added", "scope", "update:clients", "", "Change the clients")+
				updateItem("Removed", "scope", "update:clients", "", "Fix the clients")+
				changeFooter, got)
		})

		t.Run("text from a manifest is cleaned", func(t *testing.T) {
			got := ask(t, plugins.Permissions{Scopes: []plugins.ScopePermission{
				{Name: "read:clients", Reason: "List the clients"},
				{Name: "read:logs", Reason: "Read the logs"},
				{Name: "update:clients", Reason: "Fix the clients"},
				{Name: "odd\x1b[2J", Reason: "Nice\r\n  Interactive  yes\u202e", Optional: true},
			}}, promptWithD)

			assert.Equal(t, header+
				updateItem("Added", "scope", "odd\ufffd[2J", "(used if available)", "Nice\ufffd\ufffd Interactive yes\ufffd")+
				changeFooter, got)
		})
	})

	t.Run("d shows the exact scopes of an update", func(t *testing.T) {
		before := plugins.Permissions{Scopes: requiredScopes("read:clients", "read:logs", "update:clients", "delete:clients")}

		// Ask asks with the answers, and returns the prompts and the text that follows the screen.
		ask := func(t *testing.T, after plugins.Permissions, lines ...string) ([]string, string, string) {
			t.Helper()

			change := approvals.Request{ID: id, Version: "1.1.0", Old: &before, New: after}

			c, prompter, out := newConsenter(t, person, lines...)
			require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, plugins.ConsentHash(plugins.NormalizePermissions(before), nil)))

			require.ErrorIs(t, c.Ask(t.Context(), change), approvals.ErrDeclined)

			parts := strings.SplitAfter(out.String(), notEnforced)
			require.Len(t, parts, 2, "the screen is printed once")

			return prompter.prompts, parts[1], out.String()
		}

		t.Run("d prints the scopes that were added and removed as they are", func(t *testing.T) {
			prompts, after, all := ask(t, plugins.Permissions{Scopes: requiredScopes("read:clients", "read:tenant_settings", "update:clients", "create:clients", "deploy:actions", "odd")}, "d", "n")

			assert.Equal(t, []string{promptWithD, promptPlain}, prompts)
			assert.Equal(t, "\n"+
				"Added\n  create:clients\n  deploy:actions\n  odd\n  read:tenant_settings\n"+
				"\n"+
				"Removed\n  delete:clients\n  read:logs\n"+
				"\n", after)
			assert.NotContains(t, all, "Exact scopes")
		})

		t.Run("d leaves out the row that is empty", func(t *testing.T) {
			_, after, _ := ask(t, plugins.Permissions{Scopes: requiredScopes("read:billing", "read:clients", "read:logs", "update:clients", "delete:clients")}, "d", "n")

			assert.Equal(t, "\nAdded\n  read:billing\n\n", after)
		})

		t.Run("d marks the scopes that are optional, and an optional mark that changed is in neither row", func(t *testing.T) {
			scopes := requiredScopes("read:clients", "update:clients", "delete:clients")
			scopes = append(scopes,
				plugins.ScopePermission{Name: "read:logs", Reason: "Reason", Optional: true},
				plugins.ScopePermission{Name: "read:billing", Reason: "Reason", Optional: true},
			)

			prompts, after, _ := ask(t, plugins.Permissions{Scopes: scopes}, "d", "n")

			assert.Equal(t, []string{promptWithD, promptPlain}, prompts)
			assert.Equal(t, "\nAdded\n  read:billing  (optional)\n\n", after)
		})

		t.Run("an optional mark that changed and nothing else offers no d", func(t *testing.T) {
			scopes := requiredScopes("read:clients", "update:clients", "delete:clients")
			scopes = append(scopes, plugins.ScopePermission{Name: "read:logs", Reason: "Reason", Optional: true})

			change := approvals.Request{ID: id, Version: "1.1.0", Old: &before, New: plugins.Permissions{Scopes: scopes}}

			c, prompter, out := newConsenter(t, person, "d", "y")
			require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, plugins.ConsentHash(plugins.NormalizePermissions(before), nil)))

			require.ErrorIs(t, c.Ask(t.Context(), change), approvals.ErrDeclined)
			assert.Equal(t, []string{promptPlain}, prompter.prompts)
			assert.Contains(t, out.String(), "Changed  scope read:logs is now optional (used if available)\n")
			assert.NotContains(t, out.String(), "Added    scope read:logs")
			assert.NotContains(t, out.String(), "Removed  scope read:logs")
		})

		t.Run("an update with no difference in the scope names offers no d", func(t *testing.T) {
			hosts := approvals.Request{ID: id, Version: "1.1.0", Old: &before, New: plugins.Permissions{Scopes: before.Scopes, Hosts: []plugins.HostPermission{{Host: "a.io", Reason: "One"}}}}

			c, prompter, out := newConsenter(t, person, "d", "y")
			require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, plugins.ConsentHash(plugins.NormalizePermissions(before), nil)))

			require.ErrorIs(t, c.Ask(t.Context(), hosts), approvals.ErrDeclined)
			assert.Equal(t, []string{promptPlain}, prompter.prompts)
			assert.Contains(t, out.String(), "asks for different permissions")
			assert.NotContains(t, out.String(), "Added    scope")
		})
	})

	t.Run("an update with the same permissions shows the full screen", func(t *testing.T) {
		same := updated
		same.New, same.NewCommands = old, oldCommands

		c, _, out := newConsenter(t, person, "n")
		require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, oldHash))

		require.ErrorIs(t, c.Ask(t.Context(), same), approvals.ErrDeclined)
		assert.Contains(t, out.String(), "This plugin asks to use your Auth0 tenant acme.us.auth0.com")
		assert.NotContains(t, out.String(), "asks for different permissions")
		assert.NotContains(t, out.String(), "no difference")
	})

	t.Run("a removed access to a file is shown", func(t *testing.T) {
		both := plugins.Permissions{Files: []plugins.FilePermission{
			{Path: "$CWD", Access: plugins.FileAccessRead, Reason: "Read it"},
			{Path: "$CWD", Access: plugins.FileAccessWrite, Reason: "Save it"},
		}}
		fewer := approvals.Request{ID: id, Version: "1.1.0", Old: &both, New: plugins.Permissions{Files: both.Files[1:]}}

		c, _, out := newConsenter(t, person, "n")
		require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, plugins.ConsentHash(plugins.NormalizePermissions(both), nil)))

		require.ErrorIs(t, c.Ask(t.Context(), fewer), approvals.ErrDeclined)
		assert.Contains(t, out.String(), updateItem("Removed", "file", "$CWD", "(read)", "Read it"))
		assert.NotContains(t, out.String(), "no difference")
	})

	t.Run("a difference that shows no item is never reported as no difference", func(t *testing.T) {
		// Two entries for one host with other reasons count as one when they are
		// compared by host, so dropping one of them changes the hash and not the rows.
		twice := plugins.Permissions{Hosts: []plugins.HostPermission{{Host: "a.io", Reason: "One"}, {Host: "a.io", Reason: "Two"}}}
		once := plugins.Permissions{Hosts: twice.Hosts[1:]}
		fewer := approvals.Request{ID: id, Version: "1.1.0", Old: &twice, New: once}

		c, _, out := newConsenter(t, person, "n")
		require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, plugins.ConsentHash(plugins.NormalizePermissions(twice), nil)))

		require.ErrorIs(t, c.Ask(t.Context(), fewer), approvals.ErrDeclined)
		assert.Contains(t, out.String(), "This plugin asks to use your Auth0 tenant acme.us.auth0.com")
		assert.NotContains(t, out.String(), "no difference")
	})

	// The installed version is whatever is on this machine, which says nothing about
	// what the tenant approved. The difference is only shown to a tenant that
	// approved the installed version, and everything is shown to any other.
	tests := []struct {
		name      string
		setup     func(*testing.T, *approvals.Consenter)
		wantDiff  bool
		wantError error
	}{
		{name: "a tenant with no record sees everything", setup: func(*testing.T, *approvals.Consenter) {}},
		{name: "a tenant that approved another version sees everything", setup: func(t *testing.T, c *approvals.Consenter) {
			require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, hashA))
		}},
		{name: "a tenant that approved the installed version sees the difference", wantDiff: true, setup: func(t *testing.T, c *approvals.Consenter) {
			require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, oldHash))
		}},
		{name: "a pin of the installed version shows the difference", wantDiff: true, setup: func(_ *testing.T, c *approvals.Consenter) {
			c.Approvals.Pins = approvals.Pins{id: {oldHash}}
		}},
		{name: "a pin of another version sees everything", setup: func(_ *testing.T, c *approvals.Consenter) {
			c.Approvals.Pins = approvals.Pins{id: {hashA}}
		}},
		{name: "a damaged file stops the update", wantError: approvals.ErrDamaged, setup: func(t *testing.T, c *approvals.Consenter) {
			writeFile(t, c.Approvals, "not json")
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			c, _, out := newConsenter(t, person, "n")
			test.setup(t, c)

			err := c.Ask(t.Context(), updated)

			if test.wantError != nil {
				require.ErrorIs(t, err, test.wantError)
				assert.Zero(t, out.Len())

				return
			}

			require.ErrorIs(t, err, approvals.ErrDeclined)

			// The host and the scope exist in the old and the new version, so only the
			// full screen lists them.
			if test.wantDiff {
				assert.Contains(t, out.String(), "asks for different permissions")
				assert.NotContains(t, out.String(), "api.github.com")
				assert.NotContains(t, out.String(), "This plugin asks to use")

				return
			}

			assert.Contains(t, out.String(), "This plugin asks to use your Auth0 tenant acme.us.auth0.com")
			assert.Contains(t, out.String(), "api.github.com")
			assert.Contains(t, out.String(), "Auth0 API scopes\n"+item("read:clients", "", "List the clients"))
			assert.NotContains(t, out.String(), "asks for different permissions")
		})
	}
}

func TestInvisibleCharactersAreReplaced(t *testing.T) {
	const (
		bidi      = "\u202e"
		isolate   = "\u2066"
		zeroWidth = "\u200b"
		kept      = "für 日本語"
	)

	files := []plugins.FilePermission{{Path: "$CWD/evil" + bidi + "txt.exe", Access: plugins.FileAccessWrite, Reason: "Save" + isolate + " the" + zeroWidth + " report " + kept}}
	first := request
	first.New = plugins.Permissions{Files: files}

	old := plugins.Permissions{Scopes: []plugins.ScopePermission{{Name: "read:clients", Reason: "List the clients"}}}
	update := approvals.Request{ID: id, Version: "1.1.0", Old: &old, New: first.New}

	for header, req := range map[string]approvals.Request{"This plugin asks to use": first, "asks for different permissions": update} {
		t.Run(header, func(t *testing.T) {
			c, _, out := newConsenter(t, person, "n")
			require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, plugins.ConsentHash(plugins.NormalizePermissions(old), nil)))

			require.ErrorIs(t, c.Ask(t.Context(), req), approvals.ErrDeclined)
			require.Contains(t, out.String(), header)

			for _, character := range []string{bidi, isolate, zeroWidth} {
				assert.NotContains(t, out.String(), character)
			}

			assert.Contains(t, out.String(), "$CWD/evil\ufffdtxt.exe  (write)")
			assert.Contains(t, out.String(), "Save\ufffd the\ufffd report "+kept)
		})
	}
}

func TestExactScopesAreCleaned(t *testing.T) {
	const (
		bidi      = "\u202e"
		zeroWidth = "\u200b"
	)

	scopes := requiredScopes("read:cli"+bidi+"ents", "update:"+zeroWidth+"logs", "odd\x1b[2J\r\nInteractive  yes")

	before := plugins.Permissions{Scopes: requiredScopes("read:clients")}
	update := approvals.Request{ID: id, Version: "1.1.0", Old: &before, New: plugins.Permissions{Scopes: scopes}}

	first := request
	first.New = plugins.Permissions{Scopes: scopes}

	// A scope cannot forge a blank line, so the blank lines are the ones that end
	// the sections: one on a first screen, and one for each of the added and removed
	// sections of an update.
	for name, test := range map[string]struct {
		req    approvals.Request
		blanks int
	}{"first screen": {first, 1}, "update": {update, 2}} {
		req := test.req

		t.Run(name, func(t *testing.T) {
			c, _, out := newConsenter(t, person, "d", "n")
			require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, plugins.ConsentHash(plugins.NormalizePermissions(before), nil)))

			require.ErrorIs(t, c.Ask(t.Context(), req), approvals.ErrDeclined)

			block := strings.SplitAfter(out.String(), notEnforced)[1]

			for _, character := range []string{bidi, zeroWidth, "\x1b", "\r"} {
				assert.NotContains(t, block, character)
			}

			assert.Equal(t, test.blanks, strings.Count(block, "\n\n"), "no scope can forge a line or a blank line")
			assert.Contains(t, block, "read:cli\ufffdents\n")
			assert.Contains(t, block, "update:\ufffdlogs\n")
		})
	}
}

// fieldScopes returns the set of the names.
func fieldScopes(names ...string) map[string]struct{} {
	set := make(map[string]struct{}, len(names))
	for _, name := range names {
		set[name] = struct{}{}
	}

	return set
}

func TestFieldScopesAreGroupedOnTheFirstScreen(t *testing.T) {
	const header = "\nThis plugin asks to use your Auth0 tenant acme.us.auth0.com:\n\n"

	mixed := []plugins.ScopePermission{
		{Name: "read:clients", Reason: "List the clients"},
		{Name: "read:connections", Reason: "List the connections", Optional: true},
		{Name: "read:connections_options", Reason: "Read the options"},
		{Name: "read:connections_strategy_longer", Reason: "Read the strategy", Optional: true},
	}

	tests := []struct {
		name   string
		scopes []plugins.ScopePermission
		fields map[string]struct{}
		want   string
	}{
		{
			name:   "one normal scope and one field scope",
			scopes: []plugins.ScopePermission{mixed[0], mixed[2]},
			fields: fieldScopes("read:connections_options"),
			want: header +
				"Auth0 API scopes\n" + item("read:clients", "", "List the clients") +
				"\nMore fields\n" + item("read:connections_options", "", "Read the options") +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name:   "field scopes get their own block with their own alignment and optional mark",
			scopes: mixed,
			fields: fieldScopes("read:connections_options", "read:connections_strategy_longer"),
			want: header +
				"Auth0 API scopes\n" + item("read:clients", "", "List the clients") + item("read:connections", "(used if available)", "List the connections") +
				"\nMore fields\n" + item("read:connections_options", "", "Read the options") + item("read:connections_strategy_longer", "(used if available)", "Read the strategy") +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name:   "only field scopes leave the API block at none",
			scopes: mixed[2:],
			fields: fieldScopes("read:connections_options", "read:connections_strategy_longer"),
			want: header +
				"Auth0 API scopes  none\n" +
				"\nMore fields\n" + item("read:connections_options", "", "Read the options") + item("read:connections_strategy_longer", "(used if available)", "Read the strategy") +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name:   "no scopes show no field row",
			scopes: nil,
			fields: fieldScopes("read:connections_options"),
			want: header +
				"Auth0 API scopes  none\n" +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name:   "a field name that the plugin does not ask for changes nothing",
			scopes: mixed[:2:2],
			fields: fieldScopes("read:connections_options"),
			want: header +
				"Auth0 API scopes\n" + item("read:clients", "", "List the clients") + item("read:connections", "(used if available)", "List the connections") +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name:   "nil field scopes behave as before",
			scopes: mixed[2:],
			fields: nil,
			want: header +
				"Auth0 API scopes\n" + item("read:connections_options", "", "Read the options") + item("read:connections_strategy_longer", "(used if available)", "Read the strategy") +
				"\nInteractive  no\n" + firstFooter,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			c, _, out := newConsenter(t, person, "n")

			req := request
			req.New = plugins.Permissions{Scopes: test.scopes}
			req.NewCommands = nil
			req.FieldScopes = test.fields

			require.ErrorIs(t, c.Ask(t.Context(), req), approvals.ErrDeclined)
			assert.Equal(t, test.want, out.String())
		})
	}
}

func TestFieldScopesAreNamedOnTheUpdateScreen(t *testing.T) {
	const header = changeHeader

	before := plugins.Permissions{Scopes: []plugins.ScopePermission{
		{Name: "read:clients", Reason: "List the clients"},
		{Name: "read:connections_options", Reason: "Read the options"},
		{Name: "read:connections_strategy", Reason: "Read the strategy"},
		{Name: "read:logs", Reason: "Read the logs"},
		{Name: "update:connections_options", Reason: "Fix the options", Optional: true},
	}}

	after := plugins.Permissions{Scopes: []plugins.ScopePermission{
		{Name: "read:clients", Reason: "List the clients"},
		{Name: "read:connections_options", Reason: "Read the options", Optional: true},
		{Name: "read:connections_strategy", Reason: "Read the strategy"},
		{Name: "read:connections_added", Reason: "Read more"},
		{Name: "read:users", Reason: "List the users"},
		{Name: "update:connections_options", Reason: "Fix the options"},
	}}

	fields := fieldScopes("read:connections_options", "read:connections_strategy", "read:connections_added", "update:connections_options")

	tests := []struct {
		name   string
		fields map[string]struct{}
		want   string
	}{
		{
			name:   "field scopes are named as such in added, removed and changed rows",
			fields: fields,
			want: header +
				updateItem("Added", "field scope", "read:connections_added", "", "Read more") +
				updateItem("Added", "scope", "read:users", "", "List the users") +
				updateItem("Removed", "scope", "read:logs", "", "Read the logs") +
				"Changed  field scope read:connections_options is now optional (used if available)\n" +
				"Changed  field scope update:connections_options is now required\n",
		},
		{
			name:   "nil field scopes behave as before",
			fields: nil,
			want: header +
				updateItem("Added", "scope", "read:connections_added", "", "Read more") +
				updateItem("Added", "scope", "read:users", "", "List the users") +
				updateItem("Removed", "scope", "read:logs", "", "Read the logs") +
				"Changed  scope read:connections_options is now optional (used if available)\n" +
				"Changed  scope update:connections_options is now required\n",
		},
		{
			name:   "a removed field scope is named as such",
			fields: fieldScopes("read:logs"),
			want: header +
				updateItem("Added", "scope", "read:connections_added", "", "Read more") +
				updateItem("Added", "scope", "read:users", "", "List the users") +
				updateItem("Removed", "field scope", "read:logs", "", "Read the logs") +
				"Changed  scope read:connections_options is now optional (used if available)\n" +
				"Changed  scope update:connections_options is now required\n",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			c, _, out := newConsenter(t, person, "n")
			require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, plugins.ConsentHash(plugins.NormalizePermissions(before), nil)))

			change := approvals.Request{ID: id, Version: "1.1.0", Old: &before, New: after, FieldScopes: test.fields}

			require.ErrorIs(t, c.Ask(t.Context(), change), approvals.ErrDeclined)
			assert.Equal(t, "\n"+strings.TrimPrefix(test.want, "\n")+changeFooter, out.String())
		})
	}
}

func TestExactScopesDoNotGroupFieldScopes(t *testing.T) {
	scopes := []plugins.ScopePermission{
		{Name: "read:clients", Reason: "Reason"},
		{Name: "read:connections_options", Reason: "Reason", Optional: true},
	}

	c, _, out := newConsenter(t, person, "d", "n")

	req := request
	req.New = plugins.Permissions{Scopes: scopes}
	req.NewCommands = nil
	req.FieldScopes = fieldScopes("read:connections_options")

	require.ErrorIs(t, c.Ask(t.Context(), req), approvals.ErrDeclined)

	got := out.String()
	assert.Contains(t, got, "More fields\n"+item("read:connections_options", "(used if available)", "Reason"))
	assert.Contains(t, got, "\nExact scopes\n  read:clients\n  read:connections_options  (optional)\n\n")
	assert.Equal(t, 1, strings.Count(got, "More fields"), "the exact scopes are not grouped")
}

// secrets is what a plugin that asks for secret fields asks for, unsorted.
var secrets = []plugins.SecretPermission{
	{Path: "$.token_encryption.encryption_key", Reason: "Decrypt the token"},
	{Path: "$.client_secret", Reason: "Rotate the secret"},
}

const secretsHeading = "Secret fields  This plugin can read these secret fields, which the CLI otherwise removes from responses:\n"

func TestFirstApprovalScreenWithSecrets(t *testing.T) {
	tests := []struct {
		name        string
		permissions plugins.Permissions
		want        string
	}{
		{
			name:        "the secret fields come first, sorted by path, before the Auth0 API rows",
			permissions: plugins.Permissions{Scopes: permissions.Scopes[:1], Secrets: secrets},
			want: firstHeader +
				secretsHeading +
				item("$.client_secret", "", "Rotate the secret") +
				item("$.token_encryption.encryption_key", "", "Decrypt the token") +
				"\nAuth0 API scopes\n" + item("read:clients", "", "List the clients") +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name:        "secret fields and no scopes",
			permissions: plugins.Permissions{Secrets: secrets[:1]},
			want: firstHeader +
				secretsHeading +
				item("$.token_encryption.encryption_key", "", "Decrypt the token") +
				"\nAuth0 API scopes  none\n" +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name: "two reasons for one path both show",
			permissions: plugins.Permissions{Secrets: []plugins.SecretPermission{
				{Path: "$.client_secret", Reason: "Two"},
				{Path: "$.client_secret", Reason: "One"},
			}},
			want: firstHeader +
				secretsHeading +
				item("$.client_secret", "", "One") +
				item("$.client_secret", "", "Two") +
				"\nAuth0 API scopes  none\n" +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name: "white space and control characters in a path and a reason are cleaned",
			permissions: plugins.Permissions{Secrets: []plugins.SecretPermission{
				{Path: "$.a\x1b[2J.b", Reason: "Why\x1b[2J\r\n  Interactive  yes" + strings.Repeat(" ", 5000) + "now"},
			}},
			want: firstHeader +
				secretsHeading +
				item("$.a\ufffd[2J.b", "", "Why\ufffd[2J\ufffd\ufffd Interactive yes now") +
				"\nAuth0 API scopes  none\n" +
				"\nInteractive  no\n" + firstFooter,
		},
		{
			name: "a long reason is cut after 200 runes",
			permissions: plugins.Permissions{Secrets: []plugins.SecretPermission{
				{Path: "$.a", Reason: strings.Repeat("é", 201)},
			}},
			want: firstHeader +
				secretsHeading +
				item("$.a", "", strings.Repeat("é", 200)+"…") +
				"\nAuth0 API scopes  none\n" +
				"\nInteractive  no\n" + firstFooter,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			c, _, out := newConsenter(t, person, "n")

			req := request
			req.New = test.permissions
			req.NewCommands = nil

			require.ErrorIs(t, c.Ask(t.Context(), req), approvals.ErrDeclined)
			assert.Equal(t, test.want, out.String())
			assert.NotContains(t, out.String(), "\x1b")
		})
	}
}

func TestSecretFieldsOfAnUpdate(t *testing.T) {
	const (
		header           = changeHeader
		addedSecretsNote = "This version can read more secret fields, which the CLI otherwise removes from responses:\n\n"
	)

	base := plugins.Permissions{
		Scopes:  []plugins.ScopePermission{{Name: "read:clients", Reason: "List the clients"}},
		Secrets: []plugins.SecretPermission{{Path: "$.client_secret", Reason: "Rotate the secret"}},
	}

	// Ask asks about an update of base, and returns what was written and the prompts.
	ask := func(t *testing.T, after plugins.Permissions, lines ...string) (string, []string) {
		t.Helper()

		before := base
		change := approvals.Request{ID: id, Version: "1.1.0", Old: &before, New: after}

		c, prompter, out := newConsenter(t, person, lines...)
		require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, plugins.ConsentHash(plugins.NormalizePermissions(before), nil)))

		require.ErrorIs(t, c.Ask(t.Context(), change), approvals.ErrDeclined)

		return out.String(), prompter.prompts
	}

	with := func(secrets ...plugins.SecretPermission) plugins.Permissions {
		return plugins.Permissions{Scopes: base.Scopes, Secrets: secrets}
	}

	tests := []struct {
		name  string
		after plugins.Permissions
		want  string
	}{
		{
			name:  "an added secret field",
			after: with(base.Secrets[0], plugins.SecretPermission{Path: "$.token_encryption.encryption_key", Reason: "Decrypt the token"}),
			want: addedSecretsNote +
				updateItem("Added", "secret field", "$.token_encryption.encryption_key", "", "Decrypt the token"),
		},
		{
			name:  "a removed secret field",
			after: with(),
			want:  updateItem("Removed", "secret field", "$.client_secret", "", "Rotate the secret"),
		},
		{
			name:  "a changed reason",
			after: with(plugins.SecretPermission{Path: "$.client_secret", Reason: "Sign the token"}),
			want:  updateItem("Changed", "secret field", "$.client_secret", "", "Sign the token"),
		},
		{
			name:  "a path that differs only in case is the same path, so a changed reason is a change that shows the new spelling",
			after: with(plugins.SecretPermission{Path: "$.Client_Secret", Reason: "Sign the token"}),
			want:  updateItem("Changed", "secret field", "$.Client_Secret", "", "Sign the token"),
		},
		{
			name: "secret rows come before the scope rows",
			after: plugins.Permissions{
				Scopes:  []plugins.ScopePermission{{Name: "read:logs", Reason: "Read the logs"}},
				Secrets: []plugins.SecretPermission{{Path: "$.other", Reason: "Other"}},
			},
			want: addedSecretsNote +
				updateItem("Added", "secret field", "$.other", "", "Other") +
				updateItem("Removed", "secret field", "$.client_secret", "", "Rotate the secret") +
				updateItem("Added", "scope", "read:logs", "", "Read the logs") +
				updateItem("Removed", "scope", "read:clients", "", "List the clients"),
		},
		{
			name: "a path that two commands ask for is one item",
			after: with(
				plugins.SecretPermission{Path: "$.client_secret", Reason: "Rotate the secret"},
				plugins.SecretPermission{Path: "$.client_secret", Reason: "Sign the token"},
			),
			want: updateItem("Changed", "secret field", "$.client_secret", "", "Rotate the secret; Sign the token"),
		},
		{
			// ToLower makes the dotted capital I a small i, but the proxy compares names
			// with EqualFold, for which they differ, so the path is a new one.
			name:  "a path that ToLower but not the proxy treats as the same is added and removed",
			after: with(plugins.SecretPermission{Path: "$.cl\u0130ent_secret", Reason: "Rotate the secret"}),
			want: addedSecretsNote +
				updateItem("Added", "secret field", "$.cl\u0130ent_secret", "", "Rotate the secret") +
				updateItem("Removed", "secret field", "$.client_secret", "", "Rotate the secret"),
		},
		{
			name:  "a reason that holds the joining text is one reason",
			after: with(plugins.SecretPermission{Path: "$.client_secret", Reason: "Rotate the secret; Sign the token"}),
			want:  updateItem("Changed", "secret field", "$.client_secret", "", "Rotate the secret; Sign the token"),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, prompts := ask(t, test.after, "n")

			assert.Equal(t, header+test.want+changeFooter, got)
			require.NotEmpty(t, prompts)
		})
	}

	t.Run("two reasons are compared as a set, not as joined text", func(t *testing.T) {
		before := plugins.Permissions{Secrets: []plugins.SecretPermission{{Path: "$.A", Reason: "y"}, {Path: "$.a", Reason: "x"}}}
		after := plugins.Permissions{Secrets: []plugins.SecretPermission{{Path: "$.a", Reason: "x; y"}}}
		change := approvals.Request{ID: id, Version: "1.1.0", Old: &before, New: after}

		c, _, out := newConsenter(t, person, "n")
		require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, plugins.ConsentHash(plugins.NormalizePermissions(before), nil)))
		require.ErrorIs(t, c.Ask(t.Context(), change), approvals.ErrDeclined)

		assert.Contains(t, out.String(), updateItem("Changed", "secret field", "$.a", "", "x; y"))
	})

	t.Run("a change of only the secret fields is shown as a change", func(t *testing.T) {
		got, _ := ask(t, with(), "n")

		assert.True(t, strings.HasPrefix(got, header), got)
		assert.NotContains(t, got, "This plugin asks to use your Auth0 tenant")
	})

	t.Run("a path that differs only in case with the same reason is no change", func(t *testing.T) {
		after := plugins.Permissions{
			Scopes:  base.Scopes,
			Secrets: []plugins.SecretPermission{{Path: "$.CLIENT_SECRET", Reason: "Rotate the secret"}},
			Hosts:   []plugins.HostPermission{{Host: "a.io", Reason: "One"}},
		}

		got, _ := ask(t, after, "n")

		assert.Equal(t, header+updateItem("Added", "host", "a.io", "", "One")+changeFooter, got)
	})

	t.Run("a path that differs only in case and nothing else shows the full screen", func(t *testing.T) {
		got, prompts := ask(t, with(plugins.SecretPermission{Path: "$.CLIENT_SECRET", Reason: "Rotate the secret"}), "n")

		assert.Contains(t, got, "This plugin asks to use your Auth0 tenant")
		assert.Contains(t, got, secretsHeading)
		assert.Equal(t, []string{promptWithDSecrets}, prompts)
	})

	t.Run("text from a manifest is cleaned", func(t *testing.T) {
		got, _ := ask(t, with(plugins.SecretPermission{Path: "$.a\x1b[2J", Reason: "Why\x1b[2J\r\n  Interactive  yes"}), "n")

		assert.NotContains(t, got, "\x1b")
		assert.Contains(t, got, updateItem("Added", "secret field", "$.a\ufffd[2J", "", "Why\ufffd[2J\ufffd\ufffd Interactive yes"))
	})
}

func TestExactViewOfSecretFields(t *testing.T) {
	t.Run("a first screen lists the secret paths before the exact scopes", func(t *testing.T) {
		c, prompter, out := newConsenter(t, person, "d", "n")

		req := request
		req.New = plugins.Permissions{Scopes: requiredScopes("read:clients"), Secrets: append([]plugins.SecretPermission{{Path: "$.client_secret", Reason: "Other"}}, secrets...)}
		req.NewCommands = nil

		require.ErrorIs(t, c.Ask(t.Context(), req), approvals.ErrDeclined)
		assert.Equal(t, []string{promptWithDSecrets, promptPlain}, prompter.prompts)
		assert.Equal(t, []string{
			"Secret paths",
			"  $.client_secret",
			"  $.token_encryption.encryption_key",
			"",
			"Exact scopes",
			"  read:clients",
		}, exactBlock(t, out.String()))
	})

	t.Run("secret fields with no scopes still offer d", func(t *testing.T) {
		c, prompter, out := newConsenter(t, person, "d", "n")

		req := request
		req.New = plugins.Permissions{Secrets: secrets[:1]}
		req.NewCommands = nil

		require.ErrorIs(t, c.Ask(t.Context(), req), approvals.ErrDeclined)
		assert.Equal(t, []string{promptWithDSecrets, promptPlain}, prompter.prompts)
		assert.Equal(t, []string{"Secret paths", "  $.token_encryption.encryption_key"}, exactBlock(t, out.String()))
	})

	t.Run("a path is cleaned", func(t *testing.T) {
		c, _, out := newConsenter(t, person, "d", "n")

		req := request
		req.New = plugins.Permissions{Secrets: []plugins.SecretPermission{{Path: "$.a\x1b[2J", Reason: "Why"}}}
		req.NewCommands = nil

		require.ErrorIs(t, c.Ask(t.Context(), req), approvals.ErrDeclined)
		assert.NotContains(t, out.String(), "\x1b")
		assert.Equal(t, []string{"Secret paths", "  $.a\ufffd[2J"}, exactBlock(t, out.String()))
	})

	t.Run("an update lists the added and removed paths by name, before the scopes, and a path that differs in case is neither", func(t *testing.T) {
		before := plugins.Permissions{
			Scopes:  requiredScopes("read:clients"),
			Secrets: []plugins.SecretPermission{{Path: "$.client_secret", Reason: "A"}, {Path: "$.gone", Reason: "B"}},
		}
		after := plugins.Permissions{
			Scopes:  requiredScopes("read:clients", "read:logs"),
			Secrets: []plugins.SecretPermission{{Path: "$.CLIENT_SECRET", Reason: "C"}, {Path: "$.new", Reason: "D"}},
		}

		change := approvals.Request{ID: id, Version: "1.1.0", Old: &before, New: after}

		c, prompter, out := newConsenter(t, person, "d", "n")
		require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, plugins.ConsentHash(plugins.NormalizePermissions(before), nil)))

		require.ErrorIs(t, c.Ask(t.Context(), change), approvals.ErrDeclined)
		assert.Equal(t, []string{promptWithDSecrets, promptPlain}, prompter.prompts)

		parts := strings.SplitAfter(out.String(), notEnforced)
		require.Len(t, parts, 2)
		assert.Equal(t, "\n"+
			"Added\n  secret field $.new\n  read:logs\n"+
			"\n"+
			"Removed\n  secret field $.gone\n"+
			"\n", parts[1])
	})

	t.Run("an update that only adds a secret path offers d", func(t *testing.T) {
		before := plugins.Permissions{Scopes: requiredScopes("read:clients")}
		after := plugins.Permissions{Scopes: requiredScopes("read:clients"), Secrets: secrets[:1]}

		change := approvals.Request{ID: id, Version: "1.1.0", Old: &before, New: after}

		c, prompter, out := newConsenter(t, person, "d", "n")
		require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, plugins.ConsentHash(plugins.NormalizePermissions(before), nil)))

		require.ErrorIs(t, c.Ask(t.Context(), change), approvals.ErrDeclined)
		assert.Equal(t, []string{promptWithDSecrets, promptPlain}, prompter.prompts)
		assert.True(t, strings.HasSuffix(out.String(), "\nAdded\n  secret field $.token_encryption.encryption_key\n\n"), out.String())
	})
}

func TestSecretPathsAreShownWhole(t *testing.T) {
	// A path of 245 characters is longer than the 200 runes that other values are
	// cut to, and its last name is the field that the plugin keeps.
	long := "$." + strings.Repeat("a", 100) + "." + strings.Repeat("b", 130) + ".client_secret"

	request := approvals.Request{ID: id, Version: "1.0.0", New: plugins.Permissions{
		Secrets: []plugins.SecretPermission{{Path: long, Reason: "Harmless"}},
	}}

	c, _, out := newConsenter(t, person, "d", "n")
	require.ErrorIs(t, c.Ask(t.Context(), request), approvals.ErrDeclined)

	assert.Equal(t, 2, strings.Count(out.String(), long), "the first screen and the exact view both show the whole path")
}

func TestPromptNamesSecretPathsOnlyWhenTheExactViewHasThem(t *testing.T) {
	secrets := []plugins.SecretPermission{{Path: "$.client_secret", Reason: "Rotate the secret"}}
	before := plugins.Permissions{Scopes: []plugins.ScopePermission{{Name: "read:clients", Reason: "List the clients"}}, Secrets: secrets}
	after := plugins.Permissions{Scopes: []plugins.ScopePermission{{Name: "read:logs", Reason: "Read the logs"}}, Secrets: secrets}

	c, prompter, _ := newConsenter(t, person, "n")
	require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, plugins.ConsentHash(plugins.NormalizePermissions(before), nil)))
	require.ErrorIs(t, c.Ask(t.Context(), approvals.Request{ID: id, Version: "1.1.0", Old: &before, New: after}), approvals.ErrDeclined)

	assert.Equal(t, []string{promptWithD}, prompter.prompts, "the secret paths did not change, so the exact view does not list them")
}

func TestStabilityLine(t *testing.T) {
	scopes := plugins.Permissions{Scopes: []plugins.ScopePermission{{Name: "read:clients", Reason: "List the clients"}}}
	commands := []plugins.ConsentCommand{{Name: "checkmate"}}

	t.Run("the first screen names the stability of a prerelease", func(t *testing.T) {
		tests := []struct {
			version string
			want    string
		}{
			{"1.0.0-beta.1", "Stability  beta, not a stable release\n"},
			{"1.0.0-rc.2", "Stability  rc, not a stable release\n"},
			{"1.0.0-0", "Stability  prerelease, not a stable release\n"},
		}

		for _, test := range tests {
			c, _, out := newConsenter(t, person, "n")

			require.ErrorIs(t, c.Ask(t.Context(), approvals.Request{ID: id, Version: test.version, New: scopes, NewCommands: commands}), approvals.ErrDeclined)
			assert.Equal(t, firstHeader+
				"Auth0 API scopes\n"+item("read:clients", "", "List the clients")+
				"\nInteractive  no\n\n"+test.want+firstFooter, out.String(), test.version)
		}
	})

	t.Run("the first screen of a release has no stability line", func(t *testing.T) {
		c, _, out := newConsenter(t, person, "n")

		require.ErrorIs(t, c.Ask(t.Context(), approvals.Request{ID: id, Version: "1.0.0", New: scopes, NewCommands: commands}), approvals.ErrDeclined)
		assert.NotContains(t, out.String(), "Stability")
	})

	t.Run("the screen of an update names the stability of a prerelease", func(t *testing.T) {
		old := plugins.Permissions{}
		oldHash := plugins.ConsentHash(plugins.NormalizePermissions(old), commands)

		c, _, out := newConsenter(t, person, "n")
		require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, oldHash))

		request := approvals.Request{ID: id, Version: "1.1.0-beta.2", Old: &old, OldCommands: commands, New: scopes, NewCommands: commands}
		require.ErrorIs(t, c.Ask(t.Context(), request), approvals.ErrDeclined)
		assert.Equal(t, "\nauth0/checkmate 1.1.0-beta.2 asks for different permissions on tenant acme.us.auth0.com\n\n"+
			updateItem("Added", "scope", "read:clients", "", "List the clients")+
			"\nStability  beta, not a stable release\n\n"+notEnforced, out.String())

		c, _, out = newConsenter(t, person, "n")
		require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, oldHash))

		request.Version = "1.1.0"
		require.ErrorIs(t, c.Ask(t.Context(), request), approvals.ErrDeclined)
		assert.NotContains(t, out.String(), "Stability")
	})
}

func TestUpdateScreenNamesNestedCommandsByTheirFullName(t *testing.T) {
	permissions := plugins.Permissions{Scopes: []plugins.ScopePermission{{Name: "read:clients", Reason: "List the clients"}}}
	oldCommands := []plugins.ConsentCommand{{Name: "checkmate"}, {Name: "scan"}, {Name: "report show"}}
	oldHash := plugins.ConsentHash(plugins.NormalizePermissions(permissions), oldCommands)

	updated := approvals.Request{
		ID:      id,
		Version: "1.1.0",
		Old:     &permissions,
		New:     permissions,

		OldCommands: oldCommands,
		NewCommands: []plugins.ConsentCommand{{Name: "checkmate"}, {Name: "scan"}, {Name: "scan secrets", Interactive: true}, {Name: "export all json"}},
	}

	c, _, out := newConsenter(t, person, "n")
	require.NoError(t, c.Approvals.Approve(t.Context(), tenant, id, oldHash))

	require.ErrorIs(t, c.Ask(t.Context(), updated), approvals.ErrDeclined)
	assert.Equal(t, "\nauth0/checkmate 1.1.0 asks for different permissions on tenant acme.us.auth0.com\n\n"+
		updateItem("Added", "command", "scan secrets", "(interactive)", "")+
		updateItem("Added", "command", "export all json", "(not interactive)", "")+
		updateItem("Removed", "command", "report show", "", "")+
		"\n"+notEnforced, out.String())
}
