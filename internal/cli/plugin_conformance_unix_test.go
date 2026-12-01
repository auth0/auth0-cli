//go:build !windows

package cli

import (
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func init() {
	fixtureModes["signal"] = fixtureSignal
}

// fixtureSignal ends the fixture plugin with the signal whose number is in
// --signal=, sent to its own process, so that the system and not the plugin says
// how it ended.
func fixtureSignal(options map[string]string) int {
	number, err := strconv.Atoi(options["--signal"])
	if err != nil {
		return 2
	}

	if err := syscall.Kill(syscall.Getpid(), syscall.Signal(number)); err != nil {
		return 2
	}

	// The signal ends the process. Waiting here keeps the plugin from ending with a
	// code of its own before it arrives.
	time.Sleep(time.Minute)

	return 0
}

func TestConformance_KilledBySignal(t *testing.T) {
	t.Run("Killed by signal gives 128+n on Unix", func(t *testing.T) {
		for _, signal := range []syscall.Signal{syscall.SIGKILL, syscall.SIGTERM, syscall.SIGHUP} {
			t.Run(signal.String(), func(t *testing.T) {
				r, _ := newConformanceEnv(t, conformanceCommands(), nil)

				err := r.exec(pluginTestBin, "--agent-mode", "--mode=signal", "--signal="+strconv.Itoa(int(signal)))

				require.Error(t, err)
				assert.Equal(t, "plugin_exit", errorReason(err))
				assert.Equal(t, 128+int(signal), exitCodeForError(err))
				assert.Equal(t, 128+int(signal), detailsOf(t, err).ExitCode, "the envelope has the code that the process exits with")

				r.cli.agentMode = true
				r.stderr.Reset()

				assert.Equal(t, 128+int(signal), finishWithError(r.cli, err))
				assert.Contains(t, r.stderr.String(), `"reason":"plugin_exit"`)
			})
		}
	})
}
