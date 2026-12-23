package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

var startingThresholds = thresholds{NewMin: 3, SpikeMin: 10, SpikeFactor: 3, TotalFactor: 2}

// rendered reads a query file as jplan wrote it; a checkout with CRLF line endings gives the template CRLF.
func rendered(t *testing.T, root, version, name string) string {
	t.Helper()
	return strings.ReplaceAll(readFile(t, releaseFile(root, "core", version, name)), "\r\n", "\n")
}

func teleRows(counts ...string) []teleRow {
	var rows []teleRow
	for i := 0; i+3 < len(counts); i += 4 {
		rows = append(rows, teleRow{Part: counts[i], ID: counts[i+1], Window: counts[i+2], Baseline: counts[i+3]})
	}
	return rows
}

func TestJudgeTelemetryComparesPerRequestAgainstTheBaseline(t *testing.T) {
	sameLoad := []string{"total", "requests", "1000", "1000"}
	tenth := []string{"total", "requests", "100", "1000"}
	for _, c := range []struct {
		name          string
		minutes       float64
		rows          []string
		verdict       string
		fresh, spikes int
		quiet, totals int
	}{
		{name: "new at the floor", rows: append([]string{"problem", "A", "3", "0"}, sameLoad...), verdict: "unusual", fresh: 1},
		{name: "new below the floor", rows: append([]string{"problem", "A", "2", "0"}, sameLoad...), verdict: "ok", quiet: 1},
		{name: "spike at exactly the minimum", rows: append([]string{"problem", "A", "10", "3"}, sameLoad...), verdict: "unusual", spikes: 1},
		{name: "below the spike minimum", rows: append([]string{"problem", "A", "9", "1"}, sameLoad...), verdict: "ok"},
		{name: "exactly the spike factor", rows: append([]string{"problem", "A", "15", "5"}, sameLoad...), verdict: "ok"},
		{name: "above the spike factor", rows: append([]string{"problem", "A", "16", "5"}, sameLoad...), verdict: "unusual", spikes: 1},
		{name: "a known type at a tenth of the load", rows: append([]string{"problem", "A", "20", "100"}, tenth...), verdict: "ok"},
		{name: "a spike at a tenth of the load", rows: append([]string{"problem", "A", "31", "100"}, tenth...), verdict: "unusual", spikes: 1},
		{name: "server failures at exactly the total factor", rows: append([]string{"total", "serverFailures", "10", "5"}, sameLoad...), verdict: "ok"},
		{name: "server failures above the total factor", rows: append([]string{"total", "serverFailures", "11", "5"}, sameLoad...), verdict: "unusual", totals: 1},
		{name: "few server failures", rows: append([]string{"total", "serverFailures", "9", "0"}, sameLoad...), verdict: "ok"},
		{name: "error traces above the total factor", rows: append([]string{"total", "errorTraces", "21", "10"}, sameLoad...), verdict: "unusual", totals: 1},
		{name: "no requests in the baseline", rows: []string{"total", "requests", "50", "0", "problem", "A", "9", "0"}, verdict: "no-data"},
		{name: "no requests ten minutes after the deploy", minutes: 10, rows: []string{"total", "requests", "0", "1000"}, verdict: "no-data"},
		{name: "no requests sooner after the deploy", minutes: 9.9, rows: []string{"total", "requests", "0", "1000"}, verdict: "ok"},
	} {
		if c.minutes == 0 {
			c.minutes = 120
		}
		j, err := judgeTelemetry(teleRows(c.rows...), startingThresholds, c.minutes)
		if err != nil || j.verdict != c.verdict || len(j.fresh) != c.fresh || len(j.spikes) != c.spikes || len(j.quiet) != c.quiet || len(j.unusualTotals) != c.totals {
			t.Errorf("%s: verdict %s, %d new, %d spikes, %d below the floor, %d totals, err %v", c.name, j.verdict, len(j.fresh), len(j.spikes), len(j.quiet), len(j.unusualTotals), err)
		}
	}
}

func TestJudgeTelemetryJudgesByExceptionTypeWhenTheTelemetryShapeChanged(t *testing.T) {
	rows := []string{"total", "requests", "1000", "1000", "problem", "Boom at New.Shape", "50", "0", "type", "Boom", "50", "60"}
	same, err := judgeTelemetry(teleRows(append(rows, "total", "otelRequests", "100", "0")...), startingThresholds, 120)
	if err != nil || same.byType || same.verdict != "unusual" || len(same.fresh) != 1 {
		t.Fatalf("a shift of 10 points keeps the problem ids: %+v, err %v", same, err)
	}
	moved, err := judgeTelemetry(teleRows(append(rows, "total", "otelRequests", "1000", "0")...), startingThresholds, 120)
	if err != nil || !moved.byType || moved.verdict != "ok" || len(moved.fresh) != 0 {
		t.Fatalf("a service that moved to OpenTelemetry is judged by type: %+v, err %v", moved, err)
	}
	if !strings.Contains(moved.summary(), "judged by exception type") {
		t.Fatalf("the summary says so: %s", moved.summary())
	}
}

func TestJudgeTelemetryRefusesAResultItCannotRead(t *testing.T) {
	for name, rows := range map[string][]teleRow{
		"a count that is not a number": teleRows("total", "requests", "many", "1000"),
		"no total named requests":      teleRows("problem", "A", "5", "0"),
	} {
		if _, err := judgeTelemetry(rows, startingThresholds, 120); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestJudgeAlertsCountsNewRulesAndAlwaysCountedServices(t *testing.T) {
	deploy := time.Date(2026, 12, 18, 9, 9, 5, 0, time.UTC)
	alert := func(fired, name, service string) alertRow {
		return alertRow{Fired: fired, Name: name, MonitorService: service, TargetResourceName: "res"}
	}
	rows := []alertRow{
		alert("2026-12-18T09:40:00.123Z", "Detector", "Smart Detector"),
		alert("2026-12-18T09:30:00Z", "HighCPU", "Platform"),
		alert("2026-12-18T09:20:00Z", "QueueLength", "Platform"),
		alert("2026-12-18T09:20:00Z", "QueueLength", "Platform"),
		alert("2026-12-18T09:09:05Z", "AtTheDeploy", "Platform"),
		alert("2026-12-17T01:00:00Z", "HighCPU", "Platform"),
		alert("2026-12-15T01:00:00Z", "Detector", "Smart Detector"),
	}
	counted, fired, err := judgeAlerts(rows, deploy, regexp.MustCompile("(?i)smart detector"))
	var names []string
	for _, a := range counted {
		names = append(names, a.Name)
	}
	if err != nil || fired != 4 || strings.Join(names, ",") != "AtTheDeploy,QueueLength,Detector" {
		t.Fatalf("counted %v of %d fired, err %v", names, fired, err)
	}
	if counted, _, _ = judgeAlerts(rows, deploy, nil); len(counted) != 2 {
		t.Fatalf("without an always-counted service a known rule is not counted: %v", counted)
	}
	if _, _, err := judgeAlerts([]alertRow{alert("soon", "A", "Platform")}, deploy, nil); err == nil {
		t.Fatal("an alert without a time is an error")
	}
}

func TestReleaseTelemetryRendersTheQueryForTheWindowAndTheBaseline(t *testing.T) {
	root, f := releaseFixture(t)
	out, code := rel(root, "telemetry", "core")
	wantRelease(t, out, code, 1, "candidate: ato/core 20261218.150239 on stage since 2026-12-18 15:43Z (run 50328524595)\n",
		"telemetry: UNUSUAL - 1 new, 0 spikes; 65,401 requests, server failures 19 (expected 97.6), error traces 23 (expected 23.5)\n",
		"  roles: ca-ato-core-web-stage 57,866; ca-ato-core-job-stage 7,342; app-ato-core-jobdocconv-stage 193\n",
		"  new: 1735x System.FormatException at Core.Api.Infrastructure.SharedAppConfig.TryReadBearerTokenIssuer\n", "verdict: unusual\n",
		"dashboard: https://grafana-apy-prod.westeurope.cloudapp.azure.com/dashboards/f/TeEq3vXWz/?orgId=1\n",
		"next: investigate with the project's telemetry tooling, write telemetry-investigation.md beside the evidence file, then: jplan release candidate ato core\n")
	query := rendered(t, root, "20261218.150239", "telemetry-backend.kql")
	for _, want := range []string{"let roles = @'(?i)core|vismaadvisorytools';", "let wFrom = datetime(2026-12-18T15:43:17Z);", "let wTo = datetime(2026-12-21T06:47:00Z);", "let bFrom = datetime(2026-12-11T15:43:17Z);"} {
		if !strings.Contains(query, want) {
			t.Fatalf("the query lacks %q:\n%s", want, query)
		}
	}
	if strings.Contains(query, "{") || f.called("az monitor log-analytics query --workspace d804b805-68db-40d6-af6b-25dda2a8d322 --analytics-query @"+releaseFile(root, "core", "20261218.150239", "telemetry-backend.kql")) != 1 {
		t.Fatalf("calls: %v\nquery:\n%s", f.calls, query)
	}
	file := readFile(t, releaseFile(root, "core", "20261218.150239", "telemetry.md"))
	for _, want := range []string{"window: 2026-12-18T15:43:17Z to 2026-12-21T06:47:00Z (3,783.7 minutes)\n", "baseline: 2026-12-11T15:43:17Z to 2026-12-18T15:43:17Z\n",
		"query backend: telemetry-backend.kql, workspace d804b805-68db-40d6-af6b-25dda2a8d322\n", "thresholds: newMin 3, spikeMin 10, spikeFactor 3, totalFactor 2\n", "scale (window requests / baseline requests): 0.1022\n",
		"serverFailures: window 19, baseline 955, expected 97.6\n", "TryReadBearerTokenIssuer: window 1,735, baseline 0, expected 0, example: sample message one\n"} {
		if !strings.Contains(file, want) {
			t.Fatalf("telemetry.md lacks %q:\n%s", want, file)
		}
	}
	if f.called("az graph") != 0 {
		t.Fatal("the candidate environment has no alert subscription to read")
	}
}

func TestReleaseTelemetryWindowEndsAtTheNextDeployOfTheCandidateEnvironment(t *testing.T) {
	root, f := releaseFixture(t)
	rel(root, "telemetry", "core", "version=20261215.092554")
	if query := rendered(t, root, "20261215.092554", "telemetry-backend.kql"); !strings.Contains(query, "let wFrom = datetime(2026-12-15T09:56:42Z);\nlet wTo = datetime(2026-12-17T10:55:21Z);") {
		t.Fatalf("the window of a replaced version ends at the next run:\n%s", query)
	}

	f.at("2026-12-18T15:53:17Z")
	before := f.called("az ")
	out, code := rel(root, "telemetry", "core")
	wantRelease(t, out, code, 2, "telemetry: pending - the window is 7 of 20 minutes\n", "verdict: pending\n", "next: jplan release telemetry ato core once the soak time has passed\n")
	if f.called("az ") != before {
		t.Fatalf("a pending window asks Azure nothing: %v", f.calls)
	}

	f.at("2026-12-21T09:00:00Z")
	out, code = rel(root, "telemetry", "core")
	wantRelease(t, out, code, 1, "candidate: ato/core 20261218.150239 on stage")
	if query := rendered(t, root, "20261218.150239", "telemetry-backend.kql"); !strings.Contains(query, "let wTo = datetime(2026-12-21T08:21:33Z);") {
		t.Fatalf("a run in progress on the candidate environment ends the window:\n%s", query)
	}
}

func TestReleaseTelemetryJudgesAPinnedVersionWhoseWindowALaterRunClosedBeforeTheSoakTime(t *testing.T) {
	root, f := releaseFixture(t)
	version := "20261215.083119"
	out, code := rel(root, "telemetry", "core", "version="+version)
	wantRelease(t, out, code, 1, "candidate: ato/core 20261215.083119 on stage since 2026-12-15 09:32Z (run 49507623172)\n",
		"error traces 23 (expected 23.5); short soak: 18.6 min\n", "verdict: unusual\n")

	f.telemetry = `[{"part": "total", "id": "requests", "window": "0", "baseline": "1000"}]`
	out, code = rel(root, "telemetry", "core", "version="+version)
	wantRelease(t, out, code, 1, "telemetry: NO-DATA - 0 requests in the window, 1,000 in the baseline; short soak: 18.6 min\n", "verdict: no-data\n")

	f.at("2026-12-18T16:30:00Z")
	f.addRun(coreWorkflow, ghRun{DatabaseID: 50800000002, DisplayTitle: "CD ATO Core Container #391 - stage 20261218.160000", Status: "in_progress", CreatedAt: "2026-12-18T15:50:00Z"}, "")
	out, code = rel(root, "telemetry", "core")
	wantRelease(t, out, code, 2, "telemetry: pending - the window is 6.7 of 20 minutes\n", "verdict: pending\n")
}

func TestReleaseTelemetryWindowStaysOpenAfterALaterRunThatFailedToDeploy(t *testing.T) {
	root, f := releaseFixture(t)
	f.at("2026-12-20T16:00:00Z")
	f.addRun(coreWorkflow, ghRun{DatabaseID: 50800000002, DisplayTitle: "CD ATO Core Container #391 - stage 20261218.160000", Status: "completed", Conclusion: "failure",
		CreatedAt: "2026-12-18T15:50:00Z", UpdatedAt: "2026-12-18T16:05:00Z"}, "")
	f.jobs["50800000002"] = []ghJob{{Name: "Step 3 - Deploy Core (DB + containers)", Status: "completed", Conclusion: "failure", CompletedAt: "2026-12-18T16:04:00Z"}}
	out, code := rel(root, "telemetry", "core")
	wantRelease(t, out, code, 1, "candidate: ato/core 20261218.150239 on stage since 2026-12-18 15:43Z (run 50328524595)\n", "verdict: unusual\n")
	if query := rendered(t, root, "20261218.150239", "telemetry-backend.kql"); !strings.Contains(query, "let wTo = datetime(2026-12-20T15:57:00Z);") {
		t.Fatalf("the version still runs after a deploy that failed, so its window goes on:\n%s", query)
	}
}

func TestReleaseTelemetryWindowEndsWhereTheRerunOfAnOlderCandidateRunStarted(t *testing.T) {
	root, f := releaseFixture(t)
	f.at("2026-12-20T16:00:00Z")
	f.rerunAll(49512120318, "2026-12-20T15:00:00Z")
	rel(root, "telemetry", "core")
	if query := rendered(t, root, "20261218.150239", "telemetry-backend.kql"); !strings.Contains(query, "let wTo = datetime(2026-12-20T15:00:00Z);") {
		t.Fatalf("a run that deployed before and is deploying again ends the window like any run in progress:\n%s", query)
	}
}

func TestReleaseTelemetryWindowEndsAtTheNextDeployAfterThatRunWasRerunInPart(t *testing.T) {
	root, f := releaseFixture(t)
	version := "20261217.102949"
	f.edit(50328524595, func(run *ghRun) {
		run.Attempt, run.StartedAt, run.UpdatedAt = 2, "2026-12-20T10:00:00Z", "2026-12-20T10:01:00Z"
	})
	rel(root, "telemetry", "core", "version="+version)
	if query := rendered(t, root, version, "telemetry-backend.kql"); !strings.Contains(query, "let wTo = datetime(2026-12-18T15:43:17Z);") {
		t.Fatalf("a rerun of some jobs does not move the end of the window past the deploy that run made:\n%s", query)
	}
}

func TestReleaseTelemetryWritesNoVerdictWhenAzureCannotBeRead(t *testing.T) {
	root, f := releaseFixture(t)
	f.fail["az account get-access-token"] = "AADSTS70043: the refresh token has expired"
	out, code := rel(root, "telemetry", "core")
	wantRelease(t, out, code, 1, `blocked: no valid az token; the owner runs: az login --tenant c166b9c4-5053-4eec-9665-aba0782d0804 --scope "https://api.loganalytics.io/.default"`+"\n")
	if strings.Contains(out, "verdict:") || exists(releaseFile(root, "core", "20261218.150239", "telemetry-backend.kql")) || f.called("az monitor") != 0 {
		t.Fatalf("an expired token writes nothing and asks nothing:\n%s", out)
	}
	delete(f.fail, "az account get-access-token")

	for want, broken := range map[string]func(){
		"blocked: az monitor: the output is not the JSON expected": func() { f.telemetry = "<html>Bad gateway</html>" },
		"blocked: az monitor: ERROR: bad https: //e.vil request":   func() { f.fail["az monitor"] = "ERROR: [bad](https://e.vil) request" },
		"blocked: the query result has no total named requests":    func() { f.telemetry = "[]" },
	} {
		broken()
		out, code := rel(root, "telemetry", "core")
		wantRelease(t, out, code, 1, want)
		if strings.Contains(out, "verdict:") || exists(releaseFile(root, "core", "20261218.150239", "telemetry.md")) {
			t.Fatalf("%s: a verdict was given:\n%s", want, out)
		}
		delete(f.fail, "az monitor")
	}
}

func TestReleaseWatchRunsEachTickOnceAndCollapsesMissedTicks(t *testing.T) {
	root, f := releaseFixture(t)
	f.telemetry = recorded(t, "telemetry-tna.json", nil)
	version := "20261217.144153"
	f.at("2026-12-18T09:15:00Z")
	out, code := rel(root, "watch", "core")
	wantRelease(t, out, code, 2, "watch: ato/core 20261217.144153 on prod since 2026-12-18 09:09Z (run 50261832263)\n", "verdict: pending\n",
		"next: jplan release watch ato core wait (the next tick is due 2026-12-18 09:19Z, in 4m0s)\n")
	if f.called("az ") != 0 {
		t.Fatalf("a tick that is not due asks Azure nothing: %v", f.calls)
	}

	f.at("2026-12-18T09:20:00Z")
	out, code = rel(root, "watch", "core")
	wantRelease(t, out, code, 0, "(run 50261832263), tick 1 of 4 (10 minutes)\n", "telemetry: ok - 0 new, 0 spikes; 20,909 requests", "alerts: 0 counted of 1 fired since the deploy\n",
		"tests on prod: green - 2 passed, 0 failed, 0 skipped (run 50264252767)\n", "verdict: ok\n", "evidence: "+releaseFile(root, "core", version, "watch-1.md")+"\n", "next: jplan release watch ato core wait\n")
	query := rendered(t, root, version, "watch-1-backend.kql")
	alerts := rendered(t, root, version, "watch-1-alerts.kql")
	if !strings.Contains(query, "let wFrom = datetime(2026-12-18T09:09:05Z);\nlet wTo = datetime(2026-12-18T09:17:00Z);\nlet bFrom = datetime(2026-12-11T09:09:05Z);") ||
		!strings.Contains(alerts, "where fired >= datetime(2026-12-11T09:09:05Z) and fired < datetime(2026-12-18T09:17:00Z)") {
		t.Fatalf("query:\n%s\nalerts:\n%s", query, alerts)
	}
	if f.called("az monitor log-analytics query --workspace bc66530a-b03f-4e1a-8799-0f40e7bedfc0 ") != 1 || f.called("az graph query -q @"+releaseFile(root, "core", version, "watch-1-alerts.kql")+" --subscriptions d95310e5-714d-4c5e-a279-1ffcece3d28a ") != 1 {
		t.Fatalf("calls: %v", f.calls)
	}

	f.at("2026-12-18T09:21:00Z")
	out, code = rel(root, "watch", "core")
	wantRelease(t, out, code, 2, "verdict: pending\n", "(the next tick is due 2026-12-18 09:29Z, in 8m0s)\n")

	f.at("2026-12-18T09:45:00Z")
	out, code = rel(root, "watch", "core")
	wantRelease(t, out, code, 0, "tick 3 of 4 (30 minutes)\n", "watch-3.md\n")
	if exists(releaseFile(root, "core", version, "watch-2.md")) {
		t.Fatal("a missed tick is not run after the fact")
	}

	f.at("2026-12-18T10:30:00Z")
	out, code = rel(root, "watch", "core")
	wantRelease(t, out, code, 0, "tick 4 of 4 (60 minutes)\n", "verdict: ok\n")
	out, code = rel(root, "watch", "core")
	wantRelease(t, out, code, 0, "all 4 ticks are done\n", "verdict: complete\n", "dashboard: https://grafana-apy-prod.westeurope.cloudapp.azure.com/dashboards/f/TeEq3vXWz/?orgId=1\n")
}

func TestReleaseWatchOfASecondDeployOfTheSameVersionRunsItsOwnTicks(t *testing.T) {
	root, f := releaseFixture(t)
	f.telemetry, f.alerts = recorded(t, "telemetry-tna.json", nil), `{"data": [], "total_records": 0}`
	watch := []string{"watch", "tna", "version=20261214.084939"}
	for clock, tick := range map[string]string{"2026-12-14T10:21:00Z": "tick 1 of 4", "2026-12-14T11:12:00Z": "tick 4 of 4"} {
		f.at(clock)
		out, code := rel(root, watch...)
		wantRelease(t, out, code, 0, "since 2026-12-14 10:10Z (run 49260600521), "+tick)
	}

	f.at("2026-12-14T11:30:00Z")
	before := f.called("az monitor")
	out, code := rel(root, watch...)
	wantRelease(t, out, code, 0, "watch: ato/tna 20261214.084939 on prod since 2026-12-14 11:18Z (run 49272739387), tick 1 of 4 (10 minutes)\n", "verdict: ok\n")
	earlier := time.Now().Add(-time.Hour)
	os.Chtimes(releaseFile(root, "tna", "20261214.084939", "watch-4.md"), earlier, earlier)
	out, code = rel(root, "status", "tna")
	wantRelease(t, out, code, 0, "  watch-1.md: ok\n", "next: jplan release watch ato tna wait version=20261214.084939\n")
	if strings.Contains(out, "watch-4.md") {
		t.Fatalf("status lists a tick of the first deploy under the second:\n%s", out)
	}
	f.at("2026-12-14T12:19:00Z")
	out, code = rel(root, watch...)
	wantRelease(t, out, code, 0, "(run 49272739387), tick 4 of 4 (60 minutes)\n", "verdict: ok\n")
	if f.called("az monitor") != before+2 {
		t.Fatalf("the second deploy is measured in each of its ticks: %v", f.calls)
	}
	out, code = rel(root, watch...)
	wantRelease(t, out, code, 0, "all 4 ticks are done\n", "verdict: complete\n")
}

func TestReleaseStatusListsNoTickOfAnEarlierDeployBeforeTheNewDeployHasOne(t *testing.T) {
	root, f := releaseFixture(t)
	f.telemetry, f.alerts = recorded(t, "telemetry-tna.json", nil), `{"data": [], "total_records": 0}`
	version := "20261214.084939"
	f.at("2026-12-14T11:12:00Z")
	rel(root, "watch", "tna", "version="+version)
	earlier := time.Now().Add(-time.Hour)
	os.Chtimes(releaseFile(root, "tna", version, "watch-4.md"), earlier, earlier)

	f.at("2026-12-14T11:20:00Z")
	rel(root, "deploy", "tna", "version="+version)
	out, code := rel(root, "status", "tna")
	wantRelease(t, out, code, 0, "  deploy.md: deployed\n", "next: jplan release watch ato tna wait version="+version+"\n")
	if strings.Contains(out, "watch-4.md") {
		t.Fatalf("status lists a tick of run 49260600521 under the deploy of run 49272739387:\n%s", out)
	}
}

func TestReleaseStatusListsNoTickOfTheSameRunBeforeItsRerunDeployedAgain(t *testing.T) {
	root, f := releaseFixture(t)
	f.telemetry = recorded(t, "telemetry-tna.json", nil)
	version := "20261217.144153"
	f.at("2026-12-18T10:10:00Z")
	rel(root, "watch", "core")
	earlier := time.Now().Add(-time.Hour)
	os.Chtimes(releaseFile(root, "core", version, "watch-4.md"), earlier, earlier)

	f.at("2026-12-21T06:50:00Z")
	f.rerunAll(50261832263, "2026-12-21T06:45:00Z")
	f.jobs["50261832263"] = []ghJob{{Name: "Step 3 - Deploy Core (DB + containers)", Status: "completed", Conclusion: "success", CompletedAt: "2026-12-21T06:49:00Z"}}
	f.edit(50261832263, func(run *ghRun) {
		run.Status, run.Conclusion, run.UpdatedAt = "completed", "success", "2026-12-21T06:49:30Z"
	})
	out, code := rel(root, "deploy", "core", "version="+version)
	wantRelease(t, out, code, 1, "deployed 2026-12-21T06:49:00Z by job ")
	out, code = rel(root, "status", "core")
	wantRelease(t, out, code, 0, "  deploy.md: deployed\n")
	if strings.Contains(out, "watch-4.md") {
		t.Fatalf("status lists the tick of the deploy at 09:09 under the rerun's deploy at 06:49:\n%s", out)
	}
}

func TestReleaseWatchOfAPinnedVersionEndsWhenAnotherDeployReplacedIt(t *testing.T) {
	root, f := releaseFixture(t)
	f.telemetry = recorded(t, "telemetry-tna.json", nil)
	version := "20261217.144153"
	f.addRun(coreWorkflow, ghRun{DatabaseID: 50800000003, DisplayTitle: "CD ATO Core Container #363 - prod 20261217.102949", Status: "completed", Conclusion: "success",
		CreatedAt: "2026-12-18T09:18:00Z", UpdatedAt: "2026-12-18T09:27:00Z"}, "")
	f.jobs["50800000003"] = []ghJob{{Name: "Step 3 - Deploy Core (DB + containers)", Status: "completed", Conclusion: "success", CompletedAt: "2026-12-18T09:25:00Z"}}

	f.at("2026-12-18T09:22:00Z")
	out, code := rel(root, "watch", "core", "version="+version)
	wantRelease(t, out, code, 0, "(run 50261832263), tick 1 of 4 (10 minutes)\n")
	if query := rendered(t, root, version, "watch-1-backend.kql"); !strings.Contains(query, "let wTo = datetime(2026-12-18T09:19:00Z);") {
		t.Fatalf("on the target the window ends at now - ingestLagMin; the replaced check ends the watch:\n%s", query)
	}

	f.at("2026-12-18T09:40:00Z")
	before := f.called("az ")
	out, code = rel(root, "watch", "core", "version="+version)
	wantRelease(t, out, code, 0, "watch: ato/core 20261217.144153 on prod since 2026-12-18 09:09Z (run 50261832263)\n", "replaced on prod by 20261217.102949 since 2026-12-18 09:25Z (run 50800000003)\n",
		"verdict: complete\n", "next: the watch of 20261217.144153 is over; jplan release watch ato core wait version=20261217.102949\n")
	if f.called("az ") != before || exists(releaseFile(root, "core", version, "watch-3.md")) {
		t.Fatalf("no tick judges another version's traffic under this name: %v", f.calls)
	}

	out, code = rel(root, "watch", "core")
	wantRelease(t, out, code, 0, "watch: ato/core 20261217.102949 on prod since 2026-12-18 09:25Z (run 50800000003), tick 1 of 4 (10 minutes)\n")
}

func TestReleaseWatchWindowStaysOpenWhileALaterRunOnTheTargetHasNotDeployed(t *testing.T) {
	root, f := releaseFixture(t)
	f.telemetry = recorded(t, "telemetry-tna.json", nil)
	version := "20261217.144153"
	f.addRun(coreWorkflow, ghRun{DatabaseID: 50800000004, DisplayTitle: "CD ATO Core Container #363 - prod 20261217.102949", Status: "waiting", CreatedAt: "2026-12-18T09:12:00Z"}, "")
	f.jobs["50800000004"] = []ghJob{{Name: "Step 3 - Deploy Core (DB + containers)", Status: "waiting"}}

	f.at("2026-12-18T09:30:00Z")
	out, code := rel(root, "watch", "core", "version="+version)
	wantRelease(t, out, code, 0, "(run 50261832263), tick 2 of 4 (20 minutes)\n", "verdict: ok\n")
	query := rendered(t, root, version, "watch-2-backend.kql")
	alerts := rendered(t, root, version, "watch-2-alerts.kql")
	if !strings.Contains(query, "let wTo = datetime(2026-12-18T09:27:00Z);") || !strings.Contains(alerts, "fired < datetime(2026-12-18T09:27:00Z)") {
		t.Fatalf("the version still serves while the later run waits, so its window runs to now:\nquery:\n%s\nalerts:\n%s", query, alerts)
	}
}

func TestReleaseWatchReplayWindowEndsWhereTheLiveTickEnded(t *testing.T) {
	root, f := releaseFixture(t)
	f.telemetry = recorded(t, "telemetry-tna.json", nil)
	version := "20261217.144153"
	f.addRun(coreWorkflow, ghRun{DatabaseID: 50800000005, DisplayTitle: "CD ATO Core Container #363 - prod 20261217.102949", Status: "completed", Conclusion: "success",
		CreatedAt: "2026-12-18T09:12:00Z", UpdatedAt: "2026-12-18T12:01:00Z"}, "")
	f.jobs["50800000005"] = []ghJob{{Name: "Step 3 - Deploy Core (DB + containers)", Status: "completed", Conclusion: "success", CompletedAt: "2026-12-18T12:00:00Z"}}
	out, code := rel(root, "watch", "core", "version="+version, "at=2026-12-18T09:30:00Z")
	wantRelease(t, out, code, 0, "(run 50261832263), tick 2 of 4 (20 minutes)\n")
	if query := rendered(t, root, version, "watch-replay-backend.kql"); !strings.Contains(query, "let wTo = datetime(2026-12-18T09:27:00Z);") {
		t.Fatalf("a replay at 09:30 reads the window the live tick read:\n%s", query)
	}
}

func TestReleaseWatchWaitSeesADeployThatReplacedTheWatchedOneDuringTheSleep(t *testing.T) {
	root, f := releaseFixture(t)
	f.telemetry = recorded(t, "telemetry-tna.json", nil)
	f.at("2026-12-18T09:21:00Z")
	rel(root, "watch", "core", "version=20261217.144153")
	ticked := f.called("az ")
	f.onSleep = func() {
		f.addRun(coreWorkflow, ghRun{DatabaseID: 50800000003, DisplayTitle: "CD ATO Core Container #363 - prod 20261217.102949", Status: "completed", Conclusion: "success",
			CreatedAt: "2026-12-18T09:22:00Z", UpdatedAt: "2026-12-18T09:28:00Z"}, "")
		f.jobs["50800000003"] = []ghJob{{Name: "Step 3 - Deploy Core (DB + containers)", Status: "completed", Conclusion: "success", CompletedAt: "2026-12-18T09:27:00Z"}}
	}
	out, code := rel(root, "watch", "core", "wait", "version=20261217.144153")
	wantRelease(t, out, code, 0, "replaced on prod by 20261217.102949 since 2026-12-18 09:27Z (run 50800000003)\n", "verdict: complete\n")
	if len(f.slept) != 1 || f.slept[0] != 8*time.Minute+5*time.Second || f.called("az ") != ticked {
		t.Fatalf("slept %v, calls %v", f.slept, f.calls)
	}
}

func TestReleaseWatchFirstTickIsNoDataWhenNothingIsServedSinceTheDeploy(t *testing.T) {
	root, f := releaseFixture(t)
	f.telemetry = `[{"part": "total", "id": "requests", "window": "0", "baseline": "640227"}]`
	f.at("2026-12-18T09:19:05Z")
	out, code := rel(root, "watch", "core")
	wantRelease(t, out, code, 1, "tick 1 of 4 (10 minutes)\n", "telemetry: NO-DATA - 0 requests in the window, 640,227 in the baseline\n", "verdict: no-data\n")
}

func TestReleaseWatchWaitSleepsUntilTheTickIsDueButNeverLongerThanTheLimit(t *testing.T) {
	root, f := releaseFixture(t)
	f.telemetry = recorded(t, "telemetry-tna.json", nil)
	f.at("2026-12-18T09:15:00Z")
	out, code := rel(root, "watch", "core", "wait")
	wantRelease(t, out, code, 0, "tick 1 of 4 (10 minutes)\n", "verdict: ok\n")
	if len(f.slept) != 1 || f.slept[0] != 4*time.Minute+5*time.Second {
		t.Fatalf("slept %v", f.slept)
	}

	f.at("2026-12-18T09:40:00Z")
	rel(root, "watch", "core")
	f.slept = nil
	out, code = rel(root, "watch", "core", "wait")
	wantRelease(t, out, code, 2, "verdict: pending\n", "(the next tick is due 2026-12-18 10:09Z, in 4m0s)\n")
	if len(f.slept) != 1 || f.slept[0] != maxWait || exists(releaseFile(root, "core", "20261217.144153", "watch-4.md")) {
		t.Fatalf("slept %v", f.slept)
	}
}

func TestReleaseWatchTickIsUnusualOnTelemetryAnAlertOrFailedTests(t *testing.T) {
	quiet := recorded(t, "telemetry-tna.json", nil)
	for name, c := range map[string]struct {
		arrange func(f *releaseFake)
		want    string
	}{
		"telemetry": {func(f *releaseFake) { f.telemetry = recorded(t, "telemetry-core.json", nil) }, "  new: 1735x System.FormatException"},
		"an alert of a rule that was silent before": {func(f *releaseFake) {
			f.alerts = strings.Replace(f.alerts, `"name": "Pool-HighCPU", "severity": "Sev2"`, `"name": "Latency [high](https://e.vil)", "severity": "Sev1"`, 1)
		}, "  alert: Sev1 Latency high https: //e.vil on sql-pool-one at 2026-12-18 09:30Z (Platform)\n"},
		"an always-counted service": {func(f *releaseFake) {
			f.alerts = strings.Replace(f.alerts, `"fired": "2026-12-18T09:30:12.4410000Z", "monitorService": "Platform", "name": "Pool-HighCPU"`, `"fired": "2026-12-18T09:30:12.4410000Z", "monitorService": "Smart Detector", "name": "FailureAnomalies-insights-one"`, 1)
		}, "  alert: Sev2 FailureAnomalies-insights-one on sql-pool-one at 2026-12-18 09:30Z (Smart Detector)\n"},
		"failed tests": {func(f *releaseFake) {
			f.addRun(testsWorkflow, ghRun{DatabaseID: 7, DisplayTitle: "Playwright UI Tests prod | core | 20261217.144153", Status: "completed", Conclusion: "failure", CreatedAt: "2026-12-18T09:50:00Z"}, "  passed: 1\n  failed: 1\n")
		}, "tests on prod: RED - 1 passed, 1 failed (run 7)"},
	} {
		root, f := releaseFixture(t)
		f.telemetry = quiet
		f.at("2026-12-18T10:10:00Z")
		c.arrange(f)
		out, code := rel(root, "watch", "core")
		wantRelease(t, out, code, 1, c.want, "verdict: unusual\n", "dashboard: https://grafana", "next: investigate and tell the owner at once; the watch goes on: jplan release watch ato core wait\n")
		if !exists(releaseFile(root, "core", "20261217.144153", "watch-4.md")) {
			t.Fatalf("%s: the tick is recorded", name)
		}
	}
}

func TestReleaseWatchReplayWritesNoTickAndAFailedLookupConsumesNone(t *testing.T) {
	root, f := releaseFixture(t)
	f.telemetry = recorded(t, "telemetry-tna.json", nil)
	version := "20261217.144153"
	out, code := rel(root, "watch", "core", "version="+version, "at=2026-12-18T10:09:05Z")
	wantRelease(t, out, code, 0, "tick 4 of 4 (60 minutes)\n", "evidence: "+releaseFile(root, "core", version, "watch-replay.md")+"\n")
	if exists(releaseFile(root, "core", version, "watch-4.md")) || !exists(releaseFile(root, "core", version, "watch-replay-alerts.json")) {
		t.Fatal("a replay writes watch-replay files and no tick")
	}

	f.at("2026-12-18T09:20:00Z")
	for prefix, want := range map[string]string{"az account get-access-token": "blocked: no valid az token; the owner runs: az login", "az graph": "blocked: az graph: ERROR: Forbidden",
		"gh run list -R Visma-AO-Solutions-AdvisoryTools/playwright.uitests": "blocked: gh run list: ERROR: Forbidden"} {
		f.fail[prefix] = "ERROR: Forbidden"
		out, code = rel(root, "watch", "core")
		wantRelease(t, out, code, 1, want)
		if strings.Contains(out, "verdict:") || exists(releaseFile(root, "core", version, "watch-1.md")) {
			t.Fatalf("%s failed, yet the tick was written:\n%s", prefix, out)
		}
		delete(f.fail, prefix)
	}
	out, code = rel(root, "watch", "core")
	wantRelease(t, out, code, 0, "tick 1 of 4 (10 minutes)\n", "verdict: ok\n")

	f.at("2026-11-01T00:00:00Z")
	out, code = rel(root, "watch", "core")
	wantRelease(t, out, code, 1, "blocked: no deploy on prod in the last 200 runs per workflow\n")
}
