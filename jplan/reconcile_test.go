package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	prMerged = `{"mergedAt":"2026-11-10T08:00:00Z","state":"MERGED"}`
	prClosed = `{"mergedAt":null,"state":"CLOSED"}`
	prOpen   = `{"mergedAt":null,"state":"OPEN"}`
)

func prLink(n string) string { return "https://github.com/o/r/pull/" + n }

// ledgerWithPRs answers gh pr view from the map, fails for a number that is not in it, and records every command.
func ledgerWithPRs(t *testing.T, prs map[string]string) (root string, calls *[]string) {
	t.Helper()
	isolate(t)
	now = func() time.Time { return base }
	calls = &[]string{}
	execCmd = func(dir string, timeout time.Duration, name string, args ...string) ([]byte, error) {
		*calls = append(*calls, name+" "+strings.Join(args, " "))
		if name == "gh" && len(args) == 5 && args[0] == "pr" && args[1] == "view" && args[3] == "--json" && args[4] == "state,mergedAt" {
			if js, ok := prs[strings.TrimPrefix(args[2], prLink(""))]; ok {
				return []byte(js), nil
			}
			return nil, errors.New("gh: could not resolve to a PullRequest")
		}
		t.Errorf("unexpected command %s %v", name, args)
		return nil, os.ErrInvalid
	}
	return t.TempDir(), calls
}

func taskFile(t *testing.T, root, id string) string {
	t.Helper()
	return readFile(t, filepath.Join(root, "p", id, "task.json"))
}

func learnings(root, id string) string {
	data, _ := os.ReadFile(filepath.Join(root, "p", id, "learnings.md"))
	return string(data)
}

func TestReconcileClosesATaskWhoseSinglePRMerged(t *testing.T) {
	root, _ := ledgerWithPRs(t, map[string]string{"7": prMerged})
	putTask(t, root, "a", map[string]any{"pr": prLink("7"), "next": "wait for the merge"})
	out := pp(t, root, "reconcile", "apply")
	if out != "closed\n- p/a: PR #7 merged 2026-11-10\n1 closed, 0 closed unmerged, 0 open, 0 skipped\n" {
		t.Fatalf("output:\n%s", out)
	}
	got, err := find(root, "a")
	if err != nil || got.s("status") != "done" || got.s("closed") != "2026-11-16" || got.s("next") != "" {
		t.Fatalf("task: %v %+v", err, got.m)
	}
	if l := learnings(root, "a"); l != "- 2026-11-16: closed by reconcile; PR #7 merged 2026-11-10; events: none\n" {
		t.Fatalf("learnings: %q", l)
	}
	if index := readFile(t, filepath.Join(root, "INDEX.md")); !strings.Contains(index, "0 open, 1 closed") {
		t.Fatalf("index:\n%s", index)
	}
}

func TestReconcileClosesOnlyWhenEveryPRMergedAndCountsEventsPerClass(t *testing.T) {
	root, _ := ledgerWithPRs(t, map[string]string{"1": prMerged, "2": prMerged, "3": `{"mergedAt":"2026-11-12T09:00:00Z","state":"MERGED"}`, "4": prOpen, "5": prClosed})
	all := append(events("rework", 1), events("correction", 1, 2)...)
	putTask(t, root, "all", map[string]any{"pr": prLink("1") + ", " + prLink("2") + ";" + prLink("3") + " ", "events": all})
	putTask(t, root, "mixed", map[string]any{"pr": prLink("1") + " " + prLink("4")})
	putTask(t, root, "half", map[string]any{"pr": prLink("1") + " " + prLink("5")})
	before := taskFile(t, root, "mixed") + taskFile(t, root, "half")
	out := pp(t, root, "reconcile", "apply")
	for _, want := range []string{
		"closed\n- p/all: PR #1 merged 2026-11-10, PR #2 merged 2026-11-10, PR #3 merged 2026-11-12\n",
		"open\n", "- p/mixed: PR #1 merged 2026-11-10, PR #4 open\n", "- p/half: PR #1 merged 2026-11-10, PR #5 closed\n",
		"1 closed, 0 closed unmerged, 2 open, 0 skipped\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
	if l := learnings(root, "all"); !strings.HasSuffix(l, "PR #3 merged 2026-11-12; events: correction 2, rework 1\n") {
		t.Fatalf("learnings: %q", l)
	}
	if taskFile(t, root, "mixed")+taskFile(t, root, "half") != before || learnings(root, "mixed")+learnings(root, "half") != "" {
		t.Fatal("a task with a PR that is not merged must stay as it was")
	}
}

func TestReconcileLeavesClosedUnmergedToTheOwner(t *testing.T) {
	root, _ := ledgerWithPRs(t, map[string]string{"5": prClosed, "6": prClosed})
	putTask(t, root, "a", map[string]any{"pr": prLink("5") + " " + prLink("6")})
	before := taskFile(t, root, "a")
	out := pp(t, root, "reconcile", "apply")
	if out != "closed unmerged, owner decides\n- p/a: PR #5 closed, PR #6 closed\n0 closed, 1 closed unmerged, 0 open, 0 skipped\n" {
		t.Fatalf("output:\n%s", out)
	}
	if taskFile(t, root, "a") != before || learnings(root, "a") != "" {
		t.Fatal("a closed unmerged task must stay as it was")
	}
}

func TestReconcileReportsAFailedLookupAndGoesOnWithTheOtherTasks(t *testing.T) {
	root, _ := ledgerWithPRs(t, map[string]string{"1": prMerged, "8": "not json", "9": `{}`})
	putTask(t, root, "broken", map[string]any{"pr": prLink("1") + " " + prLink("404")})
	putTask(t, root, "garbled", map[string]any{"pr": prLink("8")})
	putTask(t, root, "empty", map[string]any{"pr": prLink("9")})
	putTask(t, root, "fine", map[string]any{"pr": prLink("1")})
	out := pp(t, root, "reconcile", "apply")
	for _, want := range []string{
		"closed\n- p/fine: PR #1 merged 2026-11-10\n", "open\n- p/empty: PR #9 unknown\n",
		"- p/broken: PR #404 lookup failed: gh: could not resolve to a PullRequest\n", "- p/garbled: PR #8 lookup failed: gh output is not JSON\n",
		"1 closed, 0 closed unmerged, 1 open, 2 skipped\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
	for _, id := range []string{"broken", "garbled", "empty"} {
		if got, _ := find(root, id); got.s("status") != "active" || learnings(root, id) != "" {
			t.Fatalf("%s must not be closed on a lookup that gave no state: %+v", id, got.m)
		}
	}
}

func TestReconcileWithoutApplyChangesNothing(t *testing.T) {
	root, calls := ledgerWithPRs(t, map[string]string{"7": prMerged})
	worktree := t.TempDir()
	putTask(t, root, "a", map[string]any{"pr": prLink("7"), "worktree": worktree})
	before := taskFile(t, root, "a")
	out := pp(t, root, "reconcile")
	if out != "would close\n- p/a: PR #7 merged 2026-11-10\n1 would close, 0 closed unmerged, 0 open, 0 skipped\n" {
		t.Fatalf("output:\n%s", out)
	}
	if taskFile(t, root, "a") != before || learnings(root, "a") != "" || len(*calls) != 1 {
		t.Fatalf("a dry run must only look the PR up: %v", *calls)
	}
	if _, err := os.Stat(filepath.Join(root, "INDEX.md")); err == nil {
		t.Fatal("a dry run must not write the index")
	}
}

func TestReconcileTwiceWritesOneLearningsLineAndNeverReopens(t *testing.T) {
	root, calls := ledgerWithPRs(t, map[string]string{"7": prMerged})
	putTask(t, root, "a", map[string]any{"pr": prLink("7")})
	pp(t, root, "reconcile", "apply")
	closed := taskFile(t, root, "a")
	*calls = nil
	if out := pp(t, root, "reconcile", "apply"); out != "0 closed, 0 closed unmerged, 0 open, 0 skipped\n" || len(*calls) != 0 {
		t.Fatalf("a closed task is not looked up again:\n%s%v", out, *calls)
	}
	if taskFile(t, root, "a") != closed || strings.Count(learnings(root, "a"), "closed by reconcile") != 1 {
		t.Fatalf("learnings: %q", learnings(root, "a"))
	}
	pp(t, root, "set", "a", "status=active")
	pp(t, root, "reconcile", "apply")
	if got, _ := find(root, "a"); got.s("status") != "done" || strings.Count(learnings(root, "a"), "\n") != 1 {
		t.Fatalf("a task the owner reopened is closed again without a second line: %q", learnings(root, "a"))
	}
}

func TestReconcileAppendsToAnExistingLearningsFile(t *testing.T) {
	root, _ := ledgerWithPRs(t, map[string]string{"7": prMerged})
	putTask(t, root, "a", map[string]any{"pr": prLink("7")})
	os.WriteFile(filepath.Join(root, "p", "a", "learnings.md"), []byte("# Learnings\n\n- kept"), 0o644)
	pp(t, root, "reconcile", "apply")
	if l := learnings(root, "a"); !strings.HasPrefix(l, "# Learnings\n\n- kept\n- 2026-11-16: closed by reconcile; ") {
		t.Fatalf("learnings: %q", l)
	}
}

func TestReconcileSkipsTasksWithoutAPRLinkAndClosedOnes(t *testing.T) {
	root, calls := ledgerWithPRs(t, nil)
	putTask(t, root, "none", nil)
	putTask(t, root, "text", map[string]any{"pr": "draft, number 12"})
	putTask(t, root, "done", map[string]any{"pr": prLink("7"), "status": "done"})
	putTask(t, root, "dropped", map[string]any{"pr": prLink("7"), "status": "dropped"})
	before := taskFile(t, root, "none") + taskFile(t, root, "text") + taskFile(t, root, "done") + taskFile(t, root, "dropped")
	if out := pp(t, root, "reconcile", "apply"); out != "0 closed, 0 closed unmerged, 0 open, 0 skipped\n" {
		t.Fatalf("output:\n%s", out)
	}
	if len(*calls) != 0 || taskFile(t, root, "none")+taskFile(t, root, "text")+taskFile(t, root, "done")+taskFile(t, root, "dropped") != before {
		t.Fatalf("tasks without an open PR link are untouched: %v", *calls)
	}
}

func TestReconcileRemovesOnlyACleanWorktreeThatExists(t *testing.T) {
	root, calls := ledgerWithPRs(t, map[string]string{"7": prMerged})
	clean, dirty, gone := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "gone")
	lookups := execCmd
	execCmd = func(dir string, timeout time.Duration, name string, args ...string) ([]byte, error) {
		if name != "git" {
			return lookups(dir, timeout, name, args...)
		}
		*calls = append(*calls, "git "+strings.Join(args, " "))
		switch {
		case args[0] == "-C" && args[2] == "status" && args[1] == dirty:
			return []byte(" M file.go\n"), nil
		case args[0] == "-C" && args[2] == "status", args[0] == "--git-dir":
			return nil, nil
		case args[0] == "-C" && args[2] == "rev-parse":
			return []byte("/repo/.git\n"), nil
		}
		t.Errorf("unexpected git %v", args)
		return nil, os.ErrInvalid
	}
	putTask(t, root, "clean", map[string]any{"pr": prLink("7"), "worktree": clean})
	putTask(t, root, "dirty", map[string]any{"pr": prLink("7"), "worktree": dirty})
	putTask(t, root, "gone", map[string]any{"pr": prLink("7"), "worktree": gone})
	out := pp(t, root, "reconcile", "apply")
	for _, want := range []string{
		"- p/clean: PR #7 merged 2026-11-10; worktree removed: " + clean + "\n",
		"- p/dirty: PR #7 merged 2026-11-10; worktree dirty, kept: " + dirty + "\n",
		"- p/gone: PR #7 merged 2026-11-10; worktree missing: " + gone + "\n",
		"3 closed, ",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
	var removals []string
	for _, c := range *calls {
		if strings.Contains(c, "worktree remove") {
			removals = append(removals, c)
		}
		if strings.Contains(c, "--force") {
			t.Fatalf("a worktree is never forced: %s", c)
		}
	}
	if len(removals) != 1 || removals[0] != "git --git-dir /repo/.git worktree remove "+clean {
		t.Fatalf("removals: %v", removals)
	}
}

func TestReconcileIsALedgerCommandInTheHelp(t *testing.T) {
	if !strings.Contains(pp(t, t.TempDir(), "help"), "jplan reconcile [apply]") {
		t.Fatal("help must list reconcile")
	}
}

func TestDailyRunReconcilesBeforeTheSyncAndTheBriefShowsWhatWasClosed(t *testing.T) {
	f := newFixture(t, map[string]any{"claudeCommand": "claude-test", "orphanSince": base.Format(time.RFC3339)})
	withGuard(t, f.root)
	putTask(t, f.root, "a", map[string]any{"pr": prLink("7")})
	putTask(t, f.root, "b", map[string]any{"pr": prLink("8")})
	var order []string
	brief := ""
	execCmd = func(dir string, timeout time.Duration, name string, args ...string) ([]byte, error) {
		switch {
		case name == "gh" && args[0] == "pr":
			order = append(order, "reconcile")
			if args[2] == prLink("7") {
				return []byte(prMerged), nil
			}
			return []byte(prOpen), nil
		case name == "claude-test":
			order = append(order, "claude")
			f.tick()
			putStamp(t, sid, now())
			f.sync()
			brief = f.brief()
			pp(t, f.root, "mayor", "done", "daily", "reported", "note=One task closed as merged")
			return nil, nil
		}
		order = append(order, "sync")
		return f.exec(dir, timeout, name, args...)
	}
	if err := runDaily(f); err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, " ") != "reconcile reconcile sync claude sync" {
		t.Fatalf("order: %v", order)
	}
	if !strings.HasPrefix(brief, "WORK\n") || !strings.Contains(brief, "RECONCILED (1 closed)\n- p/a PR #7 merged 2026-11-10\n") || strings.Contains(brief, "p/b") {
		t.Fatalf("brief:\n%s", brief)
	}
	if got, _ := find(f.root, "a"); got.s("status") != "done" {
		t.Fatalf("task: %+v", got.m)
	}
	if strings.Contains(f.board(), "p/a [") || !strings.Contains(f.board(), "p/b [active]") {
		t.Fatalf("the board lists only the task that is still open:\n%s", f.board())
	}
	if len(f.state().Reconciled) != 0 {
		t.Fatalf("the done line acknowledges the closed tasks: %v", f.state().Reconciled)
	}
	putStamp(t, sid, now())
	if got := f.brief(); !strings.HasPrefix(got, "NOTHING\n") || strings.Contains(got, "RECONCILED") {
		t.Fatalf("closed tasks are shown once:\n%s", got)
	}
}
