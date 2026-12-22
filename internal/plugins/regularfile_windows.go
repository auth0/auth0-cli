//go:build windows

package plugins

import (
	"errors"
	"os"
)

// openRegular opens the file for reading. A link is refused unless followLinks is
// set, by comparing what the path names with what was opened, as Windows has no
// flag that refuses a link.
func openRegular(path string, followLinks bool) (*os.File, error) {
	var before os.FileInfo

	if !followLinks {
		var err error

		before, err = os.Lstat(path)
		if err != nil {
			return nil, err
		}

		if !before.Mode().IsRegular() {
			return nil, ErrNotRegular
		}
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	if before != nil {
		after, err := file.Stat()
		if err != nil {
			_ = file.Close()

			return nil, err
		}

		if !os.SameFile(before, after) {
			_ = file.Close()

			return nil, errors.New("changed while it was opened")
		}
	}

	return file, nil
}

// checkSingleLink does not check the link count on Windows.
func checkSingleLink(os.FileInfo) error {
	return nil
}

// ownedByUser reports whether the file is owned by the current user, which is not
// checked on Windows.
func ownedByUser(os.FileInfo) bool {
	return true
}
