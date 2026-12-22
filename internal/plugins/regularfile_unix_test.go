//go:build !windows

package plugins

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A named pipe has no writer, so opening it for reading would wait for ever.
func TestReadRegularFile_ANamedPipeDoesNotHang(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipe")
	require.NoError(t, syscall.Mkfifo(path, 0o600))

	for _, follow := range []bool{false, true} {
		done := make(chan error, 1)

		go func() {
			_, err := ReadRegularFile(path, ReadOptions{MaxBytes: 100, FollowLinks: follow})
			done <- err
		}()

		select {
		case err := <-done:
			assert.ErrorIs(t, err, ErrNotRegular)
		case <-time.After(2 * time.Second):
			t.Fatalf("ReadRegularFile waited on a named pipe, with links followed: %v", follow)
		}
	}
}

func TestReadRegularFile_Links(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.json")
	link := filepath.Join(dir, "link.json")
	require.NoError(t, os.WriteFile(target, []byte("content"), 0o600))
	require.NoError(t, os.Symlink(target, link))

	t.Run("a link is refused unless links are followed", func(t *testing.T) {
		_, err := ReadRegularFile(link, ReadOptions{MaxBytes: 100})
		assert.ErrorIs(t, err, ErrNotRegular)
	})

	t.Run("a link is followed when that is allowed", func(t *testing.T) {
		got, err := ReadRegularFile(link, ReadOptions{MaxBytes: 100, FollowLinks: true})
		require.NoError(t, err)
		assert.Equal(t, "content", string(got))
	})

	t.Run("a link to a named pipe does not hang", func(t *testing.T) {
		pipe := filepath.Join(dir, "pipe")
		require.NoError(t, syscall.Mkfifo(pipe, 0o600))

		pipeLink := filepath.Join(dir, "pipe-link")
		require.NoError(t, os.Symlink(pipe, pipeLink))

		done := make(chan error, 1)

		go func() {
			_, err := ReadRegularFile(pipeLink, ReadOptions{MaxBytes: 100, FollowLinks: true})
			done <- err
		}()

		select {
		case err := <-done:
			assert.ErrorIs(t, err, ErrNotRegular)
		case <-time.After(2 * time.Second):
			t.Fatal("ReadRegularFile waited on a link to a named pipe")
		}
	})

	t.Run("a link in a directory of the path is followed", func(t *testing.T) {
		inner := filepath.Join(dir, "inner")
		require.NoError(t, os.Mkdir(inner, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(inner, "a.json"), []byte("inside"), 0o600))
		require.NoError(t, os.Symlink(inner, filepath.Join(dir, "alias")))

		got, err := ReadRegularFile(filepath.Join(dir, "alias", "a.json"), ReadOptions{MaxBytes: 100})
		require.NoError(t, err)
		assert.Equal(t, "inside", string(got))
	})
}

func TestReadRegularFile_HardLinks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.json")
	require.NoError(t, os.WriteFile(path, []byte("content"), 0o600))

	t.Run("a file with one link is read", func(t *testing.T) {
		got, err := ReadRegularFile(path, ReadOptions{MaxBytes: 100, RejectHardLinks: true})
		require.NoError(t, err)
		assert.Equal(t, "content", string(got))
	})

	require.NoError(t, os.Link(path, filepath.Join(dir, "other.json")))

	tests := []struct {
		name    string
		options ReadOptions
		refused bool
	}{
		{name: "refused when asked for", options: ReadOptions{MaxBytes: 100, RejectHardLinks: true}, refused: true},
		{name: "refused with the other checks on", options: ReadOptions{MaxBytes: 100, RejectHardLinks: true, RejectWritableByOthers: true, RequireOwner: true}, refused: true},
		{name: "refused when links are followed", options: ReadOptions{MaxBytes: 100, RejectHardLinks: true, FollowLinks: true}, refused: true},
		{name: "read when not asked for", options: ReadOptions{MaxBytes: 100}},
	}

	for _, test := range tests {
		t.Run("a file with another hard link is "+test.name, func(t *testing.T) {
			got, err := ReadRegularFile(path, test.options)

			if test.refused {
				require.ErrorIs(t, err, ErrHardLinked)
				assert.Nil(t, got)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, "content", string(got))
		})
	}
}

func TestReadRegularFile_Permissions(t *testing.T) {
	for _, mode := range []os.FileMode{0o620, 0o602, 0o666, 0o660} {
		t.Run(mode.String()+" is writable by others", func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a.json")
			require.NoError(t, os.WriteFile(path, []byte("content"), 0o600))
			require.NoError(t, os.Chmod(path, mode))

			_, err := ReadRegularFile(path, ReadOptions{MaxBytes: 100, RejectWritableByOthers: true})
			require.Error(t, err)
			assert.Contains(t, err.Error(), "writable by other users")

			got, err := ReadRegularFile(path, ReadOptions{MaxBytes: 100})
			require.NoError(t, err, "the permissions are only checked when asked for")
			assert.Equal(t, "content", string(got))
		})
	}

	t.Run("a file that others can read but not write", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "a.json")
		require.NoError(t, os.WriteFile(path, []byte("content"), 0o644))
		require.NoError(t, os.Chmod(path, 0o644))

		_, err := ReadRegularFile(path, ReadOptions{MaxBytes: 100, RejectWritableByOthers: true, RequireOwner: true})
		require.NoError(t, err)
	})
}

func TestCheckPrivateDir_Permissions(t *testing.T) {
	t.Run("a directory that the person made is left as it is", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "plugins")
		require.NoError(t, os.Mkdir(dir, 0o755))
		require.NoError(t, os.Chmod(dir, 0o755))

		require.NoError(t, CheckPrivateDir(dir))

		info, err := os.Stat(dir)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o755), info.Mode().Perm())
	})

	for _, mode := range []os.FileMode{0o770, 0o707, 0o777} {
		t.Run(mode.String()+" is refused and not changed", func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "plugins")
			require.NoError(t, os.Mkdir(dir, 0o700))
			require.NoError(t, os.Chmod(dir, mode))

			err := CheckPrivateDir(dir)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "can be written to by other users")

			info, err := os.Stat(dir)
			require.NoError(t, err)
			assert.Equal(t, mode, info.Mode().Perm())
		})
	}
}
