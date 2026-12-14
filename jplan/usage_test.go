package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func assistantLine(id string, in, out, write, read int, text string) string {
	return fmt.Sprintf(`{"type":"assistant","message":{"id":%q,"usage":{"input_tokens":%d,"output_tokens":%d,"cache_creation_input_tokens":%d,"cache_read_input_tokens":%d},"content":[{"type":"text","text":%q}]}}`,
		id, in, out, write, read, text)
}

func hookSession(t *testing.T, lines ...string) (home, transcriptPath string) {
	t.Helper()
	home = t.TempDir()
	realHome, realIn := userHome, stdin
	userHome = func() (string, error) { return home, nil }
	t.Cleanup(func() { userHome, stdin = realHome, realIn })
	transcriptPath = filepath.Join(home, "s1.jsonl")
	if err := os.WriteFile(transcriptPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return home, transcriptPath
}

func setHandoffTokens(t *testing.T, home string, tokens int) {
	t.Helper()
	os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
	if err := os.WriteFile(filepath.Join(home, ".claude", "jflow.json"), []byte(fmt.Sprintf(`{"handoffTokens":%d}`, tokens)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPromptWithoutAConfiguredLimitNeverAsksForAHandoff(t *testing.T) {
	root := t.TempDir()
	pp(t, root, "new", "p", "T-1")
	_, path := hookSession(t, assistantLine("m1", 10, 100, 1000, 900000, "Ledger: p/T-1 - x"))
	if out := fireUsage(t, root, "UserPromptSubmit", path); out != "" {
		t.Fatalf("the gate is off unless handoffTokens is set: %s", out)
	}
}

func fireUsage(t *testing.T, root, event, transcriptPath string) string {
	t.Helper()
	stdin = strings.NewReader(fmt.Sprintf(`{"session_id":"s1","transcript_path":%q,"hook_event_name":%q}`, transcriptPath, event))
	return pp(t, root, "usage")
}

func TestStopWritesTheSessionsTokensToTheTaskItNames(t *testing.T) {
	root := t.TempDir()
	pp(t, root, "new", "p", "T-1")
	pp(t, root, "new", "p", "other")
	_, path := hookSession(t,
		`{"type":"user","message":{"content":"Ledger: p/other - not the assistant's line"}}`,
		assistantLine("m1", 10, 100, 1000, 5000, "Ledger: p/T-1 - /root/p/T-1/"),
		assistantLine("m1", 10, 120, 1000, 5000, "same reply, second block"),
		assistantLine("m2", 1, 50, 200, 7000, "Ledger: p/T-1 - /root/p/T-1/ and Ledger: p/other - once"),
	)
	sub := filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents")
	os.MkdirAll(sub, 0o755)
	os.WriteFile(filepath.Join(sub, "agent-a.jsonl"), []byte(assistantLine("a1", 5, 500, 300, 900, "reading")+"\n"), 0o644)

	fireUsage(t, root, "Stop", path)
	show := pp(t, root, "show", "T-1")
	// m1 counts once with its last usage: 10+120+1000, m2: 1+50+200, agent: 5+500+300.
	if !strings.Contains(show, `"tokens": 2186`) || !strings.Contains(show, `"cache_read": 12900`) {
		t.Fatalf("tokens are input, output and cache writes, once per message, subagents included:\n%s", show)
	}
	if other := pp(t, root, "show", "other"); strings.Contains(other, "tokens") {
		t.Fatalf("the task named most often by the assistant gets the tokens:\n%s", other)
	}

	before, _ := os.ReadFile(filepath.Join(root, "p", "T-1", "task.json"))
	fireUsage(t, root, "Stop", path)
	after, _ := os.ReadFile(filepath.Join(root, "p", "T-1", "task.json"))
	if !bytes.Equal(before, after) {
		t.Fatal("a Stop with no new usage leaves task.json alone")
	}

	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString(assistantLine("m3", 0, 14, 0, 0, "more") + "\n")
	f.Close()
	fireUsage(t, root, "Stop", path)
	if show := pp(t, root, "show", "T-1"); !strings.Contains(show, `"tokens": 2200`) {
		t.Fatalf("a later Stop replaces the session's figure, it does not add to it:\n%s", show)
	}
}

func TestHooksStaySilentOnAnythingUnexpected(t *testing.T) {
	root := t.TempDir()
	_, path := hookSession(t, assistantLine("m1", 1, 1, 1, 1, "no ledger line here"))
	for _, payload := range []string{"", "not json", `{"session_id":"s1"}`, `{"session_id":"s1","transcript_path":"/nowhere.jsonl","hook_event_name":"Stop"}`,
		fmt.Sprintf(`{"session_id":"s1","transcript_path":%q,"hook_event_name":"Stop"}`, path),
		fmt.Sprintf(`{"session_id":"../s1","transcript_path":%q,"hook_event_name":"UserPromptSubmit"}`, path),
		fmt.Sprintf(`{"session_id":"s1","transcript_path":%q,"hook_event_name":"SubagentStop"}`, path),
	} {
		stdin = strings.NewReader(payload)
		if out := pp(t, root, "usage"); out != "" {
			t.Fatalf("payload %q printed %q", payload, out)
		}
	}
}

func TestPromptAsksForAHandoffOncePerStepAboveTheLimit(t *testing.T) {
	root := t.TempDir()
	pp(t, root, "new", "p", "T-1")
	home, path := hookSession(t, assistantLine("m1", 10, 100, 1000, 100000, "Ledger: p/T-1 - x"))
	setHandoffTokens(t, home, 150000)
	grow := func(id string, read int) {
		f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
		f.WriteString(assistantLine(id, 10, 100, 1000, read, "work") + "\n")
		f.Close()
	}
	if out := fireUsage(t, root, "UserPromptSubmit", path); out != "" {
		t.Fatalf("below the limit nothing is said: %s", out)
	}
	grow("m2", 160000)
	out := fireUsage(t, root, "UserPromptSubmit", path)
	if !strings.Contains(out, `"hookEventName":"UserPromptSubmit"`) || !strings.Contains(out, "p/T-1/handoff.md") || !strings.Contains(out, "about 161K") {
		t.Fatalf("above the limit the notice names the hand-off file of the task:\n%s", out)
	}
	if out := fireUsage(t, root, "UserPromptSubmit", path); out != "" {
		t.Fatalf("the notice is not repeated on the next prompt: %s", out)
	}
	grow("m3", 215000)
	if out := fireUsage(t, root, "UserPromptSubmit", path); !strings.Contains(out, "about 216K") {
		t.Fatalf("it returns one step later: %s", out)
	}
	grow("m4", 40000)
	fireUsage(t, root, "UserPromptSubmit", path)
	grow("m5", 160000)
	if out := fireUsage(t, root, "UserPromptSubmit", path); out == "" {
		t.Fatal("after a compaction the gate is armed again")
	}

	os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
	os.WriteFile(filepath.Join(home, ".claude", "jflow.json"), []byte(`{"handoffTokens":0}`), 0o644)
	grow("m6", 900000)
	if out := fireUsage(t, root, "UserPromptSubmit", path); out != "" {
		t.Fatalf("handoffTokens 0 turns the gate off: %s", out)
	}
}

func TestPromptWithoutALedgerTaskSaysSo(t *testing.T) {
	root := t.TempDir()
	home, path := hookSession(t, assistantLine("m1", 10, 100, 1000, 200000, "no task here"))
	setHandoffTokens(t, home, 150000)
	if out := fireUsage(t, root, "UserPromptSubmit", path); !strings.Contains(out, "names no ledger task") {
		t.Fatalf("no task, no path: %s", out)
	}
}
