package ssh

import (
	"testing"
	"time"
)

// scanSync feeds chunks and returns only synchronously emitted events
// (OSC7 — prompt candidates wait for quiet confirmation, so they are absent).
func scanSync(t *testing.T, connectionID string, chunks ...string) [][2]string {
	t.Helper()
	return scanWithQuiet(t, connectionID, 0, chunks...)
}

// scanQuiet feeds chunks, then waits long enough for a held prompt candidate
// to confirm (quietDelay shortened to 1ms for test speed).
func scanQuiet(t *testing.T, connectionID string, chunks ...string) [][2]string {
	t.Helper()
	return scanWithQuiet(t, connectionID, 30*time.Millisecond, chunks...)
}

func scanWithQuiet(t *testing.T, connectionID string, settle time.Duration, chunks ...string) [][2]string {
	t.Helper()
	var events [][2]string
	tracker := newCwdTracker("sess-1", connectionID, func(event string, data any) {
		if event != "terminal:cwd" {
			t.Fatalf("unexpected event %q", event)
		}
		m := data.(map[string]any)
		if m["connectionID"] != connectionID || m["sessionID"] != "sess-1" {
			t.Fatalf("bad payload: %v", m)
		}
		events = append(events, [2]string{m["path"].(string), m["source"].(string)})
	})
	tracker.quietDelay = time.Millisecond
	for _, c := range chunks {
		tracker.Scan([]byte(c))
	}
	if settle > 0 {
		time.Sleep(settle)
	}
	tracker.Stop()
	return events
}

func TestCwdTrackerOSC7(t *testing.T) {
	cases := []struct {
		name    string
		chunks  []string
		want    string
		wantSrc string
	}{
		{
			name:    "BEL-terminated file URL",
			chunks:  []string{"\x1b]7;file://server1/var/www\x07ls output\r\n"},
			want:    "/var/www",
			wantSrc: "osc7",
		},
		{
			name:    "ST-terminated raw path",
			chunks:  []string{"\x1b]7;file://myhost/home/u/my dir\x1b\\"},
			want:    "/home/u/my dir",
			wantSrc: "osc7",
		},
		{
			name:    "URL-encoded path",
			chunks:  []string{"\x1b]7;file://h/%E4%B8%AD%E6%96%87\x07"},
			want:    "/中文",
			wantSrc: "osc7",
		},
		{
			name:    "sequence split across chunks",
			chunks:  []string{"prompt\x1b]7;file://h/va", "r/www\x07$ "},
			want:    "/var/www",
			wantSrc: "osc7",
		},
		{
			name:    "intro itself split across chunks",
			chunks:  []string{"x\x1b]7", ";file://h/opt\x07"},
			want:    "/opt",
			wantSrc: "osc7",
		},
		{
			name:    "host with dots and port-like suffix",
			chunks:  []string{"\x1b]7;file://my.host:2222/srv/data\x07"},
			want:    "/srv/data",
			wantSrc: "osc7",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			events := scanSync(t, "c1", tc.chunks...)
			if len(events) != 1 || events[0][0] != tc.want || events[0][1] != tc.wantSrc {
				t.Fatalf("got %v, want [%s %s]", events, tc.want, tc.wantSrc)
			}
		})
	}
}

func TestCwdTrackerPromptHeuristic(t *testing.T) {
	cases := []struct {
		name    string
		chunks  []string
		want    string
		wantSrc string
	}{
		{
			// Quiet confirmation requires no leading newline: the very first
			// prompt of a session (nothing printed before it) must be found.
			name:    "first prompt without newline",
			chunks:  []string{"~/projects % "},
			want:    "~/projects",
			wantSrc: "prompt",
		},
		{
			name:    "bash style user@host path",
			chunks:  []string{"ls -la\r\nfile.txt\r\nuser@server:/var/www$ "},
			want:    "/var/www",
			wantSrc: "prompt",
		},
		{
			name:    "bracketed root prompt",
			chunks:  []string{"[root@web1 /]# "},
			want:    "/",
			wantSrc: "prompt",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			events := scanQuiet(t, "c1", tc.chunks...)
			if len(events) != 1 || events[0][0] != tc.want || events[0][1] != tc.wantSrc {
				t.Fatalf("got %v, want [%s %s]", events, tc.want, tc.wantSrc)
			}
		})
	}
}

func TestCwdTrackerBasenamePrompt(t *testing.T) {
	cases := []struct {
		name   string
		chunks []string
		want   string
	}{
		{
			name:   "RHEL style basename prompt",
			chunks: []string{"ls -la\r\n[root@web1 docker]# "},
			want:   "docker",
		},
		{
			name:   "bracketed basename without newline",
			chunks: []string{"[root@localhost nginx]# "},
			want:   "nginx",
		},
		{
			name:   "zsh style percent prompt",
			chunks: []string{"[u@h app]% "},
			want:   "app",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			events := scanQuiet(t, "c1", tc.chunks...)
			if len(events) != 1 || events[0][0] != tc.want || events[0][1] != "basename" {
				t.Fatalf("got %v, want [%s basename]", events, tc.want)
			}
		})
	}
}

func TestCwdTrackerBasenameNegative(t *testing.T) {
	cases := []struct {
		name   string
		chunks []string
	}{
		{
			// No @ inside brackets — not the [\u@\h \W] shape.
			name:   "bracketed without user@host",
			chunks: []string{"[build log]# "},
		},
		{
			// Slash inside brackets: \w-style bracketed prompt — token scan
			// catches the absolute path instead; regex must not re-emit.
			name:   "bracketed absolute path handled by token scan",
			chunks: []string{"[root@web1 /var/www]# "},
		},
		{
			name:   "tilde bracketed handled by token scan",
			chunks: []string{"[root@web1 ~]# "},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			events := scanQuiet(t, "c1", tc.chunks...)
			for _, ev := range events {
				if ev[1] == "basename" {
					t.Fatalf("unexpected basename event %v", events)
				}
			}
		})
	}
}

func TestCwdTrackerCancelOnNewline(t *testing.T) {
	// Typing echo produces mid-command fragments ("cd /do"); the Enter echo
	// ends the line — the stale fragment must not survive as a candidate.
	events := scanQuiet(t, "c1", "cd /do", "cker\r\n")
	if len(events) != 0 {
		t.Fatalf("got %v, want none (stale fragment cancelled)", events)
	}
}

func TestCwdTrackerNegativeCases(t *testing.T) {
	cases := []struct {
		name   string
		chunks []string
	}{
		{
			// Prompt-shaped line far from the token end (mid-output listing).
			name:   "path not near line end",
			chunks: []string{"total 48\r\ndrwxr-xr-x 2 root root /var/www/html index.html\r\nmore output follows here to push it away\r\n"},
		},
		{
			// Prompt path guarded by alt-screen (vim entered) → suppressed.
			name:   "alt-screen suppresses heuristic",
			chunks: []string{"\x1b[?1049h\r\n~/somewhere % "},
		},
		{
			name:   "control characters rejected",
			chunks: []string{"ok\r\n\x07~/bad\x07 % "},
		},
		{
			// OSC7 whose payload is not a path (no authority, not absolute).
			name:   "osc7 without path payload ignored",
			chunks: []string{"\x1b]7;noscheme\x07$ "},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if events := scanQuiet(t, "c1", tc.chunks...); len(events) != 0 {
				t.Fatalf("got %v, want no events", events)
			}
		})
	}
}

func TestCwdTrackerStreamingNeverConfirms(t *testing.T) {
	// Continuous output (find-like): each chunk holds a fresh prompt-shaped
	// tail, the timer keeps resetting — nothing emits while the stream runs
	// and no stray synchronous event appears either.
	events := scanSync(t, "c1",
		"/var\r\n/us",
		"r/lib/go/pkg/mod/x\n/y",
		"/tmp/mo",
		"re/tail/lines",
	)
	if len(events) != 0 {
		t.Fatalf("streaming emitted %v, want none", events)
	}
}

func TestCwdTrackerDedupAndAltScreenExit(t *testing.T) {
	// Same prompt rendered twice → one event; after alt-screen exit the
	// heuristic works again (but the path is unchanged → still deduped).
	events := scanQuiet(t, "c1",
		"user@h:/srv$ ",
		"echo hi\r\n",
		"user@h:/srv$ ",
		"\x1b[?1049h", "vim junk", "\x1b[?1049l",
		"user@h:/srv$ ",
	)
	if len(events) != 1 || events[0] != [2]string{"/srv", "prompt"} {
		t.Fatalf("got %v, want single [/srv prompt]", events)
	}
}

func TestCwdTrackerOSC7CancelsPendingPrompt(t *testing.T) {
	// A heuristic guess followed by the authoritative OSC7: the OSC7 claim
	// wins and the unconfirmed guess is discarded.
	events := scanQuiet(t, "c1",
		"user@h:/guess$ ",
		"\x1b]7;file://h/actual\x07",
	)
	if len(events) != 1 || events[0] != [2]string{"/actual", "osc7"} {
		t.Fatalf("got %v, want single [/actual osc7]", events)
	}
}

func TestStripANSI(t *testing.T) {
	in := "\x1b[01;32muser\x1b[0m@\x1b[01;32mhost\x1b[0m:\x1b[01;34m/var/www\x1b[0m$ "
	if got := stripANSI(in); got != "user@host:/var/www$ " {
		t.Fatalf("got %q", got)
	}
	if got := stripANSI("a\x1b]0;title\x07b"); got != "ab" {
		t.Fatalf("got %q", got)
	}
	if got := stripANSI("tail\x1b]7;file://h/x"); got != "tail" { // unterminated OSC
		t.Fatalf("got %q", got)
	}
}
