package portforward

import (
	"net"
	"testing"

	"golang.org/x/crypto/ssh"

	"vshell/internal/models"
)

func newTestForward(t *testing.T, m *Manager, id, connectionID string, client *ssh.Client) *Forward {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	f := &Forward{
		ID:           id,
		ConnectionID: connectionID,
		Type:         models.ForwardLocal,
		Listener:     listener,
		sshClient:    client,
	}
	m.mu.Lock()
	m.forwards[f.ID] = f
	m.listeners[connectionID] = append(m.listeners[connectionID], listener)
	m.mu.Unlock()
	return f
}

func runningCount(m *Manager) int { return len(m.RunningIDs()) }

// Stop on an already-closed listener must count as success (ISSUE-0031):
// StopAllForConnection used to leave zombies that failed every later stop.
func TestStopToleratesDoubleClose(t *testing.T) {
	m := NewManager()
	f := newTestForward(t, m, "a", "c1", nil)

	// Close behind the manager's back, then Stop must still succeed.
	if err := f.Listener.Close(); err != nil {
		t.Fatalf("pre-close: %v", err)
	}
	if err := m.Stop("a"); err != nil {
		t.Fatalf("stop on closed listener: %v", err)
	}
	if got := runningCount(m); got != 0 {
		t.Fatalf("running after stop = %d, want 0", got)
	}
	if _, ok := m.Forward("a"); ok {
		t.Fatal("forward record still present after stop")
	}
}

func TestStopAllForConnectionCleansForwards(t *testing.T) {
	m := NewManager()
	newTestForward(t, m, "a1", "c1", nil)
	newTestForward(t, m, "a2", "c1", nil)
	newTestForward(t, m, "b1", "c2", nil)

	stopped := m.StopAllForConnection("c1")
	if len(stopped) != 2 {
		t.Fatalf("stopped ids = %v, want 2 entries", stopped)
	}
	if got := runningCount(m); got != 1 {
		t.Fatalf("running after stop-all = %d, want 1 (other connection)", got)
	}
	if _, ok := m.Forward("a1"); ok {
		t.Error("forward a1 record not cleaned from forwards map")
	}
	if _, ok := m.Forward("a2"); ok {
		t.Error("forward a2 record not cleaned from forwards map")
	}
	if m.ActiveCount("c1") != 0 {
		t.Error("ActiveCount(c1) != 0 after stop-all")
	}
	// Other connection untouched.
	if _, ok := m.Forward("b1"); !ok {
		t.Error("forward b1 on other connection was stopped")
	}
}

// StopForClient matches by client pointer so a re-dialed client's forwards
// survive eviction of the dead instance.
func TestStopForClientMatchesPointer(t *testing.T) {
	m := NewManager()
	dead := &ssh.Client{}
	fresh := &ssh.Client{}
	newTestForward(t, m, "dead1", "c1", dead)
	newTestForward(t, m, "fresh1", "c1", fresh)

	stopped := m.StopForClient(dead)
	if len(stopped) != 1 || stopped[0] != "dead1" {
		t.Fatalf("stopped ids = %v, want [dead1]", stopped)
	}
	if _, ok := m.Forward("fresh1"); !ok {
		t.Error("forward on fresh client was stopped")
	}
	if _, ok := m.Forward("dead1"); ok {
		t.Error("forward on dead client not removed")
	}
}
