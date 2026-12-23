package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"

	"github.com/auth0/go-auth0/management"
	"github.com/auth0/go-auth0/v3/management/core"

	"github.com/auth0/auth0-cli/internal/config"
	"github.com/auth0/auth0-cli/internal/display"
	"github.com/auth0/auth0-cli/internal/plugins/proxy"
)

// The machine-readable failure class (usage, auth, not_found, ...) Is carried by
// the JSON error envelope in agent/JSON mode (see buildErrorEnvelope), not by the
// exit code, so scripts that only check "0 vs non-zero" keep working.
const (
	exitOK          = 0
	exitGeneric     = 1
	exitInterrupted = 130
)

// usageError wraps a command-usage failure (bad flag, unknown flag) so it
// classifies as "usage" in the JSON error envelope. Flag parse errors are wrapped
// via cobra's FlagErrorFunc; see buildRootCmd. The optional reason carries a
// finer sub-classification (see errorReason) that is surfaced in analytics and
// the envelope's "reason" field; an empty reason falls back to a class default.
// When details is set it carries structured context, such as the flags that are
// missing, into the envelope's "details" field via the errorDetailer interface.
type usageError struct {
	err     error
	details json.RawMessage
	reason  string
}

func (e usageError) Error() string { return e.err.Error() }

func (e usageError) Unwrap() error { return e.err }

// ErrorDetails returns the details of the error. Without any, it falls back to the
// ones of the error it wraps, so an error that wraps a detailer keeps its details.
func (e usageError) ErrorDetails() json.RawMessage {
	if e.details != nil {
		return e.details
	}

	return errorDetails(e.err)
}

// unknownCommandError is the usage failure for a mistyped command or subcommand
// (for example `auth0 appps` or `auth0 apps shoe`). Its Error() stays a single
// line so the JSON error envelope keeps a clean, machine-parseable message, while
// the "did you mean" suggestions are carried separately so the human renderer can
// show a hint block without polluting the agent-facing message. It unwraps to a
// usageError so it classifies as "usage" for the envelope, exit code and analytics.
type unknownCommandError struct {
	token       string
	parent      string
	suggestions []string
	also        error // A flag error that was found alongside the unknown command.
}

func (e unknownCommandError) Error() string {
	if e.also != nil {
		return fmt.Sprintf("unknown command %q for %q (also: %s)", e.token, e.parent, e.also)
	}

	return fmt.Sprintf("unknown command %q for %q", e.token, e.parent)
}

func (e unknownCommandError) Unwrap() error { return usageError{err: errors.New(e.Error())} }

// authError wraps an authentication/authorization setup failure (expired token
// in --no-input mode, corrupted token, failed credential refresh) so it
// classifies as "auth" in the JSON error envelope, letting agents detect "must
// re-authenticate" from the code alone instead of scraping the message. The
// optional reason carries a finer sub-classification (see errorReason).
type authError struct {
	err    error
	reason string
}

func (e authError) Error() string { return e.err.Error() }

func (e authError) Unwrap() error { return e.err }

// validationError wraps a client-side input failure (unreadable/malformed JSON,
// local schema validation, invalid flag values) so it classifies as "validation"
// in the JSON error envelope before any API call is made, matching the class a
// server-side 400/422 would produce. When details is set it carries the
// field-level failures into the JSON error envelope's "details" field via the
// errorDetailer interface. The optional reason carries a finer sub-classification
// (see errorReason).
type validationError struct {
	err     error
	details json.RawMessage
	reason  string
}

func (e validationError) Error() string { return e.err.Error() }

func (e validationError) Unwrap() error { return e.err }

func (e validationError) ErrorDetails() json.RawMessage { return e.details }

// pluginError is a failure of a plugin run: the plugin exited with a non-zero
// code, ran out of time, was interrupted, or could not be started. It classifies
// as "plugin" in the JSON error envelope and carries which plugin it was and the
// exit code of the process in the envelope's "details" (the plugin's own code when
// it exited by itself, otherwise the code the CLI exits with), so a script can tell
// the failure of a plugin from a failure of the CLI. A plugin that exited by itself
// ends the process with its own exit code, see exitCodeForError.
type pluginError struct {
	err      error
	reason   string
	pluginID string
	version  string

	// ExitCode is the code the plugin exited with, or zero when it did not exit by
	// itself.
	exitCode int

	// ProcessCode is the code the process exits with when exitCodeForError does not
	// decide it, which is the case after Ctrl-C, or zero.
	processCode int

	// DeniedCalls are the calls that the proxy denied or Auth0 refused during the
	// run. It is nil when no proxy ran, and then the details have no list of
	// denied calls. It is not nil, though maybe empty, for a run that was started.
	deniedCalls []proxy.DeniedCall
}

func (e pluginError) Error() string { return e.err.Error() }

func (e pluginError) Unwrap() error { return e.err }

func (e pluginError) ErrorDetails() json.RawMessage {
	var denied *[]proxy.DeniedCall
	if e.deniedCalls != nil {
		denied = &e.deniedCalls
	}

	// The exit code of the plugin is its own. For any other failure of a run that
	// was started it is the code the process exits with, so a script reading the
	// envelope sees the same code the shell does.
	code := e.exitCode
	if e.reason != "plugin_exit" {
		code = cmp.Or(e.processCode, exitCodeForError(e))
	}

	details, err := json.Marshal(struct {
		PluginID    string              `json:"pluginId"`
		Version     string              `json:"version"`
		ExitCode    int                 `json:"exitCode,omitempty"`
		DeniedCalls *[]proxy.DeniedCall `json:"deniedCalls,omitempty"`
	}{e.pluginID, e.version, code, denied})
	if err != nil {
		return nil
	}

	return details
}

// pluginNotInstalledError is the failure of a command that is not a command of
// the CLI but is the name of a plugin in the registry. It tells how to install the
// plugin. It classifies as "not_found", with the reason "plugin_not_installed",
// and carries the plugin and the install command in the envelope's "details".
type pluginNotInstalledError struct {
	// The ID of the plugin, such as auth0/checkmate, the part of it that is typed
	// as a command, and the command that installs it.
	id      string
	name    string
	command string
}

// installCommand is the command that installs the plugin.
func (e pluginNotInstalledError) installCommand() string {
	return e.command
}

func (e pluginNotInstalledError) Error() string {
	return fmt.Sprintf("Plugin %q is available. Install it with: %s", e.name, e.installCommand())
}

func (e pluginNotInstalledError) ErrorDetails() json.RawMessage {
	details, err := json.Marshal(struct {
		PluginID       string `json:"pluginId"`
		InstallCommand string `json:"installCommand"`
	}{e.id, e.installCommand()})
	if err != nil {
		return nil
	}

	return details
}

// errorClass returns a stable, machine-readable classification for an error. It
// is the single source of truth shared by exit-code mapping, the JSON error
// envelope, and analytics tracking.
func errorClass(err error) string {
	if err == nil {
		return "none"
	}

	var usageErr usageError
	if errors.As(err, &usageErr) {
		return "usage"
	}

	var authErr authError
	if errors.As(err, &authErr) {
		return "auth"
	}

	var validationErr validationError
	if errors.As(err, &validationErr) {
		return "validation"
	}

	var pluginErr pluginError
	if errors.As(err, &pluginErr) {
		return "plugin"
	}

	var notInstalledErr pluginNotInstalledError
	if errors.As(err, &notInstalledErr) {
		return "not_found"
	}

	if errors.Is(err, config.ErrInvalidToken) ||
		errors.Is(err, config.ErrMalformedToken) ||
		errors.Is(err, config.ErrStoredTokenUnavailable) ||
		errors.Is(err, config.ErrNoAuthenticatedTenants) ||
		errors.Is(err, config.ErrConfigNotWritable) ||
		errors.Is(err, config.ErrConfigFileMissing) {
		return "auth"
	}

	var missingScopesErr config.ErrTokenMissingRequiredScopes
	if errors.As(err, &missingScopesErr) {
		return "auth"
	}

	if status, ok := managementHTTPStatus(err); ok {
		return errorClassForHTTPStatus(status)
	}

	if isNetworkError(err) {
		return "network"
	}

	return "unknown"
}

// errorReason returns a finer sub-classification that lives alongside the coarse,
// stable errorClass. Where errorClass answers "what kind of failure", errorReason
// answers "why", walking the same ladder in the same order so the two never
// disagree. It is additive metadata (analytics error_reason, envelope "reason")
// and, unlike errorClass, is free to grow new values over time.
func errorReason(err error) string {
	if err == nil {
		return "none"
	}

	var usageErr usageError
	if errors.As(err, &usageErr) {
		if usageErr.reason != "" {
			return usageErr.reason
		}
		return "flag_parse"
	}

	// A tagged authError with an explicit reason always wins over the sentinel
	// defaults below, since the call site knows the specific cause.
	var authErr authError
	if errors.As(err, &authErr) && authErr.reason != "" {
		return authErr.reason
	}

	// Auth sentinels also classify as "auth" in errorClass; keep the same order.
	switch {
	case errors.Is(err, config.ErrNoAuthenticatedTenants):
		return "not_logged_in"
	case errors.Is(err, config.ErrConfigFileMissing):
		return "no_config"
	case errors.Is(err, config.ErrConfigNotWritable):
		return "config_not_writable"
	case errors.Is(err, config.ErrInvalidToken):
		return "session_expired"
	case errors.Is(err, config.ErrStoredTokenUnavailable):
		return "stored_token_unavailable"
	case errors.Is(err, config.ErrMalformedToken):
		return "token_malformed"
	}

	var missingScopesErr config.ErrTokenMissingRequiredScopes
	if errors.As(err, &missingScopesErr) {
		return "missing_scopes"
	}

	// A tagged authError with no explicit reason still classifies as auth.
	if errors.As(err, &authErr) {
		return "auth_failed"
	}

	var validationErr validationError
	if errors.As(err, &validationErr) {
		if validationErr.reason != "" {
			return validationErr.reason
		}
		return "local_validation"
	}

	var pluginErr pluginError
	if errors.As(err, &pluginErr) {
		return pluginErr.reason
	}

	var notInstalledErr pluginNotInstalledError
	if errors.As(err, &notInstalledErr) {
		return "plugin_not_installed"
	}

	if status, ok := managementHTTPStatus(err); ok {
		return reasonForHTTPStatus(status)
	}

	if isNetworkError(err) {
		return "transport"
	}

	return "unclassified"
}

// isNetworkError reports whether an error is a transport-level failure (DNS,
// dial, TLS, read/write) or a request timeout, so it classifies as "network"
// rather than the "unknown" fallthrough. A context cancellation (Ctrl-C) is
// deliberately excluded: that is user interruption, handled by the signal path.
func isNetworkError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}

	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}

	var urlErr *url.Error
	return errors.As(err, &urlErr)
}

// exitCodeForError maps an error onto its process exit code. Every failure
// collapses to the generic code so the CLI stays backwards compatible with
// scripts that treat any non-zero exit as failure; the granular failure class is
// still available to agents via the JSON error envelope (see buildErrorEnvelope).
// Interruption (Ctrl-C) exits 130 and is handled separately in the signal path.
//
// The one exception is a plugin that exited with a non-zero code by itself (reason
// "plugin_exit"): the process exits with that code, see pluginExitCode. A plugin
// that timed out, was interrupted or could not be started is a failure of the CLI
// and keeps the generic code.
func exitCodeForError(err error) int {
	if err == nil {
		return exitOK
	}

	if code, ok := pluginExitCode(err); ok {
		return code
	}

	return exitGeneric
}

// pluginExitCode returns the process exit code for an error that wraps the
// non-zero exit of a plugin, and false for any other error. The code of the plugin
// is passed on unchanged when it is in 1..255, which includes 128 plus the signal
// number that the runner reports for a plugin that a signal ended. A code outside
// that range (above 255, or negative as Windows can report it) would be cut to its
// low byte by the operating system and could become 0, so it is mapped into 1..255
// with ((code-1) mod 255)+1, and a failure never turns into success. A code that
// the runner could not tell (0 or -1) exits with the generic code.
func pluginExitCode(err error) (int, bool) {
	var failed pluginError
	if !errors.As(err, &failed) || failed.reason != "plugin_exit" {
		return 0, false
	}

	switch code := failed.exitCode; {
	case code >= 1 && code <= 255:
		return code, true
	case code == 0 || code == -1:
		return exitGeneric, true
	default:
		return ((code-1)%255+255)%255 + 1, true
	}
}

// errorDetailer lets an error contribute structured details (e.g. field-level
// validation errors) to the JSON error envelope's "details" field.
type errorDetailer interface {
	ErrorDetails() json.RawMessage
}

// errorDetails extracts structured details from an error chain, if any error in
// it implements errorDetailer.
func errorDetails(err error) json.RawMessage {
	var detailer errorDetailer
	if errors.As(err, &detailer) {
		return detailer.ErrorDetails()
	}

	return nil
}

// errorHTTPStatus returns the HTTP status carried by an error, if any.
func errorHTTPStatus(err error) int {
	if status, ok := managementHTTPStatus(err); ok {
		return status
	}

	return 0
}

// buildErrorEnvelope assembles the machine-readable error emitted on stderr in
// JSON/agent mode.
func buildErrorEnvelope(err error) display.ErrorEnvelope {
	body := display.ErrorBody{
		Code:    errorClass(err),
		Reason:  errorReason(err),
		Message: err.Error(),
		Status:  errorHTTPStatus(err),
		Details: errorDetails(err),
	}

	// For a mistyped command, carry the "did you mean" candidates as structured
	// details so an agent gets the same hint the human renderer prints, without
	// having to parse it out of the message. Only fill this in when no error in
	// the chain already contributed richer details via errorDetailer.
	if body.Details == nil {
		var unknownCmd unknownCommandError
		if errors.As(err, &unknownCmd) && len(unknownCmd.suggestions) > 0 {
			if raw, marshalErr := json.Marshal(map[string]interface{}{"suggestions": unknownCmd.suggestions}); marshalErr == nil {
				body.Details = raw
			}
		}
	}

	return display.ErrorEnvelope{Error: body}
}

// managementHTTPStatus extracts the HTTP status from a go-auth0 management API
// error anywhere in the error chain, supporting both the v1 (management.Error)
// and v3 (*core.APIError) SDK error types.
func managementHTTPStatus(err error) (int, bool) {
	var v1 management.Error
	if errors.As(err, &v1) {
		return v1.Status(), true
	}

	var v3 *core.APIError
	if errors.As(err, &v3) {
		return v3.StatusCode, true
	}

	return 0, false
}

// errorClassForHTTPStatus maps an HTTP status onto a coarse failure class.
func errorClassForHTTPStatus(status int) string {
	switch {
	case status == 401 || status == 403:
		return "auth"
	case status == 400 || status == 422 || status == 410 || status == 415:
		return "validation"
	case status == 404:
		return "not_found"
	case status == 409:
		return "conflict"
	case status == 429:
		return "rate_limit"
	case status >= 500:
		return "api"
	default:
		return "unknown"
	}
}

// reasonForHTTPStatus maps an HTTP status onto the finer errorReason value that
// accompanies the coarse class from errorClassForHTTPStatus.
func reasonForHTTPStatus(status int) string {
	switch status {
	case 401:
		return "unauthorized"
	case 403:
		return "forbidden"
	case 400, 422:
		return "invalid_request"
	case 404:
		return "not_found"
	case 409:
		return "conflict"
	case 410:
		return "gone"
	case 415:
		return "unsupported_media_type"
	case 429:
		return "rate_limited"
	default:
		// Any 5xx, and any other unexpected status carried by an API error, is a
		// server-side failure from the caller's point of view.
		return "server_error"
	}
}
