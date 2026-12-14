package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeProfileText(t *testing.T, root, name, body string) {
	t.Helper()
	path := filepath.Join(root, "_profiles", name+".json")
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func boardSection(board, title string) string {
	i := strings.Index(board, "## "+title)
	if i < 0 {
		return ""
	}
	rest := board[i+3:]
	if j := strings.Index(rest, "\n## "); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

func TestWaitingOnYouIsNumberedOldestFirstWithAgeAndNext(t *testing.T) {
	f := newFixture(t, nil)
	pp(t, f.root, "new", "p", "newer", "status=waiting", "next=pick option A or B")
	f.at(-48 * time.Hour)
	pp(t, f.root, "new", "p", "older", "status=waiting", "next=approve the plan")
	pp(t, f.root, "new", "p", "busy", "status=active")
	f.at(24 * time.Hour)
	f.sync()
	got := boardSection(f.board(), "Waiting on you")
	want := "Waiting on you (2)\n\n1. p/older (3d): approve the plan\n2. p/newer (1d): pick option A or B\n"
	if got != want {
		t.Fatalf("waiting section:\n%q\nwant\n%q", got, want)
	}
}

func TestMergeOrderPutsStackedBasesFirstThenOldest(t *testing.T) {
	f := newFixture(t, nil)
	writeProfileText(t, f.root, "acme", `{"prReviewers":{"core":["ann"]},"autoMerge":{"core":true}}`)
	green := func(n int, created, head, baseRef string) map[string]any {
		return prNode("acme/core", n, map[string]any{"reviewDecision": "APPROVED", "createdAt": created, "headRefName": head, "baseRefName": baseRef})
	}
	f.setPRs([]map[string]any{
		green(3, "2026-11-01T00:00:00Z", "top", "middle"),
		green(2, "2026-11-02T00:00:00Z", "middle", "bottom"),
		green(1, "2026-11-03T00:00:00Z", "bottom", "main"),
		green(4, "2026-10-01T00:00:00Z", "alone", "main"),
		prNode("acme/core", 5, map[string]any{"reviewDecision": "APPROVED", "checks": "FAILURE"}),
		prNode("acme/core", 6, map[string]any{"reviewDecision": "APPROVED", "isDraft": true}),
		prNode("acme/core", 7, nil),
	}, nil)
	f.sync()
	got := boardSection(f.board(), "Merge order")
	for i, n := range []string{"4", "1", "2", "3"} {
		if !strings.Contains(got, string(rune('1'+i))+". [acme/core#"+n+"]") {
			t.Errorf("position %d must be #%s", i+1, n)
		}
	}
	if !strings.HasPrefix(got, "Merge order (4)") || !strings.Contains(got, "(base main, auto-merge on)") {
		t.Fatalf("merge order:\n%s", got)
	}
	if strings.Contains(got, "No profile sets") {
		t.Fatalf("both keys are set:\n%s", got)
	}
}

func TestMissingProfileKeysAreNamedOnceOnTheBoard(t *testing.T) {
	f := newFixture(t, nil)
	writeProfileText(t, f.root, "acme", `{"prReviewers":{"core":["ann"]}}`)
	f.setPRs([]map[string]any{prNode("acme/core", 1, map[string]any{"reviewDecision": "APPROVED"}), prNode("acme/infra", 2, map[string]any{"reviewDecision": "APPROVED"})}, nil)
	f.sync()
	board := f.board()
	if strings.Count(board, "No profile sets") != 1 || !strings.Contains(board, "No profile sets autoMerge;") || !strings.Contains(board, "auto-merge not set") {
		t.Fatalf("board:\n%s", board)
	}
}

func TestSlackDraftListsMyPRsThatNeedReviewersWithTheProfileReviewers(t *testing.T) {
	f := newFixture(t, nil)
	writeProfileText(t, f.root, "acme", `{"prReviewers":{"Core":["ann","bob"]},"autoMerge":{}}`)
	f.setPRs([]map[string]any{
		prNode("acme/core", 1, nil),
		prNode("acme/infra", 2, nil),
		prNode("acme/core", 3, map[string]any{"isDraft": true}),
		prNode("acme/core", 4, map[string]any{"reviewDecision": "APPROVED"}),
	}, nil)
	f.sync()
	got := readFile(t, mayorPath(f.root, "drafts", "slack-2026-11-16.md"))
	for _, want := range []string{"Draft only", "Title 1 https://github.com/acme/core/pull/1 (@ann @bob)", "Title 2 https://github.com/acme/infra/pull/2 (no reviewers in the profile)"} {
		if !strings.Contains(got, want) {
			t.Errorf("draft lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "pull/3") || strings.Contains(got, "pull/4") {
		t.Fatalf("drafts and approved PRs need no reviewers:\n%s", got)
	}
}

func TestNoSlackDraftWhenNoPRNeedsReviewers(t *testing.T) {
	f := newFixture(t, nil)
	f.setPRs([]map[string]any{prNode("acme/core", 4, map[string]any{"reviewDecision": "APPROVED"})}, nil)
	f.sync()
	if _, err := os.Stat(mayorPath(f.root, "drafts")); err == nil {
		t.Fatal("no draft folder expected")
	}
}
