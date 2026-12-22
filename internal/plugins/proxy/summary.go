package proxy

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/auth0/auth0-cli/internal/plugins"
)

// The limits on what the proxy remembers and says about denied calls.
const (
	maxRememberedDenials = 20
	maxListedDenials     = 3

	// The longest message and error code of Auth0 that the summary repeats, in
	// runes, and the most of the response body that is read to find them, in bytes.
	// A body that is longer than that is treated as one that has no error in it.
	maxMessageRunes = 200
	maxCodeRunes    = 64
	maxErrorBody    = 64 << 10

	// The longest path that a suggested rule names, in bytes.
	maxRulePathBytes = 256
)

// The kinds of denial. A call is a scope problem when the proxy denied it or
// when Auth0 said that the session lacks a scope. Any other 401 or 403 answer of
// Auth0 is a refusal, which the user cannot fix by declaring a scope. The other
// 4xx answers are normal answers that the plugin handles itself, so they are not
// recorded.
//
// A call that the proxy rejected for another reason, such as one with the wrong
// Host header or a path that is not canonical, is neither. The user cannot fix it
// by declaring a scope either, so it has a kind of its own.
const (
	KindScope    = "scope"
	KindRefused  = "refused"
	KindRejected = "rejected"
)

// denial is a call that was denied, with how often.
type denial struct {
	// The call as text that is safe to print.
	what string

	// The method and the path of the call, each safe to print.
	method string
	path   string

	// The scope is the one that would have allowed the call, or empty.
	scope string

	// The path as it is, set only when a rule of the dev policy can hold it: it is
	// at most maxRulePathBytes long and made of the characters of a path that a
	// rule may name.
	rulePath string

	// Unmatched is set when no rule of the scope table matched the call, as
	// opposed to a rule that matched while the plugin lacked the scope.
	unmatched bool

	count int

	// Kind is KindScope, KindRefused or KindRejected.
	Kind string

	// Status is the HTTP status that Auth0 answered with, or zero when the proxy
	// denied the call itself.
	Status int

	// ErrorCode and Message are what Auth0 said about a refused call, cleaned
	// and cut so that they are safe to print. Both are empty when the answer had
	// no JSON error body.
	ErrorCode string
	Message   string
}

// same reports whether d is the same call, denied in the same way, as other.
func (d denial) same(other denial) bool {
	return d.what == other.what && d.Kind == other.Kind && d.Status == other.Status &&
		d.ErrorCode == other.ErrorCode && d.Message == other.Message
}

// denialLog records the calls that were denied so that the caller can say so
// after the plugin ran. Only the first maxRememberedDenials different calls of
// each list are kept, and the rest are only counted. A call that was denied for a
// missing scope is kept in preference to a call that was not. The calls that
// Auth0 refused have a list of their own, so that they never push a denial out
// of the summary and are never pushed out by one.
type denialLog struct {
	mu sync.Mutex

	// The kept denials are the different ones that the proxy denied, in the order
	// they first happened.
	kept []denial

	// The refusals are the different calls that Auth0 refused for a reason other
	// than a scope, in the order they first happened.
	refusals []denial

	// The total is how many calls the proxy denied for a scope problem.
	total int

	// The rejected are the different calls that the proxy rejected for a reason
	// other than a scope, such as a Host header that is not its own, in the order
	// they first happened, and the rejected total counts all of them.
	rejected      []denial
	rejectedTotal int

	// The scope refusals are the calls that Auth0 refused because the session
	// lacks a scope that the plugin declared.
	scopeRefused int

	// The other refusals are the calls that Auth0 refused for any other reason.
	otherRefused int

	// The dev policy file is set only for a linked build, and makes the summary
	// say how to fix a denial in that file. It is read-only after Start.
	devPolicyFile string
}

// deny records a call that the proxy denied. The scope is the one that would
// have allowed it, or empty when the reason is not a missing scope.
func (l *denialLog) deny(scope, method, path string) {
	l.record(scope, method, path, false)
}

// denyUnmatched records a call that no rule of the scope table matched.
func (l *denialLog) denyUnmatched(method, path string) {
	l.record("", method, path, true)
}

// record records a denied call, see deny.
func (l *denialLog) record(scope, method, path string, unmatched bool) {
	what := safeText(method) + " " + safeText(path)
	if scope != "" {
		what = safeText(scope) + " for " + what
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.total++

	entry := denial{what: what, scope: scope, method: safeText(method), path: safeText(path), unmatched: unmatched, count: 1, Kind: KindScope}
	if unmatched && fitsRule(path) {
		entry.rulePath = path
	}

	l.remember(entry)
}

// remember adds a denial to the kept ones, or counts it when it is kept already.
// The caller holds the lock.
func (l *denialLog) remember(entry denial) {
	for n := range l.kept {
		if l.kept[n].same(entry) {
			l.kept[n].count++

			return
		}
	}

	// A call that Auth0 answered with insufficient_scope is kept only while there
	// is room, and a denial of the proxy takes its place when there is not, so that
	// these answers never change which denials the summary names.
	if entry.Status != 0 {
		if len(l.kept) < maxRememberedDenials {
			l.kept = append(l.kept, entry)
		}

		return
	}

	if l.proxyDenials() < maxRememberedDenials {
		if len(l.kept) >= maxRememberedDenials {
			l.dropLastAnswered()
		}

		l.kept = append(l.kept, entry)

		return
	}

	// A scope that is not kept yet takes the place of a denial that the summary
	// would not list first, so that a plugin cannot push the missing scope out of
	// the summary by making many other calls first.
	if entry.scope == "" || slices.ContainsFunc(l.kept, func(d denial) bool { return d.scope == entry.scope }) {
		return
	}

	for n := len(l.kept) - 1; n >= 0; n-- {
		if l.kept[n].scope == "" || slices.ContainsFunc(l.kept[:n], func(d denial) bool { return d.scope == l.kept[n].scope }) {
			l.kept[n] = entry

			return
		}
	}
}

// proxyDenials returns how many of the kept denials are calls that the proxy
// denied itself. The caller holds the lock.
func (l *denialLog) proxyDenials() int {
	n := 0

	for _, d := range l.kept {
		if d.Status == 0 {
			n++
		}
	}

	return n
}

// dropLastAnswered removes the newest kept denial that is an answer of Auth0.
// The caller holds the lock.
func (l *denialLog) dropLastAnswered() {
	for n := len(l.kept) - 1; n >= 0; n-- {
		if l.kept[n].Status != 0 {
			l.kept = slices.Delete(l.kept, n, n+1)

			return
		}
	}
}

// listed returns the calls that the proxy denied and that the summary names: the
// first one of every scope, then the ones without a scope, at most
// maxListedDenials. The scope is what the user has to add to plugin.json, so it
// comes before anything else.
func (l *denialLog) listed() []denial {
	var scoped, unscoped []denial

	seen := make(map[string]struct{})

	for _, d := range l.kept {
		// The summary counts what Auth0 answered with insufficient_scope apart.
		if d.Kind != KindScope || d.Status != 0 {
			continue
		}

		if d.scope == "" {
			unscoped = append(unscoped, d)

			continue
		}

		if _, ok := seen[d.scope]; !ok {
			seen[d.scope] = struct{}{}
			scoped = append(scoped, d)
		}
	}

	scoped = append(scoped, unscoped...)

	return scoped[:min(len(scoped), maxListedDenials)]
}

// rejectRequest records a call that the proxy rejected without it being a scope
// problem, with the error code that the plugin got. Its request was not valid, as
// with a wrong Host header, a path that is not canonical, a method that is not
// allowed or a path that is ambiguous, or it was for a path outside the API.
func (l *denialLog) rejectRequest(method, path string, code errorCode) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.rejectedTotal++

	entry := denial{
		what:      safeText(method) + " " + safeText(path),
		method:    safeText(method),
		path:      safeText(path),
		count:     1,
		Kind:      KindRejected,
		ErrorCode: string(code),
	}

	for n := range l.rejected {
		if l.rejected[n].same(entry) {
			l.rejected[n].count++

			return
		}
	}

	if len(l.rejected) < maxRememberedDenials {
		l.rejected = append(l.rejected, entry)
	}
}

// refuse records a call that Auth0 refused with the status 401 or 403. The error
// code and the message are those of the JSON body of the answer, or empty. The
// call is a scope problem only when Auth0 said so with the code insufficient_scope.
func (l *denialLog) refuse(method, path string, status int, errorCode, message string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry := denial{
		what:      safeText(method) + " " + safeText(path),
		method:    safeText(method),
		path:      safeText(path),
		count:     1,
		Kind:      KindRefused,
		Status:    status,
		ErrorCode: errorCode,
		Message:   message,
	}

	if errorCode == string(codeInsufficientScope) {
		l.scopeRefused++

		// It is a scope problem, so it is kept with the denials and not with the
		// refusals. The summary does not list it.
		entry.Kind = KindScope

		l.remember(entry)

		return
	}

	l.otherRefused++

	for n := range l.refusals {
		if l.refusals[n].same(entry) {
			l.refusals[n].count++

			return
		}
	}

	if len(l.refusals) < maxRememberedDenials {
		l.refusals = append(l.refusals, entry)
	}
}

// DeniedCall is one kind of call that was denied or refused, for the error
// envelope of agent mode.
type DeniedCall struct {
	// Kind is KindScope, KindRefused or KindRejected.
	Kind   string `json:"kind"`
	Method string `json:"method"`
	Path   string `json:"path"`

	// Scope is the one that would have allowed the call, for KindScope only.
	Scope string `json:"scope,omitempty"`

	// Status is the HTTP status of Auth0, or zero when the proxy denied the call.
	Status int `json:"status,omitempty"`

	// ErrorCode and Message are those of Auth0 for a call that it refused, already
	// cleaned and bounded.
	ErrorCode string `json:"errorCode,omitempty"`
	Message   string `json:"message,omitempty"`

	Count int `json:"count"`
}

// deniedCalls returns a copy of the calls that were denied, in the order they
// first happened, followed by the calls that Auth0 refused. It has at most
// maxRememberedDenials entries of each, and is empty but not nil when nothing
// was denied. A call that was not kept is counted but has no entry.
func (l *denialLog) deniedCalls() []DeniedCall {
	l.mu.Lock()
	defer l.mu.Unlock()

	calls := make([]DeniedCall, 0, len(l.kept)+len(l.refusals)+len(l.rejected))

	for _, list := range [][]denial{l.kept, l.refusals, l.rejected} {
		for _, d := range list {
			calls = append(calls, DeniedCall{
				Kind:      d.Kind,
				Method:    d.method,
				Path:      d.path,
				Scope:     safeText(d.scope),
				Status:    d.Status,
				ErrorCode: d.ErrorCode,
				Message:   d.Message,
				Count:     d.count,
			})
		}
	}

	return calls
}

// listedRejected returns the rejected calls that the summary names, at most
// maxListedDenials, in the order they first happened.
func (l *denialLog) listedRejected() []denial {
	return l.rejected[:min(len(l.rejected), maxListedDenials)]
}

// listedRefusals returns the refusals that the summary names, at most
// maxListedDenials, in the order they first happened.
func (l *denialLog) listedRefusals() []denial {
	return l.refusals[:min(len(l.refusals), maxListedDenials)]
}

// upstreamError returns the error code and the message of the JSON body of an
// answer of Auth0, cleaned and cut so that they are safe to print. Only the
// first maxErrorBody bytes of the body are read, and only for a 4xx status, so a
// longer body has no code and no message. Both are empty when the answer has no
// such body. The code is the errorCode of Auth0. The only other source is the
// error of a body in the OAuth style, which is used when it says
// insufficient_scope and there is no errorCode. The message is not changed for
// the plugin: this reads a copy of what the plugin receives.
func upstreamError(response upstreamResponse) (code, message string) {
	if response.status < 400 || response.status >= 500 || !isJSON(response.header.Get("Content-Type")) {
		return "", ""
	}

	body := response.body[:min(len(response.body), maxErrorBody)]

	var parsed struct {
		ErrorCode any `json:"errorCode"`
		Error     any `json:"error"`
		Message   any `json:"message"`
	}

	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", ""
	}

	text := func(v any) string {
		s, _ := v.(string)

		return s
	}

	code = text(parsed.ErrorCode)
	if code == "" && text(parsed.Error) == string(codeInsufficientScope) {
		code = text(parsed.Error)
	}

	return cleanText(code, maxCodeRunes), cleanText(text(parsed.Message), maxMessageRunes)
}

// cleanText returns s cut to limit runes, without invalid UTF-8 and with every
// control character replaced.
func cleanText(s string, limit int) string {
	s = strings.ToValidUTF8(s, "")

	if runes := []rune(s); len(runes) > limit {
		s = string(runes[:limit])
	}

	return plugins.SafeText(s)
}

// summaryAt returns what was denied, or an empty string when nothing was. It is a
// first line and then one indented line for each call, for the denials and for
// the refusals, so that it reads well on a terminal. A scope problem is followed
// by what to review. A refusal that is not a scope problem is not, because
// declaring a scope does not change it. A line that is longer than width cells
// is wrapped, and a call that is wrapped keeps its indent. A width of 0 or less
// means no wrapping, which is what a script that reads the output wants.
func (l *denialLog) summaryAt(pluginID string, width int) string {
	l.mu.Lock()
	defer l.mu.Unlock()

	var lines []string

	// The first line of the summary says which plugin it is about.
	prefix := "Plugin " + safeText(pluginID) + ": "

	line := func(text string) {
		lines = append(lines, plugins.Hang(prefix+text, width, 0))
		prefix = ""
	}

	call := func(text string) {
		lines = append(lines, "  "+plugins.Hang(text, width, 2))
	}

	if l.total > 0 {
		listed := l.listed()
		covered := 0

		line(plural(l.total, "API call was", "API calls were") + " denied:")

		for _, d := range listed {
			call(d.what)

			covered += d.count
		}

		if other := l.total - covered; other > 0 {
			call(fmt.Sprintf("%d other", other))
		}

		if l.scopeRefused > 0 {
			line(fmt.Sprintf("Auth0 also refused %s because your session lacks a scope.", plural(l.scopeRefused, "call", "calls")))
		}

		line("Review permissions.scopes in plugin.json.")

		// A linked build also gets a line for each way to fix a call.
		for _, hint := range l.devHints() {
			line(hint)
		}
	} else if l.scopeRefused > 0 {
		line(fmt.Sprintf("Auth0 refused %s because your session lacks a scope. Review permissions.scopes in plugin.json.",
			plural(l.scopeRefused, "call", "calls")))
	}

	if l.otherRefused > 0 {
		line(plural(l.otherRefused, "API call was", "API calls were") + " refused by Auth0, not a scope problem:")

		listed := l.listedRefusals()
		covered := 0

		for _, d := range listed {
			call(d.refusalText())

			covered += d.count
		}

		if other := l.otherRefused - covered; other > 0 {
			call(fmt.Sprintf("%d other", other))
		}
	}

	if l.rejectedTotal > 0 {
		line(plural(l.rejectedTotal, "API call was", "API calls were") + " rejected by the proxy, not a scope problem:")

		listed := l.listedRejected()
		covered := 0

		for _, d := range listed {
			call(d.what + ": " + d.ErrorCode)

			covered += d.count
		}

		if other := l.rejectedTotal - covered; other > 0 {
			call(fmt.Sprintf("%d other", other))
		}
	}

	return strings.Join(lines, "\n")
}

// refusalText is a refused call with the status, the error code and the message
// of Auth0.
func (d denial) refusalText() string {
	text := fmt.Sprintf("%s: %d", d.what, d.Status)

	if d.ErrorCode != "" {
		text += " " + d.ErrorCode
	}

	if d.Message != "" {
		text += fmt.Sprintf(", %q", d.Message)
	}

	return text
}

// devHints says how to fix the denials that the summary lists, for a linked build:
// a call that no rule matched needs a rule in the dev policy, and a call whose
// rule matched needs the scope in plugin.json. It returns nothing when the build
// has no dev policy, so that the summary of an installed plugin is not
// touched. The caller holds the lock.
func (l *denialLog) devHints() []string {
	if l.devPolicyFile == "" {
		return nil
	}

	var hints []string

	for _, d := range l.listed() {
		switch {
		case d.unmatched:
			hints = append(hints, ruleHint(plugins.SafeText(l.devPolicyFile), d))
		case d.scope != "":
			hints = append(hints, fmt.Sprintf("Declare %q under permissions.scopes in plugin.json.", d.scope))
		}
	}

	return hints
}

// ruleHint says how to allow an unmatched call. It suggests a rule only for a path
// that a rule can hold as it is, because a path that was cut or changed to be safe
// to print would give a rule that does not match the call.
func ruleHint(file string, d denial) string {
	if d.rulePath == "" {
		return fmt.Sprintf("Add a rule to %s for %s %s. Use {id} for the parts that change.", file, d.method, d.path)
	}

	return fmt.Sprintf(`Add to %s: { "method": %q, "path": %q, "anyOf": ["<scope>"] } (use {id} where the path has an id)`, file, d.method, d.rulePath)
}

// fitsRule reports whether the path is short enough for a rule and holds only
// letters, digits and the characters . _ ~ / and -.
func fitsRule(path string) bool {
	if path == "" || len(path) > maxRulePathBytes {
		return false
	}

	for i := range len(path) {
		c := path[i]

		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '_', c == '~', c == '/', c == '-':
		default:
			return false
		}
	}

	return true
}

// plural returns the count with the singular or the plural form of a noun.
func plural(count int, singular, many string) string {
	if count == 1 {
		return "1 " + singular
	}

	return fmt.Sprintf("%d %s", count, many)
}
