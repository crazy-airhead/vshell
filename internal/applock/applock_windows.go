//go:build windows

package applock

import (
	"errors"
	"os"
	"syscall"
)

const (
	lockfileExclusiveLock     = 0x2
	lockfileFailImmediately   = 0x1
)

// lockFile takes an exclusive, non-blocking lock on the first byte of the
// file via LockFileEx. A lock held by another process surfaces as
// errAlreadyRunning.
func lockFile(f *os.File) error {
	handle := syscall.Handle(f.Fd())
	ol := new(syscall.Overlapped)
	err := syscall.LockFileEx(handle, lockfileExclusiveLock|lockfileFailImmediately, 0, 1, 0, ol)
	if errors.Is(err, syscall.ERROR_LOCK_VIOLATION) || errors.Is(err, syscall.ERROR_SHARING_VIOLATION) {
		return errAlreadyRunning
	}
	return err
}

func unlockFile(f *os.File) error {
	handle := syscall.Handle(f.Fd())
	ol := new(syscall.Overlapped)
	return syscall.UnlockFileEx(handle, 0, 1, 0, ol)
}
