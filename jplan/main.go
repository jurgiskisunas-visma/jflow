// jplan is the task ledger tool: one folder per task under the planning root,
// task.json for structure, Markdown for notes, INDEX.md as a generated cache.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

const (
	statsWindow  = 20
	patternTasks = 3
)

const usage = `jplan - task ledger

  jplan new <project> <key-or-slug> [title=...] [type=implement|investigate|review] [field=value ...]
  jplan ls [all] [project=<name>]
  jplan show <key>                                  <key> is the task id, <project>/<id>, or its jira field
  jplan set <key> field=value [field=value ...]     fields: status, next, title, type, jira, branch, worktree, pr, tokens, any other
  jplan event <key> <class> <note>                 record a retrospective event (correction, review-finding, rework, gate-failure, budget)
  jplan stats [detail] [last=20]                    event classes across the most recent tasks; detail lists each pattern's tasks, dates and notes
  jplan idea <text>                                 park an idea in IDEAS.md
  jplan index                                       regenerate INDEX.md
  jplan clean [apply] [days=14]                     sizes; removes scratch\ of done and dropped tasks (dry run without apply)
  jplan reconcile [apply]                           closes open tasks whose pull requests all merged (dry run without apply)
  jplan verify <key> [baseline] [force="reason"]    run the profile checks in the worktree; writes evidence/verify-<sha>.md
                                                    (baseline: evidence/baseline-<sha>.md, on the fresh worktree); exit 1 on fail
  jplan tier <key>                                  review tier, reasons, /code-review effort and reviewer roles from the diff;
                                                    stored in task.json; set tier= below it needs force="reason"
  jplan delta <key> [dir] [done]                    the unreviewed range of a task repo (dir: default the worktree; a new repo
                                                    starts at its merge base), files in scope, tier, roles (sceptic and code
                                                    always) and report paths; done checks the reports and records HEAD as
                                                    reviewed
  jplan delta <key> done review=full head=<sha>     after a clean jflow-review: records the worktree HEAD, which must be head=
  jplan push-gate dir=<dir> [session=<id>] [refs=<a,b>] [all=1] [pr=1]
                                                    push hook: exit 0 when every pushed ref (default HEAD) is reviewed or the
                                                    repo belongs to no task, 1 when not, 3 when it cannot decide
  jplan pr <key>                                    state, checks, merge state and review of every PR in pr=, read from GitHub now;
                                                    exit 0 only when all are open or merged, green and mergeable
  jplan release candidate [<project>] <app> [version=<v>]
                                                    release track, no ledger task: tests and telemetry of the version on the
                                                    candidate environment, commits since production; refuses while a non-green
                                                    test result has no owner acceptance. jplan release never starts a deploy.
  jplan release tests|telemetry [<project>] <app> [version=<v>] [at=<time>]
                                                    one of the two checks alone
  jplan release accept [<project>] <app> <version> reason="..."
                                                    the owner lets a non-green test result through; the hook asks the owner
  jplan release deploy|watch [<project>] <app> [wait]
                                                    the production deploy run; one post-deploy tick against the baseline
  jplan release rollback|status [<project>] <app>   the previous production version and how to deploy it; where a release stands
                                                    exit 0 ok, 2 wait and run again, 1 needs attention; state in <root>/_release/;
                                                    <project> may be left out when one profile holds the app
  jplan feedback <key|pr-url> [json=1] [html=<path>]
                                                    open review threads, reviews and comments not closed in feedback.md;
                                                    exit 0 only when none are open (the merge gate)
  jplan followup-gate                               hook (Stop, PreToolUse/PostToolUse on the PR watch tools): the owner thread
                                                    watches an open task PR until merged and acts on new open feedback
  jplan consumers <key> [name...]                   public names on removed or changed lines, git grep -w on origin/HEAD of
                                                    every profile repo; writes evidence/consumers.md. With names: those
                                                    names, no worktree needed; writes evidence/consumers-plan.md
  jplan debt <key>                                  shortcut:, ponytail: and PROTOTYPE: comments the branch adds;
                                                    no-trigger marks one without "<limit>, <when to upgrade>"
  jplan watch scan [<project>] [cap=<days>]         daily log watch: run the profile's watch sources from each one's last good day,
                                                    count per signature and day, write the run's worklist.md; cap= lifts capDays once,
                                                    also for the days an earlier scan skipped
  jplan watch set <project> ticket=<KEY>|ignore="<reason>"|watch[=<days>]|clear <id>...
                                                    record the verdict on worklist rows
  jplan root                                        print the planning root
  jplan inbox [all]                                 Mayor inbox (opt-in); add health key= title=, accept <id> [note], dismiss <id> [note]
  jplan sync                                        Mayor tick: poll GitHub and T3, update BOARD.md and the inbox (opt-in)
  jplan hook                                        Claude Code hook entry point: reads the event JSON on stdin
  jplan usage                                       hook entry point (Stop, UserPromptSubmit): token use per task, hand-off notice
  jplan card                                        hook entry point (SessionStart compact): ledger line, status, next, stage and its card
                                                    stage: jplan set <key> stage=intake|plan|implement|verify|review|browser|pr|followup|evidence|land|close|investigate|prototype|watch
  jplan mine [days=7]                               read-only: tool calls in Claude Code transcripts that failed, then worked within 3 calls
  jplan health                                      Mayor pipeline health: metrics and the ones that tripped (opt-in)
  jplan mayor brief daily | verdict <id> <verdict> [note=] | done daily <nothing|reported> [note=] | run daily|jobs
                                                    Mayor daily run (opt-in); run starts the headless claude runner, then the due jobs
  jplan setup install [runner=t3|claude] [time=HH:MM] [home=<dir>] [root=<dir>] [schedule=off] [dry-run]
  jplan setup guard | status [home=<dir>] [root=<dir>]
  jplan setup remove [purge] [home=<dir>] [root=<dir>] [schedule=off] [dry-run]
                                                    install or inspect the Mayor on this machine; not gated by "enabled"

Root: %JPLAN_ROOT%, else "planningRoot" in ~/.claude/jflow.json, else ~/project-planning.
Statuses: todo, active, waiting, review, done, dropped.
Queue: new refuses while more than "queueLimit" (~/.claude/jflow.json, default 10) tasks are waiting or in review.
Every refusal names its override, force="reason", recorded as an override event.
`

var (
	statuses  = []string{"active", "review", "waiting", "todo", "done", "dropped"}
	types     = []string{"implement", "investigate", "review"}
	now       = func() time.Time { return time.Now() }
	sleep     = time.Sleep
	execCmd   = runCommand
	stateDir  = defaultStateDir
	claudeDir = defaultClaudeDir
)

type exitError struct {
	code int
	msg  string
}

func (e exitError) Error() string { return e.msg }

type task struct {
	dir string
	m   map[string]any
}

func (t task) s(key string) string {
	switch v := t.m[key].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatInt(int64(v), 10)
	}
	return ""
}

func (t task) open() bool { return t.s("status") != "done" && t.s("status") != "dropped" }

func main() {
	home, _ := os.UserHomeDir()
	root := resolveRoot(os.Getenv("JPLAN_ROOT"), home)
	if err := run(os.Args[1:], root, os.Stdout); err != nil {
		var exit exitError
		if errors.As(err, &exit) {
			fmt.Fprintln(os.Stderr, exit.msg)
			os.Exit(exit.code)
		}
		fmt.Fprintln(os.Stderr, "jplan:", err)
		os.Exit(1)
	}
}

// The config file is read because a session started before install never sees the new environment variable.
func resolveRoot(env, home string) string {
	if env != "" {
		return env
	}
	var cfg struct {
		PlanningRoot string `json:"planningRoot"`
	}
	if data, err := os.ReadFile(filepath.Join(home, ".claude", "jflow.json")); err == nil {
		data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
		if json.Unmarshal(data, &cfg) == nil && cfg.PlanningRoot != "" {
			return cfg.PlanningRoot
		}
	}
	return filepath.Join(home, "project-planning")
}

func run(args []string, root string, out io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(out, usage)
		return nil
	}
	pos, kv := splitArgs(args[1:])
	switch args[0] {
	case "new":
		return cmdNew(root, pos, kv, out)
	case "ls":
		return cmdLs(root, pos, kv, out)
	case "show":
		return cmdShow(root, pos, out)
	case "set":
		return cmdSet(root, pos, kv, out)
	case "event":
		return cmdEvent(root, pos, out)
	case "stats":
		return cmdStats(root, pos, kv, out)
	case "idea":
		return cmdIdea(root, pos, out)
	case "index":
		return writeIndex(root, out)
	case "clean":
		return cmdClean(root, pos, kv, out)
	case "reconcile":
		return cmdReconcile(root, pos, out)
	case "verify":
		return cmdVerify(root, pos, kv, out)
	case "tier":
		return cmdTier(root, pos, out)
	case "pr":
		return cmdPR(root, pos, out)
	case "release":
		return cmdRelease(root, pos, kv, out)
	case "feedback":
		return cmdFeedback(root, pos, kv, out)
	case "consumers":
		return cmdConsumers(root, pos, out)
	case "debt":
		return cmdDebt(root, pos, out)
	case "watch":
		return cmdWatch(root, pos, kv, out)
	case "root":
		fmt.Fprintln(out, root)
		return nil
	case "inbox":
		return cmdInbox(root, pos, kv, out)
	case "hook":
		return cmdHook(root, hookInput, out)
	case "followup-gate":
		return cmdFollowupGate(root, hookInput, out)
	case "delta":
		return cmdDelta(root, pos, kv, out)
	case "push-gate":
		return cmdPushGate(root, kv, out)
	case "usage":
		return cmdUsage(root, out)
	case "card":
		return cmdCard(root, hookInput, out)
	case "mine":
		return cmdMine(root, kv, out)
	case "sync":
		return cmdSync(root, out)
	case "health":
		return cmdHealth(root, out)
	case "mayor":
		return cmdMayor(root, pos, kv, out)
	case "setup":
		return cmdSetup(root, pos, kv, out)
	case "help", "-h", "--help":
		fmt.Fprint(out, usage)
		return nil
	}
	return fmt.Errorf("unknown command %q; run jplan help", args[0])
}

func splitArgs(args []string) (pos []string, kv map[string]string) {
	kv = map[string]string{}
	for _, a := range args {
		if i := strings.Index(a, "="); i > 0 && !strings.ContainsAny(a[:i], " /\\:") {
			kv[a[:i]] = a[i+1:]
		} else {
			pos = append(pos, a)
		}
	}
	return
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func stamp() string { return now().Format("2006-01-02T15:04:05Z07:00") }

func loadAll(root string) ([]task, error) {
	var tasks []task
	projects, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	for _, p := range projects {
		if !p.IsDir() || strings.HasPrefix(p.Name(), "_") || strings.HasPrefix(p.Name(), ".") {
			continue
		}
		entries, _ := os.ReadDir(filepath.Join(root, p.Name()))
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			dir := filepath.Join(root, p.Name(), e.Name())
			data, err := os.ReadFile(filepath.Join(dir, "task.json"))
			if err != nil {
				continue
			}
			m := map[string]any{}
			if err := json.Unmarshal(data, &m); err != nil {
				return nil, fmt.Errorf("%s: %w", filepath.Join(dir, "task.json"), err)
			}
			tasks = append(tasks, task{dir: dir, m: m})
		}
	}
	sort.SliceStable(tasks, func(i, j int) bool {
		ri, rj := rank(tasks[i].s("status")), rank(tasks[j].s("status"))
		if ri != rj {
			return ri < rj
		}
		return tasks[i].s("updated") > tasks[j].s("updated")
	})
	return tasks, nil
}

func rank(status string) int {
	for i, s := range statuses {
		if s == status {
			return i
		}
	}
	return len(statuses)
}

func find(root, key string) (task, error) {
	tasks, err := loadAll(root)
	if err != nil {
		return task{}, err
	}
	var hits []task
	for _, t := range tasks {
		full := t.s("project") + "/" + t.s("id")
		if strings.EqualFold(t.s("id"), key) || strings.EqualFold(full, strings.ReplaceAll(key, `\`, "/")) {
			hits = append(hits, t)
		}
	}
	if len(hits) == 0 {
		for _, t := range tasks {
			if t.s("jira") != "" && strings.EqualFold(t.s("jira"), key) {
				hits = append(hits, t)
			}
		}
	}
	switch len(hits) {
	case 0:
		return task{}, fmt.Errorf("no task %q", key)
	case 1:
		return hits[0], nil
	}
	return task{}, fmt.Errorf("%q matches %d tasks; use <project>/<key>", key, len(hits))
}

// save writes through a temp file so a killed process never leaves half a task.json.
func save(t task) error {
	t.m["updated"] = stamp()
	data, err := json.MarshalIndent(t.m, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(t.dir, "task.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func apply(t task, kv map[string]string) error {
	for k, v := range kv {
		switch {
		case k == "status" && !contains(statuses, v):
			return fmt.Errorf("status %q; use one of %s", v, strings.Join(statuses, ", "))
		case k == "type" && !contains(types, v):
			return fmt.Errorf("type %q; use one of %s", v, strings.Join(types, ", "))
		case k == "id" || k == "project" || k == "created" || k == "updated" || k == "events" || k == "sessions" || k == "threads" || k == "reviewed":
			return fmt.Errorf("field %q is not settable", k)
		case v == "":
			delete(t.m, k)
		case k == "tokens":
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return fmt.Errorf("tokens %q is not a number", v)
			}
			t.m[k] = n
		default:
			t.m[k] = v
		}
	}
	return nil
}

func cmdNew(root string, pos []string, kv map[string]string, out io.Writer) error {
	if len(pos) != 2 {
		return errors.New("usage: jplan new <project> <key-or-slug> [title=...] [type=...]")
	}
	project, id := pos[0], pos[1]
	if strings.ContainsAny(project+id, `/\:*?"<>| `) || strings.HasPrefix(project, "_") {
		return errors.New("project and key must be plain folder names without spaces")
	}
	dir := filepath.Join(root, project, id)
	if _, err := os.Stat(filepath.Join(dir, "task.json")); err == nil {
		return fmt.Errorf("task %s/%s already exists", project, id)
	}
	t := task{dir: dir, m: map[string]any{
		"id": id, "project": project, "title": id, "type": "implement", "status": "todo", "created": stamp(),
	}}
	if err := queueGate(root, t, kv); err != nil {
		return err
	}
	return createLedgerTask(root, t, kv, out)
}

func createLedgerTask(root string, t task, kv map[string]string, out io.Writer) error {
	delete(kv, "force")
	if err := os.MkdirAll(t.dir, 0o755); err != nil {
		return err
	}
	if err := apply(t, kv); err != nil {
		return err
	}
	linkSession(root, t)
	if err := save(t); err != nil {
		return err
	}
	seed := map[string]string{
		"task.md":      fmt.Sprintf("# %s\n\n## What\n\n## Why\n\n## Source\n\n## Done when\n", t.s("title")),
		"plan.md":      "# Plan\n\n## Progress\n\n## Decisions\n\n## Surprises\n\n## Outcome\n",
		"decisions.md": "# Decisions\n\nOne entry per decision: ## D<n> <title>, then Decision, Why, Rejected, By (human|planner|review|triage), Date.\n",
		"feedback.md":  "# Feedback\n\nOne line per PR feedback item: - <nodeId> <fixed|answered|declined|deferred|noise> <evidence>. Every disposition but noise carries the reply URL.\n",
	}
	for name, body := range seed {
		path := filepath.Join(t.dir, name)
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				return err
			}
		}
	}
	fmt.Fprintln(out, "created", t.dir)
	return writeIndex(root, io.Discard)
}

func cmdLs(root string, pos []string, kv map[string]string, out io.Writer) error {
	tasks, err := loadAll(root)
	if err != nil {
		return err
	}
	all := contains(pos, "all")
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "PROJECT\tKEY\tTYPE\tSTATUS\tUPDATED\tNEXT")
	n := 0
	for _, t := range tasks {
		if (!all && !t.open()) || (kv["project"] != "" && !strings.EqualFold(kv["project"], t.s("project"))) {
			continue
		}
		next := t.s("next")
		if next == "" {
			next = t.s("title")
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", t.s("project"), t.s("id"), t.s("type"), t.s("status"), day(t.s("updated")), clip(next, 70))
		n++
	}
	w.Flush()
	fmt.Fprintf(out, "%d shown, %d total\n", n, len(tasks))
	return nil
}

func day(ts string) string {
	if len(ts) >= 10 {
		return ts[:10]
	}
	return ts
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func cmdShow(root string, pos []string, out io.Writer) error {
	if len(pos) != 1 {
		return errors.New("usage: jplan show <key>")
	}
	t, err := find(root, pos[0])
	if err != nil {
		return err
	}
	data, _ := json.MarshalIndent(t.m, "", "  ")
	fmt.Fprintf(out, "%s\n%s\n", t.dir, data)
	entries, _ := os.ReadDir(t.dir)
	var names []string
	for _, e := range entries {
		if e.Name() != "task.json" {
			names = append(names, e.Name())
		}
	}
	fmt.Fprintln(out, "files:", strings.Join(names, ", "))
	return nil
}

func cmdSet(root string, pos []string, kv map[string]string, out io.Writer) error {
	if len(pos) != 1 || len(kv) == 0 {
		return errors.New("usage: jplan set <key> field=value [field=value ...]")
	}
	t, err := find(root, pos[0])
	if err != nil {
		return err
	}
	if _, ok := kv["tier"]; ok {
		if err := setTier(root, t, kv); err != nil {
			return err
		}
	}
	if kv["status"] == "review" && t.s("type") == "implement" {
		if err := reviewGate(t, kv); err != nil {
			return err
		}
	}
	delete(kv, "force")
	if err := apply(t, kv); err != nil {
		return err
	}
	linkSession(root, t)
	if err := save(t); err != nil {
		return err
	}
	fmt.Fprintf(out, "updated %s/%s\n", t.s("project"), t.s("id"))
	return writeIndex(root, io.Discard)
}

func cmdEvent(root string, pos []string, out io.Writer) error {
	if len(pos) < 3 || strings.TrimSpace(strings.Join(pos[2:], " ")) == "" {
		return errors.New("usage: jplan event <key> <class> <note>; the note is what Improve reads")
	}
	t, err := find(root, pos[0])
	if err != nil {
		return err
	}
	addEvent(t, pos[1], strings.Join(pos[2:], " "))
	linkSession(root, t)
	if err := save(t); err != nil {
		return err
	}
	fmt.Fprintf(out, "event %s recorded on %s\n", pos[1], t.s("id"))
	return nil
}

type taskEvent struct{ class, at, note string }

func taskEvents(t task) []taskEvent {
	var list []taskEvent
	items, _ := t.m["events"].([]any)
	for _, e := range items {
		em, _ := e.(map[string]any)
		class, _ := em["class"].(string)
		at, _ := em["at"].(string)
		note, _ := em["note"].(string)
		list = append(list, taskEvent{class: class, at: at, note: note})
	}
	return list
}

type classCount struct {
	class         string
	tasks, events int
}

// A quiet watch run carries no event; counting it would push real patterns out of the window.
func recentTasks(tasks []task, last int) []task {
	var recent []task
	for _, t := range tasks {
		if t.s("track") != "watch" || len(taskEvents(t)) > 0 {
			recent = append(recent, t)
		}
	}
	sort.SliceStable(recent, func(i, j int) bool { return recent[i].s("updated") > recent[j].s("updated") })
	if len(recent) > last {
		recent = recent[:last]
	}
	return recent
}

type taskEvidence struct {
	key    string
	events []taskEvent
}

type classEvidence struct {
	class string
	tasks []taskEvidence
}

func (c classEvidence) keys() string {
	var keys []string
	for _, t := range c.tasks {
		keys = append(keys, t.key)
	}
	return strings.Join(keys, ", ")
}

func patternEvidence(tasks []task, last int) []classEvidence {
	counts, _ := classCounts(tasks, last)
	recent := recentTasks(tasks, last)
	var patterns []classEvidence
	for _, c := range counts {
		if c.tasks < patternTasks {
			continue
		}
		p := classEvidence{class: c.class}
		for _, t := range recent {
			var events []taskEvent
			for _, e := range taskEvents(t) {
				if e.class == c.class {
					events = append(events, e)
				}
			}
			if len(events) > 0 {
				p.tasks = append(p.tasks, taskEvidence{key: taskKey(t), events: events})
			}
		}
		patterns = append(patterns, p)
	}
	return patterns
}

func classCounts(tasks []task, last int) (counts []classCount, considered int) {
	recent := recentTasks(tasks, last)
	inTasks, total := map[string]int{}, map[string]int{}
	for _, t := range recent {
		seen := map[string]bool{}
		for _, e := range taskEvents(t) {
			total[e.class]++
			if !seen[e.class] {
				seen[e.class] = true
				inTasks[e.class]++
			}
		}
	}
	for class, n := range inTasks {
		counts = append(counts, classCount{class: class, tasks: n, events: total[class]})
	}
	sort.Slice(counts, func(i, j int) bool {
		if counts[i].tasks != counts[j].tasks {
			return counts[i].tasks > counts[j].tasks
		}
		return counts[i].class < counts[j].class
	})
	return counts, len(recent)
}

// cmdStats shows the class counts. A class seen in several different tasks is a pattern; many events in one task are not.
func cmdStats(root string, pos []string, kv map[string]string, out io.Writer) error {
	for _, p := range pos {
		if p != "detail" {
			return fmt.Errorf("stats does not know %q; usage: jplan stats [detail] [last=20]", p)
		}
	}
	last := statsWindow
	if v := kv["last"]; v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return fmt.Errorf("last=%q is not a positive number", v)
		}
		last = n
	}
	tasks, err := loadAll(root)
	if err != nil {
		return err
	}
	counts, considered := classCounts(tasks, last)
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "CLASS\tTASKS\tEVENTS\tPATTERN")
	for _, c := range counts {
		pattern := ""
		if c.tasks >= patternTasks {
			pattern = "yes"
		}
		fmt.Fprintf(w, "%s\t%d\t%d\t%s\n", c.class, c.tasks, c.events, pattern)
	}
	w.Flush()
	fmt.Fprintf(out, "over the %d most recent tasks; pattern = seen in %d or more tasks\n", considered, patternTasks)
	if !contains(pos, "detail") {
		return nil
	}
	for _, p := range patternEvidence(tasks, last) {
		fmt.Fprintf(out, "\n%s (%d tasks)\n", p.class, len(p.tasks))
		for _, t := range p.tasks {
			for _, e := range t.events {
				fmt.Fprintln(out, strings.TrimRight(fmt.Sprintf("  %s  %s  %s", t.key, day(e.at), oneLine(e.note)), " "))
			}
		}
	}
	return nil
}

func cmdIdea(root string, pos []string, out io.Writer) error {
	if len(pos) == 0 {
		return errors.New("usage: jplan idea <text>")
	}
	path := filepath.Join(root, "IDEAS.md")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		if err := os.WriteFile(path, []byte("# Ideas\n\nParked ideas. Promote one with `jplan new`.\n\n"), 0o644); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := fmt.Fprintf(f, "- %s: %s\n", now().Format("2006-01-02"), strings.Join(pos, " ")); err != nil {
		return err
	}
	fmt.Fprintln(out, "parked in", path)
	return nil
}

func writeIndex(root string, out io.Writer) error {
	tasks, err := loadAll(root)
	if err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Task index\n\nGenerated by `jplan index` on %s. Do not edit; edit `task.json` or use `jplan set`.\n\n", now().Format("2006-01-02 15:04"))
	b.WriteString("## Open\n\n| Project | Key | Type | Status | Updated | Next |\n|---|---|---|---|---|---|\n")
	open := 0
	var closed []task
	for _, t := range tasks {
		if !t.open() {
			closed = append(closed, t)
			continue
		}
		open++
		next := t.s("next")
		if next == "" {
			next = t.s("title")
		}
		fmt.Fprintf(&b, "| %s | [%s](%s/%s/task.md) | %s | %s | %s | %s |\n", t.s("project"), t.s("id"), t.s("project"), t.s("id"), t.s("type"), t.s("status"), day(t.s("updated")), strings.ReplaceAll(next, "|", "/"))
	}
	sort.SliceStable(closed, func(i, j int) bool { return closed[i].s("updated") > closed[j].s("updated") })
	fmt.Fprintf(&b, "\n%d open, %d closed.\n\n## Recently closed\n\n", open, len(closed))
	for i, t := range closed {
		if i == 10 {
			break
		}
		fmt.Fprintf(&b, "- %s %s/%s (%s): %s\n", day(t.s("updated")), t.s("project"), t.s("id"), t.s("status"), t.s("title"))
	}
	path := filepath.Join(root, "INDEX.md")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return err
	}
	fmt.Fprintln(out, "wrote", path)
	return nil
}

func dirSize(dir string) int64 {
	var n int64
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

func mb(n int64) string { return fmt.Sprintf("%.1f", float64(n)/1048576) }

func cmdClean(root string, pos []string, kv map[string]string, out io.Writer) error {
	days := 14
	if v := kv["days"]; v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return fmt.Errorf("days=%q is not a number", v)
		}
		days = n
	}
	doIt := contains(pos, "apply")
	tasks, err := loadAll(root)
	if err != nil {
		return err
	}
	cutoff := now().AddDate(0, 0, -days).Format("2006-01-02T15:04:05Z07:00")
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "PROJECT\tKEY\tSTATUS\tTOTAL MB\tSCRATCH MB\tACTION")
	var total, freed int64
	for _, t := range tasks {
		scratch := filepath.Join(t.dir, "scratch")
		size, ssize := dirSize(t.dir), dirSize(scratch)
		total += size
		action := ""
		if ssize > 0 && !t.open() && t.s("updated") < cutoff {
			action = "would remove scratch"
			if doIt {
				if err := os.RemoveAll(scratch); err != nil {
					return err
				}
				action = "removed scratch"
			}
			freed += ssize
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", t.s("project"), t.s("id"), t.s("status"), mb(size), mb(ssize), action)
	}
	w.Flush()
	verb := "would free"
	if doIt {
		verb = "freed"
	}
	fmt.Fprintf(out, "total %s MB; %s %s MB (scratch of tasks closed more than %d days ago)\n", mb(total), verb, mb(freed), days)
	return nil
}
