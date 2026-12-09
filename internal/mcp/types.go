// Package mcp implements the AI-facing MCP (Model Context Protocol) service.
//
// ISSUE-0057 physical isolation: this package must never import
// internal/crypto, internal/db or any credential-reading code. Every vshell
// capability reaches it through the narrow Host interface; credential
// resolution happens inside the app-layer adapter, and no tool result ever
// carries a stored credential.
package mcp

import "context"

// ConnectionInfo is the credential-free view of a saved connection handed to
// AI clients. Deliberately its own struct — sharing models.Connection would
// let this package reach credential fields.
type ConnectionInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	AuthType string `json:"auth_type"`
}

// ExecResult carries the outcome of a remote command.
type ExecResult struct {
	Output   string `json:"output"`
	ExitCode int    `json:"exit_code"`
}

// DirEntry is one row of a remote directory listing.
type DirEntry struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Mode    string `json:"mode"`
	ModTime int64  `json:"mod_time"` // unix seconds
	IsDir   bool   `json:"is_dir"`
}

// Host is the narrow capability interface the MCP tools are built on. The
// app layer implements it; connections are addressed by saved name or id and
// credentials never cross this boundary.
type Host interface {
	ListConnections(ctx context.Context) ([]ConnectionInfo, error)
	// Exec runs a non-interactive shell command on the connection and kills
	// it when timeoutSeconds elapses. timeoutSeconds <= 0 means caller default.
	Exec(ctx context.Context, connection, command string, timeoutSeconds int) (ExecResult, error)
	ListDir(ctx context.Context, connection, path string) ([]DirEntry, error)
	// ReadFile returns the UTF-8 content of a remote text file (size-capped).
	ReadFile(ctx context.Context, connection, path string) (string, error)
	// WriteFile creates or overwrites a remote text file, returning the
	// number of bytes written.
	WriteFile(ctx context.Context, connection, path, content string) (int64, error)
}
