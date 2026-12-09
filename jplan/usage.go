package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	// Off by default: the owner keeps the main session going and keeps subagent contexts small instead.
	handoffDefault = 0
	handoffStep    = 50000
)

var (
	stdin      io.Reader = os.Stdin
	userHome             = os.UserHomeDir
	ledgerLine           = regexp.MustCompile(`Ledger: ([A-Za-z0-9._-]+)/([A-Za-z0-9._-]+) - `)
)

type tokenCount struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheWrite int64 `json:"cache_write"`
	CacheRead  int64 `json:"cache_read"`
}

func (c tokenCount) fresh() int64   { return c.Input + c.Output + c.CacheWrite }
func (c tokenCount) context() int64 { return c.Input + c.CacheWrite + c.CacheRead }

func (c *tokenCount) add(o tokenCount) {
	c.Input += o.Input
	c.Output += o.Output
	c.CacheWrite += o.CacheWrite
	c.CacheRead += o.CacheRead
}

type transcript struct {
	total tokenCount
	last  tokenCount
	key   string
}

// A reply is written once per content block with the same message id and usage, so usage counts once per id.
func readTranscript(path string) (transcript, error) {
	var tr transcript
	f, err := os.Open(path)
	if err != nil {
		return tr, err
	}
	defer f.Close()
	perMessage := map[string]tokenCount{}
	var order []string
	anchors := map[string]int{}
	var firstSeen []string
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 && bytes.Contains(line, []byte(`"type":"assistant"`)) {
			var rec struct {
				Message struct {
					ID    string `json:"id"`
					Usage *struct {
						Input      int64 `json:"input_tokens"`
						Output     int64 `json:"output_tokens"`
						CacheWrite int64 `json:"cache_creation_input_tokens"`
						CacheRead  int64 `json:"cache_read_input_tokens"`
					} `json:"usage"`
				} `json:"message"`
			}
			if json.Unmarshal(line, &rec) == nil && rec.Message.Usage != nil && rec.Message.ID != "" {
				u := rec.Message.Usage
				if _, seen := perMessage[rec.Message.ID]; !seen {
					order = append(order, rec.Message.ID)
				}
				perMessage[rec.Message.ID] = tokenCount{u.Input, u.Output, u.CacheWrite, u.CacheRead}
			}
			for _, m := range ledgerLine.FindAllSubmatch(line, -1) {
				key := string(m[1]) + "/" + string(m[2])
				if anchors[key] == 0 {
					firstSeen = append(firstSeen, key)
				}
				anchors[key]++
			}
		}
		if err != nil {
			break
		}
	}
	for _, id := range order {
		tr.total.add(perMessage[id])
	}
	if len(order) > 0 {
		tr.last = perMessage[order[len(order)-1]]
	}
	for _, key := range firstSeen {
		if anchors[key] > anchors[tr.key] {
			tr.key = key
		}
	}
	return tr, nil
}

func sessionUsage(transcriptPath string) (transcript, error) {
	tr, err := readTranscript(transcriptPath)
	if err != nil {
		return tr, err
	}
	agents, _ := filepath.Glob(filepath.Join(strings.TrimSuffix(transcriptPath, ".jsonl"), "subagents", "*.jsonl"))
	for _, path := range agents {
		if sub, err := readTranscript(path); err == nil {
			tr.total.add(sub.total)
		}
	}
	return tr, nil
}

// cmdUsage is a hook entry point: it must never fail or block a session, so every error ends in silence.
func cmdUsage(root string, out io.Writer) error {
	var ev struct {
		SessionID  string `json:"session_id"`
		Transcript string `json:"transcript_path"`
		Event      string `json:"hook_event_name"`
	}
	data, _ := io.ReadAll(io.LimitReader(stdin, 1<<20))
	if json.Unmarshal(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), &ev) != nil || ev.SessionID == "" || ev.Transcript == "" {
		return nil
	}
	switch ev.Event {
	case "Stop":
		recordUsage(root, ev.SessionID, ev.Transcript)
	case "UserPromptSubmit":
		if text := handoffNotice(root, ev.SessionID, ev.Transcript); text != "" {
			json.NewEncoder(out).Encode(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "UserPromptSubmit", "additionalContext": text}})
		}
	}
	return nil
}

func recordUsage(root, session, transcriptPath string) error {
	tr, err := sessionUsage(transcriptPath)
	if err != nil || tr.key == "" {
		return err
	}
	t, err := find(root, tr.key)
	if err != nil {
		return err
	}
	usage, _ := t.m["usage"].(map[string]any)
	if usage == nil {
		usage = map[string]any{}
	}
	if old, _ := json.Marshal(usage[session]); string(old) == mustJSON(tr.total) {
		return nil
	}
	usage[session] = tr.total
	t.m["usage"] = usage
	var sum int64
	for _, v := range usage {
		var c tokenCount
		raw, _ := json.Marshal(v)
		json.Unmarshal(raw, &c)
		sum += c.fresh()
	}
	t.m["tokens"] = sum
	return save(t)
}

func mustJSON(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

func handoffLimit() int64 {
	home, err := userHome()
	if err != nil {
		return handoffDefault
	}
	var cfg struct {
		HandoffTokens *int64 `json:"handoffTokens"`
	}
	if data, err := os.ReadFile(filepath.Join(home, ".claude", "jflow.json")); err == nil {
		if json.Unmarshal(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), &cfg) == nil && cfg.HandoffTokens != nil {
			return *cfg.HandoffTokens
		}
	}
	return handoffDefault
}

// Asks once when the context passes the limit and again each handoffStep above the last ask, not on every prompt.
func handoffNotice(root, session, transcriptPath string) string {
	limit := handoffLimit()
	home, err := userHome()
	if limit <= 0 || err != nil || strings.ContainsAny(session, `/\.`) {
		return ""
	}
	tr, err := readTranscript(transcriptPath)
	if err != nil {
		return ""
	}
	state := filepath.Join(home, ".claude", "state", "jplan-usage", session)
	size := tr.last.context()
	if size < limit {
		os.Remove(state)
		return ""
	}
	if data, err := os.ReadFile(state); err == nil {
		if asked, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); err == nil && size < asked+handoffStep {
			return ""
		}
	}
	if os.MkdirAll(filepath.Dir(state), 0o755) != nil || os.WriteFile(state, []byte(strconv.FormatInt(size, 10)), 0o644) != nil {
		return ""
	}
	where := "This session names no ledger task: say so, and ask the human whether to create one with `jplan new` or to hand off in chat."
	if t, err := find(root, tr.key); tr.key != "" && err == nil {
		where = "Write it to " + filepath.ToSlash(filepath.Join(t.dir, "handoff.md")) + " and run `jplan set " + tr.key + " next=...`."
	}
	return fmt.Sprintf("jflow context gate: this session holds about %dK tokens of context; the limit for one session is %dK. "+
		"Before the next piece of work, write the hand-off file: the objective; the state now, with verified facts apart from guesses; "+
		"decisions the human approved; approaches ruled out and why; the exact next step; paths, branches and worktrees; any half-applied change. %s "+
		"Then tell the human to continue in a fresh session. Finish a step that is nearly done first; do not start a new one.",
		size/1000, limit/1000, where)
}
