package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func prLink(n string) string { return "https://github.com/o/r/pull/" + n }

func fakeGH(t *testing.T, prs map[string]string) {
	t.Helper()
	real := execCmd
	t.Cleanup(func() { execCmd = real })
	execCmd = func(dir string, timeout time.Duration, name string, args ...string) ([]byte, error) {
		answer, ok := prs[args[2]]
		if !ok {
			return nil, errors.New("HTTP 404")
		}
		return []byte(answer), nil
	}
}

func TestReconcileClosesOnlyTasksWhoseEveryPRMerged(t *testing.T) {
	root := t.TempDir()
	merged, open, closed := `{"state":"MERGED","mergedAt":"2026-11-19T07:00:00Z"}`, `{"state":"OPEN"}`, `{"state":"CLOSED"}`
	fakeGH(t, map[string]string{prLink("1"): merged, prLink("2"): merged, prLink("3"): open, prLink("4"): closed})
	pp(t, root, "new", "p", "one", "pr="+prLink("1"))
	pp(t, root, "event", "one", "review-finding", "null check missing")
	pp(t, root, "new", "p", "both", "pr="+prLink("1")+" "+prLink("2"))
	pp(t, root, "new", "p", "mixed", "pr="+prLink("1")+", "+prLink("3"))
	pp(t, root, "new", "p", "abandoned", "pr="+prLink("4"))
	pp(t, root, "new", "p", "lost", "pr="+prLink("9"))
	pp(t, root, "new", "p", "nopr")
	pp(t, root, "new", "p", "dropped", "pr="+prLink("1"), "status=dropped")

	dry := pp(t, root, "reconcile")
	if !strings.Contains(dry, "would close") || strings.Contains(pp(t, root, "show", "one"), `"done"`) {
		t.Fatalf("a dry run reports and changes nothing:\n%s", dry)
	}
	if _, err := os.Stat(filepath.Join(root, "p", "one", "learnings.md")); err == nil {
		t.Fatal("a dry run writes no learnings.md")
	}

	out := pp(t, root, "reconcile", "apply")
	for _, want := range []string{
		"- p/one: PR #1 merged 2026-11-19", "- p/both: PR #1 merged 2026-11-19, PR #2 merged 2026-11-19",
		"- p/mixed: PR #1 merged 2026-11-19, PR #3 open", "- p/abandoned: PR #4 closed", "- p/lost: PR #9 lookup failed: HTTP 404",
		"2 closed, 1 closed unmerged, 1 open, 1 skipped",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "nopr") || strings.Contains(out, "dropped") {
		t.Fatalf("tasks without a PR and closed tasks are not looked at:\n%s", out)
	}
	for id, status := range map[string]string{"one": "done", "both": "done", "mixed": "todo", "abandoned": "todo", "lost": "todo"} {
		if show := pp(t, root, "show", id); !strings.Contains(show, `"status": "`+status+`"`) {
			t.Fatalf("%s must be %s:\n%s", id, status, show)
		}
	}
	learned, _ := os.ReadFile(filepath.Join(root, "p", "one", "learnings.md"))
	if !strings.Contains(string(learned), "closed by reconcile; PR #1 merged 2026-11-19; events: review-finding 1") {
		t.Fatalf("learnings line: %q", learned)
	}

	pp(t, root, "set", "one", "status=review")
	pp(t, root, "reconcile", "apply")
	again, _ := os.ReadFile(filepath.Join(root, "p", "one", "learnings.md"))
	if strings.Count(string(again), "closed by reconcile") != 1 {
		t.Fatalf("a second close writes no second line:\n%s", again)
	}
}

func TestEveryJplanCommandNamedInTheDocsExists(t *testing.T) {
	span := regexp.MustCompile("`[^`\n]+`")
	call := regexp.MustCompile(`\bjplan ([a-z][a-z-]*)`)
	real := stdin
	stdin = strings.NewReader("")
	defer func() { stdin = real }()
	fakeGH(t, nil)
	checked := 0
	err := filepath.WalkDir("..", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return err
		}
		if !strings.HasSuffix(path, ".md") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, s := range span.FindAllString(string(data), -1) {
			for _, m := range call.FindAllStringSubmatch(s, -1) {
				checked++
				if err := run([]string{m[1]}, t.TempDir(), &bytes.Buffer{}); err != nil && strings.Contains(err.Error(), "unknown command") {
					t.Errorf("%s names `jplan %s`, which is not a command", path, m[1])
				}
			}
		}
		return nil
	})
	if err != nil || checked == 0 {
		t.Fatalf("walked the docs: %v, %d calls checked", err, checked)
	}
}
