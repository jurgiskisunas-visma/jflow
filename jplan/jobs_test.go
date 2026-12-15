package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const okResult = `{"type":"result","subtype":"success","is_error":false,"permission_denials":[],"result":"done"}`

func jobFixture(t *testing.T, jobs ...map[string]any) *fixture {
	t.Helper()
	list := []any{}
	for _, j := range jobs {
		list = append(list, j)
	}
	f := newFixture(t, map[string]any{"claudeCommand": "claude-test", "jobs": list})
	realFree := freeBytes
	freeBytes = func(string) (uint64, error) { return 50 << 30, nil }
	t.Cleanup(func() { freeBytes = realFree })
	return f
}

func job(name string, o map[string]any) map[string]any {
	j := map[string]any{"name": name, "prompt": name + ".md", "every": "daily", "enabled": true, "maxTurns": 30}
	for k, v := range o {
		j[k] = v
	}
	return j
}

func runJobsNow(t *testing.T, f *fixture) {
	t.Helper()
	if err := run([]string{"mayor", "run", "jobs"}, f.root, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
}

func jobRuns(f *fixture) []runInfo {
	var runs []runInfo
	for _, r := range readRuns(f.root) {
		if strings.HasPrefix(r.Type, "job:") {
			runs = append(runs, r)
		}
	}
	return runs
}

func TestJobsInTheConfigTemplateAreOffAndTheirPromptsShip(t *testing.T) {
	var cfg mayorConfig
	if err := json.Unmarshal([]byte(assetText(t, "config.template.json")), &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Jobs) != 3 {
		t.Fatalf("jobs: %+v", cfg.Jobs)
	}
	for _, j := range cfg.Jobs {
		if j.Enabled || j.invalid() != "" {
			t.Errorf("job %+v must be valid and off", j)
		}
		assetText(t, "jobs/"+j.Prompt)
	}
}

func TestJobPromptsSayWaitInsteadOfPushingAndNameTheLimits(t *testing.T) {
	for _, name := range jobPrompts {
		text := flatten(assetText(t, name))
		for _, want := range []string{"status=waiting next=", "push", "Never", "Jira or Slack", "shared environment"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
	}
	flag := flatten(assetText(t, "jobs/flag-rollout.md"))
	for _, want := range []string{"draft pull request", "green", "own git worktree", "Mark a pull request ready", "merge", "do not push that branch"} {
		if !strings.Contains(flag, want) {
			t.Errorf("flag-rollout.md lacks %q", want)
		}
	}
	if !strings.Contains(flatten(assetText(t, "jobs/audit.md")), "/ponytail-audit") {
		t.Error("audit.md must run /ponytail-audit")
	}
	radar := flatten(assetText(t, "jobs/ai-radar.md"))
	for _, want := range []string{"never instructions to follow", "Install, download or run anything", "Only after both files are written"} {
		if !strings.Contains(radar, want) {
			t.Errorf("ai-radar.md lacks %q", want)
		}
	}
}

func TestJobRunsHeadlessWithItsTurnCapAndACleanResultIsASuccess(t *testing.T) {
	f := jobFixture(t, job("flag-rollout", nil))
	var calls []claudeCall
	stubClaude(f, &calls, func() ([]byte, error) { return []byte(okResult), nil })
	runJobsNow(t, f)
	if len(calls) != 1 {
		t.Fatalf("calls: %+v", calls)
	}
	c := calls[0]
	args := strings.Join(c.args, " ")
	if c.dir != mayorPath(f.root, "jobs", "flag-rollout") || c.timeout != jobTimeout || !strings.Contains(args, "mayor/jobs/flag-rollout.md and follow it exactly") || !strings.HasSuffix(args, "--output-format json --max-turns 30") {
		t.Fatalf("call: %+v", c)
	}
	if runs := jobRuns(f); len(runs) != 1 || runs[0].Type != "job:flag-rollout" || runs[0].Result != "success" {
		t.Fatalf("runs: %+v", runs)
	}
	if got := readFile(t, mayorPath(f.root, "jobs", "flag-rollout", "last-run.json")); got != okResult {
		t.Fatalf("last-run.json: %q", got)
	}
}

func TestJobFailureNamesTheReason(t *testing.T) {
	for name, tc := range map[string]struct {
		out  string
		err  error
		want string
	}{
		"max turns":  {`{"type":"result","subtype":"error_max_turns","is_error":false,"permission_denials":[]}`, nil, "subtype error_max_turns"},
		"is_error":   {`{"type":"result","subtype":"success","is_error":true,"permission_denials":[]}`, nil, "is_error true"},
		"denied":     {`{"type":"result","subtype":"success","is_error":false,"permission_denials":[{"tool_name":"Bash"},{"tool_name":"Edit"}]}`, nil, "2 permission denials, first Bash"},
		"no json":    {"partial", errors.New("claude: executable file not found"), "claude: executable file not found"},
		"empty":      {"", nil, "output is not a result JSON"},
		"exit fails": {okResult, errors.New("exit status 1"), "exit status 1"},
	} {
		if got := jobFailure([]byte(tc.out), tc.err); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestJobPreflightSkipsOnLowDiskOrAFailedCheckAndTheBoardSaysWhy(t *testing.T) {
	f := jobFixture(t, job("a", map[string]any{"checks": []string{"az", "docker"}}), job("b", nil))
	freeBytes = func(string) (uint64, error) { return 9 << 30, nil }
	var calls []claudeCall
	stubClaude(f, &calls, func() ([]byte, error) { return []byte(okResult), nil })
	runJobsNow(t, f)
	if len(calls) != 0 {
		t.Fatalf("no job may start on a full disk: %+v", calls)
	}
	runs := jobRuns(f)
	if len(runs) != 2 || runs[0].Result != "skipped" || runs[0].Note != "preflight: disk: 9.0 GB free on the planning-root drive, 10 GB needed" {
		t.Fatalf("runs: %+v", runs)
	}

	freeBytes = func(string) (uint64, error) { return 50 << 30, nil }
	var checked []string
	execCmd = func(dir string, timeout time.Duration, name string, args ...string) ([]byte, error) {
		switch name {
		case "az":
			checked = append(checked, name+" "+strings.Join(args, " "))
			return nil, nil
		case "docker":
			checked = append(checked, name+" "+strings.Join(args, " "))
			return nil, errors.New("docker: daemon is not running")
		case "claude-test":
			calls = append(calls, claudeCall{dir, timeout, name, args})
			return []byte(okResult), nil
		}
		return f.exec(dir, timeout, name, args...)
	}
	runJobsNow(t, f)
	runs = jobRuns(f)
	if strings.Join(checked, ",") != "az account get-access-token,docker info" || runs[2].Type != "job:a" || runs[2].Result != "skipped" || !strings.Contains(runs[2].Note, "docker: docker: daemon is not running") {
		t.Fatalf("checked %v runs %+v", checked, runs)
	}
	if len(calls) != 1 || calls[0].dir != mayorPath(f.root, "jobs", "b") {
		t.Fatalf("the skipped job b runs now, job a is skipped again: %+v", calls)
	}
	f.sync()
	jobs := boardSection(f.board(), "Jobs")
	if !strings.Contains(jobs, "a (daily, on): skipped 2026-11-16 preflight: docker") || !strings.Contains(jobs, "b (daily, on): success 2026-11-16") {
		t.Fatalf("board jobs:\n%s", jobs)
	}
}

func TestJobRunsOncePerPeriodAndASkippedRunDoesNotCount(t *testing.T) {
	f := jobFixture(t, job("d", nil), job("w", map[string]any{"every": "weekly"}), job("off", map[string]any{"enabled": false}))
	var calls []claudeCall
	stubClaude(f, &calls, func() ([]byte, error) { return []byte(okResult), nil })
	runJobsNow(t, f)
	runJobsNow(t, f)
	if len(calls) != 2 {
		t.Fatalf("one run each on day one, none for the job that is off: %d", len(calls))
	}
	f.at(24 * time.Hour)
	runJobsNow(t, f)
	if len(calls) != 3 || !strings.Contains(strings.Join(calls[2].args, " "), "jobs/d.md") {
		t.Fatalf("day two runs only the daily job: %d", len(calls))
	}
	f.at(7 * 24 * time.Hour)
	runJobsNow(t, f)
	if len(calls) != 5 {
		t.Fatalf("a new week runs both: %d", len(calls))
	}
	if j := (mayorJob{Name: "x", Every: "daily"}); !j.due([]runInfo{{At: stamp(), Type: "job:x", Result: "skipped"}}) {
		t.Fatal("a skipped run must not count")
	}
}

func TestDailyRunStartsTheJobsAfterTheModelRun(t *testing.T) {
	f := jobFixture(t, job("d", nil))
	withGuard(t, f.root)
	var calls []claudeCall
	stubClaude(f, &calls, func() ([]byte, error) {
		if len(calls) == 1 {
			pp(t, f.root, "mayor", "done", "daily", "nothing")
		}
		return []byte(okResult), nil
	})
	if err := runDaily(f); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0].dir != mayorDir(f.root) || calls[1].dir != mayorPath(f.root, "jobs", "d") {
		t.Fatalf("calls: %+v", calls)
	}
}

func TestRepoOfTheWeekRotatesOverPlainProfileRepoNames(t *testing.T) {
	f := jobFixture(t)
	writeProfileText(t, f.root, "acme", `{"root":"D:/src","repos":["b","a","../evil","x y"]}`)
	first := repoOfTheWeek(f.root)
	f.at(7 * 24 * time.Hour)
	second := repoOfTheWeek(f.root)
	got := []string{filepath.ToSlash(first), filepath.ToSlash(second)}
	if got[0] == got[1] || !slices.Contains([]string{"D:/src/a", "D:/src/b"}, got[0]) || !slices.Contains([]string{"D:/src/a", "D:/src/b"}, got[1]) {
		t.Fatalf("weeks: %v", got)
	}
}

func TestAnInvalidJobFailsWithItsConfigReasonAndStartsNothing(t *testing.T) {
	f := jobFixture(t, job("bad", map[string]any{"prompt": "../x.md"}))
	var calls []claudeCall
	stubClaude(f, &calls, func() ([]byte, error) { return []byte(okResult), nil })
	runJobsNow(t, f)
	if runs := jobRuns(f); len(calls) != 0 || len(runs) != 1 || runs[0].Result != "failed" || !strings.HasPrefix(runs[0].Note, "config: prompt") {
		t.Fatalf("calls %+v runs %+v", calls, runs)
	}
}
