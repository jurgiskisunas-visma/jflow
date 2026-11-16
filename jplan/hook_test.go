package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sid = "0f9c1d2e-3a4b-4c5d-8e6f-7a8b9c0d1e2f"

func fire(t *testing.T, root string, ev map[string]any) (string, error) {
	t.Helper()
	data, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err = cmdHook(root, bytes.NewReader(data), &out)
	return out.String(), err
}

func mustFire(t *testing.T, root string, ev map[string]any) {
	t.Helper()
	out, err := fire(t, root, ev)
	if err != nil || out != "" {
		t.Fatalf("%v must be silent, got out=%q err=%v", ev["hook_event_name"], out, err)
	}
}

func readSession(t *testing.T, id string) (sessionRecord, bool) {
	t.Helper()
	var rec sessionRecord
	err := readJSON(filepath.Join(stateDir(), "sessions", id+".json"), &rec)
	return rec, err == nil
}

func sessionFiles(t *testing.T) int {
	t.Helper()
	entries, _ := os.ReadDir(filepath.Join(stateDir(), "sessions"))
	return len(entries)
}

func start(extra map[string]any) map[string]any {
	ev := map[string]any{"hook_event_name": "SessionStart", "session_id": sid, "cwd": `D:\work\repo`, "transcript_path": "/t/x.jsonl", "session_title": "Fix the thing"}
	for k, v := range extra {
		ev[k] = v
	}
	return ev
}

func exitCode(t *testing.T, err error) int {
	t.Helper()
	var exit exitError
	if !errors.As(err, &exit) {
		t.Fatalf("want an exitError, got %v", err)
	}
	return exit.code
}

func TestSessionStartRecordsThreadFromEnv(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	t.Setenv("T3CODE_THREAD_ID", "thread-9")
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "t3-code")
	mustFire(t, root, start(nil))
	rec, ok := readSession(t, sid)
	want := sessionRecord{ID: sid, Thread: "thread-9", Entry: "t3-code", Cwd: `D:\work\repo`, Title: "Fix the thing", Transcript: "/t/x.jsonl"}
	if !ok || rec.Started == "" || rec.Mayor || rec.Turns != 0 {
		t.Fatalf("record: %+v", rec)
	}
	rec.Started = ""
	if rec != want {
		t.Fatalf("record %+v, want %+v", rec, want)
	}
}

func TestSessionStartWithoutT3HasNoThread(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	t.Setenv("T3CODE_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	mustFire(t, root, start(nil))
	data, _ := os.ReadFile(filepath.Join(stateDir(), "sessions", sid+".json"))
	if rec, _ := readSession(t, sid); rec.Thread != "" || strings.Contains(string(data), `"thread"`) {
		t.Fatalf("no thread expected: %s", data)
	}
}

func TestSessionStartInMayorFolderIsMarked(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	mustFire(t, root, start(map[string]any{"cwd": filepath.Join(mayorDir(root), "sub")}))
	if rec, _ := readSession(t, sid); !rec.Mayor {
		t.Fatalf("mayor flag: %+v", rec)
	}
}

func TestResumeKeepsCountersAndStartTime(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	mustFire(t, root, start(nil))
	mustFire(t, root, map[string]any{"hook_event_name": "Stop", "session_id": sid, "last_assistant_message": "done"})
	first, _ := readSession(t, sid)
	mustFire(t, root, start(map[string]any{"session_title": "Renamed"}))
	again, _ := readSession(t, sid)
	if again.Turns != 1 || again.Started != first.Started || again.LastStop != first.LastStop || again.Tail != "done" || again.Title != "Renamed" {
		t.Fatalf("resume: %+v", again)
	}
}

func TestStopCountsTurnsAndKeepsLastCharsFlattened(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	mustFire(t, root, start(nil))
	long := strings.Repeat("x", 500) + "\nline two\r\nline three " + strings.Repeat("y", 200)
	stop := map[string]any{"hook_event_name": "Stop", "session_id": sid, "last_assistant_message": long}
	mustFire(t, root, stop)
	mustFire(t, root, stop)
	rec, _ := readSession(t, sid)
	if rec.Turns != 2 || rec.LastStop == "" {
		t.Fatalf("turns: %+v", rec)
	}
	if got := []rune(rec.Tail); len(got) != 600 || strings.ContainsAny(rec.Tail, "\r\n") || !strings.HasSuffix(rec.Tail, "line three "+strings.Repeat("y", 200)) {
		t.Fatalf("tail of %d runes: %q", len(got), rec.Tail)
	}
}

func TestStopCreatesMissingRecord(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	mustFire(t, root, map[string]any{"hook_event_name": "Stop", "session_id": sid, "cwd": `D:\work\repo`, "last_assistant_message": "hi"})
	rec, ok := readSession(t, sid)
	if !ok || rec.Turns != 1 || rec.Started == "" || rec.Tail != "hi" {
		t.Fatalf("record: %+v", rec)
	}
}

func TestSubagentAndBadSessionIdAreIgnored(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	mustFire(t, root, start(map[string]any{"agent_id": "agent-1"}))
	mustFire(t, root, map[string]any{"hook_event_name": "Stop", "session_id": sid, "agent_id": "agent-1"})
	for _, bad := range []string{"", "short", "../../escape-me-1", "has space in id", "a/b/c/d/e/f/g/h", strings.Repeat("a", 65), "id-with-dot.json"} {
		mustFire(t, root, start(map[string]any{"session_id": bad}))
		mustFire(t, root, map[string]any{"hook_event_name": "Stop", "session_id": bad})
	}
	if n := sessionFiles(t); n != 0 {
		t.Fatalf("%d records written for ignored events", n)
	}
}

func TestDisabledSessionHooksWriteNothing(t *testing.T) {
	isolate(t)
	for name, cfg := range map[string]map[string]any{"absent": nil, "disabled": {"enabled": false, "link": true}} {
		root := t.TempDir()
		if cfg != nil {
			writeConfig(t, root, cfg)
		}
		mustFire(t, root, start(nil))
		mustFire(t, root, map[string]any{"hook_event_name": "Stop", "session_id": sid, "last_assistant_message": "x"})
		if n := sessionFiles(t); n != 0 {
			t.Fatalf("%s: wrote %d records", name, n)
		}
	}
}

func TestUnknownEventIsSilentAndUnreadablePayloadIsDenied(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	mustFire(t, root, map[string]any{"hook_event_name": "SessionEnd", "session_id": sid})
	for _, payload := range []string{"", "not json", `{"session_id":"x"}`, `{"hook_event_name":`} {
		err := cmdHook(root, strings.NewReader(payload), &bytes.Buffer{})
		if exitCode(t, err) != 2 {
			t.Fatalf("payload %q must be denied", payload)
		}
	}
}

func TestPreToolUseDeniesEverythingUntilTheGuardIsBuilt(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	calls := []map[string]any{
		{"tool_name": "Read", "tool_input": map[string]any{"file_path": filepath.Join(root, "BOARD.md")}},
		{"tool_name": "Bash", "tool_input": map[string]any{"command": "jplan ls"}},
		{"tool_name": "PowerShell", "tool_input": map[string]any{"command": "jplan mayor brief daily"}},
		{"tool_name": "Edit", "tool_input": map[string]any{"file_path": "x"}},
		{"tool_name": "Agent", "tool_input": map[string]any{}},
		{"tool_name": "mcp__t3-code__t3_thread_send", "tool_input": map[string]any{"message": "hi"}},
		{"tool_name": "Read"},
	}
	for _, call := range calls {
		call["hook_event_name"] = "PreToolUse"
		out, err := fire(t, root, call)
		if exitCode(t, err) != 2 || out != "" || !strings.Contains(err.Error(), "jmayor guard") {
			t.Fatalf("%v: out=%q err=%v", call["tool_name"], out, err)
		}
	}
	lines := strings.Split(strings.TrimSpace(readFile(t, mayorPath(root, "denials.log"))), "\n")
	if len(lines) != len(calls) {
		t.Fatalf("%d denials logged for %d calls", len(lines), len(calls))
	}
	var first struct{ At, Tool, Reason, Input string }
	json.Unmarshal([]byte(lines[0]), &first)
	if first.Tool != "Read" || first.At == "" || first.Reason == "" || !strings.Contains(first.Input, "BOARD.md") {
		t.Fatalf("denial line: %s", lines[0])
	}
}

func TestDisabledGuardDeniesAndLongInputIsCut(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	writeConfig(t, root, map[string]any{"enabled": false})
	_, err := fire(t, root, map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": map[string]any{"command": strings.Repeat("a", 500)}})
	if exitCode(t, err) != 2 || !strings.Contains(err.Error(), "mayor disabled") {
		t.Fatalf("disabled guard: %v", err)
	}
	var line struct{ Input string }
	json.Unmarshal([]byte(strings.TrimSpace(readFile(t, mayorPath(root, "denials.log")))), &line)
	if len([]rune(line.Input)) != 200 {
		t.Fatalf("input cut to %d runes", len([]rune(line.Input)))
	}
}

func TestDenyWithoutMayorFolderStaysSilentOnDisk(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	_, err := fire(t, root, map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash"})
	if exitCode(t, err) != 2 {
		t.Fatalf("must deny: %v", err)
	}
	if _, statErr := os.Stat(mayorPath(root)); statErr == nil {
		t.Fatal("a deny must not create the Mayor folder")
	}
}

func TestHookCommandExitCodeIsTwoOnDeny(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	real := hookInput
	hookInput = strings.NewReader(`{"hook_event_name":"PreToolUse","tool_name":"Bash"}`)
	t.Cleanup(func() { hookInput = real })
	err := run([]string{"hook"}, root, &bytes.Buffer{})
	if exitCode(t, err) != 2 {
		t.Fatalf("run hook: %v", err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
