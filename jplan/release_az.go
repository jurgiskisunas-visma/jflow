package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	queryLimit     = 120 * time.Second
	noDataAfterMin = 10
	// Above this change in the OpenTelemetry share of requests, problem ids of the two shapes no longer compare.
	shapeShift = 0.10
	alertPage  = 200
	alertQuery = `AlertsManagementResources
| where type =~ 'microsoft.alertsmanagement/alerts'
| extend fired = todatetime(properties.essentials.startDateTime)
| where fired >= datetime({baselineFrom}) and fired < datetime({to})
| project fired, name, severity = tostring(properties.essentials.severity), monitorService = tostring(properties.essentials.monitorService),
    targetResourceName = tostring(properties.essentials.targetResourceName), summary = tostring(properties.context.DetectionSummary)
| order by fired desc
`
)

var totalNames = []struct{ id, name string }{{"serverFailures", "server failures"}, {"errorTraces", "error traces"}}

type teleWindow struct {
	from, to, baselineFrom time.Time
	closed                 bool
}

func (w teleWindow) minutes() float64 { return w.to.Sub(w.from).Minutes() }

func (w teleWindow) render(template string) string {
	return strings.NewReplacer("{from}", w.from.Format(time.RFC3339), "{to}", w.to.Format(time.RFC3339), "{baselineFrom}", w.baselineFrom.Format(time.RFC3339)).Replace(template)
}

type teleRow struct{ Part, ID, Window, Baseline, Example string }

type teleCount struct {
	id, example                string
	window, baseline, expected float64
}

type teleJudgement struct {
	verdict              string
	requests             teleCount
	byType               bool
	fresh, spikes, quiet []teleCount
	totals, roles, all   []teleCount
	unusualTotals        []string
}

type alertRow struct{ Fired, Name, Severity, MonitorService, TargetResourceName, Summary string }

type measurement struct {
	verdict                 string
	check, findings, detail []string
}

func num(f float64) string {
	whole, frac, _ := strings.Cut(strings.TrimSuffix(strconv.FormatFloat(f, 'f', 1, 64), ".0"), ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if frac != "" {
		return whole + "." + frac
	}
	return whole
}

func (r *release) azToken() error {
	if _, err := execCmd("", lookupLimit, "az", "account", "get-access-token", "--resource", "https://api.loganalytics.io", "-o", "none"); err != nil {
		return errors.New("no valid az token; the owner runs: " + r.cfg.Telemetry.Login)
	}
	return nil
}

// azQuery keeps the query in a file: passed as @file it needs no shell quoting.
func azQuery(file, text string, v any, args ...string) error {
	if err := writeFileAtomic(file, []byte(text)); err != nil {
		return err
	}
	data, err := execCmd("", queryLimit, "az", args...)
	if err != nil {
		return fmt.Errorf("az %s: %s", args[0], plainText(err.Error(), 140))
	}
	if json.Unmarshal(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), v) != nil {
		return fmt.Errorf("az %s: the output is not the JSON expected", args[0])
	}
	return writeFileAtomic(strings.TrimSuffix(file, filepath.Ext(file))+".json", data)
}

func parseCounts(rows []teleRow) (map[string][]teleCount, error) {
	parts := map[string][]teleCount{}
	for _, row := range rows {
		window, errW := strconv.ParseFloat(row.Window, 64)
		baseline, errB := strconv.ParseFloat(row.Baseline, 64)
		if errW != nil || errB != nil {
			return nil, fmt.Errorf("the query result has a count that is not a number for %s", plainText(row.ID, 80))
		}
		parts[row.Part] = append(parts[row.Part], teleCount{id: plainText(row.ID, 150), example: plainText(row.Example, 160), window: window, baseline: baseline})
	}
	for _, list := range parts {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].window != list[j].window {
				return list[i].window > list[j].window
			}
			return list[i].id < list[j].id
		})
	}
	return parts, nil
}

func teleTotal(totals []teleCount, id string) (teleCount, bool) {
	for _, t := range totals {
		if t.id == id {
			return t, true
		}
	}
	return teleCount{}, false
}

func share(part, whole float64) float64 {
	if whole == 0 {
		return 0
	}
	return part / whole
}

// judgeTelemetry compares the window with the baseline per request, so an idle night and a burst after a deploy do not count.
func judgeTelemetry(rows []teleRow, th thresholds, minutesSinceDeploy float64) (teleJudgement, error) {
	parts, err := parseCounts(rows)
	if err != nil {
		return teleJudgement{}, err
	}
	j := teleJudgement{verdict: "ok", totals: parts["total"], roles: parts["role"], all: parts["problem"]}
	requests, found := teleTotal(j.totals, "requests")
	if !found {
		return j, errors.New("the query result has no total named requests")
	}
	j.requests = requests
	if requests.baseline == 0 || (requests.window == 0 && minutesSinceDeploy >= noDataAfterMin) {
		j.verdict = "no-data"
		return j, nil
	}
	scale := requests.window / requests.baseline
	otel, _ := teleTotal(j.totals, "otelRequests")
	if math.Abs(share(otel.window, requests.window)-share(otel.baseline, requests.baseline)) > shapeShift {
		j.byType, j.all = true, parts["type"]
	}
	for i := range j.all {
		c := &j.all[i]
		c.expected = c.baseline * scale
		switch {
		case c.baseline == 0 && c.window >= th.NewMin:
			j.fresh = append(j.fresh, *c)
		case c.baseline == 0:
			j.quiet = append(j.quiet, *c)
		case c.window >= th.SpikeMin && c.window > th.SpikeFactor*c.expected:
			j.spikes = append(j.spikes, *c)
		}
	}
	for i := range j.totals {
		t := &j.totals[i]
		t.expected = t.baseline * scale
		for _, known := range totalNames {
			if t.id == known.id && t.window >= th.SpikeMin && t.window > th.TotalFactor*t.expected {
				j.unusualTotals = append(j.unusualTotals, fmt.Sprintf("  total: %s %s, more than %s times the expected %s", known.name, num(t.window), num(th.TotalFactor), num(t.expected)))
			}
		}
	}
	if len(j.fresh)+len(j.spikes)+len(j.unusualTotals) > 0 {
		j.verdict = "unusual"
	}
	return j, nil
}

func (j teleJudgement) summary() string {
	if j.verdict == "no-data" {
		return fmt.Sprintf("NO-DATA - %s requests in the window, %s in the baseline", num(j.requests.window), num(j.requests.baseline))
	}
	text := fmt.Sprintf("%s - %d new, %d spikes; %s requests", upper(j.verdict, "ok"), len(j.fresh), len(j.spikes), num(j.requests.window))
	for _, known := range totalNames {
		if t, found := teleTotal(j.totals, known.id); found {
			text += fmt.Sprintf(", %s %s (expected %s)", known.name, num(t.window), num(t.expected))
		}
	}
	if j.byType {
		text += "; judged by exception type: the share of OpenTelemetry requests changed"
	}
	return text
}

func (j teleJudgement) findings() []string {
	var lines []string
	times := func(c teleCount) string { return strconv.FormatFloat(c.window, 'f', -1, 64) + "x " + c.id }
	for _, c := range j.fresh {
		lines = append(lines, "  new: "+times(c))
	}
	for _, c := range j.spikes {
		lines = append(lines, fmt.Sprintf("  spike: %s (expected %s, baseline %s)", times(c), num(c.expected), num(c.baseline)))
	}
	return append(lines, j.unusualTotals...)
}

func (j teleJudgement) rolesLine() string {
	var roles []string
	for _, role := range j.roles {
		roles = append(roles, role.id+" "+num(role.window))
	}
	return "  roles: " + noneIfEmpty(strings.Join(roles, "; "))
}

func (j teleJudgement) detail(th thresholds) []string {
	lines := []string{fmt.Sprintf("thresholds: newMin %s, spikeMin %s, spikeFactor %s, totalFactor %s", num(th.NewMin), num(th.SpikeMin), num(th.SpikeFactor), num(th.TotalFactor))}
	if j.requests.baseline > 0 {
		lines = append(lines, "scale (window requests / baseline requests): "+strconv.FormatFloat(j.requests.window/j.requests.baseline, 'f', 4, 64))
	}
	for _, list := range [][]teleCount{j.totals, j.roles, j.all} {
		for _, c := range list {
			line := fmt.Sprintf("%s: window %s, baseline %s, expected %s", c.id, num(c.window), num(c.baseline), num(c.expected))
			if c.example != "" {
				line += ", example: " + c.example
			}
			lines = append(lines, line)
		}
	}
	for _, c := range j.quiet {
		lines = append(lines, fmt.Sprintf("new below newMin, not in the verdict: %sx %s", num(c.window), c.id))
	}
	return lines
}

func worse(a, b string) string {
	rank := map[string]int{"ok": 0, "no-data": 1, "unusual": 2}
	if rank[b] > rank[a] {
		return b
	}
	return a
}

// measure runs every query of the profile for the window and judges each against its own baseline.
func (r *release) measure(env, dir, prefix string, w teleWindow) (measurement, error) {
	m := measurement{verdict: "ok", detail: []string{
		fmt.Sprintf("window: %s to %s (%s minutes)", w.from.Format(time.RFC3339), w.to.Format(time.RFC3339), num(w.minutes())),
		fmt.Sprintf("baseline: %s to %s", w.baselineFrom.Format(time.RFC3339), w.from.Format(time.RFC3339)),
	}}
	for _, q := range r.cfg.Telemetry.Queries {
		template, err := os.ReadFile(filepath.Join(filepath.Dir(r.profilePath), q.File))
		if err != nil {
			return m, err
		}
		text := strings.ReplaceAll(w.render(string(bytes.TrimPrefix(template, []byte{0xEF, 0xBB, 0xBF}))), "{roles}", r.def.Roles)
		file := filepath.Join(dir, prefix+"-"+q.Name+".kql")
		var rows []teleRow
		if err := azQuery(file, text, &rows, "monitor", "log-analytics", "query", "--workspace", q.Workspace[env], "--analytics-query", "@"+file, "-o", "json"); err != nil {
			return m, err
		}
		// An open window ends ingestLagMin before now; a closed one is complete, so the allowance for a young deploy does not apply.
		sinceDeploy := w.minutes() + r.cfg.Telemetry.IngestLagMin
		if w.closed {
			sinceDeploy = noDataAfterMin
		}
		j, err := judgeTelemetry(rows, r.cfg.Telemetry.Thresholds, sinceDeploy)
		if err != nil {
			return m, err
		}
		label := "telemetry"
		if len(r.cfg.Telemetry.Queries) > 1 {
			label += " " + q.Name
		}
		m.verdict = worse(m.verdict, j.verdict)
		m.check = append(m.check, label+": "+j.summary(), j.rolesLine())
		m.findings = append(m.findings, j.findings()...)
		m.detail = append(append(m.detail, "query "+q.Name+": "+filepath.Base(file)+", workspace "+q.Workspace[env]), j.detail(r.cfg.Telemetry.Thresholds)...)
	}
	return m, nil
}

// judgeAlerts keeps the alerts fired since from whose rule was silent before it, and every alert of an always-counted service.
func judgeAlerts(rows []alertRow, from time.Time, always *regexp.Regexp) (counted []alertRow, fired int, err error) {
	seen, known := map[alertRow]bool{}, map[string]bool{}
	var inWindow []alertRow
	for _, a := range rows {
		if seen[a] {
			continue
		}
		seen[a] = true
		at, err := time.Parse(time.RFC3339, a.Fired)
		if err != nil {
			return nil, 0, fmt.Errorf("alert %s has no time", plainText(a.Name, 80))
		}
		if at.Before(from) {
			known[a.Name] = true
		} else {
			inWindow = append(inWindow, a)
		}
	}
	for _, a := range inWindow {
		if !known[a.Name] || (always != nil && always.MatchString(a.MonitorService)) {
			counted = append(counted, a)
		}
	}
	sort.SliceStable(counted, func(i, j int) bool { return counted[i].Fired < counted[j].Fired })
	return counted, len(inWindow), nil
}

func (r *release) alerts(env, dir, prefix string, w teleWindow) (measurement, error) {
	var page struct {
		Data         []alertRow
		TotalRecords int `json:"total_records"`
	}
	file := filepath.Join(dir, prefix+"-alerts.kql")
	if err := azQuery(file, w.render(alertQuery), &page, "graph", "query", "-q", "@"+file, "--subscriptions", r.cfg.Alerts.Subscription[env], "--first", strconv.Itoa(alertPage)); err != nil {
		return measurement{}, err
	}
	counted, fired, err := judgeAlerts(page.Data, w.from, r.always)
	if err != nil {
		return measurement{}, err
	}
	m := measurement{verdict: "ok", check: []string{fmt.Sprintf("alerts: %d counted of %d fired since the deploy", len(counted), fired)}}
	if page.TotalRecords > len(page.Data) {
		m.check[0] += fmt.Sprintf("; only the newest %d of %d alerts were read, a known rule can look new", len(page.Data), page.TotalRecords)
	}
	for _, a := range counted {
		m.verdict = "unusual"
		at, _ := time.Parse(time.RFC3339, a.Fired)
		line := fmt.Sprintf("  alert: %s %s on %s at %s (%s)", plainText(a.Severity, 10), plainText(a.Name, 80), plainText(a.TargetResourceName, 50), hm(at), plainText(a.MonitorService, 30))
		m.findings = append(m.findings, line)
		m.detail = append(m.detail, strings.TrimSpace(line)+" "+plainText(a.Summary, 160))
	}
	return m, nil
}

// windowEnd ends the window at now - ingestLagMin on the target, where the watch stops once another deploy replaced the version.
// On the candidate environment it closes where the next run that deployed or is running started, or at its deploy when a rerun moved its start past it.
func (r *release) windowEnd(dr deployRuns, dep *deployState) (end time.Time, closed bool, err error) {
	end = r.clock().Add(-time.Duration(r.cfg.Telemetry.IngestLagMin * float64(time.Minute)))
	if dep.run.env == r.cfg.Envs.Target {
		return end, false, nil
	}
	t0 := dep.t0.Format(time.RFC3339)
	// A rerun moves the start of a run, so no run order says which one closes the window first.
	for _, run := range dr.runs {
		if run.env != dep.run.env || run.DatabaseID == dep.run.DatabaseID || run.UpdatedAt <= t0 {
			continue
		}
		st, err := r.deployOf(run)
		if err != nil {
			return end, false, err
		}
		replaced := st.outcome == "deployed" && st.t0.After(dep.t0)
		if !replaced && run.Status == "completed" {
			continue
		}
		stop, err := time.Parse(time.RFC3339, run.StartedAt)
		if replaced && (err != nil || st.t0.Before(stop)) {
			stop, err = st.t0, nil
		}
		if err != nil || !stop.Before(end) {
			continue
		}
		if stop.Before(dep.t0) {
			stop = dep.t0
		}
		end, closed = stop, true
	}
	return end, closed, nil
}

func (r *release) windowOf(dr deployRuns, dep *deployState) (teleWindow, error) {
	end, closed, err := r.windowEnd(dr, dep)
	baseline := time.Duration(r.cfg.Telemetry.BaselineDays * 24 * float64(time.Hour))
	return teleWindow{from: dep.t0, to: end, baselineFrom: dep.t0.Add(-baseline), closed: closed}, err
}

func (r *release) telemetryResult(dr deployRuns, cand *deployState, pin string) (stepResult, error) {
	version := cand.run.version
	res := stepResult{file: "telemetry.md", version: version, verdict: "pending", code: 2}
	head := concat([]string{r.candidateLine(cand)}, dr.notes)
	w, err := r.windowOf(dr, cand)
	if err != nil {
		return res, err
	}
	soak := r.cfg.Telemetry.MinSoakMin
	short := w.minutes() < soak
	// A pinned version whose window a later run closed will never soak longer: it is judged on what there is.
	if short && !(w.closed && pin != "") {
		res.check = []string{fmt.Sprintf("telemetry: pending - the window is %s of %s minutes", num(math.Max(w.minutes(), 0)), num(soak))}
		res.subject, res.next = concat(head, res.check), r.cmd("telemetry", pinArg(pin))+" once the soak time has passed"
		return res, nil
	}
	if err := r.azToken(); err != nil {
		return res, err
	}
	m, err := r.measure(cand.run.env, r.dir(version), "telemetry", w)
	if err != nil {
		return res, err
	}
	if short {
		m.check[0] += fmt.Sprintf("; short soak: %s min", num(math.Max(w.minutes(), 0)))
	}
	res.check, res.findings, res.detail, res.verdict = m.check, m.findings, m.detail, m.verdict
	res.subject, res.code, res.next = concat(head, m.check), 0, r.cmd("candidate", pinArg(pin))
	if m.verdict != "ok" {
		res.code, res.extra = 1, r.dashboard()
		res.next = "investigate with the project's telemetry tooling, write telemetry-investigation.md beside the evidence file, then: " + r.cmd("candidate", pinArg(pin))
	}
	return res, nil
}

func (r *release) stepTelemetry(pin string) (int, error) {
	dr, err := r.cdRuns()
	if err != nil {
		return 0, err
	}
	cand, err := r.candidate(dr, pin)
	if err != nil {
		return 0, err
	}
	res, err := r.telemetryResult(dr, cand, pin)
	if err != nil {
		return 0, err
	}
	return r.finish(res)
}

// tickDue returns the tick to run now, 0 when none is, and when the next one falls due.
func (r *release) tickDue(dep *deployState) (tick int, nextDue time.Time) {
	ticks := r.cfg.Watch.TicksMin
	elapsed := r.clock().Sub(dep.t0).Minutes()
	for tick < len(ticks) && ticks[tick] <= elapsed {
		tick++
	}
	if tick < len(ticks) {
		nextDue = dep.t0.Add(time.Duration(ticks[tick] * float64(time.Minute)))
	}
	if tick > 0 && r.at.IsZero() && r.tickDone(dep, tick) {
		tick = 0
	}
	return tick, nextDue
}

func (r *release) watchHead(dep *deployState) string {
	return fmt.Sprintf("watch: %s/%s %s on %s since %s (run %d)", r.project, r.app, dep.run.version, dep.run.env, hm(dep.t0), dep.run.DatabaseID)
}

// tickDone holds a tick file to its deploy: the version folder also keeps the ticks of an earlier deploy of that version.
func (r *release) tickDone(dep *deployState, tick int) bool {
	file := filepath.Join(r.dir(dep.run.version), fmt.Sprintf("watch-%d.md", tick))
	return fileLine(file, r.watchHead(dep)+", tick ") != ""
}

type watched struct {
	dr              deployRuns
	dep, replacedBy *deployState
}

// watchedDeploy reads the deploy to watch as it stands now, and the deploy that has replaced it on the target since.
func (r *release) watchedDeploy(pin string) (watched, error) {
	var w watched
	var err error
	if w.dr, err = r.cdRuns(); err != nil {
		return w, err
	}
	env := r.cfg.Envs.Target
	if w.dep, err = r.newestDeploy(w.dr, env, pin); err != nil {
		return w, err
	}
	if w.dep == nil {
		return w, noDeploy(env, pin)
	}
	current, err := r.newestDeploy(w.dr, env, "")
	if err == nil && current.t0.After(w.dep.t0) {
		w.replacedBy = current
	}
	return w, err
}

func (r *release) stepWatch(pin string, wait bool) (int, error) {
	w, err := r.watchedDeploy(pin)
	if err != nil {
		return 0, err
	}
	tick, nextDue := r.tickDue(w.dep)
	if tick == 0 && wait && !nextDue.IsZero() && w.replacedBy == nil {
		// One call stays below the 30 minutes a background command gets.
		sleep(min(nextDue.Sub(r.clock()), maxWait))
		// Another deploy can have replaced this one during the sleep.
		if w, err = r.watchedDeploy(pin); err != nil {
			return 0, err
		}
		tick, nextDue = r.tickDue(w.dep)
	}
	ticks := len(r.cfg.Watch.TicksMin)
	head := r.watchHead(w.dep)
	again := r.cmd("watch", "wait", pinArg(pin))
	switch {
	case w.replacedBy != nil:
		by := w.replacedBy
		return r.finish(stepResult{subject: []string{head, fmt.Sprintf("replaced on %s by %s since %s (run %d)", by.run.env, by.run.version, hm(by.t0), by.run.DatabaseID)}, verdict: "complete",
			next: "the watch of " + w.dep.run.version + " is over; " + r.cmd("watch", "wait", pinArg(by.run.version))})
	case tick > 0:
		return r.runTick(w.dr, w.dep, tick, head, again)
	case nextDue.IsZero():
		return r.finish(stepResult{subject: []string{head, fmt.Sprintf("all %d ticks are done", ticks)}, verdict: "complete", extra: r.dashboard(),
			next: "the watch is over; " + r.cmd("status") + " lists the ticks"})
	}
	return r.finish(stepResult{subject: []string{head}, verdict: "pending", code: 2,
		next: fmt.Sprintf("%s (the next tick is due %s, in %s)", again, hm(nextDue), nextDue.Sub(r.clock()).Round(time.Minute))})
}

func (r *release) runTick(dr deployRuns, dep *deployState, tick int, head, again string) (int, error) {
	version, env := dep.run.version, dep.run.env
	name := fmt.Sprintf("watch-%d", tick)
	if !r.at.IsZero() {
		name = "watch-replay"
	}
	if err := r.azToken(); err != nil {
		return 0, err
	}
	w, err := r.windowOf(dr, dep)
	if err != nil {
		return 0, err
	}
	tele, err := r.measure(env, r.dir(version), name, w)
	if err != nil {
		return 0, err
	}
	alerts, err := r.alerts(env, r.dir(version), name, w)
	if err != nil {
		return 0, err
	}
	tests, err := r.judgeTests(env, version, dep.t0)
	if err != nil {
		return 0, err
	}
	ticks := r.cfg.Watch.TicksMin
	res := stepResult{file: name + ".md", version: version, verdict: worse(tele.verdict, alerts.verdict), next: again,
		subject:  concat([]string{head + fmt.Sprintf(", tick %d of %d (%s minutes)", tick, len(ticks), num(ticks[tick-1]))}, dr.notes, tele.check, alerts.check, []string{"tests on " + env + ": " + tests.line}),
		findings: concat(tele.findings, alerts.findings),
		detail:   concat(tele.detail, alerts.detail, tests.detail)}
	if contains([]string{"red", "mixed", "uncounted"}, tests.verdict) {
		res.verdict = "unusual"
	}
	if res.verdict != "ok" {
		res.code, res.extra = 1, r.dashboard()
		res.next = "investigate and tell the owner at once; the watch goes on: " + again
	}
	return r.finish(res)
}
