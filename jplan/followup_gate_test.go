package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func gate(t *testing.T, root string, ev map[string]any) string {
	t.Helper()
	data, _ := json.Marshal(ev)
	var out bytes.Buffer
	if err := cmdFollowupGate(root, bytes.NewReader(data), &out); err != nil {
		t.Fatalf("followup-gate: %v", err)
	}
	return out.String()
}

func stopEvent() map[string]any {
	return map[string]any{"hook_event_name": "Stop", "session_id": "sess-0001", "stop_hook_active": false}
}

func watchEvent(name, until string) map[string]any {
	in := map[string]any{"url": prLink("1")}
	if until != "" {
		in["until"] = until
	}
	return map[string]any{"hook_event_name": name, "session_id": "sess-0001", "tool_name": "mcp__t3-code__watch_pull_request", "tool_input": in}
}

// ownedTask is task a with PR 1 (3 open feedback items), owned by T3 thread th1.
func ownedTask(t *testing.T, fields map[string]any) string {
	t.Helper()
	t.Setenv("T3CODE_THREAD_ID", "th1")
	root := feedbackTask(t, "")
	tk, _ := find(root, "a")
	tk.m["status"], tk.m["threads"] = "review", []any{"th1"}
	for k, v := range fields {
		tk.m[k] = v
	}
	if err := save(tk); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestGateBlocksStopUntilTheThreadWatchesThePRUntilMerged(t *testing.T) {
	root := ownedTask(t, nil)
	out := gate(t, root, stopEvent())
	if !strings.Contains(out, `"decision":"block"`) || !strings.Contains(out, `until:\"merged\"`) || !strings.Contains(out, prLink("1")) {
		t.Fatalf("want a block asking for a merged watch, got %s", out)
	}
	if again := gate(t, root, stopEvent()); !strings.Contains(again, `until:\"merged\"`) {
		t.Fatalf("a missing watch blocks every stop until fixed, got %s", again)
	}
}

func TestGateBlocksOncePerNewSetOfOpenFeedback(t *testing.T) {
	root := ownedTask(t, map[string]any{"watches": map[string]any{"o/r/1": "merged"}})
	out := gate(t, root, stopEvent())
	if !strings.Contains(out, `"decision":"block"`) || !strings.Contains(out, "3 open feedback") || !strings.Contains(out, "followup") {
		t.Fatalf("want a followup block, got %s", out)
	}
	if again := gate(t, root, stopEvent()); again != "" {
		t.Fatalf("the same set must not block twice, got %s", again)
	}
}

func TestGateSendsAReviewTaskToTheReplyRoundNotTheFollowupCard(t *testing.T) {
	root := ownedTask(t, map[string]any{"type": "review", "watches": map[string]any{"o/r/1": "merged"}})
	out := gate(t, root, stopEvent())
	if !strings.Contains(out, `"decision":"block"`) || !strings.Contains(out, "j-peer-review step 8") || strings.Contains(out, "jflow-followup") {
		t.Fatalf("want a block pointing at the peer review reply round, got %s", out)
	}
	if again := gate(t, root, stopEvent()); again != "" {
		t.Fatalf("the same set must not block twice, got %s", again)
	}
}

func TestGateStillAsksAReviewTaskToWatchUntilMerged(t *testing.T) {
	root := ownedTask(t, map[string]any{"type": "review"})
	if out := gate(t, root, stopEvent()); !strings.Contains(out, `until:\"merged\"`) {
		t.Fatalf("want a merged-watch block for a review task, got %s", out)
	}
}

func TestGateLeavesStopAloneWhenItAlreadyContinuedOrIsNotTheOwner(t *testing.T) {
	root := ownedTask(t, nil)
	ev := stopEvent()
	ev["stop_hook_active"] = true
	if out := gate(t, root, ev); out != "" {
		t.Fatalf("stop_hook_active: want nothing, got %s", out)
	}
	t.Setenv("T3CODE_THREAD_ID", "th-other")
	if out := gate(t, root, stopEvent()); out != "" {
		t.Fatalf("another thread: want nothing, got %s", out)
	}
}

func TestGateIgnoresAMergedPR(t *testing.T) {
	t.Setenv("T3CODE_THREAD_ID", "th1")
	root := t.TempDir()
	putTask(t, root, "a", map[string]any{"pr": prLink("1"), "status": "review", "threads": []any{"th1"}})
	fakeFeedbackGH(t, map[string][2]string{prLink("1"): {prJSON("MERGED", "UNKNOWN", "abc1234"), classifyFixture()}})
	if out := gate(t, root, stopEvent()); out != "" {
		t.Fatalf("merged PR: want nothing, got %s", out)
	}
}

func TestGateDeniesAWatchOnATaskPRThatStopsBeforeMerge(t *testing.T) {
	root := ownedTask(t, nil)
	if out := gate(t, root, watchEvent("PreToolUse", "checks")); !strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Fatalf("until checks: want deny, got %s", out)
	}
	if out := gate(t, root, watchEvent("PreToolUse", "")); !strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Fatalf("until omitted on a new watch: want deny, got %s", out)
	}
	if out := gate(t, root, watchEvent("PreToolUse", "merged")); out != "" {
		t.Fatalf("until merged: want no decision, got %s", out)
	}
	other := watchEvent("PreToolUse", "checks")
	other["tool_input"] = map[string]any{"repository": "o/other", "number": 9, "until": "checks"}
	if out := gate(t, root, other); out != "" {
		t.Fatalf("a PR outside the ledger: want no decision, got %s", out)
	}
}

func TestGateAsksBeforeUnwatchingAnOpenTaskPR(t *testing.T) {
	root := ownedTask(t, nil)
	ev := watchEvent("PreToolUse", "")
	ev["tool_name"] = "mcp__t3-code__unwatch_pull_request"
	if out := gate(t, root, ev); !strings.Contains(out, `"permissionDecision":"ask"`) {
		t.Fatalf("want ask, got %s", out)
	}
}

func TestGateRecordsTheWatchAndTheOwner(t *testing.T) {
	root := ownedTask(t, map[string]any{"threads": []any{"th1", "th0"}})
	gate(t, root, watchEvent("PostToolUse", "merged"))
	tk, _ := find(root, "a")
	if w, _ := tk.m["watches"].(map[string]any); w["o/r/1"] != "merged" {
		t.Fatalf("watches = %v", tk.m["watches"])
	}
	if th, _ := tk.m["threads"].([]any); len(th) != 2 || th[1] != "th1" {
		t.Fatalf("the watching thread must become the owner (last), threads = %v", tk.m["threads"])
	}
	gate(t, root, watchEvent("PostToolUse", ""))
	tk, _ = find(root, "a")
	if w, _ := tk.m["watches"].(map[string]any); w["o/r/1"] != "merged" {
		t.Fatalf("until omitted keeps the current value, watches = %v", tk.m["watches"])
	}
	un := watchEvent("PostToolUse", "")
	un["tool_name"] = "mcp__t3-code__unwatch_pull_request"
	gate(t, root, un)
	tk, _ = find(root, "a")
	if w, _ := tk.m["watches"].(map[string]any); w["o/r/1"] != nil {
		t.Fatalf("unwatch must remove it, watches = %v", tk.m["watches"])
	}
}

func TestLinkingAPRGivesItToTheOnlyOpenTaskTheThreadOwns(t *testing.T) {
	t.Setenv("T3CODE_THREAD_ID", "th1")
	root := t.TempDir()
	putTask(t, root, "a", map[string]any{"status": "waiting", "threads": []any{"th1"}})
	putTask(t, root, "b", map[string]any{"status": "active", "threads": []any{"th1", "th2"}})
	gate(t, root, map[string]any{"hook_event_name": "PostToolUse", "tool_name": "mcp__t3-code__link_pull_requests",
		"tool_input": map[string]any{"urls": []any{prLink("4"), "https://example.com/x"}}})
	gate(t, root, map[string]any{"hook_event_name": "PostToolUse", "tool_name": "mcp__t3-code__link_pull_request",
		"tool_input": map[string]any{"repository": "o/r", "number": 5}})
	a, _ := find(root, "a")
	if a.s("pr") != prLink("4")+", "+prLink("5") {
		t.Fatalf("pr = %q", a.s("pr"))
	}
	if b, _ := find(root, "b"); b.s("pr") != "" {
		t.Fatalf("a task owned by another thread must not get it: %q", b.s("pr"))
	}
	gate(t, root, map[string]any{"hook_event_name": "PostToolUse", "tool_name": "mcp__t3-code__link_pull_request",
		"tool_input": map[string]any{"url": prLink("4")}})
	if a, _ = find(root, "a"); a.s("pr") != prLink("4")+", "+prLink("5") {
		t.Fatalf("a PR already on a task is not added again: %q", a.s("pr"))
	}
}

func TestUnseenFeedbackBecomesASyncConditionUntilASessionSawIt(t *testing.T) {
	root := ownedTask(t, map[string]any{"watches": map[string]any{"o/r/1": "merged"}})
	tasks, _ := loadAll(root)
	conds := feedbackConditions(tasks)
	if len(conds) != 1 || conds[0].kind != "pr-feedback" || !strings.Contains(conds[0].title, "3 unhandled") {
		t.Fatalf("conditions = %+v", conds)
	}
	gate(t, root, stopEvent())
	tasks, _ = loadAll(root)
	if conds := feedbackConditions(tasks); len(conds) != 0 {
		t.Fatalf("after the owner saw it: conditions = %+v", conds)
	}
}
