package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fireCard(t *testing.T, root, payload string) string {
	t.Helper()
	var out bytes.Buffer
	if err := cmdCard(root, strings.NewReader(payload), &out); err != nil {
		t.Fatalf("card must never fail: %v", err)
	}
	return out.String()
}

func compactPayload(transcript string) string {
	return fmt.Sprintf(`{"hook_event_name":"SessionStart","source":"compact","session_id":"s1","transcript_path":%q}`, transcript)
}

func cardSession(t *testing.T, lines ...string) (root, transcript string) {
	t.Helper()
	isolate(t)
	root = t.TempDir()
	pp(t, root, "new", "p", "T-1", "status=active", "next=run the verify step", "stage=verify")
	pp(t, root, "new", "p", "T-2")
	transcript = filepath.Join(t.TempDir(), "s1.jsonl")
	if err := os.WriteFile(transcript, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, transcript
}

func cardContext(t *testing.T, out string) string {
	t.Helper()
	var got struct {
		Hook struct {
			Event   string `json:"hookEventName"`
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Hook.Event != "SessionStart" {
		t.Fatalf("not a SessionStart context: %q", out)
	}
	return got.Hook.Context
}

func TestCompactionCardNamesTheLastLedgerTaskWithItsStageCard(t *testing.T) {
	root, transcript := cardSession(t,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Ledger: p/T-2 - x"}]}}`,
		`{"type":"user","message":{"content":"Ledger: p/T-1 - y"}}`)
	cards := filepath.Join(claudeDir(), "skills", "jflow", "cards")
	os.MkdirAll(cards, 0o755)
	os.WriteFile(filepath.Join(cards, "verify.md"), []byte("# Verify card\nRun the checks.\n"), 0o644)
	text := cardContext(t, fireCard(t, root, compactPayload(transcript)))
	for _, want := range []string{"Ledger: p/T-1 - " + filepath.Join(root, "p", "T-1"), "Status: active", "Next: run the verify step", "Stage: verify", "# Verify card\nRun the checks."} {
		if !strings.Contains(text, want) {
			t.Errorf("card lacks %q:\n%s", want, text)
		}
	}
}

func TestCompactionCardWithoutACardFileStillGivesTheLedgerLine(t *testing.T) {
	root, transcript := cardSession(t, `{"type":"user","message":{"content":"Ledger: p/T-1 - y"}}`)
	text := cardContext(t, fireCard(t, root, compactPayload(transcript)))
	if !strings.Contains(text, "Ledger: p/T-1 - ") || !strings.HasSuffix(text, "Stage: verify\n") {
		t.Fatalf("card: %q", text)
	}
}

func TestCompactionCardWorksWhileTheMayorIsDisabled(t *testing.T) {
	root, transcript := cardSession(t, `{"type":"user","message":{"content":"Ledger: p/T-1 - y"}}`)
	writeConfig(t, root, map[string]any{"enabled": false})
	if out := fireCard(t, root, compactPayload(transcript)); !strings.Contains(out, "p/T-1") {
		t.Fatalf("the card is not gated by the Mayor switch: %q", out)
	}
}

func TestCompactionCardIsSilentOnAnythingUnexpected(t *testing.T) {
	root, transcript := cardSession(t, `{"type":"user","message":{"content":"Ledger: p/gone - y"}}`)
	plain, _ := cardSession(t, `{"type":"user","message":{"content":"no ledger line"}}`)
	for name, payload := range map[string]string{
		"startup":        strings.Replace(compactPayload(transcript), `"compact"`, `"startup"`, 1),
		"stop":           strings.Replace(compactPayload(transcript), "SessionStart", "Stop", 1),
		"garbage":        "not json",
		"empty":          "",
		"missing file":   compactPayload(filepath.Join(t.TempDir(), "none.jsonl")),
		"unknown task":   compactPayload(transcript),
		"no ledger line": compactPayload(plain),
		"no transcript":  `{"hook_event_name":"SessionStart","source":"compact"}`,
	} {
		if out := fireCard(t, root, payload); out != "" {
			t.Errorf("%s: want silence, got %q", name, out)
		}
	}
}

func TestCompactionCardNeverReadsAStageThatIsAPath(t *testing.T) {
	root, transcript := cardSession(t, `{"type":"user","message":{"content":"Ledger: p/T-1 - y"}}`)
	pp(t, root, "set", "T-1", "stage=../../secret")
	os.MkdirAll(claudeDir(), 0o755)
	os.WriteFile(filepath.Join(claudeDir(), "secret.md"), []byte("SECRET"), 0o644)
	if text := cardContext(t, fireCard(t, root, compactPayload(transcript))); strings.Contains(text, "SECRET") {
		t.Fatalf("a stage with a path read a file: %q", text)
	}
}
