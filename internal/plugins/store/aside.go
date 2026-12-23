package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// asidePrefix starts the name of a version directory that an install moved aside
// while it replaced it.
const asidePrefix = ".aside-"

// moveAside renames the version directory to a name next to it, so that it can
// be put back, and returns that name. It returns an empty string when there is
// no such directory. The caller holds the store lock, has already removed the
// leftovers of earlier installs that it could, and has downloaded and verified
// the replacement, so the copies that are in the way are no longer needed.
//
// A leftover under the name is deleted first: it is a copy that did not verify,
// or one that an earlier install could not delete. The exception is a leftover
// that verifies while the directory does not, which is the copy that has to be
// kept. The directory is deleted instead, and the leftover takes its place as the
// copy that was set aside. A deletion that fails, as it does on Windows for a
// running executable, is an error, and nothing else is changed.
func (s *Store) moveAside(id string, e *entry, dir, version string) (string, error) {
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", fmt.Errorf("failed to look at %s: %w", dir, err)
	}

	aside := filepath.Join(filepath.Dir(dir), asidePrefix+version)

	if _, err := os.Lstat(aside); err == nil {
		if s.asideReplaces(id, e, version, dir, aside) {
			if err := os.RemoveAll(dir); err != nil {
				return "", fmt.Errorf("failed to remove %s, which does not verify and must make way for the copy in %s: %w", dir, aside, err)
			}

			return aside, nil
		}

		if err := os.RemoveAll(aside); err != nil {
			return "", fmt.Errorf("failed to remove %s, which an earlier install left behind: %w", aside, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("failed to look at %s: %w", aside, err)
	}

	if err := renameFile(dir, aside); err != nil {
		return "", fmt.Errorf("failed to move %s aside: %w", dir, err)
	}

	return aside, nil
}

// asideReplaces reports whether the aside directory holds the copy of the version
// that the lockfile lists while the directory in place does not verify, which is
// the one case where the aside directory must not be deleted. The entry is the
// plugin as the lockfile has it, or nil.
func (s *Store) asideReplaces(id string, e *entry, version, dir, aside string) bool {
	if e == nil || e.Versions[version] == nil || !isCanonicalVersion(version) {
		return false
	}

	if _, err := s.verifyIn(id, e, version, dir); err == nil {
		return false
	}

	_, err := s.verifyIn(id, e, version, aside)

	return err == nil
}

// putBack undoes the move of a new directory to final: it removes whatever is at
// final and moves the directory that was set aside back. It returns cause, with
// a note when the old state could not be restored.
func putBack(cause error, final, aside string) error {
	if err := os.RemoveAll(final); err != nil {
		return fmt.Errorf("%w (and %s could not be removed: %w)", cause, final, err)
	}

	if aside == "" {
		return cause
	}

	if err := renameFile(aside, final); err != nil {
		return fmt.Errorf("%w (and the previous copy could not be put back from %s: %w)", cause, aside, err)
	}

	return cause
}

// removeAsides cleans up the directories that an install moved aside and did not
// delete, because the process ended before it was done. When the version is one
// the lockfile still lists and its directory is gone, the process ended between
// moving the good copy aside and putting the new one in, so the copy is moved
// back and Verify judges it as usual.
//
// When the directory is there as well, the process ended after the new one was
// put in, and either before the lockfile was written or after it was. The
// directory is checked against the lockfile: if it verifies, the lockfile was
// written and the copy that was set aside is deleted. If it does not, the new
// directory may never have been committed, but it may also fail for a reason that
// has nothing to do with a crash, such as a directory that others can write to,
// so it is only replaced when the copy that was set aside verifies. When neither
// verifies both are left as they are, and an install that follows replaces them
// once it has downloaded the version, see moveAside, while Verify reports the
// problem. In any other case the copy is deleted. The entry is the plugin as the
// lockfile has it, or nil, and the caller holds the store lock.
func (s *Store) removeAsides(id string, e *entry) {
	dir, err := s.pluginPath(id)
	if err != nil {
		return
	}

	entries, _ := os.ReadDir(dir)
	for _, item := range entries {
		version, ok := strings.CutPrefix(item.Name(), asidePrefix)
		if !ok {
			continue
		}

		aside := filepath.Join(dir, item.Name())
		final := s.versionPath(id, version)

		if e != nil && e.Versions[version] != nil && isCanonicalVersion(version) {
			_, err := os.Lstat(final)

			switch {
			case errors.Is(err, fs.ErrNotExist):
				// The copy stays when it cannot be moved back, because it is the only
				// one. An install that follows puts a new one in place, and the next one
				// removes this one.
				_ = renameFile(aside, final)

				continue
			case err != nil:
				continue
			default:
				if _, err := s.verifyVersion(id, e, version); err != nil {
					if _, err := s.verifyIn(id, e, version, aside); err != nil {
						continue
					}

					// The aside directory stays when the swap fails part of the way,
					// because it may be the only good copy that is left.
					if os.RemoveAll(final) == nil {
						_ = renameFile(aside, final)
					}

					continue
				}
			}
		}

		_ = os.RemoveAll(aside)
	}
}
