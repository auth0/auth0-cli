package cli

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// redactionRule replaces every match of pattern with replacement and counts the
// matches under kind. Rules run in order, so specific patterns (a JWT, a PEM
// block) run before the broad ones (a long opaque token) that would otherwise
// swallow them under a less useful label.
type redactionRule struct {
	kind        string
	pattern     *regexp.Regexp
	replacement string
	// When set, valid filters candidate matches (for example a Luhn check on
	// card-like digit runs) so the rule doesn't redact ordinary numbers.
	valid func(match string) bool
}

var feedbackRedactionRules = []redactionRule{
	{
		kind:        "private_key",
		pattern:     regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`),
		replacement: "[REDACTED_PRIVATE_KEY]",
	},
	{
		kind:        "jwt",
		pattern:     regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]*`),
		replacement: "[REDACTED_JWT]",
	},
	{
		kind:        "auth_header",
		pattern:     regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`),
		replacement: "$1 [REDACTED_TOKEN]",
	},
	{
		// A credential-looking key followed by a value: keep the key so the
		// feedback still says what was involved, drop the value.
		kind: "secret",
		pattern: regexp.MustCompile(`(?i)\b((?:client[_-]?secret|secret|password|passwd|pwd|api[_-]?key|access[_-]?token|refresh[_-]?token|id[_-]?token|token|authorization|private[_-]?key|cookie|session)` +
			`["']?\s*[:=]\s*)["']?[^\s"',;&]+["']?`),
		replacement: "${1}[REDACTED]",
		valid:       secretValueUnredacted,
	},
	{
		kind: "api_key",
		pattern: regexp.MustCompile(`\b(?:` +
			`(?:sk|pk|rk)_(?:live|test)_[A-Za-z0-9]{8,}` + // Stripe-style.
			`|gh[pousr]_[A-Za-z0-9]{20,}` + // GitHub.
			`|github_pat_[A-Za-z0-9_]{20,}` +
			`|xox[abprs]-[A-Za-z0-9-]{10,}` + // Slack.
			`|AKIA[0-9A-Z]{16}` + // AWS access key ID.
			`|AIza[0-9A-Za-z_-]{35}` + // Google API key.
			`)`),
		replacement: "[REDACTED_API_KEY]",
	},
	{
		kind:        "url_credentials",
		pattern:     regexp.MustCompile(`(://)[^/\s:@]+:[^/\s@]+@`),
		replacement: "${1}[REDACTED]@",
	},
	{
		// Query strings carry codes, state, tokens and emails; keep the path.
		kind:        "url_query",
		pattern:     regexp.MustCompile(`(https?://[^\s?#]+)\?[^\s#]+`),
		replacement: "${1}?[REDACTED]",
	},
	{
		kind:        "email",
		pattern:     regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`),
		replacement: "[REDACTED_EMAIL]",
	},
	{
		kind:        "home_path",
		pattern:     regexp.MustCompile(`(/Users/|/home/|[A-Za-z]:\\Users\\)[^/\\\s]+`),
		replacement: "${1}[REDACTED]",
	},
	{
		kind:        "ip_address",
		pattern:     regexp.MustCompile(`\b(?:(?:25[0-5]|2[0-4]\d|1?\d?\d)\.){3}(?:25[0-5]|2[0-4]\d|1?\d?\d)\b`),
		replacement: "[REDACTED_IP]",
	},
	{
		kind:        "card_number",
		pattern:     regexp.MustCompile(`\b(?:\d[ -]?){12,18}\d\b`),
		replacement: "[REDACTED_CARD]",
		valid:       luhnValid,
	},
	{
		kind:        "phone",
		pattern:     regexp.MustCompile(`(?:\+\d{1,3}[\s.-]?)?\(?\b\d{3}\)?[\s.-]\d{3}[\s.-]\d{4}\b|\+\d{1,3}[\s.-]?\d{6,12}\b`),
		replacement: "[REDACTED_PHONE]",
	},
	{
		// Long opaque strings that mix letters and digits: client secrets,
		// client IDs, session IDs, hashes. Last, so specific rules label first.
		kind:        "opaque_token",
		pattern:     regexp.MustCompile(`[A-Za-z0-9_\-+=]{24,}`),
		replacement: "[REDACTED_TOKEN]",
		valid:       looksOpaque,
	},
}

// redactFeedback strips secrets and personal data from free-text feedback before
// it leaves the machine. It returns the redacted text and a count per redaction
// kind, so the caller can tell the agent what was removed.
func redactFeedback(text string) (string, map[string]int) {
	counts := map[string]int{}
	text = stripControlChars(text)

	for _, rule := range feedbackRedactionRules {
		rule := rule
		text = rule.pattern.ReplaceAllStringFunc(text, func(match string) string {
			if rule.valid != nil && !rule.valid(match) {
				return match
			}
			counts[rule.kind]++
			return rule.pattern.ReplaceAllString(match, rule.replacement)
		})
	}

	return text, counts
}

// formatRedactionCounts renders counts as a stable "kind:n,kind:n" string for analytics.
func formatRedactionCounts(counts map[string]int) string {
	if len(counts) == 0 {
		return "none"
	}

	kinds := make([]string, 0, len(counts))
	for kind := range counts {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)

	parts := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		parts = append(parts, kind+":"+strconv.Itoa(counts[kind]))
	}

	return strings.Join(parts, ",")
}

// stripControlChars removes ANSI escapes and non-printing characters, keeping newlines and tabs.
func stripControlChars(text string) string {
	text = ansiEscapePattern.ReplaceAllString(text, "")
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

var ansiEscapePattern = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

// secretValueUnredacted skips a key=value match whose value an earlier rule has
// already redacted, or that is only an auth scheme ("Authorization: Bearer ...",
// where the auth_header rule has already replaced the token).
func secretValueUnredacted(match string) bool {
	if strings.Contains(match, "[REDACTED") {
		return false
	}
	lower := strings.ToLower(strings.TrimRight(match, `"'`))
	return !strings.HasSuffix(lower, "bearer") && !strings.HasSuffix(lower, "basic")
}

// looksOpaque reports whether a long run looks like a credential or identifier
// rather than a word or a path: it must contain both a letter and a digit.
func looksOpaque(match string) bool {
	var hasLetter, hasDigit bool
	for _, r := range match {
		switch {
		case unicode.IsLetter(r):
			hasLetter = true
		case unicode.IsDigit(r):
			hasDigit = true
		}
	}
	return hasLetter && hasDigit
}

// luhnValid reports whether the digits in match pass the Luhn checksum used by card numbers.
func luhnValid(match string) bool {
	var digits []int
	for _, r := range match {
		if r >= '0' && r <= '9' {
			digits = append(digits, int(r-'0'))
		}
	}
	if len(digits) < 13 || len(digits) > 19 {
		return false
	}

	sum := 0
	double := false
	for i := len(digits) - 1; i >= 0; i-- {
		d := digits[i]
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}

	return sum%10 == 0
}
