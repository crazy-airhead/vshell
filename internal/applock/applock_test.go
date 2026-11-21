package applock

import (
	"path/filepath"
	"testing"
)

// TestAcquireExclusive verifies the double-open guard: a second Acquire while
// the lock is held must fail with errAlreadyRunning (even from the same
// process — flock conflicts across separate open file descriptions), and the
// lock must be re-acquirable after release.
func TestAcquireExclusive(t *testing.T) {
	// Point the lock at a temp dir: a real vShell instance running on this
	// machine holds the user-dir lock and would otherwise fail the suite.
	dir := t.TempDir()
	orig := lockPath
	lockPath = func() (string, error) { return filepath.Join(dir, "vshell.lock"), nil }
	defer func() { lockPath = orig }()

	release, err := Acquire()
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}

	if _, err := Acquire(); !ErrAlreadyRunning(err) {
		t.Fatalf("second acquire: want errAlreadyRunning, got %v", err)
	}

	release()

	release2, err := Acquire()
	if err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	release2()
}
