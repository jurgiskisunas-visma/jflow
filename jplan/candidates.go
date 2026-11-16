package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// A candidate is an orphan the daily run is asked to judge, with everything the brief prints so that the brief itself runs no command.
// Fetched marks facts that were read in full; they are kept until the thread or session changes, so each is read once.
type candidate struct {
	orphan
	Tail    string `json:"tail,omitempty"`
	Branch  string `json:"branch,omitempty"`
	Dirty   *int   `json:"dirty,omitempty"`
	Ahead   *int   `json:"ahead,omitempty"`
	Pending *int   `json:"pending,omitempty"`
	Fetched bool   `json:"fetched,omitempty"`
}

func (c candidate) facts() string {
	var facts []string
	if c.Branch != "" {
		facts = append(facts, "branch="+c.Branch)
	}
	if c.Dirty != nil && c.Ahead != nil {
		facts = append(facts, fmt.Sprintf("dirty=%d", *c.Dirty), fmt.Sprintf("ahead=%d", *c.Ahead))
	}
	if c.Pending != nil {
		facts = append(facts, fmt.Sprintf("pending=%d", *c.Pending))
	}
	return strings.Join(facts, " ")
}

func (r *syncRun) enrichCandidates(found []candidate) {
	read := map[string]candidate{}
	for _, c := range r.prev.Candidates {
		if c.Fetched {
			read[c.ID+"|"+c.UpdatedAt] = c
		}
	}
	for i := range found {
		if kept, ok := read[found[i].ID+"|"+found[i].UpdatedAt]; ok {
			found[i].Tail, found[i].Branch, found[i].Dirty, found[i].Ahead, found[i].Pending, found[i].Fetched = kept.Tail, kept.Branch, kept.Dirty, kept.Ahead, kept.Pending, true
			continue
		}
		r.fetchCandidate(&found[i])
	}
}

// A thread T3 cannot show keeps the session record's data and is read again at the next tick.
func (r *syncRun) fetchCandidate(c *candidate) {
	rec := r.recordOf(c.orphan)
	c.Tail, c.Fetched = rec.Tail, true
	dir := rec.Cwd
	if c.Kind == "thread" {
		shown, err := r.showThread(c.ID)
		if err != nil {
			c.Fetched = false
		} else {
			c.Branch = plainText(shown.Thread.Branch, 100)
			pending := shown.Thread.Pending
			c.Pending = &pending
			if shown.Thread.WorktreePath != "" {
				dir = shown.Thread.WorktreePath
			}
			if text := shown.assistantTail(); text != "" {
				c.Tail = lastChars(text, tailRunes)
			}
		}
	}
	if g, ok := gitStatus(dir); ok {
		c.Dirty, c.Ahead = &g.dirty, &g.ahead
		if c.Branch == "" {
			c.Branch = plainText(g.branch, 100)
		}
	}
}

func (r *syncRun) recordOf(o orphan) sessionRecord {
	var found sessionFile
	for _, sf := range r.sessions {
		if (o.Kind == "session" && sf.rec.ID == o.ID) || (o.Kind == "thread" && sf.rec.Thread == o.ID && sf.activity().After(found.activity())) {
			found = sf
		}
	}
	return found.rec
}

type threadShow struct {
	Thread struct {
		Branch       string        `json:"branch"`
		WorktreePath string        `json:"worktreePath"`
		Pending      int           `json:"pendingRequestCount"`
		Messages     []threadReply `json:"messages"`
	} `json:"thread"`
	Messages []threadReply `json:"messages"`
}

type threadReply struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

func (s threadShow) assistantTail() string {
	messages := s.Messages
	if len(messages) == 0 {
		messages = s.Thread.Messages
	}
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "assistant" {
			return messages[i].Text
		}
	}
	return ""
}

func (r *syncRun) showThread(id string) (threadShow, error) {
	var shown threadShow
	out, err := execCmd("", 0, r.cfg.T3Command, "thread", "show", "--messages", "2", "--json", id)
	if err != nil {
		return shown, err
	}
	if err := json.Unmarshal(out, &shown); err != nil {
		return shown, fmt.Errorf("t3 thread show output is not JSON: %w", err)
	}
	return shown, nil
}

type gitState struct {
	branch       string
	dirty, ahead int
}

// No optional locks and no fsmonitor: reading the owner's repository must not write to it or run a program its config names.
func gitStatus(dir string) (gitState, bool) {
	if info, err := os.Stat(dir); dir == "" || err != nil || !info.IsDir() {
		return gitState{}, false
	}
	out, err := execCmd("", 0, "git", "--no-optional-locks", "-c", "core.fsmonitor=false", "-C", dir, "status", "--porcelain=v2", "--branch", "--untracked-files=no")
	if err != nil {
		return gitState{}, false
	}
	var g gitState
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimRight(line, "\r")
		var behind int
		switch {
		case line == "":
		case strings.HasPrefix(line, "# branch.head "):
			g.branch = strings.TrimPrefix(line, "# branch.head ")
		case strings.HasPrefix(line, "# branch.ab "):
			fmt.Sscanf(line, "# branch.ab +%d -%d", &g.ahead, &behind)
		case strings.HasPrefix(line, "#"):
		default:
			g.dirty++
		}
	}
	return g, true
}
