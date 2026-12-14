package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// repoPolicy holds prReviewers and autoMerge from every profile, keyed by lower-case repo name.
type repoPolicy struct {
	reviewers                  map[string][]string
	autoMerge                  map[string]bool
	hasReviewers, hasAutoMerge bool
}

func loadRepoPolicy(root string) repoPolicy {
	p := repoPolicy{reviewers: map[string][]string{}, autoMerge: map[string]bool{}}
	files, _ := filepath.Glob(filepath.Join(root, "_profiles", "*.json"))
	for _, path := range files {
		var profile struct {
			PRReviewers map[string][]string `json:"prReviewers"`
			AutoMerge   map[string]bool     `json:"autoMerge"`
		}
		if readJSON(path, &profile) != nil {
			continue
		}
		p.hasReviewers = p.hasReviewers || profile.PRReviewers != nil
		p.hasAutoMerge = p.hasAutoMerge || profile.AutoMerge != nil
		for repo, logins := range profile.PRReviewers {
			p.reviewers[strings.ToLower(repo)] = logins
		}
		for repo, on := range profile.AutoMerge {
			p.autoMerge[strings.ToLower(repo)] = on
		}
	}
	return p
}

func repoName(nameWithOwner string) string {
	return strings.ToLower(nameWithOwner[strings.LastIndex(nameWithOwner, "/")+1:])
}

func (p repoPolicy) missing() string {
	var keys []string
	if !p.hasReviewers {
		keys = append(keys, "prReviewers")
	}
	if !p.hasAutoMerge {
		keys = append(keys, "autoMerge")
	}
	if len(keys) == 0 {
		return ""
	}
	return "No profile sets " + strings.Join(keys, " or ") + `; add them per repo in _profiles/<project>.json, for example "prReviewers": {"core": ["login"]}, "autoMerge": {"core": false}.`
}

func (p repoPolicy) autoMergeText(repo string) string {
	on, ok := p.autoMerge[repoName(repo)]
	switch {
	case !ok:
		return "auto-merge not set"
	case on:
		return "auto-merge on"
	}
	return "auto-merge off"
}

func waitingRows(tasks []task) []string {
	var waiting []task
	for _, t := range tasks {
		if t.s("status") == "waiting" {
			waiting = append(waiting, t)
		}
	}
	sort.SliceStable(waiting, func(i, j int) bool { return waiting[i].s("updated") < waiting[j].s("updated") })
	var rows []string
	for _, t := range waiting {
		age := 0
		if at, ok := parseTime(t.s("updated")); ok {
			age = int(now().Sub(at) / (24 * time.Hour))
		}
		next := t.s("next")
		if next == "" {
			next = t.s("title")
		}
		rows = append(rows, fmt.Sprintf("%s (%dd): %s", taskKey(t), age, plainText(next, 160)))
	}
	return rows
}

// A PR whose base is the head branch of another open PR of mine in the same repo merges after it; then the oldest goes first.
func mergeOrder(prs []prInfo) []prInfo {
	head := map[string]prInfo{}
	for _, p := range prs {
		head[p.Repo+"\x00"+p.Branch] = p
	}
	depth := func(p prInfo) int {
		d := 0
		for base, ok := head[p.Repo+"\x00"+p.Base]; ok && d < len(prs); base, ok = head[base.Repo+"\x00"+base.Base] {
			d++
		}
		return d
	}
	var ready []prInfo
	for _, p := range prs {
		if !p.Draft && p.ReviewDecision == "APPROVED" && p.Checks == "SUCCESS" {
			ready = append(ready, p)
		}
	}
	sort.SliceStable(ready, func(i, j int) bool {
		if di, dj := depth(ready[i]), depth(ready[j]); di != dj {
			return di < dj
		}
		return orDefault(ready[i].CreatedAt, ready[i].UpdatedAt) < orDefault(ready[j].CreatedAt, ready[j].UpdatedAt)
	})
	return ready
}

func (r *syncRun) mergeRows(policy repoPolicy) []string {
	var rows []string
	for _, p := range mergeOrder(r.st.PRs) {
		rows = append(rows, fmt.Sprintf("[%s#%d](%s) %s (base %s, %s)", p.Repo, p.Number, p.boardURL(), plainText(p.Title, 100), plainText(p.Base, 60), policy.autoMergeText(p.Repo)))
	}
	return rows
}

func numbered(b *strings.Builder, title string, rows []string, note string) {
	fmt.Fprintf(b, "## %s (%d)\n\n", title, len(rows))
	if len(rows) == 0 {
		b.WriteString("none\n")
	}
	for i, row := range rows {
		fmt.Fprintf(b, "%d. %s\n", i+1, row)
	}
	if note != "" {
		b.WriteString("\n" + note + "\n")
	}
	b.WriteString("\n")
}

func needReviewers(prs []prInfo) []prInfo {
	var list []prInfo
	for _, p := range prs {
		if !p.Draft && p.ReviewDecision == "REVIEW_REQUIRED" {
			list = append(list, p)
		}
	}
	return list
}

// The draft is never sent: the owner copies it into Slack by hand.
func writeSlackDraft(root string, prs []prInfo, policy repoPolicy) error {
	list := needReviewers(prs)
	if len(list) == 0 {
		return nil
	}
	date := now().Format(dayLayout)
	var b strings.Builder
	fmt.Fprintf(&b, "# Slack draft %s\n\nDraft only; the Mayor never sends it.\n\nThese pull requests need a review:\n", date)
	for _, p := range list {
		who := "no reviewers in the profile"
		if logins := policy.reviewers[repoName(p.Repo)]; len(logins) > 0 {
			who = "@" + strings.Join(logins, " @")
		}
		fmt.Fprintf(&b, "- %s %s (%s)\n", plainText(p.Title, 100), p.boardURL(), who)
	}
	path := mayorPath(root, "drafts", "slack-"+date+".md")
	if old, err := os.ReadFile(path); err == nil && string(old) == b.String() {
		return nil
	}
	return writeFileAtomic(path, []byte(b.String()))
}
