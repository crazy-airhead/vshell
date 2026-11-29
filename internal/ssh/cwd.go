package ssh

import (
	"bytes"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// cwdTracker watches the PTY output stream and reports the interactive
// shell's working directory to the frontend as terminal:cwd events.
//
// Two sources, in decreasing authority:
//   - OSC7 ("ESC ] 7 ; file://host/path BEL|ST") — emitted by shells
//     configured for it (terminal shell integrations). Exact; always used.
//   - Prompt heuristic — the line a flush ends on is usually the prompt
//     (prompts are never newline-terminated); a path-like token ending near
//     the line's end is very likely the cwd. Best effort: the frontend
//     validates candidates via SFTPStat before navigating.
//
// Heuristics are suppressed while a full-screen program owns the terminal
// (alt-screen: vim/top/less emit CSI ?1049h / ?47h on entry, ?l on exit) —
// inside those, output lines are arbitrary content, not prompts.
//
// Everything here is best-effort parsing of an untrusted byte stream: it must
// never fail a session, only possibly miss or mis-guess a directory.
type cwdTracker struct {
	sessionID    string
	connectionID string
	onEvent      func(string, any)

	mu          sync.Mutex
	altScreen   bool
	lastEmitted string
	carry       []byte // partial OSC7 sequence spanning chunk boundaries

	// Prompt candidates are confirmed by silence: a chunk ending on a
	// prompt-like line only emits after quietConfirmDelay with no further
	// output. Streaming command output keeps resetting the timer, so a
	// partial line that merely looks like a prompt never confirms.
	pending     string
	quietTimer  *time.Timer
	quietDelay  time.Duration
}

const osc7Intro = "\x1b]7;"
const maxCarry = 8 * 1024

// quietConfirmDelay: how long the output stream must stay silent before a
// prompt candidate is trusted. Below human typing cadence, well above the
// 50ms flush window.
const quietConfirmDelay = 250 * time.Millisecond

// bracketPromptRe matches RHEL/CentOS-style prompts showing only the cwd's
// basename: "[root@web1 docker]# " ([\u@\h \W]\$). These carry no "/" or "~",
// so lastPathToken finds nothing; the basename is emitted as a low-confidence
// candidate that the frontend resolves against the panel's current directory
// (subdir → top-level → parent sibling) with SFTPStat validation.
var bracketPromptRe = regexp.MustCompile(`^\[[^\[\]]*@[^\[\]]* +([^\[\]/~ ]+)\][#$%]$`)

var altScreenSeqs = []struct {
	seq string
	on  bool
}{
	{"\x1b[?1049h", true}, {"\x1b[?1049l", false},
	{"\x1b[?47h", true}, {"\x1b[?47l", false},
}

func newCwdTracker(sessionID, connectionID string, onEvent func(string, any)) *cwdTracker {
	return &cwdTracker{
		sessionID:    sessionID,
		connectionID: connectionID,
		onEvent:      onEvent,
		quietDelay:   quietConfirmDelay,
	}
}

// Stop cancels a pending prompt candidate (session teardown).
func (t *cwdTracker) Stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cancelPending()
}

// Scan inspects one flushed stdout chunk. Called with flushingWriter's copy,
// so chunk may be retained freely. Never blocks on anything but its own mutex.
func (t *cwdTracker) Scan(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	t.trackAltScreen(chunk)
	t.scanOSC7(chunk)
	t.scanPrompt(chunk)
}

// trackAltScreen applies the last alt-screen toggle in the chunk (final state
// is all that matters; entries and exits come in positional order). Entering
// alt-screen also discards any unconfirmed prompt candidate.
func (t *cwdTracker) trackAltScreen(chunk []byte) {
	bestPos, on := -1, false
	for _, s := range altScreenSeqs {
		if idx := bytes.LastIndex(chunk, []byte(s.seq)); idx > bestPos {
			bestPos, on = idx, s.on
		}
	}
	if bestPos >= 0 {
		if on && !t.altScreen {
			t.cancelPending()
		}
		t.altScreen = on
	}
}

// scanOSC7 extracts complete OSC7 sequences from carry+chunk, emitting one
// event per sequence, and retains any trailing partial sequence for the next
// chunk. Bytes consumed by complete sequences are dropped from the carry.
func (t *cwdTracker) scanOSC7(chunk []byte) {
	buf := chunk
	if len(t.carry) > 0 {
		buf = append(t.carry, chunk...)
		t.carry = nil
	}

	for {
		idx := bytes.Index(buf, []byte(osc7Intro))
		if idx < 0 {
			t.retainPartialIntro(buf)
			return
		}
		start := idx + len(osc7Intro)
		term, termLen := -1, 0
		if b := bytes.IndexByte(buf[start:], 0x07); b >= 0 {
			term, termLen = start+b, 1
		}
		if e := bytes.Index(buf[start:], []byte("\x1b\\")); e >= 0 && (term < 0 || start+e < term) {
			term, termLen = start+e, 2
		}
		if term < 0 {
			// Sequence started but not terminated yet — keep from the intro
			// on (bounded; a runaway payload is abandoned, not buffered).
			if len(buf)-idx > maxCarry {
				t.carry = nil
			} else {
				t.carry = append(t.carry, buf[idx:]...)
			}
			return
		}
		t.emitOSC7(string(buf[start:term]))
		buf = buf[term+termLen:]
	}
}

// retainPartialIntro keeps a trailing byte run that could be the beginning of
// an OSC7 intro split across the chunk boundary (longest suffix that is a
// proper prefix of osc7Intro).
func (t *cwdTracker) retainPartialIntro(buf []byte) {
	keep := 0
	max := len(osc7Intro) - 1
	if max > len(buf) {
		max = len(buf)
	}
	for n := 1; n <= max; n++ {
		if bytes.Equal(buf[len(buf)-n:], []byte(osc7Intro[:n])) {
			keep = n
		}
	}
	if keep > 0 {
		t.carry = append(t.carry, buf[len(buf)-keep:]...)
	}
}

func (t *cwdTracker) emitOSC7(payload string) {
	if path := parseOSC7Path(payload); path != "" {
		t.emit(path, "osc7")
	}
}

// parseOSC7Path converts an OSC7 payload ("file://host/path" or a raw
// absolute path) into a plain path.
func parseOSC7Path(payload string) string {
	p := payload
	if i := strings.Index(p, "://"); i >= 0 {
		rest := p[i+3:] // strip scheme, then the authority up to the next "/"
		s := strings.IndexByte(rest, '/')
		if s < 0 {
			return ""
		}
		p = rest[s:]
	}
	if !strings.HasPrefix(p, "/") {
		return ""
	}
	if unescaped, err := url.PathUnescape(p); err == nil {
		p = unescaped
	}
	return p
}

// scanPrompt runs the prompt heuristic on the line the chunk ends on (prompts
// are never newline-terminated, so the line after the last \n — or the whole
// chunk when none — is the line currently being built). A candidate is held
// pending until the stream stays quiet; see the struct comment.
func (t *cwdTracker) scanPrompt(chunk []byte) {
	if t.altScreen {
		return
	}
	nl := bytes.LastIndexByte(chunk, '\n')
	var line []byte
	if nl >= 0 {
		// The line under construction ended: a candidate held over from
		// mid-echo fragments (user still typing "cd /do") is stale — drop it.
		t.cancelPending()
		line = chunk[nl+1:]
	} else {
		line = chunk
	}
	if len(line) == 0 || len(line) > 300 {
		return
	}
	trimmed := strings.TrimRight(stripANSI(string(line)), " \t")
	if trimmed == "" || len(trimmed) > 120 {
		return
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return // control characters — program output, not a prompt
		}
	}
	path, end := lastPathToken(trimmed)
	if path == "" {
		// RHEL-style basename prompt — no absolute path to extract.
		if m := bracketPromptRe.FindStringSubmatch(trimmed); m != nil {
			t.emit(m[1], "basename")
		}
		return
	}
	// Prompts render the cwd right before the prompt symbol; a path ending
	// far from the line's end is mid-output content, not a prompt.
	if len(trimmed)-end > 30 {
		return
	}

	t.pending = path
	if t.quietTimer == nil {
		t.quietTimer = time.AfterFunc(t.quietDelay, t.firePending)
	} else {
		t.quietTimer.Reset(t.quietDelay)
	}
}

// firePending emits the held prompt candidate once the stream has stayed
// quiet long enough.
func (t *cwdTracker) firePending() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pending == "" || t.altScreen {
		return
	}
	path := t.pending
	t.pending = ""
	t.emit(path, "prompt")
}

// cancelPending drops an unconfirmed candidate and stops its timer.
func (t *cwdTracker) cancelPending() {
	t.pending = ""
	if t.quietTimer != nil {
		t.quietTimer.Stop()
		t.quietTimer = nil
	}
}

// stripANSI removes CSI and OSC escape sequences from s.
func stripANSI(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] != 0x1b {
			b.WriteByte(s[i])
			i++
			continue
		}
		if i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && s[j] < 0x40 { // params + intermediates
				j++
			}
			if j < len(s) {
				j++ // final byte
			}
			i = j
			continue
		}
		if i+1 < len(s) && s[i+1] == ']' {
			j := i + 2
			for j < len(s) {
				if s[j] == 0x07 {
					j++
					break
				}
				if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
					j += 2
					break
				}
				j++
			}
			i = j
			continue
		}
		i++ // lone ESC / two-char sequence — drop the ESC
	}
	return b.String()
}

// isPathDelimiter marks characters that end a path-like token: whitespace,
// shell metacharacters, glob wildcards and common prompt symbols ($ # % >).
func isPathDelimiter(r byte) bool {
	switch r {
	case ' ', '\t', ':', ';', '"', '\'', '&', '|', '<', '>', '(', ')', '[', ']', '*', '?', '$', '#', '%':
		return true
	}
	return false
}

// lastPathToken extracts the last ~- or /-rooted token in a prompt line,
// together with the byte offset where it ends. A token must start at the
// line's beginning or after a delimiter, so segments of longer words
// (URL hosts, flags like --foo/bar) don't match.
func lastPathToken(s string) (string, int) {
	best, bestEnd := "", 0
	for i := 0; i < len(s); i++ {
		if s[i] != '~' && s[i] != '/' {
			continue
		}
		if i > 0 && !isPathDelimiter(s[i-1]) {
			continue
		}
		j := i + 1
		for j < len(s) && !isPathDelimiter(s[j]) {
			j++
		}
		best, bestEnd = s[i:j], j
	}
	return best, bestEnd
}

// emit deduplicates by path (both sources; a re-rendered identical prompt
// must not re-trigger navigation) and forwards the event. An authoritative
// emission also discards an unconfirmed prompt candidate — OSC7 wins.
func (t *cwdTracker) emit(path, source string) {
	t.cancelPending()
	if path == t.lastEmitted {
		return
	}
	t.lastEmitted = path
	t.onEvent("terminal:cwd", map[string]any{
		"sessionID":    t.sessionID,
		"connectionID": t.connectionID,
		"path":         path,
		"source":       source,
	})
}
