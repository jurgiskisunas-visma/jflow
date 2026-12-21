package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// The delta gate: no commit of an implement task leaves the machine unreviewed.
// task.json "reviewed" maps each repo of the task to its last reviewed HEAD; the push gate compares it with HEAD.

type deltaPlan struct {
	unit, from, head string
	files            []string
	tier             tierResult
}

// unitKey is the repo's top-level folder, so a worktree and a side clone of the same repo are separate units.
func unitKey(dir string) (string, error) {
	out, err := gitOut(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("%s is not a git work tree", dir)
	}
	return strings.ToLower(filepath.ToSlash(filepath.Clean(strings.TrimSpace(out)))), nil
}

func nameList(out string) []string {
	var names []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			names = append(names, l)
		}
	}
	return names
}

func planDelta(t task, dir string, p profile) (deltaPlan, error) {
	var d deltaPlan
	var err error
	if d.unit, err = unitKey(dir); err != nil {
		return d, err
	}
	if d.head, err = headSHA(dir); err != nil {
		return d, err
	}
	base, err := baseRef(dir)
	if err != nil {
		return d, err
	}
	mb, err := gitOut(dir, "merge-base", base, "HEAD")
	if err != nil {
		return d, fmt.Errorf("no merge base with %s in %s", base, dir)
	}
	d.from, _ = asMap(t.m, "reviewed")[d.unit].(string)
	// A rewritten branch or a first review starts from the merge base: nothing unreviewed slips through.
	if _, err := gitOut(dir, "merge-base", "--is-ancestor", d.from, "HEAD"); d.from == "" || err != nil {
		d.from = strings.TrimSpace(mb)
	}
	branchOut, err := gitOut(dir, "diff", "--name-only", "--no-renames", base+"...HEAD")
	if err != nil {
		return d, err
	}
	changedOut, err := gitOut(dir, "diff", "--name-only", "--no-renames", d.from, "HEAD")
	if err != nil {
		return d, err
	}
	branch := nameList(branchOut)
	// A clean merge of the base touches only files the branch never changed: out of scope.
	for _, f := range nameList(changedOut) {
		if contains(branch, f) {
			d.files = append(d.files, f)
		}
	}
	if len(d.files) == 0 {
		return d, nil
	}
	numstat, err := gitOut(dir, append([]string{"diff", "--numstat", "--no-renames", d.from, "HEAD", "--"}, d.files...)...)
	if err != nil {
		return d, err
	}
	// The plan class is left out: on a hard task it would send every one-line fix to every reviewer.
	d.tier = classify(numstat, "", "", "delta "+short(d.from)+".."+short(d.head), p)
	d.tier.roles = append([]string{"code", "sceptic"}, without(d.tier.roles, "code", "sceptic")...)
	return d, nil
}

func without(list []string, drop ...string) []string {
	var out []string
	for _, x := range list {
		if !contains(drop, x) {
			out = append(out, x)
		}
	}
	return out
}

// quoted makes a path pasteable into Bash and PowerShell: a path can hold spaces and apostrophes, never a double quote on Windows.
func quoted(path string) string { return `"` + path + `"` }

func deltaReport(d deltaPlan, role string) string {
	return "evidence/delta-" + short(d.head) + "/" + role + ".md"
}

// cmdDelta: jplan delta <key> [dir] [done] [review=full].
func cmdDelta(root string, pos []string, kv map[string]string, out io.Writer) error {
	if len(pos) < 1 || len(pos) > 3 {
		return errors.New("usage: jplan delta <key> [dir] [done] [review=full]")
	}
	done := pos[len(pos)-1] == "done"
	if done {
		pos = pos[:len(pos)-1]
	}
	t, wt, err := taskWorktree(root, pos[0])
	if err != nil {
		return err
	}
	dir := wt
	if len(pos) == 2 {
		dir = pos[1]
	}
	p, err := loadProfile(root, t.s("project"))
	if err != nil {
		return err
	}
	if kv["review"] == "full" {
		return markFullReview(t, wt)
	}
	if kv["review"] != "" {
		return fmt.Errorf("review=%q; only review=full", kv["review"])
	}
	d, err := planDelta(t, dir, p)
	if err != nil {
		return err
	}
	if !done {
		fmt.Fprintf(out, "unit: %s\nrange: %s..%s\n", d.unit, short(d.from), short(d.head))
		if len(d.files) == 0 {
			fmt.Fprintln(out, "files: none the task changed; nothing to review. Run jplan delta "+taskKey(t)+" "+quoted(dir)+" done.")
			return nil
		}
		fmt.Fprintf(out, "files: %s\ntier: %s\nreasons: %s\neffort: %s\n", strings.Join(d.files, ", "), d.tier.tier, strings.Join(d.tier.reasons, "; "), d.tier.effort)
		for _, role := range d.tier.roles {
			fmt.Fprintf(out, "%s=%s -> %s\n", role, agentFor(p, role), deltaReport(d, role))
		}
		return nil
	}
	var missing []string
	if len(d.files) > 0 {
		for _, role := range d.tier.roles {
			if !hasLine(filepath.Join(t.dir, filepath.FromSlash(deltaReport(d, role))), "Coverage:", true) {
				missing = append(missing, deltaReport(d, role)+" whose first line starts with Coverage:")
			}
		}
		if u, _ := unitKey(wt); u == d.unit {
			if name := "evidence/verify-" + short(d.head) + ".md"; !hasLine(filepath.Join(t.dir, name), "result: pass", false) {
				missing = append(missing, name+" with result: pass")
			}
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("delta %s..%s is not reviewed: needs %s", short(d.from), short(d.head), strings.Join(missing, "; "))
	}
	asMap(t.m, "reviewed")[d.unit] = d.head
	fmt.Fprintf(out, "reviewed %s at %s\n", d.unit, short(d.head))
	return save(t)
}

// markFullReview records the task worktree HEAD after a clean jflow-review of the whole branch.
func markFullReview(t task, wt string) error {
	if err := reviewGate(t, map[string]string{}); err != nil {
		return err
	}
	unit, err := unitKey(wt)
	if err != nil {
		return err
	}
	head, err := headSHA(wt)
	if err != nil {
		return err
	}
	asMap(t.m, "reviewed")[unit] = head
	return save(t)
}

// cmdPushGate is the push hook's check: exit 0 allows, 1 refuses, 3 means it could not decide.
func cmdPushGate(root string, kv map[string]string, out io.Writer) error {
	undecided := func(err error) error { return exitError{code: 3, msg: "jplan push-gate: " + err.Error()} }
	dir := kv["dir"]
	if dir == "" {
		dir, _ = os.Getwd()
	}
	unit, err := unitKey(dir)
	if err != nil {
		return undecided(err)
	}
	tasks, err := loadAll(root)
	if err != nil {
		return undecided(err)
	}
	var match *task
	var mine []task
	for i, t := range tasks {
		if !openStatus(t) || t.s("type") == "review" || t.s("type") == "investigate" {
			continue
		}
		if _, ok := asMap(t.m, "reviewed")[unit]; ok {
			match = &tasks[i]
		} else if wt := t.s("worktree"); wt != "" {
			if u, err := unitKey(wt); err == nil && u == unit {
				match = &tasks[i]
			}
		}
		if match != nil {
			break
		}
		if owns(t, kv["session"]) {
			mine = append(mine, t)
		}
	}
	if match == nil {
		if len(mine) == 1 {
			k := taskKey(mine[0])
			return exitError{code: 1, msg: fmt.Sprintf("jflow delta gate: %s is not a repo of %s yet, and this session owns that task. A side change gets the same loop: implementer, then review. Run `jplan delta %s %s`, run its reviewers, then `jplan delta %s %s done`.", unit, k, k, quoted(dir), k, quoted(dir))}
		}
		return nil
	}
	head, err := headSHA(dir)
	if err != nil {
		return undecided(err)
	}
	if reviewed, _ := asMap(match.m, "reviewed")[unit].(string); reviewed == head {
		fmt.Fprintf(out, "reviewed at %s\n", short(head))
		return nil
	}
	k := taskKey(*match)
	return exitError{code: 1, msg: fmt.Sprintf("jflow delta gate: HEAD %s of %s is not reviewed for %s. Run `jplan delta %s %s`, run every reviewer it lists (sceptic and code at least), then `jplan delta %s %s done`, then push.", short(head), unit, k, k, quoted(dir), k, quoted(dir))}
}
