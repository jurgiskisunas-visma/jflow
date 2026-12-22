package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := runCommand("", time.Minute, "git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

func commitFile(t *testing.T, wt, name, body string) string {
	t.Helper()
	return commitFiles(t, wt, map[string]string{name: body})
}

func commitFiles(t *testing.T, wt string, files map[string]string) string {
	t.Helper()
	names := []string{"add", "--"}
	for name, body := range files {
		path := filepath.Join(wt, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	gitT(t, wt, names...)
	gitT(t, wt, "commit", "-q", "-m", "change "+names[2])
	return gitT(t, wt, "rev-parse", "HEAD")
}

// originClone makes a bare origin holding files on main and clones it to dir, so origin/HEAD is set.
func originClone(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	tmp := t.TempDir()
	origin, seed := filepath.Join(tmp, "origin.git"), filepath.Join(tmp, "seed")
	runCommand("", time.Minute, "git", "init", "-q", "--bare", "-b", "main", origin)
	runCommand("", time.Minute, "git", "init", "-q", "-b", "main", seed)
	commitFiles(t, seed, files)
	gitT(t, seed, "push", "-q", origin, "main")
	if out, err := runCommand("", time.Minute, "git", "clone", "-q", origin, dir); err != nil {
		t.Fatalf("clone: %v %s", err, out)
	}
}

// repoFixture makes a clone named app on branch feat with origin/HEAD set, and task p/a whose worktree is the clone.
func repoFixture(t *testing.T, fields map[string]any) (root, wt string) {
	t.Helper()
	wt = filepath.Join(t.TempDir(), "repos", "app")
	originClone(t, wt, map[string]string{"README.md": "seed\n"})
	gitT(t, wt, "checkout", "-q", "-b", "feat")
	root = t.TempDir()
	m := map[string]any{"worktree": wt}
	for k, v := range fields {
		m[k] = v
	}
	putTask(t, root, "a", m)
	return root, wt
}

func writeProfile(t *testing.T, root string, p map[string]any) {
	t.Helper()
	if err := writeJSON(filepath.Join(root, "_profiles", "p.json"), p); err != nil {
		t.Fatal(err)
	}
}

func checksProfile(t *testing.T, root string, checks ...map[string]any) {
	t.Helper()
	list := []any{}
	for _, c := range checks {
		list = append(list, c)
	}
	writeProfile(t, root, map[string]any{"checks": map[string]any{"app": list}})
}

func runErr(root string, args ...string) (string, error) {
	var out bytes.Buffer
	err := run(args, root, &out)
	return out.String(), err
}

func evidence(t *testing.T, root, name string) string {
	t.Helper()
	return readFile(t, filepath.Join(root, "p", "a", "evidence", name))
}

func overrides(t *testing.T, root string) []string {
	t.Helper()
	got, err := find(root, "a")
	if err != nil {
		t.Fatal(err)
	}
	var notes []string
	for _, e := range taskEvents(got) {
		if e.class == "override" {
			notes = append(notes, e.note)
		}
	}
	return notes
}

func TestVerifyPassesAndWritesTheReceiptAndTheLog(t *testing.T) {
	root, wt := repoFixture(t, nil)
	checksProfile(t, root, map[string]any{"name": "build", "run": "echo built"}, map[string]any{"name": "test", "run": "echo 'ran 3 tests'; echo 'ran 2 tests'", "tests": `ran (\d+) tests`})
	head := commitFile(t, wt, "main.go", "package main\n")
	out := pp(t, root, "verify", "a")
	want := "commit " + head + "\ncheck build: exit 0\ncheck test: exit 0, tests 5\nresult: pass\n"
	if got := evidence(t, root, "verify-"+head[:7]+".md"); got != want {
		t.Fatalf("receipt:\n%s", got)
	}
	if !strings.HasPrefix(out, want) {
		t.Fatalf("output:\n%s", out)
	}
	if log := readFile(t, filepath.Join(root, "p", "a", "scratch", "test-"+head[:7]+".log")); !strings.Contains(log, "ran 3 tests") {
		t.Fatalf("log: %q", log)
	}
}

func TestVerifyFailsWithExitOneOnANonZeroExit(t *testing.T) {
	root, wt := repoFixture(t, nil)
	checksProfile(t, root, map[string]any{"name": "build", "run": "exit 2"})
	head := commitFile(t, wt, "main.go", "package main\n")
	_, err := runErr(root, "verify", "a")
	if exitCode(t, err) != 1 {
		t.Fatalf("err: %v", err)
	}
	if got := evidence(t, root, "verify-"+head[:7]+".md"); !strings.Contains(got, "check build: exit 2\nresult: fail\n") {
		t.Fatalf("receipt:\n%s", got)
	}
}

func TestVerifyFailsWhenATestCountIsZeroOrNotFound(t *testing.T) {
	for name, run := range map[string]string{"zero": "echo 'ran 0 tests'", "missing": "echo 'no summary'"} {
		root, wt := repoFixture(t, nil)
		checksProfile(t, root, map[string]any{"name": "test", "run": run, "tests": `ran (\d+) tests`})
		head := commitFile(t, wt, "main.go", "package main\n")
		if _, err := runErr(root, "verify", "a"); exitCode(t, err) != 1 {
			t.Fatalf("%s: err %v", name, err)
		}
		if got := evidence(t, root, "verify-"+head[:7]+".md"); !strings.Contains(got, "check test: exit 0, tests 0\nresult: fail\n") {
			t.Fatalf("%s: receipt:\n%s", name, got)
		}
	}
}

func TestVerifyMarksACheckThatRanOutOfTime(t *testing.T) {
	root, wt := repoFixture(t, nil)
	checksProfile(t, root, map[string]any{"name": "slow", "run": "sleep 20", "timeoutMin": 0.03})
	head := commitFile(t, wt, "main.go", "package main\n")
	if _, err := runErr(root, "verify", "a"); exitCode(t, err) != 1 {
		t.Fatalf("err: %v", err)
	}
	if got := evidence(t, root, "verify-"+head[:7]+".md"); !strings.Contains(got, "check slow: exit -1\n") {
		t.Fatalf("receipt:\n%s", got)
	}
	if log := readFile(t, filepath.Join(root, "p", "a", "scratch", "slow-"+head[:7]+".log")); !strings.Contains(log, "timed out after") {
		t.Fatalf("log: %q", log)
	}
}

func TestVerifyRefusesADirtyTreeUnlessForced(t *testing.T) {
	root, wt := repoFixture(t, nil)
	checksProfile(t, root, map[string]any{"name": "build", "run": "echo ok"})
	commitFile(t, wt, "main.go", "package main\n")
	os.WriteFile(filepath.Join(wt, "loose.txt"), []byte("x"), 0o644)
	if _, err := runErr(root, "verify", "a"); err == nil || !strings.Contains(err.Error(), "uncommitted changes") || !strings.Contains(err.Error(), `force="reason"`) {
		t.Fatalf("err: %v", err)
	}
	pp(t, root, "verify", "a", "force=generated file, not part of the change")
	if got := overrides(t, root); len(got) != 1 || got[0] != "generated file, not part of the change" {
		t.Fatalf("overrides: %v", got)
	}
}

func TestVerifyRefusesAnEmptyDiff(t *testing.T) {
	root, _ := repoFixture(t, nil)
	checksProfile(t, root, map[string]any{"name": "build", "run": "echo ok"})
	if _, err := runErr(root, "verify", "a"); err == nil || !strings.Contains(err.Error(), "nothing to verify: origin/main..HEAD is empty") {
		t.Fatalf("err: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "p", "a", "evidence")); err == nil {
		t.Fatal("a refused verify writes no receipt")
	}
}

func TestVerifyWithoutAChecksListSaysHowToAddOne(t *testing.T) {
	root, wt := repoFixture(t, nil)
	writeProfile(t, root, map[string]any{"checks": map[string]any{"_note": "later", "app": "dotnet test", "webapps": map[string]any{"build": "npm run build"}}})
	commitFile(t, wt, "main.go", "package main\n")
	_, err := runErr(root, "verify", "a")
	if err == nil || !strings.Contains(err.Error(), `no checks for app in `) || !strings.Contains(err.Error(), `"checks": {"app": [{"name": "build", "run": "dotnet build"}`) {
		t.Fatalf("err: %v", err)
	}
}

func TestVerifyUsesTheRepoListBeforeTheStarFallback(t *testing.T) {
	root, wt := repoFixture(t, nil)
	writeProfile(t, root, map[string]any{"checks": map[string]any{"*": []any{map[string]any{"name": "star", "run": "echo star"}}}})
	commitFile(t, wt, "main.go", "package main\n")
	if out := pp(t, root, "verify", "a"); !strings.Contains(out, "check star: exit 0\n") {
		t.Fatalf("star fallback:\n%s", out)
	}
	writeProfile(t, root, map[string]any{"checks": map[string]any{"*": []any{map[string]any{"name": "star", "run": "echo star"}}, "app": []any{map[string]any{"name": "own", "run": "echo own"}}}})
	if out := pp(t, root, "verify", "a"); !strings.Contains(out, "check own: exit 0\n") || strings.Contains(out, "star") {
		t.Fatalf("repo list wins:\n%s", out)
	}
}

func TestBaselineRefusesOnceTheBranchHasCommitsUnlessForced(t *testing.T) {
	root, wt := repoFixture(t, nil)
	checksProfile(t, root, map[string]any{"name": "build", "run": "echo ok"})
	head := commitFile(t, wt, "main.go", "package main\n")
	if _, err := runErr(root, "verify", "a", "baseline"); err == nil || !strings.Contains(err.Error(), "origin/main..HEAD already has 1 commits") {
		t.Fatalf("err: %v", err)
	}
	pp(t, root, "verify", "a", "baseline", "force=forgot the baseline")
	if got := evidence(t, root, "baseline-"+head[:7]+".md"); got != "commit "+head+"\ncheck build: exit 0\nresult: pass\n" {
		t.Fatalf("baseline:\n%s", got)
	}
	if got := overrides(t, root); len(got) != 1 || got[0] != "forgot the baseline" {
		t.Fatalf("overrides: %v", got)
	}
}

func TestVerifyPassesACheckThatAlsoFailedAtTheBaseline(t *testing.T) {
	root, wt := repoFixture(t, nil)
	checksProfile(t, root, map[string]any{"name": "lint", "run": "exit 1"}, map[string]any{"name": "build", "run": "echo ok"})
	baseSHA := gitT(t, wt, "rev-parse", "HEAD")
	if _, err := runErr(root, "verify", "a", "baseline"); exitCode(t, err) != 1 {
		t.Fatalf("a failing baseline still exits 1: %v", err)
	}
	head := commitFile(t, wt, "main.go", "package main\n")
	pp(t, root, "verify", "a")
	want := "commit " + head + "\ncheck lint: exit 1, base: also failed at " + baseSHA[:7] + "\ncheck build: exit 0\nresult: pass\n"
	if got := evidence(t, root, "verify-"+head[:7]+".md"); got != want {
		t.Fatalf("receipt:\n%s", got)
	}
	checksProfile(t, root, map[string]any{"name": "lint", "run": "exit 1"}, map[string]any{"name": "build", "run": "exit 1"})
	if _, err := runErr(root, "verify", "a"); exitCode(t, err) != 1 {
		t.Fatalf("a check that passed at the baseline and fails now fails: %v", err)
	}
}

func putEvidence(t *testing.T, root, name, body string) {
	t.Helper()
	path := filepath.Join(root, "p", "a", "evidence", filepath.FromSlash(name))
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReviewStatusListsEverythingThatIsMissing(t *testing.T) {
	root, wt := repoFixture(t, nil)
	head := commitFile(t, wt, "main.go", lines(3))
	_, err := runErr(root, "set", "a", "status=review")
	if err == nil || err.Error() != "status=review needs evidence/verify-"+head[:7]+".md with result: pass; a computed tier (run jplan tier p/a); override with force=\"reason\"" {
		t.Fatalf("err: %v", err)
	}
	if got, _ := find(root, "a"); got.s("status") != "active" {
		t.Fatalf("status: %s", got.s("status"))
	}
}

func TestReviewStatusNeedsACoverageReportForEveryReviewerRole(t *testing.T) {
	root, wt := repoFixture(t, nil)
	head := commitFile(t, wt, "main.go", lines(3))
	putEvidence(t, root, "verify-"+head[:7]+".md", "commit "+head+"\ncheck build: exit 0\nresult: pass\n")
	pp(t, root, "tier", "a")
	putEvidence(t, root, "review-"+head[:7]+"/code.md", "Coverage: complete; read main.go\n\nNo findings.\n")
	putEvidence(t, root, "review-"+head[:7]+"/sceptic.md", "Coverage: complete; read main.go\n")
	putEvidence(t, root, "review-"+head[:7]+"/lens.md", "No findings.\nCoverage: complete\n")
	_, err := runErr(root, "set", "a", "status=review")
	if err == nil || !strings.HasPrefix(err.Error(), "status=review needs evidence/review-*/lens.md whose first line starts with Coverage:;") {
		t.Fatalf("err: %v", err)
	}
	putEvidence(t, root, "review-0000000/lens.md", "Coverage: partial; read main.go; not read the rest\n")
	pp(t, root, "set", "a", "status=review")
	if got, _ := find(root, "a"); got.s("status") != "review" {
		t.Fatalf("status: %s", got.s("status"))
	}
}

func TestReviewStatusNeedsAPassingVerifyForTheWorktreeHead(t *testing.T) {
	root, wt := repoFixture(t, nil)
	old := commitFile(t, wt, "main.go", lines(3))
	putEvidence(t, root, "verify-"+old[:7]+".md", "commit "+old+"\nresult: pass\n")
	pp(t, root, "tier", "a")
	putEvidence(t, root, "review-x/code.md", "Coverage: complete\n")
	putEvidence(t, root, "review-x/lens.md", "Coverage: complete\n")
	head := commitFile(t, wt, "main.go", lines(4))
	if _, err := runErr(root, "set", "a", "status=review"); err == nil || !strings.Contains(err.Error(), "verify-"+head[:7]+".md with result: pass") {
		t.Fatalf("a receipt for an older commit does not count: %v", err)
	}
	putEvidence(t, root, "verify-"+head[:7]+".md", "commit "+head+"\nresult: fail\n")
	if _, err := runErr(root, "set", "a", "status=review"); err == nil || !strings.Contains(err.Error(), "verify-"+head[:7]+".md with result: pass") {
		t.Fatalf("a failed receipt does not count: %v", err)
	}
}

func TestReviewStatusOverrideIsRecordedAsAnEvent(t *testing.T) {
	root, wt := repoFixture(t, nil)
	commitFile(t, wt, "main.go", lines(3))
	pp(t, root, "set", "a", "status=review", "force=docs-only change")
	got, _ := find(root, "a")
	if got.s("status") != "review" || got.s("force") != "" || strings.Join(overrides(t, root), "|") != "docs-only change" {
		t.Fatalf("task: %+v", got.m)
	}
}

func TestReviewStatusIsNotGatedForReviewAndInvestigateTasks(t *testing.T) {
	root := t.TempDir()
	putTask(t, root, "a", map[string]any{"type": "review"})
	pp(t, root, "set", "a", "status=review")
	if got, _ := find(root, "a"); got.s("status") != "review" {
		t.Fatalf("status: %s", got.s("status"))
	}
}

func homeConfig(t *testing.T, cfg string) {
	t.Helper()
	home := t.TempDir()
	real := userHome
	userHome = func() (string, error) { return home, nil }
	t.Cleanup(func() { userHome = real })
	if cfg != "" {
		os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
		os.WriteFile(filepath.Join(home, ".claude", "jflow.json"), []byte(cfg), 0o644)
	}
}

func TestNewRefusesPastTheQueueLimitUnlessForced(t *testing.T) {
	homeConfig(t, `{"planningRoot": "x", "queueLimit": 2}`)
	root := t.TempDir()
	putTask(t, root, "w1", map[string]any{"status": "waiting"})
	putTask(t, root, "r1", map[string]any{"status": "review"})
	putTask(t, root, "done", map[string]any{"status": "done"})
	putTask(t, root, "busy", nil)
	pp(t, root, "new", "p", "third")
	pp(t, root, "set", "third", "status=waiting")
	_, err := runErr(root, "new", "p", "fourth")
	if err == nil || err.Error() != `3 tasks wait on the owner (status waiting or review), more than queueLimit 2; settle some first; override with force="reason"` {
		t.Fatalf("err: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "p", "fourth")); err == nil {
		t.Fatal("a refused new creates no folder")
	}
	pp(t, root, "new", "p", "fourth", "force=production incident")
	got, err := find(root, "fourth")
	if err != nil || got.s("force") != "" || len(taskEvents(got)) != 1 || taskEvents(got)[0].class != "override" || taskEvents(got)[0].note != "production incident" {
		t.Fatalf("task: %v %+v", err, got.m)
	}
}

func TestNewQueueLimitDefaultsToTen(t *testing.T) {
	homeConfig(t, "")
	root := t.TempDir()
	for i := 0; i < 10; i++ {
		putTask(t, root, "w"+string(rune('a'+i)), map[string]any{"status": "waiting"})
	}
	pp(t, root, "new", "p", "eleventh")
	pp(t, root, "set", "eleventh", "status=waiting")
	if _, err := runErr(root, "new", "p", "twelfth"); err == nil || !strings.Contains(err.Error(), "more than queueLimit 10") {
		t.Fatalf("err: %v", err)
	}
}

func TestNewWorksOnARootThatDoesNotExistYet(t *testing.T) {
	homeConfig(t, "")
	root := filepath.Join(t.TempDir(), "plans")
	pp(t, root, "new", "p", "first")
}

func TestVerifyNeedsAWorktree(t *testing.T) {
	root := t.TempDir()
	putTask(t, root, "a", nil)
	if _, err := runErr(root, "verify", "a"); err == nil || !strings.Contains(err.Error(), "has no worktree") {
		t.Fatalf("err: %v", err)
	}
}
