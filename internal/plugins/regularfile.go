package plugins

import (
	"errors"
	"fmt"
	"os"
	"runtime"
)

// ErrNotRegular means a path that was meant to be read as a file is a
// directory, a named pipe, a device, or a link that is not followed.
var ErrNotRegular = errors.New("not a regular file")

// ErrHardLinked means a regular file has more than one hard link, so another
// path could be used to change it.
var ErrHardLinked = errors.New("has more than one hard link")

// ReadOptions say how ReadRegularFile reads a file.
type ReadOptions struct {
	// MaxBytes is the largest file that is read. A larger one fails with
	// ErrTooLarge. Zero allows no content at all.
	MaxBytes int64

	// FollowLinks allows the path to be a link to a regular file. Without it a
	// link as the last element of the path is refused, while a link in a
	// directory of the path is followed, as the system does.
	FollowLinks bool

	// RejectWritableByOthers refuses a file that the group or other users can
	// write to. It does nothing on Windows, which has no such permission bits.
	RejectWritableByOthers bool

	// RequireOwner refuses a file that is not owned by the current user or by
	// root. It does nothing on Windows.
	RequireOwner bool

	// RejectHardLinks refuses a file with more than one hard link, which another
	// path could be used to rewrite, with ErrHardLinked. It does nothing on
	// Windows.
	RejectHardLinks bool
}

// ReadRegularFile reads a file that must be a regular file, as the options say.
//
// The file is checked after it is opened, by looking at the open file rather than
// at the path. A check of the path followed by an open would see one file and read
// another when a writer renames a new file into place in between, and would wait
// for a writer when the path is a named pipe. On Unix the file is opened without
// following a link (unless FollowLinks) and without waiting, so neither can
// happen.
//
// The errors of the system, such as one that wraps os.ErrNotExist, are returned
// as they are, and the other problems are errors that do not name the path, so
// the caller adds it.
func ReadRegularFile(path string, options ReadOptions) ([]byte, error) {
	file, err := openRegular(path, options.FollowLinks)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return nil, err
	}

	if !info.Mode().IsRegular() {
		return nil, ErrNotRegular
	}

	if runtime.GOOS != "windows" {
		if options.RejectWritableByOthers && info.Mode().Perm()&0o022 != 0 {
			return nil, errors.New("writable by other users")
		}

		if options.RequireOwner && !ownedByUser(info) {
			return nil, errors.New("not owned by the current user")
		}

		if options.RejectHardLinks {
			if err := checkSingleLink(info); err != nil {
				return nil, err
			}
		}
	}

	return ReadCapped(file, options.MaxBytes)
}

// CheckPrivateDir creates the directory with permissions for the current user
// alone when it does not exist. A directory that exists is left as it is, because
// the person chose it, and is only checked: it must be a directory, and on Unix
// the group and other users must not be able to write to it and it must be owned
// by the current user or by root, as the files in it are only as safe as the
// directory is.
func CheckPrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("failed to create the plugins directory: %w", err)
	}

	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("failed to check the plugins directory: %w", err)
	}

	if !info.IsDir() {
		return fmt.Errorf("the plugins directory %s is not a directory", dir)
	}

	if runtime.GOOS == "windows" {
		return nil
	}

	if info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("the plugins directory %s can be written to by other users, restrict it with: chmod go-w %s", dir, dir)
	}

	if !ownedByUser(info) {
		return fmt.Errorf("the plugins directory %s is not owned by the current user", dir)
	}

	return nil
}
