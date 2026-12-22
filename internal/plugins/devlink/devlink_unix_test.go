//go:build !windows

package devlink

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

// failsWithin runs read and returns its error, and fails the test when it takes
// more than two seconds, which is what a read that waits on a named pipe does.
func failsWithin(t *testing.T, what string, read func() error) error {
	t.Helper()

	done := make(chan error, 1)

	go func() { done <- read() }()

	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		t.Fatalf("%s waited on a named pipe", what)

		return nil
	}
}

func TestLinks_ANamedPipeDoesNotHang(t *testing.T) {
	t.Run("dev-links.json", func(t *testing.T) {
		links := newLinks(t)
		require.NoError(t, os.MkdirAll(links.Dir, 0o700))
		require.NoError(t, syscall.Mkfifo(links.path(), 0o600))

		err := failsWithin(t, "Load", func() error {
			_, err := links.Load()

			return err
		})
		require.ErrorIs(t, err, ErrDamaged)
		assert.ErrorContains(t, err, "not a regular file")

		err = failsWithin(t, "Add", func() error {
			return links.Add(context.Background(), testID, Link{Path: abs(t, "a"), Bin: abs(t, "b")})
		})
		require.ErrorIs(t, err, ErrDamaged)
	})

	t.Run("plugin.json", func(t *testing.T) {
		link := build(t, "1.0.0")
		manifest := filepath.Join(link.Path, ManifestName)
		require.NoError(t, os.Remove(manifest))
		require.NoError(t, syscall.Mkfifo(manifest, 0o600))

		err := failsWithin(t, "Open", func() error {
			_, err := link.Open(testID)

			return err
		})
		require.Error(t, err)
		assert.ErrorContains(t, err, "not a regular file")
		assert.ErrorContains(t, err, manifest)
	})
}

func TestLinks_LoadRefusesAFileThatOtherUsersCanWrite(t *testing.T) {
	for _, mode := range []os.FileMode{0o620, 0o602, 0o666} {
		t.Run(mode.String(), func(t *testing.T) {
			links := newLinks(t)
			links.writeRaw(t, `{"formatVersion":1,"links":{}}`)
			require.NoError(t, os.Chmod(links.path(), mode))

			_, err := links.Load()
			require.ErrorIs(t, err, ErrDamaged)
			assert.ErrorContains(t, err, "writable by other users")
			assert.ErrorContains(t, err, links.path())

			require.Error(t, links.Add(context.Background(), testID, Link{Path: abs(t, "a"), Bin: abs(t, "b")}))
			assert.Equal(t, `{"formatVersion":1,"links":{}}`, links.read(t), "the file is not replaced")
		})
	}

	t.Run("a file that others can only read is accepted", func(t *testing.T) {
		links := newLinks(t)
		links.writeRaw(t, `{"formatVersion":1,"links":{}}`)
		require.NoError(t, os.Chmod(links.path(), 0o644))

		_, err := links.Load()
		require.NoError(t, err)
	})

	t.Run("a link to the file is followed, and the permissions are those of the file", func(t *testing.T) {
		links := newLinks(t)
		links.writeRaw(t, "")
		require.NoError(t, os.Remove(links.path()))

		target := filepath.Join(t.TempDir(), "target.json")
		require.NoError(t, os.WriteFile(target, []byte(`{"formatVersion":1,"links":{}}`), 0o600))
		require.NoError(t, os.Symlink(target, links.path()))

		_, err := links.Load()
		require.NoError(t, err)

		require.NoError(t, os.Chmod(target, 0o666))

		_, err = links.Load()
		require.ErrorIs(t, err, ErrDamaged)
	})
}

func TestLinks_ChangeChecksThePluginsDirectoryAndDoesNotChangeIt(t *testing.T) {
	link := Link{Path: abs(t, "a"), Bin: abs(t, "b")}

	t.Run("a directory that the person made is left as it is", func(t *testing.T) {
		links := newLinks(t)
		require.NoError(t, os.MkdirAll(links.Dir, 0o755))
		require.NoError(t, os.Chmod(links.Dir, 0o755))

		require.NoError(t, links.Add(context.Background(), testID, link))

		info, err := os.Stat(links.Dir)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o755), info.Mode().Perm())

		got, err := links.Load()
		require.NoError(t, err)
		assert.Equal(t, map[string]Link{testID: link}, got)
	})

	t.Run("a directory that other users can write to is refused", func(t *testing.T) {
		links := newLinks(t)
		require.NoError(t, os.MkdirAll(links.Dir, 0o700))
		require.NoError(t, os.Chmod(links.Dir, 0o777))

		err := links.Add(context.Background(), testID, link)
		require.Error(t, err)
		assert.ErrorContains(t, err, "can be written to by other users")

		_, err = os.Lstat(links.path())
		assert.ErrorIs(t, err, os.ErrNotExist, "nothing is written")

		info, err := os.Stat(links.Dir)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o777), info.Mode().Perm(), "the directory is not changed")

		require.Error(t, links.Remove(context.Background(), testID))
	})
}
