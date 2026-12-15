package main

import (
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
	jobTimeout   = 45 * time.Minute
	minFreeBytes = 10 << 30
)

var (
	freeBytes  = diskFree
	jobName    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,40}$`)
	jobPrompt  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,40}\.md$`)
	jobChecks  = map[string][]string{"az": {"az", "account", "get-access-token"}, "docker": {"docker", "info"}}
	jobPrompts = []string{"jobs/flag-rollout.md", "jobs/audit.md", "jobs/ai-radar.md"}
	plainRepo  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

type mayorJob struct {
	Name     string   `json:"name"`
	Prompt   string   `json:"prompt"`
	Every    string   `json:"every"`
	Enabled  bool     `json:"enabled"`
	MaxTurns int      `json:"maxTurns"`
	Checks   []string `json:"checks"`
}

func (j mayorJob) runType() string { return "job:" + j.Name }

func (j mayorJob) invalid() string {
	switch {
	case !jobName.MatchString(j.Name):
		return "name must be lower-case letters, digits and hyphens"
	case !jobPrompt.MatchString(j.Prompt):
		return "prompt must be the file name of a prompt in mayor/jobs"
	case j.Every != "daily" && j.Every != "weekly":
		return "every must be daily or weekly"
	case j.MaxTurns <= 0:
		return "maxTurns must be over 0"
	}
	return ""
}

// A skipped run does not count, so a job whose preflight failed is tried again at the next daily run.
func (j mayorJob) due(runs []runInfo) bool {
	loc := now().Location()
	for i := len(runs) - 1; i >= 0; i-- {
		run := runs[i]
		at, ok := parseTime(run.At)
		if run.Type != j.runType() || run.Result == "skipped" || !ok {
			continue
		}
		if j.Every == "weekly" {
			return isoWeekLabel(at.In(loc)) != isoWeekLabel(now())
		}
		return at.In(loc).Format(dayLayout) != now().Format(dayLayout)
	}
	return true
}

func runJobs(root string, out io.Writer) error {
	cfg := loadConfig(root)
	runs := readRuns(root)
	var errs []error
	for _, job := range cfg.Jobs {
		if !job.Enabled || !job.due(runs) {
			continue
		}
		run := runJob(root, cfg, job)
		fmt.Fprintf(out, "%s %s %s\n", run.Type, run.Result, run.Note)
		errs = append(errs, withLock(root, func() error { return appendRunLine(root, run) }))
	}
	return errors.Join(errs...)
}

func runJob(root string, cfg mayorConfig, job mayorJob) runInfo {
	run := runInfo{At: stamp(), Type: job.runType()}
	if reason := job.invalid(); reason != "" {
		run.Result, run.Note = "failed", "config: "+reason
		return run
	}
	if reason := preflight(root, job); reason != "" {
		run.Result, run.Note = "skipped", "preflight: "+reason
		return run
	}
	dir := mayorPath(root, "jobs", job.Name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		run.Result, run.Note = "failed", plainText(err.Error(), 200)
		return run
	}
	prompt := "Read " + filepath.ToSlash(filepath.Join(claudeDir(), "mayor", "jobs", job.Prompt)) + " and follow it exactly. Planning root: " + filepath.ToSlash(root) + "."
	if repo := repoOfTheWeek(root); repo != "" {
		prompt += " Repository of the week: " + filepath.ToSlash(repo) + "."
	}
	stdout, err := execCmd(dir, jobTimeout, cfg.ClaudeCommand, "-p", prompt, "--output-format", "json", "--max-turns", fmt.Sprint(job.MaxTurns))
	writeFileAtomic(filepath.Join(dir, "last-run.json"), stdout)
	if reason := jobFailure(stdout, err); reason != "" {
		run.Result, run.Note = "failed", reason
		return run
	}
	run.Result = "success"
	return run
}

func preflight(root string, job mayorJob) string {
	free, err := freeBytes(root)
	if err != nil {
		return "disk: " + plainText(err.Error(), 200)
	}
	if free < minFreeBytes {
		return fmt.Sprintf("disk: %.1f GB free on the planning-root drive, 10 GB needed", float64(free)/(1<<30))
	}
	for _, name := range job.Checks {
		command, ok := jobChecks[name]
		if !ok {
			return "unknown check " + plainText(name, 40)
		}
		if _, err := execCmd("", 60*time.Second, command[0], command[1:]...); err != nil {
			return name + ": " + plainText(err.Error(), 200)
		}
	}
	return ""
}

// Success needs a terminal success result, no error flag and no permission denial; anything else is a failure with its reason.
func jobFailure(stdout []byte, err error) string {
	var res struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
		IsError bool   `json:"is_error"`
		Denials []struct {
			Tool string `json:"tool_name"`
		} `json:"permission_denials"`
	}
	if json.Unmarshal(stdout, &res) != nil || res.Type != "result" {
		if err != nil {
			return runFailure(err)
		}
		return "output is not a result JSON"
	}
	switch {
	case res.Subtype != "success":
		return "subtype " + plainText(res.Subtype, 60)
	case res.IsError:
		return "is_error true"
	case len(res.Denials) > 0:
		return fmt.Sprintf("%d permission denials, first %s", len(res.Denials), plainText(res.Denials[0].Tool, 60))
	case err != nil:
		return runFailure(err)
	}
	return ""
}

// The weekly audit rotates over every repository the profiles name, one per ISO week.
func repoOfTheWeek(root string) string {
	files, _ := filepath.Glob(filepath.Join(root, "_profiles", "*.json"))
	var repos []string
	for _, path := range files {
		var profile struct {
			Root  string   `json:"root"`
			Repos []string `json:"repos"`
		}
		if readJSON(path, &profile) != nil || profile.Root == "" {
			continue
		}
		for _, repo := range profile.Repos {
			if plainRepo.MatchString(repo) && repo != "." && repo != ".." {
				repos = append(repos, filepath.Join(profile.Root, repo))
			}
		}
	}
	if len(repos) == 0 {
		return ""
	}
	sort.Strings(repos)
	_, week := now().ISOWeek()
	return repos[week%len(repos)]
}

func (r *syncRun) jobRows() []string {
	runs := readRuns(r.root)
	var rows []string
	for _, job := range r.cfg.Jobs {
		state := "off"
		if job.Enabled {
			state = "on"
		}
		last := "never run"
		for i := len(runs) - 1; i >= 0; i-- {
			if runs[i].Type == job.runType() {
				last = strings.TrimSpace(fmt.Sprintf("%s %s %s", runs[i].Result, day(runs[i].At), plainText(runs[i].Note, 200)))
				break
			}
		}
		rows = append(rows, fmt.Sprintf("%s (%s, %s): %s", plainText(job.Name, 40), job.Every, state, last))
	}
	return rows
}
