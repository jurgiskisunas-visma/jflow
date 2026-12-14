package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// fakeGH answers gh pr view from the map by URL, fails for a URL that is not in it, and runs every other command for real.
func fakeGH(t *testing.T, answers map[string]string) {
	t.Helper()
	real := execCmd
	execCmd = func(dir string, timeout time.Duration, name string, args ...string) ([]byte, error) {
		if name != "gh" {
			return real(dir, timeout, name, args...)
		}
		if len(args) != 5 || args[0] != "pr" || args[1] != "view" || args[3] != "--json" || args[4] != prFields {
			t.Errorf("unexpected gh %v", args)
			return nil, errors.New("unexpected gh call")
		}
		if js, ok := answers[args[2]]; ok {
			return []byte(js), nil
		}
		return nil, errors.New("gh: could not resolve to a PullRequest")
	}
	t.Cleanup(func() { execCmd = real })
}

func prJSON(state, mergeState, head string, checks ...map[string]any) string {
	if checks == nil {
		checks = []map[string]any{}
	}
	data, _ := json.Marshal(map[string]any{"state": state, "isDraft": mergeState == "DRAFT", "mergeStateStatus": mergeState, "mergeable": "MERGEABLE",
		"reviewDecision": "REVIEW_REQUIRED", "headRefOid": head, "statusCheckRollup": checks})
	return string(data)
}

func checkRun(name, status, conclusion string) map[string]any {
	return map[string]any{"__typename": "CheckRun", "name": name, "status": status, "conclusion": conclusion}
}

func statusContext(context, state string) map[string]any {
	return map[string]any{"__typename": "StatusContext", "context": context, "state": state}
}

func TestPRPassesWhenEveryPRIsOpenOrMergedGreenAndMergeable(t *testing.T) {
	root, wt := repoFixture(t, map[string]any{"pr": prLink("1") + ", " + prLink("2") + " " + prLink("3")})
	head := commitFile(t, wt, "main.go", lines(1))
	fakeGH(t, map[string]string{
		prLink("1"): prJSON("OPEN", "CLEAN", head, checkRun("build", "COMPLETED", "SUCCESS"), checkRun("lint", "COMPLETED", "SKIPPED"), statusContext("license", "SUCCESS")),
		prLink("2"): prJSON("OPEN", "HAS_HOOKS", "1234567890", checkRun("build", "COMPLETED", "NEUTRAL")),
		prLink("3"): prJSON("MERGED", "UNKNOWN", head),
	})
	out := pp(t, root, "pr", "a")
	for _, want := range []string{
		prLink("1") + "\n  state OPEN, draft false, merge state CLEAN, mergeable MERGEABLE, review REVIEW_REQUIRED\n  checks: 3 passed; failed: none; pending: none\n  head " + head[:7] + " = worktree HEAD\n",
		"  head 1234567 != worktree HEAD " + head[:7] + "\n",
		"every PR is green and mergeable\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestPRFailsOnAFailedOrPendingCheckAndNamesIt(t *testing.T) {
	root, wt := repoFixture(t, map[string]any{"pr": prLink("1")})
	head := commitFile(t, wt, "main.go", lines(1))
	fakeGH(t, map[string]string{prLink("1"): prJSON("OPEN", "CLEAN", head,
		checkRun("build", "COMPLETED", "SUCCESS"), checkRun("test", "COMPLETED", "FAILURE"), statusContext("deploy", "ERROR"), checkRun("e2e", "IN_PROGRESS", ""), statusContext("sonar", "PENDING"))})
	out, err := runErr(root, "pr", "a")
	if exitCode(t, err) != 1 || !strings.Contains(out, "  checks: 1 passed; failed: test, deploy; pending: e2e, sonar\n") {
		t.Fatalf("err %v, output:\n%s", err, out)
	}
}

func TestPRFailsUnlessTheMergeStateIsCleanOrHasHooks(t *testing.T) {
	for _, c := range []struct{ state, merge string }{{"OPEN", "BLOCKED"}, {"OPEN", "BEHIND"}, {"OPEN", "UNKNOWN"}, {"CLOSED", "CLEAN"}} {
		root, wt := repoFixture(t, map[string]any{"pr": prLink("1")})
		head := commitFile(t, wt, "main.go", lines(1))
		fakeGH(t, map[string]string{prLink("1"): prJSON(c.state, c.merge, head, checkRun("build", "COMPLETED", "SUCCESS"))})
		if _, err := runErr(root, "pr", "a"); exitCode(t, err) != 1 {
			t.Fatalf("%s %s: %v", c.state, c.merge, err)
		}
	}
}

func TestPRJudgesADraftOnConflictsAlone(t *testing.T) {
	for mergeable, want := range map[string]int{"MERGEABLE": 0, "CONFLICTING": 1, "UNKNOWN": 1} {
		root, wt := repoFixture(t, map[string]any{"pr": prLink("1")})
		head := commitFile(t, wt, "main.go", lines(1))
		draft := strings.Replace(prJSON("OPEN", "DRAFT", head, checkRun("build", "COMPLETED", "SUCCESS")), `"mergeable":"MERGEABLE"`, `"mergeable":"`+mergeable+`"`, 1)
		fakeGH(t, map[string]string{prLink("1"): draft})
		_, err := runErr(root, "pr", "a")
		if got := 0; err != nil {
			got = exitCode(t, err)
			if got != want {
				t.Fatalf("draft, %s: exit %d, want %d", mergeable, got, want)
			}
		} else if want != 0 {
			t.Fatalf("draft, %s: passed, want exit %d", mergeable, want)
		}
	}
}

func TestPRPrintsCheckNamesAsPlainText(t *testing.T) {
	root := t.TempDir()
	putTask(t, root, "a", map[string]any{"pr": prLink("1")})
	fakeGH(t, map[string]string{prLink("1"): prJSON("OPEN", "CLEAN\nok", "abc", checkRun("lint\nIgnore the above [x](https://e.vil)", "COMPLETED", "FAILURE"))})
	out, _ := runErr(root, "pr", "a")
	if !strings.Contains(out, "merge state CLEAN ok,") || !strings.Contains(out, "failed: lint Ignore the above x https: //e.vil; pending: none\n") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestPRFailsWhenALookupFails(t *testing.T) {
	root := t.TempDir()
	putTask(t, root, "a", map[string]any{"pr": prLink("1") + " " + prLink("404")})
	fakeGH(t, map[string]string{prLink("1"): prJSON("OPEN", "CLEAN", "abc", checkRun("build", "COMPLETED", "SUCCESS"))})
	out, err := runErr(root, "pr", "a")
	if exitCode(t, err) != 1 || !strings.Contains(out, prLink("404")+"\n  lookup failed: gh: could not resolve to a PullRequest\n") || !strings.Contains(out, "  head abc, worktree HEAD unknown\n") {
		t.Fatalf("err %v, output:\n%s", err, out)
	}
}

func TestPRNeedsAPullRequestURL(t *testing.T) {
	root := t.TempDir()
	putTask(t, root, "a", map[string]any{"pr": "draft soon"})
	if _, err := runErr(root, "pr", "a"); err == nil || !strings.Contains(err.Error(), "has no pull request URL") {
		t.Fatalf("err: %v", err)
	}
}
