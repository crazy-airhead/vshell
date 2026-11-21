package sftp

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net"
	"os"
	"strconv"
	"sync"
	"testing"

	gossh "golang.org/x/crypto/ssh"

	"github.com/pkg/sftp"

	"vshell/internal/crypto"
	"vshell/internal/models"
	"vshell/internal/ssh"
)

// testSFTPSSHServer is a minimal in-process SSH server that serves the sftp
// subsystem (via github.com/pkg/sftp's server implementation) so manager-level
// tests exercise the full dial → sftp-subsystem handshake → cached-client path.
type testSFTPSSHServer struct {
	ln     net.Listener
	config *gossh.ServerConfig
	root   string // absolute dir the test reads through the sftp protocol

	mu sync.Mutex
	wg sync.WaitGroup
}

func newTestSFTPSSHServer(t *testing.T) *testSFTPSSHServer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	signer, err := gossh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("new signer: %v", err)
	}
	config := &gossh.ServerConfig{
		PasswordCallback: func(conn gossh.ConnMetadata, password []byte) (*gossh.Permissions, error) {
			if conn.User() == "tester" && string(password) == "pw" {
				return &gossh.Permissions{}, nil
			}
			return nil, fmt.Errorf("auth rejected for %q", conn.User())
		},
	}
	config.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &testSFTPSSHServer{ln: ln, config: config, root: t.TempDir()}
	s.wg.Add(1)
	go s.serve()
	t.Cleanup(func() {
		ln.Close()
		s.wg.Wait()
	})
	return s
}

func (s *testSFTPSSHServer) addr() string { return s.ln.Addr().String() }

func (s *testSFTPSSHServer) serve() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go s.handleConn(conn)
	}
}

func (s *testSFTPSSHServer) handleConn(conn net.Conn) {
	defer s.wg.Done()
	sconn, chans, reqs, err := gossh.NewServerConn(conn, s.config)
	if err != nil {
		return
	}
	defer sconn.Close()
	go gossh.DiscardRequests(reqs)

	for newCh := range chans {
		if newCh.ChannelType() != "session" {
			newCh.Reject(gossh.UnknownChannelType, "unsupported")
			continue
		}
		ch, requests, err := newCh.Accept()
		if err != nil {
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handleSession(ch, requests)
		}()
	}
}

func (s *testSFTPSSHServer) handleSession(ch gossh.Channel, requests <-chan *gossh.Request) {
	defer ch.Close()
	for req := range requests {
		if req.Type == "subsystem" {
			var sub struct{ Name string }
			if err := gossh.Unmarshal(req.Payload, &sub); err != nil || sub.Name != "sftp" {
				if req.WantReply {
					req.Reply(false, nil)
				}
				continue
			}
			if req.WantReply {
				req.Reply(true, nil)
			}
			srv, err := sftp.NewServer(ch)
			if err != nil {
				return
			}
			_ = srv.Serve() // returns when the channel closes
			return
		}
		if req.WantReply {
			req.Reply(false, nil)
		}
	}
}

func testCrypto(t *testing.T) *crypto.CryptoService {
	t.Helper()
	// crypto.New() is a process-wide singleton reading VSHELL_ENCRYPTION_KEY;
	// set a fixed key before first use so Encrypt/Decrypt round-trip in tests.
	os.Setenv("VSHELL_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	return crypto.New()
}

// TestGetOrCreateClientRebuildsAfterSSHClientReplaced is the regression test
// for ISSUE-0046: reconnect paths that bypass the last-session cleanup
// (multi-tab reconnect, sidebar re-connect with a lingering dead session,
// keepalive eviction + redial) replace the SSH client while the sftp cache
// still holds a client bound to the dead transport — every later sftp call
// failed with "connection lost" forever. The manager must detect that the
// transport under the cached client is no longer the current one and rebuild.
func TestGetOrCreateClientRebuildsAfterSSHClientReplaced(t *testing.T) {
	srv := newTestSFTPSSHServer(t)
	cryptoSvc := testCrypto(t)
	sshMgr := ssh.NewManager(cryptoSvc, func(string, any) {})
	t.Cleanup(func() { sshMgr.Disconnect("conn-1") }) // release conns before server cleanup wg.Wait
	sftpMgr := NewManager(sshMgr, cryptoSvc, func(string, any) {})

	host, portStr, err := net.SplitHostPort(srv.addr())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("parse port: %v", err)
	}
	enc, err := cryptoSvc.Encrypt("pw")
	if err != nil {
		t.Fatalf("encrypt password: %v", err)
	}
	conn := &models.Connection{
		ID:         "conn-1",
		Host:       host,
		Port:       port,
		Username:   "tester",
		AuthType:   models.AuthPassword,
		Password:   enc,
		UploadPath: "/",
	}

	// First transport, first (cached) sftp client: everything works.
	if err := sshMgr.EnsureClient(conn); err != nil {
		t.Fatalf("ensure client: %v", err)
	}
	first, err := sshMgr.GetSSHClient("conn-1")
	if err != nil {
		t.Fatalf("get ssh client: %v", err)
	}
	if _, err := sftpMgr.GetOrCreateClient("conn-1"); err != nil {
		t.Fatalf("create sftp client: %v", err)
	}
	if _, err := sftpMgr.ReadDir("conn-1", srv.root); err != nil {
		t.Fatalf("read on first transport: %v", err)
	}

	// Poison the cache the way the reconnect paths do: swap the ssh manager's
	// client without any sftp-side invalidation.
	sshMgr.RemoveClient("conn-1")
	if err := sshMgr.EnsureClient(conn); err != nil {
		t.Fatalf("redial after eviction: %v", err)
	}
	second, err := sshMgr.GetSSHClient("conn-1")
	if err != nil {
		t.Fatalf("get ssh client after redial: %v", err)
	}
	if second == first {
		t.Fatal("expected a fresh ssh client instance after evict + redial")
	}

	// The cached sftp client must be rebuilt on the new transport instead of
	// answering every later call with "connection lost" forever.
	if _, err := sftpMgr.ReadDir("conn-1", srv.root); err != nil {
		t.Fatalf("sftp must follow the replaced transport: %v", err)
	}
}
