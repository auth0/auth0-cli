//go:build unix

package scaffold

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The umask is a setting of the whole process, so these tests do not run in
// parallel and put it back when they are done.
func setUmask(t *testing.T, mask int) {
	t.Helper()

	previous := syscall.Umask(mask)
	t.Cleanup(func() { syscall.Umask(previous) })
}

func TestCreate_DirectoryMode(t *testing.T) {
	t.Run("a new directory gets 0755 less the umask", func(t *testing.T) {
		for _, test := range []struct {
			mask int
			want os.FileMode
		}{
			{0o022, 0o755},
			{0o077, 0o700},
			{0o027, 0o750},
		} {
			setUmask(t, test.mask)

			opts := goodOptions(filepath.Join(t.TempDir(), "demo"))

			_, err := Create(opts, miniTree())
			require.NoError(t, err)

			info, err := os.Stat(opts.Dir)
			require.NoError(t, err)
			assert.Equal(t, test.want, info.Mode().Perm(), "umask %04o", test.mask)
			assert.NoDirExists(t, filepath.Join(opts.Dir, ".mode"), "the probe of the mode is not left")
		}
	})

	t.Run("an empty directory keeps its mode", func(t *testing.T) {
		setUmask(t, 0o022)

		dir := filepath.Join(t.TempDir(), "demo")
		require.NoError(t, os.Mkdir(dir, 0o700))
		require.NoError(t, os.Chmod(dir, 0o750))

		_, err := Create(goodOptions(dir), miniTree())
		require.NoError(t, err)

		info, err := os.Stat(dir)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o750), info.Mode().Perm())
	})

	t.Run("the files get the mode of a file, and the dev policy is private", func(t *testing.T) {
		setUmask(t, 0o022)

		opts := goodOptions(filepath.Join(t.TempDir(), "demo"))

		_, err := Create(opts, miniTree())
		require.NoError(t, err)

		for name, want := range map[string]os.FileMode{"plugin.json": 0o644, "dev-policy.json": 0o600} {
			info, err := os.Stat(filepath.Join(opts.Dir, name))
			require.NoError(t, err)
			assert.Equal(t, want, info.Mode().Perm(), name)
		}
	})
}
