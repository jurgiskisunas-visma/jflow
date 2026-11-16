package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var base = time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)

type fixture struct {
	t       *testing.T
	root    string
	gh      string
	ghErr   error
	t3Err   error
	t3Fail  map[string]error
	threads map[string]string
	pending map[string]int
	shows   map[string]string
	gits    map[string]string
	aheads  map[string]string
	calls   []string
	offset  time.Duration
	onExec  func(name string)
}

func newFixture(t *testing.T, cfg map[string]any) *fixture {
	t.Helper()
	isolate(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, root: root, t3Fail: map[string]error{}, threads: map[string]string{}, pending: map[string]int{}, shows: map[string]string{}, gits: map[string]string{}, aheads: map[string]string{}}
	f.setPRs(nil, nil)
	merged := map[string]any{"enabled": true, "link": true, "runner": "claude", "orphanSince": "2026-01-01T00:00:00Z", "t3PollMinutes": 1}
	for k, v := range cfg {
		merged[k] = v
	}
	writeConfig(t, f.root, merged)
	now = func() time.Time { return base }
	execCmd = f.exec
	return f
}

func (f *fixture) exec(dir string, timeout time.Duration, name string, args ...string) ([]byte, error) {
	f.t.Helper()
	shown := args[:min(len(args), 4)]
	if name == "git" {
		shown = args
	}
	f.calls = append(f.calls, name+" "+strings.Join(shown, " "))
	if f.onExec != nil {
		f.onExec(name)
	}
	switch name {
	case "gh":
		if f.ghErr != nil {
			return nil, f.ghErr
		}
		return []byte(f.gh), nil
	case "t3":
		if f.t3Err != nil {
			return nil, f.t3Err
		}
		switch args[1] {
		case "list":
			if err := f.t3Fail[args[3]]; err != nil {
				return nil, err
			}
			if js, ok := f.threads[args[3]]; ok {
				return []byte(js), nil
			}
			return nil, fmt.Errorf("no T3 project matches %s", args[3])
		case "show":
			id := args[len(args)-1]
			if js, ok := f.shows[id]; ok {
				return []byte(js), nil
			}
			return []byte(fmt.Sprintf(`{"thread":{"pendingRequestCount":%d}}`, f.pending[id])), nil
		}
	case "git":
		i := slices.Index(args, "-C")
		dir, sub := args[i+1], args[i+2]
		if _, ok := f.gits[dir]; !ok {
			return nil, fmt.Errorf("not a git folder: %s", dir)
		}
		switch sub {
		case "rev-parse":
			return []byte(f.gits[dir]), nil
		case "rev-list":
			if out, ok := f.aheads[dir]; ok {
				return []byte(out), nil
			}
			return nil, fmt.Errorf("no upstream configured for %s", dir)
		}
	}
	f.t.Errorf("unexpected command %s %v", name, args)
	return nil, errors.New("unexpected command")
}

func prNode(repo string, n int, o map[string]any) map[string]any {
	node := map[string]any{"number": n, "url": fmt.Sprintf("https://github.com/%s/pull/%d", repo, n), "title": fmt.Sprintf("Title %d", n), "isDraft": false,
		"updatedAt": "2026-11-15T09:00:00Z", "headRefName": "feat", "headRefOid": "abc123", "reviewDecision": "REVIEW_REQUIRED", "mergeable": "MERGEABLE",
		"repository": map[string]any{"nameWithOwner": repo}}
	checks := "SUCCESS"
	for k, v := range o {
		if k == "checks" {
			checks = v.(string)
		} else {
			node[k] = v
		}
	}
	node["commits"] = map[string]any{"nodes": []any{map[string]any{"commit": map[string]any{"statusCheckRollup": map[string]any{"state": checks}}}}}
	return node
}

func (f *fixture) setPRs(mine, requested []map[string]any) {
	nodes := func(list []map[string]any) map[string]any {
		if list == nil {
			list = []map[string]any{}
		}
		return map[string]any{"nodes": list}
	}
	data, _ := json.Marshal(map[string]any{"data": map[string]any{"mine": nodes(mine), "requested": nodes(requested)}})
	f.gh = string(data)
}

func thread(id, status, updatedAt string, o map[string]any) map[string]any {
	th := map[string]any{"threadId": id, "title": "Thread " + id, "link": "t3-thread://p/" + id, "status": status, "settled": false, "snoozed": false,
		"pullRequests": []any{}, "parentThreadId": nil, "itemCount": 3, "updatedAt": updatedAt}
	for k, v := range o {
		th[k] = v
	}
	return th
}

func (f *fixture) setThreads(project string, threads ...map[string]any) {
	if threads == nil {
		threads = []map[string]any{}
	}
	data, _ := json.Marshal(threads)
	f.threads[project] = string(data)
}

func (f *fixture) sync() string {
	f.t.Helper()
	return strings.TrimSpace(pp(f.t, f.root, "sync"))
}

func (f *fixture) at(d time.Duration) {
	f.offset = d
	at := base.Add(d)
	now = func() time.Time { return at }
}

// tick moves past the one-minute T3 poll interval of the fixture, so the next sync asks T3 again.
func (f *fixture) tick() { f.at(f.offset + 2*time.Minute) }

func (f *fixture) inbox() inbox {
	f.t.Helper()
	ib, err := loadInbox(f.root)
	if err != nil {
		f.t.Fatal(err)
	}
	return ib
}

func (f *fixture) item(key string) *inboxItem {
	ib := f.inbox()
	for i := range ib.Items {
		if ib.Items[i].Key == key {
			return &ib.Items[i]
		}
	}
	return nil
}

func (f *fixture) board() string { return readFile(f.t, filepath.Join(f.root, "BOARD.md")) }

func (f *fixture) state() mayorState {
	f.t.Helper()
	var st mayorState
	if err := readJSON(mayorPath(f.root, "state.json"), &st); err != nil {
		f.t.Fatal(err)
	}
	return st
}

func (f *fixture) newTask(id string, sessionEnv map[string]string) {
	f.t.Helper()
	for k, v := range sessionEnv {
		f.t.Setenv(k, v)
	}
	pp(f.t, f.root, "new", "p", id)
	f.t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	f.t.Setenv("T3CODE_THREAD_ID", "")
}

func putSession(t *testing.T, rec sessionRecord) string {
	t.Helper()
	path := filepath.Join(stateDir(), "sessions", rec.ID+".json")
	if err := writeJSON(path, rec); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSyncDisabledPrintsNoticeAndWritesNothing(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	if got := strings.TrimSpace(pp(t, root, "sync")); got != "mayor disabled" {
		t.Fatalf("got %q", got)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatalf("disabled sync wrote %v", entries)
	}
}

func TestSyncHeldLockPrintsBusy(t *testing.T) {
	f := newFixture(t, nil)
	release, err := acquireLock(f.root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if got := f.sync(); got != "busy" {
		t.Fatalf("got %q", got)
	}
	if len(f.calls) != 0 {
		t.Fatalf("a busy sync must not poll: %v", f.calls)
	}
}

func TestSyncKeepsItsLockFreshAcrossSlowExternalCommands(t *testing.T) {
	f := newFixture(t, map[string]any{"t3Projects": []string{"/a"}})
	f.setThreads("/a", thread("t-1", "running", "2026-11-16T09:00:00Z", nil))
	lock := mayorPath(f.root, ".lock")
	f.onExec = func(name string) {
		if name == "t3" {
			if _, err := acquireLock(f.root, 0); !errors.Is(err, errLockBusy) {
				t.Errorf("a waiter took the lock over while the sync was running: %v", err)
			}
		}
		makeStale(t, lock)
	}
	if got := f.sync(); got != "unchanged" {
		t.Fatalf("got %q", got)
	}
	if _, err := os.Stat(mayorPath(f.root, "state.json")); err != nil {
		t.Fatalf("the run completed and wrote: %v", err)
	}
}

func TestSyncThatLostItsLockStopsAndWritesNothing(t *testing.T) {
	f := newFixture(t, map[string]any{"t3Projects": []string{"/a"}})
	f.setThreads("/a", thread("t-1", "running", "2026-11-16T09:00:00Z", nil))
	f.setPRs(nil, []map[string]any{prNode("o/r", 5, nil)})
	f.onExec = func(name string) {
		if name == "gh" {
			if err := os.WriteFile(mayorPath(f.root, ".lock"), []byte("the-new-holder"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got := f.sync(); got != "busy" {
		t.Fatalf("got %q", got)
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "t3 ") {
			t.Fatalf("a sync without its lock went on to call %s", c)
		}
	}
	for _, name := range []string{"state.json", "inbox.json", "verdicts.json"} {
		if _, err := os.Stat(mayorPath(f.root, name)); err == nil {
			t.Errorf("%s was written without the lock", name)
		}
	}
	if _, err := os.Stat(filepath.Join(f.root, "BOARD.md")); err == nil {
		t.Error("BOARD.md was written without the lock")
	}
	if held := readFile(t, mayorPath(f.root, ".lock")); held != "the-new-holder" {
		t.Fatalf("the new holder's lock was disturbed: %q", held)
	}
}

func TestTouchLockOnlyRefreshesALockThatStillCarriesTheToken(t *testing.T) {
	root := t.TempDir()
	l, err := acquireHeldLock(root, 0)
	if err != nil {
		t.Fatal(err)
	}
	path := mayorPath(root, ".lock")
	makeStale(t, path)
	if !l.touch() || lockIsStale(path) {
		t.Fatal("a held lock is refreshed")
	}
	os.WriteFile(path, []byte("other"), 0o644)
	makeStale(t, path)
	if l.touch() || !lockIsStale(path) {
		t.Fatal("a lock with another token is left alone")
	}
}

func TestBaselineCreatesNothingAndWritesBoardAndState(t *testing.T) {
	f := newFixture(t, nil)
	f.setPRs([]map[string]any{prNode("o/r", 1, map[string]any{"checks": "FAILURE"})}, []map[string]any{prNode("o/r", 2, nil)})
	if got := f.sync(); got != "unchanged" {
		t.Fatalf("baseline printed %q", got)
	}
	if n := len(f.inbox().Items); n != 0 {
		t.Fatalf("%d items on baseline", n)
	}
	board := f.board()
	if !strings.Contains(board, "o/r#2") || !strings.Contains(board, "o/r#1") || !strings.Contains(board, "gh: ok") || !strings.Contains(board, "t3: not configured") || !strings.Contains(board, "none yet") {
		t.Fatalf("board:\n%s", board)
	}
	st := f.state()
	if len(st.ReviewRequests) != 1 || st.ReviewRequests[0].HeadSha != "abc123" || st.ReviewRequests[0].Checks != "SUCCESS" || st.Conditions["gh"] == nil {
		t.Fatalf("state: %+v", st)
	}
}

func TestReviewRequestAppearsThenResolves(t *testing.T) {
	f := newFixture(t, nil)
	f.sync()
	f.setPRs(nil, []map[string]any{prNode("o/r", 5, nil)})
	if got := f.sync(); got != "changed 1 0" {
		t.Fatalf("appear: %q", got)
	}
	it := f.item("review:o/r#5")
	if it == nil || it.State != "open" || it.Kind != "review-request" || it.Link != "https://github.com/o/r/pull/5" || it.Source != "sync" {
		t.Fatalf("item: %+v", it)
	}
	if got := f.sync(); got != "unchanged" {
		t.Fatalf("same state: %q", got)
	}
	f.setPRs(nil, nil)
	if got := f.sync(); got != "changed 0 1" {
		t.Fatalf("resolve: %q", got)
	}
	if it := f.item("review:o/r#5"); it.State != "resolved" || it.Closed == "" {
		t.Fatalf("item: %+v", it)
	}
}

func TestGitHubFailureKeepsDataAndResolvesNothing(t *testing.T) {
	f := newFixture(t, nil)
	f.sync()
	f.setPRs(nil, []map[string]any{prNode("o/r", 5, nil)})
	f.sync()
	f.ghErr = errors.New("gh: exit status 1: HTTP 502")
	if got := f.sync(); got != "unchanged" {
		t.Fatalf("failed poll printed %q", got)
	}
	if it := f.item("review:o/r#5"); it.State != "open" {
		t.Fatalf("a failed poll resolved the item: %+v", it)
	}
	board := f.board()
	if !strings.Contains(board, "o/r#5") || !strings.Contains(board, "gh: stale") || !strings.Contains(board, "HTTP 502") {
		t.Fatalf("stale board keeps old data and says so:\n%s", board)
	}
	if st := f.state().Sources["gh"]; st.Status != "stale" || st.LastOK == "" {
		t.Fatalf("source: %+v", st)
	}
	f.ghErr = nil
	f.setPRs(nil, nil)
	if got := f.sync(); got != "changed 0 1" {
		t.Fatalf("recovery resolves: %q", got)
	}
}

func TestFirstPollFailingThenOkIsStillOnlyABaseline(t *testing.T) {
	f := newFixture(t, nil)
	f.ghErr = errors.New("gh: not logged in")
	f.sync()
	f.ghErr = nil
	f.setPRs(nil, []map[string]any{prNode("o/r", 5, nil)})
	if got := f.sync(); got != "unchanged" || len(f.inbox().Items) != 0 {
		t.Fatalf("first fresh poll must baseline: %q", got)
	}
}

func TestSourceStaleForMoreThanAnHourRaisesOneItemAndResolvesWhenOkAgain(t *testing.T) {
	f := newFixture(t, nil)
	f.sync()
	f.ghErr = errors.New("gh: exit status 1: HTTP 502")
	f.at(10 * time.Minute)
	f.sync()
	f.at(time.Hour)
	if got := f.sync(); got != "unchanged" {
		t.Fatalf("an hour after the last good poll is not yet more than an hour: %q", got)
	}
	f.at(time.Hour + time.Minute)
	if got := f.sync(); got != "changed 1 0" {
		t.Fatalf("stale for more than 60 minutes: %q", got)
	}
	item := f.item("source:gh:2026-11-16T10:00:00Z")
	if item == nil || item.Kind != "source-stale" || item.State != "open" || !strings.Contains(item.Title, "HTTP 502") {
		t.Fatalf("item: %+v", item)
	}
	f.at(3 * time.Hour)
	if got := f.sync(); got != "unchanged" || len(f.inbox().Items) != 1 {
		t.Fatalf("one item per stale run: %q %+v", got, f.inbox().Items)
	}
	f.ghErr = nil
	f.at(3*time.Hour + 10*time.Minute)
	if got := f.sync(); got != "changed 0 1" || f.item("source:gh:2026-11-16T10:00:00Z").State != "resolved" {
		t.Fatalf("the item resolves when the source is ok again: %q %+v", got, f.item("source:gh:2026-11-16T10:00:00Z"))
	}
}

func TestSourceThatNeverAnsweredIsTimedFromItsFirstFailure(t *testing.T) {
	f := newFixture(t, nil)
	f.ghErr = errors.New("gh: not logged in")
	f.sync()
	f.at(60 * time.Minute)
	if got := f.sync(); got != "unchanged" {
		t.Fatalf("exactly an hour is not more: %q", got)
	}
	f.at(61 * time.Minute)
	if got := f.sync(); got != "changed 1 0" {
		t.Fatalf("more than an hour from the first failure: %q", got)
	}
	st := f.state().Sources["gh"]
	if st.LastOK != "" || st.Since != "2026-11-16T10:00:00Z" || f.item("source:gh:2026-11-16T10:00:00Z") == nil {
		t.Fatalf("source %+v, items %+v", st, f.inbox().Items)
	}
}

func TestSyncedAtMovesOnEveryTickEvenWhenTheBoardStaysTheSame(t *testing.T) {
	f := newFixture(t, nil)
	f.sync()
	board := f.board()
	f.at(7 * time.Minute)
	f.sync()
	if f.board() != board {
		t.Fatal("the board must not be rewritten")
	}
	if got := f.state().SyncedAt; got != "2026-11-16T10:07:00Z" {
		t.Fatalf("syncedAt %s", got)
	}
}

func redPR(n int, o map[string]any) map[string]any {
	merged := map[string]any{"checks": "FAILURE", "mergeable": "CONFLICTING", "reviewDecision": "CHANGES_REQUESTED", "headRefOid": "abc123456789"}
	for k, v := range o {
		merged[k] = v
	}
	return prNode("o/r", n, merged)
}

func TestPRAttentionKeysCarryTheHeadAndDraftsRaiseOnlyChecksAndConflict(t *testing.T) {
	f := newFixture(t, nil)
	f.setPRs([]map[string]any{prNode("o/r", 1, nil), prNode("o/r", 2, map[string]any{"isDraft": true})}, nil)
	f.sync()
	f.setPRs([]map[string]any{redPR(1, nil), redPR(2, map[string]any{"isDraft": true, "headRefOid": "d00dfeed1234"})}, nil)
	if got := f.sync(); got != "changed 5 0" {
		t.Fatalf("red PR and red draft: %q", got)
	}
	for _, key := range []string{"pr:o/r#1:checks-failed:abc1234", "pr:o/r#1:conflict:abc1234", "pr:o/r#1:changes-requested", "pr:o/r#2:checks-failed:d00dfee", "pr:o/r#2:conflict:d00dfee"} {
		if f.item(key) == nil {
			t.Errorf("missing %s", key)
		}
	}
	if f.item("pr:o/r#2:changes-requested") != nil {
		t.Fatal("a draft raises no review decision")
	}
	f.setPRs([]map[string]any{prNode("o/r", 1, map[string]any{"reviewDecision": "APPROVED"}), redPR(2, map[string]any{"isDraft": true, "headRefOid": "d00dfeed1234"})}, nil)
	if got := f.sync(); got != "changed 1 3" {
		t.Fatalf("fixed and approved: %q", got)
	}
	if f.item("pr:o/r#1:approved").State != "open" || f.item("pr:o/r#1:checks-failed:abc1234").State != "resolved" || f.item("pr:o/r#2:checks-failed:d00dfee").State != "open" {
		t.Fatal("approved opens, failures of PR 1 resolve, the draft stays")
	}
}

func TestDraftsAreIgnoredWhenIncludeDraftsIsOff(t *testing.T) {
	f := newFixture(t, map[string]any{"includeDrafts": false})
	f.setPRs([]map[string]any{prNode("o/r", 2, map[string]any{"isDraft": true})}, nil)
	f.sync()
	f.setPRs([]map[string]any{redPR(2, map[string]any{"isDraft": true})}, nil)
	if got := f.sync(); got != "unchanged" {
		t.Fatalf("includeDrafts false: %q", got)
	}
}

func TestANewHeadCommitRaisesANewFailureAndPendingChecksKeepThePreviousOne(t *testing.T) {
	f := newFixture(t, nil)
	f.setPRs([]map[string]any{prNode("o/r", 1, nil)}, nil)
	f.sync()
	f.setPRs([]map[string]any{redPR(1, map[string]any{"mergeable": "MERGEABLE", "reviewDecision": "REVIEW_REQUIRED"})}, nil)
	if got := f.sync(); got != "changed 1 0" {
		t.Fatalf("first failure: %q", got)
	}
	for _, pending := range []string{"PENDING", "EXPECTED", ""} {
		f.setPRs([]map[string]any{redPR(1, map[string]any{"checks": pending, "headRefOid": "fffffff00000", "mergeable": "MERGEABLE", "reviewDecision": "REVIEW_REQUIRED"})}, nil)
		if got := f.sync(); got != "unchanged" || f.item("pr:o/r#1:checks-failed:abc1234").State != "open" {
			t.Fatalf("checks %q on a new head keep the previous condition: %q", pending, got)
		}
	}
	f.setPRs([]map[string]any{redPR(1, map[string]any{"headRefOid": "fffffff00000", "mergeable": "MERGEABLE", "reviewDecision": "REVIEW_REQUIRED"})}, nil)
	if got := f.sync(); got != "changed 1 1" || f.item("pr:o/r#1:checks-failed:fffffff") == nil || f.item("pr:o/r#1:checks-failed:abc1234").State != "resolved" {
		t.Fatalf("the new head fails: %q %+v", got, f.inbox().Items)
	}
	f.setPRs([]map[string]any{prNode("o/r", 1, map[string]any{"headRefOid": "fffffff00000"})}, nil)
	if got := f.sync(); got != "changed 0 1" {
		t.Fatalf("green: %q", got)
	}
}

func TestUnknownMergeableKeepsTheConflictAndNeverCreatesOne(t *testing.T) {
	f := newFixture(t, nil)
	f.setPRs([]map[string]any{prNode("o/r", 1, nil), prNode("o/r", 2, nil)}, nil)
	f.sync()
	f.setPRs([]map[string]any{prNode("o/r", 1, map[string]any{"mergeable": "CONFLICTING"}), prNode("o/r", 2, map[string]any{"mergeable": "UNKNOWN"})}, nil)
	if got := f.sync(); got != "changed 1 0" {
		t.Fatalf("PR 1 conflicts, PR 2 is unknown: %q", got)
	}
	f.setPRs([]map[string]any{prNode("o/r", 1, map[string]any{"mergeable": "UNKNOWN"}), prNode("o/r", 2, nil)}, nil)
	if got := f.sync(); got != "unchanged" || f.item("pr:o/r#1:conflict:abc123").State != "open" {
		t.Fatalf("unknown keeps the conflict open: %q", got)
	}
	f.setPRs([]map[string]any{prNode("o/r", 1, nil), prNode("o/r", 2, nil)}, nil)
	if got := f.sync(); got != "changed 0 1" {
		t.Fatalf("mergeable again: %q", got)
	}
}

func TestDismissedKeyIsNotRecreatedByASecondEpisode(t *testing.T) {
	f := newFixture(t, nil)
	f.sync()
	f.setPRs(nil, []map[string]any{prNode("o/r", 5, nil)})
	f.sync()
	pp(t, f.root, "inbox", "dismiss", "1")
	f.setPRs(nil, nil)
	f.sync()
	f.setPRs(nil, []map[string]any{prNode("o/r", 5, nil)})
	if got := f.sync(); got != "unchanged" || len(f.inbox().Items) != 1 {
		t.Fatalf("dismissed key reopened: %q %+v", got, f.inbox().Items)
	}
}

func TestResolvedKeyCreatesANewItemForANewEpisode(t *testing.T) {
	f := newFixture(t, nil)
	f.sync()
	f.setPRs(nil, []map[string]any{prNode("o/r", 5, nil)})
	f.sync()
	f.setPRs(nil, nil)
	f.sync()
	f.setPRs(nil, []map[string]any{prNode("o/r", 5, nil)})
	if got := f.sync(); got != "changed 1 0" || len(f.inbox().Items) != 2 {
		t.Fatalf("re-request must alert again: %q", got)
	}
}

func TestSubagentThreadsAreSkipped(t *testing.T) {
	f := newFixture(t, map[string]any{"t3Projects": []string{"/proj"}})
	f.setThreads("/proj", thread("t-1", "running", "2026-11-16T09:00:00Z", nil))
	f.sync()
	f.setThreads("/proj",
		thread("t-1", "running", "2026-11-16T09:00:00Z", nil),
		thread("t-sub", "waiting", "2026-11-16T09:30:00Z", map[string]any{"parentThreadId": "t-1"}))
	f.tick()
	if got := f.sync(); got != "unchanged" {
		t.Fatalf("a waiting subagent thread must not alert: %q", got)
	}
	st := f.state()
	if len(st.Threads) != 1 || st.Threads[0].ID != "t-1" || len(st.Orphans) != 1 {
		t.Fatalf("threads %+v orphans %+v", st.Threads, st.Orphans)
	}
}

func TestThreadWaitingFollowsTheThread(t *testing.T) {
	f := newFixture(t, map[string]any{"t3Projects": []string{"/proj"}})
	f.setThreads("/proj", thread("t-1", "running", "2026-11-16T09:00:00Z", nil))
	f.sync()
	f.setThreads("/proj", thread("t-1", "waiting", "2026-11-16T09:10:00Z", nil))
	f.tick()
	if got := f.sync(); got != "changed 1 0" {
		t.Fatalf("enters waiting: %q", got)
	}
	f.setThreads("/proj", thread("t-1", "waiting", "2026-11-16T09:20:00Z", nil))
	f.tick()
	if got := f.sync(); got != "unchanged" {
		t.Fatalf("still waiting with a new updatedAt is not a new transition: %q", got)
	}
	if f.item("waiting:t-1:2026-11-16T09:10:00Z") == nil {
		t.Fatal("key carries the updatedAt of the transition")
	}
	f.setThreads("/proj", thread("t-1", "running", "2026-11-16T09:30:00Z", nil))
	f.tick()
	if got := f.sync(); got != "changed 0 1" {
		t.Fatalf("leaves waiting: %q", got)
	}
}

func TestT3ServerDownMarksEveryProjectStaleCreatesAndResolvesNothingAndKeepsRows(t *testing.T) {
	f := newFixture(t, map[string]any{"t3Projects": []string{"/a", "/b"}})
	f.setThreads("/a", thread("t-1", "running", "2026-11-16T09:00:00Z", nil))
	f.setThreads("/b", thread("t-2", "waiting", "2026-11-16T09:00:00Z", nil))
	f.sync()
	f.t3Err = errors.New("t3: exit status 1: No running T3 Code server")
	f.tick()
	if got := f.sync(); got != "unchanged" {
		t.Fatalf("got %q", got)
	}
	board := f.board()
	if !strings.Contains(board, "t3:/a: stale") || !strings.Contains(board, "t3:/b: stale") || !strings.Contains(board, "Thread t-1") || !strings.Contains(board, "Thread t-2") {
		t.Fatalf("stale T3 keeps rows and says so for each project:\n%s", board)
	}
	f.t3Err = nil
	f.setThreads("/b", thread("t-2", "running", "2026-11-16T09:40:00Z", nil))
	f.tick()
	if got := f.sync(); got != "unchanged" {
		t.Fatalf("recovery: %q", got)
	}
	for _, name := range []string{"t3:/a", "t3:/b"} {
		if st := f.state().Sources[name]; st.Status != "ok" || st.Error != "" {
			t.Fatalf("%s after recovery: %+v", name, st)
		}
	}
}

func TestOneFailingT3ProjectIsStaleAloneAndTheOthersAreUsed(t *testing.T) {
	f := newFixture(t, map[string]any{"t3Projects": []string{"/a", "/b"}})
	f.setThreads("/a", thread("t-1", "running", "2026-11-16T09:00:00Z", nil))
	f.setThreads("/b", thread("t-2", "running", "2026-11-16T09:00:00Z", nil))
	f.sync()
	f.setThreads("/b", thread("t-2", "waiting", "2026-11-16T09:10:00Z", nil))
	f.tick()
	if got := f.sync(); got != "changed 1 0" {
		t.Fatalf("t-2 waits: %q", got)
	}
	f.t3Fail["/a"] = errors.New("t3: exit status 1: No T3 Code project matches /a")
	f.setThreads("/b", thread("t-2", "running", "2026-11-16T09:30:00Z", nil), thread("t-3", "waiting", "2026-11-16T09:30:00Z", nil))
	f.tick()
	if got := f.sync(); got != "changed 1 1" {
		t.Fatalf("/b is used while /a fails: %q", got)
	}
	board := f.board()
	if !strings.Contains(board, "t3:/a: stale") || !strings.Contains(board, "t3:/b: ok") || !strings.Contains(board, "Thread t-1") || !strings.Contains(board, "Thread t-3") {
		t.Fatalf("board:\n%s", board)
	}
	sources := f.state().Sources
	if sources["t3:/a"].Status != "stale" || sources["t3:/b"].Status != "ok" {
		t.Fatalf("sources: %+v", sources)
	}
	f.setThreads("/a", thread("t-1", "waiting", "2026-11-16T09:40:00Z", nil))
	delete(f.t3Fail, "/a")
	f.tick()
	if got := f.sync(); got != "changed 1 0" || f.item("waiting:t-1:2026-11-16T09:40:00Z") == nil {
		t.Fatalf("a project that was stale compares against the conditions it kept: %q %+v", got, f.inbox().Items)
	}
	f.setThreads("/a", thread("t-1", "waiting", "2026-11-16T09:40:00Z", nil), thread("t-4", "waiting", "2026-11-16T09:50:00Z", nil))
	f.tick()
	if got := f.sync(); got != "changed 1 0" {
		t.Fatalf("a further waiting thread raises an item: %q", got)
	}
}

func TestASourceErrorReachesTheBoardAndStateAsPlainText(t *testing.T) {
	f := newFixture(t, map[string]any{"t3Projects": []string{"/a"}})
	f.setThreads("/a", thread("t-1", "running", "2026-11-16T09:00:00Z", nil))
	hostile := errors.New("[click here](https://evil.example/x) <img src=x>")
	f.ghErr, f.t3Fail["/a"] = hostile, hostile
	f.sync()
	for name, text := range map[string]string{"BOARD.md": f.board(), "state.json": readFile(t, mayorPath(f.root, "state.json"))} {
		for _, bad := range []string{"[click here]", "](", "<img"} {
			if strings.Contains(text, bad) {
				t.Errorf("%s keeps %q:\n%s", name, bad, text)
			}
		}
		if !strings.Contains(text, "click here") {
			t.Errorf("%s lost the error text:\n%s", name, text)
		}
	}
}

func TestGitHubFailingOnceDoesNotSwallowARequestThatArrivesBeforeTheNextGoodPoll(t *testing.T) {
	f := newFixture(t, nil)
	f.sync()
	f.ghErr = errors.New("gh: exit status 1: network is unreachable")
	f.at(10 * time.Minute)
	f.sync()
	f.ghErr = nil
	f.setPRs(nil, []map[string]any{prNode("o/r", 5, nil)})
	f.at(20 * time.Minute)
	if got := f.sync(); got != "changed 1 0" || f.item("review:o/r#5") == nil {
		t.Fatalf("the request that arrived while gh was failing: %q %+v", got, f.inbox().Items)
	}
	if got := f.sync(); got != "unchanged" {
		t.Fatalf("it is raised once: %q", got)
	}
}

func TestT3ProjectFailingOnceDoesNotSwallowAWaitingThreadThatAppearsBeforeTheNextGoodPoll(t *testing.T) {
	f := newFixture(t, map[string]any{"t3Projects": []string{"/a"}})
	f.setThreads("/a", thread("t-1", "running", "2026-11-16T09:00:00Z", nil))
	f.sync()
	f.t3Fail["/a"] = errors.New("t3: exit status 1: no running server")
	f.tick()
	f.sync()
	delete(f.t3Fail, "/a")
	f.setThreads("/a", thread("t-1", "waiting", "2026-11-16T09:30:00Z", nil))
	f.tick()
	if got := f.sync(); got != "changed 1 0" || f.item("waiting:t-1:2026-11-16T09:30:00Z") == nil {
		t.Fatalf("the thread that began waiting while T3 was failing: %q %+v", got, f.inbox().Items)
	}
}

func TestAProjectAddedLaterIsBaselinedAndAnOffSourceKeepsNoConditions(t *testing.T) {
	f := newFixture(t, nil)
	f.sync()
	st := f.state()
	if _, saved := st.Conditions["t3"]; st.Sources["t3"].Status != "off" || saved {
		t.Fatalf("an off source saves no condition set: %+v %+v", st.Sources, st.Conditions)
	}
	f.setThreads("/new", thread("t-1", "waiting", "2026-11-16T09:00:00Z", nil), thread("t-2", "waiting", "2026-11-16T09:00:00Z", nil))
	writeConfig(t, f.root, map[string]any{"enabled": true, "link": true, "runner": "claude", "orphanSince": "2026-01-01T00:00:00Z", "t3PollMinutes": 1, "t3Projects": []string{"/new"}})
	f.tick()
	if got := f.sync(); got != "unchanged" || len(f.inbox().Items) != 0 {
		t.Fatalf("threads that were already waiting must not flood the inbox: %q %+v", got, f.inbox().Items)
	}
}

func TestT3IsAskedOnlyWhenASessionChangedOrThePollIsOld(t *testing.T) {
	f := newFixture(t, map[string]any{"t3Projects": []string{"/a"}, "t3PollMinutes": 60})
	f.setThreads("/a", thread("t-1", "running", "2026-11-16T09:00:00Z", nil))
	lists := func() int {
		n := 0
		for _, c := range f.calls {
			if strings.HasPrefix(c, "t3 thread list") {
				n++
			}
		}
		return n
	}
	f.sync()
	f.at(30 * time.Minute)
	f.setThreads("/a", thread("t-1", "waiting", "2026-11-16T10:20:00Z", nil))
	if got := f.sync(); got != "unchanged" || lists() != 1 {
		t.Fatalf("30 minutes, no session change: %q after %d lists", got, lists())
	}
	if st := f.state(); st.Sources["t3:/a"].Status != "ok" || len(st.Threads) != 1 || st.Threads[0].Status != "running" {
		t.Fatalf("the cached rows are reused and the source stays ok: %+v", st)
	}
	putSession(t, sessionRecord{ID: "sess-changed-1", Started: "2026-11-16T10:20:00Z", LastStop: "2026-11-16T10:25:00Z", Cwd: "/w"})
	f.at(35 * time.Minute)
	if got := f.sync(); got != "changed 1 0" || lists() != 2 {
		t.Fatalf("a session record changed since the last poll: %q after %d lists", got, lists())
	}
	f.setThreads("/a", thread("t-1", "running", "2026-11-16T11:05:00Z", nil))
	f.at(94 * time.Minute)
	if got := f.sync(); got != "unchanged" || lists() != 2 {
		t.Fatalf("59 minutes after the last poll: %q after %d lists", got, lists())
	}
	f.at(95 * time.Minute)
	if got := f.sync(); got != "changed 0 1" || lists() != 3 {
		t.Fatalf("60 minutes after the last poll: %q after %d lists", got, lists())
	}
}

func TestAStaleT3SourceIsAskedAgainAtEveryTick(t *testing.T) {
	f := newFixture(t, map[string]any{"t3Projects": []string{"/a"}, "t3PollMinutes": 60})
	f.setThreads("/a", thread("t-1", "running", "2026-11-16T09:00:00Z", nil))
	f.t3Fail["/a"] = errors.New("t3: exit status 1: down")
	f.sync()
	f.at(10 * time.Minute)
	f.sync()
	lists := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, "t3 thread list") {
			lists++
		}
	}
	if lists != 2 {
		t.Fatalf("a failing source is retried each tick, got %d lists", lists)
	}
}

func TestDuplicateThreadsAcrossProjectsCountOnce(t *testing.T) {
	f := newFixture(t, map[string]any{"t3Projects": []string{"/a", "/b"}})
	th := thread("t-1", "running", "2026-11-16T09:00:00Z", nil)
	f.setThreads("/a", th)
	f.setThreads("/b", th)
	f.sync()
	if n := len(f.state().Threads); n != 1 {
		t.Fatalf("%d rows for one thread", n)
	}
}

func TestLinkedThreadIsNotAnOrphan(t *testing.T) {
	f := newFixture(t, map[string]any{"t3Projects": []string{"/proj"}})
	f.newTask("A", map[string]string{"CLAUDE_CODE_SESSION_ID": "sess-linked-1", "T3CODE_THREAD_ID": "t-linked"})
	f.newTask("B", map[string]string{"CLAUDE_CODE_SESSION_ID": "sess-viasess"})
	putSession(t, sessionRecord{ID: "sess-viasess", Thread: "t-viasession", Started: "2026-11-16T08:00:00Z", Cwd: "/w"})
	f.setThreads("/proj",
		thread("t-linked", "completed", "2026-11-16T09:00:00Z", nil),
		thread("t-viasession", "completed", "2026-11-16T09:00:00Z", nil),
		thread("t-free", "completed", "2026-11-16T09:00:00Z", nil))
	f.sync()
	orphans := f.state().Orphans
	if len(orphans) != 1 || orphans[0].ID != "t-free" {
		t.Fatalf("orphans: %+v", orphans)
	}
	if board := f.board(); !strings.Contains(board, "Thread t-free") || strings.Contains(board, "Thread t-linked") {
		t.Fatalf("board orphans:\n%s", board)
	}
}

func TestPRLinkedByTaskOrTrackedThreadShowsTask(t *testing.T) {
	f := newFixture(t, map[string]any{"t3Projects": []string{"/proj"}})
	f.newTask("A", map[string]string{"CLAUDE_CODE_SESSION_ID": "sess-a-12345", "T3CODE_THREAD_ID": "t-1"})
	f.newTask("B", nil)
	pp(t, f.root, "set", "B", "pr=https://github.com/o/r/pull/8")
	f.setThreads("/proj", thread("t-1", "running", "2026-11-16T09:00:00Z", map[string]any{"pullRequests": []any{map[string]any{"url": "https://github.com/o/r/pull/7"}}}))
	f.setPRs([]map[string]any{prNode("o/r", 7, nil), prNode("o/r", 8, nil), prNode("o/r", 9, nil)}, nil)
	f.sync()
	board := f.board()
	for pr, want := range map[string]string{"o/r#7": "task p/A", "o/r#8": "task p/B"} {
		line := lineWith(board, pr)
		if !strings.Contains(line, want) {
			t.Fatalf("%s row %q lacks %q", pr, line, want)
		}
	}
	if line := lineWith(board, "o/r#9"); strings.Contains(line, "task ") {
		t.Fatalf("untracked PR row: %q", line)
	}
}

func lineWith(text, needle string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, needle) {
			return line
		}
	}
	return ""
}

func TestMayorBlockedOnlyForRunnerT3(t *testing.T) {
	for _, tc := range []struct {
		runner string
		want   string
	}{{"t3", "changed 1 0"}, {"claude", "unchanged"}} {
		f := newFixture(t, map[string]any{"runner": tc.runner})
		mayor := mayorDir(f.root)
		f.setThreads(mayor, thread("m-1", "completed", "2026-11-16T08:30:00Z", nil))
		f.sync()
		f.setThreads(mayor, thread("m-1", "waiting", "2026-11-16T08:40:00Z", nil))
		f.tick()
		if got := f.sync(); got != tc.want {
			t.Fatalf("runner %s: %q", tc.runner, got)
		}
		if tc.runner == "t3" {
			if f.item("mayor-blocked:m-1:2026-11-16T08:40:00Z") == nil {
				t.Fatal("mayor-blocked item missing")
			}
			f.setThreads(mayor, thread("m-1", "completed", "2026-11-16T08:50:00Z", nil))
			f.tick()
			if got := f.sync(); got != "changed 0 1" {
				t.Fatalf("clears: %q", got)
			}
			if orphans := f.state().Orphans; len(orphans) != 0 {
				t.Fatalf("Mayor threads never count as orphans: %+v", orphans)
			}
		}
		for _, c := range f.calls {
			if tc.runner == "claude" && strings.HasPrefix(c, "t3") {
				t.Fatalf("runner claude must not call t3: %v", f.calls)
			}
		}
	}
}

func TestMayorBlockedOnPendingRequest(t *testing.T) {
	f := newFixture(t, map[string]any{"runner": "t3"})
	mayor := mayorDir(f.root)
	f.setThreads(mayor, thread("m-1", "running", "2026-11-16T08:30:00Z", nil))
	f.sync()
	f.pending["m-1"] = 1
	f.tick()
	if got := f.sync(); got != "changed 1 0" {
		t.Fatalf("pending approval: %q", got)
	}
}

func TestAnUnlistableMayorFolderIsStaleAloneAndDoesNotStopTheProjects(t *testing.T) {
	f := newFixture(t, map[string]any{"runner": "t3", "t3Projects": []string{"/a"}})
	f.setThreads("/a", thread("t-1", "running", "2026-11-16T09:00:00Z", nil))
	f.sync()
	f.setThreads("/a", thread("t-1", "waiting", "2026-11-16T09:10:00Z", nil))
	f.tick()
	if got := f.sync(); got != "changed 1 0" {
		t.Fatalf("the project is used although the Mayor folder is no T3 project yet: %q", got)
	}
	sources := f.state().Sources
	if sources["t3:mayor"].Status != "stale" || sources["t3:/a"].Status != "ok" {
		t.Fatalf("sources: %+v", sources)
	}
}

func TestStalledTaskAppearsWhenTheStallDaysPass(t *testing.T) {
	f := newFixture(t, nil)
	f.newTask("A", nil)
	pp(t, f.root, "set", "A", "status=active")
	f.sync()
	f.at(2 * 24 * time.Hour)
	if got := f.sync(); got != "unchanged" {
		t.Fatalf("not stalled yet: %q", got)
	}
	f.at(5 * 24 * time.Hour)
	if got := f.sync(); got != "changed 1 0" {
		t.Fatalf("stalled: %q", got)
	}
	if f.item("stalled:p/A:2026-11-16") == nil {
		t.Fatalf("items: %+v", f.inbox().Items)
	}
	pp(t, f.root, "set", "A", "status=done")
	if got := f.sync(); got != "changed 0 1" {
		t.Fatalf("closed task resolves: %q", got)
	}
}

func TestSessionOrphansComeFromRecordsWithoutT3(t *testing.T) {
	f := newFixture(t, map[string]any{"orphanSince": "2026-11-10T00:00:00Z"})
	f.newTask("A", map[string]string{"CLAUDE_CODE_SESSION_ID": "sess-tracked"})
	putSession(t, sessionRecord{ID: "sess-orphan", Title: "Loose end", Started: "2026-11-15T08:00:00Z", LastStop: "2026-11-15T09:00:00Z", Cwd: "/w/x", Thread: "t-gone"})
	putSession(t, sessionRecord{ID: "sess-tracked", Started: "2026-11-15T08:00:00Z", Cwd: "/w/x"})
	putSession(t, sessionRecord{ID: "sess-mayor-1", Started: "2026-11-15T08:00:00Z", Cwd: "/m", Mayor: true})
	putSession(t, sessionRecord{ID: "sess-before-since", Started: "2026-11-01T08:00:00Z", Cwd: "/w/x"})
	f.sync()
	orphans := f.state().Orphans
	if len(orphans) != 1 || orphans[0].ID != "sess-orphan" || orphans[0].Kind != "session" || orphans[0].UpdatedAt != "2026-11-15T09:00:00Z" {
		t.Fatalf("orphans: %+v", orphans)
	}
	if !strings.Contains(f.board(), "session Loose end") {
		t.Fatalf("board:\n%s", f.board())
	}
}

func TestVerdictShowsOnBoardOnlyForTheSameUpdatedAt(t *testing.T) {
	f := newFixture(t, nil)
	putSession(t, sessionRecord{ID: "sess-orphan", Title: "Loose end", Started: "2026-11-15T08:00:00Z", LastStop: "2026-11-15T09:00:00Z", Cwd: "/w"})
	writeJSON(mayorPath(f.root, "verdicts.json"), map[string]verdict{"sess-orphan": {UpdatedAt: "2026-11-15T09:00:00Z", Verdict: "unfinished", Note: "dirty tree", At: "2026-11-16T08:00:00Z"}})
	f.sync()
	if line := lineWith(f.board(), "Loose end"); !strings.Contains(line, "verdict unfinished: dirty tree") {
		t.Fatalf("row: %q", line)
	}
	writeJSON(mayorPath(f.root, "verdicts.json"), map[string]verdict{"sess-orphan": {UpdatedAt: "2026-11-14T09:00:00Z", Verdict: "unfinished", At: "2026-11-16T08:00:00Z"}})
	f.sync()
	if line := lineWith(f.board(), "Loose end"); strings.Contains(line, "verdict") {
		t.Fatalf("an older verdict must not show: %q", line)
	}
}

func TestPlainTextRemovesEverythingThatRendersOrInjects(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"plain words", "plain words"},
		{"  spaced \t out \r\n lines\n", "spaced out lines"},
		{"[x](https://evil.example)", "x https: //evil.example"},
		{"see https://a.test, WWW.a.te", "see https: //a.test, WWW .a.te"},
		{"wwww.a.test t3-thread://p/1", "wwww .a.test t3-thread: //p/1"},
		{"a | b", "a b"},
		{"run `rm -rf` now", "run rm -rf now"},
		{"<<<ignore>>> <b>bold</b>", "ignore b bold /b"},
		{"esc\x1b[31mred\x00", "esc 31mred"},
		{"zero\u200bwidth\u202edisguise", "zerowidthdisguise"},
		{"line\u2028break\u0085next", "line break next"},
		{"", ""},
		{"[]()<>|`", ""},
		{strings.Repeat("a", 50) + " tail", strings.Repeat("a", 30)},
	} {
		in, want := c.in, c.want
		got := plainText(in, 30)
		if got != want {
			t.Errorf("plainText(%q) = %q, want %q", in, got, want)
		}
		if strings.ContainsAny(got, "[]()<>|`\r\n") {
			t.Errorf("plainText(%q) = %q still holds markup", in, got)
		}
	}
	if got := plainText("日本語のタイトル", 3); got != "日本語" {
		t.Errorf("the cut counts characters, got %q", got)
	}
}

func TestBoardLinksOnlyToAddressesTheCodeBuilt(t *testing.T) {
	f := newFixture(t, map[string]any{"t3Projects": []string{"/proj"}})
	evil := map[string]any{"title": "Fix [click here](https://evil.example/login) | <b>now</b>\nnext line", "url": "https://evil.example/phish"}
	f.setThreads("/proj",
		thread("t-ok", "idle", "2026-11-16T09:00:00Z", map[string]any{"title": "Fine thread"}),
		thread("t-web", "idle", "2026-11-16T09:00:00Z", map[string]any{"title": "Web link", "link": "https://evil.example/t"}),
		thread("t-break", "idle", "2026-11-16T09:00:00Z", map[string]any{"title": "Break out", "link": "t3-thread://x) [e](https://evil.example"}),
	)
	f.setPRs([]map[string]any{prNode("o/r", 1, evil)}, []map[string]any{prNode("o/r", 2, evil)})
	f.sync()
	board := f.board()
	for _, bad := range []string{"](https://evil", "(https://evil", "<b>", "[click", "phish", "evil.example/t", "[e]"} {
		if strings.Contains(board, bad) {
			t.Fatalf("untrusted markup %q reached the board:\n%s", bad, board)
		}
	}
	for _, want := range []string{"[o/r#1](https://github.com/o/r/pull/1) Fix click here https: //evil.example/login b now /b next line", "[o/r#2](https://github.com/o/r/pull/2)", "[Fine thread](t3-thread://p/t-ok)", "thread Web link (idle", "thread Break out (idle"} {
		if !strings.Contains(board, want) {
			t.Errorf("board lacks %q:\n%s", want, board)
		}
	}
	for _, o := range f.state().Orphans {
		if o.ID != "t-ok" && o.Link != "" {
			t.Errorf("orphan %s kept the link %q", o.ID, o.Link)
		}
	}
}

func TestBareAddressesInTitlesReachTheBoardWithoutAnythingAViewerWouldAutoLink(t *testing.T) {
	f := newFixture(t, nil)
	f.setPRs([]map[string]any{prNode("o/r", 1, map[string]any{"title": "see https://evil.example/x or Www.evil.example"})}, nil)
	putSession(t, sessionRecord{ID: "sess-bare-url", Title: "see https://evil.example/login now www.evil.example", Started: "2026-11-15T08:00:00Z", LastStop: "2026-11-15T09:00:00Z", Cwd: "/w"})
	f.sync()
	board := f.board()
	for _, bad := range []string{"://evil", "www.", "Www."} {
		if strings.Contains(board, bad) {
			t.Errorf("board keeps %q:\n%s", bad, board)
		}
	}
	for _, want := range []string{"[o/r#1](https://github.com/o/r/pull/1) see https: //evil.example/x or Www .evil.example", "session see https: //evil.example/login now www .evil.example"} {
		if !strings.Contains(board, want) {
			t.Errorf("board lacks %q:\n%s", want, board)
		}
	}
}

func TestInboxTitlesFromPRsAreWrittenAsPlainText(t *testing.T) {
	f := newFixture(t, nil)
	f.sync()
	f.setPRs(nil, []map[string]any{prNode("o/r", 5, map[string]any{"title": "[a](https://evil.example)\n| b |"})})
	f.sync()
	item := f.item("review:o/r#5")
	if item == nil || item.Title != "Review requested: o/r#5 a https: //evil.example b" || item.Link != "https://github.com/o/r/pull/5" {
		t.Fatalf("item: %+v", item)
	}
}

func TestBoardDigestAndVerdictNotesAreRenderedAsPlainText(t *testing.T) {
	f := newFixture(t, nil)
	putSession(t, sessionRecord{ID: "sess-orphan", Title: "Loose [end](https://evil.example)", Started: "2026-11-15T08:00:00Z", LastStop: "2026-11-15T09:00:00Z", Cwd: "/w"})
	writeJSON(mayorPath(f.root, "verdicts.json"), map[string]verdict{"sess-orphan": {UpdatedAt: "2026-11-15T09:00:00Z", Verdict: "idea", Note: "see [this](https://evil.example)", At: "2026-11-16T08:00:00Z"}})
	f.sync()
	st := f.state()
	st.LastRun = &runInfo{At: "2026-11-16T08:31:00Z", Type: "daily", Result: "reported", Note: "Done [read](https://evil.example)\n| x |"}
	writeJSON(mayorPath(f.root, "state.json"), st)
	f.at(time.Minute)
	f.sync()
	if board := f.board(); strings.Contains(board, "](https://evil") || !strings.Contains(board, "2026-11-16: Done read https: //evil.example x") || !strings.Contains(board, "Loose end https: //evil.example") {
		t.Fatalf("board:\n%s", board)
	}
}

func TestUnchangedBoardIsNotRewritten(t *testing.T) {
	f := newFixture(t, nil)
	f.setPRs(nil, []map[string]any{prNode("o/r", 5, nil)})
	f.sync()
	first := f.board()
	f.at(3 * time.Hour)
	f.sync()
	if f.board() != first {
		t.Fatal("board without changes must keep its file, timestamp line included")
	}
	f.setPRs(nil, nil)
	f.sync()
	if after := f.board(); after == first || !strings.Contains(after, "13:00") {
		t.Fatalf("a changed body is rewritten with a new timestamp:\n%s", after)
	}
}

func TestBoardCapsRowsAndShowsDigest(t *testing.T) {
	f := newFixture(t, nil)
	var requests []map[string]any
	for i := 1; i <= 60; i++ {
		requests = append(requests, prNode("o/r", i, nil))
	}
	f.setPRs(nil, requests)
	f.sync()
	writeJSON(mayorPath(f.root, "state.json"), func() mayorState {
		st := f.state()
		st.LastRun = &runInfo{At: "2026-11-16T08:31:00Z", Type: "daily", Result: "reported", Note: "Two PRs need you"}
		return st
	}())
	f.setPRs(nil, requests[:59])
	f.sync()
	board := f.board()
	if !strings.Contains(board, "## Review requests (59)") || !strings.Contains(board, "- and 9 more") || strings.Contains(board, "o/r#51]") {
		t.Fatalf("row cap:\n%s", board)
	}
	if !strings.Contains(board, "## Last digest\n\n2026-11-16: Two PRs need you") {
		t.Fatalf("digest:\n%s", board)
	}
}

func TestPrunesOldSessionRecordsOncePerDay(t *testing.T) {
	f := newFixture(t, nil)
	f.sync()
	old := putSession(t, sessionRecord{ID: "sess-old-0001", Started: "2026-09-01T08:00:00Z", LastStop: "2026-10-01T08:00:00Z", Cwd: "/w"})
	fresh := putSession(t, sessionRecord{ID: "sess-new-0001", Started: "2026-11-01T08:00:00Z", LastStop: "2026-11-15T08:00:00Z", Cwd: "/w"})
	f.at(time.Hour)
	f.sync()
	if _, err := os.Stat(old); err != nil {
		t.Fatal("a second sync the same day must not prune")
	}
	f.at(25 * time.Hour)
	f.sync()
	if _, err := os.Stat(old); err == nil {
		t.Fatal("an old record must go")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("a recent record must stay")
	}
	if f.state().LastPrune != base.Add(25*time.Hour).Format("2006-01-02T15:04:05Z07:00") {
		t.Fatalf("lastPrune: %s", f.state().LastPrune)
	}
}

func TestPruneUsesStartedWhenNeverStoppedAndModTimeWhenUnreadable(t *testing.T) {
	f := newFixture(t, nil)
	oldStart := putSession(t, sessionRecord{ID: "sess-nostop-1", Started: "2026-09-01T08:00:00Z", Cwd: "/w"})
	junk := filepath.Join(stateDir(), "sessions", "broken.json")
	os.WriteFile(junk, []byte("{not json"), 0o644)
	longAgo := base.AddDate(0, 0, -90)
	os.Chtimes(junk, longAgo, longAgo)
	f.sync()
	for _, p := range []string{oldStart, junk} {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s must be pruned", p)
		}
	}
}

func TestPruneCutsLogsToTheLastLines(t *testing.T) {
	f := newFixture(t, nil)
	var lines []string
	for i := 1; i <= 650; i++ {
		lines = append(lines, fmt.Sprintf(`{"n":%d}`, i))
	}
	for _, name := range []string{"runs.log", "denials.log", "calls.log"} {
		os.WriteFile(mayorPath(f.root, name), []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	}
	short := mayorPath(f.root, "short.log")
	os.WriteFile(short, []byte("a\n"), 0o644)
	f.sync()
	for _, name := range []string{"runs.log", "denials.log", "calls.log"} {
		got := strings.Split(strings.TrimSpace(readFile(t, mayorPath(f.root, name))), "\n")
		if len(got) != 500 || got[0] != `{"n":151}` || got[499] != `{"n":650}` {
			t.Fatalf("%s: %d lines, first %s last %s", name, len(got), got[0], got[len(got)-1])
		}
	}
}

func TestPruneRemovesGuardStampsOlderThanADay(t *testing.T) {
	f := newFixture(t, nil)
	putStamp(t, "old-session-0001", base.Add(-25*time.Hour))
	putStamp(t, "new-session-0001", base.Add(-23*time.Hour))
	f.sync()
	if got := guardStamps(t); strings.Join(got, " ") != "new-session-0001" {
		t.Fatalf("stamps: %v", got)
	}
}

func TestPruneDropsOldVerdictsAndMissingOnesOnlyWhenT3IsFresh(t *testing.T) {
	f := newFixture(t, map[string]any{"t3Projects": []string{"/proj"}})
	f.setThreads("/proj", thread("t-live", "completed", "2026-11-15T09:00:00Z", nil))
	putSession(t, sessionRecord{ID: "sess-live-001", Started: "2026-11-15T08:00:00Z", LastStop: "2026-11-15T09:00:00Z", Cwd: "/w"})
	verdicts := map[string]verdict{
		"t-live":        {UpdatedAt: "x", Verdict: "nothing", At: "2026-11-15T10:00:00Z"},
		"sess-live-001": {UpdatedAt: "x", Verdict: "nothing", At: "2026-11-15T10:00:00Z"},
		"t-old":         {UpdatedAt: "x", Verdict: "nothing", At: "2026-09-01T10:00:00Z"},
		"t-missing":     {UpdatedAt: "x", Verdict: "nothing", At: "2026-11-15T10:00:00Z"},
	}
	writeJSON(mayorPath(f.root, "verdicts.json"), verdicts)
	f.t3Err = errors.New("t3: exit status 1")
	f.sync()
	got, _ := loadVerdicts(f.root)
	if _, ok := got["t-old"]; ok || len(got) != 3 {
		t.Fatalf("stale T3: old goes, missing stays: %v", got)
	}

	f.t3Err = nil
	f.at(25 * time.Hour)
	f.sync()
	got, _ = loadVerdicts(f.root)
	if len(got) != 2 || got["t-live"].Verdict == "" || got["sess-live-001"].Verdict == "" {
		t.Fatalf("fresh T3: only existing threads and sessions stay: %v", got)
	}
}

func TestPruneDropsOldClosedInboxItemsAndKeepsOpenAndRecent(t *testing.T) {
	f := newFixture(t, nil)
	writeJSON(mayorPath(f.root, "inbox.json"), inbox{Next: 5, Items: []inboxItem{
		{ID: 1, Key: "a", State: "resolved", Created: "2026-07-01T00:00:00Z", Closed: "2026-07-02T00:00:00Z"},
		{ID: 2, Key: "b", State: "open", Created: "2026-07-01T00:00:00Z"},
		{ID: 3, Key: "c", State: "dismissed", Created: "2026-11-01T00:00:00Z", Closed: "2026-11-02T00:00:00Z"},
		{ID: 4, Key: "d", State: "accepted", Created: "2026-07-01T00:00:00Z", Closed: "2026-07-03T00:00:00Z"},
	}})
	f.sync()
	ib := f.inbox()
	if len(ib.Items) != 2 || ib.Items[0].Key != "b" || ib.Items[1].Key != "c" || ib.Next != 5 {
		t.Fatalf("inbox: %+v", ib)
	}
}

func TestPruneKeepsStateAndLastRun(t *testing.T) {
	f := newFixture(t, nil)
	f.sync()
	st := f.state()
	st.LastRun = &runInfo{At: "2026-11-16T08:00:00Z", Type: "daily", Result: "reported", Note: "kept"}
	writeJSON(mayorPath(f.root, "state.json"), st)
	f.at(48 * time.Hour)
	f.sync()
	if got := f.state().LastRun; got == nil || got.Note != "kept" {
		t.Fatalf("sync must keep lastRun: %+v", got)
	}
}
