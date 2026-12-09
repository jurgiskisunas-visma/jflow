package main

import (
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
	"sort"
	"strings"
	"time"
	"unicode"
)

const (
	reconcileClose    = "close"
	reconcileUnmerged = "unmerged"
	reconcileOpen     = "open"
	reconcileSkipped  = "skipped"
	reconcileMark     = "closed by reconcile"
)

var (
	prURL   = regexp.MustCompile(`^https://github\.com/[^/]+/[^/]+/pull/(\d+)`)
	execCmd = runCommand
)

func runCommand(dir string, timeout time.Duration, name string, args ...string) ([]byte, error) {
	if timeout == 0 {
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && len(exit.Stderr) > 0 {
		err = errors.New(strings.TrimSpace(string(exit.Stderr)))
	}
	return out, err
}

type reconcileRow struct{ group, key, text string }

func cmdReconcile(root string, pos []string, out io.Writer) error {
	doIt := contains(pos, "apply")
	rows, err := reconcile(root, doIt)
	closing := "would close"
	if doIt {
		closing = "closed"
	}
	var counts []string
	for _, g := range []struct{ group, title string }{
		{reconcileClose, closing}, {reconcileUnmerged, "closed unmerged, owner decides"}, {reconcileOpen, "open"}, {reconcileSkipped, "skipped"},
	} {
		n := 0
		for _, r := range rows {
			if r.group != g.group {
				continue
			}
			if n == 0 {
				fmt.Fprintln(out, g.title)
			}
			fmt.Fprintf(out, "- %s: %s\n", r.key, r.text)
			n++
		}
		counts = append(counts, fmt.Sprintf("%d %s", n, strings.SplitN(g.title, ",", 2)[0]))
	}
	fmt.Fprintln(out, strings.Join(counts, ", "))
	return err
}

func reconcile(root string, doIt bool) ([]reconcileRow, error) {
	tasks, err := loadAll(root)
	if err != nil {
		return nil, err
	}
	var rows []reconcileRow
	closed := false
	for _, t := range tasks {
		urls := prURLs(t.s("pr"))
		if !t.open() || len(urls) == 0 {
			continue
		}
		row := reconcileRow{key: taskKey(t)}
		row.group, row.text = prVerdict(urls)
		if row.group == reconcileClose {
			if doIt {
				if err := closeTask(t, row.text); err != nil {
					return rows, fmt.Errorf("%s: %w", row.key, err)
				}
				closed = true
			}
			if w := t.s("worktree"); w != "" {
				if _, err := os.Stat(w); err == nil {
					row.text += "; worktree left: " + w
				}
			}
		}
		rows = append(rows, row)
	}
	if closed {
		return rows, writeIndex(root, io.Discard)
	}
	return rows, nil
}

func taskKey(t task) string { return t.s("project") + "/" + t.s("id") }

func prURLs(field string) []string {
	var urls []string
	for _, part := range strings.FieldsFunc(field, func(r rune) bool { return unicode.IsSpace(r) || r == ',' || r == ';' }) {
		if prURL.MatchString(part) {
			urls = append(urls, part)
		}
	}
	return urls
}

func prVerdict(urls []string) (group, text string) {
	var parts []string
	merged, closed := 0, 0
	for _, url := range urls {
		ref := "PR #" + prURL.FindStringSubmatch(url)[1]
		var pr struct {
			State    string `json:"state"`
			MergedAt string `json:"mergedAt"`
		}
		out, err := execCmd("", 0, "gh", "pr", "view", url, "--json", "state,mergedAt")
		if err == nil && json.Unmarshal(out, &pr) != nil {
			err = errors.New("gh output is not JSON")
		}
		if err != nil {
			return reconcileSkipped, ref + " lookup failed: " + clip(oneLine(err.Error()), 200)
		}
		switch pr.State {
		case "MERGED":
			merged++
			parts = append(parts, ref+" merged "+day(pr.MergedAt))
		case "CLOSED":
			closed++
			parts = append(parts, ref+" closed")
		case "":
			parts = append(parts, ref+" unknown")
		default:
			parts = append(parts, ref+" "+strings.ToLower(pr.State))
		}
	}
	text = strings.Join(parts, ", ")
	switch len(urls) {
	case merged:
		return reconcileClose, text
	case closed:
		return reconcileUnmerged, text
	}
	return reconcileOpen, text
}

func closeTask(t task, prs string) error {
	date := now().Format("2006-01-02")
	if err := appendLearning(t.dir, fmt.Sprintf("- %s: %s; %s; events: %s\n", date, reconcileMark, prs, eventSummary(t))); err != nil {
		return err
	}
	if err := apply(t, map[string]string{"status": "done", "closed": date, "next": ""}); err != nil {
		return err
	}
	return save(t)
}

func appendLearning(dir, line string) error {
	path := filepath.Join(dir, "learnings.md")
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if strings.Contains(string(old), reconcileMark) {
		return nil
	}
	if len(old) > 0 && !strings.HasSuffix(string(old), "\n") {
		line = "\n" + line
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(line)
	return err
}

func eventSummary(t task) string {
	counts := map[string]int{}
	for _, e := range taskEvents(t) {
		counts[e.class]++
	}
	classes := make([]string, 0, len(counts))
	for c := range counts {
		classes = append(classes, c)
	}
	sort.Strings(classes)
	var parts []string
	for _, c := range classes {
		parts = append(parts, fmt.Sprintf("%s %d", c, counts[c]))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
