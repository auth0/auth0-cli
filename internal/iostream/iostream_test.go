package iostream

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// swapStreams replaces the three streams for the duration of the test.
func swapStreams(t *testing.T, in, out, messages *os.File) {
	t.Helper()

	originalIn, originalOut, originalMessages := Input, Output, Messages

	t.Cleanup(func() {
		Input, Output, Messages = originalIn, originalOut, originalMessages
	})

	Input, Output, Messages = in, out, messages
}

func newPipe(t *testing.T) *os.File {
	t.Helper()

	r, w, err := os.Pipe()
	require.NoError(t, err)

	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})

	return w
}

// openTerminal returns the controlling terminal of the test run, or skips the
// test when there is none, as in CI.
func openTerminal(t *testing.T) *os.File {
	t.Helper()

	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		t.Skip("no controlling terminal")
	}

	t.Cleanup(func() { _ = tty.Close() })

	return tty
}

func TestIsTerminal_Pipes(t *testing.T) {
	tests := []struct {
		name string
		fn   func() bool
	}{
		{"input", IsInputTerminal},
		{"output", IsOutputTerminal},
		{"error", IsErrorTerminal},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			pipe := newPipe(t)
			swapStreams(t, pipe, pipe, pipe)

			assert.False(t, test.fn())
		})
	}
}

func TestIsErrorTerminal_FollowsTheMessagesStream(t *testing.T) {
	tty := openTerminal(t)
	pipe := newPipe(t)

	tests := []struct {
		name                       string
		in, out, messages          *os.File
		wantIn, wantOut, wantError bool
	}{
		{"all terminals", tty, tty, tty, true, true, true},
		{"stderr redirected", tty, tty, pipe, true, true, false},
		{"only stderr is a terminal", pipe, pipe, tty, false, false, true},
		{"stdout redirected", tty, pipe, tty, true, false, true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			swapStreams(t, test.in, test.out, test.messages)

			assert.Equal(t, test.wantIn, IsInputTerminal())
			assert.Equal(t, test.wantOut, IsOutputTerminal())
			assert.Equal(t, test.wantError, IsErrorTerminal())
		})
	}
}
