package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func gateCode(t *testing.T, root string, args ...string) int {
	t.Helper()
	_, err := runErr(root, append([]string{"push-gate"}, args...)...)
	if err == nil {
		return 0
	}
	var exit exitError
	if errors.As(err, &exit) {
		return exit.code
	}
	t.Fatalf("push-gate: %v", err)
	return -1
}

func deltaEvidence(t *testing.T, root, head string, roles ...string) {
	t.Helper()
	for _, r := range roles {
		putEvidence(t, root, "delta-"+head[:7]+"/"+r+".md", "Coverage: complete; read main.go\n")
	}
}

func TestDeltaGateRefusesAnUnreviewedHeadUntilEveryReportAndVerifyExist(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	head := commitFile(t, wt, "main.go", lines(10))
	if code := gateCode(t, root, "dir="+wt); code != 1 {
		t.Fatalf("unreviewed head: exit %d", code)
	}
	out := pp(t, root, "delta", "a")
	for _, want := range []string{"files: main.go\n", "tier: light\n", "code=code-review -> evidence/delta-" + head[:7] + "/code.md\n", "sceptic=sceptic brief -> evidence/delta-" + head[:7] + "/sceptic.md\n", "lens=j-peer-review lens -> "} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	deltaEvidence(t, root, head, "code", "sceptic")
	if _, err := runErr(root, "delta", "a", "done"); err == nil || !strings.Contains(err.Error(), "lens.md") || !strings.Contains(err.Error(), "verify-"+head[:7]) {
		t.Fatalf("done without lens and verify: %v", err)
	}
	deltaEvidence(t, root, head, "lens")
	putEvidence(t, root, "verify-"+head[:7]+".md", "result: pass\n")
	pp(t, root, "delta", "a", "done")
	if code := gateCode(t, root, "dir="+wt); code != 0 {
		t.Fatalf("reviewed head: exit %d", code)
	}
	next := commitFile(t, wt, "main.go", lines(11))
	if code := gateCode(t, root, "dir="+wt); code != 1 {
		t.Fatalf("new commit after review: exit %d", code)
	}
	if out := pp(t, root, "delta", "a"); !strings.Contains(out, "range: "+head[:7]+".."+next[:7]) {
		t.Fatalf("delta starts at the last reviewed head:\n%s", out)
	}
}

func TestDeltaAddsReviewersForABiggerOrSensitiveDelta(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	commitFile(t, wt, "main.go", lines(120))
	if out := pp(t, root, "delta", "a"); !strings.Contains(out, "tier: standard\n") || !strings.Contains(out, "lean=") || !strings.Contains(out, "sceptic=") {
		t.Fatalf("120 lines:\n%s", out)
	}
	commitFile(t, wt, "src/Auth/Login.cs", lines(2))
	if out := pp(t, root, "delta", "a"); !strings.Contains(out, "tier: full\n") || !strings.Contains(out, "effort: max\n") || !strings.Contains(out, "security=my-sec") || !strings.Contains(out, "architecture=arch") {
		t.Fatalf("sensitive path:\n%s", out)
	}
}

func TestDeltaOfACleanBaseMergeNeedsNoReviewers(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	head := commitFile(t, wt, "main.go", lines(3))
	deltaEvidence(t, root, head, "code", "sceptic", "lens")
	putEvidence(t, root, "verify-"+head[:7]+".md", "result: pass\n")
	pp(t, root, "delta", "a", "done")
	gitT(t, wt, "checkout", "-q", "main")
	commitFile(t, wt, "other.txt", "theirs\n")
	gitT(t, wt, "push", "-q", "origin", "main")
	gitT(t, wt, "checkout", "-q", "feat")
	gitT(t, wt, "merge", "-q", "--no-edit", "main")
	if out := pp(t, root, "delta", "a"); !strings.Contains(out, "nothing to review") {
		t.Fatalf("clean merge:\n%s", out)
	}
	pp(t, root, "delta", "a", "done")
	if code := gateCode(t, root, "dir="+wt); code != 0 {
		t.Fatalf("after a clean merge: exit %d", code)
	}
}

func TestPushGateCatchesASideRepoOfTheSessionsTask(t *testing.T) {
	t.Setenv("T3CODE_THREAD_ID", "")
	root, wt := repoFixture(t, map[string]any{"sessions": []any{"sess-1234"}, "type": "implement", "status": "active"})
	tierProfile(t, root)
	commitFile(t, wt, "main.go", lines(3))
	side := filepath.Join(t.TempDir(), "side")
	originClone(t, side, map[string]string{"README.md": "seed\n"})
	gitT(t, side, "checkout", "-q", "-b", "fix")
	head := commitFile(t, side, "build.ps1", "Get-Process -Name '$(Name)'\n")
	if code := gateCode(t, root, "dir="+side, "session=other-session"); code != 0 {
		t.Fatalf("a session that owns no task is not gated: exit %d", code)
	}
	if code := gateCode(t, root, "dir="+side, "session=sess-1234"); code != 1 {
		t.Fatalf("side repo of the session's task: exit %d", code)
	}
	if _, err := runErr(root, "push-gate", "dir="+side, "session=sess-1234"); err == nil || !strings.Contains(err.Error(), `jplan delta p/a "`+side+`"`) {
		t.Fatalf("the suggested command must quote the folder: %v", err)
	}
	if out := pp(t, root, "delta", "a", side); !strings.Contains(out, "files: build.ps1\n") || !strings.Contains(out, "sceptic=") {
		t.Fatalf("side delta:\n%s", out)
	}
	deltaEvidence(t, root, head, "code", "sceptic", "lens")
	pp(t, root, "delta", "a", side, "done")
	if code := gateCode(t, root, "dir="+side, "session=other-session"); code != 0 {
		t.Fatalf("reviewed side repo: exit %d", code)
	}
}

func TestDeltaReviewFullRecordsTheHeadOnlyWhenTheReviewGatePasses(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	head := commitFile(t, wt, "main.go", lines(3))
	putEvidence(t, root, "verify-"+head[:7]+".md", "result: pass\n")
	pp(t, root, "tier", "a")
	if _, err := runErr(root, "delta", "a", "done", "review=full", "head="+head[:7]); err == nil {
		t.Fatal("review=full without reports was accepted")
	}
	for _, r := range []string{"code", "sceptic", "lens"} {
		putEvidence(t, root, "review-"+head[:7]+"/"+r+".md", "Coverage: complete\n")
	}
	if _, err := runErr(root, "delta", "a", "done", "review=full"); err == nil {
		t.Fatal("review=full without head= was accepted")
	}
	pp(t, root, "delta", "a", "done", "review=full", "head="+head[:7])
	if code := gateCode(t, root, "dir="+wt); code != 0 {
		t.Fatalf("after full review: exit %d", code)
	}
}

func TestDeltaReviewFullRefusesReportsWrittenBeforeANewerCommit(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	old := commitFile(t, wt, "main.go", lines(3))
	pp(t, root, "tier", "a")
	for _, r := range []string{"code", "sceptic", "lens"} {
		putEvidence(t, root, "review-"+old[:7]+"/"+r+".md", "Coverage: complete\n")
	}
	t.Setenv("GIT_COMMITTER_DATE", "@4102444800 +0000")
	head := commitFile(t, wt, "main.go", lines(4))
	putEvidence(t, root, "verify-"+head[:7]+".md", "result: pass\n")
	if _, err := runErr(root, "delta", "a", "done", "review=full", "head="+head[:7]); err == nil || !strings.Contains(err.Error(), "written after "+head[:7]) {
		t.Fatalf("stale reports were accepted: %v", err)
	}
}

func TestDeltaRestartsAtTheMergeBaseAfterARewrite(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	head := commitFile(t, wt, "main.go", lines(3))
	deltaEvidence(t, root, head, "code", "sceptic", "lens")
	putEvidence(t, root, "verify-"+head[:7]+".md", "result: pass\n")
	pp(t, root, "delta", "a", "done")
	gitT(t, wt, "reset", "-q", "--hard", "HEAD~1")
	commitFile(t, wt, "other.go", lines(2))
	base := gitT(t, wt, "merge-base", "origin/HEAD", "HEAD")
	if out := pp(t, root, "delta", "a"); !strings.Contains(out, "range: "+base[:7]+"..") || !strings.Contains(out, "files: other.go\n") {
		t.Fatalf("rewritten branch:\n%s", out)
	}
}

func TestDeltaRejectsAnUnquotedFolderSplitInTwo(t *testing.T) {
	root, wt := repoFixture(t, nil)
	if _, err := runErr(root, "delta", "a", wt, "extra"); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("three positional args: %v", err)
	}
}

func TestPushGateChecksEveryPushedRefNotOnlyHead(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	head := commitFile(t, wt, "main.go", lines(3))
	deltaEvidence(t, root, head, "code", "sceptic", "lens")
	putEvidence(t, root, "verify-"+head[:7]+".md", "result: pass\n")
	pp(t, root, "delta", "a", "done")
	gitT(t, wt, "checkout", "-q", "-b", "other")
	commitFile(t, wt, "x.go", lines(2))
	gitT(t, wt, "checkout", "-q", "feat")
	if code := gateCode(t, root, "dir="+wt); code != 0 {
		t.Fatalf("HEAD is reviewed: exit %d", code)
	}
	if code := gateCode(t, root, "dir="+wt, "refs=feat,other"); code != 1 {
		t.Fatalf("an unreviewed branch pushed by name: exit %d", code)
	}
	if code := gateCode(t, root, "dir="+wt, "refs=HEAD~1"); code != 0 {
		t.Fatalf("an ancestor of a reviewed commit: exit %d", code)
	}
	if code := gateCode(t, root, "dir="+wt, "all=1"); code != 3 {
		t.Fatalf("--all: exit %d", code)
	}
}

func TestPushGateAllowsWhenAnyTaskOfTheRepoReviewedIt(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	head := commitFile(t, wt, "main.go", lines(3))
	unit, _ := unitKey(wt)
	putTask(t, root, "old", map[string]any{"status": "waiting", "reviewed": map[string]any{unit: "0000000000000000000000000000000000000000"}})
	putTask(t, root, "b", map[string]any{"status": "active", "reviewed": map[string]any{unit: head}})
	if code := gateCode(t, root, "dir="+wt); code != 0 {
		t.Fatalf("another open task recorded HEAD: exit %d", code)
	}
}

func TestPushGateAllowsOutsideALedgerAndAsksForAnUnreadableFolder(t *testing.T) {
	_, wt := repoFixture(t, nil)
	if code := gateCode(t, filepath.Join(t.TempDir(), "missing"), "dir="+wt); code != 0 {
		t.Fatalf("no ledger: exit %d", code)
	}
	root, _ := repoFixture(t, nil)
	if code := gateCode(t, root, "dir="+t.TempDir(), "pr=1"); code != 0 {
		t.Fatalf("gh pr create outside a work tree: exit %d", code)
	}
	if code := gateCode(t, root, "dir="+t.TempDir()); code != 3 {
		t.Fatalf("a push from a folder that is not a work tree: exit %d", code)
	}
	if code := gateCode(t, root, "dir="+filepath.Join(t.TempDir(), "$WT"), "pr=1"); code != 3 {
		t.Fatalf("a folder that does not exist: exit %d", code)
	}
}

func TestDeltaOfASideRepoWorksAfterTheTaskWorktreeIsGone(t *testing.T) {
	root, _ := repoFixture(t, map[string]any{"worktree": filepath.Join(t.TempDir(), "deleted")})
	tierProfile(t, root)
	side := filepath.Join(t.TempDir(), "it's side")
	originClone(t, side, map[string]string{"README.md": "seed\n"})
	gitT(t, side, "checkout", "-q", "-b", "fix")
	head := commitFile(t, side, "a.ps1", "x\n")
	if out := pp(t, root, "delta", "a", side); !strings.Contains(out, "files: a.ps1\n") {
		t.Fatalf("side delta:\n%s", out)
	}
	deltaEvidence(t, root, head, "code", "sceptic", "lens")
	pp(t, root, "delta", "a", side, "done")
	if code := gateCode(t, root, "dir="+side); code != 0 {
		t.Fatalf("reviewed side repo: exit %d", code)
	}
}

func TestDeltaLeavesOutRolesNoAgentCanRun(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	commitFile(t, wt, "main.go", lines(120))
	if out := pp(t, root, "delta", "a"); strings.Contains(out, noAgent) || !strings.Contains(out, "lean=") {
		t.Fatalf("roles without an agent:\n%s", out)
	}
}

func TestReviewedIsNotSettableByHand(t *testing.T) {
	root, _ := repoFixture(t, nil)
	if _, err := runErr(root, "set", "a", "reviewed=x"); err == nil {
		t.Fatal("reviewed= was accepted")
	}
}
