package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

var watchToday = time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)

type watchFixture struct {
	t       *testing.T
	root    string
	output  map[string]string
	exit    map[string]int
	scripts []string
}

func newWatchFixture(t *testing.T) *watchFixture {
	t.Helper()
	isolate(t)
	homeConfig(t, "")
	usual := rows(cell("usual", 0, 1, 1))
	w := &watchFixture{t: t, root: t.TempDir(), output: map[string]string{"a": usual, "b": usual}, exit: map[string]int{}}
	w.profile("p", map[string]any{
		"preflight": map[string]any{"run": "preflight", "fix": "sign in again"},
		"sources": []any{
			map[string]any{"name": "a", "affected": "companies", "run": "a|{from}|{out}|{profiles}"},
			map[string]any{"name": "b", "run": "b|{from}|{out}|{profiles}"},
		},
	})
	w.at(0)
	real := watchRun
	watchRun = w.run
	t.Cleanup(func() { watchRun = real })
	return w
}

func (w *watchFixture) profile(project string, watch map[string]any) {
	w.t.Helper()
	p := map[string]any{"project": project}
	if watch != nil {
		p["watch"] = watch
	}
	if err := writeJSON(filepath.Join(w.root, "_profiles", project+".json"), p); err != nil {
		w.t.Fatal(err)
	}
}

func (w *watchFixture) at(dayOffset int) {
	now = func() time.Time { return watchToday.AddDate(0, 0, dayOffset) }
}

func (w *watchFixture) run(dir string, timeout time.Duration, script string) ([]byte, int) {
	w.scripts = append(w.scripts, script)
	name, rest, _ := strings.Cut(script, "|")
	if code := w.exit[name]; code != 0 {
		return []byte("token expired\nsecond line"), code
	}
	if body, ok := w.output[name]; ok {
		if err := os.WriteFile(strings.Split(rest, "|")[1], []byte(body), 0o644); err != nil {
			w.t.Fatal(err)
		}
	}
	return nil, 0
}

func (w *watchFixture) scan(args ...string) string {
	w.t.Helper()
	return pp(w.t, w.root, append([]string{"watch", "scan", "p"}, args...)...)
}

func (w *watchFixture) set(args ...string) {
	w.t.Helper()
	pp(w.t, w.root, append([]string{"watch", "set", "p"}, args...)...)
}

func (w *watchFixture) from(source string) string {
	w.t.Helper()
	for i := len(w.scripts) - 1; i >= 0; i-- {
		if f := strings.Split(w.scripts[i], "|"); f[0] == source {
			return f[1]
		}
	}
	w.t.Fatalf("source %s never ran", source)
	return ""
}

func (w *watchFixture) patterns() string {
	w.t.Helper()
	return readFile(w.t, filepath.Join(w.root, "_watch", "p", "patterns.jsonl"))
}

func (w *watchFixture) pattern(id string) string {
	for _, line := range strings.Split(w.patterns(), "\n") {
		if strings.Contains(line, `"id":"`+id+`"`) {
			return line
		}
	}
	return ""
}

func dayAt(offset int) string { return watchToday.AddDate(0, 0, offset).Format(dayLayout) }

func cell(sig string, dayOffset, count, affected int) map[string]any {
	return map[string]any{"sig": sig, "day": dayAt(dayOffset) + "T00:00:00Z", "count": strconv.Itoa(count), "affected": strconv.Itoa(affected), "service": "Core", "title": "title of " + sig}
}

func total(dayOffset, count int) map[string]any {
	return map[string]any{"sig": watchTotalSig, "day": dayAt(dayOffset) + "T00:00:00Z", "count": strconv.Itoa(count)}
}

func rows(cells ...map[string]any) string {
	data, _ := json.Marshal(cells)
	return string(data)
}

func tableRow(worklist, id string) string {
	for _, line := range strings.Split(worklist, "\n") {
		if strings.HasPrefix(line, "| "+id+" ") {
			return line
		}
	}
	return ""
}

func tableLines(worklist string) string {
	var lines []string
	for _, line := range strings.Split(worklist, "\n") {
		if strings.HasPrefix(line, "| ") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func TestWatchScanRunsEverySourceAndWritesTheWorklistIntoTheRunTask(t *testing.T) {
	w := newWatchFixture(t)
	w.output["a"] = rows(cell("x", 0, 5, 2), total(0, 5))
	out := pp(t, w.root, "watch", "scan")
	dir := filepath.Join(w.root, "p", "watch-"+dayAt(0))
	if !strings.HasPrefix(out, "Ledger: p/watch-"+dayAt(0)+" - "+dir+"\nCoverage: complete; sources ok 2/2; days "+dayAt(-7)+".."+dayAt(0)+" (today partial); not scanned: nothing\nlast ok scan: never") {
		t.Fatalf("scan output:\n%s", out)
	}
	if worklist := readFile(t, filepath.Join(dir, "worklist.md")); !strings.HasSuffix(out, worklist) || !strings.HasPrefix(worklist, "Coverage: ") {
		t.Fatalf("worklist.md is the printed worklist, coverage first:\n%s", worklist)
	}
	if row := tableRow(out, watchID("a", "x")); !strings.Contains(row, "| new | a | Core | 5 | 2 | 1/7 | "+dayAt(0)+" | "+dayAt(0)+" | title of x |") {
		t.Fatalf("row: %q in\n%s", row, out)
	}
	f := strings.Split(w.scripts[1], "|")
	if len(w.scripts) != 3 || w.scripts[0] != "preflight" || f[1] != dayAt(-7)+"T00:00:00Z" || f[3] != filepath.Join(w.root, "_profiles") ||
		filepath.Dir(f[2]) != filepath.Join(dir, "scratch") || !strings.HasPrefix(filepath.Base(f[2]), "a-") {
		t.Fatalf("scripts: %q", w.scripts)
	}
}

func TestWatchRescanWithALaterFromKeepsTheNumbersAndTheOrderOfTheTable(t *testing.T) {
	w := newWatchFixture(t)
	w.output["a"] = rows(cell("burst", -7, 546, 3), cell("daily", -6, 20, 10), cell("daily", -1, 15, 2), cell("daily", 0, 5, 3))
	first := w.scan()
	if row := tableRow(first, watchID("a", "burst")); !strings.Contains(row, "| new | a | Core | 546 | 3 | 0/7 | "+dayAt(-7)+" | "+dayAt(-7)+" |") {
		t.Fatalf("the first scan counts its whole window: %q", row)
	}
	if row := tableRow(first, watchID("a", "daily")); !strings.Contains(row, "| new, recurring | a | Core | 40 | 10 | 3/7 | "+dayAt(-6)+" | "+dayAt(0)+" |") {
		t.Fatalf("count is the sum, affected the peak day, last the newest day: %q", row)
	}

	w.output["a"] = rows(cell("daily", -1, 15, 2), cell("daily", 0, 5, 3))
	second := w.scan()
	if w.from("a") != dayAt(-2)+"T00:00:00Z" || tableLines(second) != tableLines(first) {
		t.Fatalf("a rescan from %s that found nothing new changes no row:\n%s\n---\n%s", w.from("a"), tableLines(first), tableLines(second))
	}
	legend := "count: events after the pattern's verdict, or since " + dayAt(-7) + " when it has none; affected (peak day): "
	if !strings.Contains(second, "| id | flags | source | service | count | affected (peak day) | days | first | last | title |\n") || !strings.Contains(second, "|\n\n"+legend) {
		t.Fatalf("the header names the peak day and a legend follows the table:\n%s", second)
	}
}

func TestWatchSourceLineTellsDayRowsFromPatterns(t *testing.T) {
	w := newWatchFixture(t)
	w.output["a"] = rows(cell("x", -2, 5, 2), cell("x", 0, 7, 3), cell("y", -1, 1, 0))
	if out := w.scan(); !strings.Contains(out, "- a: ok, from "+dayAt(-7)+", 3 day rows, 2 patterns, 13 events, affected = companies, scratch/a-") {
		t.Fatalf("a pattern seen on two days is two day rows:\n%s", out)
	}
}

func (w *watchFixture) badNumbers(affected, count int) {
	w.t.Helper()
	w.profile("p", map[string]any{
		"sources": []any{map[string]any{"name": "a", "run": "a|{from}|{out}|{profiles}"}},
		"classes": map[string]any{"bad": map[string]any{"affected": affected, "count": count}},
	})
}

func TestWatchUnjudgedPatternUnderEveryBadNumberIsQuietAndNotARow(t *testing.T) {
	for _, c := range []struct {
		name  string
		cells []map[string]any
		row   string
		quiet string
	}{
		{name: "under both numbers", cells: []map[string]any{cell("x", -1, 10, 2), cell("x", 0, 9, 1)}, quiet: " 19 2 Core title of x\n"},
		{name: "at the count", cells: []map[string]any{cell("x", -1, 10, 2), cell("x", 0, 10, 1)}, row: "| new | a | Core | 20 | 2 |"},
		{name: "at the affected", cells: []map[string]any{cell("x", 0, 1, 3)}, row: "| new | a | Core | 1 | 3 |"},
		{name: "recurring under the numbers", cells: []map[string]any{cell("x", -2, 1, 1), cell("x", -1, 1, 1), cell("x", 0, 1, 1)}, row: "| new, recurring | a | Core | 3 | 1 |"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWatchFixture(t)
			w.badNumbers(3, 20)
			id := watchID("a", "x")
			w.output["a"] = rows(c.cells...)
			out := w.scan()
			if row := tableRow(out, id); (c.row == "") != (row == "") || !strings.Contains(row, c.row) {
				t.Fatalf("row %q, want %q in\n%s", row, c.row, out)
			}
			wantRows, wantQuiet, wantEvents := 1, 0, 0
			if c.quiet != "" {
				wantRows, wantQuiet, wantEvents = 0, 1, 19
			}
			heading := "quiet: " + strconv.Itoa(wantQuiet) + " patterns, " + strconv.Itoa(wantEvents) + " events, under every threshold; not classified (id, count, affected, service, title)\n"
			if !strings.Contains(out, "\nrows to judge: "+strconv.Itoa(wantRows)+"\n") || !strings.Contains(out, heading) {
				t.Fatalf("the scan names both counts:\n%s", out)
			}
			if c.quiet != "" && !strings.Contains(out, heading+"- "+id+c.quiet) {
				t.Fatalf("a quiet pattern is one line under the heading:\n%s", out)
			}
			if c.quiet == "" && strings.Contains(out, "- "+id) {
				t.Fatalf("a row is not listed as quiet too:\n%s", out)
			}
		})
	}
}

func TestWatchQuietPatternKeepsNoVerdictAndBecomesARowWhenItCrossesANumber(t *testing.T) {
	w := newWatchFixture(t)
	w.badNumbers(3, 20)
	id := watchID("a", strings.Repeat("long ", 30))
	w.output["a"] = rows(cell(strings.Repeat("long ", 30), 0, 19, 2))
	out := w.scan()
	title := "title of " + strings.Repeat("long ", 30)
	if !strings.Contains(out, "- "+id+" 19 2 Core "+strings.TrimSpace(title[:80])+"\n") || strings.Contains(w.pattern(id), `"verdict"`) {
		t.Fatalf("quiet, the title cut at 80, no verdict stored:\n%s\n%s", out, w.pattern(id))
	}
	w.output["a"] = rows(cell(strings.Repeat("long ", 30), 0, 20, 2))
	if out := w.scan(); !strings.Contains(tableRow(out, id), "| new | a | Core | 20 | 2 |") || !strings.Contains(out, "quiet: 0 patterns, 0 events,") {
		t.Fatalf("at the count it is a row to judge:\n%s", out)
	}
}

func TestWatchUnjudgedSpikeUnderTheBadNumbersIsARow(t *testing.T) {
	w := newWatchFixture(t)
	w.badNumbers(3, 1000)
	id := watchID("a", "x")
	w.at(-5)
	w.output["a"] = rows(cell("x", -9, 4, 1), cell("x", -8, 4, 1))
	if out := w.scan(); !strings.Contains(out, "- "+id+" 8 1 Core title of x\n") {
		t.Fatalf("quiet before the spike:\n%s", out)
	}
	w.at(0)
	w.output["a"] = rows(cell("x", 0, 40, 1))
	if out := w.scan(); !strings.Contains(tableRow(out, id), "| new, spike | a | Core | 40 | 1 |") {
		t.Fatalf("a spike is a row whatever the numbers:\n%s", out)
	}
}

func TestWatchProfileWithoutBadNumbersHasNoQuietList(t *testing.T) {
	w := newWatchFixture(t)
	w.output["a"] = rows(cell("x", 0, 1, 1))
	out := w.scan()
	if strings.Contains(out, "quiet:") || !strings.Contains(out, "\nrows to judge: 2\n") || !strings.Contains(tableRow(out, watchID("a", "x")), "| new | a | Core | 1 | 1 |") {
		t.Fatalf("every unjudged pattern is a row:\n%s", out)
	}
	w.set("ignore=noise", watchID("a", "x"), watchID("b", "usual"))
	if out := w.scan(); !strings.Contains(out, "\nrows to judge: 0\n\nknown, ") {
		t.Fatalf("no table when nothing is to judge:\n%s", out)
	}
}

func TestWatchRunStringsOfTheShippedProfilesQuoteTheirPathPlaceholders(t *testing.T) {
	bare := regexp.MustCompile(`(^|[^'])\{(out|profiles)\}`)
	for path, entry := range map[string]string{"../sets/ato/profiles/ato.json": "watch", "../sets/core/profiles/_template.json": "_watch"} {
		var p map[string]json.RawMessage
		var cfg watchConfig
		if err := readJSON(path, &p); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(p[entry], &cfg); err != nil || len(cfg.Sources) == 0 {
			t.Fatalf("%s: %s has no sources: %v", path, entry, err)
		}
		for _, s := range cfg.Sources {
			if bare.MatchString(s.Run) {
				t.Errorf("%s: source %s breaks under a planning root with a space: %s", path, s.Name, s.Run)
			}
		}
	}
}

func TestWatchBackendSignatureDropsTheCompilerNamesThatMoveBetweenBuilds(t *testing.T) {
	// Kusto and Go share the RE2 syntax, so the shipped rewrites run here as they are.
	kql := readFile(t, "../sets/ato/profiles/ato.watch.backend-exceptions.kql")
	rewrites := regexp.MustCompile(`@'([^']+)', @?'([^']*)'\)`).FindAllStringSubmatch(kql, -1)
	if len(rewrites) == 0 {
		t.Fatal("no replace_regex rule found in the query")
	}
	for problemID, want := range map[string]string{
		"E at Foo.Bar+<FetchTokenAsync>d__26.MoveNext":                    "E at Foo.Bar.FetchTokenAsync",
		"E at Foo.Bar+<>c__DisplayClass12_0+<<Handle>b__0>d.MoveNext":     "E at Foo.Bar.Handle",
		"E at Foo.Bar+<>c__DisplayClass13_0+<<Handle>b__0>d.MoveNext":     "E at Foo.Bar.Handle",
		"E at Foo.Bar+<>c__DisplayClass5_1.<ConfigureOAuth>b__12":         "E at Foo.Bar.ConfigureOAuth",
		"E at Foo.Bar+<>c.<GetFinancialYears>b__23_5":                     "E at Foo.Bar.GetFinancialYears",
		"E at Foo.Bar+<>c+<<Handle>b__23_5>d.MoveNext":                    "E at Foo.Bar.Handle",
		"E at Foo.Bar+<>c.<.ctor>b__0_0":                                  "E at Foo.Bar..ctor",
		"E at Foo.Bar.<Handle>g__Inner|12_0":                              "E at Foo.Bar.Handle",
		"E at Foo.Bar.<Handle>g__Inner|13_0":                              "E at Foo.Bar.Handle",
		"E at Foo.Bar+<<Handle>g__Inner|12_0>d.MoveNext":                  "E at Foo.Bar.Handle",
		"E at Foo.Bar+<Foo-IBar-DoAsync>d__0.MoveNext":                    "E at Foo.Bar.Foo-IBar-DoAsync",
		"E at Foo.Bar+<Foo-IBar-DoAsync>d__1.MoveNext":                    "E at Foo.Bar.Foo-IBar-DoAsync",
		"E at Foo.Bar+<Foo-IGen<System-String>-Handle>d__1.MoveNext":      "E at Foo.Bar.Foo-IGen<System-String>-Handle",
		"E at Foo.Bar.Get(System.String id)":                              "E at Foo.Bar.Get",
		"E at Foo.Bar.Load 3f2504e0-4f89-11d3-9a0c-0305e82c3301 of 12345": "E at Foo.Bar.Load {guid} of {n}",
		"E at Foo.IValueTaskSource<System.Int32>.GetResult":               "E at Foo.IValueTaskSource<System.Int32>.GetResult",
	} {
		got := problemID
		for _, r := range rewrites {
			got = regexp.MustCompile(r[1]).ReplaceAllString(got, strings.ReplaceAll(r[2], `\1`, "${1}"))
		}
		if got != want {
			t.Errorf("%s\n got %s\nwant %s", problemID, got, want)
		}
	}
}

func TestWatchWindowStartsAtTheLastOkDayMinusTheOverlap(t *testing.T) {
	for _, c := range []struct {
		name      string
		lastOKAgo int
		args      []string
		from      int
		gap       string
	}{
		{name: "first scan", from: -7},
		{name: "daily", lastOKAgo: 1, from: -3},
		{name: "after the weekend", lastOKAgo: 3, from: -5},
		{name: "a missed day", lastOKAgo: 2, from: -4},
		{name: "past the cap", lastOKAgo: 20, from: -14, gap: dayAt(-22) + ".." + dayAt(-15)},
		{name: "cap lifted", lastOKAgo: 20, args: []string{"cap=30"}, from: -22},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWatchFixture(t)
			if c.lastOKAgo > 0 {
				w.at(-c.lastOKAgo)
				w.scan()
			}
			w.at(0)
			out := w.scan(c.args...)
			runs := readWatchRuns(filepath.Join(w.root, "_watch", "p"))
			last := runs[len(runs)-1].Sources[0]
			if w.from("a") != dayAt(c.from)+"T00:00:00Z" || last.From != dayAt(c.from) || last.Gap != c.gap {
				t.Fatalf("from %s, logged %+v", w.from("a"), last)
			}
			if partial := strings.Contains(out, "Coverage: partial"); partial != (c.gap != "") || (c.gap != "" && !strings.Contains(out, "a "+c.gap)) {
				t.Fatalf("a capped window is partial and names the gap:\n%s", out)
			}
			if c.lastOKAgo > 0 && !strings.Contains(out, "last ok scan: "+dayAt(-c.lastOKAgo)+"T08:00:00Z, "+strconv.Itoa(c.lastOKAgo)+" days ago") {
				t.Fatalf("last ok scan line:\n%s", out)
			}
		})
	}
}

func TestWatchCapOnTheNextScanReadsTheGapTheLastScanNamed(t *testing.T) {
	w := newWatchFixture(t)
	w.at(-20)
	w.scan()
	w.at(0)
	if out := w.scan(); !strings.Contains(out, "not scanned: a "+dayAt(-22)+".."+dayAt(-15)+" (over capDays; ") {
		t.Fatalf("the capped scan names its gap:\n%s", out)
	}
	if out := w.scan("cap=18"); w.from("a") != dayAt(-18)+"T00:00:00Z" || !strings.Contains(out, "not scanned: a "+dayAt(-22)+".."+dayAt(-19)+" (over capDays; ") {
		t.Fatalf("a cap that is still too short reads what it can and names the rest: from %s\n%s", w.from("a"), out)
	}
	if out := w.scan("cap=30"); w.from("a") != dayAt(-22)+"T00:00:00Z" || !strings.Contains(out, "Coverage: complete") {
		t.Fatalf("cap= starts at the gap of the last ok scan: from %s\n%s", w.from("a"), out)
	}
	if w.scan("cap=30"); w.from("a") != dayAt(-2)+"T00:00:00Z" {
		t.Fatalf("a gap that was read is not read again: from %s", w.from("a"))
	}
}

func TestWatchGapStaysNamedOnEveryScanUntilCapReadsIt(t *testing.T) {
	w := newWatchFixture(t)
	gap := "not scanned: a " + dayAt(-22) + ".." + dayAt(-15) + " (over capDays; "
	w.at(-20)
	w.scan()
	w.at(0)
	w.scan()
	w.at(1)
	if out := w.scan(); w.from("a") != dayAt(-2)+"T00:00:00Z" || !strings.Contains(out, "Coverage: partial") || !strings.Contains(out, gap) {
		t.Fatalf("an ordinary scan in between keeps the gap named: from %s\n%s", w.from("a"), out)
	}
	if out := w.scan("cap=30"); w.from("a") != dayAt(-22)+"T00:00:00Z" || !strings.Contains(out, "Coverage: complete") {
		t.Fatalf("cap= reads a gap that an older scan left: from %s\n%s", w.from("a"), out)
	}
	if out := w.scan(); w.from("a") != dayAt(-1)+"T00:00:00Z" || !strings.Contains(out, "Coverage: complete") {
		t.Fatalf("a gap that was read is gone: from %s\n%s", w.from("a"), out)
	}
}

func TestWatchSecondCappedScanKeepsTheStartOfTheFirstGap(t *testing.T) {
	w := newWatchFixture(t)
	w.at(-40)
	w.scan()
	w.at(-20)
	w.scan()
	w.at(0)
	if out := w.scan(); w.from("a") != dayAt(-14)+"T00:00:00Z" || !strings.Contains(out, "not scanned: a "+dayAt(-42)+".."+dayAt(-15)+" (over capDays; ") {
		t.Fatalf("both gaps are one span to read: from %s\n%s", w.from("a"), out)
	}
	if w.scan("cap=50"); w.from("a") != dayAt(-42)+"T00:00:00Z" {
		t.Fatalf("cap= starts at the oldest unread day: from %s", w.from("a"))
	}
}

func TestWatchScanTwiceLeavesThePatternFileByteIdentical(t *testing.T) {
	w := newWatchFixture(t)
	w.output["a"] = rows(cell("x", -2, 5, 2), cell("x", 0, 7, 3), cell("y", -1, 1, 0), total(-2, 5), total(-1, 1), total(0, 7))
	w.output["b"] = rows(cell("x", 0, 9, 1))
	w.scan()
	first := w.pattern(watchID("a", "x"))
	if !strings.Contains(first, `"`+dayAt(-2)+`":{"count":5,"affected":2}`) || !strings.Contains(first, `"`+dayAt(0)+`":{"count":7,"affected":3}`) {
		t.Fatalf("cells of a/x: %s", first)
	}
	before := w.patterns()
	w.scan()
	if after := w.patterns(); after != before || strings.Count(after, "\n") != 3 {
		t.Fatalf("a rescan must overwrite, not add:\n%s\n---\n%s", before, after)
	}
	if runs := readWatchRuns(filepath.Join(w.root, "_watch", "p")); len(runs) != 2 || !runs[1].Preflight || runs[1].Task != "p/watch-"+dayAt(0) {
		t.Fatalf("runs: %+v", runs)
	}
}

func TestWatchFailedSourceKeepsItsPatternsAndCursorWhileTheOtherMoves(t *testing.T) {
	for _, c := range []struct {
		name   string
		breakA func(w *watchFixture)
		reason string
	}{
		{"non-zero exit", func(w *watchFixture) { w.exit["a"] = 2 }, "exit 2: token expired"},
		{"no output file", func(w *watchFixture) { delete(w.output, "a") }, "wrote no {out} file"},
		{"an object instead of an array", func(w *watchFixture) { w.output["a"] = `{"sig":"x"}` }, "is not a JSON array"},
		{"null", func(w *watchFixture) { w.output["a"] = "null" }, "is not a JSON array"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWatchFixture(t)
			w.at(-1)
			w.output["a"] = rows(cell("x", -1, 5, 1))
			w.output["b"] = rows(cell("y", -1, 3, 1))
			w.scan()
			kept := w.pattern(watchID("a", "x"))

			w.at(0)
			c.breakA(w)
			w.output["b"] = rows(cell("y", 0, 4, 1))
			out := w.scan()
			if !strings.Contains(out, "Coverage: partial; sources ok 1/2; days "+dayAt(-3)+".."+dayAt(0)+" (today partial); not scanned: a (failed)") ||
				!strings.Contains(out, "- a: failed, from "+dayAt(-3)+", ") || !strings.Contains(out, c.reason) {
				t.Fatalf("worklist:\n%s", out)
			}
			if got := w.pattern(watchID("a", "x")); got != kept || kept == "" {
				t.Fatalf("patterns of the failed source stay: %q, was %q", got, kept)
			}
			if moved := w.pattern(watchID("b", "y")); !strings.Contains(moved, `"days":{"`+dayAt(0)+`":{"count":4,"affected":1}}`) {
				t.Fatalf("the other source is replaced: %s", moved)
			}

			w.at(1)
			w.exit["a"], w.output["a"] = 0, rows(cell("x", 1, 1, 1))
			w.scan()
			if w.from("a") != dayAt(-3)+"T00:00:00Z" || w.from("b") != dayAt(-2)+"T00:00:00Z" {
				t.Fatalf("a keeps its cursor, b moves: a from %s, b from %s", w.from("a"), w.from("b"))
			}
		})
	}
}

func TestWatchSourceThatWritesNothingDoesNotPassOnAnOlderRunsFile(t *testing.T) {
	w := newWatchFixture(t)
	w.output["a"] = rows(cell("x", 0, 5, 1))
	w.scan()
	delete(w.output, "a")
	if out := w.scan(); !strings.Contains(out, "not scanned: a (failed)") {
		t.Fatalf("the same second, no new file: the source failed:\n%s", out)
	}
}

func TestWatchRowParser(t *testing.T) {
	for _, c := range []struct {
		name, in string
		rows     []watchRow
		totals   map[string]int
		skipped  int
		fails    bool
	}{
		{name: "numbers as strings", in: `[{"sig":"x","day":"2026-12-20T00:00:00Z","count":"12","affected":"3","service":"Core","title":"T","other":"kept in the file"}]`,
			rows: []watchRow{{sig: "x", day: "2026-12-20", service: "Core", title: "T", count: 12, affected: 3}}},
		{name: "numbers as numbers, no affected", in: `[{"sig":"x","day":"2026-12-20","count":4}]`, rows: []watchRow{{sig: "x", day: "2026-12-20", count: 4}}},
		{name: "an empty array", in: `[]`},
		{name: "a byte order mark", in: string(utf8BOM) + "[]"},
		{name: "a row without sig", in: `[{"day":"2026-12-20","count":"2"},{"sig":"x","day":"2026-12-20","count":"1"}]`, rows: []watchRow{{sig: "x", day: "2026-12-20", count: 1}}, skipped: 1},
		{name: "a row without a day, a count or events", in: `[{"sig":"x","count":"2"},{"sig":"x","day":"soon","count":"2"},{"sig":"x","day":"2026-12-20"},{"sig":"x","day":"2026-12-20","count":"0"}]`, skipped: 4},
		{name: "the control total", in: `[{"sig":"*total","day":"2026-12-20","count":"9"},{"sig":"x","day":"2026-12-20","count":"1"}]`,
			rows: []watchRow{{sig: "x", day: "2026-12-20", count: 1}}, totals: map[string]int{"2026-12-20": 9}},
		{name: "not an array", in: `{"error":"x"}`, fails: true},
		{name: "empty file", in: ``, fails: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, totals, skipped, err := parseWatchRows([]byte(c.in))
			if (err != nil) != c.fails || skipped != c.skipped || len(got) != len(c.rows) || len(totals) != len(c.totals) {
				t.Fatalf("rows %+v, totals %v, skipped %d, err %v", got, totals, skipped, err)
			}
			for i, want := range c.rows {
				if got[i] != want {
					t.Errorf("row %d: %+v, want %+v", i, got[i], want)
				}
			}
			for day, want := range c.totals {
				if totals[day] != want {
					t.Errorf("total of %s: %d, want %d", day, totals[day], want)
				}
			}
		})
	}
}

func TestWatchControlTotalAboveTheCellsMakesCoveragePartial(t *testing.T) {
	w := newWatchFixture(t)
	w.output["a"] = rows(cell("x", 0, 5, 1), total(0, 8), cell("y", -1, 2, 1), total(-1, 2))
	out := w.scan()
	if !strings.Contains(out, "Coverage: partial; sources ok 2/2;") || !strings.Contains(out, "not scanned: a unattributed=3\n") {
		t.Fatalf("3 events have no cell:\n%s", out)
	}
	w.output["a"] = rows(cell("x", 0, 5, 1), total(0, 5), map[string]any{"day": dayAt(0), "count": "1"})
	if out := w.scan(); !strings.Contains(out, "Coverage: partial") || !strings.Contains(out, "not scanned: a rows skipped=1\n") {
		t.Fatalf("a row without a signature is named:\n%s", out)
	}
}

func TestWatchSourceWithNoRowsAfterItHadEventsFailsAndKeepsItsCellsVerdictAndCursor(t *testing.T) {
	w := newWatchFixture(t)
	id := watchID("a", "x")
	w.at(-1)
	w.output["a"] = rows(cell("x", -2, 5, 1), cell("x", -1, 5, 1))
	w.scan()
	w.set("watch", id)
	kept := w.pattern(id)

	w.at(0)
	w.output["a"] = "[]"
	out := w.scan()
	if !strings.Contains(out, "Coverage: partial; sources ok 1/2;") || !strings.Contains(out, "not scanned: a (failed)\n") ||
		!strings.Contains(out, "- a: failed, from "+dayAt(-3)+", returned no rows (it had events before); rescanned next time\n") {
		t.Fatalf("an empty result is not a quiet day for a source that had events:\n%s", out)
	}
	if got := w.pattern(id); got != kept || !strings.Contains(kept, `"verdict":"watch"`) {
		t.Fatalf("the cells and the verdict stay: %q, was %q", got, kept)
	}

	w.at(1)
	w.output["a"] = rows(cell("x", 1, 2, 1))
	if out := w.scan(); w.from("a") != dayAt(-3)+"T00:00:00Z" || !strings.Contains(out, "Coverage: complete; sources ok 2/2;") {
		t.Fatalf("the days of the empty result are read again: from %s\n%s", w.from("a"), out)
	}
}

func TestWatchSourceThatNeverReturnedARowMakesCoveragePartialUntilItDoes(t *testing.T) {
	w := newWatchFixture(t)
	w.output["a"], w.output["b"] = "[]", "[]"
	for day := 0; day <= 1; day++ {
		w.at(day)
		if out := w.scan(); !strings.Contains(out, "Coverage: partial; sources ok 2/2;") || !strings.Contains(out, "last ok scan: never (for at least one source)\n") ||
			!strings.Contains(out, "not scanned: a returned no rows (it never has); b returned no rows (it never has)\n") {
			t.Fatalf("day %d: a filter that matches nothing is not a quiet day:\n%s", day, out)
		}
	}
	if w.scan("cap=3"); w.from("a") != dayAt(-2)+"T00:00:00Z" {
		t.Fatalf("the cap bounds the first-run window: from %s", w.from("a"))
	}
	w.output["a"] = rows(cell("x", 1, 1, 1))
	if out := w.scan(); w.from("a") != dayAt(-6)+"T00:00:00Z" || !strings.Contains(out, "not scanned: b returned no rows (it never has)\n") {
		t.Fatalf("an empty scan moves no cursor, and a source that returned a row is no longer named: from %s\n%s", w.from("a"), out)
	}
}

func TestWatchSourceThatNeverReturnedARowIsReadFromItsFirstRunWindowWhenItDoes(t *testing.T) {
	w := newWatchFixture(t)
	w.output["a"] = "[]"
	for day := 0; day < 7; day++ {
		w.at(day)
		w.scan()
	}
	w.at(7)
	w.output["a"] = rows(cell("x", 7, 1, 1))
	if out := w.scan(); w.from("a") != dayAt(0)+"T00:00:00Z" || !strings.Contains(out, "Coverage: complete; sources ok 2/2;") {
		t.Fatalf("seven empty scans read nothing, so the first rows are read from the first scan's window: from %s\n%s", w.from("a"), out)
	}
	w.at(8)
	if w.scan(); w.from("a") != dayAt(5)+"T00:00:00Z" {
		t.Fatalf("the scan that returned rows moves the cursor: from %s", w.from("a"))
	}
}

func TestWatchTicketAndIgnoreStandUnderKnownWithTheNewCountNeverAsRows(t *testing.T) {
	w := newWatchFixture(t)
	ticketed, ignored, fresh := watchID("a", "x"), watchID("a", "y"), watchID("a", "z")
	w.output["a"] = rows(cell("x", 0, 5, 1), cell("y", 0, 2, 1), cell("z", 0, 1, 1))
	w.scan()
	w.set("ticket=TAC-12", ticketed)
	w.set("ignore=expected on deploy", ignored)

	w.at(1)
	w.output["a"] = rows(cell("x", 0, 5, 1), cell("x", 1, 9, 1), cell("y", 1, 4, 1), cell("z", 0, 1, 1))
	out := w.scan()
	if tableRow(out, ticketed) != "" || tableRow(out, ignored) != "" || tableRow(out, fresh) == "" {
		t.Fatalf("a judged pattern is not a row, an unjudged one is:\n%s", out)
	}
	if !strings.Contains(out, "known, with events since their verdict: 2 (verdict, key, id, count)\n- ticket TAC-12 "+ticketed+" 9\n- ignore - "+ignored+" 4\n") {
		t.Fatalf("known lines carry the count since the verdict:\n%s", out)
	}
	if p := w.pattern(ignored); !strings.Contains(p, `"verdict":"ignore","reason":"expected on deploy"`) {
		t.Fatalf("pattern: %s", p)
	}

	w.set("clear", ticketed)
	if out := w.scan(); !strings.Contains(tableRow(out, ticketed), "| new |") {
		t.Fatalf("a cleared verdict is a new row again:\n%s", out)
	}
}

func TestWatchUnjudgedRowNotSeenInTheScannedDaysIsStillARow(t *testing.T) {
	w := newWatchFixture(t)
	w.at(-4)
	w.output["a"] = rows(cell("x", -8, 5, 2))
	w.scan()
	w.at(0)
	w.output["a"] = rows(cell("y", 0, 1, 1))
	if row := tableRow(w.scan(), watchID("a", "x")); !strings.Contains(row, "| new | a | Core | 0 | 0 | 0/7 | "+dayAt(-8)+" |") {
		t.Fatalf("carried until judged: %q", row)
	}
}

func TestWatchVerdictHidesUntilItsDateThenShowsOnlyWhenRecurring(t *testing.T) {
	for _, c := range []struct {
		name      string
		laterDays []int
		row       bool
	}{
		{"still recurring", []int{1, 2, 3}, true},
		{"seen once since", []int{3}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWatchFixture(t)
			id := watchID("a", "x")
			w.output["a"] = rows(cell("x", -2, 1, 1), cell("x", -1, 1, 1), cell("x", 0, 1, 1))
			w.scan()
			w.set("watch=3", id)
			if p := w.pattern(id); !strings.Contains(p, `"verdict":"watch","until":"`+dayAt(3)+`"`) {
				t.Fatalf("pattern: %s", p)
			}

			w.at(2)
			w.output["a"] = rows(cell("x", 0, 1, 1), cell("x", 1, 1, 1), cell("x", 2, 1, 1))
			if out := w.scan(); tableRow(out, id) != "" || !strings.Contains(out, "- watch - "+id+" 2\n") {
				t.Fatalf("hidden before its date, the two days since the verdict counted under known:\n%s", out)
			}

			w.at(3)
			var cells []map[string]any
			for _, d := range c.laterDays {
				cells = append(cells, cell("x", d, 1, 1))
			}
			w.output["a"] = rows(cells...)
			if row := tableRow(w.scan(), id); (row != "") != c.row || (c.row && !strings.Contains(row, "| recurring, watch |")) {
				t.Fatalf("row: %q", row)
			}
		})
	}
}

func TestWatchBareVerdictLastsTheProfilesWatchDays(t *testing.T) {
	w := newWatchFixture(t)
	id := watchID("a", "x")
	w.output["a"] = rows(cell("x", 0, 1, 1))
	w.scan()
	w.set("watch", id)
	if p := w.pattern(id); !strings.Contains(p, `"verdict":"watch","until":"`+dayAt(14)+`"`) {
		t.Fatalf("no watchDays in the profile: 14 days: %s", p)
	}
	w.profile("p", map[string]any{"watchDays": 5, "sources": []any{map[string]any{"name": "a", "run": "a"}}})
	w.set("watch", id)
	if p := w.pattern(id); !strings.Contains(p, `"verdict":"watch","until":"`+dayAt(5)+`"`) {
		t.Fatalf("the profile's watchDays: %s", p)
	}
}

func TestWatchRecurringNeedsMinDaysWithinTheWindow(t *testing.T) {
	for _, c := range []struct {
		name  string
		days  []int
		flags string
	}{
		{"2 of 7", []int{-6, 0}, "| new |"},
		{"3 of 7", []int{-6, -3, 0}, "| new, recurring |"},
		{"3 days, one outside the 7", []int{-7, -3, 0}, "| new |"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWatchFixture(t)
			var cells []map[string]any
			for _, d := range c.days {
				cells = append(cells, cell("x", d, 1, 1))
			}
			w.output["a"] = rows(cells...)
			if row := tableRow(w.scan(), watchID("a", "x")); !strings.Contains(row, c.flags) {
				t.Fatalf("row: %q", row)
			}
		})
	}
}

func TestWatchSpikeRaisesAJudgedPatternAgain(t *testing.T) {
	for _, c := range []struct {
		name    string
		earlier []int
		today   int
		spike   bool
	}{
		{"5 times the median and over minCount", []int{4, 4, 30, 4}, 20, true},
		{"5 times the median, under minCount", []int{2, 2, 2}, 19, false},
		{"over minCount, under 5 times the median", []int{10, 10, 10}, 49, false},
		{"an even number of earlier days", []int{4, 6}, 25, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWatchFixture(t)
			id := watchID("a", "x")
			w.at(-5)
			var cells []map[string]any
			for i, n := range c.earlier {
				cells = append(cells, cell("x", -12+i, n, 1))
			}
			w.output["a"] = rows(cells...)
			w.scan()
			w.set("ticket=TAC-7", id)

			w.at(0)
			w.output["a"] = rows(cell("x", 0, c.today, 1))
			out := w.scan()
			if row := tableRow(out, id); (row != "") != c.spike || (c.spike && !strings.Contains(row, "| spike, ticket TAC-7 |")) {
				t.Fatalf("row %q in\n%s", row, out)
			}
			if c.spike == strings.Contains(out, "- ticket TAC-7 "+id) {
				t.Fatalf("a spike is a row, anything else stays under known:\n%s", out)
			}
		})
	}
}

func TestWatchSpikeIsAcknowledgedByAVerdictAndRaisedAgainOnlyForALaterDay(t *testing.T) {
	w := newWatchFixture(t)
	id := watchID("a", "x")
	w.at(-5)
	w.output["a"] = rows(cell("x", -9, 4, 1), cell("x", -8, 4, 1))
	w.scan()
	w.set("ticket=TAC-7", id)

	w.at(0)
	w.output["a"] = rows(cell("x", 0, 40, 1))
	if out := w.scan(); !strings.Contains(tableRow(out, id), "| spike, ticket TAC-7 |") {
		t.Fatalf("the spike is a row on its day:\n%s", out)
	}
	w.set("ticket=TAC-7", id)
	for day := 1; day <= 3; day++ {
		w.at(day)
		if out := w.scan(); strings.Contains(out, id) {
			t.Fatalf("day %d: the judged spike is still in the window; it is no row and nothing came after the verdict to count:\n%s", day, out)
		}
	}

	w.output["a"] = rows(cell("x", 0, 40, 1), cell("x", 3, 60, 1))
	if out := w.scan(); !strings.Contains(tableRow(out, id), "| spike, ticket TAC-7 |") {
		t.Fatalf("a spike on a day after the verdict is a row again:\n%s", out)
	}

	w.set("clear", id)
	if p := w.pattern(id); strings.Contains(p, `"judged"`) {
		t.Fatalf("clear forgets the verdict day: %s", p)
	}
}

func TestWatchSpikeThatGrowsOnTheDayOfItsVerdictIsRaisedAgain(t *testing.T) {
	w := newWatchFixture(t)
	id := watchID("a", "x")
	w.at(-5)
	w.output["a"] = rows(cell("x", -9, 4, 1), cell("x", -8, 4, 1))
	w.scan()
	w.set("ticket=TAC-7", id)

	w.at(0)
	w.output["a"] = rows(cell("x", 0, 25, 1))
	if out := w.scan(); !strings.Contains(tableRow(out, id), "| spike, ticket TAC-7 |") {
		t.Fatalf("the spike is a row on its day:\n%s", out)
	}
	w.set("ticket=TAC-7", id)
	if p := w.pattern(id); !strings.Contains(p, `"judged":"`+dayAt(0)+`","judgedCount":25`) {
		t.Fatalf("the verdict keeps the count its day had: %s", p)
	}

	w.at(1)
	w.output["a"] = rows(cell("x", 0, 5000, 300))
	if out := w.scan(); !strings.Contains(tableRow(out, id), "| spike, ticket TAC-7 | a | Core | 5000 | 300 |") {
		t.Fatalf("the verdict saw 25 events of a day that ended with 5000:\n%s", out)
	}
	w.set("ticket=TAC-7", id)
	if out := w.scan(); strings.Contains(out, id) {
		t.Fatalf("a verdict on a later day acknowledges the whole day:\n%s", out)
	}

	w.set("clear", id)
	if p := w.pattern(id); strings.Contains(p, `"judgedCount"`) {
		t.Fatalf("clear forgets the count: %s", p)
	}
}

func TestWatchVerdictRecordedTheDayAfterTheScanAcknowledgesOnlyWhatTheScanStored(t *testing.T) {
	w := newWatchFixture(t)
	id := watchID("a", "x")
	w.at(-5)
	w.output["a"] = rows(cell("x", -9, 4, 1), cell("x", -8, 4, 1))
	w.scan()
	w.set("ticket=TAC-7", id)

	w.at(0)
	w.output["a"] = rows(cell("x", 0, 25, 1))
	if out := w.scan(); !strings.Contains(tableRow(out, id), "| spike, ticket TAC-7 |") {
		t.Fatalf("the spike is a row on its day:\n%s", out)
	}

	w.at(1)
	w.set("ticket=TAC-7", id)
	if p := w.pattern(id); !strings.Contains(p, `"judged":"`+dayAt(0)+`","judgedCount":25`) {
		t.Fatalf("the verdict keeps the newest stored day and its count, not the day it was recorded on: %s", p)
	}
	w.output["a"] = rows(cell("x", 0, 5000, 300))
	if out := w.scan(); !strings.Contains(tableRow(out, id), "| spike, ticket TAC-7 | a | Core | 5000 | 300 |") {
		t.Fatalf("the verdict saw 25 events of a day that ended with 5000:\n%s", out)
	}
}

func TestWatchDropsOldCellsAndPatternsWithoutCellsButKeepsTicketsAndIgnores(t *testing.T) {
	w := newWatchFixture(t)
	w.at(-40)
	w.output["a"] = rows(cell("unjudged", -40, 1, 1), cell("ticketed", -40, 1, 1), cell("watched", -40, 1, 1))
	w.scan()
	w.set("ticket=TAC-3", watchID("a", "ticketed"))
	w.set("watch", watchID("a", "watched"))
	w.at(0)
	w.output["a"] = rows(cell("other", 0, 1, 1))
	w.scan()
	if w.pattern(watchID("a", "unjudged")) != "" || w.pattern(watchID("a", "watched")) != "" {
		t.Fatalf("a pattern with no cells left goes:\n%s", w.patterns())
	}
	if p := w.pattern(watchID("a", "ticketed")); !strings.Contains(p, `"days":{},"verdict":"ticket","ticket":"TAC-3"`) {
		t.Fatalf("a ticket outlives its cells: %q", p)
	}
	w.set("ticket=TAC-3", watchID("a", "ticketed"))
	if p := w.pattern(watchID("a", "ticketed")); !strings.Contains(p, `"judged":"`+dayAt(0)+`"}`) {
		t.Fatalf("a verdict on a pattern with no cells is dated today: %q", p)
	}
}

func TestWatchScanNamesAMissingOrAmbiguousWatchEntry(t *testing.T) {
	w := newWatchFixture(t)
	w.profile("bare", nil)
	if _, err := runErr(w.root, "watch", "scan", "bare"); err == nil || !strings.Contains(err.Error(), filepath.Join(w.root, "_profiles", "bare.json")) || !strings.Contains(err.Error(), "cards/watch.md") {
		t.Fatalf("err: %v", err)
	}
	w.profile("q", map[string]any{"sources": []any{map[string]any{"name": "a", "run": "a"}}})
	if _, err := runErr(w.root, "watch", "scan"); err == nil || !strings.Contains(err.Error(), "name one: p, q") {
		t.Fatalf("err: %v", err)
	}
	w.profile("p", nil)
	w.profile("q", nil)
	if _, err := runErr(w.root, "watch", "scan"); err == nil || !strings.Contains(err.Error(), `no profile in `+filepath.Join(w.root, "_profiles")+` has a "watch" entry`) {
		t.Fatalf("err: %v", err)
	}
	for name, watch := range map[string]map[string]any{
		"no sources":        {},
		"a source no run":   {"sources": []any{map[string]any{"name": "a"}}},
		"a name as a path":  {"sources": []any{map[string]any{"name": "../a", "run": "x"}}},
		"a name used twice": {"sources": []any{map[string]any{"name": "a", "run": "x"}, map[string]any{"name": "a", "run": "y"}}},
	} {
		w.profile("p", watch)
		if _, err := runErr(w.root, "watch", "scan", "p"); err == nil || !strings.Contains(err.Error(), "p.json") {
			t.Errorf("%s: err %v", name, err)
		}
	}
	if len(w.scripts) != 0 {
		t.Fatalf("a refused scan runs nothing: %q", w.scripts)
	}
}

func TestWatchScanWithoutAProjectNamesAProfileThatDoesNotParse(t *testing.T) {
	w := newWatchFixture(t)
	path := filepath.Join(w.root, "_profiles", "p.json")
	if err := os.WriteFile(path, []byte(`{"project":"p","watch":{"sources":[]},}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runErr(w.root, "watch", "scan"); err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "invalid character") {
		t.Fatalf("a JSON error is not a missing watch entry: %v", err)
	}
}

func TestWatchSetRefusesAnUnknownIDOrVerdictAndWritesNothing(t *testing.T) {
	w := newWatchFixture(t)
	w.output["a"] = rows(cell("x", 0, 5, 1))
	w.scan()
	id, before := watchID("a", "x"), w.patterns()
	for _, args := range [][]string{
		{"ticket=TAC-1", id, "p-00000000"},
		{"fixed=yes", id},
		{"ticket=", id},
		{"ignore= ", id},
		{"watch=soon", id},
		{"ticket=TAC-1", "watch", id},
		{"ticket=TAC-1"},
		{id},
	} {
		if _, err := runErr(w.root, append([]string{"watch", "set", "p"}, args...)...); err == nil {
			t.Errorf("set %q must fail", args)
		}
	}
	if _, err := runErr(w.root, "watch", "set", "p", "ticket=TAC-1", id, "p-00000000"); err == nil || !strings.Contains(err.Error(), "no pattern p-00000000") {
		t.Fatalf("err: %v", err)
	}
	if after := w.patterns(); after != before {
		t.Fatalf("nothing is written:\n%s", after)
	}
	if _, err := runErr(w.root, "watch", "sweep"); err == nil || !strings.Contains(err.Error(), "usage: jplan watch scan") {
		t.Fatalf("err: %v", err)
	}
}

func TestWatchRunTaskSkipsTheQueueGateAndIsReusedWhileOpen(t *testing.T) {
	w := newWatchFixture(t)
	for i := 0; i < 11; i++ {
		putTask(t, w.root, "w"+strconv.Itoa(i), map[string]any{"status": "waiting"})
	}
	if _, err := runErr(w.root, "new", "p", "refused"); err == nil || !strings.Contains(err.Error(), "more than queueLimit 10") {
		t.Fatalf("the queue gate is in force: %v", err)
	}
	w.scan()
	first, err := find(w.root, "watch-"+dayAt(0))
	if err != nil || first.s("type") != "investigate" || first.s("stage") != "watch" || first.s("track") != "watch" || first.s("status") != "active" || len(taskEvents(first)) != 0 {
		t.Fatalf("task: %v %+v", err, first.m)
	}

	pp(t, w.root, "set", first.s("id"), "status=waiting", `next=approve watch drafts`)
	w.at(1)
	if out := w.scan(); !strings.HasPrefix(out, "Ledger: p/watch-"+dayAt(0)+" ") {
		t.Fatalf("an open run is reused:\n%s", out)
	}
	if _, err := find(w.root, "watch-"+dayAt(1)); err == nil {
		t.Fatal("no second task while a run is open")
	}

	pp(t, w.root, "set", first.s("id"), "status=done")
	w.at(0)
	if out := w.scan(); !strings.HasPrefix(out, "Ledger: p/watch-"+dayAt(0)+"-2 ") {
		t.Fatalf("a closed run is not reused and its name is taken:\n%s", out)
	}
}

func TestWatchDoesNotAdoptATaskNamedLikeARunWithoutTheTrack(t *testing.T) {
	w := newWatchFixture(t)
	putTask(t, w.root, "watch-"+dayAt(0), nil)
	if out := w.scan(); !strings.HasPrefix(out, "Ledger: p/watch-"+dayAt(0)+"-2 ") {
		t.Fatalf("scan output:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(w.root, "p", "watch-"+dayAt(0), "worklist.md")); err == nil {
		t.Fatal("the other task is left alone")
	}
}

func TestRecentTasksSkipAQuietWatchRunAndKeepOneWithAnEvent(t *testing.T) {
	root := t.TempDir()
	putTask(t, root, "quiet", map[string]any{"track": "watch", "updated": ago(0)})
	putTask(t, root, "loud", map[string]any{"track": "watch", "updated": ago(1), "events": events("correction", 1)})
	putTask(t, root, "plain", map[string]any{"updated": ago(2)})
	tasks, err := loadAll(root)
	if err != nil {
		t.Fatal(err)
	}
	ids := func(list []task) string {
		var out []string
		for _, x := range list {
			out = append(out, x.s("id"))
		}
		return strings.Join(out, ",")
	}
	if got := ids(recentTasks(tasks, 20)); got != "loud,plain" {
		t.Fatalf("recent: %s", got)
	}
	if got := ids(recentTasks(tasks, 1)); got != "loud" {
		t.Fatalf("a quiet run takes no place in the window: %s", got)
	}
}

func TestWatchPreflightFailurePrintsTheFixAndCreatesNoTask(t *testing.T) {
	w := newWatchFixture(t)
	w.exit["preflight"] = 1
	out, err := runErr(w.root, "watch", "scan", "p")
	if exitCode(t, err) != 1 || !strings.Contains(err.Error(), "token expired") || strings.Contains(err.Error(), "second line") || out != "sign in again\n" {
		t.Fatalf("out %q, err %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(w.root, "p")); err == nil {
		t.Fatal("a failed preflight creates no task")
	}
	runs := readWatchRuns(filepath.Join(w.root, "_watch", "p"))
	if len(runs) != 1 || runs[0].Preflight || len(runs[0].Sources) != 0 || len(w.scripts) != 1 {
		t.Fatalf("runs %+v, scripts %q", runs, w.scripts)
	}

	w.exit["preflight"] = 0
	if out := w.scan(); !strings.Contains(out, "last ok scan: never") || w.from("a") != dayAt(-7)+"T00:00:00Z" {
		t.Fatalf("a failed preflight is no scan:\n%s", out)
	}
}
