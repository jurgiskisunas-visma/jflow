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

const tnaWorkflow = "CD ATO TNA Container"

func releaseOf(t *testing.T, root, app string) *release {
	t.Helper()
	r, err := loadRelease(root, []string{app})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (f *releaseFake) run(id int64) ghRun {
	f.t.Helper()
	for _, runs := range f.runs {
		for _, run := range runs {
			if run.DatabaseID == id {
				return run
			}
		}
	}
	f.t.Fatalf("no run %d in the fixtures", id)
	return ghRun{}
}

func TestReleaseRunTitleGivesTheEnvironmentAndTheVersion(t *testing.T) {
	root, f := releaseFixture(t)
	good := ghRun{DatabaseID: 3, DisplayTitle: "CD ATO Core Container #3 - stage 20261218.150239", Status: "completed", CreatedAt: "2026-12-18T15:00:00Z", StartedAt: "2026-12-18T15:00:00Z", UpdatedAt: "2026-12-18T15:10:00Z"}
	noVersion := ghRun{DatabaseID: 2, DisplayTitle: "CD ATO Core Container #2 - stage", Status: "completed", CreatedAt: "2026-12-18T14:00:00Z"}
	otherEnv := ghRun{DatabaseID: 1, DisplayTitle: "CD ATO Core Container #1 - dev 20261218.120000", Status: "completed", CreatedAt: "2026-12-18T13:00:00Z"}
	f.runs = map[string][]ghRun{coreWorkflow: {good, noVersion, otherEnv}}
	dr, err := releaseOf(t, root, "core").cdRuns()
	if err != nil || len(dr.runs) != 1 || dr.runs[0].env != "stage" || dr.runs[0].version != "20261218.150239" || dr.runs[0].workflow != coreWorkflow || len(dr.notes) != 0 {
		t.Fatalf("err %v, runs %+v, notes %v", err, dr.runs, dr.notes)
	}

	noVersion.CreatedAt = "2026-12-18T16:00:00Z"
	f.runs = map[string][]ghRun{coreWorkflow: {noVersion, good}}
	f.jobs["3"] = []ghJob{{Name: "Step 3 - Deploy Core", Status: "completed", Conclusion: "success", CompletedAt: "2026-12-18T15:10:00Z"}}
	out, code := rel(root, "tests", "core")
	wantRelease(t, out, code, 1, "candidate: ato/core 20261218.150239 on stage since 2026-12-18 15:10Z (run 3)\n", "prod now: no deploy in the last 200 runs per workflow\n",
		"note: the newest run of CD ATO Core Container has a title that does not parse: run 2, CD ATO Core Container #2 - stage\n", "verdict: missing\n")
}

func TestReleaseDeployIsJudgedByTheDeployJobNotByTheRunConclusion(t *testing.T) {
	root, f := releaseFixture(t)
	for _, c := range []struct {
		app          string
		run          int64
		outcome, job string
		t0           string
	}{
		{"core", 45194635912, "no-deploy", "", ""},
		{"tna", 49260600521, "deployed", "Step 3 - Deploy TNA Containers", "2026-12-14T10:10:03Z"},
		{"core", 49307282338, "failed", "Step 3 - Deploy Core DB + containers", ""},
		{"tna", 49308270894, "no-deploy", "", ""},
		{"core", 50759266385, "running", "", ""},
		{"core", 50328524595, "deployed", "Step 3 - Deploy Core DB + containers", "2026-12-18T15:43:17Z"},
	} {
		run := f.run(c.run)
		st, err := releaseOf(t, root, c.app).deployOf(run)
		t0 := ""
		if !st.t0.IsZero() {
			t0 = st.t0.Format(time.RFC3339)
		}
		if err != nil || st.outcome != c.outcome || st.job != c.job || t0 != c.t0 {
			t.Errorf("run %d (%s %s): outcome %s, job %q, t0 %s, err %v", c.run, run.Status, run.Conclusion, st.outcome, st.job, t0, err)
		}
	}
}

func (f *releaseFake) edit(id int64, change func(run *ghRun)) {
	f.t.Helper()
	for _, runs := range f.runs {
		for i := range runs {
			if runs[i].DatabaseID == id {
				change(&runs[i])
				return
			}
		}
	}
	f.t.Fatalf("no run %d in the fixtures", id)
}

func TestReleaseProductionNowCountsTheDeployOfARunThatIsBeingRerun(t *testing.T) {
	root, f := releaseFixture(t)
	prodNow := "prod now: 20261217.144153 since 2026-12-18 09:09Z (run 50261832263)\n"
	// A rerun of some jobs lists the others again as they ended.
	f.edit(50261832263, func(run *ghRun) {
		run.Status, run.Conclusion, run.Attempt, run.StartedAt, run.UpdatedAt = "in_progress", "", 2, "2026-12-21T06:45:00Z", "2026-12-21T06:45:10Z"
	})
	out, code := rel(root, "tests", "core")
	wantRelease(t, out, code, 0, prodNow)
	out, code = rel(root, "deploy", "core")
	wantRelease(t, out, code, 2, "run 50261832263 is in_progress\n", "verdict: running\n")

	f.rerunAll(50261832263, "2026-12-21T06:45:00Z")
	out, code = rel(root, "tests", "core")
	wantRelease(t, out, code, 0, prodNow)

	f.jobs["50261832263"] = []ghJob{{Name: "Step 3 - Deploy Core (DB + containers)", Status: "completed", Conclusion: "success", CompletedAt: "2026-12-21T06:49:00Z"}}
	out, code = rel(root, "tests", "core")
	wantRelease(t, out, code, 0, "prod now: 20261217.144153 since 2026-12-21 06:49Z (run 50261832263)\n")

	f.jobs["50261832263 --attempt 1"] = []ghJob{{Name: "Step 3 - Deploy Core (DB + containers)", Status: "completed", Conclusion: "failure", CompletedAt: "2026-12-18T09:09:05Z"}}
	f.jobs["50261832263"] = []ghJob{}
	out, code = rel(root, "tests", "core")
	wantRelease(t, out, code, 0, "prod now: 20261217.102949 since 2026-12-17 15:47Z (run 50040263611)\n")
}

func TestReleaseProductionNowKeepsTheDeployOfAnEarlierAttemptAfterARerunThatDeployedNothing(t *testing.T) {
	root, f := releaseFixture(t)
	f.telemetry = recorded(t, "telemetry-tna.json", nil)
	prodNow := "prod now: 20261217.144153 since 2026-12-18 09:09Z (run 50261832263)\n"
	f.rerunAll(50261832263, "2026-12-21T06:45:00Z")
	f.jobs["50261832263"] = []ghJob{{Name: "Step 1 - Determine Environment", Status: "completed", Conclusion: "cancelled"}}
	f.edit(50261832263, func(run *ghRun) {
		run.Status, run.Conclusion, run.UpdatedAt = "completed", "cancelled", "2026-12-21T06:46:00Z"
	})
	out, code := rel(root, "tests", "core")
	wantRelease(t, out, code, 0, prodNow)
	out, code = rel(root, "rollback", "core")
	wantRelease(t, out, code, 0, "previous: 20261217.102949, deployed 2026-12-17 15:47Z (run 50040263611)")
	out, code = rel(root, "watch", "core", "version=20261217.144153")
	wantRelease(t, out, code, 0, "watch: ato/core 20261217.144153 on prod since 2026-12-18 09:09Z (run 50261832263), tick 4 of 4")
	out, code = rel(root, "deploy", "core", "version=20261217.144153")
	wantRelease(t, out, code, 1, "run 50261832263 is completed cancelled\n", "verdict: no-deploy\n")

	f.jobs["50261832263 --attempt 2"] = f.jobs["50261832263"]
	f.jobs["50261832263"] = []ghJob{{Name: "Step 1 - Determine Environment", Status: "in_progress"}}
	f.edit(50261832263, func(run *ghRun) {
		run.Status, run.Conclusion, run.Attempt, run.StartedAt, run.UpdatedAt = "in_progress", "", 3, "2026-12-21T06:48:00Z", "2026-12-21T06:48:00Z"
	})
	out, code = rel(root, "tests", "core")
	wantRelease(t, out, code, 0, prodNow)
}

func TestReleaseNewestDeployMergesTheWorkflowsAndSkipsRunsThatDidNotDeploy(t *testing.T) {
	root, f := releaseFixture(t)
	for _, c := range []struct {
		app, clock, env, version string
		run                      int64
	}{
		{"core", "2026-12-21T06:50:00Z", "prod", "", 50261832263},
		{"core", "2026-11-25T00:00:00Z", "prod", "", 45390436352},
		{"core", "2026-11-24T10:00:00Z", "prod", "", 45197266396},
		{"core", "2026-11-23T15:00:00Z", "prod", "", 0},
		{"core", "2026-12-21T06:50:00Z", "stage", "20261215.083119", 49507623172},
		{"tna", "2026-12-14T15:00:00Z", "prod", "", 49272739387},
		{"tna", "2026-12-14T10:30:00Z", "prod", "", 49260600521},
		{"core", "2026-11-01T00:00:00Z", "stage", "", 0},
	} {
		f.at(c.clock)
		r := releaseOf(t, root, c.app)
		dr, err := r.cdRuns()
		if err != nil {
			t.Fatal(err)
		}
		dep, err := r.newestDeploy(dr, c.env, c.version)
		got := int64(0)
		if dep != nil {
			got = dep.run.DatabaseID
		}
		if err != nil || got != c.run {
			t.Errorf("%s %s %s %s: run %d, want %d, err %v", c.app, c.clock, c.env, c.version, got, c.run, err)
		}
	}
	out, code := rel(root, "tests", "core")
	wantRelease(t, out, code, 1, "blocked: no deploy on stage in the last 200 runs per workflow\n")
}

// rerun makes a recorded run deploy again: GitHub keeps its creation time and moves its start and its last update.
func (f *releaseFake) rerun(id int64, started, deployed string) {
	for _, runs := range f.runs {
		for i := range runs {
			if runs[i].DatabaseID == id {
				runs[i].StartedAt, runs[i].UpdatedAt = started, deployed
			}
		}
	}
	jobs := f.jobs[fmt.Sprint(id)]
	for i := range jobs {
		if jobs[i].Conclusion == "success" {
			jobs[i].CompletedAt = deployed
		}
	}
}

func TestReleaseProductionNowFollowsTheDeployTimeNotTheRunCreation(t *testing.T) {
	root, f := releaseFixture(t)
	f.at("2026-12-17T17:00:00Z")
	f.rerun(49502656436, "2026-12-17T16:30:00Z", "2026-12-17T16:40:00Z")
	f.compare["core/20261217.102949...20261215.081213"] = json.RawMessage(`{"total_commits": 0, "commits": []}`)
	out, code := rel(root, "rollback", "core")
	wantRelease(t, out, code, 0, "rollback: ato/core, prod now: 20261215.081213 since 2026-12-17 16:40Z (run 49502656436)\n",
		"previous: 20261217.102949, deployed 2026-12-17 15:47Z (run 50040263611); 0 commits would be removed\n")
	out, code = rel(root, "tests", "core")
	wantRelease(t, out, code, 1, "candidate: ato/core 20261217.102949 on stage since 2026-12-17 11:01Z (run 50036425311)\n", "prod now: 20261215.081213 since 2026-12-17 16:40Z (run 49502656436)\n")
}

func TestReleaseRollbackCountsThePreviousDeployOfARunThatWasRerunInPartSince(t *testing.T) {
	root, f := releaseFixture(t)
	// A rerun of some jobs moves the start of the run past the end of its deploy job.
	f.edit(50040263611, func(run *ghRun) {
		run.Attempt, run.StartedAt, run.UpdatedAt = 4, "2026-12-19T10:00:00Z", "2026-12-19T10:01:00Z"
	})
	out, code := rel(root, "rollback", "core")
	wantRelease(t, out, code, 0, "previous: 20261217.102949, deployed 2026-12-17 15:47Z (run 50040263611); 2 commits would be removed\n")
}

func TestReleaseTestsVerdicts(t *testing.T) {
	stage := func(app, version string) string { return "Playwright UI Tests stage | " + app + " | " + version }
	counted := func(passed, failed int) string {
		return fmt.Sprintf("  passed: %d\n  failed: %d\n  skipped: 0\n", passed, failed)
	}
	for _, c := range []struct {
		name, app, version         string
		add                        []ghRun
		log                        string
		verdict, line, fingerprint string
	}{
		{name: "green", app: "core", version: "20261218.150239", verdict: "green", fingerprint: "green:",
			line: "green - 26 passed, 0 failed, 1 skipped (run 50330697844); 2 passed on retry"},
		{name: "red", app: "core", version: "20261215.092554", verdict: "red", fingerprint: "red:49514322992",
			line: "RED - 27 passed, 1 failed, 1 skipped (run 49514322992)"},
		{name: "mixed", app: "recon", version: "20261218.082817", verdict: "mixed", fingerprint: "mixed:50259950749",
			line: "MIXED - 24 passed, 0 failed, 1 skipped (run 50290136286); 1 passed on retry; failed earlier: run 50259950749"},
		{name: "missing", app: "core", version: "20261218.999999", verdict: "missing", fingerprint: "missing:",
			line: "MISSING - no run titled Playwright UI Tests stage | core | 20261218.999999 since 2026-12-15"},
		{name: "pending", app: "core", version: "20261218.150239", verdict: "pending", fingerprint: "pending:", line: "pending - run 7 is queued",
			add: []ghRun{{DatabaseID: 7, Status: "queued", CreatedAt: "2026-12-19T10:00:00Z"}}},
		{name: "uncounted", app: "core", version: "20261218.150239", verdict: "uncounted", fingerprint: "uncounted:7", line: "UNCOUNTED - run 7 succeeded but its log has no count lines",
			add: []ghRun{{DatabaseID: 7, Status: "completed", Conclusion: "success", CreatedAt: "2026-12-19T10:00:00Z"}}, log: "Run tests\nDone\n"},
		{name: "zero passed", app: "core", version: "20261218.150239", verdict: "red", fingerprint: "red:7", line: "RED - 0 passed, 0 failed, 0 skipped (run 7)",
			add: []ghRun{{DatabaseID: 7, Status: "completed", Conclusion: "success", CreatedAt: "2026-12-19T10:00:00Z"}}, log: counted(0, 0)},
		{name: "a failed count on a green run", app: "core", version: "20261218.150239", verdict: "red", fingerprint: "red:7", line: "RED - 9 passed, 2 failed, 0 skipped (run 7)",
			add: []ghRun{{DatabaseID: 7, Status: "completed", Conclusion: "success", CreatedAt: "2026-12-19T10:00:00Z"}}, log: counted(9, 2)},
		{name: "red without counts", app: "core", version: "20261218.150239", verdict: "red", fingerprint: "red:7", line: "RED - run 7 concluded cancelled",
			add: []ghRun{{DatabaseID: 7, Status: "completed", Conclusion: "cancelled", CreatedAt: "2026-12-19T10:00:00Z"}}},
		{name: "a rerun that passed after two failures", app: "core", version: "20261215.092554", verdict: "mixed", fingerprint: "mixed:6,49514322992",
			line: "MIXED - 28 passed, 0 failed, 0 skipped (run 7); failed earlier: run 6, run 49514322992",
			add:  []ghRun{{DatabaseID: 6, Status: "completed", Conclusion: "failure", CreatedAt: "2026-12-15T11:00:00Z"}, {DatabaseID: 7, Status: "completed", Conclusion: "success", CreatedAt: "2026-12-15T12:00:00Z"}}, log: counted(28, 0)},
		{name: "an earlier run that succeeded with a failed count", app: "core", version: "20261218.150239", verdict: "mixed", fingerprint: "mixed:6",
			line: "MIXED - 26 passed, 0 failed, 1 skipped (run 50330697844); 2 passed on retry; failed earlier: run 6",
			add:  []ghRun{{DatabaseID: 6, Status: "completed", Conclusion: "success", CreatedAt: "2026-12-18T15:45:00Z"}}, log: counted(9, 2)},
		{name: "an earlier run that succeeded without counts", app: "core", version: "20261218.150239", verdict: "mixed", fingerprint: "mixed:6",
			line: "MIXED - 26 passed, 0 failed, 1 skipped (run 50330697844); 2 passed on retry; failed earlier: run 6",
			add:  []ghRun{{DatabaseID: 6, Status: "completed", Conclusion: "success", CreatedAt: "2026-12-18T15:45:00Z"}}, log: "Run tests\nDone\n"},
		{name: "an earlier run that passed", app: "core", version: "20261218.150239", verdict: "green", fingerprint: "green:",
			line: "green - 26 passed, 0 failed, 1 skipped (run 50330697844); 2 passed on retry",
			add:  []ghRun{{DatabaseID: 6, Status: "completed", Conclusion: "success", CreatedAt: "2026-12-18T15:45:00Z"}}, log: counted(12, 0)},
	} {
		root, f := releaseFixture(t)
		for _, run := range c.add {
			run.DisplayTitle = stage(c.app, c.version)
			f.addRun(testsWorkflow, run, c.log)
		}
		j, err := releaseOf(t, root, c.app).judgeTests("stage", c.version, time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC))
		if err != nil || j.verdict != c.verdict || j.line != c.line || j.fingerprint != c.fingerprint {
			t.Errorf("%s: verdict %s, fingerprint %s, err %v\n  line %s\n  want %s", c.name, j.verdict, j.fingerprint, err, j.line, c.line)
		}
	}
}

func TestReleaseTestsStepReadsTheRunsFromTheDayOfTheDeployAndWritesNothingWhenALookupFails(t *testing.T) {
	root, f := releaseFixture(t)
	out, code := rel(root, "tests", "core")
	wantRelease(t, out, code, 0, "candidate: ato/core 20261218.150239 on stage since 2026-12-18 15:43Z (run 50328524595)\n", "prod now: 20261217.144153 since 2026-12-18 09:09Z (run 50261832263)\n",
		"tests: green - 26 passed, 0 failed, 1 skipped (run 50330697844); 2 passed on retry\n", "verdict: green\n",
		"evidence: "+releaseFile(root, "core", "20261218.150239", "tests.md")+"\n", "next: jplan release candidate ato core\n")
	if f.called("gh run list -R Visma-AO-Solutions-AdvisoryTools/playwright.uitests --workflow Playwright UI Tests --all --created >=2026-12-18 --limit 1000") != 1 {
		t.Fatalf("calls: %v", f.calls)
	}
	file := readFile(t, releaseFile(root, "core", "20261218.150239", "tests.md"))
	for _, want := range []string{"verdict: green\n", "title: Playwright UI Tests stage | core | 20261218.150239\n", "run 50330697844: completed success, created 2026-12-18T15:48:36Z\n", "fingerprint: green:\n"} {
		if !strings.Contains(file, want) {
			t.Fatalf("tests.md lacks %q:\n%s", want, file)
		}
	}

	for _, prefix := range []string{"gh run list -R Visma-AO-Solutions-AdvisoryTools/core", "gh run view 50328524595", "gh run list -R Visma-AO-Solutions-AdvisoryTools/playwright.uitests", "gh run view 50330697844"} {
		root, f := releaseFixture(t)
		f.fail[prefix] = "HTTP 502: [bad](https://e.vil) gateway"
		out, code := rel(root, "tests", "core")
		wantRelease(t, out, code, 1, "blocked: gh run ", "HTTP 502: bad https: //e.vil gateway")
		if strings.Contains(out, "verdict:") || exists(releaseFile(root, "core", "20261218.150239", "tests.md")) {
			t.Fatalf("%s failed, yet a verdict was given:\n%s", prefix, out)
		}
	}
}

func TestReleaseListsTheRunsOfDisabledWorkflowsToo(t *testing.T) {
	root, f := releaseFixture(t)
	rel(root, "tests", "core")
	listings := 0
	for _, call := range f.calls {
		if !strings.HasPrefix(call, "gh run list ") {
			continue
		}
		listings++
		if !strings.Contains(call, " --all ") {
			t.Errorf("gh resolves no disabled workflow without --all: %s", call)
		}
	}
	if listings < 2 {
		t.Fatalf("the CD and the test listing were expected, calls: %v", f.calls)
	}
}

func TestReleaseDeployVerdicts(t *testing.T) {
	root, f := releaseFixture(t)
	out, code := rel(root, "deploy", "core", "version=20261217.144153")
	wantRelease(t, out, code, 1, "deploy: ato/core 20261217.144153 on prod, run 50261832263 is completed success\n", "deployed 2026-12-18T09:09:05Z by job Step 3 - Deploy Core DB + containers\n",
		"verdict: deployed\ngate: NOT SHOWN - no candidate.md or rollback.md for 20261217.144153", "next: jplan release watch ato core wait version=20261217.144153\n")

	os.WriteFile(releaseFile(root, "core", "20261217.144153", "candidate.md"), []byte("verdict: clean\n"), 0o644)
	out, code = rel(root, "deploy", "core")
	wantRelease(t, out, code, 0, "verdict: deployed\nevidence: "+releaseFile(root, "core", "20261217.144153", "deploy.md")+"\nnext: jplan release watch ato core wait version=20261217.144153\n")
	if strings.Contains(out, "gate:") {
		t.Fatalf("a version that was shown raises no gate line:\n%s", out)
	}

	f.at("2026-12-14T15:00:00Z")
	out, code = rel(root, "deploy", "core", "version=20261214.123844")
	wantRelease(t, out, code, 1, "run 49307282338 is completed failure\n", "deploy job Step 3 - Deploy Core DB + containers did not succeed; what runs on prod now is not known from here\n",
		"verdict: failed\n", "next: the owner checks the run; the last deploy that succeeded on prod is 20261214.100109 (run 49275473390), jplan release rollback ato core shows the version before it\n")
	f.at("2026-12-21T06:50:00Z")

	out, code = rel(root, "deploy", "core", "version=20991231.000000")
	wantRelease(t, out, code, 2, "deploy: ato/core has no run on prod 20991231.000000\n", "verdict: not-started\n", "next: jplan release deploy ato core wait version=20991231.000000\n")

	f.at("2026-11-23T14:35:00Z")
	out, code = rel(root, "deploy", "core")
	wantRelease(t, out, code, 1, "run 45194635912 is completed success\n", "no deploy job succeeded in this run: nothing was deployed\n", "verdict: no-deploy\n",
		"next: the owner checks the run; no deploy succeeded on prod in the last 200 runs per workflow\n")

	f.at("2026-12-14T14:30:00Z")
	out, code = rel(root, "deploy", "tna")
	wantRelease(t, out, code, 1, "run 49308270894 is completed cancelled\n", "verdict: no-deploy\n")

	f.at("2026-12-14T10:30:00Z")
	out, code = rel(root, "deploy", "tna")
	wantRelease(t, out, code, 1, "run 49260600521 is completed failure\n", "deployed 2026-12-14T10:10:03Z by job Step 3 - Deploy TNA Containers\n",
		"other jobs did not succeed: Step 2b - Create VCDM Issue prod, Step 5 - VCDM Post-Deploy & Confluence\n", "verdict: deployed-with-failures\n", "gate: NOT SHOWN", "next: jplan release watch ato tna wait version=20261214.084939\n")
}

func TestReleaseDeployWaitPollsUntilTheRunEndsOrTheLimit(t *testing.T) {
	root, f := releaseFixture(t)
	started := ghRun{DatabaseID: 50800000001, DisplayTitle: "CD ATO Core Container #390 - prod 20261218.150239", Status: "in_progress", CreatedAt: "2026-12-21T06:40:00Z"}
	f.addRun(coreWorkflow, started, "")
	out, code := rel(root, "deploy", "core")
	wantRelease(t, out, code, 2, "run 50800000001 is in_progress\n", "verdict: running\n", "next: jplan release deploy ato core wait\n")
	if len(f.slept) != 0 {
		t.Fatal("without wait, deploy does not sleep")
	}

	out, code = rel(root, "deploy", "core", "wait")
	wantRelease(t, out, code, 2, "poll 1: deploy: ato/core 20261218.150239 on prod, run 50800000001 is in_progress\n", "poll 25: ", "verdict: running\n")
	if len(f.slept) != 25 || f.slept[0] != time.Minute || strings.Contains(out, "poll 26") {
		t.Fatalf("slept %v:\n%s", f.slept, out)
	}
	if listings, views := f.called("gh run list -R Visma-AO-Solutions-AdvisoryTools/core --workflow "+coreWorkflow+" "), f.called("gh run view 50800000001 "); views != listings {
		t.Fatalf("the jobs of a run in progress are read once with every listing: %d listings, %d views", listings, views)
	}

	f.slept = nil
	f.onSleep = func() {
		if len(f.slept) == 2 {
			f.runs[coreWorkflow][0].Status, f.runs[coreWorkflow][0].Conclusion, f.runs[coreWorkflow][0].UpdatedAt = "completed", "success", "2026-12-21T07:15:00Z"
			f.jobs["50800000001"] = []ghJob{{Name: "Step 3 - Deploy Core (DB + containers)", Status: "completed", Conclusion: "success", CompletedAt: "2026-12-21T07:15:00Z"}}
		}
	}
	out, code = rel(root, "deploy", "core", "wait")
	wantRelease(t, out, code, 1, "poll 2: ", "run 50800000001 is completed success\n", "verdict: deployed\ngate: NOT SHOWN")
	if len(f.slept) != 2 || strings.Contains(out, "poll 3") {
		t.Fatalf("slept %v:\n%s", f.slept, out)
	}
}

func TestReleaseDeployOfAPinnedVersionWaitsForItsRunAndPinsTheWatch(t *testing.T) {
	root, f := releaseFixture(t)
	version := "20261218.150239"
	f.onSleep = func() {
		if len(f.slept) == 2 {
			f.addRun(coreWorkflow, ghRun{DatabaseID: 50800000001, DisplayTitle: "CD ATO Core Container #390 - prod " + version, Status: "completed", Conclusion: "success", CreatedAt: "2026-12-21T06:51:00Z", UpdatedAt: "2026-12-21T06:52:00Z"}, "")
			f.jobs["50800000001"] = []ghJob{{Name: "Step 3 - Deploy Core (DB + containers)", Status: "completed", Conclusion: "success", CompletedAt: "2026-12-21T06:52:00Z"}}
		}
	}
	out, code := rel(root, "deploy", "core", "wait", "version="+version)
	wantRelease(t, out, code, 1, "poll 1: deploy: ato/core has no run on prod "+version+"\n", "poll 2: ", "run 50800000001 is completed success\n", "verdict: deployed\n",
		"next: jplan release watch ato core wait version="+version+"\n")
	if strings.Contains(out, "50261832263") {
		t.Fatalf("the older deploy of another version was reported:\n%s", out)
	}
}

func TestReleaseDeployOfARollbackTargetWaitsForItsNewDeployNotTheOneThatWasReplaced(t *testing.T) {
	root, f := releaseFixture(t)
	version := "20261217.102949"
	rel(root, "rollback", "core")
	receiptWritten(t, releaseFile(root, "core", version, "rollback.md"), releaseNow)
	out, code := rel(root, "deploy", "core", "version="+version)
	wantRelease(t, out, code, 2, "deploy: ato/core 20261217.102949 has no run on prod since it was shown 2026-12-21 06:50Z; run 50040263611 ended before\n",
		"verdict: not-started\n", "next: jplan release deploy ato core wait version=20261217.102949\n")

	f.onSleep = func() {
		if len(f.slept) == 2 {
			f.rerun(50040263611, "2026-12-21T06:51:00Z", "2026-12-21T06:52:00Z")
		}
	}
	out, code = rel(root, "deploy", "core", "wait", "version="+version)
	wantRelease(t, out, code, 0, "poll 2: deploy: ato/core 20261217.102949 has no run on prod since ", "run 50040263611 is completed success\n",
		"deployed 2026-12-21T06:52:00Z by job Step 3 - Deploy Core DB + containers\n", "verdict: deployed\n", "next: jplan release watch ato core wait version="+version+"\n")
	if strings.Contains(out, "poll 3") || strings.Contains(out, "gate:") {
		t.Fatalf("the rerun of the old run is the deploy, and rollback.md showed it:\n%s", out)
	}
}

// rerunAll puts a recorded run into a rerun of every job: the job list holds only the new jobs, the attempt before keeps the recorded ones.
func (f *releaseFake) rerunAll(id int64, started string) {
	run := fmt.Sprint(id)
	f.jobs[run+" --attempt 1"] = f.jobs[run]
	f.jobs[run] = []ghJob{{Name: "Step 1 - Determine Environment", Status: "in_progress"}}
	f.edit(id, func(run *ghRun) {
		run.Status, run.Conclusion, run.Attempt, run.StartedAt, run.UpdatedAt = "in_progress", "", 2, started, started
	})
}

func TestReleaseDeployOfARollbackTargetIsRunningWhileItsOldRunIsRerun(t *testing.T) {
	root, f := releaseFixture(t)
	f.rerunAll(50040263611, "2026-12-21T06:45:00Z")
	out, code := rel(root, "deploy", "core", "version=20261217.102949")
	wantRelease(t, out, code, 2, "deploy: ato/core 20261217.102949 on prod, run 50040263611 is in_progress\n", "verdict: running\n")
}

func TestReleaseDeployGateCountsOnlyAReceiptWrittenSinceTheDeployThatWasReplaced(t *testing.T) {
	root, f := releaseFixture(t)
	version := "20261217.102949"
	receipt := releaseFile(root, "core", version, "candidate.md")
	os.MkdirAll(filepath.Dir(receipt), 0o755)
	if err := os.WriteFile(receipt, []byte("verdict: clean\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	written := func(at string) {
		t.Helper()
		when, err := time.Parse(time.RFC3339, at)
		if err == nil {
			err = os.Chtimes(receipt, when, when)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	f.rerun(50040263611, "2026-12-21T06:40:00Z", "2026-12-21T06:45:00Z")

	written("2026-12-17T11:10:00Z")
	out, code := rel(root, "deploy", "core", "version="+version)
	wantRelease(t, out, code, 1, "deployed 2026-12-21T06:45:00Z by job ", "verdict: deployed\ngate: NOT SHOWN - no candidate.md or rollback.md for 20261217.102949 newer than the deploy it replaced")

	written("2026-12-18T09:10:00Z")
	out, code = rel(root, "deploy", "core", "version="+version)
	wantRelease(t, out, code, 0, "verdict: deployed\nevidence: ")
	if strings.Contains(out, "gate:") {
		t.Fatalf("a receipt written after 20261217.144153 went to prod shows this deploy:\n%s", out)
	}

	f.at("2026-12-11T09:00:00Z")
	receipt = releaseFile(root, "tna", "20261210.150601", "candidate.md")
	os.MkdirAll(filepath.Dir(receipt), 0o755)
	os.WriteFile(receipt, []byte("verdict: clean\n"), 0o644)
	written("2026-12-01T00:00:00Z")
	out, code = rel(root, "deploy", "tna")
	wantRelease(t, out, code, 0, "verdict: deployed\nevidence: ")
}

func TestReleaseDeployGateCountsTheReceiptAcrossTwoRunsOfTheSameVersion(t *testing.T) {
	root, f := releaseFixture(t)
	receipt := releaseFile(root, "tna", "20261214.084939", "candidate.md")
	os.MkdirAll(filepath.Dir(receipt), 0o755)
	os.WriteFile(receipt, []byte("verdict: clean\n"), 0o644)
	shown := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	os.Chtimes(receipt, shown, shown)
	f.at("2026-12-14T11:30:00Z")
	out, code := rel(root, "deploy", "tna", "version=20261214.084939")
	wantRelease(t, out, code, 0, "run 49272739387 is completed success\n", "verdict: deployed\n")
	if strings.Contains(out, "gate:") {
		t.Fatalf("the earlier run of the same version is not the deploy this one replaced:\n%s", out)
	}
}

// receiptWritten dates a receipt at the fake clock, as the step would have written it then.
func receiptWritten(t *testing.T, file string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(file, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseDeployOfARollbackTargetIsNotStartedAfterAnOldRunOfItThatDidNotDeploy(t *testing.T) {
	version := "20261217.102949"
	for conclusion, jobs := range map[string][]ghJob{
		"cancelled": {},
		"failure":   {{Name: "Step 3 - Deploy Core (DB + containers)", Status: "completed", Conclusion: "failure", CompletedAt: "2026-12-17T16:39:00Z"}},
	} {
		root, f := releaseFixture(t)
		f.addRun(coreWorkflow, ghRun{DatabaseID: 50800000008, DisplayTitle: "CD ATO Core Container #360 - prod " + version, Status: "completed", Conclusion: conclusion,
			CreatedAt: "2026-12-17T16:30:00Z", UpdatedAt: "2026-12-17T16:39:00Z"}, "")
		f.jobs["50800000008"] = jobs
		rel(root, "rollback", "core")
		receiptWritten(t, releaseFile(root, "core", version, "rollback.md"), releaseNow)
		out, code := rel(root, "deploy", "core", "wait", "version="+version)
		wantRelease(t, out, code, 2, "poll 25: deploy: ato/core 20261217.102949 has no run on prod since it was shown 2026-12-21 06:50Z; run 50800000008 ended before\n", "verdict: not-started\n")
	}
}

func TestReleaseDeployReportsARunThatWaitedWhileTheVersionWasShownAgain(t *testing.T) {
	root, f := releaseFixture(t)
	version := "20261218.150239"
	f.addRun(coreWorkflow, ghRun{DatabaseID: 50800000019, DisplayTitle: "CD ATO Core Container #362 - prod " + version, Status: "completed", Conclusion: "success",
		CreatedAt: "2026-12-18T09:20:00Z", UpdatedAt: "2026-12-18T10:41:00Z"}, "")
	f.jobs["50800000019"] = []ghJob{{Name: "Step 3 - Deploy Core (DB + containers)", Status: "completed", Conclusion: "success", CompletedAt: "2026-12-18T10:40:00Z"}}
	file := releaseFile(root, "core", version, "candidate.md")
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte("verdict: clean\n"), 0o644)
	receiptWritten(t, file, time.Date(2026, 12, 18, 9, 30, 0, 0, time.UTC))
	f.at("2026-12-18T10:45:00Z")
	out, code := rel(root, "deploy", "core", "version="+version)
	wantRelease(t, out, code, 0, "run 50800000019 is completed success\n", "deployed 2026-12-18T10:40:00Z by job ", "verdict: deployed\n")
}

func TestReleaseDeployReportsAFailedRunOfThePinThatStartedAfterItWasShown(t *testing.T) {
	version := "20261218.150239"
	for name, receipt := range map[string]bool{"shown before the run": true, "no receipt": false} {
		root, f := releaseFixture(t)
		f.addRun(coreWorkflow, ghRun{DatabaseID: 50800000009, DisplayTitle: "CD ATO Core Container #361 - prod " + version, Status: "completed", Conclusion: "failure",
			CreatedAt: "2026-12-18T08:50:00Z", UpdatedAt: "2026-12-18T09:00:00Z"}, "")
		f.jobs["50800000009"] = []ghJob{{Name: "Step 3 - Deploy Core (DB + containers)", Status: "completed", Conclusion: "failure", CompletedAt: "2026-12-18T09:00:00Z"}}
		if receipt {
			file := releaseFile(root, "core", version, "candidate.md")
			os.MkdirAll(filepath.Dir(file), 0o755)
			os.WriteFile(file, []byte("verdict: clean\n"), 0o644)
			receiptWritten(t, file, time.Date(2026, 12, 18, 8, 40, 0, 0, time.UTC))
		}
		f.at("2026-12-18T09:20:00Z")
		out, code := rel(root, "deploy", "core", "version="+version)
		if code != 1 || !strings.Contains(out, "run 50800000009 is completed failure\n") || !strings.Contains(out, "verdict: failed\n") {
			t.Fatalf("%s: exit %d, the owner's failed run is reported as it is:\n%s", name, code, out)
		}
	}
}

func TestReleaseRollbackShowsThePreviousVersionThatReallyDeployed(t *testing.T) {
	root, f := releaseFixture(t)
	out, code := rel(root, "rollback", "core")
	wantRelease(t, out, code, 0, "rollback: ato/core, prod now: 20261217.144153 since 2026-12-18 09:09Z (run 50261832263)\n",
		"previous: 20261217.102949, deployed 2026-12-17 15:47Z (run 50040263611); 2 commits would be removed\n",
		"note: Images only: the database upgrade of the newer version stays. Check the removed commits for migrations first.\n", "verdict: target\n",
		"deploy by hand: https://github.com/Visma-AO-Solutions-AdvisoryTools/core/actions/workflows/cd-core-container.yml > Run workflow: environment=prod, repo_specific_tag=20261217.102949\n",
		"evidence: "+releaseFile(root, "core", "20261217.102949", "rollback.md")+"\n", "next: the owner deploys. After the owner starts the deploy: jplan release deploy ato core wait version=20261217.102949\n")
	if file := readFile(t, releaseFile(root, "core", "20261217.102949", "rollback.md")); !strings.Contains(file, "commits that would be removed:\n- 1111111 Change A #8990\n- 2222222 Change B #8991\n") {
		t.Fatalf("rollback.md:\n%s", file)
	}

	f.at("2026-12-15T12:00:00Z")
	out, code = rel(root, "rollback", "core")
	wantRelease(t, out, code, 0, "prod now: 20261215.081213 ", "previous: 20261214.100109, deployed 2026-12-14 11:35Z (run 49275473390); 1 commits would be removed\n")

	f.at("2026-12-14T15:00:00Z")
	out, code = rel(root, "rollback", "tna")
	wantRelease(t, out, code, 0, "prod now: 20261214.084939 since 2026-12-14 11:18Z (run 49272739387)\n", "previous: 20261210.150601, deployed 2026-12-11 08:21Z (run 48742847977); 1 commits would be removed\n",
		"note: Images only: database migrations of the newer version stay.\n")

	f.at("2026-12-11T09:00:00Z")
	out, code = rel(root, "rollback", "tna")
	wantRelease(t, out, code, 1, "prod now: 20261210.150601 ", "no earlier deploy of another version on prod\n", "verdict: none\n", "evidence: none\n")

	for i := 0; i < runWindow; i++ {
		f.runs[tnaWorkflow] = append(f.runs[tnaWorkflow], ghRun{DatabaseID: int64(1000 + i), DisplayTitle: "CD ATO TNA Container #1 - int 20261101.000000", Status: "completed", Conclusion: "success", CreatedAt: "2026-11-01T00:00:00Z"})
	}
	out, code = rel(root, "rollback", "tna")
	wantRelease(t, out, code, 1, "the previous deploy on prod is older than the last 200 runs per workflow\n", "verdict: none\n")
}
