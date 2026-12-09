package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeHost records calls and returns canned data.
type fakeHost struct {
	listConns  []ConnectionInfo
	execResult ExecResult
	execErr    error
	dirEntries []DirEntry
	dirErr     error
	fileBody   string
	fileErr    error
	written    int64
	writeErr   error

	execCalls  int
	readCalls  int
	writeCalls int
}

func (f *fakeHost) ListConnections(ctx context.Context) ([]ConnectionInfo, error) {
	return f.listConns, nil
}

func (f *fakeHost) Exec(ctx context.Context, connection, command string, timeoutSeconds int) (ExecResult, error) {
	f.execCalls++
	if f.execErr != nil {
		return ExecResult{}, f.execErr
	}
	return f.execResult, nil
}

func (f *fakeHost) ListDir(ctx context.Context, connection, path string) ([]DirEntry, error) {
	if f.dirErr != nil {
		return nil, f.dirErr
	}
	return f.dirEntries, nil
}

func (f *fakeHost) ReadFile(ctx context.Context, connection, path string) (string, error) {
	f.readCalls++
	if f.fileErr != nil {
		return "", f.fileErr
	}
	return f.fileBody, nil
}

func (f *fakeHost) WriteFile(ctx context.Context, connection, path, content string) (int64, error) {
	f.writeCalls++
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	return int64(len(content)), nil
}

const testToken = "sekrit-token"

func newTestServer(t *testing.T, host Host) *httptest.Server {
	t.Helper()
	if host == nil {
		host = &fakeHost{}
	}
	srv := NewServer(host, Options{Token: testToken, Version: "0.0.0-test"})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func post(t *testing.T, ts *httptest.Server, body string, mutate func(*http.Request)) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+testToken)
	if mutate != nil {
		mutate(req)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, readErr := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if readErr != nil {
			break
		}
	}
	return resp, sb.String()
}

func rpcBody(method string, id int, params string) string {
	p := ""
	if params != "" {
		p = `, "params": ` + params
	}
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q%s}`, id, method, p)
}

func TestUnauthorized(t *testing.T) {
	ts := newTestServer(t, nil)

	// no token
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(rpcBody("ping", 1, "")))
	req.Header.Set("Content-Type", "application/json")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing token: want 401, got %d", resp.StatusCode)
	}
	if resp.Header.Get("WWW-Authenticate") == "" {
		t.Fatal("want WWW-Authenticate challenge on 401")
	}

	// wrong token
	_, body := post(t, ts, rpcBody("ping", 1, ""), func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer wrong")
	})
	if !strings.Contains(body, "unauthorized") {
		// httptest.Error writes plain text; status was checked implicitly by body
		t.Fatalf("wrong token should be refused, got body %q", body)
	}
}

func TestNonPostRejected(t *testing.T) {
	ts := newTestServer(t, nil)
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET: want 405, got %d", resp.StatusCode)
	}
	if allow := resp.Header.Get("Allow"); !strings.Contains(allow, "POST") {
		t.Fatalf("want Allow: POST, got %q", allow)
	}
}

func TestOriginGuard(t *testing.T) {
	ts := newTestServer(t, nil)

	// external origin → 403
	_, body := post(t, ts, rpcBody("ping", 1, ""), func(r *http.Request) {
		r.Header.Set("Origin", "https://evil.example")
	})
	if !strings.Contains(body, "origin not allowed") {
		t.Fatalf("external origin should be forbidden, got %q", body)
	}

	// loopback origin (the app's own webview) → allowed
	resp, _ := post(t, ts, rpcBody("ping", 1, ""), func(r *http.Request) {
		r.Header.Set("Origin", "http://127.0.0.1:9245")
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("loopback origin should pass, got %d", resp.StatusCode)
	}
}

func TestWrongContentType(t *testing.T) {
	ts := newTestServer(t, nil)
	_, body := post(t, ts, rpcBody("ping", 1, ""), func(r *http.Request) {
		r.Header.Set("Content-Type", "text/plain")
	})
	if !strings.Contains(body, "unsupported content type") {
		t.Fatalf("want 415 body, got %q", body)
	}
}

func TestInitialize(t *testing.T) {
	ts := newTestServer(t, nil)
	_, body := post(t, ts, rpcBody("initialize", 1, `{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1"}}`), nil)

	var resp struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
			Capabilities    struct {
				Tools map[string]any `json:"tools"`
			} `json:"capabilities"`
			ServerInfo   map[string]any `json:"serverInfo"`
			Instructions string         `json:"instructions"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatalf("initialize response: %v\n%s", err, body)
	}
	if resp.Result.ProtocolVersion != "2025-03-26" {
		t.Fatalf("want client version echoed, got %q", resp.Result.ProtocolVersion)
	}
	if resp.Result.Capabilities.Tools == nil {
		t.Fatal("want tools capability")
	}
	if resp.Result.ServerInfo["name"] != serverName {
		t.Fatalf("want serverInfo.name %q, got %v", serverName, resp.Result.ServerInfo["name"])
	}
	if resp.Result.Instructions == "" {
		t.Fatal("want usage instructions")
	}
	// unknown client version → server picks its latest
	_, body = post(t, ts, rpcBody("initialize", 2, `{"protocolVersion":"1999-01-01"}`), nil)
	if !strings.Contains(body, protocolVersion) {
		t.Fatalf("unknown version should negotiate to %s, got %s", protocolVersion, body)
	}
}

func TestToolsListZeroCredentials(t *testing.T) {
	ts := newTestServer(t, nil)
	_, body := post(t, ts, rpcBody("tools/list", 1, ""), nil)

	var resp struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatalf("tools/list: %v\n%s", err, body)
	}
	if len(resp.Result.Tools) != 5 {
		t.Fatalf("want 5 tools, got %d", len(resp.Result.Tools))
	}
	names := map[string]bool{}
	for _, tool := range resp.Result.Tools {
		names[tool["name"].(string)] = true
		if _, ok := tool["inputSchema"]; !ok {
			t.Fatalf("tool %v missing inputSchema", tool["name"])
		}
		// Credential isolation is structural: input schema property names must
		// not carry credential fields (auth_type "password" is a legitimate
		// enum value and is checked by key name, not by scanning free text).
		schema, _ := tool["inputSchema"].(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		for key := range props {
			lower := strings.ToLower(key)
			for _, banned := range []string{"password", "passphrase", "private_key", "privatekey"} {
				if strings.Contains(lower, banned) {
					t.Fatalf("tool %s input schema must not carry credential field %q", tool["name"], key)
				}
			}
		}
	}
	for _, want := range []string{"list_connections", "exec", "sftp_list", "sftp_read", "sftp_write"} {
		if !names[want] {
			t.Fatalf("missing tool %q", want)
		}
	}
}

func parseResult(t *testing.T, body string) (map[string]any, bool) {
	t.Helper()
	var resp struct {
		Result map[string]any `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatalf("bad response %q: %v", body, err)
	}
	return resp.Result, resp.Error != nil
}

func TestToolsCallDispatch(t *testing.T) {
	host := &fakeHost{
		listConns:  []ConnectionInfo{{ID: "c1", Name: "web-1", Host: "10.0.0.5", Port: 22, Username: "root", AuthType: "password"}},
		execResult: ExecResult{Output: "Linux web-1", ExitCode: 0},
		dirEntries: []DirEntry{{Name: "app.ini", Size: 42, Mode: "-rw-------", ModTime: 1700000000, IsDir: false}},
		fileBody:   "FORGEJO__database__PASSWD = x",
	}
	ts := newTestServer(t, host)

	// list_connections
	_, body := post(t, ts, rpcBody("tools/call", 1, `{"name":"list_connections","arguments":{}}`), nil)
	result, hasErr := parseResult(t, body)
	if hasErr || result["isError"] == true {
		t.Fatalf("list_connections should succeed: %s", body)
	}
	content := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(content, `"web-1"`) || !strings.Contains(content, `"10.0.0.5"`) {
		t.Fatalf("listing should carry host info, got %q", content)
	}
	// Credential-free by construction: exactly the six safe fields.
	var listed []map[string]any
	if err := json.Unmarshal([]byte(content), &listed); err != nil {
		t.Fatalf("listing should be JSON: %v", err)
	}
	if len(listed) != 1 {
		t.Fatalf("want 1 connection, got %d", len(listed))
	}
	if len(listed[0]) != 6 {
		t.Fatalf("listing must expose exactly id/name/host/port/username/auth_type, got %d keys", len(listed[0]))
	}

	// exec
	_, body = post(t, ts, rpcBody("tools/call", 2, `{"name":"exec","arguments":{"connection":"web-1","command":"uname -a","timeout_seconds":5}}`), nil)
	result, _ = parseResult(t, body)
	content = result["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(content, "exit_code: 0") || !strings.Contains(content, "Linux web-1") {
		t.Fatalf("exec result unexpected: %q", content)
	}
	if host.execCalls != 1 {
		t.Fatalf("host.Exec not called once, got %d", host.execCalls)
	}

	// sftp_list
	_, body = post(t, ts, rpcBody("tools/call", 3, `{"name":"sftp_list","arguments":{"connection":"web-1","path":"/data"}}`), nil)
	result, _ = parseResult(t, body)
	content = result["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(content, `"app.ini"`) || !strings.Contains(content, `"is_dir": false`) {
		t.Fatalf("sftp_list result unexpected: %q", content)
	}

	// sftp_read
	_, body = post(t, ts, rpcBody("tools/call", 4, `{"name":"sftp_read","arguments":{"connection":"web-1","path":"/data/app.ini"}}`), nil)
	result, _ = parseResult(t, body)
	content = result["content"].([]any)[0].(map[string]any)["text"].(string)
	if content != host.fileBody {
		t.Fatalf("sftp_read should pass content through, got %q", content)
	}

	// sftp_write
	_, body = post(t, ts, rpcBody("tools/call", 5, `{"name":"sftp_write","arguments":{"connection":"web-1","path":"/opt/x.yml","content":"a: 1"}}`), nil)
	result, _ = parseResult(t, body)
	content = result["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(content, "wrote 4 bytes") {
		t.Fatalf("sftp_write result unexpected: %q", content)
	}
	if host.writeCalls != 1 {
		t.Fatalf("host.WriteFile not called")
	}
}

func TestToolsCallErrors(t *testing.T) {
	ts := newTestServer(t, &fakeHost{
		execErr:  errors.New("no active session for connection web-1"),
		dirErr:   errors.New("sftp: file not found"),
		writeErr: errors.New("permission denied"),
	})

	// host failure → isError tool result, not transport error
	_, body := post(t, ts, rpcBody("tools/call", 1, `{"name":"exec","arguments":{"connection":"web-1","command":"ls"}}`), nil)
	result, _ := parseResult(t, body)
	if result["isError"] != true {
		t.Fatalf("host error should surface as isError result: %s", body)
	}

	// missing arguments → isError tool result (invalid use)
	_, body = post(t, ts, rpcBody("tools/call", 2, `{"name":"exec","arguments":{"command":"ls"}}`), nil)
	result, _ = parseResult(t, body)
	if result["isError"] != true {
		t.Fatalf("missing connection should be isError: %s", body)
	}

	// unknown tool → isError
	_, body = post(t, ts, rpcBody("tools/call", 3, `{"name":"get_password","arguments":{"connection":"web-1"}}`), nil)
	result, _ = parseResult(t, body)
	if result["isError"] != true {
		t.Fatalf("unknown tool should be isError: %s", body)
	}
	content := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(content, "unknown tool") {
		t.Fatalf("want unknown tool message, got %q", content)
	}

	// malformed params (no name) → JSON-RPC error
	_, body = post(t, ts, rpcBody("tools/call", 4, `{"arguments":{}}`), nil)
	if !strings.Contains(body, `"code":-32602`) {
		t.Fatalf("missing tool name should be -32602, got %s", body)
	}
}

func TestNotificationsAndBatch(t *testing.T) {
	ts := newTestServer(t, nil)

	// notification (no id) → 202, no body
	resp, body := post(t, ts, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil)
	if resp.StatusCode != http.StatusAccepted || body != "" {
		t.Fatalf("notification: want 202 empty, got %d %q", resp.StatusCode, body)
	}

	// batch of request+notification → array with single response
	_, body = post(t, ts, `[`+rpcBody("ping", 1, "")+`,{"jsonrpc":"2.0","method":"notifications/initialized"}]`, nil)
	if !strings.HasPrefix(body, "[") || !strings.Contains(body, `"id":1`) {
		t.Fatalf("batch should answer an array: %q", body)
	}

	// parse error
	_, body = post(t, ts, `{not json`, nil)
	if !strings.Contains(body, `"code":-32700`) {
		t.Fatalf("parse error should be -32700, got %s", body)
	}

	// unknown method
	_, body = post(t, ts, rpcBody("resources/list", 9, ""), nil)
	if !strings.Contains(body, `"code":-32601`) {
		t.Fatalf("unknown method should be -32601, got %s", body)
	}
}

func TestSetToken(t *testing.T) {
	host := &fakeHost{}
	srv := NewServer(host, Options{Token: "old", Version: "x"})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// old token works
	resp, _ := post(t, ts, rpcBody("ping", 1, ""), func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer old")
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("old token should work, got %d", resp.StatusCode)
	}

	srv.SetToken("new")
	resp, _ = post(t, ts, rpcBody("ping", 2, ""), func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer new")
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("new token should work after rotate, got %d", resp.StatusCode)
	}
	resp, _ = post(t, ts, rpcBody("ping", 3, ""), func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer old")
	})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old token must stop working after rotate, got %d", resp.StatusCode)
	}
}
