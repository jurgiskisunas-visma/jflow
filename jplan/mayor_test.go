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

// isolate points the Mayor's home-folder state at a temp folder and fails any external command that a test did not stub.
func isolate(t *testing.T) {
	t.Helper()
	realState, realClaude, realExec, realNow := stateDir, claudeDir, execCmd, now
	home := t.TempDir()
	claudeDir = func() string { return filepath.Join(home, ".claude") }
	stateDir = func() string { return filepath.Join(claudeDir(), "state", "jmayor") }
	execCmd = func(dir string, timeout time.Duration, name string, args ...string) ([]byte, error) {
		t.Errorf("unexpected command %s %v", name, args)
		return nil, os.ErrInvalid
	}
	t.Cleanup(func() { stateDir, claudeDir, execCmd, now = realState, realClaude, realExec, realNow })
}

func writeConfig(t *testing.T, root string, cfg map[string]any) {
	t.Helper()
	data, _ := json.Marshal(cfg)
	if err := os.MkdirAll(mayorPath(root), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mayorPath(root, "config.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func enable(t *testing.T, root string) {
	t.Helper()
	writeConfig(t, root, map[string]any{"enabled": true, "link": true, "orphanSince": "2026-01-01T00:00:00Z"})
}

func TestConfigAbsentOrInvalidIsDisabled(t *testing.T) {
	root := t.TempDir()
	if loadConfig(root).Enabled {
		t.Fatal("absent config must be disabled")
	}
	os.MkdirAll(mayorPath(root), 0o755)
	os.WriteFile(mayorPath(root, "config.json"), []byte(`{"enabled": true,`), 0o644)
	if loadConfig(root).Enabled {
		t.Fatal("invalid config must be disabled")
	}
}

func TestConfigDefaultsAndBOM(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(mayorPath(root), 0o755)
	os.WriteFile(mayorPath(root, "config.json"), []byte("\xEF\xBB\xBF{\"enabled\": true, \"runner\": \"claude\", \"stallDays\": 0}"), 0o644)
	cfg := loadConfig(root)
	if !cfg.Enabled || cfg.Runner != "claude" || cfg.StallDays != 3 || cfg.RetentionDays != 30 || cfg.T3Command != "t3" || cfg.OrphanIdleHours != 20 || cfg.MaxOrphansPerRun != 10 {
		t.Fatalf("defaults: %+v", cfg)
	}
}

func TestLockExcludesAndTakesOverStale(t *testing.T) {
	root := t.TempDir()
	release, err := acquireLock(root, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := acquireLock(root, 0); err != errLockBusy {
		t.Fatalf("second holder must be refused, got %v", err)
	}
	release()
	release, err = acquireLock(root, 0)
	if err != nil {
		t.Fatalf("released lock must be free: %v", err)
	}
	old := time.Now().Add(-lockStale - time.Minute)
	if err := os.Chtimes(mayorPath(root, ".lock"), old, old); err != nil {
		t.Fatal(err)
	}
	takeover, err := acquireLock(root, 0)
	if err != nil {
		t.Fatalf("stale lock must be taken over: %v", err)
	}
	takeover()
}

func TestWithLockWaitsForRelease(t *testing.T) {
	root := t.TempDir()
	release, _ := acquireLock(root, 0)
	go func() {
		time.Sleep(100 * time.Millisecond)
		release()
	}()
	if err := withLock(root, func() error { return nil }); err != nil {
		t.Fatalf("withLock must wait for the holder: %v", err)
	}
}

func TestInboxDisabledPrintsNotice(t *testing.T) {
	root := t.TempDir()
	for _, args := range [][]string{{"inbox"}, {"inbox", "add", "health", "key=k", "title=t"}, {"inbox", "dismiss", "1"}} {
		if got := strings.TrimSpace(pp(t, root, args...)); got != "mayor disabled" {
			t.Fatalf("%v printed %q", args, got)
		}
	}
	if _, err := os.Stat(mayorPath(root, "inbox.json")); err == nil {
		t.Fatal("disabled mayor must not write")
	}
}

func TestInboxAddIsIdempotentAndNeverReopens(t *testing.T) {
	root := t.TempDir()
	enable(t, root)
	pp(t, root, "inbox", "add", "health", "key=health:orphans:2026-W46", "title=Orphans pile up", "detail=line one\nline two", "link=https://example.com/x")
	pp(t, root, "inbox", "add", "health", "key=health:orphans:2026-W46", "title=Orphans pile up again")
	ib, err := loadInbox(root)
	if err != nil || len(ib.Items) != 1 || ib.Items[0].Detail != "line one line two" || ib.Items[0].State != "open" {
		t.Fatalf("repeat add must be a no-op: %v %+v", err, ib)
	}
	pp(t, root, "inbox", "dismiss", "1", "not", "useful")
	pp(t, root, "inbox", "add", "health", "key=health:orphans:2026-W46", "title=Orphans pile up")
	ib, _ = loadInbox(root)
	if len(ib.Items) != 1 || ib.Items[0].State != "dismissed" || ib.Items[0].Note != "not useful" || ib.Items[0].Closed == "" {
		t.Fatalf("a dismissed key stays dismissed: %+v", ib.Items)
	}
}

func TestInboxAddRejectsBadInput(t *testing.T) {
	root := t.TempDir()
	enable(t, root)
	for _, args := range [][]string{
		{"inbox", "add", "review-request", "key=k", "title=t"},
		{"inbox", "add", "health", "title=t"},
		{"inbox", "add", "health", "key=k"},
		{"inbox", "add", "health", "key=k", "title=t", "link=http://example.com"},
		{"inbox", "add", "health", "key=k", "title=t", "link=https://example.com/a b"},
		{"inbox", "accept", "x"},
		{"inbox", "accept", "9"},
	} {
		if err := run(args, root, &bytes.Buffer{}); err == nil {
			t.Fatalf("%v must fail", args)
		}
	}
}

func TestInboxAddCapsLengths(t *testing.T) {
	root := t.TempDir()
	enable(t, root)
	pp(t, root, "inbox", "add", "health", "key=k", "title="+strings.Repeat("t", 300), "detail="+strings.Repeat("d", 1500))
	ib, _ := loadInbox(root)
	if len([]rune(ib.Items[0].Title)) != 200 || len([]rune(ib.Items[0].Detail)) != 1000 {
		t.Fatalf("caps: %d %d", len(ib.Items[0].Title), len(ib.Items[0].Detail))
	}
}

func TestInboxAcceptDismissOnlyOpenItemsAndListing(t *testing.T) {
	root := t.TempDir()
	enable(t, root)
	pp(t, root, "inbox", "add", "health", "key=a", "title=first")
	pp(t, root, "inbox", "add", "health", "key=b", "title=second")
	pp(t, root, "inbox", "accept", "1")
	if err := run([]string{"inbox", "dismiss", "1"}, root, &bytes.Buffer{}); err == nil {
		t.Fatal("a closed item cannot be dismissed")
	}
	open := pp(t, root, "inbox")
	if strings.Contains(open, "first") || !strings.Contains(open, "second") {
		t.Fatalf("default listing shows open items only:\n%s", open)
	}
	if all := pp(t, root, "inbox", "all"); !strings.Contains(all, "first") || !strings.Contains(all, "accepted") {
		t.Fatalf("all shows closed items:\n%s", all)
	}
}

func TestUnderDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "_mayor", "run")
	for path, want := range map[string]bool{
		dir:                                     true,
		filepath.Join(dir, "sub", "x"):          true,
		dir + "-other":                          false,
		filepath.Dir(dir):                       false,
		filepath.Join(dir, "..", "run", "file"): true,
	} {
		if got := underDir(path, dir); got != want {
			t.Errorf("underDir(%q) = %v, want %v", path, got, want)
		}
	}
}
