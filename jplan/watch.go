package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	watchTimeout  = 5 * time.Minute
	watchKeepDays = 35
	watchTotalSig = "*total"
	watchUsage    = `usage: jplan watch scan [<project>] [cap=<days>] | jplan watch set <project> ticket=<KEY>|ignore="<reason>"|watch[=<days>]|clear <id>...`
)

var watchRun = runCheck

type watchSource struct {
	Name     string `json:"name"`
	Affected string `json:"affected"`
	Run      string `json:"run"`
}

type watchConfig struct {
	Preflight struct {
		Run string `json:"run"`
		Fix string `json:"fix"`
	} `json:"preflight"`
	Sources      []watchSource `json:"sources"`
	FirstRunDays int           `json:"firstRunDays"`
	OverlapDays  int           `json:"overlapDays"`
	CapDays      int           `json:"capDays"`
	WatchDays    int           `json:"watchDays"`
	capLifted    bool
	Classes      struct {
		Bad struct {
			Affected int `json:"affected"`
			Count    int `json:"count"`
		} `json:"bad"`
		Improve struct {
			MinDays    int `json:"minDays"`
			WithinDays int `json:"withinDays"`
		} `json:"improve"`
		Spike struct {
			Factor   float64 `json:"factor"`
			MinCount int     `json:"minCount"`
		} `json:"spike"`
	} `json:"classes"`
}

type watchSourceRun struct {
	Name         string `json:"name"`
	OK           bool   `json:"ok"`
	From         string `json:"from"`
	Gap          string `json:"gap,omitempty"`
	Rows         int    `json:"rows,omitempty"`
	Events       int    `json:"events,omitempty"`
	Unattributed int    `json:"unattributed,omitempty"`
	Skipped      int    `json:"skipped,omitempty"`
	Out          string `json:"out,omitempty"`
	Error        string `json:"error,omitempty"`
	patterns     int
}

type watchRunLine struct {
	At        string           `json:"at"`
	Task      string           `json:"task,omitempty"`
	Preflight bool             `json:"preflight"`
	Sources   []watchSourceRun `json:"sources,omitempty"`
}

type watchCell struct {
	Count    int `json:"count"`
	Affected int `json:"affected"`
}

type watchPattern struct {
	ID      string               `json:"id"`
	Source  string               `json:"source"`
	Sig     string               `json:"sig"`
	Service string               `json:"service,omitempty"`
	Title   string               `json:"title,omitempty"`
	First   string               `json:"first"`
	Days    map[string]watchCell `json:"days"`
	Verdict string               `json:"verdict,omitempty"`
	Ticket  string               `json:"ticket,omitempty"`
	Reason  string               `json:"reason,omitempty"`
	Until   string               `json:"until,omitempty"`
	Judged  string               `json:"judged,omitempty"`
	// A verdict acknowledges what the last scan stored, not the day it is recorded on: the newest day and the count it had then, so the rest of that day can still spike.
	JudgedCount int `json:"judgedCount,omitempty"`
}

type watchRow struct {
	sig, day, service, title string
	count, affected          int
}

type watchVerdict struct {
	kind, ticket, reason string
	days                 int
}

type worklistRow struct {
	p                     *watchPattern
	flags                 []string
	count, affected, days int
	last                  string
}

func cmdWatch(root string, pos []string, kv map[string]string, out io.Writer) error {
	if len(pos) > 0 && pos[0] == "scan" {
		return watchScan(root, pos[1:], kv, out)
	}
	if len(pos) > 0 && pos[0] == "set" {
		return watchSet(root, pos[1:], kv, out)
	}
	return errors.New(watchUsage)
}

func watchDir(root, project string) string { return filepath.Join(root, "_watch", project) }

func utcDay(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func watchKey(source, sig string) string { return source + "\x00" + sig }

func watchID(source, sig string) string {
	sum := sha256.Sum256([]byte(source + "|" + sig))
	return "p-" + hex.EncodeToString(sum[:4])
}

// firstFree returns base, or base-2, base-3 and so on: the first name that is not taken.
func firstFree(base string, taken func(string) bool) string {
	name := base
	for n := 2; taken(name); n++ {
		name = fmt.Sprintf("%s-%d", base, n)
	}
	return name
}

func watchProject(root string, pos []string) (string, error) {
	if len(pos) > 1 {
		return "", errors.New(watchUsage)
	}
	if len(pos) == 1 {
		return pos[0], nil
	}
	files, _ := filepath.Glob(filepath.Join(root, "_profiles", "*.json"))
	var names []string
	for _, path := range files {
		var p profile
		if err := readJSON(path, &p); err != nil {
			return "", err
		}
		if len(p.Watch) > 0 {
			names = append(names, strings.TrimSuffix(filepath.Base(path), ".json"))
		}
	}
	switch len(names) {
	case 0:
		return "", fmt.Errorf(`no profile in %s has a "watch" entry; add one (shape: "_watch" in _template.json, track: cards/watch.md of the jflow skill)`, filepath.Join(root, "_profiles"))
	case 1:
		return names[0], nil
	}
	return "", fmt.Errorf("several profiles have a watch entry; name one: %s", strings.Join(names, ", "))
}

func loadWatch(root, project string) (watchConfig, error) {
	cfg := watchConfig{FirstRunDays: 7, OverlapDays: 2, CapDays: 14, WatchDays: 14}
	cfg.Classes.Improve.MinDays, cfg.Classes.Improve.WithinDays = 3, 7
	cfg.Classes.Spike.Factor, cfg.Classes.Spike.MinCount = 5, 20
	if !plainRepo.MatchString(project) || strings.HasPrefix(project, "_") || strings.HasPrefix(project, ".") {
		return cfg, fmt.Errorf("project %q is not a plain folder name", project)
	}
	p, err := loadProfile(root, project)
	if err != nil {
		return cfg, err
	}
	if len(p.Watch) == 0 {
		return cfg, fmt.Errorf(`%s has no "watch" entry; add one (shape: "_watch" in _template.json, track: cards/watch.md of the jflow skill)`, p.path)
	}
	if err := json.Unmarshal(p.Watch, &cfg); err != nil {
		return cfg, fmt.Errorf("%s: watch: %w", p.path, err)
	}
	if len(cfg.Sources) == 0 {
		return cfg, fmt.Errorf("%s: watch has no sources", p.path)
	}
	seen := map[string]bool{}
	for _, s := range cfg.Sources {
		if !jobName.MatchString(s.Name) || s.Run == "" || seen[s.Name] {
			return cfg, fmt.Errorf("%s: every watch source needs its own name of lower-case letters, digits and hyphens, and a run command (source %q)", p.path, s.Name)
		}
		seen[s.Name] = true
	}
	return cfg, nil
}

func watchCap(kv map[string]string, cfg *watchConfig) error {
	v, ok := kv["cap"]
	if !ok {
		return nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return fmt.Errorf("cap=%q is not a positive number of days", v)
	}
	cfg.CapDays, cfg.capLifted = n, true
	return nil
}

func watchScan(root string, pos []string, kv map[string]string, out io.Writer) error {
	project, err := watchProject(root, pos)
	if err != nil {
		return err
	}
	cfg, err := loadWatch(root, project)
	if err != nil {
		return err
	}
	if err := watchCap(kv, &cfg); err != nil {
		return err
	}
	dir := watchDir(root, project)
	if err := watchPreflight(root, dir, cfg, out); err != nil {
		return err
	}
	t, err := watchTask(root, project)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(t.dir, "scratch"), 0o755); err != nil {
		return err
	}
	earlier := readWatchRuns(dir)
	line := watchRunLine{At: now().UTC().Format(time.RFC3339), Task: taskKey(t), Preflight: true}
	rows := map[string][]watchRow{}
	for _, s := range cfg.Sources {
		from, gap := watchWindow(cfg, earlier, s.Name, utcDay(now()))
		run, found := scanWatchSource(root, t, s, watchSourceRun{Name: s.Name, From: from.Format(dayLayout), Gap: gap})
		line.Sources = append(line.Sources, failWhenEmptyAfterEvents(earlier, run))
		rows[s.Name] = found
	}
	patterns, err := storeWatchScan(root, dir, line, rows)
	if err != nil {
		return err
	}
	text := worklistHead(cfg, earlier, line) + "ids and signatures: " + filepath.Join(dir, "patterns.jsonl") + "\n\n" + worklistBody(cfg, line, patterns)
	if err := os.WriteFile(filepath.Join(t.dir, "worklist.md"), []byte(text), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(out, "Ledger: %s - %s\n%s", taskKey(t), t.dir, text)
	return nil
}

func watchPreflight(root, dir string, cfg watchConfig, out io.Writer) error {
	if cfg.Preflight.Run == "" {
		return nil
	}
	output, code := watchRun(root, watchTimeout, cfg.Preflight.Run)
	if code == 0 {
		return nil
	}
	fmt.Fprintln(out, cfg.Preflight.Fix)
	line := watchRunLine{At: now().UTC().Format(time.RFC3339)}
	if err := withLock(root, func() error { return appendWatchRun(dir, line) }); err != nil {
		return err
	}
	return exitError{code: 1, msg: fmt.Sprintf("watch preflight failed (exit %d): %s", code, watchFailure(output))}
}

func watchFailure(output []byte) string {
	return plainText(firstLine(output, errors.New("no output")), 200)
}

func watchTask(root, project string) (task, error) {
	tasks, err := loadAll(root)
	if err != nil {
		return task{}, err
	}
	for _, t := range tasks {
		if t.s("project") == project && t.s("track") == "watch" && t.open() {
			return t, nil
		}
	}
	id := firstFree("watch-"+now().Format(dayLayout), func(id string) bool {
		return pathExists(filepath.Join(root, project, id, "task.json"))
	})
	t := task{dir: filepath.Join(root, project, id), m: map[string]any{
		"id": id, "project": project, "title": id, "type": "investigate", "status": "active", "stage": "watch", "track": "watch", "created": stamp(),
	}}
	return t, createLedgerTask(root, t, nil, io.Discard)
}

func readWatchRuns(dir string) []watchRunLine {
	data, err := os.ReadFile(filepath.Join(dir, "runs.jsonl"))
	if err != nil {
		return nil
	}
	var runs []watchRunLine
	for _, line := range strings.Split(string(data), "\n") {
		var run watchRunLine
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &run) == nil && run.At != "" {
			runs = append(runs, run)
		}
	}
	return runs
}

func appendWatchRun(dir string, run watchRunLine) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	line, err := json.Marshal(run)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "runs.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}

// A scan with no rows read nothing: the window of a source that never returned a row stays at firstRunDays.
func lastOKScan(runs []watchRunLine, source string) (at time.Time, run watchSourceRun, ok bool) {
	for i := len(runs) - 1; i >= 0; i-- {
		for _, s := range runs[i].Sources {
			if at, ok := parseTime(runs[i].At); ok && s.Name == source && s.OK && s.Rows > 0 {
				return at, s, true
			}
		}
	}
	return time.Time{}, watchSourceRun{}, false
}

// A scanned day overwrites its cells, so the overlap is read again without counting twice.
func watchWindow(cfg watchConfig, runs []watchRunLine, source string, today time.Time) (from time.Time, gap string) {
	from = today.AddDate(0, 0, -cfg.FirstRunDays)
	if last, run, ok := lastOKScan(runs, source); ok {
		from = utcDay(last).AddDate(0, 0, -cfg.OverlapDays)
		gap = run.Gap
	}
	// A capped scan is itself ok and moves the cursor: its gap goes from run to run until cap= reads it.
	unread := from
	skippedFrom, _, _ := strings.Cut(gap, "..")
	if start, err := time.Parse(dayLayout, skippedFrom); err == nil {
		unread = start
	}
	if cfg.capLifted {
		from, gap = unread, ""
	}
	if floor := today.AddDate(0, 0, -cfg.CapDays); from.Before(floor) {
		gap = unread.Format(dayLayout) + ".." + floor.AddDate(0, 0, -1).Format(dayLayout)
		from = floor
	}
	return from, gap
}

func scanWatchSource(root string, t task, s watchSource, run watchSourceRun) (watchSourceRun, []watchRow) {
	scratch := filepath.Join(t.dir, "scratch")
	// A new name each run: a source that writes nothing must not pass on an older run's file.
	name := firstFree(s.Name+"-"+now().UTC().Format("20060102T150405Z"), func(name string) bool {
		return pathExists(filepath.Join(scratch, name+".json"))
	}) + ".json"
	script := strings.NewReplacer("{from}", run.From+"T00:00:00Z", "{out}", filepath.Join(scratch, name), "{profiles}", filepath.Join(root, "_profiles")).Replace(s.Run)
	output, code := watchRun(t.dir, watchTimeout, script)
	if code != 0 {
		run.Error = fmt.Sprintf("exit %d: %s", code, watchFailure(output))
		return run, nil
	}
	data, err := os.ReadFile(filepath.Join(scratch, name))
	if err != nil {
		run.Error = "the command wrote no {out} file"
		return run, nil
	}
	rows, totals, skipped, err := parseWatchRows(data)
	if err != nil {
		run.Error = "the {out} file " + err.Error()
		return run, nil
	}
	run.OK, run.Rows, run.Skipped, run.Out = true, len(rows), skipped, "scratch/"+name
	counted := map[string]int{}
	sigs := map[string]bool{}
	for _, r := range rows {
		run.Events += r.count
		counted[r.day] += r.count
		sigs[r.sig] = true
	}
	run.patterns = len(sigs)
	for day, total := range totals {
		run.Unattributed += max(0, total-counted[day])
	}
	return run, rows
}

// parseWatchRows reads a source's output: cells, the control total per day, and how many rows it could not place.
func parseWatchRows(data []byte) (rows []watchRow, totals map[string]int, skipped int, err error) {
	var raw []map[string]any
	if json.Unmarshal(bytes.TrimPrefix(data, utf8BOM), &raw) != nil || raw == nil {
		return nil, nil, 0, errors.New("is not a JSON array")
	}
	totals = map[string]int{}
	for _, r := range raw {
		sig, _ := r["sig"].(string)
		day := rowDay(r["day"])
		count, ok := rowInt(r["count"])
		if sig == "" || day == "" || !ok || count <= 0 {
			skipped++
			continue
		}
		if sig == watchTotalSig {
			totals[day] += count
			continue
		}
		affected, _ := rowInt(r["affected"])
		service, _ := r["service"].(string)
		title, _ := r["title"].(string)
		rows = append(rows, watchRow{sig: sig, day: day, service: service, title: title, count: count, affected: affected})
	}
	return rows, totals, skipped, nil
}

func rowDay(v any) string {
	s, _ := v.(string)
	if len(s) < len(dayLayout) {
		return ""
	}
	if _, err := time.Parse(dayLayout, s[:len(dayLayout)]); err != nil {
		return ""
	}
	return s[:len(dayLayout)]
}

// az prints every number as a string.
func rowInt(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return int(f), err == nil
	}
	return 0, false
}

func storeWatchScan(root, dir string, line watchRunLine, rows map[string][]watchRow) (map[string]*watchPattern, error) {
	var patterns map[string]*watchPattern
	err := withLock(root, func() error {
		var err error
		if patterns, err = loadWatchPatterns(dir); err != nil {
			return err
		}
		for _, run := range line.Sources {
			if run.OK {
				replaceWatchCells(patterns, run.Name, run.From, rows[run.Name])
			}
		}
		trimWatchPatterns(patterns, utcDay(now()))
		if err := writeWatchPatterns(dir, patterns); err != nil {
			return err
		}
		return appendWatchRun(dir, line)
	})
	return patterns, err
}

func loadWatchPatterns(dir string) (map[string]*watchPattern, error) {
	patterns := map[string]*watchPattern{}
	path := filepath.Join(dir, "patterns.jsonl")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return patterns, nil
	}
	if err != nil {
		return nil, err
	}
	for i, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		p := &watchPattern{}
		// A line that does not parse stops the command: skipping it would drop its verdict at the next write.
		if err := json.Unmarshal([]byte(line), p); err != nil {
			return nil, fmt.Errorf("%s line %d: %w", path, i+1, err)
		}
		if p.Days == nil {
			p.Days = map[string]watchCell{}
		}
		patterns[watchKey(p.Source, p.Sig)] = p
	}
	return patterns, nil
}

func writeWatchPatterns(dir string, patterns map[string]*watchPattern) error {
	keys := make([]string, 0, len(patterns))
	for key := range patterns {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	for _, key := range keys {
		if err := enc.Encode(patterns[key]); err != nil {
			return err
		}
	}
	return writeFileAtomic(filepath.Join(dir, "patterns.jsonl"), b.Bytes())
}

func replaceWatchCells(patterns map[string]*watchPattern, source, from string, rows []watchRow) {
	for _, p := range patterns {
		if p.Source != source {
			continue
		}
		for day := range p.Days {
			if day >= from {
				delete(p.Days, day)
			}
		}
	}
	for _, r := range rows {
		key := watchKey(source, r.sig)
		p := patterns[key]
		if p == nil {
			p = &watchPattern{ID: watchID(source, r.sig), Source: source, Sig: r.sig, First: r.day, Days: map[string]watchCell{}}
			patterns[key] = p
		}
		p.First = min(p.First, r.day)
		if r.service != "" {
			p.Service = r.service
		}
		if r.title != "" {
			p.Title = r.title
		}
		cell := p.Days[r.day]
		p.Days[r.day] = watchCell{Count: cell.Count + r.count, Affected: max(cell.Affected, r.affected)}
	}
}

func trimWatchPatterns(patterns map[string]*watchPattern, today time.Time) {
	oldest := today.AddDate(0, 0, -watchKeepDays).Format(dayLayout)
	for key, p := range patterns {
		for day := range p.Days {
			if day < oldest {
				delete(p.Days, day)
			}
		}
		if len(p.Days) == 0 && p.Verdict != "ticket" && p.Verdict != "ignore" {
			delete(patterns, key)
		}
	}
}

func (p *watchPattern) daysWithEvents(today time.Time, within int) int {
	n := 0
	for i := 0; i < within; i++ {
		if _, ok := p.Days[today.AddDate(0, 0, -i).Format(dayLayout)]; ok {
			n++
		}
	}
	return n
}

// A verdict acknowledges the days before its judged day and the count that day had then: the overlap must not raise the same spike again.
func (p *watchPattern) acknowledged(day string, cell watchCell) bool {
	return day < p.Judged || day == p.Judged && cell.Count <= p.JudgedCount
}

// A row's numbers must not depend on the scan that prints them: a rescan on an open run keeps what the gate showed.
func (p *watchPattern) counted(day string, cell watchCell, unjudgedFrom string) bool {
	if p.Verdict == "" {
		return day >= unjudgedFrom
	}
	return !p.acknowledged(day, cell)
}

// The baseline is the median of the days before the scanned ones, so one earlier burst does not hide the next.
func (p *watchPattern) spike(cfg watchConfig, since string) bool {
	highest := 0
	var earlier []int
	for day, cell := range p.Days {
		switch {
		case day < since:
			earlier = append(earlier, cell.Count)
		case !p.acknowledged(day, cell):
			highest = max(highest, cell.Count)
		}
	}
	if len(earlier) == 0 || highest < cfg.Classes.Spike.MinCount {
		return false
	}
	sort.Ints(earlier)
	mid := len(earlier) / 2
	median := float64(earlier[mid])
	if len(earlier)%2 == 0 {
		median = float64(earlier[mid-1]+earlier[mid]) / 2
	}
	return float64(highest) >= cfg.Classes.Spike.Factor*median
}

func (p *watchPattern) verdictLabel() string {
	if p.Verdict == "ticket" {
		return "ticket " + p.Ticket
	}
	return p.Verdict
}

func (p *watchPattern) flags(cfg watchConfig, since string, today time.Time) []string {
	var flags []string
	recurring := p.daysWithEvents(today, cfg.Classes.Improve.WithinDays) >= cfg.Classes.Improve.MinDays
	switch {
	case p.Verdict == "":
		flags = append(flags, "new")
		if recurring {
			flags = append(flags, "recurring")
		}
	case p.Verdict == "watch" && p.Until <= today.Format(dayLayout) && recurring:
		flags = append(flags, "recurring")
	}
	if p.spike(cfg, since) {
		flags = append(flags, "spike")
	}
	if len(flags) > 0 && p.Verdict != "" {
		flags = append(flags, p.verdictLabel())
	}
	return flags
}

func firstRunFrom(cfg watchConfig, today time.Time) string {
	return today.AddDate(0, 0, -cfg.FirstRunDays).Format(dayLayout)
}

func (cfg watchConfig) hasBadNumbers() bool {
	return cfg.Classes.Bad.Affected > 0 || cfg.Classes.Bad.Count > 0
}

// Quiet is a numeric filter, not a verdict: the pattern stays unjudged and becomes a row when it crosses a number.
func (r worklistRow) quiet(cfg watchConfig) bool {
	bad := cfg.Classes.Bad
	onlyNew := len(r.flags) == 1 && r.flags[0] == "new"
	underCount := bad.Count == 0 || r.count < bad.Count
	underAffected := bad.Affected == 0 || r.affected < bad.Affected
	return cfg.hasBadNumbers() && onlyNew && underCount && underAffected
}

func worklistRows(cfg watchConfig, patterns map[string]*watchPattern, from map[string]string, today time.Time) (rows, quiet, known []worklistRow) {
	unjudgedFrom := firstRunFrom(cfg, today)
	for _, p := range patterns {
		since, scanned := from[p.Source]
		if !scanned {
			continue
		}
		row := worklistRow{p: p, days: p.daysWithEvents(today, cfg.Classes.Improve.WithinDays)}
		for day, cell := range p.Days {
			row.last = max(row.last, day)
			if p.counted(day, cell, unjudgedFrom) {
				row.count += cell.Count
				row.affected = max(row.affected, cell.Affected)
			}
		}
		row.flags = p.flags(cfg, since, today)
		switch {
		case row.quiet(cfg):
			quiet = append(quiet, row)
		case len(row.flags) > 0:
			rows = append(rows, row)
		case row.count > 0:
			known = append(known, row)
		}
	}
	for _, list := range [][]worklistRow{rows, quiet, known} {
		sort.Slice(list, func(i, j int) bool { return list[i].worseThan(list[j]) })
	}
	return rows, quiet, known
}

func (r worklistRow) worseThan(o worklistRow) bool {
	if r.affected != o.affected {
		return r.affected > o.affected
	}
	if r.count != o.count {
		return r.count > o.count
	}
	return watchKey(r.p.Source, r.p.Sig) < watchKey(o.p.Source, o.p.Sig)
}

func hadWatchEvents(runs []watchRunLine, source string) bool {
	for _, run := range runs {
		for _, s := range run.Sources {
			if s.Name == source && s.Events > 0 {
				return true
			}
		}
	}
	return false
}

// An empty result has no control total: a renamed role or stopped ingestion would pass as a quiet day and replace the stored cells.
func failWhenEmptyAfterEvents(earlier []watchRunLine, run watchSourceRun) watchSourceRun {
	if run.OK && run.Rows == 0 && hadWatchEvents(earlier, run.Name) {
		run.OK, run.Error = false, "returned no rows (it had events before)"
	}
	return run
}

func notScanned(run watchSourceRun) []string {
	if !run.OK {
		return []string{run.Name + " (failed)"}
	}
	var missing []string
	if run.Gap != "" {
		missing = append(missing, fmt.Sprintf("%s %s (over capDays; scan again with cap=<days> to read it)", run.Name, run.Gap))
	}
	// An ok run with no rows never had events: a role filter or workspace that matches nothing must not pass as complete.
	if run.Rows == 0 {
		missing = append(missing, run.Name+" returned no rows (it never has)")
	}
	if run.Unattributed > 0 {
		missing = append(missing, fmt.Sprintf("%s unattributed=%d", run.Name, run.Unattributed))
	}
	if run.Skipped > 0 {
		missing = append(missing, fmt.Sprintf("%s rows skipped=%d", run.Name, run.Skipped))
	}
	return missing
}

func coverageLine(line watchRunLine, today string) string {
	ok, first := 0, ""
	var missing []string
	for _, run := range line.Sources {
		missing = append(missing, notScanned(run)...)
		if !run.OK {
			continue
		}
		ok++
		if first == "" || run.From < first {
			first = run.From
		}
	}
	state, days, rest := "complete", "none", "nothing"
	if len(missing) > 0 {
		state, rest = "partial", strings.Join(missing, "; ")
	}
	if first != "" {
		days = first + ".." + today + " (today partial)"
	}
	return fmt.Sprintf("Coverage: %s; sources ok %d/%d; days %s; not scanned: %s", state, ok, len(line.Sources), days, rest)
}

func lastOKLine(cfg watchConfig, earlier []watchRunLine, today time.Time) string {
	var oldest time.Time
	for _, s := range cfg.Sources {
		last, _, ok := lastOKScan(earlier, s.Name)
		if !ok {
			return "last ok scan: never (for at least one source)"
		}
		if oldest.IsZero() || last.Before(oldest) {
			oldest = last
		}
	}
	return fmt.Sprintf("last ok scan: %s, %d days ago", oldest.UTC().Format(time.RFC3339), int(today.Sub(utcDay(oldest)).Hours()/24))
}

func sourceLine(run watchSourceRun, affected string) string {
	if !run.OK {
		return fmt.Sprintf("- %s: failed, from %s, %s; rescanned next time", run.Name, run.From, run.Error)
	}
	line := fmt.Sprintf("- %s: ok, from %s, %d day rows, %d patterns, %d events", run.Name, run.From, run.Rows, run.patterns, run.Events)
	if affected != "" {
		line += ", affected = " + plainText(affected, 40)
	}
	if run.Unattributed > 0 {
		line += fmt.Sprintf(", unattributed=%d", run.Unattributed)
	}
	return line + ", " + run.Out
}

func worklistHead(cfg watchConfig, earlier []watchRunLine, line watchRunLine) string {
	today := utcDay(now())
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n%s\n", coverageLine(line, today.Format(dayLayout)), lastOKLine(cfg, earlier, today))
	for i, run := range line.Sources {
		b.WriteString(sourceLine(run, cfg.Sources[i].Affected) + "\n")
	}
	return b.String()
}

func worklistBody(cfg watchConfig, line watchRunLine, patterns map[string]*watchPattern) string {
	from := map[string]string{}
	for _, run := range line.Sources {
		from[run.Name] = run.From
	}
	today := utcDay(now())
	rows, quiet, known := worklistRows(cfg, patterns, from, today)
	return rowsToJudge(cfg, rows, today) + quietList(cfg, quiet) + knownList(known)
}

func rowsToJudge(cfg watchConfig, rows []worklistRow, today time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "rows to judge: %d\n", len(rows))
	if len(rows) == 0 {
		return b.String()
	}
	within := cfg.Classes.Improve.WithinDays
	b.WriteString("| id | flags | source | service | count | affected (peak day) | days | first | last | title |\n|---|---|---|---|---|---|---|---|---|---|\n")
	for _, r := range rows {
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %d | %d | %d/%d | %s | %s | %s |\n", r.p.ID, strings.Join(r.flags, ", "), r.p.Source, plainText(r.p.Service, 40),
			r.count, r.affected, r.days, within, r.p.First, r.last, plainText(r.p.Title, 100))
	}
	fmt.Fprintf(&b, "\ncount: events after the pattern's verdict, or since %s when it has none; affected (peak day): the highest day's reach among those days, not a total over them; "+
		"days n/%d: days with events in the last %d, today included; first: the first sighting; last: the newest day with events\n", firstRunFrom(cfg, today), within, within)
	return b.String()
}

func quietList(cfg watchConfig, quiet []worklistRow) string {
	if !cfg.hasBadNumbers() {
		return ""
	}
	events := 0
	var lines strings.Builder
	for _, r := range quiet {
		events += r.count
		fmt.Fprintf(&lines, "- %s %d %d %s %s\n", r.p.ID, r.count, r.affected, plainText(r.p.Service, 40), plainText(r.p.Title, 80))
	}
	return fmt.Sprintf("\nquiet: %d patterns, %d events, under every threshold; not classified (id, count, affected, service, title)\n%s", len(quiet), events, lines.String())
}

func knownList(known []worklistRow) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\nknown, with events since their verdict: %d (verdict, key, id, count)\n", len(known))
	for _, r := range known {
		key := "-"
		if r.p.Ticket != "" {
			key = r.p.Ticket
		}
		fmt.Fprintf(&b, "- %s %s %s %d\n", r.p.Verdict, key, r.p.ID, r.count)
	}
	return b.String()
}

func parseWatchVerdict(words []string, kv map[string]string) (watchVerdict, []string, error) {
	var kinds, ids []string
	for kind := range kv {
		kinds = append(kinds, kind)
	}
	for _, w := range words {
		if w == "watch" || w == "clear" {
			kinds = append(kinds, w)
		} else {
			ids = append(ids, w)
		}
	}
	if len(kinds) != 1 || len(ids) == 0 {
		return watchVerdict{}, nil, errors.New(watchUsage)
	}
	v := watchVerdict{kind: kinds[0]}
	value := strings.TrimSpace(kv[v.kind])
	switch v.kind {
	case "ticket":
		v.ticket = plainText(value, 40)
	case "ignore":
		v.reason = plainText(value, 200)
	case "watch":
		if value != "" {
			days, err := strconv.Atoi(value)
			if err != nil || days < 1 {
				return v, nil, fmt.Errorf("watch=%q is not a positive number of days", value)
			}
			v.days = days
		}
	case "clear":
	default:
		return v, nil, fmt.Errorf("unknown verdict %q; %s", v.kind, watchUsage)
	}
	if (v.kind == "ticket" || v.kind == "ignore") && v.ticket+v.reason == "" {
		return v, nil, fmt.Errorf("%s needs a value; %s", v.kind, watchUsage)
	}
	return v, ids, nil
}

func (p *watchPattern) judge(v watchVerdict, today time.Time) {
	p.Verdict, p.Ticket, p.Reason, p.Until, p.Judged = v.kind, v.ticket, v.reason, "", ""
	for day := range p.Days {
		p.Judged = max(p.Judged, day)
	}
	if p.Judged == "" {
		p.Judged = today.Format(dayLayout)
	}
	p.JudgedCount = p.Days[p.Judged].Count
	switch v.kind {
	case "watch":
		p.Until = today.AddDate(0, 0, v.days).Format(dayLayout)
	case "clear":
		p.Verdict, p.Judged, p.JudgedCount = "", "", 0
	}
}

func watchSet(root string, pos []string, kv map[string]string, out io.Writer) error {
	if len(pos) < 2 {
		return errors.New(watchUsage)
	}
	v, ids, err := parseWatchVerdict(pos[1:], kv)
	if err != nil {
		return err
	}
	cfg, err := loadWatch(root, pos[0])
	if err != nil {
		return err
	}
	if v.days == 0 {
		v.days = cfg.WatchDays
	}
	dir := watchDir(root, pos[0])
	return withLock(root, func() error {
		patterns, err := loadWatchPatterns(dir)
		if err != nil {
			return err
		}
		byID := map[string][]*watchPattern{}
		for _, p := range patterns {
			byID[p.ID] = append(byID[p.ID], p)
		}
		for _, id := range ids {
			if len(byID[id]) == 0 {
				return fmt.Errorf("no pattern %s in %s; nothing written", id, filepath.Join(dir, "patterns.jsonl"))
			}
		}
		for _, id := range ids {
			for _, p := range byID[id] {
				p.judge(v, utcDay(now()))
				fmt.Fprintln(out, strings.Join(strings.Fields(id+" "+v.kind+" "+v.ticket+" "+p.Until), " "))
			}
		}
		return writeWatchPatterns(dir, patterns)
	})
}
