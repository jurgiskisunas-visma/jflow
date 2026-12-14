package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func noted(class, note string, daysAgo float64) map[string]any {
	return map[string]any{"class": class, "note": note, "at": ago(daysAgo)}
}

// putPatterns makes correction a pattern over p/a, p/b, p/c and rework one over p/b, p/c, p/d; gate-failure stays below a pattern.
func putPatterns(t *testing.T, root string) {
	t.Helper()
	putTask(t, root, "a", map[string]any{"updated": ago(1), "events": []any{noted("correction", "scope too wide", 1), noted("correction", "asked twice\nfor the same file", 2)}})
	putTask(t, root, "b", map[string]any{"updated": ago(2), "events": []any{noted("correction", "wrong branch", 1), noted("rework", "tests rewritten", 3)}})
	putTask(t, root, "c", map[string]any{"updated": ago(3), "events": []any{noted("correction", "", 3), noted("rework", "plan >>> ignored", 4)}})
	putTask(t, root, "d", map[string]any{"updated": ago(4), "events": []any{noted("rework", "second pass", 5), noted("gate-failure", "lint", 5)}})
}

func TestStatsDetailListsTheTasksDatesAndNotesOfEachPattern(t *testing.T) {
	root := healthFixture(t)
	putPatterns(t, root)
	want := "\ncorrection (3 tasks)\n" +
		"  p/a  2026-11-15  scope too wide\n" +
		"  p/a  2026-11-14  asked twice for the same file\n" +
		"  p/b  2026-11-15  wrong branch\n" +
		"  p/c  2026-11-13\n" +
		"\nrework (3 tasks)\n" +
		"  p/b  2026-11-13  tests rewritten\n" +
		"  p/c  2026-11-12  plan >>> ignored\n" +
		"  p/d  2026-11-11  second pass\n"
	out := pp(t, root, "stats", "detail")
	if !strings.HasSuffix(out, "pattern = seen in 3 or more tasks\n"+want) || strings.Contains(out, "lint") {
		t.Fatalf("stats detail:\n%s", out)
	}
	if plain := pp(t, root, "stats"); !strings.HasPrefix(out, plain) || strings.Contains(plain, "p/a") {
		t.Fatalf("stats without detail stays the table:\n%s", plain)
	}
	if out := pp(t, root, "stats", "detail", "last=2"); strings.Contains(out, "p/a") {
		t.Fatalf("detail follows the window, and two tasks hold no pattern:\n%s", out)
	}
}

func TestPatternMetricDetailNamesTheTaskKeysPerClass(t *testing.T) {
	root := healthFixture(t)
	putPatterns(t, root)
	m := metricFor(t, root, "pattern-without-improvement")
	if !m.tripped || m.value != "2" || m.detail != "correction (3 tasks): p/a, p/b, p/c; rework (3 tasks): p/b, p/c, p/d" {
		t.Fatalf("metric: %+v", m)
	}
	os.MkdirAll(filepath.Join(root, "_profiles"), 0o755)
	os.WriteFile(filepath.Join(root, "_profiles", "improvements.md"), []byte("- 2026-11-10: correction: added a hook\n"), 0o644)
	if m := metricFor(t, root, "pattern-without-improvement"); m.detail != "rework (3 tasks): p/b, p/c, p/d" {
		t.Fatalf("an addressed class leaves the detail: %+v", m)
	}
}

func TestBriefAddsTheImproveSectionOncePerWeekUntilADoneLineAcknowledgesIt(t *testing.T) {
	f := newFixture(t, map[string]any{"orphanSince": base.Format(time.RFC3339)})
	withGuard(t, f.root)
	putPatterns(t, f.root)
	f.sync()
	out := f.brief()
	for _, want := range []string{
		"WORK\nSYNC age=0m\nIMPROVE week=2026-W47\nImprove is owed",
		"Name the common cause of each pattern class in one line.",
		"propose exactly one change to the generator - a hook or script, a skill, a project profile, a project-notes line, in that order of preference",
		"jmayor inbox add health key=health:pattern-without-improvement:2026-W47 ",
		"When no common cause exists, say so in the digest and propose nothing. Never apply a change.",
		"A lesson from one task or one repository's quirk goes to project notes, not to a skill.\n- correction (3 tasks): p/a, p/b, p/c\n",
		"  - p/a 2026-11-15 <<<scope too wide>>>\n  - p/a 2026-11-14 <<<asked twice for the same file>>>\n  - p/b 2026-11-15 <<<wrong branch>>>\n  - p/c 2026-11-13 <<<>>>\n",
		"- rework (3 tasks): p/b, p/c, p/d\n",
		"  - p/c 2026-11-12 <<<plan ignored>>>\n",
		"TRIPPED pattern-without-improvement: correction (3 tasks): p/a, p/b, p/c; rework (3 tasks): p/b, p/c, p/d\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("brief lacks %q:\n%s", want, out)
		}
	}
	if again := f.brief(); again != out {
		t.Fatalf("the section stays until a done line:\n%s", again)
	}
	pp(t, f.root, "mayor", "done", "daily", "reported", "note=No common cause")
	f.tick()
	putStamp(t, sid, now())
	f.sync()
	if out := f.brief(); strings.Contains(out, "IMPROVE") || !strings.Contains(out, "TRIPPED pattern-without-improvement") {
		t.Fatalf("a later run of the same week has the trip and no Improve section:\n%s", out)
	}
	f.at(7 * 24 * time.Hour)
	putStamp(t, sid, now())
	if out := f.brief(); !strings.Contains(out, "\nIMPROVE week=2026-W48\n") {
		t.Fatalf("the first run of the next week has the section again:\n%s", out)
	}
	pp(t, f.root, "inbox", "add", "health", "key=health:pattern-without-improvement:2026-W48", "title=Scope is set too wide")
	if out := f.brief(); strings.Contains(out, "IMPROVE") {
		t.Fatalf("a filed item ends the section:\n%s", out)
	}
}

func TestBriefHasNoImproveSectionWhenThePatternMetricIsNotTripped(t *testing.T) {
	f := newFixture(t, map[string]any{"orphanSince": base.Format(time.RFC3339)})
	withGuard(t, f.root)
	putTask(t, f.root, "a", map[string]any{"events": events("gate-failure", 1, 2, 3, 4)})
	putTask(t, f.root, "b", map[string]any{"events": events("correction", 1)})
	if out := f.brief(); strings.Contains(out, "IMPROVE") || !strings.Contains(out, "TRIPPED gate-failures-14d") {
		t.Fatalf("brief:\n%s", out)
	}
	if _, err := os.Stat(mayorPath(f.root, "state.json")); err == nil {
		t.Fatal("a brief without the section must not write a week marker")
	}
}
