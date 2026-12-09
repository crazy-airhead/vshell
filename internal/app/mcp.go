package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"vshell/internal/mcp"
	"vshell/internal/models"
)

// ISSUE-0057: GUI-internal MCP service. The listener lives in this process,
// shares the connection pool with the GUI and is gated by a settings toggle
// (default off). Everything AI-facing goes through the narrow mcp.Host
// interface below; credential columns are resolved inside these adapters and
// never cross into the mcp package.

const (
	mcpSettingEnabled = "mcp.enabled"
	mcpSettingPort    = "mcp.port"
	mcpSettingToken   = "mcp.token"

	mcpDefaultPort      = 3773
	mcpServerVersion    = "1.0.0"
	mcpSessionOpenBound = 15 * time.Second // session channel open; matches ssh manager bound
	mcpExecFallbackCap  = 30 * time.Second
	// sftpReadCapSize mirrors the mcp package's read cap (kept as a local
	// constant so the check happens before the read, not inside it).
	sftpReadCapSize = 1 << 20
)

// mcpRuntime holds the listener lifecycle state.
type mcpRuntime struct {
	mu       sync.Mutex
	server   *mcp.Server
	listener net.Listener

	enabled bool
	port    int
	token   string
}

func (a *AppService) mcpRuntime() *mcpRuntime {
	if a.mcp == nil {
		a.mcp = &mcpRuntime{port: mcpDefaultPort}
	}
	return a.mcp
}

// mcpHost adapts AppService to the narrow mcp.Host interface. It keeps the
// dependency arrow app -> mcp one-way: the mcp package never sees
// models.Connection or the crypto service.
type mcpHost struct {
	a *AppService
}

func (h *mcpHost) ListConnections(ctx context.Context) ([]mcp.ConnectionInfo, error) {
	conns, err := h.a.ListConnections()
	if err != nil {
		return nil, err
	}
	out := make([]mcp.ConnectionInfo, 0, len(conns))
	for _, c := range conns {
		out = append(out, mcp.ConnectionInfo{
			ID:       c.ID,
			Name:     c.Name,
			Host:     c.Host,
			Port:     c.Port,
			Username: c.Username,
			AuthType: string(c.AuthType),
		})
	}
	return out, nil
}

// resolveConnection maps a saved connection name (preferred) or id to its
// full row — the only place credential columns are touched on the MCP path.
func (h *mcpHost) resolveConnection(ref string) (*models.Connection, error) {
	if c, err := h.a.getConnectionByID(ref); err == nil {
		return c, nil
	}
	conns, err := h.a.ListConnections()
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, c := range conns {
		if c.Name == ref {
			ids = append(ids, c.ID)
		}
	}
	switch len(ids) {
	case 0:
		return nil, fmt.Errorf("no saved connection matches %q (see list_connections)", ref)
	case 1:
		return h.a.getConnectionByID(ids[0])
	default:
		return nil, fmt.Errorf("connection name %q is ambiguous (%d matches) — use an id from list_connections", ref, len(ids))
	}
}

func (h *mcpHost) Exec(ctx context.Context, connection, command string, timeoutSeconds int) (mcp.ExecResult, error) {
	conn, err := h.resolveConnection(connection)
	if err != nil {
		return mcp.ExecResult{}, err
	}
	// EnsureClient redials half-dead cached clients (0043 self-heal path);
	// a connection the user never opened in the GUI works too.
	if err := h.a.sshManager.EnsureClient(conn); err != nil {
		return mcp.ExecResult{}, fmt.Errorf("connect %q: %w", connection, err)
	}
	client, err := h.a.sshManager.GetSSHClient(conn.ID)
	if err != nil {
		return mcp.ExecResult{}, err
	}
	sess, err := h.a.sshManager.NewSessionWithTimeout(conn.ID, client, mcpSessionOpenBound)
	if err != nil {
		return mcp.ExecResult{}, fmt.Errorf("open session: %w", err)
	}
	defer sess.Close()

	timeout := time.Duration(timeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = mcpExecFallbackCap
	}

	// CombinedOutput blocks until the remote command ends; enforce the tool
	// timeout by killing the session channel (which unblocks the goroutine).
	type result struct {
		out []byte
		err error
	}
	ch := make(chan result, 1)
	go func() {
		out, err := sess.CombinedOutput(command)
		ch <- result{out, err}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-timer.C:
		sess.Close()
		return mcp.ExecResult{}, fmt.Errorf("command timed out after %s — run it backgrounded on the remote host and poll instead", timeout)
	case <-ctx.Done():
		sess.Close()
		return mcp.ExecResult{}, ctx.Err()
	case r := <-ch:
		code := 0
		var exitErr *ssh.ExitError
		if errors.As(r.err, &exitErr) {
			// Non-zero exit is a normal, meaningful result for the caller.
			code = exitErr.ExitStatus()
			r.err = nil
		}
		return mcp.ExecResult{Output: string(r.out), ExitCode: code}, r.err
	}
}

func (h *mcpHost) ListDir(ctx context.Context, connection, path string) ([]mcp.DirEntry, error) {
	conn, err := h.resolveConnection(connection)
	if err != nil {
		return nil, err
	}
	infos, err := h.a.sftpManager.ReadDir(conn.ID, path)
	if err != nil {
		return nil, err
	}
	out := make([]mcp.DirEntry, 0, len(infos))
	for _, fi := range infos {
		out = append(out, mcp.DirEntry{
			Name:    fi.Name,
			Size:    fi.Size,
			Mode:    modeString(fi.Mode),
			ModTime: fi.ModTime,
			IsDir:   fi.IsDir,
		})
	}
	return out, nil
}

func (h *mcpHost) ReadFile(ctx context.Context, connection, path string) (string, error) {
	conn, err := h.resolveConnection(connection)
	if err != nil {
		return "", err
	}
	// Cap before reading so a huge remote file never lands in tool output.
	if fi, err := h.a.sftpManager.Stat(conn.ID, path); err == nil && fi != nil {
		if fi.IsDir {
			return "", fmt.Errorf("%s is a directory", path)
		}
		if fi.Size > sftpReadCapSize {
			return "", fmt.Errorf("%s is %d bytes, sftp_read caps at 1 MiB — read it in ranges via exec (head/tail/dd)", path, fi.Size)
		}
	}
	return h.a.sftpManager.ReadFileContent(conn.ID, path)
}

func (h *mcpHost) WriteFile(ctx context.Context, connection, path, content string) (int64, error) {
	conn, err := h.resolveConnection(connection)
	if err != nil {
		return 0, err
	}
	if err := h.a.sftpManager.WriteFileContent(conn.ID, path, content); err != nil {
		return 0, err
	}
	return int64(len(content)), nil
}

// modeString renders the sftp FileMode bits as a ls-style string.
func modeString(mode uint32) string {
	return fmt.Sprintf("%v", os.FileMode(mode))
}

// --- settings bindings (frontend settings UI) ---

// MCPConfigView is the settings-UI view of the MCP service. The token is
// included so the user can paste it into their AI client configuration; the
// frontend is the same trust domain as the app (it can already call
// GetPassword), so this does not widen the AI-facing surface.
type MCPConfigView struct {
	Enabled bool   `json:"enabled"`
	Port    int    `json:"port"`
	Token   string `json:"token"`
	URL     string `json:"url"`
	Running bool   `json:"running"`
}

// MCPGetConfig returns the current MCP service configuration.
func (a *AppService) MCPGetConfig() MCPConfigView {
	r := a.mcpRuntime()
	r.mu.Lock()
	defer r.mu.Unlock()
	return MCPConfigView{
		Enabled: r.enabled,
		Port:    r.port,
		Token:   r.token,
		URL:     mcpURL(r.port),
		Running: r.listener != nil,
	}
}

// MCPSetConfig persists and applies the toggle + port. Port changes restart
// the listener; disabling stops it.
func (a *AppService) MCPSetConfig(enabled bool, port int) error {
	if port < 1024 || port > 65535 {
		return fmt.Errorf("port %d out of range (1024-65535)", port)
	}
	r := a.mcpRuntime()
	r.mu.Lock()
	r.enabled, r.port = enabled, port
	r.mu.Unlock()

	if err := a.db.SetSetting(mcpSettingEnabled, boolSetting(enabled)); err != nil {
		return err
	}
	if err := a.db.SetSetting(mcpSettingPort, strconv.Itoa(port)); err != nil {
		return err
	}
	return a.mcpApply()
}

// MCPRegenerateToken rotates the bearer token (clients must be reconfigured).
func (a *AppService) MCPRegenerateToken() (string, error) {
	token, err := generateMCPToken()
	if err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	if err := a.db.SetSetting(mcpSettingToken, token); err != nil {
		return "", err
	}
	r := a.mcpRuntime()
	r.mu.Lock()
	r.token = token
	running := r.server != nil
	r.mu.Unlock()
	if running {
		r.server.SetToken(token)
	}
	return token, nil
}

// --- lifecycle (ServiceStartup / ServiceShutdown) ---

// mcpInit loads persisted settings, minting a token on first run, and starts
// the listener when enabled. A bind failure is logged, never fatal: the GUI
// must come up regardless, and the settings UI shows the stopped state.
func (a *AppService) mcpInit() {
	token, err := a.db.GetSetting(mcpSettingToken)
	if err != nil {
		log.Printf("mcp: load token: %v", err)
		return
	}
	if token == "" {
		if token, err = generateMCPToken(); err != nil {
			log.Printf("mcp: generate token: %v", err)
			return
		}
		if err := a.db.SetSetting(mcpSettingToken, token); err != nil {
			log.Printf("mcp: persist token: %v", err)
			return
		}
	}
	port := mcpDefaultPort
	if v, err := a.db.GetSetting(mcpSettingPort); err == nil && v != "" {
		if p := parsePortSetting(v); p > 0 {
			port = p
		}
	}
	enabled, _ := a.db.GetSetting(mcpSettingEnabled)

	r := a.mcpRuntime()
	r.mu.Lock()
	r.enabled = enabled == "1"
	r.port = port
	r.token = token
	r.mu.Unlock()

	if r.enabled {
		if err := a.mcpApply(); err != nil {
			log.Printf("mcp: start listener: %v", err)
		}
	}
}

func (a *AppService) mcpShutdown() {
	if a.mcp != nil {
		_ = a.mcp.stop()
	}
}

// mcpApply reconciles the running listener with the persisted settings.
func (a *AppService) mcpApply() error {
	r := a.mcpRuntime()
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.enabled {
		return r.stopLocked()
	}
	if r.listener != nil && r.port == portOf(r.listener.Addr()) {
		return nil // already serving on the right port
	}
	if err := r.stopLocked(); err != nil {
		log.Printf("mcp: stop old listener: %v", err)
	}

	server := mcp.NewServer(&mcpHost{a: a}, mcp.Options{Token: r.token, Version: mcpServerVersion})
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", r.port))
	if err != nil {
		return fmt.Errorf("listen on 127.0.0.1:%d: %w", r.port, err)
	}
	hs := &http.Server{
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	r.server, r.listener = server, listener
	go func() {
		if err := hs.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Printf("mcp: serve: %v", err)
		}
	}()
	log.Printf("mcp: serving on http://%s (bearer auth)", listener.Addr())
	return nil
}

// stop shuts the listener down; stopLocked is the locked inner half.
func (r *mcpRuntime) stop() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stopLocked()
}

func (r *mcpRuntime) stopLocked() error {
	if r.listener == nil {
		return nil
	}
	listener := r.listener
	r.listener, r.server = nil, nil
	// Closing the listener unblocks Serve (http.ErrServerClosed); an
	// in-flight request finishes on its already-accepted connection.
	return listener.Close()
}

// --- small helpers ---

func mcpURL(port int) string {
	return fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
}

func boolSetting(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func parsePortSetting(v string) int {
	n, err := strconv.Atoi(v)
	if err != nil || n < 1024 || n > 65535 {
		return 0
	}
	return n
}

func portOf(addr net.Addr) int {
	if tcp, ok := addr.(*net.TCPAddr); ok {
		return tcp.Port
	}
	return 0
}

func generateMCPToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
