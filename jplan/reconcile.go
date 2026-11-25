package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

const (
	reconcileClose    = "close"
	reconcileUnmerged = "unmerged"
	reconcileOpen     = "open"
	reconcileSkipped  = "skipped"
	reconcileMark     = "closed by reconcile"
)

var prURL = regexp.MustCompile(`^https://github\.com/[^/]+/[^/]+/pull/(\d+)`)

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
		if row.group == reconcileClose && doIt {
			worktree, err := closeTask(t, row.text)
			if err != nil {
				return rows, fmt.Errorf("%s: %w", row.key, err)
			}
			row.text += worktree
			closed = true
		}
		rows = append(rows, row)
	}
	if closed {
		return rows, writeIndex(root, io.Discard)
	}
	return rows, nil
}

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
			return reconcileSkipped, ref + " lookup failed: " + plainText(err.Error(), 200)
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

func closeTask(t task, prs string) (worktree string, err error) {
	date := now().Format(dayLayout)
	if err := appendLearning(t.dir, fmt.Sprintf("- %s: %s; %s; events: %s\n", date, reconcileMark, prs, eventSummary(t))); err != nil {
		return "", err
	}
	if err := apply(t, map[string]string{"status": "done", "closed": date, "next": ""}); err != nil {
		return "", err
	}
	if err := save(t); err != nil {
		return "", err
	}
	return removeWorktree(t.s("worktree")), nil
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
	var parts []string
	for _, class := range sortedKeys(counts) {
		parts = append(parts, fmt.Sprintf("%s %d", class, counts[class]))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

// The removal runs against the repository's common git folder: on Windows git cannot delete the worktree it was started in.
func removeWorktree(path string) string {
	if path == "" {
		return ""
	}
	if _, err := os.Stat(path); err != nil {
		return "; worktree missing: " + path
	}
	status, err := execCmd("", 0, "git", "-C", path, "status", "--porcelain")
	if err != nil {
		return "; worktree kept, status failed: " + plainText(err.Error(), 200)
	}
	if strings.TrimSpace(string(status)) != "" {
		return "; worktree dirty, kept: " + path
	}
	common, err := execCmd("", 0, "git", "-C", path, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err == nil {
		_, err = execCmd("", 0, "git", "--git-dir", strings.TrimSpace(string(common)), "worktree", "remove", path)
	}
	if err != nil {
		return "; worktree kept, remove failed: " + plainText(err.Error(), 200)
	}
	return "; worktree removed: " + path
}

// The closed tasks wait in state.json until a done line acknowledges the brief that showed them.
func reconcileDaily(root string) error {
	rows, err := reconcile(root, true)
	var closed []string
	for _, r := range rows {
		if r.group == reconcileClose {
			closed = append(closed, plainText(r.key+" "+r.text, 300))
		}
	}
	if len(closed) == 0 {
		return err
	}
	return errors.Join(err, withLock(root, func() error {
		var st mayorState
		if err := readJSON(mayorPath(root, "state.json"), &st); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		st.Reconciled = append(st.Reconciled, closed...)
		return writeJSON(mayorPath(root, "state.json"), st)
	}))
}
