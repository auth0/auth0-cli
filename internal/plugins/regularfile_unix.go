//go:build !windows

package plugins

import (
	"errors"
	"os"
	"syscall"
)

// openRegular opens the file for reading without waiting for a writer, so that a
// named pipe cannot block the open, and without following a link in the last
// element of the path unless followLinks is set.
func openRegular(path string, followLinks bool) (*os.File, error) {
	flags := os.O_RDONLY | syscall.O_NONBLOCK
	if !followLinks {
		flags |= syscall.O_NOFOLLOW
	}

	file, err := os.OpenFile(path, flags, 0)
	if errors.Is(err, syscall.ELOOP) && !followLinks {
		// Opening a link with O_NOFOLLOW fails with this error on every system.
		return nil, ErrNotRegular
	}

	return file, err
}

// checkSingleLink fails with ErrHardLinked when the open file has more than one
// hard link. The count is read from the file that was opened, so it is the count
// of the file that is about to be read.
func checkSingleLink(info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("a file with a link count that cannot be read")
	}

	if uint64(stat.Nlink) > 1 { //nolint:unconvert // Nlink is a different width on each system.
		return ErrHardLinked
	}

	return nil
}

// ownedByUser reports whether the file is owned by the current user or by root.
func ownedByUser(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return true
	}

	return int(stat.Uid) == os.Geteuid() || stat.Uid == 0
}
