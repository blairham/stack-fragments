// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package lock

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// acquire takes an exclusive lock on the file at path, creating it, and
// returns the function that releases it.
func acquire(path string) (func() error, error) {
	f, err := os.OpenFile(filepath.Clean(path), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	h := windows.Handle(f.Fd())
	ol := new(windows.Overlapped)
	if err := windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, ol); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return func() error {
		return errors.Join(windows.UnlockFileEx(h, 0, 1, 0, ol), f.Close())
	}, nil
}
