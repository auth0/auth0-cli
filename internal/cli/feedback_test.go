package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/buildinfo"
	"github.com/auth0/auth0-cli/internal/display"
)

func feedbackTestRoot() *cobra.Command {
	root := &cobra.Command{Use: "auth0"}
	apps := &cobra.Command{Use: "apps"}
	apps.AddCommand(&cobra.Command{Use: "create", Run: func(*cobra.Command, []string) {}})
	apps.AddCommand(&cobra.Command{Use: "show", Run: func(*cobra.Command, []string) {}})
	root.AddCommand(apps)
	root.AddCommand(&cobra.Command{Use: "feedback", Run: func(*cobra.Command, []string) {}})
	return root
}

// enableAnalytics makes analytics.ShouldTrack true for the test (it is off for debug builds).
func enableAnalytics(t *testing.T) {
	t.Helper()
	original := buildinfo.Version
	buildinfo.Version = "1.0.0-test"
	t.Setenv("AUTH0_CLI_ANALYTICS", "")
	t.Cleanup(func() { buildinfo.Version = original })
}

func validFeedbackInputs() feedbackInputs {
	return feedbackInputs{Kind: "bug", Message: "apps create rejected a valid callbacks array"}
}

func TestBuildFeedbackValidation(t *testing.T) {
	tests := []struct {
		name       string
		mutate     func(*feedbackInputs)
		wantReason string
	}{
		{name: "missing kind", mutate: func(i *feedbackInputs) { i.Kind = "" }, wantReason: "invalid_kind"},
		{name: "unknown kind", mutate: func(i *feedbackInputs) { i.Kind = "rant" }, wantReason: "invalid_kind"},
		{name: "message too short", mutate: func(i *feedbackInputs) { i.Message = "bad" }, wantReason: "invalid_message"},
		{name: "message too long", mutate: func(i *feedbackInputs) { i.Message = strings.Repeat("a ", 600) }, wantReason: "invalid_message"},
		{name: "unknown impact", mutate: func(i *feedbackInputs) { i.Impact = "catastrophic" }, wantReason: "invalid_impact"},
		{name: "unknown trigger", mutate: func(i *feedbackInputs) { i.Trigger = "cron" }, wantReason: "invalid_trigger"},
		{name: "unknown error code", mutate: func(i *feedbackInputs) { i.ErrorCode = "kaboom" }, wantReason: "invalid_error_code"},
		{name: "free-text error reason", mutate: func(i *feedbackInputs) { i.ErrorReason = "user jane@x.com failed" }, wantReason: "invalid_error_reason"},
		{name: "unknown command", mutate: func(i *feedbackInputs) { i.Command = "widgets explode" }, wantReason: "unknown_command"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			inputs := validFeedbackInputs()
			test.mutate(&inputs)

			_, err := buildFeedback(feedbackTestRoot(), inputs)

			require.Error(t, err)
			assert.Equal(t, "usage", errorClass(err))
			assert.Equal(t, test.wantReason, errorReason(err))
		})
	}
}

func TestBuildFeedbackNormalizesStructuredFields(t *testing.T) {
	result, err := buildFeedback(feedbackTestRoot(), feedbackInputs{
		Kind:        " Bug ",
		Impact:      "BLOCKED",
		ErrorCode:   "Validation",
		ErrorReason: "local_validation",
		Command:     "auth0 apps create --name jane@example.com",
		Message:     "  create failed for jane@example.com  ",
	})

	require.NoError(t, err)
	assert.Equal(t, "bug", result.Kind)
	assert.Equal(t, "blocked", result.Impact)
	assert.Equal(t, "manual", result.Trigger)
	assert.Equal(t, "validation", result.ErrorCode)
	assert.Equal(t, "local_validation", result.ErrorReason)
	assert.Equal(t, "auth0 apps create", result.Command, "flags and their values must be dropped")
	assert.Equal(t, "create failed for [REDACTED_EMAIL]", result.Message)
	assert.Equal(t, map[string]int{"email": 1}, result.Redactions)
	assert.Equal(t, feedbackSchemaVersion, result.SchemaVersion)

	skillResult, err := buildFeedback(feedbackTestRoot(), feedbackInputs{Kind: "docs", Trigger: "skill", Message: "skill guidance was out of date"})
	require.NoError(t, err)
	assert.Equal(t, "skill", skillResult.Trigger)
	assert.NotEmpty(t, result.ID)
}

func TestCanonicalFeedbackCommand(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{input: "", want: ""},
		{input: "apps create", want: "auth0 apps create"},
		{input: "auth0 apps create", want: "auth0 apps create"},
		{input: "apps show 9gUw2NaTqcM3eIlSw7Rj5XqbJpQh7a1K", want: "auth0 apps show"},
		{input: "apps", want: "auth0 apps"},
	}

	for _, test := range tests {
		t.Run(test.input, func(t *testing.T) {
			got, err := canonicalFeedbackCommand(feedbackTestRoot(), test.input)
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestFeedbackPropertiesAreDenseAndStructured(t *testing.T) {
	result, err := buildFeedback(feedbackTestRoot(), validFeedbackInputs())
	require.NoError(t, err)

	result.Tenant = "acme.us.auth0.com"
	props := feedbackProperties(&cli{tenant: "acme.us.auth0.com"}, result)

	for _, key := range []string{
		"feedback_schema_version", "feedback_id", "feedback_kind", "feedback_impact",
		"feedback_trigger", "feedback_command", "feedback_error_code", "feedback_error_reason",
		"feedback_message", "feedback_message_length", "feedback_truncated", "feedback_redacted",
		"feedback_redaction_count", "feedback_redactions", "agent_client", "ci", "interactive", "tenant",
	} {
		assert.NotEmpty(t, props[key], "property %q must always be set so the Snowflake column is dense", key)
	}

	assert.Equal(t, "none", props["feedback_impact"])
	assert.Equal(t, "none", props["feedback_command"])
	assert.Equal(t, "false", props["feedback_redacted"])
	assert.Equal(t, "0", props["feedback_redaction_count"])
	assert.Equal(t, "acme.us.auth0.com", props["tenant"], "feedback must be attributed to the authenticated tenant")
}

func TestFeedbackHintFor(t *testing.T) {
	enableAnalytics(t)

	t.Run("builds a ready-to-run command from the failure", func(t *testing.T) {
		err := validationError{err: errors.New("bad payload"), reason: "local_validation"}

		hint := feedbackHintFor("auth0 apps create", err)

		assert.Equal(t, `auth0 feedback --kind bug --trigger error --command "apps create" `+
			`--error-code validation --error-reason local_validation `+
			`--message "<what you tried, what you expected, what happened; no secrets or personal data>"`, hint)
	})

	t.Run("hint parses back through the command's own validation", func(t *testing.T) {
		hint := feedbackHintFor("auth0 apps create", validationError{err: errors.New("bad"), reason: "local_validation"})
		assert.Contains(t, hint, "--trigger error")

		_, err := buildFeedback(feedbackTestRoot(), feedbackInputs{
			Kind: "bug", Trigger: "error", Command: "apps create", ErrorCode: "validation",
			ErrorReason: "local_validation", Message: "filled in by the agent",
		})
		assert.NoError(t, err)
	})

	t.Run("no hint for feedback's own failures", func(t *testing.T) {
		assert.Empty(t, feedbackHintFor("auth0 feedback", errors.New("x")))
	})

	t.Run("no hint when analytics is off", func(t *testing.T) {
		t.Setenv("AUTH0_CLI_ANALYTICS", "false")
		assert.Empty(t, feedbackHintFor("auth0 apps create", errors.New("x")))
	})

	t.Run("no hint when the failure means there is no valid login", func(t *testing.T) {
		assert.Empty(t, feedbackHintFor("auth0 apps list", authError{err: errors.New("x"), reason: "not_logged_in"}))
	})

	t.Run("hint for a 403 from the API, which has a valid login", func(t *testing.T) {
		assert.NotEmpty(t, feedbackHintFor("auth0 apps list", authError{err: errors.New("x"), reason: "forbidden"}))
	})

	t.Run("no hint without an error", func(t *testing.T) {
		assert.Empty(t, feedbackHintFor("auth0 apps create", nil))
	})
}

func TestErrorEnvelopeCarriesFeedbackHint(t *testing.T) {
	enableAnalytics(t)

	var stderr bytes.Buffer
	renderer := &display.Renderer{MessageWriter: &stderr}

	envelope := buildErrorEnvelope(errors.New("boom"))
	envelope.Error.Feedback = feedbackHintFor("auth0 apps create", errors.New("boom"))
	renderer.ErrorJSON(envelope)

	var decoded map[string]map[string]interface{}
	require.NoError(t, json.Unmarshal(stderr.Bytes(), &decoded))
	assert.Equal(t, "unknown", decoded["error"]["code"])
	assert.Contains(t, decoded["error"]["feedback"], "auth0 feedback --kind bug --trigger error")
}

func TestFeedbackDryRunSendsNothing(t *testing.T) {
	var stdout bytes.Buffer
	c := &cli{tenant: "acme.us.auth0.com", renderer: &display.Renderer{
		MessageWriter: &bytes.Buffer{},
		ResultWriter:  &stdout,
		Format:        display.OutputFormatJSON,
	}}

	root := feedbackTestRoot()
	inputs := validFeedbackInputs()
	inputs.Message = "token eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJ4In0.c2lnbmF0dXJl leaked"
	inputs.DryRun = true

	// The tracker is nil: a dry run must never reach it.
	require.NoError(t, runFeedback(t.Context(), c, root, inputs))

	var got feedbackResult
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &got))
	assert.Equal(t, "dry_run", got.Status)
	assert.Equal(t, "token [REDACTED_JWT] leaked", got.Message)
	assert.Equal(t, 1, got.Redactions["jwt"])
	assert.Equal(t, "acme.us.auth0.com", got.Tenant, "the preview shows which tenant the feedback is attributed to")
}

func TestFeedbackRequiresAuthentication(t *testing.T) {
	assert.True(t, commandRequiresAuthentication("auth0 feedback"), "anonymous feedback is not accepted")

	t.Run("refuses to build or send without a tenant", func(t *testing.T) {
		c := &cli{renderer: &display.Renderer{MessageWriter: &bytes.Buffer{}, ResultWriter: &bytes.Buffer{}}}
		inputs := validFeedbackInputs()
		inputs.DryRun = true

		err := runFeedback(t.Context(), c, feedbackTestRoot(), inputs)

		require.Error(t, err)
		assert.Equal(t, "auth", errorClass(err))
		assert.Equal(t, "not_logged_in", errorReason(err))
	})
}

func TestFeedbackIdentity(t *testing.T) {
	c := &cli{tenant: "acme.us.auth0.com"}
	c.Config.InstallID = "install-123"
	assert.Equal(t, "install-123", feedbackIdentity(c))

	// Env auth mode never reads the config, so there is no install ID to reuse.
	t.Setenv(authModeEnvVar, authModeEnv)
	envAuth := &cli{tenant: "acme.us.auth0.com"}
	assert.Equal(t, "tenant:acme.us.auth0.com", feedbackIdentity(envAuth))
}

func TestAgentModeHelpMentionsFeedback(t *testing.T) {
	assert.Contains(t, agentModeHelp, "auth0 feedback")
	assert.Contains(t, rootLong, "auth0 feedback")
}
