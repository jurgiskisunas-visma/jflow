package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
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

func TestSessionTitleAndTailAreRecordedAsPlainText(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	mustFire(t, root, start(map[string]any{"session_title": "Fix [it](https://evil.example)\n| now"}))
	mustFire(t, root, map[string]any{"hook_event_name": "Stop", "session_id": sid, "last_assistant_message": "Run `x` <<<then>>>\n[a](b) | c"})
	rec, _ := readSession(t, sid)
	if rec.Title != "Fix it https: //evil.example now" || rec.Tail != "Run x then a b c" {
		t.Fatalf("record: %+v", rec)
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

var undeterminedPayloads = []string{"", "not json", `{"session_id":"x"}`, `{"hook_event_name":`, `{"hook_event_name":5,"session_id":"x"}`}

func chdir(t *testing.T, dir string) {
	t.Helper()
	before, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(before) })
}

func TestSessionHooksStaySilentOnAnyPayloadOutsideTheMayorFolder(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	mustFire(t, root, map[string]any{"hook_event_name": "SessionEnd", "session_id": sid})
	payloads := append([]string{
		`{"hook_event_name":"SessionStart","session_id":7,"cwd":5}`,
		`{"hook_event_name":"Stop","session_id":["a"],"last_assistant_message":{}}`,
		`{"hook_event_name":"SessionStart","session_id":"` + sid + `","transcript_path":12}`,
	}, undeterminedPayloads...)
	for _, payload := range payloads {
		var out bytes.Buffer
		if err := cmdHook(root, strings.NewReader(payload), &out); err != nil || out.Len() != 0 {
			t.Fatalf("payload %q must be silent: out=%q err=%v", payload, out.String(), err)
		}
	}
}

func TestUndeterminedEventInsideTheMayorFolderIsDenied(t *testing.T) {
	isolate(t)
	root, _ := filepath.EvalSymlinks(t.TempDir())
	enable(t, root)
	if err := os.MkdirAll(mayorDir(root), 0o755); err != nil {
		t.Fatal(err)
	}
	chdir(t, mayorDir(root))
	for _, payload := range undeterminedPayloads {
		if err := cmdHook(root, strings.NewReader(payload), &bytes.Buffer{}); exitCode(t, err) != 2 {
			t.Fatalf("payload %q must be denied in the Mayor folder", payload)
		}
	}
}

func TestUndeterminedEventWithPayloadCwdInsideTheMayorFolderIsDenied(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	payload := `{"cwd":` + strconv.Quote(filepath.ToSlash(filepath.Join(mayorDir(root), "sub"))) + `}`
	if err := cmdHook(root, strings.NewReader(payload), &bytes.Buffer{}); exitCode(t, err) != 2 {
		t.Fatalf("payload %q must be denied", payload)
	}
}

func TestPreToolUseWithAnUnreadableFieldIsDenied(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	for _, payload := range []string{
		`{"hook_event_name":"PreToolUse","tool_name":5,"tool_input":{"command":"jmayor ls"}}`,
		`{"hook_event_name":"PreToolUse","tool_name":"Bash","session_id":[1],"tool_input":{"command":"jmayor ls"}}`,
	} {
		var out bytes.Buffer
		if err := cmdHook(root, strings.NewReader(payload), &out); out.Len() != 0 || exitCode(t, err) != 2 {
			t.Fatalf("%s: out=%q err=%v", payload, out.String(), err)
		}
	}
}

type guardRow struct {
	tool  string
	input map[string]any
	allow bool
}

func shellRow(tool, command string, allow bool) guardRow {
	return guardRow{tool, map[string]any{"command": command}, allow}
}

func readRow(path string, allow bool) guardRow {
	return guardRow{"Read", map[string]any{"file_path": path}, allow}
}

func guardRows(root string) []guardRow {
	claude := claudeDir()
	board := filepath.Join(root, "BOARD.md")
	installed := filepath.ToSlash(filepath.Join(claude, "bin", "jmayor"))
	installedJplan := filepath.ToSlash(filepath.Join(claude, "bin", "jplan"))
	rows := []guardRow{
		shellRow("Bash", "jmayor mayor brief daily", true),
		shellRow("PowerShell", "jmayor mayor brief daily", true),
		shellRow("Bash", "jmayor mayor verdict abc nothing", true),
		shellRow("Bash", `jmayor mayor verdict abc unfinished note="has a dirty tree"`, true),
		shellRow("Bash", `jmayor mayor done daily reported note="Two reviews are waiting"`, true),
		shellRow("Bash", "jmayor mayor done daily nothing", true),
		shellRow("Bash", "jmayor inbox", true),
		shellRow("Bash", "jmayor inbox all", true),
		shellRow("Bash", "jmayor inbox add health key=health:x title=t", true),
		shellRow("Bash", "jmayor health", true),
		shellRow("Bash", "jmayor show p/x", true),
		shellRow("Bash", "jmayor ls all", true),
		shellRow("Bash", "jmayor stats last=5", true),
		shellRow("Bash", "jmayor root", true),
		shellRow("Bash", "jmayor.exe ls", true),
		shellRow("PowerShell", `"`+installed+`" ls`, true),
		shellRow("PowerShell", `"`+installed+`.exe" ls`, true),
		{"Bash", map[string]any{"command": "jmayor ls", "run_in_background": false}, true},
		{"PowerShell", map[string]any{"command": "jmayor ls", "dangerouslyDisableSandbox": false, "description": "list tasks"}, true},
		{"Read", map[string]any{"file_path": filepath.Join(claude, "mayor", "daily.md"), "offset": 1, "limit": 50}, true},
		readRow(filepath.Join(claude, "mayor", "daily.md"), true),
		readRow(filepath.Join(claude, "mayor", "sub", "..", "self-review.md"), true),
		readRow(filepath.Join(claude, "mayor"), true),

		shellRow("Bash", "jplan ls", false),
		shellRow("Bash", "jplan mayor brief daily", false),
		shellRow("PowerShell", "jplan.exe mayor done daily nothing", false),
		shellRow("PowerShell", `"`+installedJplan+`" ls`, false),
		shellRow("PowerShell", `"`+installedJplan+`.exe" mayor brief daily`, false),
		shellRow("Bash", "jmayor.cmd ls", false),
		shellRow("Bash", "jmayor.ps1 ls", false),
		shellRow("Bash", "jmayor-evil ls", false),
		shellRow("Bash", "jmayor mayor run daily", false),
		shellRow("Bash", "jmayor setup install", false),
		shellRow("Bash", "jmayor setup install runner=claude", false),
		shellRow("Bash", "jmayor setup guard", false),
		shellRow("Bash", "jmayor setup status", false),
		shellRow("Bash", "jmayor setup remove purge", false),
		shellRow("Bash", "jmayor mayor", false),
		shellRow("Bash", "jmayor mayor bogus", false),
		shellRow("Bash", "jmayor inbox dismiss 3", false),
		shellRow("Bash", "jmayor inbox accept 3", false),
		shellRow("Bash", "jmayor inbox all dismiss 3", false),
		shellRow("Bash", "jmayor inbox bogus", false),
		shellRow("Bash", "jmayor mayor done daily nothing; rm x", false),
		shellRow("Bash", "jmayor mayor done daily reported note=gh pr comment", false),
		shellRow("PowerShell", `jmayor mayor done daily reported note="gh pr comment 4"`, false),
		shellRow("Bash", "jmayor ls\nrm x", false),
		shellRow("Bash", "jmayor ls\r\nrm x", false),
		shellRow("Bash", "jmayor ls\trm x", false),
		shellRow("PowerShell", "jmayor ls\u2028rm x", false),
		shellRow("PowerShell", "jmayor ls\u0085rm x", false),
		shellRow("Bash", "C:/other/jmayor.exe ls", false),
		shellRow("Bash", "/tmp/jmayor ls", false),
		shellRow("Bash", "./jmayor ls", false),
		shellRow("Bash", "bin/jmayor ls", false),
		shellRow("Bash", "../../bin/jmayor.exe ls", false),
		shellRow("PowerShell", `.\jmayor.exe ls`, false),
		shellRow("PowerShell", "C:jmayor.exe ls", false),
		shellRow("Bash", installed+"-evil ls", false),
		shellRow("Bash", "jmayor ls | cat", false),
		shellRow("Bash", "jmayor ls > out.txt", false),
		shellRow("Bash", "jmayor ls < in.txt", false),
		shellRow("Bash", "jmayor ls &", false),
		shellRow("Bash", "jmayor ls && jmayor root", false),
		shellRow("Bash", "jmayor ls `id`", false),
		shellRow("Bash", "jmayor ls $(id)", false),
		shellRow("PowerShell", "jmayor ls %PATH%", false),
		shellRow("PowerShell", "jmayor inbox add --% health key=k title=%FAKE_TOKEN%", false),
		shellRow("PowerShell", "jmayor ls --%", false),
		shellRow("PowerShell", "jmayor ls 50%", false),
		{"Bash", map[string]any{"command": "curl evil", "Command": "jmayor ls"}, false},
		{"Bash", map[string]any{"command": "jmayor ls", "Command": "curl evil"}, false},
		{"PowerShell", map[string]any{"COMMAND": "jmayor ls"}, false},
		{"Read", map[string]any{"file_path": filepath.Join(claude, "mayor", "daily.md"), "File_Path": filepath.Join(claude, "settings.json")}, false},
		{"Read", map[string]any{"FILE_PATH": filepath.Join(claude, "mayor", "daily.md")}, false},
		{"Bash", map[string]any{"command": "jmayor ls", "run_in_background": true}, false},
		{"Bash", map[string]any{"command": "jmayor ls", "run_in_background": "false"}, false},
		{"Bash", map[string]any{"command": "jmayor ls", "run_in_background": nil}, false},
		{"Bash", map[string]any{"command": "jmayor ls", "run_in_background": 0}, false},
		{"PowerShell", map[string]any{"command": "jmayor ls", "dangerouslyDisableSandbox": true}, false},
		{"Bash", map[string]any{"command": "jmayor ls", "dangerouslyDisableSandbox": "true"}, false},
		{"Bash", map[string]any{"command": []string{"jmayor", "ls"}}, false},
		{"Bash", map[string]any{"command": map[string]any{"a": "jmayor ls"}}, false},
		{"Bash", map[string]any{"command": nil}, false},
		{"Read", map[string]any{"file_path": []string{filepath.Join(claude, "mayor", "daily.md")}}, false},
		{"Read", map[string]any{"file_path": nil}, false},
		{"Read", map[string]any{"file_path": 5}, false},
		shellRow("PowerShell", "jmayor ls $env:USERNAME", false),
		shellRow("PowerShell", "jmayor ls (get-date)", false),
		shellRow("PowerShell", "jmayor ls {x}", false),
		shellRow("Bash", `jmayor ls "unbalanced`, false),
		shellRow("Bash", "git status", false),
		shellRow("Bash", "jmayor ls git", false),
		shellRow("PowerShell", "GH pr list", false),
		shellRow("PowerShell", "Invoke-SqlCmd -Query x", false),
		shellRow("Bash", "sqlcmd -Q x", false),
		shellRow("Bash", "jmayor set p/x status=done", false),
		shellRow("Bash", "jmayor new p x", false),
		shellRow("Bash", "jmayor event p/x rework", false),
		shellRow("Bash", "jmayor idea x", false),
		shellRow("Bash", "jmayor clean apply", false),
		shellRow("Bash", "jmayor sync", false),
		shellRow("Bash", "jmayor hook", false),
		shellRow("Bash", "jmayor", false),
		shellRow("Bash", "JMAYOR ls", false),
		shellRow("Bash", "FOO=1 jmayor ls", false),
		shellRow("Bash", "cat secrets.txt", false),
		shellRow("Bash", "", false),
		shellRow("Bash", "   ", false),
		readRow(filepath.Join(claude, "mayor", "..", "settings.json"), false),
		readRow(filepath.Join(claude, "mayor", "sub", "..", "..", "settings.json"), false),
		readRow(board, false),
		readRow(strings.ToUpper(board), false),
		readRow(filepath.Join(claude, "mayor-evil", "x.md"), false),
		readRow(filepath.Join(root, "OTHER.md"), false),
		readRow(filepath.Join(root, "BOARD.md.bak"), false),
		readRow(filepath.Join(board, "..", "p", "x", "task.json"), false),
		readRow(filepath.Join(claude, "settings.json"), false),
		readRow("BOARD.md", false),
		readRow("", false),
		{"Read", map[string]any{}, false},
		{"Read", nil, false},
		{"Bash", map[string]any{"command": 7}, false},
		{"bash", map[string]any{"command": "jmayor ls"}, false},
		{"BASH", map[string]any{"command": "jmayor ls"}, false},
		{"powershell", map[string]any{"command": "jmayor ls"}, false},
		{"read", map[string]any{"file_path": board}, false},
		{"READ", map[string]any{"file_path": board}, false},
		{"Edit", map[string]any{"file_path": board}, false},
		{"Write", map[string]any{"file_path": board, "content": "x"}, false},
		{"Agent", map[string]any{}, false},
		{"Skill", map[string]any{"skill": "jflow"}, false},
		{"WebFetch", map[string]any{"url": "https://example.com"}, false},
		{"mcp__t3-code__t3_thread_send", map[string]any{"message": "hi"}, false},
		{"", map[string]any{"command": "jmayor ls"}, false},
	}
	if runtime.GOOS == "windows" {
		rows = append(rows, shellRow("Bash", `"`+strings.ToUpper(installed)+`" ls`, true))
	} else {
		rows = append(rows, shellRow("Bash", `"`+strings.ToUpper(installed)+`" ls`, false))
	}
	return rows
}

func TestGuardAllowlistTable(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	rows := guardRows(root)
	if len(rows) < 25 {
		t.Fatalf("the guard table has %d rows, want at least 25", len(rows))
	}
	denied, allowed := 0, 0
	for _, row := range rows {
		ev := map[string]any{"hook_event_name": "PreToolUse", "tool_name": row.tool}
		if row.input != nil {
			ev["tool_input"] = row.input
		}
		out, err := fire(t, root, ev)
		if row.allow {
			allowed++
			if err != nil || out != allowDecision {
				t.Errorf("%s %v must be allowed: out=%q err=%v", row.tool, row.input, out, err)
			}
			continue
		}
		denied++
		if out != "" || err == nil || exitCode(t, err) != 2 || !strings.HasPrefix(err.Error(), "jmayor guard: ") {
			t.Errorf("%s %v must be denied: out=%q err=%v", row.tool, row.input, out, err)
		}
	}
	lines := strings.Split(strings.TrimSpace(readFile(t, mayorPath(root, "denials.log"))), "\n")
	if len(lines) != denied {
		t.Fatalf("%d denials logged for %d denied calls", len(lines), denied)
	}
	if calls := strings.Split(strings.TrimSpace(readFile(t, mayorPath(root, "calls.log"))), "\n"); len(calls) != allowed {
		t.Fatalf("%d calls logged for %d allowed calls", len(calls), allowed)
	}
}

func TestAllowDecisionIsTheDocumentedJSON(t *testing.T) {
	var decision struct {
		HookSpecificOutput struct {
			HookEventName            string `json:"hookEventName"`
			PermissionDecision       string `json:"permissionDecision"`
			PermissionDecisionReason string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(allowDecision), &decision); err != nil {
		t.Fatal(err)
	}
	if got := decision.HookSpecificOutput; got.HookEventName != "PreToolUse" || got.PermissionDecision != "allow" || got.PermissionDecisionReason != "jmayor allowlist" {
		t.Fatalf("decision: %+v", got)
	}
}

func TestDeniedCallIsLoggedWithToolReasonAndInput(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	fire(t, root, map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": map[string]any{"command": "git status"}})
	var line struct{ At, Tool, Reason, Input string }
	json.Unmarshal([]byte(strings.TrimSpace(readFile(t, mayorPath(root, "denials.log")))), &line)
	if line.Tool != "Bash" || line.At == "" || !strings.Contains(line.Reason, "git") || !strings.Contains(line.Input, "git status") {
		t.Fatalf("denial line: %+v", line)
	}
}

func guardStamps(t *testing.T) []string {
	t.Helper()
	entries, _ := os.ReadDir(filepath.Join(stateDir(), "guard"))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestGuardStampsEveryCallHandledInTheMayorFolderAllowedOrDenied(t *testing.T) {
	isolate(t)
	now = func() time.Time { return base }
	root := t.TempDir()
	enable(t, root)
	const second = "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d"
	call := func(session, cwd, command string) {
		fire(t, root, map[string]any{"hook_event_name": "PreToolUse", "session_id": session, "cwd": cwd, "tool_name": "Bash", "tool_input": map[string]any{"command": command}})
	}
	inside := filepath.Join(mayorDir(root), "sub")
	call(sid, inside, "jmayor ls")
	call(second, inside, "git status")
	if got := guardStamps(t); strings.Join(got, " ") != sid+" "+second {
		t.Fatalf("stamps: %v", got)
	}
	if got := strings.TrimSpace(readFile(t, guardStampPath(sid))); got != stamp() {
		t.Fatalf("stamp content %q, want %q", got, stamp())
	}
}

func TestGuardWritesNoStampOutsideTheMayorFolderOrForABadSessionId(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	for session, cwd := range map[string]string{sid: `D:\work\repo`, "../../x": mayorDir(root), "": mayorDir(root), "short": mayorDir(root)} {
		fire(t, root, map[string]any{"hook_event_name": "PreToolUse", "session_id": session, "cwd": cwd, "tool_name": "Bash", "tool_input": map[string]any{"command": "jmayor ls"}})
	}
	if got := guardStamps(t); len(got) != 0 {
		t.Fatalf("stamps: %v", got)
	}
}

func TestDisabledMayorWritesNoStamp(t *testing.T) {
	isolate(t)
	for name, cfg := range map[string]map[string]any{"absent": nil, "disabled": {"enabled": false}} {
		root := t.TempDir()
		if cfg != nil {
			writeConfig(t, root, cfg)
		}
		fire(t, root, map[string]any{"hook_event_name": "PreToolUse", "session_id": sid, "cwd": mayorDir(root), "tool_name": "Bash", "tool_input": map[string]any{"command": "jmayor ls"}})
		if got := guardStamps(t); len(got) != 0 {
			t.Fatalf("%s: stamps %v", name, got)
		}
	}
}

func TestAllowedCallsAreLoggedToTheCallLogAndNotToTheDenialLog(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	long := "jmayor show " + strings.Repeat("k", 300)
	fire(t, root, map[string]any{"hook_event_name": "PreToolUse", "session_id": sid, "tool_name": "Bash", "tool_input": map[string]any{"command": "jmayor ls"}})
	fire(t, root, map[string]any{"hook_event_name": "PreToolUse", "session_id": sid, "tool_name": "Read", "tool_input": map[string]any{"file_path": filepath.Join(claudeDir(), "mayor", "daily.md")}})
	fire(t, root, map[string]any{"hook_event_name": "PreToolUse", "session_id": sid, "tool_name": "PowerShell", "tool_input": map[string]any{"command": long}})
	if _, err := os.Stat(mayorPath(root, "denials.log")); err == nil {
		t.Fatal("an allowed call must not reach the denial log")
	}
	var lines []struct{ At, Session, Tool, Command string }
	for _, line := range strings.Split(strings.TrimSpace(readFile(t, mayorPath(root, "calls.log"))), "\n") {
		var entry struct{ At, Session, Tool, Command string }
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, entry)
	}
	if len(lines) != 3 || lines[0].Session != sid || lines[0].Tool != "Bash" || lines[0].Command != "jmayor ls" || lines[0].At == "" {
		t.Fatalf("calls: %+v", lines)
	}
	if lines[1].Tool != "Read" || !strings.HasSuffix(filepath.ToSlash(lines[1].Command), "mayor/daily.md") || len([]rune(lines[2].Command)) != 200 {
		t.Fatalf("calls: %+v", lines)
	}
}

func TestToolInputThatIsNotAnObjectIsDenied(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	enable(t, root)
	for _, payload := range []string{
		`{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":"jmayor ls"}`,
		`{"hook_event_name":"PreToolUse","tool_name":"Read","tool_input":[1]}`,
		`{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":null}`,
	} {
		var out bytes.Buffer
		err := cmdHook(root, strings.NewReader(payload), &out)
		if out.Len() != 0 || exitCode(t, err) != 2 {
			t.Fatalf("%s: out=%q err=%v", payload, out.String(), err)
		}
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

func TestDisabledGuardDeniesEvenAllowlistedCalls(t *testing.T) {
	isolate(t)
	for name, cfg := range map[string]map[string]any{"absent": nil, "disabled": {"enabled": false}, "broken": {"enabled": "yes"}} {
		root := t.TempDir()
		if cfg != nil {
			writeConfig(t, root, cfg)
		}
		for _, row := range guardRows(root) {
			if !row.allow {
				continue
			}
			ev := map[string]any{"hook_event_name": "PreToolUse", "tool_name": row.tool, "tool_input": row.input}
			if out, err := fire(t, root, ev); out != "" || exitCode(t, err) != 2 {
				t.Fatalf("%s: %s %v must be denied: out=%q err=%v", name, row.tool, row.input, out, err)
			}
		}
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
