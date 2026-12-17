package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Secret-shaped fixtures are assembled at runtime so the repository never holds a
// literal that secret scanners (and push protection) would flag.
var (
	fakeStripeKey = "sk_" + "live_" + "00000000000000000000FAKE"
	fakeGitHubPAT = "ghp_" + "0000000000000000000000000000000FAKE00"
)

func TestRedactFeedback(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		want        string
		wantKind    string
		notContains string
	}{
		{
			name:     "email",
			input:    "login failed for jane.doe@example.com on my tenant",
			want:     "login failed for [REDACTED_EMAIL] on my tenant",
			wantKind: "email",
		},
		{
			name:        "jwt",
			input:       "token eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJhdXRoMHwxMjMifQ.c2lnbmF0dXJlX2hlcmU was rejected",
			wantKind:    "jwt",
			notContains: "eyJhbGci",
		},
		{
			name:     "bearer header",
			input:    "sent Authorization: Bearer abc123def456ghi789",
			wantKind: "auth_header",
			want:     "sent Authorization: Bearer [REDACTED_TOKEN]",
		},
		{
			name:        "client secret assignment",
			input:       "ran login with --client-secret=Sup3rS3cretValue! and it failed",
			wantKind:    "secret",
			notContains: "Sup3rS3cret",
		},
		{
			name:        "json password field",
			input:       `payload {"password": "hunter2hunter2"} was rejected`,
			wantKind:    "secret",
			notContains: "hunter2",
		},
		{
			name:     "stripe key",
			input:    "key " + fakeStripeKey + " leaked",
			want:     "key [REDACTED_API_KEY] leaked",
			wantKind: "api_key",
		},
		{
			name:     "github token",
			input:    "used " + fakeGitHubPAT,
			want:     "used [REDACTED_API_KEY]",
			wantKind: "api_key",
		},
		{
			name:     "url credentials",
			input:    "proxy https://bob:pa55word@proxy.local:8080 timed out",
			want:     "proxy https://[REDACTED]@proxy.local:8080 timed out",
			wantKind: "url_credentials",
		},
		{
			name:     "url query string",
			input:    "redirected to https://app.example.com/callback?code=abc&state=xyz then 400",
			want:     "redirected to https://app.example.com/callback?[REDACTED] then 400",
			wantKind: "url_query",
		},
		{
			name:     "home path",
			input:    "could not read /Users/janedoe/.config/auth0/config.json",
			want:     "could not read /Users/[REDACTED]/.config/auth0/config.json",
			wantKind: "home_path",
		},
		{
			name:     "windows home path",
			input:    `could not read C:\Users\janedoe\AppData\auth0`,
			want:     `could not read C:\Users\[REDACTED]\AppData\auth0`,
			wantKind: "home_path",
		},
		{
			name:     "ipv4",
			input:    "requests from 203.0.113.42 were blocked",
			want:     "requests from [REDACTED_IP] were blocked",
			wantKind: "ip_address",
		},
		{
			name:     "card number passes luhn",
			input:    "test card 4242 4242 4242 4242 was accepted",
			want:     "test card [REDACTED_CARD] was accepted",
			wantKind: "card_number",
		},
		{
			name:     "phone",
			input:    "call me on +1 415-555-0100 tomorrow",
			wantKind: "phone",
		},
		{
			name:     "opaque client id",
			input:    "client 9gUw2NaTqcM3eIlSw7Rj5XqbJpQh7a1K could not be found",
			want:     "client [REDACTED_TOKEN] could not be found",
			wantKind: "opaque_token",
		},
		{
			name:     "private key block",
			input:    "key -----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY----- broke",
			want:     "key [REDACTED_PRIVATE_KEY] broke",
			wantKind: "private_key",
		},
		{
			name:     "ansi and control characters stripped",
			input:    "\x1b[31mred\x1b[0m text\x07",
			want:     "red text",
			wantKind: "",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, counts := redactFeedback(test.input)
			if test.want != "" {
				assert.Equal(t, test.want, got)
			}
			if test.notContains != "" {
				assert.NotContains(t, got, test.notContains)
			}
			if test.wantKind != "" {
				assert.Positive(t, counts[test.wantKind], "expected a %q redaction, got %v", test.wantKind, counts)
			}
		})
	}
}

func TestRedactFeedbackLeavesOrdinaryTextAlone(t *testing.T) {
	inputs := []string{
		"auth0 apps create --data failed with a validation error on callbacks",
		"version 1.41.0 on darwin arm64 returned 429 after 30 requests",
		"the organizations list command paginates oddly when per-page is 100",
		"expected the tenant my-tenant.us.auth0.com to be selected",
		"documentation at https://auth0.github.io/auth0-cli/auth0_apps_create.html is outdated",
	}

	for _, input := range inputs {
		got, counts := redactFeedback(input)
		assert.Equal(t, input, got)
		assert.Empty(t, counts)
	}
}

func TestFormatRedactionCounts(t *testing.T) {
	assert.Equal(t, "none", formatRedactionCounts(nil))
	assert.Equal(t, "email:2,jwt:1", formatRedactionCounts(map[string]int{"jwt": 1, "email": 2}))
}
