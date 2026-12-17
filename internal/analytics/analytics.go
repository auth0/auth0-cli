package analytics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"github.com/auth0/auth0-cli/internal/buildinfo"
)

const (
	eventNamePrefix   = "CLI"
	analyticsEndpoint = "https://heapanalytics.com/api/track"
	appID             = "1279799279"
	versionKey        = "version"
	osKey             = "os"
	archKey           = "arch"
)

// ErrFeedbackDisabled is returned by SubmitFeedback when analytics is turned off
// (AUTH0_CLI_ANALYTICS=false) or the binary is a debug build.
var ErrFeedbackDisabled = errors.New("feedback is disabled")

type Tracker struct {
	wg sync.WaitGroup

	// The endpoint and client are overridable in tests; zero values use the Heap defaults.
	endpoint string
	client   *http.Client
}

type event struct {
	App        string            `json:"app_id"`
	ID         string            `json:"identity"`
	Event      string            `json:"event"`
	Timestamp  int64             `json:"timestamp"`
	Properties map[string]string `json:"properties"`
}

func NewTracker() *Tracker {
	return &Tracker{}
}

func (t *Tracker) TrackFirstLogin(id string, loginType string, properties map[string]string) {
	eventName := fmt.Sprintf("%s - Auth0 - First Login", eventNamePrefix)
	t.track(eventName, id, properties)

	eventName = fmt.Sprintf("%s - Auth0 - First Login - %s", eventNamePrefix, loginType)
	t.track(eventName, id, properties)
}

func (t *Tracker) TrackCommandRun(commandPath string, id string, properties map[string]string) {
	eventName := generateRunEventName(commandPath)
	t.track(eventName, id, properties)
}

// SubmitFeedback sends a single feedback event synchronously and reports whether
// Heap accepted it. Unlike the fire-and-forget command events, the caller (often
// an agent) needs to know the feedback actually landed. Callers must redact the
// properties before calling; this method sends them as-is.
func (t *Tracker) SubmitFeedback(ctx context.Context, id string, properties map[string]string) error {
	if !ShouldTrack() {
		return ErrFeedbackDisabled
	}

	eventName := generateEventName("auth0 feedback", "Submitted")
	jsonEvent, err := json.Marshal(newEvent(eventName, id, properties))
	if err != nil {
		return fmt.Errorf("failed to encode feedback: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpointURL(), bytes.NewBuffer(jsonEvent))
	if err != nil {
		return fmt.Errorf("failed to build feedback request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := t.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("failed to send feedback: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("failed to send feedback: unexpected status %d", resp.StatusCode)
	}

	return nil
}

func (t *Tracker) endpointURL() string {
	if t.endpoint != "" {
		return t.endpoint
	}
	return analyticsEndpoint
}

func (t *Tracker) httpClient() *http.Client {
	if t.client != nil {
		return t.client
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (t *Tracker) Wait(ctx context.Context) {
	ch := make(chan struct{})

	go func() {
		t.wg.Wait()
		close(ch)
	}()

	select {
	case <-ch: // Waitgroup is done.
		return
	case <-ctx.Done():
		return
	}
}

func (t *Tracker) track(eventName string, id string, properties map[string]string) {
	if !ShouldTrack() {
		return
	}

	event := newEvent(eventName, id, properties)

	t.wg.Add(1)
	go t.sendEvent(event)
}

func (t *Tracker) sendEvent(event *event) {
	jsonEvent, err := json.Marshal(event)
	if err != nil {
		return
	}

	req, err := http.NewRequest("POST", analyticsEndpoint, bytes.NewBuffer(jsonEvent))
	if err != nil {
		return
	}

	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		println(err.Error())
		return
	}

	// Defers execute in LIFO order.
	defer t.wg.Done()
	defer func() {
		_ = resp.Body.Close()
	}()
}

func newEvent(eventName string, id string, properties map[string]string) *event {
	eventProperties := map[string]string{
		versionKey: buildinfo.Version,
		osKey:      runtime.GOOS,
		archKey:    runtime.GOARCH,
	}

	for k, v := range properties {
		eventProperties[k] = v
	}

	return &event{
		App:        appID,
		ID:         id,
		Event:      eventName,
		Timestamp:  timestamp(),
		Properties: eventProperties,
	}
}

func generateRunEventName(command string) string {
	return generateEventName(command, "Run")
}

func generateEventName(command string, action string) string {
	commands := strings.Split(command, " ")
	for i := range commands {
		commands[i] = cases.Title(language.English).String(commands[i])
	}

	switch length := len(commands); {
	case length == 1: // The root command.
		return fmt.Sprintf("%s - %s - %s", eventNamePrefix, commands[0], action)
	case length == 2: // A top-level command e.g. auth0 apps.
		return fmt.Sprintf("%s - %s - %s - %s", eventNamePrefix, commands[0], commands[1], action)
	case length >= 3:
		return fmt.Sprintf("%s - %s - %s - %s", eventNamePrefix, commands[1], strings.Join(commands[2:], " "), action)
	default:
		return eventNamePrefix
	}
}

// ShouldTrack reports whether analytics (and therefore feedback) is enabled.
func ShouldTrack() bool {
	if os.Getenv("AUTH0_CLI_ANALYTICS") == "false" || buildinfo.Version == "" { // Do not track debug builds.
		return false
	}

	return true
}

func timestamp() int64 {
	t := time.Now()
	s := t.Unix() * 1e3
	ms := int64(t.Nanosecond()) / 1e6
	return s + ms
}
