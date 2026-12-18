package main

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// The follow-up gate makes "the session owns its PR until merged" a hook, not an instruction:
// Stop is blocked while the owner thread does not watch an open task PR until merged, or has not seen a new set of open feedback;
// a watch that would end before the merge is denied; an unwatch asks the human.

const (
	watchTool    = "mcp__t3-code__watch_pull_request"
	unwatchTool  = "mcp__t3-code__unwatch_pull_request"
	linkTool     = "mcp__t3-code__link_pull_request"
	linkManyTool = "mcp__t3-code__link_pull_requests"
)

type gateEvent struct {
	Name       string         `json:"hook_event_name"`
	SessionID  string         `json:"session_id"`
	StopActive bool           `json:"stop_hook_active"`
	Tool       string         `json:"tool_name"`
	Input      map[string]any `json:"tool_input"`
}

// Hooks must not disturb a session: any failure here means no decision.
func cmdFollowupGate(root string, in io.Reader, out io.Writer) error {
	payload, _ := io.ReadAll(io.LimitReader(in, hookInputLimit))
	var ev gateEvent
	if json.Unmarshal(payload, &ev) != nil {
		return nil
	}
	switch ev.Name {
	case "Stop":
		gateStop(root, ev, out)
	case "PreToolUse":
		gatePreTool(root, ev, out)
	case "PostToolUse":
		gatePostTool(root, ev)
	}
	return nil
}

func prKey(url string) string {
	if m := prParts.FindStringSubmatch(url); m != nil {
		return strings.ToLower(m[1] + "/" + m[2] + "/" + m[3])
	}
	return ""
}

func inputPRKey(in map[string]any) string {
	if u, _ := in["url"].(string); u != "" {
		return prKey(u)
	}
	repo, _ := in["repository"].(string)
	num := ""
	switch n := in["number"].(type) {
	case float64:
		num = strconv.Itoa(int(n))
	case string:
		num = n
	}
	if repo == "" || num == "" {
		return ""
	}
	return strings.ToLower(strings.TrimPrefix(repo, "https://github.com/") + "/" + num)
}

func list(m map[string]any, key string) []string {
	var out []string
	for _, v := range asList(m[key]) {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func asList(v any) []any { l, _ := v.([]any); return l }

func asMap(m map[string]any, key string) map[string]any {
	if w, ok := m[key].(map[string]any); ok {
		return w
	}
	w := map[string]any{}
	m[key] = w
	return w
}

// promote moves value to the end of the list: the last entry is the current owner.
func promote(m map[string]any, key, value string) {
	var kept []any
	for _, v := range asList(m[key]) {
		if v != value {
			kept = append(kept, v)
		}
	}
	m[key] = append(kept, value)
}

// owns: the latest T3 thread linked to the task is its owner; outside T3, the latest session.
func owns(t task, sessionID string) bool {
	if thread := os.Getenv("T3CODE_THREAD_ID"); thread != "" {
		th := list(t.m, "threads")
		return len(th) > 0 && th[len(th)-1] == thread
	}
	ss := list(t.m, "sessions")
	return sessionID != "" && len(ss) > 0 && ss[len(ss)-1] == sessionID
}

func openStatus(t task) bool {
	s := t.s("status")
	return s != "done" && s != "dropped"
}

func taskForPR(root, key string) (task, bool) {
	tasks, _ := loadAll(root)
	for _, t := range tasks {
		if !openStatus(t) {
			continue
		}
		for _, u := range prURLs(t.s("pr")) {
			if prKey(u) == key {
				return t, true
			}
		}
	}
	return task{}, false
}

func hookDecision(out io.Writer, decision, reason string) {
	data, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "PreToolUse", "permissionDecision": decision, "permissionDecisionReason": reason}})
	fmt.Fprintln(out, string(data))
}

func gatePreTool(root string, ev gateEvent, out io.Writer) {
	key := inputPRKey(ev.Input)
	t, ok := taskForPR(root, key)
	if key == "" || !ok {
		return
	}
	switch ev.Tool {
	case watchTool:
		until, _ := ev.Input["until"].(string)
		current, _ := asMap(t.m, "watches")[key].(string)
		if until == "merged" || (until == "" && current == "merged") {
			return
		}
		hookDecision(out, "deny", fmt.Sprintf(`jflow: %s owns this PR until it is merged. Watch it with until:"merged", not %q.`, taskKey(t), orDefault(until, "checks")))
	case unwatchTool:
		hookDecision(out, "ask", fmt.Sprintf("jflow: %s owns this PR until it is merged. Unwatch only on the owner's word.", taskKey(t)))
	}
}

func inputPRURLs(in map[string]any) []string {
	var urls []string
	for _, u := range asList(in["urls"]) {
		if s, ok := u.(string); ok && prKey(s) != "" {
			urls = append(urls, s)
		}
	}
	if key := inputPRKey(in); key != "" && len(urls) == 0 {
		if u, _ := in["url"].(string); prKey(u) != "" {
			return []string{u}
		}
		parts := strings.Split(key, "/")
		urls = append(urls, "https://github.com/"+parts[0]+"/"+parts[1]+"/pull/"+parts[2])
	}
	return urls
}

// adoptPR gives a PR no task has to the one open task this session owns, so a forgotten `jplan set pr=` cannot switch the gate off.
func adoptPR(root, url, sessionID string) {
	if _, ok := taskForPR(root, prKey(url)); ok {
		return
	}
	tasks, _ := loadAll(root)
	var mine []task
	for _, t := range tasks {
		if openStatus(t) && owns(t, sessionID) {
			mine = append(mine, t)
		}
	}
	if len(mine) != 1 {
		return
	}
	t := mine[0]
	t.m["pr"] = strings.TrimLeft(t.s("pr")+", "+url, ", ")
	save(t)
}

func gatePostTool(root string, ev gateEvent) {
	switch ev.Tool {
	case watchTool, unwatchTool, linkTool, linkManyTool:
	default:
		return
	}
	if ev.Tool != unwatchTool {
		for _, u := range inputPRURLs(ev.Input) {
			adoptPR(root, u, ev.SessionID)
		}
	}
	if ev.Tool != watchTool && ev.Tool != unwatchTool {
		return
	}
	key := inputPRKey(ev.Input)
	t, ok := taskForPR(root, key)
	if key == "" || !ok {
		return
	}
	watches := asMap(t.m, "watches")
	if ev.Tool == unwatchTool {
		delete(watches, key)
	} else {
		until, _ := ev.Input["until"].(string)
		if until == "" {
			until, _ = watches[key].(string)
		}
		watches[key] = orDefault(until, "checks")
		// Watching links the task to this session even when the Mayor's linking is off.
		if thread := os.Getenv("T3CODE_THREAD_ID"); thread != "" {
			promote(t.m, "threads", thread)
		}
		if sessionIDPat.MatchString(ev.SessionID) {
			promote(t.m, "sessions", ev.SessionID)
		}
	}
	save(t)
}

func feedbackSet(items []feedbackItem) (string, int) {
	var ids []string
	for _, it := range items {
		if it.Status == "open" {
			ids = append(ids, it.ID)
		}
	}
	if len(ids) == 0 {
		return "", 0
	}
	sort.Strings(ids)
	sum := sha1.Sum([]byte(strings.Join(ids, "\n")))
	return hex.EncodeToString(sum[:6]), len(ids)
}

type prFeedback struct {
	url, key, set string
	open          int
	merged        bool
}

func taskFeedback(t task) []prFeedback {
	ledger := ""
	if data, err := os.ReadFile(filepath.Join(t.dir, "feedback.md")); err == nil {
		ledger = string(data)
	}
	var out []prFeedback
	for _, url := range prURLs(t.s("pr")) {
		st, items, truncated, err := fetchFeedback(url)
		if err != nil {
			continue
		}
		f := prFeedback{url: url, key: prKey(url), merged: st.State != "OPEN"}
		f.set, f.open = feedbackSet(applyLedger(items, ledger))
		if truncated && f.set == "" {
			f.set, f.open = "truncated", 1
		}
		out = append(out, f)
	}
	return out
}

func gateStop(root string, ev gateEvent, out io.Writer) {
	if ev.StopActive || inMayorFolder(root, "") {
		return
	}
	tasks, _ := loadAll(root)
	var reasons []string
	for _, t := range tasks {
		if !openStatus(t) || t.s("pr") == "" || !owns(t, ev.SessionID) {
			continue
		}
		watches, seen := asMap(t.m, "watches"), asMap(t.m, "followupSeen")
		changed := false
		for _, f := range taskFeedback(t) {
			if f.merged {
				continue
			}
			if os.Getenv("T3CODE_THREAD_ID") != "" && watches[f.key] != "merged" {
				reasons = append(reasons, fmt.Sprintf(`%s: PR %s is open and this thread does not watch it until merged. Call watch_pull_request with url %s and until:"merged".`, taskKey(t), f.url, f.url))
			}
			if f.open > 0 && seen[f.key] != f.set {
				msg := "%s: %d open feedback item(s) on %s. Run the jflow followup card now (jplan feedback %s, then the jflow-followup Workflow); do not wait to be asked."
				if t.s("type") == "review" {
					// Someone else's PR: never triage or fix its feedback, only answer replies to our own review.
					msg = "%s: %d new item(s) on %s, a PR you review. Run j-peer-review step 8 (replies and re-review) for %s; do not run the followup card or change the author's branch."
				}
				reasons = append(reasons, fmt.Sprintf(msg, taskKey(t), f.open, f.url, t.s("id")))
				seen[f.key], changed = f.set, true
			}
		}
		if changed {
			save(t)
		}
	}
	if len(reasons) == 0 {
		return
	}
	data, _ := json.Marshal(map[string]string{"decision": "block", "reason": "jflow follow-up gate:\n" + strings.Join(reasons, "\n")})
	fmt.Fprintln(out, string(data))
}

// feedbackConditions is the backstop for a thread that is not awake: open feedback no owner session has seen goes to the inbox.
func feedbackConditions(tasks []task) []condition {
	var conds []condition
	for _, t := range tasks {
		if s := t.s("status"); (s != "review" && s != "waiting") || t.s("pr") == "" {
			continue
		}
		seen := asMap(t.m, "followupSeen")
		for _, f := range taskFeedback(t) {
			if f.merged || f.open == 0 || seen[f.key] == f.set {
				continue
			}
			id := fmt.Sprintf("feedback:%s:%s:%s", taskKey(t), f.key, f.set)
			conds = append(conds, condition{id: id, key: id, kind: "pr-feedback", link: f.url,
				title: fmt.Sprintf("%s: %d unhandled PR feedback item(s), no session has picked them up", taskKey(t), f.open)})
		}
	}
	return conds
}
