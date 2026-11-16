package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func healthFixture(t *testing.T) string {
	t.Helper()
	isolate(t)
	now = func() time.Time { return base }
	root := t.TempDir()
	writeConfig(t, root, map[string]any{"enabled": true, "link": true, "orphanSince": ago(0)})
	return root
}

func ago(days float64) string {
	return base.Add(-time.Duration(days * 24 * float64(time.Hour))).Format(time.RFC3339)
}

func putTask(t *testing.T, root, id string, fields map[string]any) {
	t.Helper()
	m := map[string]any{"id": id, "project": "p", "title": id, "type": "implement", "status": "active", "created": ago(30), "updated": ago(0)}
	for k, v := range fields {
		m[k] = v
	}
	dir := filepath.Join(root, "p", id)
	if err := writeJSON(filepath.Join(dir, "task.json"), m); err != nil {
		t.Fatal(err)
	}
}

func events(class string, days ...float64) []any {
	var list []any
	for _, d := range days {
		list = append(list, map[string]any{"class": class, "note": "n", "at": ago(d)})
	}
	return list
}

func metricFor(t *testing.T, root, name string) healthMetric {
	t.Helper()
	in, err := loadHealthInput(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range computeHealth(in) {
		if m.name == name {
			return m
		}
	}
	t.Fatalf("no metric %s", name)
	return healthMetric{}
}

func TestHealthDisabledPrintsNotice(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	if got := strings.TrimSpace(pp(t, root, "health")); got != "mayor disabled" {
		t.Fatalf("got %q", got)
	}
}

func TestHealthPrintsTableAndOkWhenNothingTrips(t *testing.T) {
	root := healthFixture(t)
	out := pp(t, root, "health")
	for _, name := range []string{"pattern-without-improvement", "gate-failures-14d", "rework-max-per-task", "stalled-tasks", "orphan-ratio-14d", "inbox-dismissed-ratio", "mayor-tokens-per-day-7d", "daily-run-missed"} {
		if !strings.Contains(out, name) {
			t.Errorf("table lacks %s:\n%s", name, out)
		}
	}
	if strings.Contains(out, "TRIPPED") {
		t.Fatalf("nothing should trip:\n%s", out)
	}
}

func TestPatternTripsUntilAnImprovementNamesTheClass(t *testing.T) {
	root := healthFixture(t)
	for _, id := range []string{"a", "b", "c"} {
		putTask(t, root, id, map[string]any{"events": events("correction", 1)})
	}
	putTask(t, root, "d", map[string]any{"events": events("rework", 1, 1, 1)})
	if out := pp(t, root, "health"); !strings.Contains(out, "TRIPPED pattern-without-improvement: correction (3 tasks)") {
		t.Fatalf("a class in 3 tasks without an improvement must trip:\n%s", out)
	}
	if err := os.MkdirAll(filepath.Join(root, "_profiles"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "_profiles", "improvements.md"), []byte("- 2026-11-10: Correction: added a hook; tasks at 12\n"), 0o644)
	if m := metricFor(t, root, "pattern-without-improvement"); m.tripped {
		t.Fatalf("an improvement entry naming the class must clear the trip: %+v", m)
	}
}

func TestPatternDoesNotTripBelowThreeTasks(t *testing.T) {
	root := healthFixture(t)
	putTask(t, root, "a", map[string]any{"events": events("correction", 1)})
	putTask(t, root, "b", map[string]any{"events": events("correction", 1)})
	if m := metricFor(t, root, "pattern-without-improvement"); m.tripped {
		t.Fatalf("two tasks are not a pattern: %+v", m)
	}
}

func TestGateFailuresCountOnlyTheLast14DaysAndTripOverThree(t *testing.T) {
	root := healthFixture(t)
	putTask(t, root, "a", map[string]any{"events": events("gate-failure", 1, 2, 3, 20)})
	if m := metricFor(t, root, "gate-failures-14d"); m.tripped || m.value != "3" {
		t.Fatalf("3 recent failures and 1 old one must not trip: %+v", m)
	}
	putTask(t, root, "b", map[string]any{"events": events("gate-failure", 4)})
	if m := metricFor(t, root, "gate-failures-14d"); !m.tripped || m.value != "4" {
		t.Fatalf("4 recent failures must trip: %+v", m)
	}
}

func TestReworkMaxPerTaskIgnoresTasksNotUpdatedIn14Days(t *testing.T) {
	root := healthFixture(t)
	putTask(t, root, "old", map[string]any{"updated": ago(20), "events": events("rework", 25, 24, 23, 22, 21)})
	putTask(t, root, "two", map[string]any{"events": events("rework", 1, 1)})
	if m := metricFor(t, root, "rework-max-per-task"); m.tripped || m.value != "2" {
		t.Fatalf("2 reworks must not trip, an old task is ignored: %+v", m)
	}
	putTask(t, root, "three", map[string]any{"events": events("rework", 1, 1, 1)})
	m := metricFor(t, root, "rework-max-per-task")
	if !m.tripped || !strings.Contains(m.detail, "p/three") {
		t.Fatalf("3 reworks in one task must trip and name it: %+v", m)
	}
}

func TestStalledTasksTripOverTwoAndIgnoreFinishedOnes(t *testing.T) {
	root := healthFixture(t)
	putTask(t, root, "a", map[string]any{"updated": ago(5)})
	putTask(t, root, "b", map[string]any{"updated": ago(5), "status": "review"})
	putTask(t, root, "done", map[string]any{"updated": ago(9), "status": "done"})
	putTask(t, root, "waiting", map[string]any{"updated": ago(9), "status": "waiting"})
	putTask(t, root, "fresh", map[string]any{"updated": ago(1)})
	if m := metricFor(t, root, "stalled-tasks"); m.tripped || m.value != "2" {
		t.Fatalf("two stalled tasks must not trip: %+v", m)
	}
	putTask(t, root, "c", map[string]any{"updated": ago(4)})
	if m := metricFor(t, root, "stalled-tasks"); !m.tripped || m.value != "3" {
		t.Fatalf("three stalled tasks must trip: %+v", m)
	}
}

func putState(t *testing.T, root string, threads, orphans int) {
	t.Helper()
	var st mayorState
	for i := 0; i < threads; i++ {
		st.Threads = append(st.Threads, threadInfo{ID: fmt.Sprint("t", i), UpdatedAt: ago(1)})
	}
	for i := 0; i < orphans; i++ {
		st.Orphans = append(st.Orphans, orphan{Kind: "thread", ID: fmt.Sprint("t", i), UpdatedAt: ago(1)})
	}
	if err := writeJSON(mayorPath(root, "state.json"), st); err != nil {
		t.Fatal(err)
	}
}

func TestOrphanRatioNeedsTenAndTripsOverSixTenths(t *testing.T) {
	root := healthFixture(t)
	putState(t, root, 9, 9)
	if m := metricFor(t, root, "orphan-ratio-14d"); m.tripped {
		t.Fatalf("under 10 threads and sessions nothing can trip: %+v", m)
	}
	putState(t, root, 10, 6)
	if m := metricFor(t, root, "orphan-ratio-14d"); m.tripped {
		t.Fatalf("0.6 is not over 0.6: %+v", m)
	}
	putState(t, root, 10, 7)
	if m := metricFor(t, root, "orphan-ratio-14d"); !m.tripped {
		t.Fatalf("0.7 must trip: %+v", m)
	}
}

func TestOrphanRatioCountsThreadlessSessionsAndIgnoresOldRows(t *testing.T) {
	root := healthFixture(t)
	var st mayorState
	for i := 0; i < 4; i++ {
		st.Threads = append(st.Threads, threadInfo{ID: fmt.Sprint("t", i), UpdatedAt: ago(2)})
		st.Orphans = append(st.Orphans, orphan{Kind: "thread", ID: fmt.Sprint("t", i), UpdatedAt: ago(2)})
	}
	st.Threads = append(st.Threads, threadInfo{ID: "ancient", UpdatedAt: ago(40)})
	writeJSON(mayorPath(root, "state.json"), st)
	for i := 0; i < 6; i++ {
		putSession(t, sessionRecord{ID: fmt.Sprintf("session-%02d-aaaa", i), Started: ago(1)})
	}
	putSession(t, sessionRecord{ID: "session-with-thread", Thread: "t9", Started: ago(1)})
	putSession(t, sessionRecord{ID: "session-of-mayor", Mayor: true, Started: ago(1)})
	m := metricFor(t, root, "orphan-ratio-14d")
	if m.value != "4/10" {
		t.Fatalf("4 orphans of 4 threads and 6 thread-less sessions: %+v", m)
	}
}

func putInbox(t *testing.T, root string, dismissed, others int, closedDaysAgo float64) {
	t.Helper()
	ib := inbox{Next: 1}
	for i := 0; i < dismissed+others; i++ {
		state := "resolved"
		if i < dismissed {
			state = "dismissed"
		}
		ib.Items = append(ib.Items, inboxItem{ID: i + 1, Key: fmt.Sprint("k", i), State: state, Closed: ago(closedDaysAgo)})
	}
	ib.Items = append(ib.Items, inboxItem{ID: 99, Key: "open", State: "open"})
	if err := saveInbox(root, ib); err != nil {
		t.Fatal(err)
	}
}

func TestDismissedRatioNeedsTenClosedAndTripsOverHalf(t *testing.T) {
	root := healthFixture(t)
	putInbox(t, root, 9, 0, 1)
	if m := metricFor(t, root, "inbox-dismissed-ratio"); m.tripped {
		t.Fatalf("under 10 closed items nothing can trip: %+v", m)
	}
	putInbox(t, root, 5, 5, 1)
	if m := metricFor(t, root, "inbox-dismissed-ratio"); m.tripped {
		t.Fatalf("0.5 is not over 0.5: %+v", m)
	}
	putInbox(t, root, 6, 4, 1)
	if m := metricFor(t, root, "inbox-dismissed-ratio"); !m.tripped {
		t.Fatalf("0.6 must trip: %+v", m)
	}
	putInbox(t, root, 10, 0, 40)
	if m := metricFor(t, root, "inbox-dismissed-ratio"); m.tripped {
		t.Fatalf("items closed over 30 days ago are not counted: %+v", m)
	}
}

func writeTranscript(t *testing.T, lines ...map[string]any) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	var b strings.Builder
	for _, l := range lines {
		data, _ := json.Marshal(l)
		b.Write(data)
		b.WriteString("\n")
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func assistant(id string, input, cacheWrite, cacheRead, output int) map[string]any {
	return map[string]any{"type": "assistant", "message": map[string]any{"id": id, "usage": map[string]any{
		"input_tokens": input, "cache_creation_input_tokens": cacheWrite, "cache_read_input_tokens": cacheRead, "output_tokens": output}}}
}

func TestMayorTokensWeighEachMessageIDOnce(t *testing.T) {
	root := healthFixture(t)
	path := writeTranscript(t,
		map[string]any{"type": "user", "message": map[string]any{"id": "u1", "usage": map[string]any{"input_tokens": 999999}}},
		assistant("m1", 1000, 2000, 10000, 100),
		assistant("m1", 1000, 2000, 10000, 100),
		assistant("m2", 9500, 0, 0, 0),
	)
	putSession(t, sessionRecord{ID: "mayor-session-1", Mayor: true, Started: ago(1), Transcript: path})
	putSession(t, sessionRecord{ID: "user-session-01", Started: ago(1), Transcript: path})
	m := metricFor(t, root, "mayor-tokens-per-day-7d")
	if m.value != "2000" || m.tripped {
		t.Fatalf("(1000 + 2000 + 0.1 x 10000 + 5 x 100 + 9500) / 7 days is 2000: %+v", m)
	}
}

func TestMayorTokensTripOver150000PerDayAndIgnoreOldOrMissingTranscripts(t *testing.T) {
	root := healthFixture(t)
	big := writeTranscript(t, assistant("m1", 0, 0, 0, 250000))
	putSession(t, sessionRecord{ID: "mayor-session-1", Mayor: true, Started: ago(1), Transcript: big})
	putSession(t, sessionRecord{ID: "mayor-session-2", Mayor: true, Started: ago(2), Transcript: filepath.Join(t.TempDir(), "missing.jsonl")})
	if m := metricFor(t, root, "mayor-tokens-per-day-7d"); !m.tripped {
		t.Fatalf("1.25M weighted tokens in 7 days must trip: %+v", m)
	}
	putSession(t, sessionRecord{ID: "mayor-session-1", Mayor: true, Started: ago(9), Transcript: big})
	if m := metricFor(t, root, "mayor-tokens-per-day-7d"); m.tripped || m.value != "0" {
		t.Fatalf("a session older than 7 days is not counted: %+v", m)
	}
}

func putRuns(t *testing.T, root string, lines ...runInfo) {
	t.Helper()
	var b strings.Builder
	for _, l := range lines {
		data, _ := json.Marshal(l)
		b.Write(data)
		b.WriteString("\n")
	}
	if err := os.MkdirAll(mayorPath(root), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mayorPath(root, "runs.log"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDailyRunMissedCountsWorkingDaysWithoutADoneLine(t *testing.T) {
	root := healthFixture(t)
	writeConfig(t, root, map[string]any{"enabled": true, "orphanSince": ago(30)})
	// base is Monday 2026-11-16; the 7 days before it hold five working days
	days := func(offsets ...int) []runInfo {
		var runs []runInfo
		for _, o := range offsets {
			runs = append(runs, runInfo{At: base.AddDate(0, 0, -o).Format(time.RFC3339), Type: "daily", Result: "reported", Note: "x"})
		}
		return runs
	}
	putRuns(t, root, days(1, 2, 3, 4, 5, 6, 7)...)
	if m := metricFor(t, root, "daily-run-missed"); m.tripped || m.value != "0" {
		t.Fatalf("all days done: %+v", m)
	}
	putRuns(t, root, days(1, 2, 3, 4, 5, 6)...)
	if m := metricFor(t, root, "daily-run-missed"); m.tripped || m.value != "1" {
		t.Fatalf("one missed working day must not trip: %+v", m)
	}
	putRuns(t, root, days(1, 2, 3, 4, 5)...)
	if m := metricFor(t, root, "daily-run-missed"); !m.tripped {
		t.Fatalf("two missed working days must trip: %+v", m)
	}
}

func TestDailyRunMissedIgnoresFailedLinesWeekendsAndDaysBeforeInstall(t *testing.T) {
	root := healthFixture(t)
	writeConfig(t, root, map[string]any{"enabled": true, "orphanSince": ago(30)})
	failed := []runInfo{{At: base.AddDate(0, 0, -1).Format(time.RFC3339), Type: "daily", Result: "failed", Note: "timeout"}}
	putRuns(t, root, failed...)
	if m := metricFor(t, root, "daily-run-missed"); m.value != "5" {
		t.Fatalf("a failed line is not a done line, weekend days are not counted: %+v", m)
	}
	writeConfig(t, root, map[string]any{"enabled": true, "orphanSince": ago(3)})
	if m := metricFor(t, root, "daily-run-missed"); m.tripped || m.value != "1" {
		t.Fatalf("days before the install are not counted: %+v", m)
	}
}

func TestSyncWritesThePipelineHealthSection(t *testing.T) {
	f := newFixture(t, nil)
	f.sync()
	board := f.board()
	if !strings.Contains(board, "## Pipeline health") || !strings.Contains(board, "gate-failures-14d: 0") {
		t.Fatalf("board lacks the health section:\n%s", board)
	}
	if strings.Index(board, "## Pipeline health") > strings.Index(board, "## Sources") {
		t.Fatalf("health comes before the sources:\n%s", board)
	}
}

func TestSyncBoardShowsATrippedMetric(t *testing.T) {
	f := newFixture(t, nil)
	putTask(t, f.root, "a", map[string]any{"events": events("gate-failure", 1, 2, 3, 4)})
	f.sync()
	if board := f.board(); !strings.Contains(board, "gate-failures-14d: 4") || !strings.Contains(board, "TRIPPED") {
		t.Fatalf("board must show the trip:\n%s", board)
	}
}
