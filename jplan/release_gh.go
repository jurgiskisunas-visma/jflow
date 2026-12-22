package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	runFields   = "databaseId,displayTitle,status,conclusion,createdAt,startedAt,updatedAt,attempt"
	runWindow   = 200
	lookupLimit = 60 * time.Second
	pollEvery   = time.Minute
	maxWait     = 25 * time.Minute
)

// A rerun keeps CreatedAt and moves StartedAt; UpdatedAt is the last change of the run, at or after the end of each of its jobs.
type ghRun struct {
	DatabaseID                                  int64
	DisplayTitle, Status, Conclusion, CreatedAt string
	StartedAt, UpdatedAt                        string
	Attempt                                     int
	workflow, env, version                      string
}

// attempt 0 is the newest one, whose jobs change with the run; an earlier attempt keeps its jobs.
type jobsKey struct {
	run     int64
	updated string
	attempt int
}

type ghJob struct{ Name, Status, Conclusion, CompletedAt string }

type deployRuns struct {
	runs  []ghRun
	notes []string
	full  bool
}

type deployState struct {
	run          ghRun
	outcome, job string
	t0           time.Time
	failedJobs   []string
}

type commitList struct {
	TotalCommits int `json:"total_commits"`
	BehindBy     int `json:"behind_by"`
	Commits      []struct{ SHA, Message string }
}

type testsOutcome struct {
	stepResult
	fingerprint string
}

func (r *release) repo() string { return r.cfg.Org + "/" + r.def.Repo }

func (r *release) gh(v any, args ...string) error {
	data, err := execCmd("", lookupLimit, "gh", args...)
	if err == nil && json.Unmarshal(data, v) != nil {
		err = errors.New("the output is not JSON")
	}
	if err != nil {
		return fmt.Errorf("gh %s %s: %s", args[0], args[1], plainText(err.Error(), 140))
	}
	return nil
}

// cdRuns lists the runs of every CD workflow of the app, the one that started last first, as they stood at the clock.
func (r *release) cdRuns() (deployRuns, error) {
	var dr deployRuns
	until := r.clock().Format(time.RFC3339)
	env, version := r.title.SubexpIndex("env"), r.title.SubexpIndex("version")
	for _, workflow := range r.def.CD {
		var page []ghRun
		if err := r.gh(&page, "run", "list", "-R", r.repo(), "--workflow", workflow, "--all", "--limit", strconv.Itoa(runWindow), "--json", runFields); err != nil {
			return dr, err
		}
		dr.full = dr.full || len(page) >= runWindow
		newest := true
		for _, run := range page {
			if run.CreatedAt > until {
				continue
			}
			if run.Status != "completed" {
				// Its jobs can change while UpdatedAt stays: every listing reads them again.
				delete(r.jobs, jobsKey{run: run.DatabaseID, updated: run.UpdatedAt})
			}
			m := r.title.FindStringSubmatch(run.DisplayTitle)
			if m == nil || !safeName.MatchString(m[version]) {
				if newest {
					dr.notes = append(dr.notes, fmt.Sprintf("note: the newest run of %s has a title that does not parse: run %d, %s", workflow, run.DatabaseID, plainText(run.DisplayTitle, 80)))
				}
			} else {
				run.workflow, run.env, run.version = workflow, m[env], m[version]
				dr.runs = append(dr.runs, run)
			}
			newest = false
		}
	}
	sort.SliceStable(dr.runs, func(i, j int) bool { return dr.runs[i].StartedAt > dr.runs[j].StartedAt })
	return dr, nil
}

// jobsOf reads the jobs of the newest attempt of a run (attempt 0) or of an earlier one.
func (r *release) jobsOf(run ghRun, attempt int) ([]ghJob, error) {
	// A rerun gives the same run new jobs, so the jobs read before it are not reused.
	key := jobsKey{run: run.DatabaseID, updated: run.UpdatedAt}
	args := []string{"run", "view", strconv.FormatInt(run.DatabaseID, 10), "-R", r.repo()}
	if attempt > 0 {
		key = jobsKey{run: run.DatabaseID, attempt: attempt}
		args = append(args, "--attempt", strconv.Itoa(attempt))
	}
	if jobs, seen := r.jobs[key]; seen {
		return jobs, nil
	}
	var view struct{ Jobs []ghJob }
	if err := r.gh(&view, append(args, "--json", "jobs")...); err != nil {
		return nil, err
	}
	r.jobs[key] = view.Jobs
	return view.Jobs, nil
}

// deployOf returns the deploy a run made in any attempt, judged by its deploy job: a green run can skip it and a red run can have deployed.
// Without one it gives the newest attempt's outcome, running while the run has not ended.
func (r *release) deployOf(run ghRun) (deployState, error) {
	newest, err := r.deployIn(run, 0)
	if err != nil || newest.outcome == "deployed" {
		return newest, err
	}
	// A rerun of every job lists only the new jobs: the deploy of an earlier attempt still serves.
	for attempt := run.Attempt - 1; attempt >= 1; attempt-- {
		if st, err := r.deployIn(run, attempt); err != nil || st.outcome == "deployed" {
			return st, err
		}
	}
	if run.Status != "completed" {
		return deployState{run: run, outcome: "running"}, nil
	}
	return newest, nil
}

func (r *release) deployIn(run ghRun, attempt int) (deployState, error) {
	st := deployState{run: run, outcome: "no-deploy"}
	jobs, err := r.jobsOf(run, attempt)
	if err != nil {
		return st, err
	}
	for _, j := range jobs {
		name := plainText(j.Name, 80)
		ran := j.Conclusion != "skipped" && j.Conclusion != ""
		switch {
		case !r.deployJob.MatchString(j.Name):
			if ran && j.Conclusion != "success" {
				st.failedJobs = append(st.failedJobs, name)
			}
		case j.Conclusion == "success":
			done, err := time.Parse(time.RFC3339, j.CompletedAt)
			if err != nil {
				return st, fmt.Errorf("run %d: deploy job %s has no completion time", run.DatabaseID, name)
			}
			if st.outcome != "deployed" || done.After(st.t0) {
				st.outcome, st.job, st.t0 = "deployed", name, done
			}
		case ran && st.outcome == "no-deploy":
			st.outcome, st.job = "failed", name
		}
	}
	return st, nil
}

// latestDeploy returns the matching run whose deploy job ended last by the limit; a rerun or a late approval deploys long after the run was created.
func (r *release) latestDeploy(dr deployRuns, limit time.Time, match func(ghRun) bool) (*deployState, error) {
	var latest *deployState
	until := limit.Format(time.RFC3339)
	for _, run := range dr.runs {
		// No run deploys before it was created or after its last update: those are not opened. Its start is no bound: a rerun of some jobs moves it past the deploy.
		if !match(run) || run.CreatedAt > until || (latest != nil && run.UpdatedAt <= latest.t0.Format(time.RFC3339)) {
			continue
		}
		st, err := r.deployOf(run)
		if err != nil {
			return nil, err
		}
		if st.outcome == "deployed" && !st.t0.After(limit) && (latest == nil || st.t0.After(latest.t0)) {
			latest = &st
		}
	}
	return latest, nil
}

func (r *release) newestDeploy(dr deployRuns, env, version string) (*deployState, error) {
	return r.latestDeploy(dr, r.clock(), func(run ghRun) bool { return run.env == env && (version == "" || run.version == version) })
}

func noDeploy(env, pin string) error {
	of := ""
	if pin != "" {
		of = " of " + pin
	}
	return fmt.Errorf("no deploy%s on %s in the last %d runs per workflow", of, env, runWindow)
}

func (r *release) candidate(dr deployRuns, pin string) (*deployState, error) {
	cand, err := r.newestDeploy(dr, r.cfg.Envs.Candidate, pin)
	if err == nil && cand == nil {
		err = noDeploy(r.cfg.Envs.Candidate, pin)
	}
	return cand, err
}

func (r *release) candidateLine(cand *deployState) string {
	return fmt.Sprintf("candidate: %s/%s %s on %s since %s (run %d)", r.project, r.app, cand.run.version, cand.run.env, hm(cand.t0), cand.run.DatabaseID)
}

func (r *release) targetLine(target *deployState) string {
	if target == nil {
		return fmt.Sprintf("%s now: no deploy in the last %d runs per workflow", r.cfg.Envs.Target, runWindow)
	}
	return fmt.Sprintf("%s now: %s since %s (run %d)", r.cfg.Envs.Target, target.run.version, hm(target.t0), target.run.DatabaseID)
}

func (r *release) commitsBetween(from, to string) (commitList, error) {
	var list commitList
	tag := func(version string) string { return strings.ReplaceAll(r.cfg.VersionTag, "{version}", version) }
	err := r.gh(&list, "api", "repos/"+r.repo()+"/compare/"+tag(from)+"..."+tag(to), "--jq", "{total_commits, behind_by, commits: [.commits[] | {sha, message: .commit.message}]}")
	return list, err
}

// commitsOfDeploy says how far the running version is behind the one to deploy, and what the deploy would remove when that one is older.
func (r *release) commitsOfDeploy(running, version string) (summary string, detail []string, err error) {
	added, err := r.commitsBetween(running, version)
	if err != nil {
		return "", nil, err
	}
	summary = fmt.Sprintf("; %d commits behind", added.TotalCommits)
	detail = concat([]string{"commits since " + running + ":"}, added.lines())
	if added.BehindBy == 0 {
		return summary, detail, nil
	}
	removed, err := r.commitsBetween(version, running)
	if err != nil {
		return "", nil, err
	}
	summary += fmt.Sprintf(", %d commits ahead: the deploy would remove them", added.BehindBy)
	return summary, concat(detail, []string{"commits that would be removed:"}, removed.lines()), nil
}

func (c commitList) lines() []string {
	var lines []string
	for _, commit := range c.Commits {
		subject, _, _ := strings.Cut(commit.Message, "\n")
		lines = append(lines, "- "+short(plainText(commit.SHA, 40))+" "+plainText(subject, 100))
	}
	if more := c.TotalCommits - len(c.Commits); more > 0 {
		lines = append(lines, fmt.Sprintf("- and %d more", more))
	}
	return lines
}

func lastNumber(expr string, log []byte) (int, bool) {
	if expr == "" {
		return 0, false
	}
	all := regexp.MustCompile(expr).FindAllSubmatch(log, -1)
	if len(all) == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(string(all[len(all)-1][1]))
	return n, err == nil
}

type testCounts struct {
	text           string
	passed, failed int
	counted        bool
}

// countTests reads the counts from the run log: a green run that ran no test must not pass.
func (r *release) countTests(run ghRun) (testCounts, error) {
	log, err := execCmd("", lookupLimit, "gh", "run", "view", strconv.FormatInt(run.DatabaseID, 10), "-R", r.cfg.Org+"/"+r.cfg.Tests.Repo, "--log")
	if err != nil {
		return testCounts{}, fmt.Errorf("gh run view --log: %s", plainText(err.Error(), 140))
	}
	patterns := r.cfg.Tests.Log
	passed, okPassed := lastNumber(patterns.Passed, log)
	failed, okFailed := lastNumber(patterns.Failed, log)
	if !okPassed || !okFailed {
		return testCounts{}, nil
	}
	text := fmt.Sprintf("%d passed, %d failed", passed, failed)
	if skipped, ok := lastNumber(patterns.Skipped, log); ok {
		text += fmt.Sprintf(", %d skipped", skipped)
	}
	text += fmt.Sprintf(" (run %d)", run.DatabaseID)
	if patterns.Retried != "" && failed == 0 {
		if all := regexp.MustCompile(patterns.Retried).FindAllSubmatch(log, -1); len(all) > 0 {
			text += fmt.Sprintf("; %d passed on retry", len(strings.Split(string(all[len(all)-1][1]), "|")))
		}
	}
	return testCounts{text, passed, failed, true}, nil
}

func (r *release) testRuns(env, version string, since time.Time) (string, []ghRun, error) {
	title := strings.NewReplacer("{env}", env, "{tests}", r.def.Tests, "{version}", version).Replace(r.cfg.Tests.Title)
	var page, runs []ghRun
	if err := r.gh(&page, "run", "list", "-R", r.cfg.Org+"/"+r.cfg.Tests.Repo, "--workflow", r.cfg.Tests.Workflow, "--all",
		"--created", ">="+since.UTC().Format("2006-01-02"), "--limit", "1000", "--json", runFields); err != nil {
		return title, nil, err
	}
	until := r.clock().Format(time.RFC3339)
	for _, run := range page {
		if run.DisplayTitle == title && run.CreatedAt <= until {
			runs = append(runs, run)
		}
	}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].CreatedAt > runs[j].CreatedAt })
	return title, runs, nil
}

type testsJudgement struct {
	verdict, line, fingerprint string
	detail                     []string
}

// judgeNewest judges the newest completed run; failedEarlier holds the ids of older runs that did not succeed.
func (r *release) judgeNewest(newest ghRun, failedEarlier []string) (verdict, line string, notGood []string, err error) {
	id := strconv.FormatInt(newest.DatabaseID, 10)
	counts, err := r.countTests(newest)
	if err != nil {
		return "", "", nil, err
	}
	withNewest := append([]string{id}, failedEarlier...)
	switch {
	case newest.Conclusion != "success" && counts.counted:
		return "red", counts.text, withNewest, nil
	case newest.Conclusion != "success":
		return "red", "run " + id + " concluded " + plainText(newest.Conclusion, 30), withNewest, nil
	case !counts.counted:
		return "uncounted", "run " + id + " succeeded but its log has no count lines", withNewest, nil
	case counts.passed == 0 || counts.failed > 0:
		return "red", counts.text, withNewest, nil
	case len(failedEarlier) > 0:
		return "mixed", counts.text, failedEarlier, nil
	}
	return "green", counts.text, nil, nil
}

// passed holds an earlier run to the rule of the newest one: a successful conclusion alone does not make it good.
func (r *release) passed(run ghRun) (bool, error) {
	if run.Conclusion != "success" {
		return false, nil
	}
	counts, err := r.countTests(run)
	return counts.counted && counts.passed > 0 && counts.failed == 0, err
}

// judgeTests gives the verdict, the line to show and the fingerprint an owner acceptance is tied to.
func (r *release) judgeTests(env, version string, since time.Time) (testsJudgement, error) {
	title, runs, err := r.testRuns(env, version, since)
	if err != nil {
		return testsJudgement{}, err
	}
	day := since.UTC().Format("2006-01-02")
	j := testsJudgement{detail: []string{"title: " + title, "since: " + day}}
	var notGood []string
	for i, run := range runs {
		j.detail = append(j.detail, fmt.Sprintf("run %d: %s %s, created %s", run.DatabaseID, plainText(run.Status, 30), plainText(run.Conclusion, 30), plainText(run.CreatedAt, 30)))
		if i == 0 || run.Status != "completed" {
			continue
		}
		good, err := r.passed(run)
		if err != nil {
			return j, err
		}
		if !good {
			notGood = append(notGood, strconv.FormatInt(run.DatabaseID, 10))
		}
	}
	switch {
	case len(runs) == 0:
		j.verdict, j.line = "missing", "no run titled "+title+" since "+day
	case runs[0].Status != "completed":
		j.verdict, j.line = "pending", fmt.Sprintf("run %d is %s", runs[0].DatabaseID, plainText(runs[0].Status, 30))
	default:
		earlier := ""
		if len(notGood) > 0 {
			earlier = "; failed earlier: run " + strings.Join(notGood, ", run ")
		}
		if j.verdict, j.line, notGood, err = r.judgeNewest(runs[0], notGood); err != nil {
			return j, err
		}
		j.line += earlier
	}
	j.fingerprint = j.verdict + ":" + strings.Join(notGood, ",")
	j.line = upper(j.verdict, "green", "pending") + " - " + j.line
	j.detail = append(j.detail, "fingerprint: "+j.fingerprint)
	return j, nil
}

func (r *release) testsResult(dr deployRuns, cand, target *deployState, pin string) (testsOutcome, error) {
	version := cand.run.version
	j, err := r.judgeTests(cand.run.env, version, cand.t0)
	if err != nil {
		return testsOutcome{}, err
	}
	verdict, fingerprint := j.verdict, j.fingerprint
	res := stepResult{file: "tests.md", version: version, check: []string{"tests: " + j.line}, verdict: verdict, detail: j.detail, code: 1}
	res.subject = concat([]string{r.candidateLine(cand), r.targetLine(target)}, dr.notes, res.check)
	switch verdict {
	case "green":
		res.code, res.next = 0, r.cmd("candidate", pinArg(pin))
	case "pending":
		res.code, res.next = 2, r.cmd("tests", pinArg(pin))+" in a few minutes"
	default:
		res.next = "investigate, write tests-investigation.md beside the evidence file, show the owner; only on the owner's yes: " + r.cmd("accept", version, `reason="..."`)
	}
	return testsOutcome{res, fingerprint}, nil
}

func (r *release) stepTests(pin string) (int, error) {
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
	tests, err := r.testsResult(dr, cand, target, pin)
	if err != nil {
		return 0, err
	}
	return r.finish(tests.stepResult)
}

// newestRun judges the run that started last by its newest attempt: a rerun that deployed nothing did not deploy, whatever an earlier attempt did.
func (r *release) newestRun(dr deployRuns, env, pin string) (*deployState, error) {
	for _, run := range dr.runs {
		if run.env == env && (pin == "" || run.version == pin) {
			st, err := r.deployIn(run, 0)
			return &st, err
		}
	}
	return nil, nil
}

func (r *release) stepDeploy(pin string, wait bool) (int, error) {
	for poll := 1; ; poll++ {
		dr, err := r.cdRuns()
		if err != nil {
			return 0, err
		}
		st, err := r.newestRun(dr, r.cfg.Envs.Target, pin)
		if err != nil {
			return 0, err
		}
		current, err := r.newestDeploy(dr, r.cfg.Envs.Target, "")
		if err != nil {
			return 0, err
		}
		res, err := r.deployResult(dr, st, current, pin)
		if err != nil {
			return 0, err
		}
		if res.code != 2 || !wait || poll > int(maxWait/pollEvery) {
			return r.finish(res)
		}
		fmt.Fprintf(r.out, "poll %d: %s\n", poll, clip(res.subject[0], maxLine-10))
		sleep(pollEvery)
	}
}

// notStarted gives the line for a run that is not listed yet: no run at all, or for a pin only a run that ended before the owner was shown the version.
func (r *release) notStarted(st *deployState, pin string) string {
	env := r.cfg.Envs.Target
	switch {
	case st == nil:
		return strings.TrimSpace(fmt.Sprintf("deploy: %s/%s has no run on %s %s", r.project, r.app, env, pin))
	case pin == "" || st.run.Status != "completed":
		return ""
	}
	shown := r.shownAt(pin)
	// A run that waited for approval while the version was shown again, or an old run the owner reran, ends after the receipt.
	ended, err := time.Parse(time.RFC3339, st.run.UpdatedAt)
	if shown.IsZero() || err != nil || ended.After(shown) {
		return ""
	}
	return fmt.Sprintf("deploy: %s/%s %s has no run on %s since it was shown %s; run %d ended before", r.project, r.app, pin, env, hm(shown), st.run.DatabaseID)
}

// afterNoDeploy names the last real deploy: rollback takes that one as current and shows the version before it, not the one to restore.
func (r *release) afterNoDeploy(current *deployState) string {
	env := r.cfg.Envs.Target
	if current == nil {
		return fmt.Sprintf("the owner checks the run; no deploy succeeded on %s in the last %d runs per workflow", env, runWindow)
	}
	return fmt.Sprintf("the owner checks the run; the last deploy that succeeded on %s is %s (run %d), %s shows the version before it",
		env, current.run.version, current.run.DatabaseID, r.cmd("rollback"))
}

func (r *release) deployResult(dr deployRuns, st, current *deployState, pin string) (stepResult, error) {
	env := r.cfg.Envs.Target
	res := stepResult{file: "deploy.md", version: pin, verdict: "not-started", code: 2, next: r.cmd("deploy", "wait", pinArg(pin))}
	if line := r.notStarted(st, pin); line != "" {
		res.subject = append([]string{line}, dr.notes...)
		return res, nil
	}
	run := st.run
	res.version = run.version
	state := strings.TrimSpace(plainText(run.Status, 30) + " " + plainText(run.Conclusion, 30))
	res.subject = append([]string{fmt.Sprintf("deploy: %s/%s %s on %s, run %d is %s", r.project, r.app, run.version, env, run.DatabaseID, state)}, dr.notes...)
	res.detail = []string{fmt.Sprintf("run: https://github.com/%s/actions/runs/%d", r.repo(), run.DatabaseID), "workflow: " + run.workflow}
	check := r.afterNoDeploy(current)
	switch {
	case run.Status != "completed":
		// A run that is being rerun has not ended, also when the deploy it made before counts.
		res.verdict = "running"
	case st.outcome == "failed":
		res.verdict, res.code, res.next = "failed", 1, check
		res.subject = append(res.subject, fmt.Sprintf("deploy job %s did not succeed; what runs on %s now is not known from here", st.job, env))
	case st.outcome == "no-deploy":
		res.verdict, res.code, res.next = "no-deploy", 1, check
		res.subject = append(res.subject, "no deploy job succeeded in this run: nothing was deployed")
	default:
		return r.deployedResult(dr, st, res)
	}
	return res, nil
}

func (r *release) deployedResult(dr deployRuns, st *deployState, res stepResult) (stepResult, error) {
	run := st.run
	res.verdict, res.code, res.next = "deployed", 0, r.cmd("watch", "wait", pinArg(run.version))
	res.subject = append(res.subject, fmt.Sprintf("deployed %s by job %s", st.t0.Format(time.RFC3339), st.job))
	if run.Conclusion != "success" {
		res.verdict, res.code = "deployed-with-failures", 1
		res.subject = append(res.subject, "other jobs did not succeed: "+noneIfEmpty(strings.Join(st.failedJobs, ", ")))
	}
	shown, err := r.gateShown(dr, st)
	if err == nil && !shown {
		res.code = 1
		res.extra = []string{"gate: NOT SHOWN - no candidate.md or rollback.md for " + run.version + " newer than the deploy it replaced: this deploy went out without the candidate block"}
	}
	return res, err
}

// replacedDeploy returns the deploy this one replaced: the newest deploy of another version before it on its environment.
func (r *release) replacedDeploy(dr deployRuns, dep *deployState) (*deployState, error) {
	return r.latestDeploy(dr, dep.t0, func(run ghRun) bool { return run.env == dep.run.env && run.version != dep.run.version })
}

// gateShown reports whether the owner was shown this version since the deploy it replaced: the version folder also keeps the receipts of an earlier deploy of that version.
func (r *release) gateShown(dr deployRuns, st *deployState) (bool, error) {
	replaced, err := r.replacedDeploy(dr, st)
	if err != nil {
		return false, err
	}
	shown := r.shownAt(st.run.version)
	return !shown.IsZero() && (replaced == nil || shown.After(replaced.t0)), nil
}

// shownAt returns when the owner was last shown the version, by its receipt candidate.md or rollback.md; zero without one.
func (r *release) shownAt(version string) time.Time {
	var shown time.Time
	for _, name := range []string{"candidate.md", "rollback.md"} {
		file := filepath.Join(r.dir(version), name)
		if info, err := os.Stat(file); err == nil && fileLine(file, "verdict: ") != "" && info.ModTime().After(shown) {
			shown = info.ModTime()
		}
	}
	return shown
}

func (r *release) stepRollback() (int, error) {
	dr, err := r.cdRuns()
	if err != nil {
		return 0, err
	}
	env := r.cfg.Envs.Target
	current, err := r.newestDeploy(dr, env, "")
	if err != nil {
		return 0, err
	}
	if current == nil {
		return 0, noDeploy(env, "")
	}
	previous, err := r.replacedDeploy(dr, current)
	if err != nil {
		return 0, err
	}
	res := stepResult{subject: append([]string{fmt.Sprintf("rollback: %s/%s, %s", r.project, r.app, r.targetLine(current))}, dr.notes...), verdict: "none", code: 1,
		next: "the owner decides; the previous version is not in the runs read"}
	if previous == nil {
		reason := "no earlier deploy of another version on " + env
		if dr.full {
			reason = fmt.Sprintf("the previous deploy on %s is older than the last %d runs per workflow", env, runWindow)
		}
		res.subject = append(res.subject, reason)
		return r.finish(res)
	}
	commits, err := r.commitsBetween(previous.run.version, current.run.version)
	if err != nil {
		return 0, err
	}
	res.file, res.version, res.verdict, res.code = "rollback.md", previous.run.version, "target", 0
	res.subject = append(res.subject, fmt.Sprintf("previous: %s, deployed %s (run %d); %d commits would be removed", previous.run.version, hm(previous.t0), previous.run.DatabaseID, commits.TotalCommits))
	if r.def.RollbackNote != "" {
		res.subject = append(res.subject, "note: "+r.def.RollbackNote)
	}
	res.extra = []string{"deploy by hand: " + r.fill(r.def.DeployHow, previous.run.version)}
	res.detail = append([]string{"commits that would be removed:"}, commits.lines()...)
	res.next = "the owner deploys. After the owner starts the deploy: " + r.cmd("deploy", "wait", pinArg(previous.run.version))
	return r.finish(res)
}
