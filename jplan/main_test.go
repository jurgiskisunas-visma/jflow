package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func pp(t *testing.T, root string, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if err := run(args, root, &out); err != nil {
		t.Fatalf("pp %v: %v", args, err)
	}
	return out.String()
}

func TestNewSetLsIndex(t *testing.T) {
	root := t.TempDir()
	pp(t, root, "new", "ato", "ATO-1", "title=Fix the thing", "type=investigate")
	pp(t, root, "new", "personal", "ledger")
	pp(t, root, "set", "ato-1", "status=active", "next=read the logs")
	pp(t, root, "set", "ledger", "status=done")

	ls := pp(t, root, "ls")
	if !strings.Contains(ls, "ATO-1") || !strings.Contains(ls, "read the logs") || strings.Contains(ls, "ledger") {
		t.Fatalf("ls hides closed tasks and shows next:\n%s", ls)
	}
	if all := pp(t, root, "ls", "all"); !strings.Contains(all, "ledger") {
		t.Fatalf("ls all shows closed tasks:\n%s", all)
	}
	index, err := os.ReadFile(filepath.Join(root, "INDEX.md"))
	if err != nil || !strings.Contains(string(index), "1 open, 1 closed") {
		t.Fatalf("index: %v\n%s", err, index)
	}
	for _, f := range []string{"task.json", "task.md", "plan.md"} {
		if _, err := os.Stat(filepath.Join(root, "ato", "ATO-1", f)); err != nil {
			t.Fatalf("missing %s", f)
		}
	}
}

func TestRootResolutionAndJiraLookup(t *testing.T) {
	home := t.TempDir()
	if got := resolveRoot("", home); got != filepath.Join(home, "project-planning") {
		t.Fatalf("default root: %s", got)
	}
	os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
	os.WriteFile(filepath.Join(home, ".claude", "jflow.json"), []byte("\ufeff{\"planningRoot\": \"E:\\\\plans\"}"), 0o644)
	if got := resolveRoot("", home); got != `E:\plans` {
		t.Fatalf("config root: %s", got)
	}
	if got := resolveRoot(`F:\env`, home); got != `F:\env` {
		t.Fatalf("env root wins: %s", got)
	}

	root := t.TempDir()
	if got := strings.TrimSpace(pp(t, root, "root")); got != root {
		t.Fatalf("root command: %s", got)
	}
	pp(t, root, "new", "ato", "ci-speed", "jira=ATO-77")
	pp(t, root, "set", "ato-77", "status=active")
	if show := pp(t, root, "show", "ATO-77"); !strings.Contains(show, `"id": "ci-speed"`) {
		t.Fatalf("show by jira key:\n%s", show)
	}
}

func TestRejectsBadInput(t *testing.T) {
	root := t.TempDir()
	pp(t, root, "new", "ato", "ATO-1")
	for _, args := range [][]string{
		{"set", "ATO-1", "status=finished"},
		{"set", "ATO-1", "type=fun"},
		{"set", "ATO-1", "id=other"},
		{"set", "nope", "status=done"},
		{"new", "ato", "ATO-1"},
		{"new", "ato", "bad name"},
	} {
		if err := run(args, root, &bytes.Buffer{}); err == nil {
			t.Fatalf("pp %v must fail", args)
		}
	}
}

func TestUnknownFieldsSurviveAndEventsCount(t *testing.T) {
	root := t.TempDir()
	for _, id := range []string{"A", "B", "C"} {
		pp(t, root, "new", "p", id)
		pp(t, root, "event", id, "correction", "scope too wide")
	}
	pp(t, root, "event", "A", "rework", "tests rewritten")
	pp(t, root, "event", "A", "rework", "tests rewritten again")
	for _, args := range [][]string{{"event", "A", "rework"}, {"event", "A", "rework", " "}, {"stats", "detial"}} {
		if err := run(args, root, &bytes.Buffer{}); err == nil {
			t.Fatalf("pp %v must fail", args)
		}
	}
	if detail := pp(t, root, "stats", "detail"); !strings.Contains(detail, "p/B  "+time.Now().Format("2006-01-02")+"  scope too wide") || strings.Contains(detail, "tests rewritten") {
		t.Fatalf("detail lists the events of pattern classes only:\n%s", detail)
	}
	pp(t, root, "set", "A", "custom=kept")
	pp(t, root, "set", "A", "status=active")
	if show := pp(t, root, "show", "A"); !strings.Contains(show, `"custom": "kept"`) || !strings.Contains(show, "scope too wide") {
		t.Fatalf("unknown fields and events survive a set:\n%s", show)
	}
	stats := pp(t, root, "stats")
	var correction, rework string
	for _, line := range strings.Split(stats, "\n") {
		if strings.HasPrefix(line, "correction") {
			correction = line
		}
		if strings.HasPrefix(line, "rework") {
			rework = line
		}
	}
	if !strings.Contains(correction, "yes") || strings.Contains(rework, "yes") {
		t.Fatalf("a class in 3 tasks is a pattern, 2 events in one task are not:\n%s", stats)
	}
}

func TestCleanRemovesOnlyOldClosedScratch(t *testing.T) {
	root := t.TempDir()
	scratch := func(id string) string { return filepath.Join(root, "p", id, "scratch", "big.bin") }
	for _, id := range []string{"open", "closed-old", "closed-new"} {
		pp(t, root, "new", "p", id)
		os.MkdirAll(filepath.Dir(scratch(id)), 0o755)
		os.WriteFile(scratch(id), make([]byte, 2048), 0o644)
	}
	real := now
	now = func() time.Time { return real().AddDate(0, 0, -30) }
	pp(t, root, "set", "closed-old", "status=done")
	now = real
	pp(t, root, "set", "closed-new", "status=done")

	pp(t, root, "clean")
	if _, err := os.Stat(scratch("closed-old")); err != nil {
		t.Fatal("dry run must not delete")
	}
	pp(t, root, "clean", "apply")
	if _, err := os.Stat(scratch("closed-old")); err == nil {
		t.Fatal("old closed scratch must go")
	}
	for _, id := range []string{"open", "closed-new"} {
		if _, err := os.Stat(scratch(id)); err != nil {
			t.Fatalf("scratch of %s must stay", id)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "p", "closed-old", "task.md")); err != nil {
		t.Fatal("durable files must stay")
	}
}

func sessionEnv(t *testing.T) {
	t.Helper()
	t.Setenv("CLAUDE_CODE_SESSION_ID", "11111111-aaaa")
	t.Setenv("T3CODE_THREAD_ID", "thread-1")
}

func linked(t *testing.T, root, key, field string) []any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "p", key, "task.json"))
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	list, _ := m[field].([]any)
	return list
}

func TestSessionAndThreadAreLinkedOnceByNewSetAndEvent(t *testing.T) {
	root := t.TempDir()
	enable(t, root)
	sessionEnv(t)
	pp(t, root, "new", "p", "A")
	pp(t, root, "set", "A", "status=active")
	pp(t, root, "event", "A", "rework", "redone")
	pp(t, root, "set", "A", "next=again")
	if s := linked(t, root, "A", "sessions"); len(s) != 1 || s[0] != "11111111-aaaa" {
		t.Fatalf("sessions: %v", s)
	}
	if th := linked(t, root, "A", "threads"); len(th) != 1 || th[0] != "thread-1" {
		t.Fatalf("threads: %v", th)
	}
}

func TestSessionLinkWorksWithoutT3Thread(t *testing.T) {
	root := t.TempDir()
	enable(t, root)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "22222222-bbbb")
	t.Setenv("T3CODE_THREAD_ID", "")
	pp(t, root, "new", "p", "A")
	if len(linked(t, root, "A", "sessions")) != 1 || len(linked(t, root, "A", "threads")) != 0 {
		t.Fatal("session linked, no thread")
	}
}

func TestNoLinkWhenDisabledOrLinkOffOrOutsideSession(t *testing.T) {
	sessionEnv(t)
	for name, cfg := range map[string]map[string]any{
		"absent":   nil,
		"disabled": {"enabled": false, "link": true},
		"link off": {"enabled": true, "link": false},
	} {
		root := t.TempDir()
		if cfg != nil {
			writeConfig(t, root, cfg)
		}
		pp(t, root, "new", "p", "A")
		pp(t, root, "set", "A", "status=active")
		if len(linked(t, root, "A", "sessions")) != 0 || len(linked(t, root, "A", "threads")) != 0 {
			t.Fatalf("%s: ids were linked", name)
		}
	}
	root := t.TempDir()
	enable(t, root)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	pp(t, root, "new", "p", "A")
	if len(linked(t, root, "A", "sessions")) != 0 {
		t.Fatal("no session env, nothing to link")
	}
}

func TestMayorFolderSessionsAreNotLinked(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	enable(t, root)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	pp(t, root, "new", "p", "A")
	sessionEnv(t)
	os.MkdirAll(mayorDir(root), 0o755)
	before, _ := os.Getwd()
	if err := os.Chdir(mayorDir(root)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(before) })
	pp(t, root, "set", "A", "status=active")
	if len(linked(t, root, "A", "sessions")) != 0 {
		t.Fatal("the Mayor's own session must not be added to a task")
	}
}

func TestSessionsAndThreadsAreNotSettable(t *testing.T) {
	root := t.TempDir()
	pp(t, root, "new", "p", "A")
	for _, field := range []string{"threads=x", "sessions=x"} {
		if err := run([]string{"set", "A", field}, root, &bytes.Buffer{}); err == nil {
			t.Fatalf("set %s must fail", field)
		}
	}
}

func TestIdea(t *testing.T) {
	root := t.TempDir()
	pp(t, root, "idea", "try", "slots", "per", "project")
	data, _ := os.ReadFile(filepath.Join(root, "IDEAS.md"))
	if !strings.Contains(string(data), "try slots per project") {
		t.Fatalf("idea parked:\n%s", data)
	}
}
