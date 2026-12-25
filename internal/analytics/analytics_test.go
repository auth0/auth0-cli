package analytics

import (
	"context"
	"errors"
	"net/http"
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

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestTrackerWait(t *testing.T) {
	tests := []struct {
		name      string
		transport roundTripperFunc
	}{
		{
			name: "returns once the event is sent",
			transport: func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
			},
		},
		{
			name: "returns once the event fails to send",
			transport: func(*http.Request) (*http.Response, error) {
				return nil, errors.New("connection refused")
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("AUTH0_CLI_ANALYTICS", "true")

			originalVersion, originalTransport := buildinfo.Version, http.DefaultTransport
			t.Cleanup(func() {
				buildinfo.Version, http.DefaultTransport = originalVersion, originalTransport
			})
			buildinfo.Version, http.DefaultTransport = "1.0.0", test.transport

			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()

			tracker := NewTracker()
			tracker.TrackCommandRun("auth0 apps list", "id", nil)
			tracker.Wait(ctx)

			assert.NoError(t, ctx.Err(), "Wait should return before its context expires")
		})
	}
}
