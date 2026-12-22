package plugins

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadRegularFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.json")
	require.NoError(t, os.WriteFile(path, []byte("content"), 0o600))

	tests := []struct {
		name    string
		path    string
		options ReadOptions
		want    string
		wantErr error
	}{
		{name: "a regular file", path: path, options: ReadOptions{MaxBytes: 100}, want: "content"},
		{name: "a file that is exactly the limit", path: path, options: ReadOptions{MaxBytes: 7}, want: "content"},
		{name: "a file that is larger than the limit", path: path, options: ReadOptions{MaxBytes: 6}, wantErr: ErrTooLarge},
		{name: "a file that is missing", path: filepath.Join(dir, "missing"), options: ReadOptions{MaxBytes: 100}, wantErr: os.ErrNotExist},
		{name: "a directory", path: dir, options: ReadOptions{MaxBytes: 100}, wantErr: ErrNotRegular},
		{name: "a directory when links are followed", path: dir, options: ReadOptions{MaxBytes: 100, FollowLinks: true}, wantErr: ErrNotRegular},
		{name: "a file with every check on", path: path, options: ReadOptions{MaxBytes: 100, RejectWritableByOthers: true, RequireOwner: true}, want: "content"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := ReadRegularFile(test.path, test.options)

			if test.wantErr != nil {
				require.ErrorIs(t, err, test.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, test.want, string(got))
		})
	}
}

// A writer replaces the file by renaming a new one over it, as the approvals and
// the dev links are written. Reading the path must give one of the contents
// every time, whichever file the rename put there.
func TestReadRegularFile_ARenameInBetweenIsNotAnError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a file that is open cannot be replaced on Windows")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "a.json")
	require.NoError(t, os.WriteFile(path, []byte("one"), 0o600))

	var (
		group    sync.WaitGroup
		stop     = make(chan struct{})
		failures = make(chan error, 16)
	)

	for range 4 {
		group.Add(1)

		go func() {
			defer group.Done()

			for {
				select {
				case <-stop:
					return
				default:
				}

				data, err := ReadRegularFile(path, ReadOptions{MaxBytes: 100, RejectWritableByOthers: true, RequireOwner: true})
				if err == nil && string(data) != "one" && string(data) != "two" {
					err = os.ErrInvalid
				}

				if err != nil {
					select {
					case failures <- err:
					default:
					}

					return
				}
			}
		}()
	}

	for i := range 300 {
		content := "one"
		if i%2 == 0 {
			content = "two"
		}

		temp, err := StageTempFile(dir, "a.json", []byte(content))
		require.NoError(t, err)
		require.NoError(t, os.Rename(temp, path))
	}

	close(stop)
	group.Wait()
	close(failures)

	for err := range failures {
		assert.NoError(t, err, "a reader saw a file that is not one of the two")
	}
}

func TestCheckPrivateDir(t *testing.T) {
	t.Run("a missing directory is created, with parents", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "a", "plugins")

		require.NoError(t, CheckPrivateDir(dir))

		info, err := os.Stat(dir)
		require.NoError(t, err)
		assert.True(t, info.IsDir())

		if runtime.GOOS != "windows" {
			assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
		}
	})

	t.Run("a path that is a file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "file")
		require.NoError(t, os.WriteFile(path, []byte("x"), 0o600))

		err := CheckPrivateDir(path)
		require.Error(t, err)
	})

	t.Run("the error of a directory that cannot be created", func(t *testing.T) {
		parent := filepath.Join(t.TempDir(), "file")
		require.NoError(t, os.WriteFile(parent, []byte("x"), 0o600))

		err := CheckPrivateDir(filepath.Join(parent, "plugins"))
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), "failed to create the plugins directory"))
	})
}
