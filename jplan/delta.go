package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The delta gate: no commit of an implement task leaves the machine unreviewed.
// task.json "reviewed" maps each repo of the task to its last reviewed HEAD; the push gate compares the pushed refs with it.

const gateRefusal = "jflow delta gate: "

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
	d.tier.roles = staffed(p, append([]string{"code", "sceptic"}, without(d.tier.roles, "code", "sceptic")...))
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

// staffed drops roles nobody can run: a required report no agent can write would stall every loop.
func staffed(p profile, roles []string) []string {
	var out []string
	for _, r := range roles {
		if agentFor(p, r) != noAgent {
			out = append(out, r)
		}
	}
	return out
}

// quoted makes a path pasteable into Bash and PowerShell; single quotes when $ or a backtick would expand inside double ones.
func quoted(path string) string {
	if strings.ContainsAny(path, "$`") && !strings.Contains(path, "'") {
		return "'" + path + "'"
	}
	return `"` + path + `"`
}

func deltaReport(d deltaPlan, role string) string {
	return "evidence/delta-" + short(d.head) + "/" + role + ".md"
}

// cmdDelta: jplan delta <key> [dir] [done] [review=full head=<sha>].
func cmdDelta(root string, pos []string, kv map[string]string, out io.Writer) error {
	usage := errors.New("usage: jplan delta <key> [dir] [done] [review=full head=<sha>]; quote a dir that holds spaces")
	done := len(pos) > 1 && pos[len(pos)-1] == "done"
	if done {
		pos = pos[:len(pos)-1]
	}
	if len(pos) < 1 || len(pos) > 2 {
		return usage
	}
	t, err := find(root, pos[0])
	if err != nil {
		return err
	}
	p, err := loadProfile(root, t.s("project"))
	if err != nil {
		return err
	}
	if kv["review"] != "" {
		if kv["review"] != "full" || !done || len(pos) != 1 {
			return usage
		}
		return markFullReview(t, p, kv["head"], out)
	}
	dir := ""
	if len(pos) == 2 {
		dir = pos[1]
	} else if _, dir, err = taskWorktree(root, pos[0]); err != nil {
		return err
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
		if wt := t.s("worktree"); wt != "" {
			if u, _ := unitKey(wt); u == d.unit {
				if name := "evidence/verify-" + short(d.head) + ".md"; !hasLine(filepath.Join(t.dir, name), "result: pass", false) {
					missing = append(missing, name+" with result: pass")
				}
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

// markFullReview records the worktree HEAD after a clean jflow-review: head= is the commit its last round reviewed,
// and the reports must be the ones of this tier run, not of an earlier one.
func markFullReview(t task, p profile, head string, out io.Writer) error {
	wt := t.s("worktree")
	if wt == "" {
		return fmt.Errorf("%s has no worktree", taskKey(t))
	}
	cur, err := headSHA(wt)
	if err != nil {
		return err
	}
	if head == "" || !strings.HasPrefix(cur, strings.ToLower(head)) || len(head) < 7 {
		return fmt.Errorf("review=full needs head=<the commit the review's last round read>; the worktree HEAD is %s", short(cur))
	}
	tierHead := t.s("tierHead")
	if tierHead == "" {
		return fmt.Errorf("no computed tier (run jplan tier %s)", taskKey(t))
	}
	if _, err := gitOut(wt, "merge-base", "--is-ancestor", tierHead, cur); err != nil {
		return fmt.Errorf("the tier was computed at %s, which is not in HEAD's history; run jplan tier %s and review again", short(tierHead), taskKey(t))
	}
	ct, err := gitOut(wt, "show", "-s", "--format=%ct", "HEAD")
	if err != nil {
		return err
	}
	var committed int64
	fmt.Sscan(strings.TrimSpace(ct), &committed)
	var missing []string
	if name := "evidence/verify-" + short(cur) + ".md"; !hasLine(filepath.Join(t.dir, name), "result: pass", false) {
		missing = append(missing, name+" with result: pass")
	}
	for _, role := range staffed(p, stringList(t.m["reviewers"])) {
		name := "evidence/review-" + short(tierHead) + "/" + role + ".md"
		path := filepath.Join(t.dir, filepath.FromSlash(name))
		// Fix rounds rewrite the same report, so a report older than HEAD's commit never read HEAD.
		if st, err := os.Stat(path); err != nil || !hasLine(path, "Coverage:", true) || st.ModTime().Unix() < committed {
			missing = append(missing, name+" written after "+short(cur)+" was committed, first line Coverage:")
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("review=full needs %s", strings.Join(missing, "; "))
	}
	unit, err := unitKey(wt)
	if err != nil {
		return err
	}
	asMap(t.m, "reviewed")[unit] = cur
	fmt.Fprintf(out, "reviewed %s at %s\n", unit, short(cur))
	return save(t)
}

func gatedTask(t task) bool {
	return openStatus(t) && t.s("type") != "review" && t.s("type") != "investigate"
}

// cmdPushGate is the push hook's check: exit 0 allows, 1 refuses (message starts with gateRefusal), 3 means it could not decide.
// refs= lists the pushed sources (comma separated); empty means HEAD. all=1 is a push of every branch.
func cmdPushGate(root string, kv map[string]string, out io.Writer) error {
	undecided := func(err error) error { return exitError{code: 3, msg: "jplan push-gate: " + err.Error()} }
	refuse := func(msg string) error { return exitError{code: 1, msg: gateRefusal + msg} }
	dir := kv["dir"]
	if dir == "" {
		dir, _ = os.Getwd()
	}
	tasks, err := loadAll(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return undecided(err)
	}
	unit, err := unitKey(dir)
	if err != nil {
		// gh pr create -R from outside a work tree pushes nothing: the branch passed this gate when it was pushed.
		if st, statErr := os.Stat(dir); kv["pr"] == "1" && statErr == nil && st.IsDir() {
			return nil
		}
		return undecided(err)
	}
	var matches, mine []task
	for _, t := range tasks {
		if !gatedTask(t) {
			continue
		}
		_, known := asMap(t.m, "reviewed")[unit]
		if wt := t.s("worktree"); !known && wt != "" {
			u, err := unitKey(wt)
			known = err == nil && u == unit
		}
		if known {
			matches = append(matches, t)
		} else if owns(t, kv["session"]) {
			mine = append(mine, t)
		}
	}
	if len(matches) == 0 {
		if len(mine) == 0 {
			return nil
		}
		var keys []string
		for _, t := range mine {
			keys = append(keys, taskKey(t))
		}
		k := keys[0]
		return refuse(fmt.Sprintf("%s is not a repo of any task yet, and this session owns %s. A side change gets the same loop: implementer, then review. Run `jplan delta %s %s`, run its reviewers, then `jplan delta %s %s done`.", unit, strings.Join(keys, ", "), k, quoted(dir), k, quoted(dir)))
	}
	if kv["all"] == "1" {
		return undecided(errors.New("a push of every branch or tag cannot be checked; push the task branch by name"))
	}
	refs := nameList(strings.ReplaceAll(kv["refs"], ",", "\n"))
	if len(refs) == 0 {
		refs = []string{"HEAD"}
	}
	for _, ref := range refs {
		res, err := gitOut(dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
		if err != nil {
			return undecided(fmt.Errorf("cannot resolve %q in %s", ref, unit))
		}
		sha := strings.TrimSpace(res)
		if !reviewedByAny(dir, unit, sha, matches) {
			k := taskKey(matches[0])
			return refuse(fmt.Sprintf("%s (%s) of %s is not reviewed for %s. Run `jplan delta %s %s`, run every reviewer it lists (sceptic and code at least), then `jplan delta %s %s done`, then push.", ref, short(sha), unit, k, k, quoted(dir), k, quoted(dir)))
		}
	}
	fmt.Fprintln(out, "reviewed")
	return nil
}

// A pushed commit is reviewed when some task recorded it, or a descendant of it, for this repo.
func reviewedByAny(dir, unit, sha string, tasks []task) bool {
	for _, t := range tasks {
		rev, _ := asMap(t.m, "reviewed")[unit].(string)
		if rev == "" {
			continue
		}
		if rev == sha {
			return true
		}
		if _, err := gitOut(dir, "merge-base", "--is-ancestor", sha, rev); err == nil {
			return true
		}
	}
	return false
}
