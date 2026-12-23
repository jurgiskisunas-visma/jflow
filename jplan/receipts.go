package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type profile struct {
	path           string
	Root           string                     `json:"root"`
	Repos          []string                   `json:"repos"`
	Reviewers      map[string]string          `json:"reviewers"`
	SensitivePaths []string                   `json:"sensitivePaths"`
	Checks         map[string]json.RawMessage `json:"checks"`
	Release        json.RawMessage            `json:"release"`
	Watch          json.RawMessage            `json:"watch"`
}

type check struct {
	Name       string  `json:"name"`
	Run        string  `json:"run"`
	Tests      string  `json:"tests"`
	TimeoutMin float64 `json:"timeoutMin"`
}

var checkLine = regexp.MustCompile(`^check (.+?): exit (-?\d+)`)

// An absent profile is an empty one: tier and consumers still work without it.
func loadProfile(root, project string) (profile, error) {
	p := profile{path: filepath.Join(root, "_profiles", project+".json")}
	data, err := os.ReadFile(p.path)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err == nil {
		err = json.Unmarshal(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), &p)
	}
	if err != nil {
		return p, fmt.Errorf("%s: %w", p.path, err)
	}
	return p, nil
}

func gitOut(dir string, args ...string) (string, error) {
	out, err := execCmd("", 2*time.Minute, "git", append([]string{"-C", dir}, args...)...)
	return string(out), err
}

func taskWorktree(root, key string) (task, string, error) {
	t, err := find(root, key)
	if err != nil {
		return t, "", err
	}
	wt := t.s("worktree")
	if wt == "" {
		return t, "", fmt.Errorf("%s has no worktree; run jplan set %s worktree=<path>", taskKey(t), taskKey(t))
	}
	if _, err := os.Stat(wt); err != nil {
		return t, "", fmt.Errorf("worktree of %s: %w", taskKey(t), err)
	}
	return t, wt, nil
}

func headSHA(wt string) (string, error) {
	out, err := gitOut(wt, "rev-parse", "HEAD")
	return strings.TrimSpace(out), err
}

func short(sha string) string { return sha[:min(7, len(sha))] }

func baseRef(wt string) (string, error) {
	if ref, err := gitOut(wt, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		return strings.TrimSpace(ref), nil
	}
	for _, ref := range []string{"origin/main", "origin/master"} {
		if _, err := gitOut(wt, "rev-parse", "--verify", "--quiet", ref); err == nil {
			return ref, nil
		}
	}
	return "", fmt.Errorf("%s has no origin/HEAD, origin/main or origin/master", wt)
}

// The repository folder, not the worktree folder: a worktree is often named after its branch.
func worktreeRepo(wt string) string {
	out, err := gitOut(wt, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return filepath.Base(wt)
	}
	dir := filepath.Clean(strings.TrimSpace(out))
	if filepath.Base(dir) == ".git" {
		return filepath.Base(filepath.Dir(dir))
	}
	return strings.TrimSuffix(filepath.Base(dir), ".git")
}

func addEvent(t task, class, note string) {
	events, _ := t.m["events"].([]any)
	t.m["events"] = append(events, map[string]any{"class": class, "note": note, "at": stamp()})
}

// refuse returns nil when force= carries a reason, and records that reason as an override event on t.
func refuse(t task, kv map[string]string, msg string) error {
	if reason := strings.TrimSpace(kv["force"]); reason != "" {
		addEvent(t, "override", reason)
		return nil
	}
	return fmt.Errorf("%s; override with force=\"reason\"", msg)
}

func profileChecks(p profile, repo string) []check {
	for _, key := range []string{repo, "*"} {
		var list []check
		if raw, ok := p.Checks[key]; ok && !strings.HasPrefix(key, "_") && json.Unmarshal(raw, &list) == nil && len(list) > 0 {
			return list
		}
	}
	return nil
}

func cmdVerify(root string, pos []string, kv map[string]string, out io.Writer) error {
	if len(pos) < 1 || len(pos) > 2 || (len(pos) == 2 && pos[1] != "baseline") {
		return errors.New(`usage: jplan verify <key> [baseline] [force="reason"]`)
	}
	baseline := len(pos) == 2
	t, wt, err := taskWorktree(root, pos[0])
	if err != nil {
		return err
	}
	p, err := loadProfile(root, t.s("project"))
	if err != nil {
		return err
	}
	repo := worktreeRepo(wt)
	checks := profileChecks(p, repo)
	if len(checks) == 0 {
		return fmt.Errorf(`no checks for %s in %s; add a list under "checks", keyed by repo folder name or "*", for example: "checks": {"%s": [{"name": "build", "run": "dotnet build"}, {"name": "test", "run": "dotnet test", "tests": "Passed:\\s+(\\d+)", "timeoutMin": 30}]}`, repo, p.path, repo)
	}
	patterns := make([]*regexp.Regexp, len(checks))
	for i, c := range checks {
		if c.Name == "" || c.Run == "" {
			return fmt.Errorf("check %d for %s in %s needs a name and a run", i+1, repo, p.path)
		}
		if c.Tests != "" {
			re, err := regexp.Compile(c.Tests)
			if err != nil || re.NumSubexp() != 1 {
				return fmt.Errorf("check %s: tests must be a regex with one capture group for the test count: %q", c.Name, c.Tests)
			}
			patterns[i] = re
		}
	}
	status, err := gitOut(wt, "status", "--porcelain")
	if err != nil {
		return err
	}
	if s := strings.TrimSpace(status); s != "" {
		if err := refuse(t, kv, "worktree has uncommitted changes: "+strings.SplitN(s, "\n", 2)[0]); err != nil {
			return err
		}
	}
	base, err := baseRef(wt)
	if err != nil {
		return err
	}
	head, err := headSHA(wt)
	if err != nil {
		return err
	}
	count, err := gitOut(wt, "rev-list", "--count", base+"..HEAD")
	if err != nil {
		return err
	}
	ahead := strings.TrimSpace(count) != "0"
	switch {
	case baseline && ahead:
		err = refuse(t, kv, fmt.Sprintf("%s..HEAD already has %s commits; a baseline runs on the fresh worktree", base, strings.TrimSpace(count)))
	case !baseline && !ahead:
		err = refuse(t, kv, fmt.Sprintf("nothing to verify: %s..HEAD is empty", base))
	}
	if err != nil {
		return err
	}
	if kv["force"] != "" {
		if err := save(t); err != nil {
			return err
		}
	}
	var baseShort string
	baseFailed := map[string]bool{}
	if !baseline {
		baseShort, baseFailed = latestBaseline(t.dir)
	}
	for _, d := range []string{"scratch", "evidence"} {
		if err := os.MkdirAll(filepath.Join(t.dir, d), 0o755); err != nil {
			return err
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "commit %s\n", head)
	pass := true
	for i, c := range checks {
		timeout := 30 * time.Minute
		if c.TimeoutMin > 0 {
			timeout = time.Duration(c.TimeoutMin * float64(time.Minute))
		}
		output, code := runCheck(wt, timeout, c.Run)
		if err := os.WriteFile(filepath.Join(t.dir, "scratch", c.Name+"-"+short(head)+".log"), output, 0o644); err != nil {
			return err
		}
		fmt.Fprintf(&b, "check %s: exit %d", c.Name, code)
		ok := code == 0 || baseFailed[c.Name]
		if re := patterns[i]; re != nil {
			n := 0
			for _, m := range re.FindAllSubmatch(output, -1) {
				v, _ := strconv.Atoi(string(m[1]))
				n += v
			}
			fmt.Fprintf(&b, ", tests %d", n)
			ok = ok && n > 0
		}
		if code != 0 && baseFailed[c.Name] {
			fmt.Fprintf(&b, ", base: also failed at %s", baseShort)
		}
		b.WriteString("\n")
		pass = pass && ok
	}
	result := "fail"
	if pass {
		result = "pass"
	}
	fmt.Fprintf(&b, "result: %s\n", result)
	kind := "verify"
	if baseline {
		kind = "baseline"
	}
	path := filepath.Join(t.dir, "evidence", kind+"-"+short(head)+".md")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(out, "%swrote %s\n", b.String(), path)
	if !pass {
		return exitError{code: 1, msg: kind + " failed: " + path}
	}
	return nil
}

func latestBaseline(dir string) (string, map[string]bool) {
	failed := map[string]bool{}
	files, _ := filepath.Glob(filepath.Join(dir, "evidence", "baseline-*.md"))
	var latest string
	var latestTime time.Time
	for _, f := range files {
		if info, err := os.Stat(f); err == nil && info.ModTime().After(latestTime) {
			latest, latestTime = f, info.ModTime()
		}
	}
	data, err := os.ReadFile(latest)
	if err != nil {
		return "", failed
	}
	var sha string
	for _, line := range strings.Split(string(data), "\n") {
		if s, ok := strings.CutPrefix(line, "commit "); ok {
			sha = short(strings.TrimSpace(s))
		}
		if m := checkLine.FindStringSubmatch(line); m != nil && m[2] != "0" {
			failed[m[1]] = true
		}
	}
	return sha, failed
}

func queueGate(root string, t task, kv map[string]string) error {
	tasks, err := loadAll(root)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	waiting := 0
	for _, x := range tasks {
		if x.s("status") == "waiting" || x.s("status") == "review" {
			waiting++
		}
	}
	limit := 10
	if home, err := userHome(); err == nil {
		var cfg struct {
			QueueLimit *int `json:"queueLimit"`
		}
		if data, err := os.ReadFile(filepath.Join(home, ".claude", "jflow.json")); err == nil &&
			json.Unmarshal(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), &cfg) == nil && cfg.QueueLimit != nil {
			limit = *cfg.QueueLimit
		}
	}
	if waiting <= limit {
		return nil
	}
	return refuse(t, kv, fmt.Sprintf("%d tasks wait on the owner (status waiting or review), more than queueLimit %d; settle some first", waiting, limit))
}

func reviewGate(t task, kv map[string]string) error {
	var missing []string
	if wt := t.s("worktree"); wt == "" {
		missing = append(missing, "a worktree in task.json")
	} else if head, err := headSHA(wt); err != nil {
		missing = append(missing, "the worktree HEAD: "+plainText(err.Error(), 200))
	} else if name := "evidence/verify-" + short(head) + ".md"; !hasLine(filepath.Join(t.dir, name), "result: pass", false) {
		missing = append(missing, name+" with result: pass")
	}
	roles := stringList(t.m["reviewers"])
	if t.s("tierHead") == "" || len(roles) == 0 {
		missing = append(missing, "a computed tier (run jplan tier "+taskKey(t)+")")
	}
	for _, role := range roles {
		files, _ := filepath.Glob(filepath.Join(t.dir, "evidence", "review-*", role+".md"))
		found := false
		for _, f := range files {
			found = found || hasLine(f, "Coverage:", true)
		}
		if !found {
			missing = append(missing, "evidence/review-*/"+role+".md whose first line starts with Coverage:")
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return refuse(t, kv, "status=review needs "+strings.Join(missing, "; "))
}

// hasLine reports whether the file has the line want, or with first, whether its first line starts with want.
func hasLine(path, want string, first bool) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	lines := strings.Split(string(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})), "\n")
	if first {
		return strings.HasPrefix(lines[0], want)
	}
	for _, line := range lines {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}

func runCheck(dir string, timeout time.Duration, script string) ([]byte, int) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	name, args := "sh", []string{"-c", script}
	if runtime.GOOS == "windows" {
		name, args = "pwsh", []string{"-NoProfile", "-Command", script}
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	killProcessTreeOnCancel(cmd)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		fmt.Fprintf(&buf, "\njplan: timed out after %s\n", timeout)
		return buf.Bytes(), -1
	case errors.As(err, &exit):
		return buf.Bytes(), exit.ExitCode()
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		fmt.Fprintf(&buf, "\njplan: %v\n", err)
		return buf.Bytes(), -1
	}
	return buf.Bytes(), 0
}
