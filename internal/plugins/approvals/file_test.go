package approvals_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/plugins/approvals"
)

// document returns an approvals file with one approval, with the given pieces
// replaced by name: "version", "tenant", "id", "hash" and "extra".
func document(replace map[string]string) string {
	pieces := map[string]string{
		"version": `"formatVersion": 1`,
		"tenant":  `"` + tenant + `"`,
		"id":      `"` + id + `"`,
		"hash":    `"permissionsHash": "` + hashA + `"`,
		"time":    `"approvedAt": "2026-05-01T12:00:00Z"`,
		"extra":   ``,
	}

	for name, piece := range replace {
		pieces[name] = piece
	}

	return `{` + pieces["version"] + `, "tenants": {` + pieces["tenant"] + `: {` + pieces["id"] +
		`: {` + pieces["hash"] + `, ` + pieces["time"] + pieces["extra"] + `}}}}`
}

func TestApprovalsFile(t *testing.T) {
	t.Run("a valid file is read", func(t *testing.T) {
		a := newApprovals(t)
		writeFile(t, a, document(nil))

		require.NoError(t, a.Check(tenant, id, hashA))
	})

	damaged := []struct {
		name  string
		write func(t *testing.T, path string)
	}{
		{name: "garbage", write: content("this is not json")},
		{name: "empty file", write: content("")},
		{name: "trailing data", write: content(document(nil) + " {}")},
		{name: "duplicate key", write: content(strings.Replace(document(nil), `"formatVersion": 1`, `"formatVersion": 1, "formatVersion": 1`, 1))},
		{name: "duplicate tenant", write: content(`{"formatVersion": 1, "tenants": {"` + tenant + `": {}, "` + tenant + `": {}}}`)},
		{name: "case variant of a top level key", write: content(strings.Replace(document(nil), `"tenants"`, `"Tenants"`, 1))},
		{name: "case variant of a field", write: content(document(map[string]string{"hash": `"PermissionsHash": "` + hashA + `"`}))},
		{name: "unknown field", write: content(document(map[string]string{"extra": `, "note": "x"`}))},
		{name: "wrong format version", write: content(document(map[string]string{"version": `"formatVersion": 2`}))},
		{name: "format version as text", write: content(document(map[string]string{"version": `"formatVersion": "1"`}))},
		{name: "null tenants", write: content(`{"formatVersion": 1, "tenants": null}`)},
		{name: "tenants as text", write: content(`{"formatVersion": 1, "tenants": "x"}`)},
		{name: "tenants as a list", write: content(`{"formatVersion": 1, "tenants": []}`)},
		{name: "null tenant entry", write: content(`{"formatVersion": 1, "tenants": {"` + tenant + `": null}}`)},
		{name: "null approval", write: content(`{"formatVersion": 1, "tenants": {"` + tenant + `": {"` + id + `": null}}}`)},
		{name: "bad hash", write: content(document(map[string]string{"hash": `"permissionsHash": "sha256:abc"`}))},
		{name: "upper case hash", write: content(document(map[string]string{"hash": `"permissionsHash": "sha256:` + upper + `"`}))},
		{name: "bad time", write: content(document(map[string]string{"time": `"approvedAt": "yesterday"`}))},
		{name: "upper case tenant", write: content(document(map[string]string{"tenant": `"ACME.us.auth0.com"`}))},
		{name: "invalid plugin ID", write: content(document(map[string]string{"id": `"checkmate"`}))},
		{name: "plugin ID that is a device name on Windows", write: content(document(map[string]string{"id": `"auth0/nul"`}))},
		{name: "larger than 1 MiB", write: content(document(nil) + strings.Repeat(" ", 1<<20))},
		{name: "a symlink to a valid file", write: func(t *testing.T, path string) {
			target := filepath.Join(t.TempDir(), "target.json")
			require.NoError(t, os.WriteFile(target, []byte(document(nil)), 0o600))

			if err := os.Symlink(target, path); err != nil {
				t.Skipf("symlinks are not available: %v", err)
			}
		}},
		{name: "a directory", write: func(t *testing.T, path string) {
			require.NoError(t, os.Mkdir(path, 0o700))
		}},
		{name: "writable by other users", write: func(t *testing.T, path string) {
			if runtime.GOOS == "windows" {
				t.Skip("Windows has no permission bits to check")
			}

			require.NoError(t, os.WriteFile(path, []byte(document(nil)), 0o600))
			require.NoError(t, os.Chmod(path, 0o666))
		}},
	}

	for _, test := range damaged {
		t.Run(test.name+" is damaged for every reader and kept", func(t *testing.T) {
			a := newApprovals(t)
			require.NoError(t, os.MkdirAll(a.Dir, 0o700))

			path := filepath.Join(a.Dir, "approvals.json")
			test.write(t, path)

			require.ErrorIs(t, a.Approve(t.Context(), tenant, id, hashB), approvals.ErrDamaged)

			err := a.Check(tenant, id, hashA)
			require.ErrorIs(t, err, approvals.ErrDamaged)
			assert.ErrorContains(t, err, path)
			require.ErrorIs(t, errOf(a.Approved(tenant, id, hashA)), approvals.ErrDamaged)
			require.ErrorIs(t, errOf(a.List(id)), approvals.ErrDamaged)

			_, err = os.Lstat(path)
			assert.NoError(t, err, "the damaged file must stay")
		})

		t.Run(test.name+" is deleted by the remove functions", func(t *testing.T) {
			for _, remove := range removers {
				a := newApprovals(t)
				require.NoError(t, os.MkdirAll(a.Dir, 0o700))

				path := filepath.Join(a.Dir, "approvals.json")
				test.write(t, path)

				require.NoError(t, remove(a))

				_, err := os.Lstat(path)
				assert.ErrorIs(t, err, os.ErrNotExist)
			}
		})
	}
}

func TestRemoveKeepsADirectoryWithContent(t *testing.T) {
	for name, remove := range removers {
		t.Run(name, func(t *testing.T) {
			a := newApprovals(t)
			inside := filepath.Join(a.Dir, "approvals.json", "inside")
			require.NoError(t, os.MkdirAll(inside, 0o700))

			require.Error(t, remove(a), "a directory is never emptied for the person")

			_, err := os.Lstat(inside)
			assert.NoError(t, err)
		})
	}
}

// content returns a writer that puts text in the file with the given path.
func content(text string) func(t *testing.T, path string) {
	return func(t *testing.T, path string) {
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	}
}

// errOf returns the error of a function that also returns a value.
func errOf[T any](_ T, err error) error {
	return err
}

// A writer renames a new file over approvals.json while readers check it. A
// reader must see the old file or the new one, and never a file that is damaged.
func TestCheckDoesNotSeeADamagedFileWhileAWriterReplacesIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a file that is open cannot be replaced on Windows")
	}

	a := newApprovals(t)
	require.NoError(t, a.Approve(t.Context(), tenant, id, hashA))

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

				var notApproved *approvals.NotApprovedError

				if err := a.Check(tenant, id, hashA); err != nil && !errors.As(err, &notApproved) {
					select {
					case failures <- err:
					default:
					}

					return
				}
			}
		}()
	}

	for i := range 150 {
		hash := hashA
		if i%2 == 0 {
			hash = hashB
		}

		if err := a.Approve(t.Context(), tenant, id, hash); err != nil {
			t.Errorf("Approve failed: %v", err)

			break
		}
	}

	close(stop)
	group.Wait()
	close(failures)

	for err := range failures {
		assert.NoError(t, err, "a reader saw the file while it was replaced")
	}
}

func TestApproveChecksThePluginsDirectoryAndDoesNotChangeIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no permission bits to check")
	}

	t.Run("a directory that the person made is left as it is", func(t *testing.T) {
		a := newApprovals(t)
		require.NoError(t, os.MkdirAll(a.Dir, 0o755))
		require.NoError(t, os.Chmod(a.Dir, 0o755))

		require.NoError(t, a.Approve(t.Context(), tenant, id, hashA))

		info, err := os.Stat(a.Dir)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o755), info.Mode().Perm())
		require.NoError(t, a.Check(tenant, id, hashA))
	})

	t.Run("a missing directory is created for the current user alone", func(t *testing.T) {
		a := newApprovals(t)

		require.NoError(t, a.Approve(t.Context(), tenant, id, hashA))

		info, err := os.Stat(a.Dir)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	})

	t.Run("a directory that other users can write to is refused", func(t *testing.T) {
		a := newApprovals(t)
		require.NoError(t, os.MkdirAll(a.Dir, 0o700))
		require.NoError(t, os.Chmod(a.Dir, 0o777))

		err := a.Approve(t.Context(), tenant, id, hashA)
		require.Error(t, err)
		assert.ErrorContains(t, err, "can be written to by other users")

		_, err = os.Lstat(filepath.Join(a.Dir, "approvals.json"))
		assert.ErrorIs(t, err, os.ErrNotExist, "nothing is written to a directory that is not private")

		info, err := os.Stat(a.Dir)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o777), info.Mode().Perm(), "the directory is not changed")
	})

	t.Run("a path that is a file is refused", func(t *testing.T) {
		a := newApprovals(t)
		require.NoError(t, os.WriteFile(a.Dir, []byte("x"), 0o600))

		require.Error(t, a.Approve(t.Context(), tenant, id, hashA))
	})
}

// Logging out and removing a plugin must work when the CLI cannot trust the
// plugins directory, for example under sudo with the HOME of the person.
func TestRemoveWorksInADirectoryThatIsNotPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no permission bits to check")
	}

	setup := func(t *testing.T) *approvals.Approvals {
		t.Helper()

		a := newApprovals(t)
		require.NoError(t, a.Approve(t.Context(), tenant, id, hashA))
		require.NoError(t, a.Approve(t.Context(), "other.us.auth0.com", id, hashA))
		require.NoError(t, os.Chmod(a.Dir, 0o777))

		return a
	}

	t.Run("RemoveTenant removes the approvals of the tenant", func(t *testing.T) {
		a := setup(t)

		require.NoError(t, a.RemoveTenant(tenant))

		var notApproved *approvals.NotApprovedError
		assert.ErrorAs(t, a.Check(tenant, id, hashA), &notApproved)
		assert.NoError(t, a.Check("other.us.auth0.com", id, hashA), "the other tenant keeps its approval")
	})

	t.Run("RemoveAll removes the approvals of the plugin", func(t *testing.T) {
		a := setup(t)

		require.NoError(t, a.RemoveAll(id))

		var notApproved *approvals.NotApprovedError
		assert.ErrorAs(t, a.Check(tenant, id, hashA), &notApproved)
	})

	t.Run("Approve still refuses the directory", func(t *testing.T) {
		a := setup(t)

		err := a.Approve(t.Context(), tenant, id, hashB)
		require.Error(t, err)
		assert.ErrorContains(t, err, "can be written to by other users")
	})
}
