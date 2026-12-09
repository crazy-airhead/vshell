package mcp

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// MCP protocol version negotiated with clients. Requests naming any version in
// knownVersions get an echo; anything else gets our latest (spec: server picks
// its supported version when the client offers an unknown one).
const (
	protocolVersion = "2025-06-18"
	serverName      = "vshell"
	// maxRequestBytes bounds one HTTP request body (tools/call sftp_write
	// carries file content inline; 10 MiB is generous for config files).
	maxRequestBytes = 10 << 20
)

var knownVersions = map[string]bool{
	"2024-11-05": true,
	"2025-03-26": true,
	"2025-06-18": true,
}

// JSON-RPC error codes (subset used here).
const (
	errParse     = -32700
	errInvalid   = -32600
	errMethod    = -32601
	errParams    = -32602
	errInternal  = -32603
	errTransport = -32000
)

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Options configures a Server.
type Options struct {
	// Token is the mandatory bearer credential for the local endpoint.
	Token string
	// Version is reported in serverInfo (app version).
	Version string
}

// Server is the stateless MCP server: one endpoint, bearer-token auth, the
// five credential-free tools of tools.go. No sessions, no SSE listening
// channel — every request is a self-contained POST answered with JSON.
type Server struct {
	mu         sync.RWMutex
	token      string
	host       Host
	serverInfo map[string]any
}

func NewServer(host Host, opts Options) *Server {
	return &Server{
		token: opts.Token,
		host:  host,
		serverInfo: map[string]any{
			"name":    serverName,
			"version": opts.Version,
		},
	}
}

// SetToken rotates the bearer credential in place (token regeneration from
// the settings UI while the listener keeps running).
func (s *Server) SetToken(token string) {
	s.mu.Lock()
	s.token = token
	s.mu.Unlock()
}

// Handler returns the http.Handler serving the MCP endpoint. Bind it to
// 127.0.0.1 only; the bearer check below is the second line of defense.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(s.serveHTTP)
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	// GET would announce an SSE listening channel (server-initiated messages);
	// this server is POST-only, so refuse everything else explicitly.
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "MCP endpoint accepts POST only", http.StatusMethodNotAllowed)
		return
	}

	// Origin guard (MCP spec hardening): browsers attach Origin to cross-site
	// requests, so a malicious page probing 127.0.0.1 gets cut here even
	// before the token check.
	if origin := r.Header.Get("Origin"); origin != "" && !localOrigin(origin) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}

	if !s.authorized(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="vshell-mcp"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	ct := r.Header.Get("Content-Type")
	if media := strings.TrimSpace(strings.Split(ct, ";")[0]); media != "application/json" {
		http.Error(w, "unsupported content type", http.StatusUnsupportedMediaType)
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0", ID: nil,
			Error: &rpcError{Code: errParse, Message: err.Error()},
		})
		return
	}

	// A request may be a single message or a batch (2025-03-26 clients still
	// batch); answer in the same shape.
	var msgs []rpcMessage
	if isBatch(body) {
		if err := json.Unmarshal(body, &msgs); err != nil {
			writeRPCError(w, nil, errParse, "parse error")
			return
		}
	} else {
		var single rpcMessage
		if err := json.Unmarshal(body, &single); err != nil {
			writeRPCError(w, nil, errParse, "parse error")
			return
		}
		if single.JSONRPC == "" && single.Method == "" {
			writeRPCError(w, nil, errInvalid, "not a JSON-RPC message")
			return
		}
		msgs = []rpcMessage{single}
	}

	var responses []rpcResponse
	for _, msg := range msgs {
		if !isNotification(msg) {
			responses = append(responses, s.dispatch(msg))
		}
	}

	if len(responses) == 0 {
		// Notifications only: acknowledge, no body.
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if isBatch(body) {
		writeJSON(w, http.StatusOK, responses)
		return
	}
	writeJSON(w, http.StatusOK, responses[0])
}

// dispatch routes one JSON-RPC message to its handler.
func (s *Server) dispatch(msg rpcMessage) rpcResponse {
	switch msg.Method {
	case "initialize":
		return s.handleInitialize(msg)
	case "notifications/initialized", "notifications/cancelled", "notifications/roots/list_changed":
		return rpcResponse{JSONRPC: "2.0", ID: msg.ID} // unreachable for notifications; keeps linters honest
	case "ping":
		return ok(msg, map[string]any{})
	case "tools/list":
		return ok(msg, map[string]any{"tools": toolDefinitions()})
	case "tools/call":
		return s.handleToolsCall(msg)
	default:
		if strings.HasPrefix(msg.Method, "notifications/") {
			return rpcResponse{JSONRPC: "2.0", ID: msg.ID}
		}
		return errResp(msg, errMethod, fmt.Sprintf("method %q not found", msg.Method))
	}
}

func (s *Server) handleInitialize(msg rpcMessage) rpcResponse {
	var params struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(msg.Params, &params)

	negotiated := protocolVersion
	if knownVersions[params.ProtocolVersion] {
		negotiated = params.ProtocolVersion
	}

	result := map[string]any{
		"protocolVersion": negotiated,
		"capabilities": map[string]any{
			"tools": map[string]any{},
		},
		"serverInfo":   s.serverInfo,
		"instructions": instructions,
	}
	return ok(msg, result)
}

// authorized verifies the mandatory bearer token in constant time.
func (s *Server) authorized(r *http.Request) bool {
	s.mu.RLock()
	token := s.token
	s.mu.RUnlock()
	if token == "" {
		return false // no token configured: fail closed
	}
	const prefix = "Bearer "
	auth := r.Header.Get("Authorization")
	if len(auth) <= len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
		return false
	}
	supplied := auth[len(prefix):]
	return subtle.ConstantTimeCompare([]byte(supplied), []byte(token)) == 1
}

// localOrigin reports whether an Origin header points at the loopback
// interface (the app's own webview origin).
func localOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func ok(msg rpcMessage, result any) rpcResponse {
	return rpcResponse{JSONRPC: "2.0", ID: msg.ID, Result: result}
}

func errResp(msg rpcMessage, code int, message string) rpcResponse {
	return rpcResponse{JSONRPC: "2.0", ID: msg.ID, Error: &rpcError{Code: code, Message: message}}
}

func writeRPCError(w http.ResponseWriter, id json.RawMessage, code int, message string) {
	writeJSON(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: message}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// isNotification: JSON-RPC notification = no id (or explicit null).
func isNotification(msg rpcMessage) bool {
	return len(msg.ID) == 0 || string(msg.ID) == "null"
}

func isBatch(body []byte) bool {
	for _, c := range body {
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			continue
		}
		return c == '['
	}
	return false
}
