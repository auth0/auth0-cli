package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/config"
	"github.com/auth0/auth0-cli/internal/display"
)

// fakeManagementError implements the v1 management.Error interface (Status() int
// plus error) so exit-code and error-class mapping can be exercised without a
// live API call.
type fakeManagementError struct {
	status  int
	message string
}

func (e fakeManagementError) Status() int   { return e.status }
func (e fakeManagementError) Code() string  { return "" }
func (e fakeManagementError) Error() string { return e.message }

func TestErrorClass(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected string
	}{
		{name: "nil error", err: nil, expected: "none"},
		{name: "usage error", err: usageError{err: errors.New("unknown flag")}, expected: "usage"},
		{name: "wrapped usage error", err: fmt.Errorf("wrap: %w", usageError{err: errors.New("bad flag")}), expected: "usage"},
		{name: "invalid token", err: config.ErrInvalidToken, expected: "auth"},
		{name: "malformed token", err: config.ErrMalformedToken, expected: "auth"},
		{name: "stored token unavailable", err: config.ErrStoredTokenUnavailable, expected: "auth"},
		{name: "config not writable", err: config.ErrConfigNotWritable, expected: "auth"},
		{name: "not logged in", err: config.ErrNoAuthenticatedTenants, expected: "auth"},
		{name: "config file missing", err: config.ErrConfigFileMissing, expected: "auth"},
		{name: "wrapped auth error", err: authError{err: fmt.Errorf("wrap: %w", errors.New("token expired"))}, expected: "auth"},
		{name: "local validation error", err: validationError{err: errors.New("schema validation failed")}, expected: "validation"},
		{name: "wrapped validation error", err: fmt.Errorf("wrap: %w", validationError{err: errors.New("bad json")}), expected: "validation"},
		{name: "plugin error", err: pluginError{err: errors.New("exited"), reason: "plugin_exit"}, expected: "plugin"},
		{name: "wrapped plugin error", err: fmt.Errorf("wrap: %w", pluginError{err: errors.New("slow"), reason: "plugin_timeout"}), expected: "plugin"},
		{name: "missing scopes", err: config.ErrTokenMissingRequiredScopes{MissingScopes: []string{"read:users"}}, expected: "auth"},
		{name: "401 unauthorized", err: fakeManagementError{status: 401}, expected: "auth"},
		{name: "403 forbidden", err: fakeManagementError{status: 403}, expected: "auth"},
		{name: "400 bad request", err: fakeManagementError{status: 400}, expected: "validation"},
		{name: "422 unprocessable", err: fakeManagementError{status: 422}, expected: "validation"},
		{name: "404 not found", err: fakeManagementError{status: 404}, expected: "not_found"},
		{name: "409 conflict", err: fakeManagementError{status: 409}, expected: "conflict"},
		{name: "410 gone", err: fakeManagementError{status: 410}, expected: "validation"},
		{name: "415 unsupported media type", err: fakeManagementError{status: 415}, expected: "validation"},
		{name: "429 rate limited", err: fakeManagementError{status: 429}, expected: "rate_limit"},
		{name: "500 server error", err: fakeManagementError{status: 500}, expected: "api"},
		{name: "503 server error", err: fakeManagementError{status: 503}, expected: "api"},
		{name: "unmapped status", err: fakeManagementError{status: 418}, expected: "unknown"},
		{name: "deadline exceeded", err: context.DeadlineExceeded, expected: "network"},
		{name: "wrapped deadline exceeded", err: fmt.Errorf("waiting: %w", context.DeadlineExceeded), expected: "network"},
		{name: "url error", err: &url.Error{Op: "Get", URL: "https://example", Err: errors.New("dial tcp: connection refused")}, expected: "network"},
		{name: "net timeout error", err: fakeNetError{timeout: true}, expected: "network"},
		{name: "context canceled is not network", err: context.Canceled, expected: "unknown"},
		{name: "generic error", err: errors.New("boom"), expected: "unknown"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.expected, errorClass(test.err))
		})
	}
}

// fakeNetError implements net.Error so the network classification can be
// exercised without opening a real socket.
type fakeNetError struct {
	timeout bool
}

func (e fakeNetError) Error() string   { return "simulated network failure" }
func (e fakeNetError) Timeout() bool   { return e.timeout }
func (e fakeNetError) Temporary() bool { return false }

// TestErrorReason exercises the finer sub-classification that accompanies the
// coarse errorClass. Every taxonomy row is covered, including the tagged-wrapper
// reasons and the sentinel/HTTP/network defaults.
func TestErrorReason(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected string
	}{
		{name: "nil error", err: nil, expected: "none"},
		{name: "usage default", err: usageError{err: errors.New("bad flag")}, expected: "flag_parse"},
		{name: "usage tagged required flag", err: usageError{err: errors.New("required flag(s) \"x\" not set"), reason: "required_flag"}, expected: "required_flag"},
		{name: "auth tagged session expired", err: authError{err: errors.New("expired"), reason: "session_expired"}, expected: "session_expired"},
		{name: "auth tagged missing scopes", err: authError{err: errors.New("missing required scopes"), reason: "missing_scopes"}, expected: "missing_scopes"},
		{name: "auth tagged login failed", err: authError{err: errors.New("login"), reason: "login_failed"}, expected: "login_failed"},
		{name: "auth tagged client init", err: authError{err: errors.New("init"), reason: "client_init_failed"}, expected: "client_init_failed"},
		{name: "auth untagged", err: authError{err: errors.New("generic auth")}, expected: "auth_failed"},
		{name: "not logged in sentinel", err: config.ErrNoAuthenticatedTenants, expected: "not_logged_in"},
		{name: "config missing sentinel", err: config.ErrConfigFileMissing, expected: "no_config"},
		{name: "config not writable sentinel", err: config.ErrConfigNotWritable, expected: "config_not_writable"},
		{name: "auth tagged config not writable", err: authError{err: errors.New("read only fs"), reason: "config_not_writable"}, expected: "config_not_writable"},
		{name: "invalid token sentinel", err: config.ErrInvalidToken, expected: "session_expired"},
		{name: "stored token unavailable sentinel", err: config.ErrStoredTokenUnavailable, expected: "stored_token_unavailable"},
		{name: "auth tagged stored token unavailable", err: authError{err: errors.New("keychain locked"), reason: "stored_token_unavailable"}, expected: "stored_token_unavailable"},
		{name: "malformed token sentinel", err: config.ErrMalformedToken, expected: "token_malformed"},
		{name: "missing scopes", err: config.ErrTokenMissingRequiredScopes{MissingScopes: []string{"read:users"}}, expected: "missing_scopes"},
		{name: "validation default", err: validationError{err: errors.New("bad json")}, expected: "local_validation"},
		{name: "plugin exited", err: pluginError{err: errors.New("exited"), reason: "plugin_exit"}, expected: "plugin_exit"},
		{name: "plugin timed out", err: pluginError{err: errors.New("slow"), reason: "plugin_timeout"}, expected: "plugin_timeout"},
		{name: "plugin interrupted", err: pluginError{err: errors.New("stopped"), reason: "plugin_interrupted"}, expected: "plugin_interrupted"},
		{name: "401 unauthorized", err: fakeManagementError{status: 401}, expected: "unauthorized"},
		{name: "403 forbidden", err: fakeManagementError{status: 403}, expected: "forbidden"},
		{name: "400 invalid request", err: fakeManagementError{status: 400}, expected: "invalid_request"},
		{name: "422 invalid request", err: fakeManagementError{status: 422}, expected: "invalid_request"},
		{name: "404 not found", err: fakeManagementError{status: 404}, expected: "not_found"},
		{name: "409 conflict", err: fakeManagementError{status: 409}, expected: "conflict"},
		{name: "410 gone", err: fakeManagementError{status: 410}, expected: "gone"},
		{name: "415 unsupported media type", err: fakeManagementError{status: 415}, expected: "unsupported_media_type"},
		{name: "429 rate limited", err: fakeManagementError{status: 429}, expected: "rate_limited"},
		{name: "500 server error", err: fakeManagementError{status: 500}, expected: "server_error"},
		{name: "418 server error", err: fakeManagementError{status: 418}, expected: "server_error"},
		{name: "network transport", err: context.DeadlineExceeded, expected: "transport"},
		{name: "generic unclassified", err: errors.New("boom"), expected: "unclassified"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.expected, errorReason(test.err))
		})
	}
}

func TestExitCodeForError(t *testing.T) {
	// Exit codes are intentionally coarse: success is 0 and every failure class
	// collapses to the generic code, so scripts that only distinguish success from
	// failure keep working. The granular class lives in the JSON error envelope. The
	// one exception is a plugin that exits by itself, which passes on its own code.
	tests := []struct {
		name     string
		err      error
		expected int
	}{
		{name: "nil error", err: nil, expected: exitOK},
		{name: "usage error", err: usageError{err: errors.New("bad flag")}, expected: exitGeneric},
		{name: "auth error", err: config.ErrInvalidToken, expected: exitGeneric},
		{name: "server validation error", err: fakeManagementError{status: 400}, expected: exitGeneric},
		{name: "local validation error", err: validationError{err: errors.New("bad payload")}, expected: exitGeneric},
		{name: "plugin exit", err: pluginError{err: errors.New("exited"), reason: "plugin_exit", exitCode: 7}, expected: 7},
		{name: "plugin timeout", err: pluginError{err: errors.New("slow"), reason: "plugin_timeout"}, expected: exitGeneric},
		{name: "plugin interrupted", err: pluginError{err: errors.New("stopped"), reason: "plugin_interrupted"}, expected: exitGeneric},
		{name: "plugin not approved", err: pluginError{err: errors.New("not approved"), reason: "plugin_not_approved"}, expected: exitGeneric},
		{name: "plugin start failed", err: pluginError{err: errors.New("no such file"), reason: "plugin_start_failed"}, expected: exitGeneric},
		{name: "plugin timeout that carries a code", err: pluginError{err: errors.New("slow"), reason: "plugin_timeout", exitCode: 9}, expected: exitGeneric},
		{name: "wrapped plugin exit", err: fmt.Errorf("wrap: %w", pluginError{err: errors.New("exited"), reason: "plugin_exit", exitCode: 3}), expected: 3},
		{name: "wrapped usage error", err: fmt.Errorf("wrap: %w", usageError{err: errors.New("bad flag")}), expected: exitGeneric},
		{name: "context canceled", err: context.Canceled, expected: exitGeneric},
		{name: "not found error", err: fakeManagementError{status: 404}, expected: exitGeneric},
		{name: "rate limit error", err: fakeManagementError{status: 429}, expected: exitGeneric},
		{name: "api error", err: fakeManagementError{status: 500}, expected: exitGeneric},
		{name: "generic error", err: errors.New("boom"), expected: exitGeneric},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.expected, exitCodeForError(test.err))
		})
	}
}

// TestPluginExitCode covers how the exit code of a plugin becomes the exit code of
// the process: a code in 1..255 is passed on unchanged, and a code that the
// operating system would cut to its low byte is mapped so it never becomes 0.
func TestPluginExitCode(t *testing.T) {
	tests := []struct {
		name     string
		code     int
		expected int
	}{
		{name: "one", code: 1, expected: 1},
		{name: "three", code: 3, expected: 3},
		{name: "a code from a shell", code: 127, expected: 127},
		{name: "a signal that ended the plugin", code: 128 + 15, expected: 143},
		{name: "kill", code: 128 + 9, expected: 137},
		{name: "highest code", code: 255, expected: 255},
		{name: "256 would become 0", code: 256, expected: 1},
		{name: "257", code: 257, expected: 2},
		{name: "511", code: 511, expected: 1},
		{name: "510", code: 510, expected: 255},
		{name: "300", code: 300, expected: 45},
		{name: "65537", code: 65537, expected: 2},
		{name: "unknown", code: -1, expected: exitGeneric},
		{name: "negative", code: -2, expected: 253},
		{name: "very negative", code: -255, expected: 255},
		{name: "minus 256", code: -256, expected: 254},
		{name: "zero is not an exit by the plugin", code: 0, expected: exitGeneric},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := pluginError{err: errors.New("exited"), reason: "plugin_exit", exitCode: test.code}

			code, ok := pluginExitCode(err)

			assert.True(t, ok)
			assert.Equal(t, test.expected, code)
			assert.Equal(t, test.expected, exitCodeForError(err))
			assert.NotEqual(t, exitOK, code, "a failure never becomes success")
			assert.GreaterOrEqual(t, code, 1)
			assert.LessOrEqual(t, code, 255)
		})
	}

	t.Run("other errors are not a plugin exit", func(t *testing.T) {
		for _, err := range []error{
			nil,
			errors.New("boom"),
			usageError{err: errors.New("bad flag")},
			pluginError{err: errors.New("slow"), reason: "plugin_timeout", exitCode: 4},
		} {
			code, ok := pluginExitCode(err)

			assert.False(t, ok)
			assert.Zero(t, code)
		}
	})
}

// TestPluginErrorDetailsExitCode checks that a failure of a plugin run that was
// started has the exit code of the process in the details of the JSON error
// envelope: it is what finishWithError returns, so a script that reads the envelope
// and one that reads the shell see the same code. A plugin that exited by itself
// keeps its own code, and the other reasons exit with the generic code of the CLI.
// An interrupt by Ctrl-C ends the process with 130 before an envelope is written,
// see Execute, so the only interrupt that has an envelope is the one by a signal
// that is not Ctrl-C, which exits with the generic code.
func TestPluginErrorDetailsExitCode(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		reason   string
		wantExit int
	}{
		{"the plugin exited", pluginError{err: errors.New("exited"), reason: "plugin_exit", exitCode: 7}, "plugin_exit", 7},
		{"the plugin exited with the highest code", pluginError{err: errors.New("exited"), reason: "plugin_exit", exitCode: 255}, "plugin_exit", 255},
		{"the plugin ran out of time", pluginError{err: errors.New("slow"), reason: "plugin_timeout"}, "plugin_timeout", exitGeneric},
		{"the plugin was interrupted", pluginError{err: errors.New("stopped"), reason: "plugin_interrupted"}, "plugin_interrupted", exitGeneric},
		{"the plugin could not be started", pluginError{err: errors.New("no such file"), reason: "plugin_start_failed"}, "plugin_start_failed", exitGeneric},
		{"the plugin ran out of time, wrapped", fmt.Errorf("wrap: %w", pluginError{err: errors.New("slow"), reason: "plugin_timeout"}), "plugin_timeout", exitGeneric},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			defer func(previous func(error) bool) { reportException = previous }(reportException)
			reportException = func(error) bool { return true }

			var messages strings.Builder

			c := &cli{
				renderer: &display.Renderer{MessageWriter: &messages, ResultWriter: &strings.Builder{}},
				json:     true,
			}

			exit := finishWithError(c, test.err)

			var envelope struct {
				Error struct {
					Reason  string `json:"reason"`
					Details struct {
						ExitCode *int `json:"exitCode"`
					} `json:"details"`
				} `json:"error"`
			}

			require.NoError(t, json.Unmarshal([]byte(messages.String()), &envelope), messages.String())
			assert.Equal(t, test.reason, envelope.Error.Reason)
			assert.Equal(t, test.wantExit, exit, "the code the process exits with")
			require.NotNil(t, envelope.Error.Details.ExitCode, "the code is always in the details")
			assert.Equal(t, exit, *envelope.Error.Details.ExitCode, "the details have the code of the process")
			assert.NotZero(t, *envelope.Error.Details.ExitCode)
		})
	}
}

// TestAgentModeHelpMatchesExitCodes guards the help text against re-introducing
// a granular exit-code contract that exitCodeForError does not honor. Every
// failure collapses to the generic code, so the class lives in the JSON
// envelope's "code" field, not in the exit code.
func TestAgentModeHelpMatchesExitCodes(t *testing.T) {
	for _, class := range []string{"2 usage", "3 auth", "4 validation", "5 not-found", "6 rate-limit", "7 api"} {
		assert.NotContains(t, agentModeHelp, class, "help must not promise a distinct numeric exit code per failure class")
	}

	assert.Contains(t, agentModeHelp, "exits 1", "help should state the coarse failure exit code")
	assert.Contains(t, agentModeHelp, `"code" field`, "help should point the failure class at the JSON envelope")

	for _, class := range []string{"usage", "auth", "validation", "not_found", "conflict", "rate_limit", "api", "plugin"} {
		assert.Contains(t, agentModeHelp, class, "help should list every failure class of the envelope")
	}
}

func TestBuildErrorEnvelope(t *testing.T) {
	t.Run("classifies and carries the HTTP status", func(t *testing.T) {
		envelope := buildErrorEnvelope(fakeManagementError{status: 404, message: "404 Not Found: connection not found"})

		assert.Equal(t, "not_found", envelope.Error.Code)
		assert.Equal(t, "404 Not Found: connection not found", envelope.Error.Message)
		assert.Equal(t, 404, envelope.Error.Status)
	})

	t.Run("omits status for non-API errors", func(t *testing.T) {
		envelope := buildErrorEnvelope(usageError{err: errors.New("unknown flag --foo")})

		assert.Equal(t, "usage", envelope.Error.Code)
		assert.Equal(t, "unknown flag --foo", envelope.Error.Message)
		assert.Zero(t, envelope.Error.Status)
	})

	t.Run("carries the finer reason alongside the coarse code", func(t *testing.T) {
		envelope := buildErrorEnvelope(authError{err: errors.New("expired"), reason: "session_expired"})

		assert.Equal(t, "auth", envelope.Error.Code)
		assert.Equal(t, "session_expired", envelope.Error.Reason)
	})

	t.Run("omits the reason when it is empty", func(t *testing.T) {
		// A nil error yields no reason, so "reason" must be absent from the JSON.
		envelope := display.ErrorEnvelope{Error: display.ErrorBody{Code: "usage", Message: "x"}}

		raw, err := json.Marshal(envelope)
		assert.NoError(t, err)
		assert.NotContains(t, string(raw), "reason")
	})

	t.Run("marshals the reason field when set", func(t *testing.T) {
		envelope := buildErrorEnvelope(fakeManagementError{status: 429, message: "429 Too Many Requests"})

		raw, err := json.Marshal(envelope)
		assert.NoError(t, err)

		var decoded map[string]map[string]interface{}
		assert.NoError(t, json.Unmarshal(raw, &decoded))
		assert.Equal(t, "rate_limited", decoded["error"]["reason"])
	})

	t.Run("carries did-you-mean suggestions as structured details", func(t *testing.T) {
		envelope := buildErrorEnvelope(unknownCommandError{
			token:       "appps",
			parent:      "auth0",
			suggestions: []string{"apps", "apis"},
		})

		assert.Equal(t, "usage", envelope.Error.Code)
		assert.Equal(t, `unknown command "appps" for "auth0"`, envelope.Error.Message)
		assert.JSONEq(t, `{"suggestions":["apps","apis"]}`, string(envelope.Error.Details))
	})

	t.Run("carries the plugin and its exit code as details", func(t *testing.T) {
		envelope := buildErrorEnvelope(pluginError{
			err: errors.New("checkmate 1.0.0 exited with code 7"), reason: "plugin_exit",
			pluginID: "auth0/checkmate", version: "1.0.0", exitCode: 7,
		})

		assert.Equal(t, "plugin", envelope.Error.Code)
		assert.Equal(t, "plugin_exit", envelope.Error.Reason)
		assert.JSONEq(t, `{"pluginId":"auth0/checkmate","version":"1.0.0","exitCode":7}`, string(envelope.Error.Details))
	})

	t.Run("omits details when the unknown command has no suggestions", func(t *testing.T) {
		envelope := buildErrorEnvelope(unknownCommandError{token: "zzz", parent: "auth0"})

		assert.Equal(t, "usage", envelope.Error.Code)
		assert.Nil(t, envelope.Error.Details)
	})

	t.Run("marshals to the documented envelope shape", func(t *testing.T) {
		envelope := buildErrorEnvelope(fakeManagementError{status: 429, message: "429 Too Many Requests"})

		raw, err := json.Marshal(envelope)
		assert.NoError(t, err)

		var decoded map[string]map[string]interface{}
		assert.NoError(t, json.Unmarshal(raw, &decoded))
		assert.Equal(t, "rate_limit", decoded["error"]["code"])
		assert.Equal(t, "429 Too Many Requests", decoded["error"]["message"])
		assert.Equal(t, float64(429), decoded["error"]["status"])
	})
}

func TestUsageErrorDetails(t *testing.T) {
	inner := validationError{err: errors.New("inner"), details: json.RawMessage(`{"inner":true}`)}

	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "no details", err: usageError{err: errors.New("bad flag")}},
		{name: "details", err: usageError{err: errors.New("bad flag"), details: json.RawMessage(`{"flags":["--api"]}`)}, want: `{"flags":["--api"]}`},
		{name: "own details win over the wrapped ones", err: usageError{err: inner, details: json.RawMessage(`{"own":true}`)}, want: `{"own":true}`},
		{name: "wrapped details are kept", err: usageError{err: inner}, want: `{"inner":true}`},
		{name: "wrapped without details", err: usageError{err: validationError{err: errors.New("inner")}}},
		{name: "wrapped by fmt.Errorf", err: fmt.Errorf("outer: %w", usageError{err: errors.New("bad flag"), details: json.RawMessage(`{"a":1}`)}), want: `{"a":1}`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			details := errorDetails(test.err)

			if test.want == "" {
				assert.Nil(t, details)

				return
			}

			assert.JSONEq(t, test.want, string(details))
		})
	}

	t.Run("the envelope carries the details and the reason", func(t *testing.T) {
		envelope := buildErrorEnvelope(usageError{
			err:     errors.New("missing required flags: --api"),
			details: json.RawMessage(`{"flags":[{"flag":"--api"}]}`),
			reason:  "missing_required_flags",
		})

		assert.Equal(t, "usage", envelope.Error.Code)
		assert.Equal(t, "missing_required_flags", envelope.Error.Reason)
		assert.JSONEq(t, `{"flags":[{"flag":"--api"}]}`, string(envelope.Error.Details))
	})
}
