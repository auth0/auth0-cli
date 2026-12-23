//go:build !windows

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/display"
)

// processAlive reports whether a process with the ID exists.
func processAlive(pid int) bool {
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}

	return process.Signal(syscall.Signal(0)) == nil
}

// A plugin that is not interactive is in a process group of its own, which the
// Ctrl-C of the terminal does not reach. The first interrupt asks it to stop and
// the run kills it when it ignores that, but only after the grace period. The
// second interrupt ends the CLI at once, so it has to kill the plugin too.
func TestPluginRun_SecondInterruptKillsAPluginThatIgnoresTheRequestToStop(t *testing.T) {
	r := newRunEnv(t, fixtureCommands())
	r.approve()

	guard := &interruptGuard{}
	ctx, cancel := context.WithCancel(withInterruptGuard(context.Background(), guard))

	defer cancel()

	marker := filepath.Join(t.TempDir(), "pid")
	done := make(chan error, 1)

	go func() { done <- r.execContext(ctx, "checkmate", "--mode=sleep-ignore-term", "--marker="+marker) }()

	pid := waitForMarker(t, marker)

	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

	signals := make(chan os.Signal, 2)
	exited := make(chan int, 1)

	go handleInterrupts(signals, guard, cancel, func(code int) { exited <- code })

	signals <- os.Interrupt

	require.Eventually(t, func() bool { return interrupted(ctx) }, 10*time.Second, 5*time.Millisecond, "the first interrupt was not taken")

	signals <- os.Interrupt

	select {
	case code := <-exited:
		assert.Equal(t, exitInterrupted, code)
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the second interrupt did not end the CLI")
	}

	// The grace period of the run is five seconds, so a plugin that is gone this
	// soon was killed by the second interrupt and not by the run.
	assert.Eventually(t, func() bool { return !processAlive(pid) }, 2*time.Second, 10*time.Millisecond, "the plugin is still running")

	require.Error(t, <-done)
}

func TestPluginRun_Hangup(t *testing.T) {
	r := newRunEnv(t, fixtureCommands())
	r.approve()

	marker := filepath.Join(t.TempDir(), "pid")
	done := make(chan error, 1)

	go func() { done <- r.exec("checkmate", "--mode=sleep", "--marker="+marker) }()

	pid := waitForMarker(t, marker)

	// A terminal that is closed sends SIGHUP to the CLI. The run has taken the
	// signal by now, as the plugin only starts after that.
	require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGHUP))

	err := <-done

	require.Error(t, err)

	class, reason := reasonOf(err)
	assert.Equal(t, "plugin", class)
	assert.Equal(t, "plugin_interrupted", reason)
	assert.False(t, processAlive(pid), "the plugin must be gone")
}

// The plugin gets its grace period after an interrupt, SIGTERM or SIGHUP to save
// its work, and that includes calls to the API, so the proxy stays up until the
// run is over. It is closed after that.
func TestPluginRun_ProxyStaysUpDuringTheGracePeriod(t *testing.T) {
	tests := []struct {
		name string
		stop func(t *testing.T, cancel context.CancelFunc)
	}{
		{"an interrupt", func(_ *testing.T, cancel context.CancelFunc) { cancel() }},
		{"SIGTERM", func(t *testing.T, _ context.CancelFunc) {
			require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGTERM))
		}},
		{"SIGHUP", func(t *testing.T, _ context.CancelFunc) {
			require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGHUP))
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			r := newRunEnv(t, fixtureCommands())
			r.approve()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			dir := t.TempDir()
			marker, out := filepath.Join(dir, "pid"), filepath.Join(dir, "out")
			done := make(chan error, 1)

			go func() {
				done <- r.execContext(ctx, "checkmate", "--mode=grace-call", "--path=/api/v2/clients", "--marker="+marker, "--out="+out)
			}()

			pid := waitForMarker(t, marker)

			t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

			// The run has taken SIGTERM and SIGHUP by now, as the plugin only starts after that.
			test.stop(t, cancel)

			err := <-done

			require.Error(t, err)
			assert.Equal(t, "plugin_interrupted", errorReason(err))

			data, readErr := os.ReadFile(out)
			require.NoError(t, readErr, "the plugin did not get to the end of its grace period")

			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			require.Len(t, lines, 2, string(data))
			assert.Equal(t, "200", lines[1], "the call that the plugin made while it was stopping must be answered")

			conn, dialErr := net.DialTimeout("tcp", lines[0], time.Second)
			if dialErr == nil {
				_ = conn.Close()
			}

			assert.Error(t, dialErr, "the proxy must be closed once the run is over")
		})
	}
}

// interruptedRun starts a run of the plugin that made a call that was denied and
// then waits, stops it the way Ctrl-C does, and returns the error of the run.
func interruptedRun(t *testing.T, r *runEnv, args ...string) error {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	marker := filepath.Join(t.TempDir(), "pid")
	done := make(chan error, 1)

	go func() {
		done <- r.execContext(ctx, append([]string{"checkmate", "--mode=call-sleep", "--path=/api/v2/users", "--marker=" + marker}, args...)...)
	}()

	pid := waitForMarker(t, marker)

	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

	cancel()

	err := <-done

	require.Error(t, err)
	assert.Equal(t, "plugin_interrupted", errorReason(err))

	return err
}

// Ctrl-C ends the CLI with 130, which Execute does without printing the error of
// the run. For a plugin run a script still needs that error, with the calls that
// were denied, and the run is counted.
func TestFinishInterrupted_PluginRun(t *testing.T) {
	t.Run("agent mode prints the error with the denied calls and counts the run", func(t *testing.T) {
		r := newRunEnv(t, fixtureCommands())
		r.approve()

		recorder := newEventRecorder(t, r.cli)
		newTestRoot(r.cli)

		err := interruptedRun(t, r, "--agent-mode")
		require.NotNil(t, r.cli.pluginRun)

		r.stderr.Reset()

		assert.Equal(t, exitInterrupted, finishInterrupted(r.cli, err))

		var envelope struct {
			Error struct {
				Code    string
				Reason  string
				Details struct {
					PluginID    string
					ExitCode    int
					DeniedCalls []struct{ Path string }
				}
			}
		}

		require.NoError(t, json.Unmarshal(r.stderr.Bytes(), &envelope), r.stderr.String())
		assert.Equal(t, "plugin", envelope.Error.Code)
		assert.Equal(t, "plugin_interrupted", envelope.Error.Reason)
		assert.Equal(t, pluginTestID, envelope.Error.Details.PluginID)
		assert.Equal(t, exitInterrupted, envelope.Error.Details.ExitCode, "the code that the process exits with")
		require.Len(t, envelope.Error.Details.DeniedCalls, 1)
		assert.Equal(t, "/api/v2/users", envelope.Error.Details.DeniedCalls[0].Path)

		// The process exits right after this, so the event must have been sent by now.
		assert.Contains(t, recorder.raw(), "plugin_interrupted")

		events := recorder.events(t, r.cli)
		require.Len(t, events, 1)
		assert.Equal(t, "false", events[0].Properties["success"])
		assert.Equal(t, "plugin_interrupted", events[0].Properties["error_reason"])
	})

	t.Run("a person gets nothing new, and the run is counted", func(t *testing.T) {
		r := newRunEnv(t, fixtureCommands())
		r.approve()

		recorder := newEventRecorder(t, r.cli)
		newTestRoot(r.cli)

		err := interruptedRun(t, r)

		r.stderr.Reset()
		r.stdout.Reset()

		assert.Equal(t, exitInterrupted, finishInterrupted(r.cli, err))
		assert.Empty(t, r.stderr.String())
		assert.Empty(t, r.stdout.String())
		assert.Contains(t, recorder.raw(), "plugin_interrupted")
	})

	t.Run("a command that is not a plugin run reports and counts nothing", func(t *testing.T) {
		var stderr, stdout strings.Builder

		c := &cli{renderer: &display.Renderer{MessageWriter: &stderr, ResultWriter: &stdout}, agentMode: true}
		recorder := newEventRecorder(t, c)

		assert.Equal(t, exitInterrupted, finishInterrupted(c, context.Canceled))
		assert.Empty(t, stderr.String())
		assert.Empty(t, stdout.String())
		assert.Empty(t, recorder.events(t, c))

		assert.Equal(t, exitInterrupted, finishInterrupted(c, nil))
	})

	t.Run("a run that has no error prints no envelope", func(t *testing.T) {
		var stderr strings.Builder

		c := &cli{renderer: &display.Renderer{MessageWriter: &stderr, ResultWriter: io.Discard}, agentMode: true, pluginRun: &pluginRunIdentity{id: pluginTestID, version: "1.0.0"}}
		recorder := newEventRecorder(t, c)

		assert.Equal(t, exitInterrupted, finishInterrupted(c, nil))
		assert.Empty(t, stderr.String())
		assert.Len(t, recorder.events(t, c), 1)
	})

	t.Run("a run that ends with another error prints that error", func(t *testing.T) {
		var stderr strings.Builder

		c := &cli{renderer: &display.Renderer{MessageWriter: &stderr, ResultWriter: io.Discard}, agentMode: true, pluginRun: &pluginRunIdentity{id: pluginTestID, version: "1.0.0"}}
		newEventRecorder(t, c)

		assert.Equal(t, exitInterrupted, finishInterrupted(c, errors.New("boom")))
		assert.Contains(t, stderr.String(), "boom")
	})
}
