package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const feedbackPage = 100

const feedbackQuery = `query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){pullRequest(number:$number){` +
	`author{login} ` +
	`reviewThreads(first:100){totalCount nodes{id isResolved isOutdated path line comments(first:1){nodes{author{login} body url}}}} ` +
	`reviews(first:100){totalCount nodes{id state body url author{login}}} ` +
	`comments(first:100){totalCount nodes{id body url author{login}}}}}}`

var (
	feedbackLine = regexp.MustCompile(`(?m)^- (\S+) (fixed|answered|declined|deferred|noise)\b(.*)$`)
	prParts      = regexp.MustCompile(`^https://github\.com/([^/]+)/([^/]+)/pull/(\d+)`)
	safeLogin    = regexp.MustCompile(`^[A-Za-z0-9-]+(\[bot\])?$`)
	// plainText would break "://", so a GitHub URL is kept only when it is a plain github.com address.
	safeGitHubURL = regexp.MustCompile(`^https://github\.com/[A-Za-z0-9._~/?#=&%+-]*$`)
)

type feedbackItem struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Author   string `json:"author"`
	URL      string `json:"url"`
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Outdated bool   `json:"outdated"`
	Excerpt  string `json:"excerpt"`
	Status   string `json:"status"`
	Evidence string `json:"evidence"`
	Note     string `json:"note"`
}

type feedbackChecks struct {
	Passed  int      `json:"passed"`
	Failed  []string `json:"failed"`
	Pending []string `json:"pending"`
}

type feedbackPR struct {
	URL       string         `json:"url"`
	State     string         `json:"state"`
	Draft     bool           `json:"draft"`
	Head      string         `json:"head"`
	Checks    feedbackChecks `json:"checks"`
	Truncated bool           `json:"truncated"`
	Error     string         `json:"error,omitempty"`
	Open      int            `json:"open"`
	Items     []feedbackItem `json:"items"`
}

func (p feedbackPR) blocked() bool { return p.Open > 0 || p.Truncated || p.Error != "" }

type ghLogin struct{ Login string }

type feedbackGraph struct {
	Data struct {
		Repository struct {
			PullRequest *struct {
				Author        *ghLogin
				ReviewThreads struct {
					TotalCount int
					Nodes      []struct {
						ID                     string
						IsResolved, IsOutdated bool
						Path                   string
						Line                   *int
						Comments               struct {
							Nodes []struct {
								Author    *ghLogin
								Body, URL string
							}
						}
					}
				}
				Reviews struct {
					TotalCount int
					Nodes      []struct {
						ID, State, Body, URL string
						Author               *ghLogin
					}
				}
				Comments struct {
					TotalCount int
					Nodes      []struct {
						ID, Body, URL string
						Author        *ghLogin
					}
				}
			}
		}
	}
	Errors []struct{ Message string }
}

func login(a *ghLogin) string {
	if a == nil {
		return "ghost"
	}
	if safeLogin.MatchString(a.Login) {
		return a.Login
	}
	return plainText(a.Login, 60)
}

func githubURL(u string) string {
	if safeGitHubURL.MatchString(u) {
		return u
	}
	return ""
}

func fetchFeedback(url string) (prStatus, []feedbackItem, bool, error) {
	var pr prStatus
	m := prParts.FindStringSubmatch(url)
	if m == nil {
		return pr, nil, false, errors.New("not a GitHub pull request URL")
	}
	data, err := execCmd("", 0, "gh", "pr", "view", url, "--json", prFields)
	if err == nil && json.Unmarshal(data, &pr) != nil {
		err = errors.New("gh output is not JSON")
	}
	if err != nil {
		return pr, nil, false, err
	}
	// owner and name go as -f strings: -F would turn a numeric owner into a number.
	data, err = execCmd("", 0, "gh", "api", "graphql", "-f", "query="+feedbackQuery, "-f", "owner="+m[1], "-f", "name="+m[2], "-F", "number="+m[3])
	if err != nil {
		return pr, nil, false, err
	}
	var g feedbackGraph
	if err := json.Unmarshal(data, &g); err != nil {
		return pr, nil, false, errors.New("gh output is not JSON")
	}
	if len(g.Errors) > 0 {
		return pr, nil, false, errors.New(g.Errors[0].Message)
	}
	p := g.Data.Repository.PullRequest
	if p == nil {
		return pr, nil, false, errors.New("pull request not found")
	}
	mine := func(a *ghLogin) bool {
		return p.Author != nil && a != nil && strings.EqualFold(a.Login, p.Author.Login)
	}
	var items []feedbackItem
	for _, th := range p.ReviewThreads.Nodes {
		if len(th.Comments.Nodes) == 0 || mine(th.Comments.Nodes[0].Author) {
			continue
		}
		c := th.Comments.Nodes[0]
		it := feedbackItem{ID: plainText(th.ID, 100), Kind: "thread", Author: login(c.Author), URL: githubURL(c.URL),
			Path: plainText(th.Path, 200), Outdated: th.IsOutdated, Excerpt: plainText(c.Body, 120), Status: "open"}
		if th.Line != nil {
			it.Line = *th.Line
		}
		if th.IsResolved {
			it.Status = "resolved"
		}
		items = append(items, it)
	}
	for _, r := range p.Reviews.Nodes {
		if strings.TrimSpace(r.Body) == "" || r.State == "PENDING" || mine(r.Author) {
			continue
		}
		items = append(items, feedbackItem{ID: plainText(r.ID, 100), Kind: "review", Author: login(r.Author), URL: githubURL(r.URL),
			Excerpt: plainText(r.Body, 120), Status: "open"})
	}
	for _, c := range p.Comments.Nodes {
		if mine(c.Author) {
			continue
		}
		items = append(items, feedbackItem{ID: plainText(c.ID, 100), Kind: "comment", Author: login(c.Author), URL: githubURL(c.URL),
			Excerpt: plainText(c.Body, 120), Status: "open"})
	}
	truncated := p.ReviewThreads.TotalCount > len(p.ReviewThreads.Nodes) || p.Reviews.TotalCount > len(p.Reviews.Nodes) ||
		p.Comments.TotalCount > len(p.Comments.Nodes)
	return pr, items, truncated, nil
}

// applyLedger closes an item that has a valid feedback.md line; a broken line leaves it open and says why.
func applyLedger(items []feedbackItem, ledger string) []feedbackItem {
	type entry struct{ disposition, evidence string }
	lines := map[string]entry{}
	for _, m := range feedbackLine.FindAllStringSubmatch(ledger, -1) {
		lines[m[1]] = entry{m[2], strings.TrimSpace(m[3])}
	}
	for i, it := range items {
		e, ok := lines[it.ID]
		if !ok {
			continue
		}
		note := ""
		switch {
		case e.disposition == "noise" && e.evidence == "":
			note = "needs a reason"
		case e.disposition != "noise" && !strings.Contains(e.evidence, "https://"):
			note = "needs reply URL"
		}
		if note != "" {
			if it.Status == "open" {
				items[i].Note = note
			}
			continue
		}
		items[i].Status = e.disposition
		items[i].Evidence = plainText(e.evidence, 300)
	}
	return items
}

func feedbackTarget(root, arg string) (task, bool, []string, error) {
	if !strings.HasPrefix(arg, "https://") {
		t, err := find(root, arg)
		if err != nil {
			return task{}, false, nil, err
		}
		urls := prURLs(t.s("pr"))
		if len(urls) == 0 {
			return task{}, false, nil, fmt.Errorf("%s has no pull request URL; run jplan set %s pr=<url>", taskKey(t), taskKey(t))
		}
		return t, true, urls, nil
	}
	m := prParts.FindStringSubmatch(arg)
	if m == nil {
		return task{}, false, nil, fmt.Errorf("%q is not a GitHub pull request URL", arg)
	}
	canonical := func(m []string) string { return strings.ToLower(m[1] + "/" + m[2] + "/" + m[3]) }
	// The ledger is optional here: a PR outside it is still checked, with resolved threads as the only closed items.
	tasks, _ := loadAll(root)
	for _, t := range tasks {
		for _, u := range prURLs(t.s("pr")) {
			if um := prParts.FindStringSubmatch(u); um != nil && canonical(um) == canonical(m) {
				return t, true, []string{arg}, nil
			}
		}
	}
	return task{}, false, []string{arg}, nil
}

func cmdFeedback(root string, pos []string, kv map[string]string, out io.Writer) error {
	if len(pos) != 1 {
		return errors.New("usage: jplan feedback <key|pr-url> [json=1] [html=<path>]")
	}
	t, hasTask, urls, err := feedbackTarget(root, pos[0])
	if err != nil {
		return err
	}
	ledger := ""
	if hasTask {
		if data, err := os.ReadFile(filepath.Join(t.dir, "feedback.md")); err == nil {
			ledger = string(data)
		}
	}
	var prs []feedbackPR
	open, failed, truncated := 0, 0, 0
	for _, url := range urls {
		p := feedbackPR{URL: url, Checks: feedbackChecks{Failed: []string{}, Pending: []string{}}, Items: []feedbackItem{}}
		st, items, trunc, err := fetchFeedback(url)
		if err != nil {
			p.Error = plainText(err.Error(), 200)
			failed++
			prs = append(prs, p)
			continue
		}
		p.State, p.Draft, p.Head = plainText(st.State, 60), st.IsDraft, plainText(st.HeadRefOid, 60)
		for _, c := range st.StatusCheckRollup {
			name := plainText(c.Name+c.Context, 100)
			switch checkOutcome(c) {
			case "passed":
				p.Checks.Passed++
			case "failed":
				p.Checks.Failed = append(p.Checks.Failed, name)
			default:
				p.Checks.Pending = append(p.Checks.Pending, name)
			}
		}
		p.Truncated = trunc
		if trunc {
			truncated++
		}
		if items != nil {
			p.Items = applyLedger(items, ledger)
		}
		for _, it := range p.Items {
			if it.Status == "open" {
				p.Open++
			}
		}
		open += p.Open
		prs = append(prs, p)
	}

	if path := kv["html"]; path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, renderFeedbackHTML(prs), 0o644); err != nil {
			return err
		}
	}

	summary := "feedback clear"
	if open > 0 || truncated > 0 || failed > 0 {
		summary = fmt.Sprintf("feedback open: %d", open)
		if truncated > 0 {
			summary += fmt.Sprintf(", truncated at %d on %d PR(s)", feedbackPage, truncated)
		}
		if failed > 0 {
			summary += fmt.Sprintf(", lookup failed on %d PR(s)", failed)
		}
	}

	if kv["json"] != "" {
		data, err := json.MarshalIndent(map[string]any{"open": open, "prs": prs}, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(out, string(data))
	} else {
		for _, p := range prs {
			writeFeedbackText(out, p)
		}
		if path := kv["html"]; path != "" {
			fmt.Fprintln(out, "html", path)
		}
		fmt.Fprintln(out, summary)
	}
	if open > 0 || truncated > 0 || failed > 0 {
		return exitError{code: 1, msg: "merge gate: " + summary}
	}
	return nil
}

func writeFeedbackText(out io.Writer, p feedbackPR) {
	fmt.Fprintln(out, p.URL)
	if p.Error != "" {
		fmt.Fprintf(out, "  lookup failed: %s\n", p.Error)
		return
	}
	kinds := map[string]int{}
	for _, it := range p.Items {
		if it.Status == "open" {
			kinds[it.Kind]++
		}
	}
	fmt.Fprintf(out, "  open %d of %d (threads %d, reviews %d, comments %d)\n", p.Open, len(p.Items), kinds["thread"], kinds["review"], kinds["comment"])
	if p.Truncated {
		fmt.Fprintf(out, "  truncated at %d: more items exist than were read, so the PR counts as open\n", feedbackPage)
	}
	for _, it := range p.Items {
		if it.Status != "open" {
			continue
		}
		where := ""
		if it.Path != "" {
			where = " " + it.Path
			if it.Line > 0 {
				where += fmt.Sprintf(":%d", it.Line)
			}
		}
		tail := ""
		if it.URL != "" {
			tail = " " + it.URL
		}
		if it.Note != "" {
			tail += " (" + it.Note + ")"
		}
		fmt.Fprintf(out, "  OPEN %s %s by %s%s %q%s\n", it.Kind, it.ID, it.Author, where, it.Excerpt, tail)
	}
}
