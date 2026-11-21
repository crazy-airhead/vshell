// Package applock guards against launching a second vShell instance (ISSUE-0044).
// Two instances would share the same SQLite store and hold two divergent sets
// of SSH clients — duplicate windows that confuse users and occasional
// SQLITE_BUSY on write contention. One process owns the app at a time; the
// OS releases the lock when the process exits, crash included.
package applock

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// errAlreadyRunning is returned by Acquire when another instance holds the
// lock. Callers should inform the user (see AlertAlreadyRunning) and exit.
var errAlreadyRunning = errors.New("another vShell instance is already running")

// ErrAlreadyRunning reports whether err means "another instance holds the
// lock" (as opposed to a local failure creating/locking the file).
func ErrAlreadyRunning(err error) bool {
	return errors.Is(err, errAlreadyRunning)
}

// lockPath resolves the lock file location. It is a var so tests can point it
// at a temp dir: a real vShell instance running on the same machine would
// otherwise hold the lock and fail the suite (ISSUE-0044).
var lockPath = func() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "vshell", "vshell.lock"), nil
}

// Acquire takes an exclusive, non-blocking lock on
// <UserConfigDir>/vshell/vshell.lock. On success it returns a release func;
// when the lock is held elsewhere it returns errAlreadyRunning. The lock is
// advisory: it only guards against other vShell instances, which is the point.
func Acquire() (func(), error) {
	path, err := lockPath()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, err
	}
	return func() { unlockFile(f); f.Close() }, nil
}

// AlertAlreadyRunning shows a best-effort native notification that another
// instance is running. Best-effort: any failure is silent — the process exits
// either way, and stderr carries the reason.
func AlertAlreadyRunning() {
	msg := "vShell 已在运行（is already running）."
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("osascript", "-e",
			`display dialog "`+msg+`" with title "vShell" buttons {"OK"} default button 1`)
	case "windows":
		script := `Add-Type -AssemblyName PresentationFramework; ` +
			`[System.Windows.MessageBox]::Show('` + msg + `','vShell')`
		cmd = exec.Command("powershell", "-NoProfile", "-Command", script)
	case "linux":
		cmd = exec.Command("notify-send", "vShell", msg)
	default:
		return
	}
	_ = cmd.Start()
}
