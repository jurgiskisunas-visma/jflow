package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

var (
	hookInput      io.Reader = os.Stdin
	sessionIDPat             = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)
	forbiddenWords           = regexp.MustCompile(`(?i)\b(gh|git|sqlcmd|invoke-sqlcmd)\b`)
)

const (
	hookInputLimit = 4 << 20
	tailRunes      = 600
	denialInput    = 200

	allowDecision = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","permissionDecisionReason":"jmayor allowlist"}}`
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
// Only the guard may fail: session hooks stay silent on any payload, because a non-zero exit disturbs the owner's session.
func cmdHook(root string, in io.Reader, out io.Writer) error {
	payload, _ := io.ReadAll(io.LimitReader(in, hookInputLimit))
	var ev hookEvent
	decodeErr := json.Unmarshal(payload, &ev)
	switch ev.Name {
	case "PreToolUse":
		stampGuard(root, ev)
		if decodeErr != nil {
			return denyToolCall(root, ev, "jmayor guard: unreadable hook payload")
		}
		return guardToolCall(root, ev, out)
	case "SessionStart":
		recordSession(root, ev, func(*sessionRecord) {})
	case "Stop":
		recordSession(root, ev, func(r *sessionRecord) {
			r.LastStop, r.Turns, r.Tail = stamp(), r.Turns+1, lastChars(ev.LastMessage, tailRunes)
		})
	case "":
		if inMayorFolder(root, ev.Cwd) {
			return denyToolCall(root, ev, "jmayor guard: unreadable hook payload")
		}
	}
	return nil
}

// The stamp is the proof that this hook runs for the session: the commands that hand untrusted text to the model ask for it.
func stampGuard(root string, ev hookEvent) {
	if sessionIDPat.MatchString(ev.SessionID) && inMayorFolder(root, ev.Cwd) {
		writeFileAtomic(guardStampPath(ev.SessionID), []byte(stamp()+"\n"))
	}
}

func guardStampPath(sessionID string) string { return filepath.Join(stateDir(), "guard", sessionID) }

// A payload too damaged to name its event may still be a tool call, so inside the Mayor's folder it is treated as one.
func inMayorFolder(root, payloadCwd string) bool {
	dir := mayorDir(root)
	if cwd, err := os.Getwd(); err == nil && underDir(cwd, dir) {
		return true
	}
	return payloadCwd != "" && underDir(payloadCwd, dir)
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

// Fails closed: exit code 2 is the only one that blocks a tool call, so every error path ends in denyToolCall.
func guardToolCall(root string, ev hookEvent, out io.Writer) error {
	if !loadConfig(root).Enabled {
		return denyToolCall(root, ev, "jmayor guard: "+mayorDisabled)
	}
	if err := checkToolCall(root, ev); err != nil {
		return denyToolCall(root, ev, "jmayor guard: "+err.Error())
	}
	if _, err := io.WriteString(out, allowDecision); err != nil {
		return denyToolCall(root, ev, "jmayor guard: cannot write the decision: "+err.Error())
	}
	return nil
}

func checkToolCall(root string, ev hookEvent) error {
	switch ev.Tool {
	case "Read":
		return checkRead(root, ev.ToolInput)
	case "Bash", "PowerShell":
		return checkShell(ev.ToolInput)
	}
	return fmt.Errorf("tool %q is not on the allowlist", ev.Tool)
}

func checkRead(root string, input json.RawMessage) error {
	var read struct {
		FilePath string `json:"file_path"`
	}
	if err := json.Unmarshal(input, &read); err != nil || read.FilePath == "" {
		return errors.New("Read has no readable file_path")
	}
	if underDir(read.FilePath, filepath.Join(claudeDir(), "mayor")) || samePath(read.FilePath, filepath.Join(root, "BOARD.md")) {
		return nil
	}
	return fmt.Errorf("Read of %q is outside the allowed files", read.FilePath)
}

func checkShell(input json.RawMessage) error {
	var shell struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal(input, &shell); err != nil || strings.TrimSpace(shell.Command) == "" {
		return errors.New("shell call has no command")
	}
	command := shell.Command
	if strings.IndexFunc(command, isShellSyntax) >= 0 {
		return errors.New("shell metacharacters and control characters are not allowed")
	}
	if word := forbiddenWords.FindString(command); word != "" {
		return fmt.Errorf("the word %q is not allowed in a command", word)
	}
	fields, ok := splitFields(command)
	if !ok || len(fields) == 0 {
		return errors.New("command has an unbalanced quote")
	}
	if !isInstalledJplan(fields[0]) {
		return fmt.Errorf("%q is not the installed jplan", fields[0])
	}
	return checkJplanArgs(fields[1:])
}

func isShellSyntax(r rune) bool {
	return strings.ContainsRune(";&|<>`$(){}", r) || unicode.IsControl(r) || r == ' ' || r == ' '
}

func splitFields(command string) ([]string, bool) {
	var fields []string
	var field strings.Builder
	inQuote, started := false, false
	for _, r := range command {
		switch {
		case r == '"':
			inQuote, started = !inQuote, true
		case r == ' ' && !inQuote:
			if started {
				fields = append(fields, field.String())
				field.Reset()
				started = false
			}
		default:
			field.WriteRune(r)
			started = true
		}
	}
	if started {
		fields = append(fields, field.String())
	}
	return fields, !inQuote
}

func isInstalledJplan(command string) bool {
	if !strings.ContainsAny(command, `/\:`) {
		return command == "jplan" || command == "jplan.exe"
	}
	bin := filepath.Join(claudeDir(), "bin")
	return samePath(command, filepath.Join(bin, "jplan")) || samePath(command, filepath.Join(bin, "jplan.exe"))
}

func checkJplanArgs(args []string) error {
	if len(args) == 0 {
		return errors.New("jplan without a subcommand is not on the allowlist")
	}
	allowed := false
	switch args[0] {
	case "health", "show", "ls", "stats", "root":
		allowed = true
	case "mayor":
		allowed = len(args) > 1 && contains([]string{"brief", "verdict", "done"}, args[1])
	case "inbox":
		allowed = len(args) == 1 || (len(args) == 2 && args[1] == "all") || args[1] == "add"
	}
	if !allowed {
		return fmt.Errorf("jplan %s is not on the allowlist", capRunes(oneLine(strings.Join(args[:min(len(args), 2)], " ")), 60))
	}
	return nil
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
