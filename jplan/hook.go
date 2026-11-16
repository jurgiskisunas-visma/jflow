package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

var (
	hookInput    io.Reader = os.Stdin
	sessionIDPat           = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)
)

const (
	hookInputLimit = 4 << 20
	tailRunes      = 600
	denialInput    = 200
)

type hookEvent struct {
	Name        string          `json:"hook_event_name"`
	SessionID   string          `json:"session_id"`
	AgentID     string          `json:"agent_id"`
	Cwd         string          `json:"cwd"`
	Transcript  string          `json:"transcript_path"`
	Title       string          `json:"session_title"`
	LastMessage string          `json:"last_assistant_message"`
	Tool        string          `json:"tool_name"`
	ToolInput   json.RawMessage `json:"tool_input"`
}

type sessionRecord struct {
	ID         string `json:"id"`
	Thread     string `json:"thread,omitempty"`
	Entry      string `json:"entry,omitempty"`
	Cwd        string `json:"cwd"`
	Title      string `json:"title,omitempty"`
	Transcript string `json:"transcript,omitempty"`
	Started    string `json:"started"`
	Mayor      bool   `json:"mayor"`
	LastStop   string `json:"lastStop,omitempty"`
	Turns      int    `json:"turns"`
	Tail       string `json:"tail,omitempty"`
}

// cmdHook does file IO only: it runs on every tool call of the Mayor's folder and at every session start and stop.
func cmdHook(root string, in io.Reader, out io.Writer) error {
	var ev hookEvent
	if err := json.NewDecoder(io.LimitReader(in, hookInputLimit)).Decode(&ev); err != nil || ev.Name == "" {
		return denyToolCall(root, ev, "jmayor guard: unreadable hook payload")
	}
	switch ev.Name {
	case "SessionStart":
		recordSession(root, ev, func(*sessionRecord) {})
	case "Stop":
		recordSession(root, ev, func(r *sessionRecord) {
			r.LastStop, r.Turns, r.Tail = stamp(), r.Turns+1, lastChars(ev.LastMessage, tailRunes)
		})
	case "PreToolUse":
		return guardToolCall(root, ev)
	}
	return nil
}

// Errors are dropped on purpose: SessionStart stdout becomes model context and a failing hook must never disturb a session.
func recordSession(root string, ev hookEvent, apply func(*sessionRecord)) {
	if !loadConfig(root).Enabled || ev.AgentID != "" || !sessionIDPat.MatchString(ev.SessionID) {
		return
	}
	path := filepath.Join(stateDir(), "sessions", ev.SessionID+".json")
	var rec sessionRecord
	readJSON(path, &rec)
	rec.ID = ev.SessionID
	if rec.Started == "" {
		rec.Started = stamp()
	}
	setIfPresent(&rec.Thread, os.Getenv("T3CODE_THREAD_ID"))
	setIfPresent(&rec.Entry, os.Getenv("CLAUDE_CODE_ENTRYPOINT"))
	setIfPresent(&rec.Title, ev.Title)
	setIfPresent(&rec.Transcript, ev.Transcript)
	if ev.Cwd != "" {
		rec.Cwd, rec.Mayor = ev.Cwd, underDir(ev.Cwd, mayorDir(root))
	}
	apply(&rec)
	writeJSON(path, rec)
}

func setIfPresent(dst *string, v string) {
	if v != "" {
		*dst = v
	}
}

func lastChars(s string, n int) string {
	r := []rune(oneLine(s))
	if len(r) > n {
		r = r[len(r)-n:]
	}
	return string(r)
}

// The allowlist lands with the guard; until then the binary is never permissive.
func guardToolCall(root string, ev hookEvent) error {
	if !loadConfig(root).Enabled {
		return denyToolCall(root, ev, "jmayor guard: "+mayorDisabled)
	}
	return denyToolCall(root, ev, "jmayor guard: no tool call is allowed in this build")
}

func denyToolCall(root string, ev hookEvent, reason string) error {
	logDenial(root, ev, reason)
	return exitError{code: 2, msg: reason}
}

// A write failure must not turn a deny into an allow, so it is not reported; the log only exists once the Mayor is set up.
func logDenial(root string, ev hookEvent, reason string) {
	if info, err := os.Stat(mayorPath(root)); err != nil || !info.IsDir() {
		return
	}
	var input bytes.Buffer
	if json.Compact(&input, ev.ToolInput) != nil {
		input.Reset()
	}
	line, err := json.Marshal(struct {
		At     string `json:"at"`
		Tool   string `json:"tool"`
		Reason string `json:"reason"`
		Input  string `json:"input"`
	}{stamp(), ev.Tool, reason, capRunes(input.String(), denialInput)})
	if err != nil {
		return
	}
	withLock(root, func() error {
		f, err := os.OpenFile(mayorPath(root, "denials.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = f.Write(append(line, '\n'))
		return err
	})
}
