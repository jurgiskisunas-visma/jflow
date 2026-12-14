package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

const (
	healthDays      = 14
	inboxHealthDays = 30
	tokenDays       = 7
	dayLayout       = "2006-01-02"
	patternMetric   = "pattern-without-improvement"
)

type healthMetric struct {
	name, value, limit, detail string
	tripped                    bool
}

type healthInput struct {
	root     string
	cfg      mayorConfig
	tasks    []task
	state    mayorState
	sessions []sessionFile
	inbox    inbox
}

func (m healthMetric) line() string {
	status := "ok"
	if m.tripped {
		status = "TRIPPED: " + m.detail
	}
	return fmt.Sprintf("%s: %s (limit %s) %s", m.name, m.value, m.limit, status)
}

func cmdHealth(root string, out io.Writer) error {
	if !loadConfig(root).Enabled {
		fmt.Fprintln(out, mayorDisabled)
		return nil
	}
	in, err := loadHealthInput(root)
	if err != nil {
		return err
	}
	metrics := computeHealth(in)
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "METRIC\tVALUE\tLIMIT\tSTATUS")
	for _, m := range metrics {
		status := "ok"
		if m.tripped {
			status = "tripped"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", m.name, m.value, m.limit, status)
	}
	w.Flush()
	for _, line := range trippedLines(metrics) {
		fmt.Fprintln(out, line)
	}
	return nil
}

func trippedLines(metrics []healthMetric) []string {
	var lines []string
	for _, m := range metrics {
		if m.tripped {
			lines = append(lines, fmt.Sprintf("TRIPPED %s: %s", m.name, m.detail))
		}
	}
	return lines
}

func loadHealthInput(root string) (healthInput, error) {
	tasks, err := loadAll(root)
	if err != nil {
		return healthInput{}, err
	}
	ib, err := loadInbox(root)
	if err != nil {
		return healthInput{}, err
	}
	in := healthInput{root: root, cfg: loadConfig(root), tasks: tasks, sessions: loadSessions(), inbox: ib}
	if err := readJSON(mayorPath(root, "state.json"), &in.state); err != nil && !errors.Is(err, os.ErrNotExist) {
		return healthInput{}, err
	}
	return in, nil
}

func computeHealth(in healthInput) []healthMetric {
	return []healthMetric{
		patternWithoutImprovement(in),
		gateFailures(in),
		reworkMaxPerTask(in),
		stalledTaskCount(in),
		orphanRatio(in),
		dismissedRatio(in),
		mayorTokensPerDay(in),
		dailyRunMissed(in),
	}
}

func countMetric(name string, n, limit int, detail string) healthMetric {
	return healthMetric{name: name, value: strconv.Itoa(n), limit: fmt.Sprintf("over %d", limit), detail: detail, tripped: n > limit}
}

func ratioMetric(name string, num, den, minDen int, limit float64, detail string) healthMetric {
	m := healthMetric{name: name, value: fmt.Sprintf("%d/%d", num, den), limit: fmt.Sprintf("over %g, at least %d", limit, minDen), detail: detail}
	if den < minDen {
		m.value += fmt.Sprintf(" (under %d)", minDen)
		return m
	}
	m.tripped = float64(num)/float64(den) > limit
	return m
}

func withinDays(t time.Time, days int) bool { return now().Sub(t) <= time.Duration(days)*24*time.Hour }

func within(ts string, days int) bool {
	t, ok := parseTime(ts)
	return ok && withinDays(t, days)
}

func unaddressedPatterns(in healthInput) []classEvidence {
	improvements, _ := os.ReadFile(filepath.Join(in.root, "_profiles", "improvements.md"))
	named := strings.ToLower(string(improvements))
	var unaddressed []classEvidence
	for _, p := range patternEvidence(in.tasks, statsWindow) {
		if !strings.Contains(named, strings.ToLower(p.class)) {
			unaddressed = append(unaddressed, p)
		}
	}
	return unaddressed
}

func patternWithoutImprovement(in healthInput) healthMetric {
	var unaddressed []string
	for _, p := range unaddressedPatterns(in) {
		unaddressed = append(unaddressed, fmt.Sprintf("%s (%d tasks): %s", p.class, len(p.tasks), p.keys()))
	}
	return countMetric(patternMetric, len(unaddressed), 0, strings.Join(unaddressed, "; "))
}

func gateFailures(in healthInput) healthMetric {
	n := 0
	for _, t := range in.tasks {
		for _, e := range taskEvents(t) {
			if e.class == "gate-failure" && within(e.at, healthDays) {
				n++
			}
		}
	}
	return countMetric("gate-failures-14d", n, 3, fmt.Sprintf("%d gate-failure events in %d days", n, healthDays))
}

func reworkMaxPerTask(in healthInput) healthMetric {
	most, key := 0, ""
	for _, t := range in.tasks {
		if !within(t.s("updated"), healthDays) {
			continue
		}
		n := 0
		for _, e := range taskEvents(t) {
			if e.class == "rework" && within(e.at, healthDays) {
				n++
			}
		}
		if n > most {
			most, key = n, taskKey(t)
		}
	}
	return countMetric("rework-max-per-task", most, 2, fmt.Sprintf("%d rework events on %s", most, key))
}

func stalledTaskCount(in healthInput) healthMetric {
	stalled := stalledTasks(in.tasks, in.cfg.StallDays)
	var keys []string
	for i, t := range stalled {
		if i == 5 {
			keys = append(keys, "...")
			break
		}
		keys = append(keys, taskKey(t))
	}
	return countMetric("stalled-tasks", len(stalled), 2, fmt.Sprintf("%d tasks not updated for %d days: %s", len(stalled), in.cfg.StallDays, strings.Join(keys, ", ")))
}

func orphanRatio(in healthInput) healthMetric {
	orphans, candidates := 0, 0
	for _, o := range in.state.Orphans {
		if within(o.UpdatedAt, healthDays) {
			orphans++
		}
	}
	for _, th := range in.state.Threads {
		if within(th.UpdatedAt, healthDays) {
			candidates++
		}
	}
	for _, sf := range in.sessions {
		if sf.rec.ID != "" && sf.rec.Thread == "" && !sf.rec.Mayor && withinDays(sf.activity(), healthDays) {
			candidates++
		}
	}
	m := ratioMetric("orphan-ratio-14d", orphans, candidates, 10, 0.6, fmt.Sprintf("%d of %d threads and thread-less sessions in %d days are orphans", orphans, candidates, healthDays))
	m.limit, m.tripped = "informational", false
	return m
}

// Items that resolved on their own say nothing about whether the owner wanted them.
func dismissedRatio(in healthInput) healthMetric {
	judged, dismissed := 0, 0
	for _, it := range in.inbox.Items {
		if (it.State != "accepted" && it.State != "dismissed") || !within(it.Closed, inboxHealthDays) {
			continue
		}
		judged++
		if it.State == "dismissed" {
			dismissed++
		}
	}
	return ratioMetric("inbox-dismissed-ratio", dismissed, judged, 10, 0.5, fmt.Sprintf("%d of %d items accepted or dismissed in %d days were dismissed", dismissed, judged, inboxHealthDays))
}

// The per-day figure divides by the days the Mayor ran, not by the days of the window.
func mayorTokensPerDay(in healthInput) healthMetric {
	seen := map[string]bool{}
	days := map[string]bool{}
	loc := now().Location()
	total := 0.0
	for _, sf := range in.sessions {
		if !sf.rec.Mayor || !withinDays(sf.activity(), tokenDays) {
			continue
		}
		days[sf.activity().In(loc).Format(dayLayout)] = true
		if sf.rec.Transcript != "" {
			total += transcriptTokens(sf.rec.Transcript, seen)
		}
	}
	perDay := int(total/float64(max(1, len(days))) + 0.5)
	return countMetric("mayor-tokens-per-day-7d", perDay, 150000, fmt.Sprintf("%d weighted tokens per day over %d days with a Mayor session", perDay, len(days)))
}

// Weighted as in D2: input + cache write + 0.1 x cache read + 5 x output. A missing or damaged transcript counts what could be read.
func transcriptTokens(path string, seen map[string]bool) float64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	total := 0.0
	for {
		var line struct {
			Type    string `json:"type"`
			Message struct {
				ID    string `json:"id"`
				Usage struct {
					Input      float64 `json:"input_tokens"`
					CacheWrite float64 `json:"cache_creation_input_tokens"`
					CacheRead  float64 `json:"cache_read_input_tokens"`
					Output     float64 `json:"output_tokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		err := dec.Decode(&line)
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			continue
		}
		if err != nil {
			return total
		}
		if line.Type != "assistant" || (line.Message.ID != "" && seen[line.Message.ID]) {
			continue
		}
		seen[line.Message.ID] = true
		u := line.Message.Usage
		total += u.Input + u.CacheWrite + 0.1*u.CacheRead + 5*u.Output
	}
}

func dailyRunMissed(in healthInput) healthMetric {
	loc := now().Location()
	done := map[string]bool{}
	for _, run := range readRuns(in.root) {
		if at, ok := parseTime(run.At); ok && isDailyDone(run) {
			done[at.In(loc).Format(dayLayout)] = true
		}
	}
	installed := in.cfg.orphanSince().In(loc).Format(dayLayout)
	var missed []string
	for back := 1; back <= 7; back++ {
		d := now().AddDate(0, 0, -back)
		date := d.Format(dayLayout)
		if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday || date < installed || done[date] {
			continue
		}
		missed = append(missed, date)
	}
	return countMetric("daily-run-missed", len(missed), 1, "no done daily line on "+strings.Join(missed, ", "))
}
