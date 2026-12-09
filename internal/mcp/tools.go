package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// execTimeoutDefault / execTimeoutMax bound the exec tool; sftpReadCap caps
// sftp_read (checked via remote Stat before reading).
const (
	execTimeoutDefault = 30
	execTimeoutMax     = 600
	sftpReadCap        = 1 << 20 // 1 MiB
)

// instructions is returned during initialize and doubles as the contract the
// tools rely on (ISSUE-0057 场景验证: sudo constraint, long-task posture,
// remote-secret hygiene).
const instructions = `vshell exposes saved SSH connections as credential-free tools. Connections are addressed by their saved name (or id) as returned by list_connections; stored passwords/private keys are resolved inside vshell and are never visible to you. Constraints: (1) exec is non-interactive — it cannot answer sudo password prompts, so use root or passwordless-sudo connections; (2) for long-running work (package installs, image pulls) start it backgrounded on the remote host (systemd-run --user / nohup ... >log 2>&1 &) and poll the log with short exec calls instead of one long call; (3) when a task generates secrets (DB passwords, tokens), create them on the remote host with shell redirection (openssl rand -hex 24 > file; chmod 600 file) rather than passing them through tools, so they never enter this conversation.`

type toolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func toolDefinitions() []toolDef {
	str := func(desc string) map[string]any {
		return map[string]any{"type": "string", "description": desc}
	}
	return []toolDef{
		{
			Name: "list_connections",
			Description: "List the SSH connections saved in vshell (id, name, host, port, username, auth_type). " +
				"Use a returned name (or id) as the `connection` argument of the other tools. " +
				"Stored credentials are never part of the output.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "required": []string{}},
		},
		{
			Name:        "exec",
			Description: "Run a shell command on a remote server over SSH and get combined stdout+stderr plus the exit code. Non-interactive: cannot answer sudo password prompts — use root or passwordless-sudo connections. For installs, image pulls and other slow work, start it backgrounded on the remote host and poll with short exec calls.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"connection":      str("Connection name (preferred) or id, as returned by list_connections."),
					"command":         str("Shell command to run, e.g. \"uname -a\" or \"systemctl --user status podman.socket\"."),
					"timeout_seconds": map[string]any{"type": "integer", "description": "Kill the command after this many seconds (default 30, max 600)."},
				},
				"required": []string{"connection", "command"},
			},
		},
		{
			Name:        "sftp_list",
			Description: "List a directory on a remote server over SFTP (name, size, mode, mod_time, is_dir).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"connection": str("Connection name (preferred) or id, as returned by list_connections."),
					"path":       str("Absolute remote directory path, e.g. \"/etc/nginx\" or \"~/forgejo\"."),
				},
				"required": []string{"connection", "path"},
			},
		},
		{
			Name:        "sftp_read",
			Description: "Read a remote text file over SFTP (UTF-8, max 1 MiB). Use for configs, logs and scripts.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"connection": str("Connection name (preferred) or id, as returned by list_connections."),
					"path":       str("Absolute remote file path."),
				},
				"required": []string{"connection", "path"},
			},
		},
		{
			Name:        "sftp_write",
			Description: "Create or overwrite a remote text file over SFTP (UTF-8). Do NOT use for freshly generated secrets (DB passwords, tokens) — write those with shell redirection inside exec so they never enter the conversation.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"connection": str("Connection name (preferred) or id, as returned by list_connections."),
					"path":       str("Absolute remote file path to create or overwrite."),
					"content":    str("Full file content (existing content is replaced)."),
				},
				"required": []string{"connection", "path", "content"},
			},
		},
	}
}

// handleToolsCall dispatches a tools/call to the Host. Remote-side failures
// (bad path, refused exec, …) are tool results with isError:true per MCP;
// malformed arguments are JSON-RPC parameter errors.
func (s *Server) handleToolsCall(msg rpcMessage) rpcResponse {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(msg.Params, &params); err != nil || params.Name == "" {
		return errResp(msg, errParams, "tools/call requires {name, arguments}")
	}

	var args map[string]any
	if len(params.Arguments) > 0 {
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errResp(msg, errParams, "invalid arguments: "+err.Error())
		}
	}

	text, isErr := s.callTool(context.Background(), params.Name, args)
	return ok(msg, map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isErr,
	})
}

// callTool runs one tool and renders its text result. The second return is
// the MCP isError flag.
func (s *Server) callTool(ctx context.Context, name string, args map[string]any) (string, bool) {
	switch name {
	case "list_connections":
		conns, err := s.host.ListConnections(ctx)
		if err != nil {
			return "failed to list connections: " + err.Error(), true
		}
		if conns == nil {
			conns = []ConnectionInfo{}
		}
		out, _ := json.MarshalIndent(conns, "", "  ")
		return string(out), false

	case "exec":
		connection, err := argString(args, "connection")
		if err != nil {
			return argErr("exec", err)
		}
		command, err := argString(args, "command")
		if err != nil {
			return argErr("exec", err)
		}
		timeout := execTimeoutDefault
		if v, ok := args["timeout_seconds"].(float64); ok && v > 0 {
			timeout = int(v)
		}
		if timeout > execTimeoutMax {
			timeout = execTimeoutMax
		}
		res, err := s.host.Exec(ctx, connection, command, timeout)
		if err != nil {
			return fmt.Sprintf("exec failed on %q: %v", connection, err), true
		}
		return fmt.Sprintf("exit_code: %d\n\n%s", res.ExitCode, truncate(res.Output, 256<<10)), false

	case "sftp_list":
		connection, path, err := connAndPath(args, "sftp_list")
		if err != nil {
			return argErr("sftp_list", err)
		}
		entries, err := s.host.ListDir(ctx, connection, path)
		if err != nil {
			return fmt.Sprintf("sftp_list failed on %q %s: %v", connection, path, err), true
		}
		if entries == nil {
			entries = []DirEntry{}
		}
		out, _ := json.MarshalIndent(entries, "", "  ")
		return string(out), false

	case "sftp_read":
		connection, path, err := connAndPath(args, "sftp_read")
		if err != nil {
			return argErr("sftp_read", err)
		}
		content, err := s.host.ReadFile(ctx, connection, path)
		if err != nil {
			return fmt.Sprintf("sftp_read failed on %q %s: %v", connection, path, err), true
		}
		return truncate(content, sftpReadCap), false

	case "sftp_write":
		connection, path, err := connAndPath(args, "sftp_write")
		if err != nil {
			return argErr("sftp_write", err)
		}
		content, err := argString(args, "content")
		if err != nil {
			return argErr("sftp_write", err)
		}
		written, err := s.host.WriteFile(ctx, connection, path, content)
		if err != nil {
			return fmt.Sprintf("sftp_write failed on %q %s: %v", connection, path, err), true
		}
		return fmt.Sprintf("wrote %d bytes to %s", written, path), false

	default:
		return fmt.Sprintf("unknown tool %q", name), true
	}
}

func argErr(tool string, err error) (string, bool) {
	return fmt.Sprintf("%s: %v", tool, err), true
}

func argString(args map[string]any, key string) (string, error) {
	v, ok := args[key].(string)
	if !ok || strings.TrimSpace(v) == "" {
		return "", fmt.Errorf("missing required string argument %q", key)
	}
	return v, nil
}

func connAndPath(args map[string]any, tool string) (connection, path string, err error) {
	if connection, err = argString(args, "connection"); err != nil {
		return "", "", err
	}
	if path, err = argString(args, "path"); err != nil {
		return "", "", err
	}
	return connection, path, nil
}

// truncate keeps the head of oversized output and marks the cut.
func truncate(s string, cap int) string {
	if len(s) <= cap {
		return s
	}
	return s[:cap] + fmt.Sprintf("\n… [truncated %d of %d bytes]", len(s)-cap, len(s))
}
