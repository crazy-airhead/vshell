package portforward

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sync"

	"golang.org/x/crypto/ssh"

	"vshell/internal/models"
)

type Manager struct {
	mu        sync.Mutex
	listeners map[string][]net.Listener
	forwards  map[string]*Forward
}

type Forward struct {
	ID           string
	ConnectionID string
	Type         models.ForwardType
	LocalHost    string
	LocalPort    int
	RemoteHost   string
	RemotePort   int
	Listener     net.Listener
	sshClient    *ssh.Client
}

func NewManager() *Manager {
	return &Manager{
		listeners: make(map[string][]net.Listener),
		forwards:  make(map[string]*Forward),
	}
}

func (m *Manager) StartLocal(sshClient *ssh.Client, fwd *models.PortForward) error {
	addr := fmt.Sprintf("%s:%d", fwd.LocalHost, fwd.LocalPort)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}

	f := &Forward{
		ID:           fwd.ID,
		ConnectionID: fwd.ConnectionID,
		Type:         fwd.Type,
		LocalHost:    fwd.LocalHost,
		LocalPort:    fwd.LocalPort,
		RemoteHost:   fwd.RemoteHost,
		RemotePort:   fwd.RemotePort,
		Listener:     listener,
		sshClient:    sshClient,
	}

	m.mu.Lock()
	m.listeners[fwd.ConnectionID] = append(m.listeners[fwd.ConnectionID], listener)
	m.forwards[fwd.ID] = f
	m.mu.Unlock()

	go m.acceptLoop(f)

	return nil
}

func (m *Manager) acceptLoop(f *Forward) {
	for {
		localConn, err := f.Listener.Accept()
		if err != nil {
			return
		}

		remoteAddr := fmt.Sprintf("%s:%d", f.RemoteHost, f.RemotePort)
		remoteConn, err := f.sshClient.Dial("tcp", remoteAddr)
		if err != nil {
			localConn.Close()
			continue
		}

		go func() {
			io.Copy(localConn, remoteConn)
			localConn.Close()
		}()
		go func() {
			io.Copy(remoteConn, localConn)
			remoteConn.Close()
		}()
	}
}

func (m *Manager) Stop(forwardID string) error {
	m.mu.Lock()
	f, ok := m.forwards[forwardID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("forward %s not found", forwardID)
	}
	if err := m.removeLocked(f); err != nil {
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()
	return nil
}

// removeLocked closes the forward's listener and drops it from both maps.
// Double close (listener already stopped by StopAllForConnection / a previous
// stop) counts as success — stop must be idempotent (ISSUE-0031).
func (m *Manager) removeLocked(f *Forward) error {
	delete(m.forwards, f.ID)
	listeners := m.listeners[f.ConnectionID]
	for i, l := range listeners {
		if l == f.Listener {
			m.listeners[f.ConnectionID] = append(listeners[:i], listeners[i+1:]...)
			break
		}
	}
	if len(m.listeners[f.ConnectionID]) == 0 {
		delete(m.listeners, f.ConnectionID)
	}
	return closeListener(f.Listener)
}

// closeListener closes a listener, treating an already-closed one as success.
func closeListener(l net.Listener) error {
	if err := l.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		return err
	}
	return nil
}

// Forward returns the forward by ID, or nil if not found.
func (m *Manager) Forward(id string) (*Forward, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.forwards[id]
	return f, ok
}

// RunningIDs returns the IDs of all currently running forwards.
func (m *Manager) RunningIDs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]string, 0, len(m.forwards))
	for id := range m.forwards {
		ids = append(ids, id)
	}
	return ids
}

// ActiveCount returns the number of running forwards for a connection.
func (m *Manager) ActiveCount(connectionID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.listeners[connectionID])
}

// StopAllForConnection stops every forward of a connection and drops their
// records from the forwards map as well — only closing listeners used to leave
// zombie entries behind that RunningIDs kept reporting as running (ISSUE-0031).
// Returns the stopped forward IDs so callers can notify the UI.
func (m *Manager) StopAllForConnection(connectionID string) []string {
	m.mu.Lock()
	var stopped []string
	for id, f := range m.forwards {
		if f.ConnectionID == connectionID {
			stopped = append(stopped, id)
			_ = m.removeLocked(f)
		}
	}
	m.mu.Unlock()

	return stopped
}

// StopForClient stops only the forwards bound to the given (dead) SSH client
// instance, matched by pointer so a re-dialed client's forwards are untouched.
// Returns the stopped forward IDs.
func (m *Manager) StopForClient(client *ssh.Client) []string {
	m.mu.Lock()
	var stopped []string
	for id, f := range m.forwards {
		if f.sshClient == client {
			stopped = append(stopped, id)
			_ = m.removeLocked(f)
		}
	}
	m.mu.Unlock()

	return stopped
}
