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
	if loadConfig(root).Enabled && sessionIDPat.MatchString(ev.SessionID) && inMayorFolder(root, ev.Cwd) {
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
	setIfPresent(&rec.Title, plainText(ev.Title, 200))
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
	r := []rune(plainText(s, hookInputLimit))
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
	summary, err := checkToolCall(ev)
	if err != nil {
		return denyToolCall(root, ev, "jmayor guard: "+err.Error())
	}
	logCall(root, ev, summary)
	if _, err := io.WriteString(out, allowDecision); err != nil {
		return denyToolCall(root, ev, "jmayor guard: cannot write the decision: "+err.Error())
	}
	return nil
}

type toolInput map[string]json.RawMessage

// Claude Code reads exact keys; a spelling variant or a flag that widens the call is something the allowlist never saw.
func decodeToolInput(raw json.RawMessage) (toolInput, error) {
	var in toolInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, errors.New("tool_input is not a JSON object")
	}
	for key, value := range in {
		if (strings.EqualFold(key, "command") && key != "command") || (strings.EqualFold(key, "file_path") && key != "file_path") {
			return nil, fmt.Errorf("tool_input key %q is not spelled exactly", key)
		}
		if (key == "run_in_background" || key == "dangerouslyDisableSandbox") && string(bytes.TrimSpace(value)) != "false" {
			return nil, fmt.Errorf("tool_input %s must be false when present", key)
		}
	}
	return in, nil
}

func (in toolInput) text(key string) (string, error) {
	var s string
	if err := json.Unmarshal(in[key], &s); err != nil || strings.TrimSpace(s) == "" {
		return "", fmt.Errorf("tool_input %s is missing or not a text", key)
	}
	return s, nil
}

// Returns the command or file path of an allowed call, for the call log.
func checkToolCall(ev hookEvent) (string, error) {
	if !contains([]string{"Read", "Bash", "PowerShell"}, ev.Tool) {
		return "", fmt.Errorf("tool %q is not on the allowlist", ev.Tool)
	}
	input, err := decodeToolInput(ev.ToolInput)
	if err != nil {
		return "", err
	}
	if ev.Tool == "Read" {
		path, err := input.text("file_path")
		if err != nil {
			return "", err
		}
		return path, checkRead(path)
	}
	command, err := input.text("command")
	if err != nil {
		return "", err
	}
	return command, checkShell(command)
}

func checkRead(path string) error {
	if underDir(path, filepath.Join(claudeDir(), "mayor")) {
		return nil
	}
	return fmt.Errorf("Read of %q is outside the allowed files", path)
}

func checkShell(command string) error {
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
	if !isInstalledJmayor(fields[0]) {
		return fmt.Errorf("%q is not the installed jmayor", fields[0])
	}
	return checkJmayorArgs(fields[1:])
}

func isShellSyntax(r rune) bool {
	return strings.ContainsRune(";&|<>`$(){}%", r) || unicode.IsControl(r) || r == ' ' || r == ' '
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

func isInstalledJmayor(command string) bool {
	if !strings.ContainsAny(command, `/\:`) {
		return command == "jmayor" || command == "jmayor.exe"
	}
	bin := filepath.Join(claudeDir(), "bin")
	return samePath(command, filepath.Join(bin, "jmayor")) || samePath(command, filepath.Join(bin, "jmayor.exe"))
}

func checkJmayorArgs(args []string) error {
	if len(args) == 0 {
		return errors.New("jmayor without a subcommand is not on the allowlist")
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
		return fmt.Errorf("jmayor %s is not on the allowlist", capRunes(oneLine(strings.Join(args[:min(len(args), 2)], " ")), 60))
	}
	return nil
}

func denyToolCall(root string, ev hookEvent, reason string) error {
	logDenial(root, ev, reason)
	return exitError{code: 2, msg: reason}
}

func logDenial(root string, ev hookEvent, reason string) {
	var input bytes.Buffer
	if json.Compact(&input, ev.ToolInput) != nil {
		input.Reset()
	}
	appendGuardLog(root, "denials.log", struct {
		At     string `json:"at"`
		Tool   string `json:"tool"`
		Reason string `json:"reason"`
		Input  string `json:"input"`
	}{stamp(), ev.Tool, reason, capRunes(input.String(), denialInput)})
}

func logCall(root string, ev hookEvent, command string) {
	appendGuardLog(root, "calls.log", struct {
		At      string `json:"at"`
		Session string `json:"session"`
		Tool    string `json:"tool"`
		Command string `json:"command"`
	}{stamp(), ev.SessionID, ev.Tool, capRunes(command, denialInput)})
}

// A write failure must not change the guard's decision, so it is not reported; the logs only exist once the Mayor is set up.
func appendGuardLog(root, name string, entry any) {
	if info, err := os.Stat(mayorPath(root)); err != nil || !info.IsDir() {
		return
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return
	}
	withLock(root, func() error {
		f, err := os.OpenFile(mayorPath(root, name), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = f.Write(append(line, '\n'))
		return err
	})
}
