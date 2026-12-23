package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	releaseUsage = `usage: jplan release tests|telemetry|candidate|deploy|watch [<project>] <app> [wait] [version=<v>] [at=<time>]
       jplan release rollback|status [<project>] <app> [at=<time>]
       jplan release accept [<project>] <app> <version> reason="..."`
	maxFindings = 5
	maxLine     = 200
)

var (
	releaseSteps = []string{"tests", "telemetry", "accept", "candidate", "deploy", "watch", "rollback", "status"}
	// These choose the version themselves or take it as a word.
	unpinnedSteps = []string{"rollback", "status", "accept"}
	// A version and a project become folder names and URL parts.
	safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

type releaseApp struct {
	Repo, DeployJob, Roles, Tests, DeployHow, RollbackNote string
	CD                                                     []string
}

type releaseQuery struct {
	Name, File string
	Workspace  map[string]string
}

type thresholds struct{ NewMin, SpikeMin, SpikeFactor, TotalFactor float64 }

type releaseConfig struct {
	Org, RunTitle, VersionTag string
	Envs                      struct{ Candidate, Target string }
	Tests                     struct {
		Repo, Workflow, Title string
		Log                   struct{ Passed, Failed, Skipped, Retried string }
	}
	Telemetry struct {
		Login                                  string
		Queries                                []releaseQuery
		BaselineDays, IngestLagMin, MinSoakMin float64
		Thresholds                             thresholds
	}
	Alerts struct {
		Subscription map[string]string
		AlwaysCount  string
	}
	Watch struct{ TicksMin []float64 }
	Links map[string]string
	Apps  map[string]releaseApp
}

type release struct {
	root, project, app, profilePath string
	cfg                             releaseConfig
	def                             releaseApp
	at                              time.Time
	title, deployJob, always        *regexp.Regexp
	jobs                            map[jobsKey][]ghJob
	out                             io.Writer
}

// stepResult is what one step prints and writes; check holds the lines of the check itself, for a step that embeds it.
type stepResult struct {
	file, version                           string
	subject, check, findings, extra, detail []string
	verdict, refused, evidence, next        string
	code                                    int
}

func concat(parts ...[]string) []string {
	var all []string
	for _, part := range parts {
		all = append(all, part...)
	}
	return all
}

func cmdRelease(root string, pos []string, kv map[string]string, out io.Writer) error {
	if len(pos) == 0 || !contains(releaseSteps, pos[0]) {
		return errors.New(releaseUsage)
	}
	step, names := pos[0], pos[1:]
	for k := range kv {
		read := k == "at" || (k == "version" && !contains(unpinnedSteps, step)) || (k == "reason" && step == "accept")
		if !read {
			return fmt.Errorf("release %s does not read %s=\n%s", step, k, releaseUsage)
		}
	}
	wait := false
	if n := len(names); n > 0 && names[n-1] == "wait" && (step == "deploy" || step == "watch") {
		wait, names = true, names[:n-1]
	}
	version := kv["version"]
	if step == "accept" {
		if len(names) < 2 {
			return errors.New(releaseUsage)
		}
		version, names = names[len(names)-1], names[:len(names)-1]
	}
	if version != "" && !safeName.MatchString(version) {
		return fmt.Errorf("version %q is not a plain version name", version)
	}
	r, err := loadRelease(root, names)
	if err != nil {
		return err
	}
	r.out = out
	if at := kv["at"]; at != "" {
		if r.at, err = time.Parse(time.RFC3339, at); err != nil {
			return fmt.Errorf("at=%q is not a time like 2026-01-31T09:30:00Z", at)
		}
	}
	code, err := r.runStep(step, version, kv["reason"], wait)
	if err != nil {
		fmt.Fprintln(out, clip("blocked: "+err.Error(), maxLine))
		return exitError{code: 1, msg: "release " + step + ": blocked, no verdict written"}
	}
	if code != 0 {
		return exitError{code: code, msg: fmt.Sprintf("release %s: exit %d", step, code)}
	}
	return nil
}

func (r *release) runStep(step, version, reason string, wait bool) (int, error) {
	switch step {
	case "tests":
		return r.stepTests(version)
	case "telemetry":
		return r.stepTelemetry(version)
	case "accept":
		return r.stepAccept(version, reason)
	case "candidate":
		return r.stepCandidate(version)
	case "deploy":
		return r.stepDeploy(version, wait)
	case "watch":
		return r.stepWatch(version, wait)
	case "rollback":
		return r.stepRollback()
	}
	return r.stepStatus()
}

func loadRelease(root string, names []string) (*release, error) {
	if len(names) < 1 || len(names) > 2 {
		return nil, errors.New(releaseUsage)
	}
	app, project := names[len(names)-1], names[0]
	if len(names) == 1 {
		var err error
		if project, err = projectOfApp(root, app); err != nil {
			return nil, err
		}
	}
	if !safeName.MatchString(project) {
		return nil, fmt.Errorf("project %q is not a plain profile name", project)
	}
	p, err := loadProfile(root, project)
	if err != nil {
		return nil, err
	}
	if len(p.Release) == 0 {
		return nil, fmt.Errorf("%s has no release section", p.path)
	}
	var cfg releaseConfig
	if err := json.Unmarshal(p.Release, &cfg); err != nil {
		return nil, fmt.Errorf("release in %s: %w", p.path, err)
	}
	if err := cfg.validate(p.path); err != nil {
		return nil, err
	}
	key := appKey(cfg, app)
	if key == "" {
		return nil, fmt.Errorf("no app %q under release.apps in %s; apps: %s", app, p.path, strings.Join(appNames(cfg), ", "))
	}
	r := &release{root: root, project: project, app: key, profilePath: p.path, cfg: cfg, def: cfg.Apps[key], jobs: map[jobsKey][]ghJob{}}
	r.title = regexp.MustCompile(cfg.RunTitle)
	r.deployJob = regexp.MustCompile(r.def.DeployJob)
	if cfg.Alerts.AlwaysCount != "" {
		r.always = regexp.MustCompile(cfg.Alerts.AlwaysCount)
	}
	return r, nil
}

func projectOfApp(root, app string) (string, error) {
	dir := filepath.Join(root, "_profiles")
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	var holding, releasing []string
	for _, f := range files {
		project := strings.TrimSuffix(filepath.Base(f), ".json")
		p, err := loadProfile(root, project)
		if err != nil {
			return "", err
		}
		if len(p.Release) == 0 {
			continue
		}
		var cfg releaseConfig
		if err := json.Unmarshal(p.Release, &cfg); err != nil {
			return "", fmt.Errorf("release in %s: %w", p.path, err)
		}
		releasing = append(releasing, project)
		if appKey(cfg, app) != "" {
			holding = append(holding, project)
		}
	}
	switch len(holding) {
	case 1:
		return holding[0], nil
	case 0:
		return "", fmt.Errorf("no profile in %s has app %q under release.apps; profiles with a release section: %s", dir, app, noneIfEmpty(strings.Join(releasing, ", ")))
	}
	return "", fmt.Errorf("app %q is under release.apps of more than one profile (%s); name the project: jplan release <step> <project> %s", app, strings.Join(holding, ", "), app)
}

func appNames(c releaseConfig) []string {
	var names []string
	for name := range c.Apps {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func appKey(c releaseConfig, app string) string {
	for _, name := range appNames(c) {
		if strings.EqualFold(name, app) {
			return name
		}
	}
	return ""
}

func (c releaseConfig) validate(path string) error {
	missing := func(key string) error { return fmt.Errorf("release.%s is missing in %s", key, path) }
	for _, f := range []struct{ key, v string }{
		{"org", c.Org}, {"envs.candidate", c.Envs.Candidate}, {"envs.target", c.Envs.Target}, {"runTitle", c.RunTitle}, {"versionTag", c.VersionTag},
		{"tests.repo", c.Tests.Repo}, {"tests.workflow", c.Tests.Workflow}, {"tests.title", c.Tests.Title},
		{"tests.log.passed", c.Tests.Log.Passed}, {"tests.log.failed", c.Tests.Log.Failed}, {"telemetry.login", c.Telemetry.Login},
		{"alerts.subscription." + c.Envs.Target, c.Alerts.Subscription[c.Envs.Target]},
	} {
		if f.v == "" {
			return missing(f.key)
		}
	}
	th := c.Telemetry.Thresholds
	for _, f := range []struct {
		key string
		v   float64
	}{
		{"telemetry.baselineDays", c.Telemetry.BaselineDays}, {"telemetry.thresholds.newMin", th.NewMin}, {"telemetry.thresholds.spikeMin", th.SpikeMin},
		{"telemetry.thresholds.spikeFactor", th.SpikeFactor}, {"telemetry.thresholds.totalFactor", th.TotalFactor}, {"watch.ticksMin", float64(len(c.Watch.TicksMin))},
		{"telemetry.queries", float64(len(c.Telemetry.Queries))}, {"apps", float64(len(c.Apps))},
	} {
		if f.v <= 0 {
			return missing(f.key)
		}
	}
	for i, tick := range c.Watch.TicksMin {
		if tick <= 0 || (i > 0 && tick <= c.Watch.TicksMin[i-1]) {
			return fmt.Errorf("release.watch.ticksMin in %s must be rising minutes after the deploy", path)
		}
	}
	for i, q := range c.Telemetry.Queries {
		key := fmt.Sprintf("telemetry.queries[%d].", i)
		if !safeName.MatchString(q.Name) {
			return missing(key + "name")
		}
		if q.File == "" {
			return missing(key + "file")
		}
		for _, env := range []string{c.Envs.Candidate, c.Envs.Target} {
			if q.Workspace[env] == "" {
				return missing(key + "workspace." + env)
			}
		}
	}
	title, err := releaseRegex("runTitle", c.RunTitle, path)
	if err != nil {
		return err
	}
	if title.SubexpIndex("env") < 0 || title.SubexpIndex("version") < 0 {
		return fmt.Errorf("release.runTitle in %s needs the named groups env and version", path)
	}
	for _, f := range []struct{ key, v string }{
		{"tests.log.passed", c.Tests.Log.Passed}, {"tests.log.failed", c.Tests.Log.Failed}, {"tests.log.skipped", c.Tests.Log.Skipped}, {"tests.log.retried", c.Tests.Log.Retried},
	} {
		if re, err := releaseRegex(f.key, f.v, path); err != nil {
			return err
		} else if f.v != "" && re.NumSubexp() != 1 {
			return fmt.Errorf("release.%s in %s needs one capture group", f.key, path)
		}
	}
	if _, err := releaseRegex("alerts.alwaysCount", c.Alerts.AlwaysCount, path); err != nil {
		return err
	}
	for _, name := range appNames(c) {
		if err := c.Apps[name].validate("apps."+name+".", path); err != nil {
			return err
		}
	}
	return nil
}

func (a releaseApp) validate(key, path string) error {
	for _, f := range []struct{ key, v string }{
		{"repo", a.Repo}, {"deployJob", a.DeployJob}, {"roles", a.Roles}, {"tests", a.Tests}, {"deployHow", a.DeployHow}, {"cd", strings.Join(a.CD, "")},
	} {
		if f.v == "" {
			return fmt.Errorf("release.%s%s is missing in %s", key, f.key, path)
		}
	}
	for _, f := range []struct{ key, v string }{{"deployJob", a.DeployJob}, {"roles", a.Roles}} {
		if _, err := releaseRegex(key+f.key, f.v, path); err != nil {
			return err
		}
	}
	// roles is pasted between single quotes in the query file.
	if strings.Contains(a.Roles, "'") {
		return fmt.Errorf("release.%sroles in %s must not contain a single quote", key, path)
	}
	return nil
}

func releaseRegex(key, expr, path string) (*regexp.Regexp, error) {
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, fmt.Errorf("release.%s in %s is not a regex: %v", key, path, err)
	}
	return re, nil
}

func (r *release) clock() time.Time {
	if !r.at.IsZero() {
		return r.at.UTC()
	}
	return now().UTC()
}

func (r *release) dir(version string) string {
	return filepath.Join(r.root, "_release", r.project, r.app, version)
}

func (r *release) cmd(step string, tail ...string) string {
	return strings.TrimSpace(fmt.Sprintf("jplan release %s %s %s %s", step, r.project, r.app, strings.Join(tail, " ")))
}

func pinArg(pin string) string {
	if pin == "" {
		return ""
	}
	return "version=" + pin
}

func hm(t time.Time) string { return t.UTC().Format("2006-01-02 15:04Z") }

func upper(verdict string, calm ...string) string {
	if contains(calm, verdict) {
		return verdict
	}
	return strings.ToUpper(verdict)
}

func (r *release) fill(template, version string) string {
	return strings.NewReplacer("{org}", r.cfg.Org, "{repo}", r.def.Repo, "{version}", version).Replace(template)
}

func (r *release) dashboard() []string {
	if link := r.cfg.Links["dashboard"]; link != "" {
		return []string{"dashboard: " + link}
	}
	return nil
}

func (r *release) write(res stepResult) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "# release %s: %s/%s %s\n\n", strings.TrimSuffix(res.file, ".md"), r.project, r.app, res.version)
	for _, line := range append(append([]string{}, res.subject...), res.findings...) {
		b.WriteString(line + "\n")
	}
	fmt.Fprintf(&b, "verdict: %s\n", res.verdict)
	for _, line := range res.extra {
		b.WriteString(line + "\n")
	}
	fmt.Fprintf(&b, "next: %s\n", res.next)
	if len(res.detail) > 0 {
		b.WriteString("\n## Detail\n\n" + strings.Join(res.detail, "\n") + "\n")
	}
	path := filepath.Join(r.dir(res.version), res.file)
	return path, writeFileAtomic(path, []byte(b.String()))
}

func (r *release) finish(res stepResult) (int, error) {
	if res.file != "" && res.version != "" {
		path, err := r.write(res)
		if err != nil {
			return 0, err
		}
		res.evidence = path
	}
	lines := append([]string{}, res.subject...)
	lines = append(lines, res.findings[:min(len(res.findings), maxFindings)]...)
	if more := len(res.findings) - maxFindings; more > 0 {
		lines = append(lines, fmt.Sprintf("  ... %d more in the evidence file", more))
	}
	if res.refused != "" {
		lines = append(lines, "refused: "+res.refused)
	} else {
		lines = append(lines, "verdict: "+res.verdict)
	}
	lines = append(lines, res.extra...)
	lines = append(lines, "evidence: "+noneIfEmpty(res.evidence), "next: "+res.next)
	for _, line := range lines {
		fmt.Fprintln(r.out, clip(line, maxLine))
	}
	return res.code, nil
}

func fileLine(path, prefix string) string {
	data, _ := os.ReadFile(path)
	for _, line := range strings.Split(string(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), prefix); ok {
			return v
		}
	}
	return ""
}

func (r *release) stepAccept(version, reason string) (int, error) {
	testsFile := filepath.Join(r.dir(version), "tests.md")
	verdict, fingerprint := fileLine(testsFile, "verdict: "), fileLine(testsFile, "fingerprint: ")
	reason = plainText(reason, 300)
	res := stepResult{version: version, code: 1, evidence: testsFile, next: r.cmd("tests", pinArg(version))}
	switch {
	case verdict == "" || fingerprint == "":
		res.refused, res.evidence = "no test result of "+version+" is on file; nothing to accept", ""
	case verdict == "green" || verdict == "pending":
		res.refused = "the tests of " + version + " are " + verdict + "; nothing to accept"
	case reason == "":
		res.refused, res.next = `reason="..." is empty; the owner's reason is recorded with the acceptance`, r.cmd("accept", version, `reason="..."`)
	}
	if res.refused != "" {
		return r.finish(res)
	}
	path := filepath.Join(r.dir(version), "accept.md")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if _, err := fmt.Fprintf(f, "accepted %s | %s | %s\n", r.clock().Format(time.RFC3339), fingerprint, reason); err != nil {
		return 0, err
	}
	fmt.Fprintf(r.out, "accepted: %s/%s %s, tests %s\nevidence: %s\nnext: %s\n", r.project, r.app, version, fingerprint, path, r.cmd("candidate", pinArg(version)))
	return 0, nil
}

// acceptance returns the owner's acceptance of exactly this test result, the newest one on file.
func acceptance(dir, fingerprint string) string {
	data, _ := os.ReadFile(filepath.Join(dir, "accept.md"))
	found := ""
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), " | ", 3)
		if len(parts) == 3 && parts[1] == fingerprint {
			found = parts[0] + ": " + parts[2]
		}
	}
	return found
}

func newestFile(files []string) string {
	var newest string
	var written time.Time
	for _, f := range files {
		if info, err := os.Stat(f); err == nil && info.ModTime().After(written) {
			newest, written = f, info.ModTime()
		}
	}
	return newest
}

// tickDeploy returns the deploy a tick file names in its first line.
func tickDeploy(file string) string {
	deploy, _, _ := strings.Cut(fileLine(file, "watch: "), ", tick ")
	return deploy
}

var runNamed = regexp.MustCompile(`\brun \d+`)

// deployKey names the deploy of deploy.md as a tick's first line ends, "since <time> (run <id>)", or only "run <id>" when it reports no deploy.
func deployKey(file string) string {
	run := runNamed.FindString(fileLine(file, "deploy: "))
	at, _, _ := strings.Cut(fileLine(file, "deployed "), " ")
	if t0, err := time.Parse(time.RFC3339, at); err == nil {
		return fmt.Sprintf("since %s (%s)", hm(t0), run)
	}
	return run
}

// earlierTicks returns the tick files of an earlier deploy: the version folder keeps them when the version is deployed again, also by a rerun of the same run.
func earlierTicks(folder string) []string {
	ticks, _ := filepath.Glob(filepath.Join(folder, "watch-[0-9]*.md"))
	newest := newestFile(ticks)
	watched := tickDeploy(newest)
	deploy := filepath.Join(folder, "deploy.md")
	key := deployKey(deploy)
	same := key != "" && (strings.HasSuffix(watched, key) || runNamed.FindString(watched) == key)
	if newestFile([]string{newest, deploy}) == deploy && !same {
		return ticks
	}
	var earlier []string
	for _, f := range ticks {
		if tickDeploy(f) != watched {
			earlier = append(earlier, f)
		}
	}
	return earlier
}

func (r *release) stepStatus() (int, error) {
	files, _ := filepath.Glob(filepath.Join(r.root, "_release", r.project, r.app, "*", "*.md"))
	newest := newestFile(files)
	if newest == "" {
		fmt.Fprintf(r.out, "status: %s/%s has no release folder yet\nnext: %s\n", r.project, r.app, r.cmd("candidate"))
		return 0, nil
	}
	folder := filepath.Dir(newest)
	fmt.Fprintf(r.out, "status: %s/%s %s (%s)\n", r.project, r.app, filepath.Base(folder), folder)
	earlier := earlierTicks(folder)
	for _, f := range files {
		if filepath.Dir(f) == folder && !contains(earlier, f) {
			fmt.Fprintln(r.out, clip("  "+filepath.Base(f)+": "+noneIfEmpty(fileLine(f, "verdict: ")), maxLine))
		}
	}
	next := fileLine(newest, "next: ")
	if next == "" {
		next = r.cmd("candidate", pinArg(filepath.Base(folder)))
	}
	fmt.Fprintln(r.out, clip("next: "+next, maxLine))
	return 0, nil
}

func (r *release) stepCandidate(pin string) (int, error) {
	dr, err := r.cdRuns()
	if err != nil {
		return 0, err
	}
	cand, err := r.candidate(dr, pin)
	if err != nil {
		return 0, err
	}
	target, err := r.newestDeploy(dr, r.cfg.Envs.Target, "")
	if err != nil {
		return 0, err
	}
	version := cand.run.version
	head := concat([]string{r.candidateLine(cand)}, dr.notes)
	if target != nil && target.run.version == version {
		return r.finish(stepResult{subject: concat(head, []string{r.targetLine(target)}), verdict: "none",
			next: fmt.Sprintf("nothing to deploy: %s already runs %s", r.cfg.Envs.Target, version)})
	}
	tests, err := r.testsResult(dr, cand, target, pin)
	if err != nil {
		return 0, err
	}
	testsFile, err := r.write(tests.stepResult)
	if err != nil {
		return 0, err
	}
	// Gate 1: a test result that is not green goes no further without the owner's acceptance of exactly that result.
	gate := stepResult{subject: concat(head, tests.check), evidence: testsFile, next: tests.next, code: 1}
	accepted := acceptance(r.dir(version), tests.fingerprint)
	switch {
	case tests.verdict == "pending":
		gate.verdict, gate.code = "pending", 2
		return r.finish(gate)
	case tests.verdict != "green" && accepted == "":
		gate.refused = "the tests are not green and the owner has not accepted this result (" + tests.fingerprint + ")"
		return r.finish(gate)
	}
	tele, err := r.telemetryResult(dr, cand, pin)
	if err != nil {
		return 0, err
	}
	teleFile, err := r.write(tele)
	if err != nil {
		return 0, err
	}
	if tele.verdict == "pending" {
		gate.subject, gate.verdict, gate.evidence, gate.code = concat(gate.subject, tele.check), "pending", teleFile, 2
		gate.next = r.cmd("candidate", pinArg(pin)) + " once the soak time has passed"
		return r.finish(gate)
	}
	return r.showCandidate(cand, target, tests, tele, head, accepted)
}

// showCandidate prints the block the owner decides on; candidate.md is the receipt that it was shown.
func (r *release) showCandidate(cand, target *deployState, tests testsOutcome, tele stepResult, head []string, accepted string) (int, error) {
	version := cand.run.version
	res := stepResult{file: "candidate.md", version: version, findings: tele.findings, verdict: "clean",
		extra: []string{"deploy by hand: " + r.fill(r.def.DeployHow, version)},
		next:  "the owner decides. After the owner starts the deploy: " + r.cmd("deploy", "wait", pinArg(version))}
	behind := ""
	if target != nil {
		var err error
		if behind, res.detail, err = r.commitsOfDeploy(target.run.version, version); err != nil {
			return 0, err
		}
	}
	res.subject = concat(head, []string{r.targetLine(target) + behind}, tests.check)
	if accepted != "" {
		res.subject = append(res.subject, "  "+accepted)
	}
	res.subject = append(res.subject, tele.check...)
	if tests.verdict != "green" || tele.verdict != "ok" {
		res.verdict, res.code = "not-clean", 1
	}
	if tele.verdict != "ok" {
		res.extra = append(res.extra, r.dashboard()...)
	}
	return r.finish(res)
}
