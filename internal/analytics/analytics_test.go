package analytics

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/auth0/auth0-cli/internal/buildinfo"
)

func TestGenerateEventName(t *testing.T) {
	t.Run("generates from root command run", func(t *testing.T) {
		want := "CLI - Auth0 - Action"
		got := generateEventName("auth0", "Action")
		assert.Equal(t, want, got)
	})

	t.Run("generates from top-level command run", func(t *testing.T) {
		want := "CLI - Auth0 - Apps - Action"
		got := generateEventName("auth0 apps", "Action")
		assert.Equal(t, want, got)
	})

	t.Run("generates from subcommand run", func(t *testing.T) {
		want := "CLI - Apps - List - Action"
		got := generateEventName("auth0 apps list", "Action")
		assert.Equal(t, want, got)
	})

	t.Run("generates from deep subcommand run", func(t *testing.T) {
		want := "CLI - Apis - Scopes List - Action"
		got := generateEventName("auth0 apis scopes list", "Action")
		assert.Equal(t, want, got)
	})
}

func TestGenerateRunEventName(t *testing.T) {
	t.Run("generates from root command", func(t *testing.T) {
		want := "CLI - Auth0 - Run"
		got := generateRunEventName("auth0")
		assert.Equal(t, want, got)
	})

	t.Run("generates from top-level command", func(t *testing.T) {
		want := "CLI - Auth0 - Apps - Run"
		got := generateRunEventName("auth0 apps")
		assert.Equal(t, want, got)
	})

	t.Run("generates from subcommand", func(t *testing.T) {
		want := "CLI - Apps - List - Run"
		got := generateRunEventName("auth0 apps list")
		assert.Equal(t, want, got)
	})
}

func TestNewEvent(t *testing.T) {
	t.Run("creates a new event instance", func(t *testing.T) {
		event := newEvent("event", "id", nil)
		// Assert that the interval between the event timestamp and now is within 1 second.
		assert.WithinDuration(t, time.Now(), time.Unix(0, event.Timestamp*int64(1000000)), 1*time.Second)
		assert.Equal(t, event.App, appID)
		assert.Equal(t, event.Event, "event")
		assert.Equal(t, event.ID, "id")
		assert.Equal(t, event.Properties[osKey], runtime.GOOS)
		assert.Equal(t, event.Properties[archKey], runtime.GOARCH)
	})

	t.Run("merges extra properties", func(t *testing.T) {
		event := newEvent("event", "id", map[string]string{"success": "false", "error_class": "auth"})
		assert.Equal(t, "false", event.Properties["success"])
		assert.Equal(t, "auth", event.Properties["error_class"])
		assert.Equal(t, runtime.GOOS, event.Properties[osKey])
	})
}

func TestSubmitFeedback(t *testing.T) {
	original := buildinfo.Version
	buildinfo.Version = "1.0.0-test"
	t.Cleanup(func() { buildinfo.Version = original })
	t.Setenv("AUTH0_CLI_ANALYTICS", "")

	t.Run("sends one synchronous feedback event", func(t *testing.T) {
		var got event
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&got))
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		tracker := &Tracker{endpoint: server.URL}
		err := tracker.SubmitFeedback(context.Background(), "install-id", map[string]string{"feedback_kind": "bug"})

		assert.NoError(t, err)
		assert.Equal(t, "CLI - Auth0 - Feedback - Submitted", got.Event)
		assert.Equal(t, "install-id", got.ID)
		assert.Equal(t, "bug", got.Properties["feedback_kind"])
		assert.Equal(t, "1.0.0-test", got.Properties["version"])
	})

	t.Run("reports a rejected event", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
		}))
		defer server.Close()

		tracker := &Tracker{endpoint: server.URL}
		err := tracker.SubmitFeedback(context.Background(), "install-id", nil)

		assert.ErrorContains(t, err, "unexpected status 400")
	})

	t.Run("honors the analytics opt-out", func(t *testing.T) {
		t.Setenv("AUTH0_CLI_ANALYTICS", "false")

		err := NewTracker().SubmitFeedback(context.Background(), "install-id", nil)

		assert.ErrorIs(t, err, ErrFeedbackDisabled)
	})
}
