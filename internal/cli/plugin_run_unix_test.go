//go:build !windows

package cli

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
