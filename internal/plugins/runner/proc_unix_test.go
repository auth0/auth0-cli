//go:build !windows

package runner

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func init() {
	helperModes["groups"] = func([]string) {
		fmt.Fprintf(os.Stdout, "%d %d", os.Getpid(), syscall.Getpgrp())
	}
	helperModes["kill-self"] = func([]string) {
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)

		time.Sleep(time.Minute)
	}

	// Stop-self <dir> writes its process number to <dir>/ready and then stops
	// itself, as a process that the terminal stopped would be.
	helperModes["stop-self"] = func(args []string) {
		_ = os.WriteFile(filepath.Join(args[0], "ready"), []byte(strconv.Itoa(os.Getpid())), 0o600)

		_ = syscall.Kill(os.Getpid(), syscall.SIGSTOP)

		time.Sleep(time.Minute)
	}
}

// processAlive reports whether a process with the number exists.
func processAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

// ignoreStop makes the process ignore the request to stop.
func ignoreStop() {
	signal.Ignore(syscall.SIGTERM)
}

func TestRun_ProcessGroup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		interactive bool
		ownGroup    bool
	}{
		{"a command that is not interactive has a group of its own", false, true},
		{"an interactive command stays in the group of the CLI", true, false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			var stdout bytes.Buffer

			spec := helper("groups")
			spec.Stdout = &stdout
			spec.Interactive = test.interactive

			require.NoError(t, Run(t.Context(), spec))

			var pid, group int

			_, err := fmt.Sscanf(strings.TrimSpace(stdout.String()), "%d %d", &pid, &group)
			require.NoError(t, err)

			if test.ownGroup {
				assert.Equal(t, pid, group)
			} else {
				assert.Equal(t, syscall.Getpgrp(), group)
			}
		})
	}
}

func TestRun_ASignalIsReportedAs128PlusTheSignal(t *testing.T) {
	t.Parallel()

	err := Run(t.Context(), helper("kill-self"))

	var exit *ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 128+int(syscall.SIGKILL), exit.Code)
}

// This test does not run in parallel, because KillAll ends every plugin that is
// running, and because it makes the grace period long enough that only KillAll
// can end the plugin in time.
func TestKillAll_EndsWhatIgnoresTheRequestToStopBeforeTheGracePeriodEnds(t *testing.T) {
	// A plugin that is not interactive is in a process group of its own, so a
	// second Ctrl-C of the terminal does not reach it.
	for name, args := range map[string][]string{
		"the plugin":                   {"beat"},
		"a process the plugin started": {"spawn"},
	} {
		t.Run(name, func(t *testing.T) {
			previous := grace
			grace = time.Minute

			t.Cleanup(func() { grace = previous })

			dir := t.TempDir()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			done := make(chan error, 1)

			go func() { done <- Run(ctx, helper(append(args, dir, "ignore-term")...)) }()

			pid := func() int {
				waitFor(t, filepath.Join(dir, "ready"))

				data, err := os.ReadFile(filepath.Join(dir, "ready"))
				require.NoError(t, err)

				pid, err := strconv.Atoi(string(data))
				require.NoError(t, err)

				return pid
			}()

			// Safety net for a failure: the process must not outlive the test.
			t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

			// The first interrupt asks the plugin to stop, which it ignores.
			cancel()

			time.Sleep(50 * time.Millisecond)
			require.True(t, processAlive(pid), "the plugin was stopped by the request to stop")

			// The second one ends everything that is running.
			KillAll()

			select {
			case err := <-done:
				var interrupted *InterruptedError
				require.ErrorAs(t, err, &interrupted)
			case <-time.After(10 * time.Second):
				require.FailNow(t, "the plugin was still running 10 seconds after KillAll, and the grace period is a minute")
			}

			assert.Eventually(t, func() bool { return !processAlive(pid) }, 5*time.Second, 10*time.Millisecond, "the plugin is still running")
			requireStopped(t, dir)
		})
	}
}

func TestRun_ARequestToStopReachesAPluginThatWasStopped(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		interactive bool
	}{
		{"a command that is not interactive", false},
		{"an interactive command", true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			spec := helper("stop-self", dir)
			spec.Interactive = test.interactive

			// The grace period is long, so that only the request to stop can end the
			// plugin in time.
			spec.Grace = time.Minute

			done := make(chan error, 1)

			go func() { done <- Run(ctx, spec) }()

			waitFor(t, filepath.Join(dir, "ready"))

			data, err := os.ReadFile(filepath.Join(dir, "ready"))
			require.NoError(t, err)

			pid, err := strconv.Atoi(string(data))
			require.NoError(t, err)

			// Safety net for a failure: the process must not outlive the test.
			t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

			// Give the plugin the time to stop itself.
			time.Sleep(200 * time.Millisecond)
			cancel()

			select {
			case err := <-done:
				var interrupted *InterruptedError
				require.ErrorAs(t, err, &interrupted)
			case <-time.After(10 * time.Second):
				require.FailNow(t, "the plugin that was stopped did not end after the request to stop, and the grace period is a minute")
			}
		})
	}
}

func TestRun_StoppingAnInteractiveCommandLeavesWhatItStarted(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go func() {
		waitFor(t, filepath.Join(dir, "ready"))
		cancel()
	}()

	spec := helper("spawn", dir)
	spec.Interactive = true

	// The grandchild is not ours to leave behind once the test is done.
	t.Cleanup(func() {
		if data, err := os.ReadFile(filepath.Join(dir, "ready")); err == nil {
			if pid, err := strconv.Atoi(string(data)); err == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})

	var interrupted *InterruptedError
	require.ErrorAs(t, Run(ctx, spec), &interrupted)

	// Only the plugin is signalled, never the group of the CLI, so what the plugin
	// started keeps running.
	before := beats(t, dir)

	assert.Eventually(t, func() bool { return beats(t, dir) != before }, 5*time.Second, 20*time.Millisecond)
}
