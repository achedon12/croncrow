package launchd

import (
	"errors"
	"os"
)

// launchd only exists on macOS: on Windows no file passes the checks.

var errNotOwned = errors.New("not supported on Windows")

func openOwned(string, uint32, bool) (*os.File, os.FileInfo, uint64, error) {
	return nil, nil, 0, errNotOwned
}

func dirOwner(string) (uint32, bool) { return 0, false }

type fileID struct {
	ino uint64
}

func idOf(os.FileInfo) (fileID, bool) { return fileID{}, false }
