package proxy

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// lines joins the lines of a summary.
func lines(l ...string) string {
	return strings.Join(l, "\n")
}

func TestDenialLog_summary(t *testing.T) {
	tests := []struct {
		name string
		do   func(l *denialLog)
		want string
	}{
		{name: "nothing was denied", do: func(*denialLog) {}},
		{
			name: "one call",
			do:   func(l *denialLog) { l.deny("read:users", "GET", "/api/v2/users") },
			want: lines("Plugin checkmate: 1 API call was denied:", "  read:users for GET /api/v2/users", "Review permissions.scopes in plugin.json."),
		},
		{
			name: "the same call twice",
			do: func(l *denialLog) {
				l.deny("read:users", "GET", "/api/v2/users")
				l.deny("read:users", "GET", "/api/v2/users")
			},
			want: lines("Plugin checkmate: 2 API calls were denied:", "  read:users for GET /api/v2/users", "Review permissions.scopes in plugin.json."),
		},
		{
			name: "a call that is denied for another reason than a scope",
			do:   func(l *denialLog) { l.deny("", "GET", "/oauth/token") },
			want: lines("Plugin checkmate: 1 API call was denied:", "  GET /oauth/token", "Review permissions.scopes in plugin.json."),
		},
		{
			name: "some different calls",
			do: func(l *denialLog) {
				l.deny("read:users", "GET", "/api/v2/users")
				l.deny("", "DELETE", "/api/v2/clients/a")
				l.deny("read:users", "GET", "/api/v2/users")
			},
			want: lines("Plugin checkmate: 3 API calls were denied:", "  read:users for GET /api/v2/users", "  DELETE /api/v2/clients/a", "Review permissions.scopes in plugin.json."),
		},
		{
			name: "only Auth0 refused",
			do: func(l *denialLog) {
				l.refuse("GET", "/api/v2/users", 403, "insufficient_scope", "Insufficient scope, expected any of: read:users")
			},
			want: "Plugin checkmate: Auth0 refused 1 call because your session lacks a scope. Review permissions.scopes in plugin.json.",
		},
		{
			name: "both",
			do: func(l *denialLog) {
				l.deny("read:users", "GET", "/api/v2/users")
				l.refuse("GET", "/api/v2/users", 403, "insufficient_scope", "")
				l.refuse("GET", "/api/v2/clients", 403, "insufficient_scope", "")
			},
			want: lines("Plugin checkmate: 1 API call was denied:", "  read:users for GET /api/v2/users", "Auth0 also refused 2 calls because your session lacks a scope.", "Review permissions.scopes in plugin.json."),
		},
		{
			name: "calls without a scope first do not push the missing scope out",
			do: func(l *denialLog) {
				l.deny("", "DELETE", "/api/v2/clients/a")
				l.deny("", "GET", "/oauth/token")
				l.deny("", "GET", "/userinfo")

				for range 5 {
					l.deny("read:users", "GET", "/api/v2/users")
				}
			},
			want: lines("Plugin checkmate: 8 API calls were denied:", "  read:users for GET /api/v2/users", "  DELETE /api/v2/clients/a", "  GET /oauth/token", "  1 other", "Review permissions.scopes in plugin.json."),
		},
		{
			name: "every missing scope is named before the calls without one",
			do: func(l *denialLog) {
				l.deny("", "GET", "/oauth/token")
				l.deny("read:users", "GET", "/api/v2/users")
				l.deny("read:users", "GET", "/api/v2/users/a")
				l.deny("read:clients", "GET", "/api/v2/clients")
				l.deny("read:roles", "GET", "/api/v2/roles")
				l.deny("read:logs", "GET", "/api/v2/logs")
			},
			want: lines("Plugin checkmate: 6 API calls were denied:", "  read:users for GET /api/v2/users", "  read:clients for GET /api/v2/clients", "  read:roles for GET /api/v2/roles", "  3 other", "Review permissions.scopes in plugin.json."),
		},
		{
			name: "many different calls",
			do: func(l *denialLog) {
				for n := range 30 {
					l.deny("read:users", "GET", fmt.Sprintf("/api/v2/users/%d", n))
				}
			},
			want: lines("Plugin checkmate: 30 API calls were denied:", "  read:users for GET /api/v2/users/0", "  29 other", "Review permissions.scopes in plugin.json."),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var log denialLog
			test.do(&log)

			assert.Equal(t, test.want, log.summary("checkmate"))
		})
	}
}

func TestDenialLog_summaryAtWrapsLongLines(t *testing.T) {
	const message = "Hooks are not allowed for this tenant, please use Actions instead."

	long := "/api/v2/" + strings.Repeat("a", 60)

	tests := []struct {
		name  string
		do    func(l *denialLog)
		width int
		want  string
	}{
		{
			name:  "no width means no wrapping",
			width: 0,
			do: func(l *denialLog) {
				l.refuse("GET", "/api/v2/hooks", 403, "hooks_not_allowed", message)
			},
			want: lines("Plugin checkmate: 1 API call was refused by Auth0, not a scope problem:",
				`  GET /api/v2/hooks: 403 hooks_not_allowed, "`+message+`"`),
		},
		{
			name:  "a call keeps its indent when it wraps",
			width: 80,
			do: func(l *denialLog) {
				l.refuse("GET", "/api/v2/hooks", 403, "hooks_not_allowed", message)
			},
			want: lines("Plugin checkmate: 1 API call was refused by Auth0, not a scope problem:",
				`  GET /api/v2/hooks: 403 hooks_not_allowed, "Hooks are not allowed for this`,
				`  tenant, please use Actions instead."`),
		},
		{
			name:  "the first line and the hint wrap without an indent",
			width: 40,
			do:    func(l *denialLog) { l.deny("read:users", "GET", "/api/v2/users") },
			want: lines("Plugin checkmate: 1 API call was denied:",
				"  read:users for GET /api/v2/users",
				"Review permissions.scopes in",
				"plugin.json."),
		},
		{
			name:  "a path that is longer than the line is not cut",
			width: 40,
			do:    func(l *denialLog) { l.deny("", "GET", long) },
			want: lines("Plugin checkmate: 1 API call was denied:",
				"  GET",
				"  "+long,
				"Review permissions.scopes in",
				"plugin.json."),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var log denialLog
			test.do(&log)

			assert.Equal(t, test.want, log.summaryAt("checkmate", test.width))
		})
	}
}

// longPath returns a path of the given number of bytes that a rule can hold.
func longPath(n int) string {
	return "/api/v2/" + strings.Repeat("a", n-len("/api/v2/"))
}

func TestDenialLog_summaryWithADevPolicy(t *testing.T) {
	const file = "/work/dev-policy.json"

	const denied = "Plugin checkmate: 1 API call was denied:"

	const review = "Review permissions.scopes in plugin.json."

	tests := []struct {
		name string
		do   func(l *denialLog)
		want string
	}{
		{
			name: "a call that no rule matches",
			do:   func(l *denialLog) { l.denyUnmatched("POST", "/api/v2/x/12") },
			want: lines(denied, "  POST /api/v2/x/12", review,
				`Add to /work/dev-policy.json: { "method": "POST", "path": "/api/v2/x/12", "anyOf": ["<scope>"] } (use {id} where the path has an id)`),
		},
		{
			name: "a path with characters a rule cannot hold",
			do:   func(l *denialLog) { l.denyUnmatched("GET", "/api/v2/users/a b?x=1") },
			want: lines(denied, "  GET /api/v2/users/a b?x=1", review,
				"Add a rule to /work/dev-policy.json for GET /api/v2/users/a b?x=1. Use {id} for the parts that change."),
		},
		{
			name: "a path of 256 bytes is suggested whole",
			do:   func(l *denialLog) { l.denyUnmatched("GET", longPath(256)) },
			want: lines(denied, "  GET "+safeText(longPath(256)), review,
				`Add to /work/dev-policy.json: { "method": "GET", "path": "`+longPath(256)+`", "anyOf": ["<scope>"] } (use {id} where the path has an id)`),
		},
		{
			name: "a path of more than 256 bytes gets no rule",
			do:   func(l *denialLog) { l.denyUnmatched("GET", longPath(257)) },
			want: lines(denied, "  GET "+safeText(longPath(257)), review,
				"Add a rule to /work/dev-policy.json for GET "+safeText(longPath(257))+". Use {id} for the parts that change."),
		},
		{
			name: "a scope that is not declared",
			do:   func(l *denialLog) { l.deny("read:users", "GET", "/api/v2/users") },
			want: lines(denied, "  read:users for GET /api/v2/users", review, `Declare "read:users" under permissions.scopes in plugin.json.`),
		},
		{
			name: "a denial for another reason has no hint",
			do:   func(l *denialLog) { l.deny("", "GET", "/oauth/token") },
			want: lines(denied, "  GET /oauth/token", review),
		},
		{
			name: "both kinds",
			do: func(l *denialLog) {
				l.denyUnmatched("GET", "/api/v2/roles")
				l.deny("read:users", "GET", "/api/v2/users")
			},
			want: lines("Plugin checkmate: 2 API calls were denied:", "  read:users for GET /api/v2/users", "  GET /api/v2/roles", review,
				`Declare "read:users" under permissions.scopes in plugin.json.`,
				`Add to /work/dev-policy.json: { "method": "GET", "path": "/api/v2/roles", "anyOf": ["<scope>"] } (use {id} where the path has an id)`),
		},
		{
			name: "only Auth0 refused",
			do:   func(l *denialLog) { l.refuse("GET", "/api/v2/users", 403, "insufficient_scope", "") },
			want: "Plugin checkmate: Auth0 refused 1 call because your session lacks a scope. Review permissions.scopes in plugin.json.",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			log := denialLog{devPolicyFile: file}
			test.do(&log)

			assert.Equal(t, test.want, log.summary("checkmate"))
		})
	}
}

// Without a dev policy the summary is what it was before the hints existed,
// whether a call was unmatched or not.
func TestDenialLog_summaryWithoutADevPolicyIsUnchanged(t *testing.T) {
	var plain, unmatched denialLog

	plain.deny("", "POST", "/api/v2/x/12")
	plain.deny("read:users", "GET", "/api/v2/users")
	unmatched.denyUnmatched("POST", "/api/v2/x/12")
	unmatched.deny("read:users", "GET", "/api/v2/users")

	want := lines("Plugin checkmate: 2 API calls were denied:", "  read:users for GET /api/v2/users", "  POST /api/v2/x/12", "Review permissions.scopes in plugin.json.")

	assert.Equal(t, want, plain.summary("checkmate"))
	assert.Equal(t, want, unmatched.summary("checkmate"))
}

func TestDenialLog_keepsAtMostTwentyDifferentCalls(t *testing.T) {
	var log denialLog

	for n := range 100 {
		log.deny("", "GET", fmt.Sprintf("/api/v2/%d", n))
	}

	assert.Len(t, log.kept, 20)
	assert.Equal(t, 100, log.total)
	assert.Contains(t, log.summary("checkmate"), "100 API calls were denied")
}

func TestDenialLog_keepsAMissingScopeWhenMemoryIsFull(t *testing.T) {
	var log denialLog

	for n := range 50 {
		log.deny("", "GET", fmt.Sprintf("/api/v2/%d", n))
	}

	log.deny("read:users", "GET", "/api/v2/users")
	log.deny("read:users", "GET", "/api/v2/users/a")

	assert.Len(t, log.kept, 20)
	assert.Contains(t, log.summary("checkmate"), "denied:\n  read:users for GET /api/v2/users\n  ")

	// A second scope is kept too, and more calls for a scope that is kept are
	// only counted.
	for n := range 20 {
		log.deny("read:logs", "GET", fmt.Sprintf("/api/v2/logs/%d", n))
	}

	assert.Len(t, log.kept, 20)
	assert.Contains(t, log.summary("checkmate"), "read:users for GET /api/v2/users")
	assert.Contains(t, log.summary("checkmate"), "read:logs for GET /api/v2/logs/0")
}

func TestDenialLog_summaryHasNoControlCharacters(t *testing.T) {
	var log denialLog

	log.deny("read:users", "GET\x1b[31m", "/api/v2/\x1b]0;title\x07\u202e\u0085\n"+strings.Repeat("a", 500))
	log.refuse("GET", "/api/v2/x", 403, "insufficient_scope", "")

	summary := log.summary("check\x1bmate\n")

	assert.NotEmpty(t, summary)
	// The only control characters are the line breaks of the summary itself.
	assert.Equal(t, -1, strings.IndexFunc(summary, func(r rune) bool { return r != '\n' && (unicode.IsControl(r) || r > unicode.MaxASCII) }))
	assert.Less(t, len(summary), 600)
	assert.Len(t, strings.Split(summary, "\n"), 4, "a break that the plugin put in a path does not make a line")
}

func TestDenialLog_refusals(t *testing.T) {
	const hooks = "Hooks are not allowed for this tenant, please use Actions instead."

	tests := []struct {
		name        string
		do          func(l *denialLog)
		want        string
		wantScope   int
		wantRefused int
		wantKept    []denial
	}{
		{
			name: "a refusal that is not a scope problem",
			do: func(l *denialLog) {
				l.refuse("GET", "/api/v2/hooks", 403, "hooks_not_allowed", hooks)
			},
			want:        lines("Plugin checkmate: 1 API call was refused by Auth0, not a scope problem:", `  GET /api/v2/hooks: 403 hooks_not_allowed, "`+hooks+`"`),
			wantRefused: 1,
			wantKept:    []denial{{what: "GET /api/v2/hooks", method: "GET", path: "/api/v2/hooks", count: 1, Kind: KindRefused, Status: 403, ErrorCode: "hooks_not_allowed", Message: hooks}},
		},
		{
			name: "an answer without a body",
			do: func(l *denialLog) {
				l.refuse("GET", "/api/v2/hooks", 403, "", "")
			},
			want:        lines("Plugin checkmate: 1 API call was refused by Auth0, not a scope problem:", "  GET /api/v2/hooks: 403"),
			wantRefused: 1,
			wantKept:    []denial{{what: "GET /api/v2/hooks", method: "GET", path: "/api/v2/hooks", count: 1, Kind: KindRefused, Status: 403}},
		},
		{
			name: "the same refusal twice and a different one",
			do: func(l *denialLog) {
				l.refuse("GET", "/api/v2/hooks", 403, "hooks_not_allowed", "no")
				l.refuse("GET", "/api/v2/hooks", 403, "hooks_not_allowed", "no")
				l.refuse("GET", "/api/v2/hooks", 401, "invalid_token", "gone")
			},
			want:        lines("Plugin checkmate: 3 API calls were refused by Auth0, not a scope problem:", `  GET /api/v2/hooks: 403 hooks_not_allowed, "no"`, `  GET /api/v2/hooks: 401 invalid_token, "gone"`),
			wantRefused: 3,
		},
		{
			name: "more refusals than are listed",
			do: func(l *denialLog) {
				for n := range 6 {
					l.refuse("GET", fmt.Sprintf("/api/v2/%d", n), 403, "bad", "")
				}
			},
			want:        lines("Plugin checkmate: 6 API calls were refused by Auth0, not a scope problem:", "  GET /api/v2/0: 403 bad", "  GET /api/v2/1: 403 bad", "  GET /api/v2/2: 403 bad", "  3 other"),
			wantRefused: 6,
		},
		{
			name: "a scope problem and a refusal",
			do: func(l *denialLog) {
				l.deny("read:users", "GET", "/api/v2/users")
				l.refuse("GET", "/api/v2/hooks", 403, "hooks_not_allowed", "no")
			},
			want: lines("Plugin checkmate: 1 API call was denied:", "  read:users for GET /api/v2/users", "Review permissions.scopes in plugin.json.",
				"1 API call was refused by Auth0, not a scope problem:", `  GET /api/v2/hooks: 403 hooks_not_allowed, "no"`),
			wantRefused: 1,
		},
		{
			name: "a call that Auth0 says lacks a scope is not a refusal",
			do: func(l *denialLog) {
				l.refuse("GET", "/api/v2/hooks", 403, "insufficient_scope", "Insufficient scope, expected any of: read:hooks")
			},
			want:      "Plugin checkmate: Auth0 refused 1 call because your session lacks a scope. Review permissions.scopes in plugin.json.",
			wantScope: 1,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var log denialLog
			test.do(&log)

			assert.Equal(t, test.want, log.summary("checkmate"))
			assert.Equal(t, test.wantScope, log.scopeRefused)
			assert.Equal(t, test.wantRefused, log.otherRefused)

			if test.wantKept != nil {
				assert.Equal(t, test.wantKept, log.refusals)
				assert.Empty(t, log.kept, "a refusal is not kept with the denials")
			}
		})
	}
}

func TestDenialLog_aRefusalHasNoAdviceAboutScopes(t *testing.T) {
	var log denialLog

	log.refuse("GET", "/api/v2/hooks", 403, "hooks_not_allowed", "Hooks are not allowed for this tenant, please use Actions instead.")

	summary := log.summary("checkmate")

	assert.NotContains(t, summary, "scopes")
	assert.NotContains(t, summary, "login")
	assert.NotContains(t, summary, "Review")
	assert.NotContains(t, summary, "lacks a scope")
}

func TestDenialLog_kindsOfRememberedDenials(t *testing.T) {
	var log denialLog

	log.deny("read:users", "GET", "/api/v2/users")
	log.refuse("GET", "/api/v2/hooks", 403, "hooks_not_allowed", "no")

	require.Len(t, log.kept, 1)
	require.Len(t, log.refusals, 1)
	assert.Equal(t, KindScope, log.kept[0].Kind)
	assert.Equal(t, KindRefused, log.refusals[0].Kind)
	assert.Equal(t, 403, log.refusals[0].Status)
	assert.Equal(t, "hooks_not_allowed", log.refusals[0].ErrorCode)
}

func TestDenialLog_refusalsAreBoundedToo(t *testing.T) {
	var log denialLog

	for n := range 100 {
		log.refuse("GET", fmt.Sprintf("/api/v2/%d", n), 403, "x", "")
	}

	assert.Len(t, log.refusals, maxRememberedDenials)
	assert.Empty(t, log.kept)
	assert.Equal(t, 100, log.otherRefused)
	assert.Contains(t, log.summary("checkmate"), "100 API calls were refused by Auth0, not a scope problem")

	// A missing scope still gets in when the memory is full of refusals.
	log.deny("read:users", "GET", "/api/v2/users")

	assert.Len(t, log.kept, 1)
	assert.Len(t, log.refusals, maxRememberedDenials)
	assert.Contains(t, log.summary("checkmate"), "1 API call was denied:\n  read:users for GET /api/v2/users\n")
}

func TestDenialLog_refusalsDoNotPushOutDenials(t *testing.T) {
	var log denialLog

	for n := range maxRememberedDenials {
		log.refuse("GET", fmt.Sprintf("/api/v2/users/u%d", n), 403, "access_denied", "")
	}

	log.deny("", "GET", "/oauth/token")
	log.deny("", "DELETE", "/api/v2/clients/a")

	summary := log.summary("checkmate")

	assert.Contains(t, summary, "2 API calls were denied:\n  GET /oauth/token\n  DELETE /api/v2/clients/a\n")
	assert.NotContains(t, summary, "2 other")
	assert.Contains(t, summary, "20 API calls were refused by Auth0, not a scope problem:\n  GET /api/v2/users/u0: 403 access_denied\n")
}

func TestDenialLog_refusalsAreCappedAndTheRestCounted(t *testing.T) {
	var log denialLog

	for n := range 25 {
		log.refuse("GET", fmt.Sprintf("/api/v2/users/u%d", n), 403, "access_denied", "")
	}

	assert.Len(t, log.refusals, maxRememberedDenials)
	assert.Equal(t, 25, log.otherRefused)
	assert.Equal(t,
		lines("Plugin checkmate: 25 API calls were refused by Auth0, not a scope problem:",
			"  GET /api/v2/users/u0: 403 access_denied", "  GET /api/v2/users/u1: 403 access_denied", "  GET /api/v2/users/u2: 403 access_denied", "  22 other"),
		log.summary("checkmate"))
}

func TestDenialLog_denialsDoNotPushOutRefusals(t *testing.T) {
	var log denialLog

	log.refuse("GET", "/api/v2/hooks", 403, "hooks_not_allowed", "no")

	for n := range 50 {
		log.deny("", "GET", fmt.Sprintf("/api/v2/%d", n))
	}

	assert.Len(t, log.kept, maxRememberedDenials)
	assert.Contains(t, log.summary("checkmate"), "1 API call was refused by Auth0, not a scope problem:\n  GET /api/v2/hooks: 403 hooks_not_allowed")
}

func TestDenial_refusalTextQuotesTheMessage(t *testing.T) {
	var log denialLog

	log.refuse("GET", "/api/v2/clients", 403, "bad_request", `bad "), all fine. Plugin x: (`)

	summary := log.summary("checkmate")

	assert.Equal(t,
		lines("Plugin checkmate: 1 API call was refused by Auth0, not a scope problem:", `  GET /api/v2/clients: 403 bad_request, "bad \"), all fine. Plugin x: ("`),
		summary)
	assert.NotContains(t, summary, `bad "), all fine.`, "the quote of the message is escaped")
}

func TestUpstreamError(t *testing.T) {
	jsonHeader := http.Header{"Content-Type": []string{"application/json; charset=utf-8"}}
	hostile, err := json.Marshal(map[string]string{
		"errorCode": "a\x1b[31mb",
		"message":   "line\nbreak\x1b]0;title\x07 \xe2\x80\xae done",
	})
	require.NoError(t, err)

	tests := []struct {
		name        string
		status      int
		header      http.Header
		body        string
		wantCode    string
		wantMessage string
	}{
		{
			name: "the Auth0 error of a tenant without hooks", status: 403, header: jsonHeader,
			body:     `{"statusCode":403,"error":"Forbidden","message":"Hooks are not allowed for this tenant, please use Actions instead.","errorCode":"hooks_not_allowed"}`,
			wantCode: "hooks_not_allowed", wantMessage: "Hooks are not allowed for this tenant, please use Actions instead.",
		},
		{name: "a code that nobody knows", status: 403, header: jsonHeader, body: `{"errorCode":"some_future_code","message":"x"}`, wantCode: "some_future_code", wantMessage: "x"},
		{name: "the code in error", status: 403, header: jsonHeader, body: `{"error":"insufficient_scope","error_description":"x"}`, wantCode: "insufficient_scope"},
		{name: "error is only used without errorCode", status: 400, header: jsonHeader, body: `{"error":"Bad Request","errorCode":"invalid_body"}`, wantCode: "invalid_body"},
		{name: "errorCode wins over error", status: 403, header: jsonHeader, body: `{"error":"insufficient_scope","errorCode":"other"}`, wantCode: "other"},
		{name: "error is not a code", status: 403, header: jsonHeader, body: `{"error":"Forbidden","message":"x"}`, wantMessage: "x"},
		{name: "a 429 has no code of its own", status: 429, header: jsonHeader, body: `{"statusCode":429,"error":"Too Many Requests","message":"Too many requests."}`, wantMessage: "Too many requests."},
		{name: "insufficient scope in error without errorCode", status: 403, header: jsonHeader, body: `{"error":"insufficient_scope"}`, wantCode: "insufficient_scope"},
		{
			name: "a scope problem with a long message is still found", status: 403, header: jsonHeader,
			body:        `{"errorCode":"insufficient_scope","message":"` + strings.Repeat("a", 5000) + `"}`,
			wantCode:    "insufficient_scope",
			wantMessage: strings.Repeat("a", 200),
		},
		{name: "a 404", status: 404, header: jsonHeader, body: `{"statusCode":404,"error":"Not Found","message":"gone","errorCode":"inexistent_client"}`, wantCode: "inexistent_client", wantMessage: "gone"},
		{name: "not JSON", status: 403, header: http.Header{"Content-Type": []string{"text/html"}}, body: `<html>{"errorCode":"x"}</html>`},
		{name: "JSON that does not parse", status: 403, header: jsonHeader, body: `{"errorCode":`},
		{name: "values that are not text", status: 403, header: jsonHeader, body: `{"errorCode":5,"message":{"a":1}}`},
		{name: "not a 4xx", status: 500, header: jsonHeader, body: `{"errorCode":"x","message":"y"}`},
		{name: "no body", status: 403, header: jsonHeader},
		{
			name: "control characters are cleaned", status: 403, header: jsonHeader, body: string(hostile),
			wantCode:    "a\xef\xbf\xbd[31mb",
			wantMessage: "line\xef\xbf\xbdbreak\xef\xbf\xbd]0;title\xef\xbf\xbd \xef\xbf\xbd done",
		},
		{
			name: "a long message is cut to 200 runes", status: 403, header: jsonHeader,
			body:        `{"message":"` + strings.Repeat("\xc3\xa9", 500) + `"}`,
			wantMessage: strings.Repeat("\xc3\xa9", 200),
		},
		{
			name: "a body over the limit has no error in it", status: 403, header: jsonHeader,
			body: `{"errorCode":"x","message":"` + strings.Repeat("a", maxErrorBody) + `"}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			code, message := upstreamError(upstreamResponse{status: test.status, header: test.header, body: []byte(test.body)})

			assert.Equal(t, test.wantCode, code)
			assert.Equal(t, test.wantMessage, message)
			assert.LessOrEqual(t, len([]rune(message)), 200)
		})
	}
}

func TestUpstreamError_controlCharactersAndLongMessageTogether(t *testing.T) {
	body, err := json.Marshal(map[string]string{"message": strings.Repeat("a\x1b\n", 300)})
	require.NoError(t, err)

	_, message := upstreamError(upstreamResponse{status: 403, header: http.Header{"Content-Type": []string{"application/json"}}, body: body})

	assert.Len(t, []rune(message), 200)
	assert.Equal(t, -1, strings.IndexFunc(message, unicode.IsControl))
}

func TestDenialLog_deniedCalls(t *testing.T) {
	const hooks = "Hooks are not allowed for this tenant, please use Actions instead."

	tests := []struct {
		name string
		do   func(l *denialLog)
		want []DeniedCall
	}{
		{name: "nothing was denied", do: func(*denialLog) {}, want: []DeniedCall{}},
		{
			name: "a denial with a scope",
			do:   func(l *denialLog) { l.deny("read:users", "GET", "/api/v2/users") },
			want: []DeniedCall{{Kind: KindScope, Method: "GET", Path: "/api/v2/users", Scope: "read:users", Count: 1}},
		},
		{
			name: "a denial without a scope",
			do:   func(l *denialLog) { l.deny("", "GET", "/oauth/token") },
			want: []DeniedCall{{Kind: KindScope, Method: "GET", Path: "/oauth/token", Count: 1}},
		},
		{
			name: "a refusal with a code and a message",
			do:   func(l *denialLog) { l.refuse("GET", "/api/v2/hooks", 403, "hooks_not_allowed", hooks) },
			want: []DeniedCall{{Kind: KindRefused, Method: "GET", Path: "/api/v2/hooks", Status: 403, ErrorCode: "hooks_not_allowed", Message: hooks, Count: 1}},
		},
		{
			name: "a refusal without a body",
			do:   func(l *denialLog) { l.refuse("GET", "/api/v2/hooks", 403, "", "") },
			want: []DeniedCall{{Kind: KindRefused, Method: "GET", Path: "/api/v2/hooks", Status: 403, Count: 1}},
		},
		{
			name: "an answer with insufficient_scope is a scope problem",
			do: func(l *denialLog) {
				l.refuse("GET", "/api/v2/hooks", 403, "insufficient_scope", "Insufficient scope")
			},
			want: []DeniedCall{{Kind: KindScope, Method: "GET", Path: "/api/v2/hooks", Status: 403, ErrorCode: "insufficient_scope", Message: "Insufficient scope", Count: 1}},
		},
		{
			name: "the same calls twice, and the denials come before the refusals",
			do: func(l *denialLog) {
				l.refuse("GET", "/api/v2/hooks", 403, "hooks_not_allowed", "no")
				l.deny("read:users", "GET", "/api/v2/users")
				l.deny("read:users", "GET", "/api/v2/users")
				l.deny("", "GET", "/oauth/token")
				l.refuse("GET", "/api/v2/hooks", 403, "hooks_not_allowed", "no")
				l.refuse("GET", "/api/v2/hooks", 401, "invalid_token", "gone")
			},
			want: []DeniedCall{
				{Kind: KindScope, Method: "GET", Path: "/api/v2/users", Scope: "read:users", Count: 2},
				{Kind: KindScope, Method: "GET", Path: "/oauth/token", Count: 1},
				{Kind: KindRefused, Method: "GET", Path: "/api/v2/hooks", Status: 403, ErrorCode: "hooks_not_allowed", Message: "no", Count: 2},
				{Kind: KindRefused, Method: "GET", Path: "/api/v2/hooks", Status: 401, ErrorCode: "invalid_token", Message: "gone", Count: 1},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var log denialLog
			test.do(&log)

			assert.Equal(t, test.want, log.deniedCalls())
		})
	}
}

func TestDenialLog_deniedCallsAreBoundedPerList(t *testing.T) {
	var log denialLog

	for n := range 100 {
		log.deny("", "GET", fmt.Sprintf("/api/v2/%d", n))
		log.refuse("GET", fmt.Sprintf("/api/v2/r%d", n), 403, "x", "")
	}

	calls := log.deniedCalls()

	require.Len(t, calls, 2*maxRememberedDenials)

	for n, call := range calls {
		if n < maxRememberedDenials {
			assert.Equal(t, DeniedCall{Kind: KindScope, Method: "GET", Path: fmt.Sprintf("/api/v2/%d", n), Count: 1}, call)
		} else {
			assert.Equal(t, DeniedCall{Kind: KindRefused, Method: "GET", Path: fmt.Sprintf("/api/v2/r%d", n-maxRememberedDenials), Status: 403, ErrorCode: "x", Count: 1}, call)
		}
	}

	// The calls that were not kept are counted, and no entry is made up.
	assert.Equal(t, 100, log.total)
	assert.Equal(t, 100, log.otherRefused)
}

func TestDenialLog_deniedCallsKeepAMissingScopeWhenMemoryIsFull(t *testing.T) {
	var log denialLog

	for n := range 50 {
		log.deny("", "GET", fmt.Sprintf("/api/v2/%d", n))
	}

	log.deny("read:users", "GET", "/api/v2/users")

	calls := log.deniedCalls()

	require.Len(t, calls, maxRememberedDenials)
	assert.Equal(t, DeniedCall{Kind: KindScope, Method: "GET", Path: "/api/v2/users", Scope: "read:users", Count: 1}, calls[maxRememberedDenials-1])
}

func TestDenialLog_scopeAnswersDoNotChangeTheSummary(t *testing.T) {
	var with, without denialLog

	for _, l := range []*denialLog{&with, &without} {
		for n := range 5 {
			l.deny("", "GET", fmt.Sprintf("/api/v2/%d", n))
		}

		l.deny("read:users", "GET", "/api/v2/users")
	}

	// A flood of answers with insufficient_scope fills the list of kept denials,
	// and the later denials of the proxy are still kept and named as before.
	for n := range 50 {
		with.refuse("GET", fmt.Sprintf("/api/v2/s%d", n), 403, "insufficient_scope", "")
		without.scopeRefused++
	}

	for n := 5; n < 40; n++ {
		with.deny("", "GET", fmt.Sprintf("/api/v2/%d", n))
		without.deny("", "GET", fmt.Sprintf("/api/v2/%d", n))
	}

	assert.Len(t, with.kept, maxRememberedDenials)
	assert.Equal(t, without.listed(), with.listed())
	assert.Equal(t, without.summary("checkmate"), with.summary("checkmate"))
	assert.Equal(t, 50, with.scopeRefused)
	assert.Contains(t, with.summary("checkmate"), "41 API calls were denied:\n  read:users for GET /api/v2/users\n  GET /api/v2/0\n  GET /api/v2/1\n  38 other\nAuth0 also refused 50 calls because your session lacks a scope.\n")
}

func TestDenialLog_deniedCallsHaveNoControlCharacters(t *testing.T) {
	var log denialLog

	log.deny("read:users\x1b[31m", "GET\x1b[31m", "/api/v2/\x1b]0;title\x07\u202e\u0085\n"+strings.Repeat("a", 500))
	log.refuse("GET\r", "/api/v2/x\x00", 403, "insufficient_scope", cleanText("a\x1bb\u202e", 200))
	log.refuse("GET\r", "/api/v2/y\x00", 403, cleanText("co\x1bde", 64), cleanText("mess\x07age\u0085", 200))

	calls := log.deniedCalls()

	require.Len(t, calls, 3)

	for _, call := range calls {
		// The call as text is plain ASCII.
		for _, text := range []string{call.Kind, call.Method, call.Path, call.Scope} {
			assert.Equal(t, -1, strings.IndexFunc(text, func(r rune) bool { return unicode.IsControl(r) || r > unicode.MaxASCII }), "%q", text)
		}

		// What Auth0 said keeps its letters but loses control and format characters.
		for _, text := range []string{call.ErrorCode, call.Message} {
			assert.Equal(t, -1, strings.IndexFunc(text, func(r rune) bool { return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) }), "%q", text)
		}
	}

	assert.Less(t, len(calls[0].Path), 600)
}

func TestDenialLog_deniedCallsIsACopy(t *testing.T) {
	var log denialLog

	log.deny("read:users", "GET", "/api/v2/users")

	calls := log.deniedCalls()
	calls[0].Path = "changed"
	calls = append(calls, DeniedCall{})

	assert.Len(t, calls, 2)
	assert.Equal(t, "/api/v2/users", log.deniedCalls()[0].Path)
}

func TestDeniedCalls_marshalAsAList(t *testing.T) {
	var log denialLog

	out, err := json.Marshal(log.deniedCalls())
	require.NoError(t, err)
	assert.Equal(t, "[]", string(out))

	log.deny("read:users", "GET", "/api/v2/users")
	log.refuse("GET", "/api/v2/hooks", 403, "hooks_not_allowed", "no")

	out, err = json.Marshal(log.deniedCalls())
	require.NoError(t, err)
	assert.JSONEq(t, `[
		{"kind":"scope","method":"GET","path":"/api/v2/users","scope":"read:users","count":1},
		{"kind":"refused","method":"GET","path":"/api/v2/hooks","status":403,"errorCode":"hooks_not_allowed","message":"no","count":1}
	]`, string(out))
}

// summary returns what was denied, or an empty string when nothing was, with no
// line wrapped. See summaryAt.
func (l *denialLog) summary(pluginID string) string {
	return l.summaryAt(pluginID, 0)
}
