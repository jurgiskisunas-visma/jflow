package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeFeedbackGH answers gh pr view and gh api graphql from the map by PR URL: [0] is the view JSON, [1] the GraphQL JSON.
func fakeFeedbackGH(t *testing.T, answers map[string][2]string) {
	t.Helper()
	real := execCmd
	execCmd = func(dir string, timeout time.Duration, name string, args ...string) ([]byte, error) {
		if name != "gh" {
			return real(dir, timeout, name, args...)
		}
		switch {
		case len(args) == 5 && args[0] == "pr" && args[1] == "view" && args[3] == "--json" && args[4] == prFields:
			if a, ok := answers[args[2]]; ok {
				return []byte(a[0]), nil
			}
		case len(args) >= 2 && args[0] == "api" && args[1] == "graphql":
			vars := map[string]string{}
			for i := 2; i+1 < len(args); i += 2 {
				k, v, _ := strings.Cut(args[i+1], "=")
				vars[k] = v
			}
			if !strings.Contains(vars["query"], "reviewThreads(first:100)") {
				t.Errorf("unexpected query %q", vars["query"])
			}
			if a, ok := answers["https://github.com/"+vars["owner"]+"/"+vars["name"]+"/pull/"+vars["number"]]; ok {
				return []byte(a[1]), nil
			}
		default:
			t.Errorf("unexpected gh %v", args)
			return nil, errors.New("unexpected gh call")
		}
		return nil, errors.New("gh: could not resolve to a PullRequest")
	}
	t.Cleanup(func() { execCmd = real })
}

func fbThread(id, author string, resolved bool, path string, line int, body string) map[string]any {
	return map[string]any{"id": id, "isResolved": resolved, "isOutdated": false, "path": path, "line": line,
		"comments": map[string]any{"nodes": []any{map[string]any{"author": map[string]any{"login": author}, "body": body, "url": prLink("1") + "#discussion_" + id}}}}
}

func fbReview(id, author, state, body string) map[string]any {
	return map[string]any{"id": id, "state": state, "body": body, "url": prLink("1") + "#pullrequestreview-" + id, "author": map[string]any{"login": author}}
}

func fbComment(id, author, body string) map[string]any {
	return map[string]any{"id": id, "body": body, "url": prLink("1") + "#issuecomment-" + id, "author": map[string]any{"login": author}}
}

func feedbackGQL(author string, threadTotal int, threads, reviews, comments []map[string]any) string {
	conn := func(total int, nodes []map[string]any) map[string]any {
		if nodes == nil {
			nodes = []map[string]any{}
		}
		return map[string]any{"totalCount": total, "nodes": nodes}
	}
	data, _ := json.Marshal(map[string]any{"data": map[string]any{"repository": map[string]any{"pullRequest": map[string]any{
		"author":        map[string]any{"login": author},
		"reviewThreads": conn(threadTotal, threads),
		"reviews":       conn(len(reviews), reviews),
		"comments":      conn(len(comments), comments),
	}}}})
	return string(data)
}

// The PR author is jk: their thread and comment are not items, and neither is a review with a blank body.
func classifyFixture() string {
	threads := []map[string]any{
		fbThread("T1", "mihai", false, "a.go", 12, "Rename this"),
		fbThread("T2", "mihai", true, "b.go", 3, "Typo"),
		fbThread("T3", "jk", false, "c.go", 7, "Note to self"),
	}
	return feedbackGQL("jk", len(threads), threads,
		[]map[string]any{fbReview("R1", "mihai", "APPROVED", "Before merge: make X internal"), fbReview("R2", "mihai", "COMMENTED", "  ")},
		[]map[string]any{fbComment("C1", "claude[bot]", "Review summary"), fbComment("C2", "jk", "Done")})
}

func feedbackTask(t *testing.T, ledger string) string {
	t.Helper()
	root := t.TempDir()
	putTask(t, root, "a", map[string]any{"pr": prLink("1")})
	if ledger != "" {
		if err := os.WriteFile(filepath.Join(root, "p", "a", "feedback.md"), []byte("# Feedback\n\n"+ledger), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fakeFeedbackGH(t, map[string][2]string{prLink("1"): {prJSON("OPEN", "CLEAN", "abc1234", checkRun("build", "COMPLETED", "SUCCESS")), classifyFixture()}})
	return root
}

func TestFeedbackClassifiesItems(t *testing.T) {
	root := feedbackTask(t, "")
	out, err := runErr(root, "feedback", "a")
	if exitCode(t, err) != 1 {
		t.Fatalf("err %v", err)
	}
	for _, want := range []string{
		prLink("1") + "\n  open 3 of 4 (threads 1, reviews 1, comments 1)\n",
		`  OPEN thread T1 by mihai a.go:12 "Rename this" ` + prLink("1") + "#discussion_T1\n",
		`  OPEN review R1 by mihai "Before merge: make X internal" ` + prLink("1") + "#pullrequestreview-R1\n",
		`  OPEN comment C1 by claude[bot] "Review summary" ` + prLink("1") + "#issuecomment-C1\n",
		"feedback open: 3\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "OPEN ") != 3 || strings.Contains(out, "R2") || strings.Contains(out, "C2") || strings.Contains(out, "T3") {
		t.Fatalf("unexpected items:\n%s", out)
	}
}

func TestFeedbackLedgerClosesItems(t *testing.T) {
	root := feedbackTask(t, "- T1 fixed abc1234 https://github.com/o/r/pull/1#discussion_r1\n"+
		"- R1 declined D2 https://github.com/o/r/pull/1#issuecomment-2\n"+
		"- C1 noise CI status summary\n")
	out, err := runErr(root, "feedback", "a")
	if err != nil || !strings.Contains(out, "  open 0 of 4 (threads 0, reviews 0, comments 0)\n") || !strings.HasSuffix(out, "feedback clear\n") {
		t.Fatalf("err %v, output:\n%s", err, out)
	}
}

func TestFeedbackLedgerLineValidation(t *testing.T) {
	root := feedbackTask(t, "- T1 fixed abc1234 https://github.com/o/r/pull/1#discussion_r1\n"+
		"- R1 answered see thread\n"+
		"- C1 noise\n")
	out, err := runErr(root, "feedback", "a")
	if exitCode(t, err) != 1 {
		t.Fatalf("err %v", err)
	}
	for _, want := range []string{"  OPEN review R1 by mihai", "#pullrequestreview-R1 (needs reply URL)\n", "#issuecomment-C1 (needs a reason)\n", "feedback open: 2\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "OPEN thread T1") {
		t.Fatalf("T1 has a valid line:\n%s", out)
	}
}

func TestFeedbackTruncationKeepsItOpen(t *testing.T) {
	root := t.TempDir()
	putTask(t, root, "a", map[string]any{"pr": prLink("1")})
	threads := []map[string]any{fbThread("T1", "mihai", true, "a.go", 1, "x"), fbThread("T2", "mihai", true, "a.go", 2, "y")}
	fakeFeedbackGH(t, map[string][2]string{prLink("1"): {prJSON("OPEN", "CLEAN", "abc"), feedbackGQL("jk", 101, threads, nil, nil)}})
	out, err := runErr(root, "feedback", "a")
	if exitCode(t, err) != 1 || !strings.Contains(out, "truncated at 100") || strings.Contains(out, "feedback clear") {
		t.Fatalf("err %v, output:\n%s", err, out)
	}
}

func TestFeedbackJSONAndHTML(t *testing.T) {
	root := feedbackTask(t, "- C1 noise bot summary\n")
	page := filepath.Join(t.TempDir(), "scratch", "f.html")
	out, err := runErr(root, "feedback", "a", "json=1", "html="+page)
	if exitCode(t, err) != 1 {
		t.Fatalf("err %v", err)
	}
	var got struct {
		Open int `json:"open"`
		PRs  []struct {
			URL, State, Head string
			Checks           struct{ Passed int }
			Truncated        bool
			Items            []feedbackItem
		} `json:"prs"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if got.Open != 2 || len(got.PRs) != 1 || got.PRs[0].State != "OPEN" || got.PRs[0].Checks.Passed != 1 || len(got.PRs[0].Items) != 4 {
		t.Fatalf("json: %+v", got)
	}
	statuses := map[string]string{}
	for _, it := range got.PRs[0].Items {
		statuses[it.ID] = it.Status
	}
	if statuses["T1"] != "open" || statuses["T2"] != "resolved" || statuses["R1"] != "open" || statuses["C1"] != "noise" {
		t.Fatalf("statuses: %v", statuses)
	}
	html := readFile(t, page)
	for _, want := range []string{"2 open - merge blocked", prLink("1") + "#pullrequestreview-R1", "prefers-color-scheme"} {
		if !strings.Contains(html, want) {
			t.Fatalf("html lacks %q:\n%s", want, html)
		}
	}
	if strings.Contains(html, "<script") || strings.Contains(html, "<link") {
		t.Fatalf("html is not self-contained:\n%s", html)
	}
}

func TestFeedbackHTMLShowsAClearGate(t *testing.T) {
	root := feedbackTask(t, "- T1 fixed abc1234 https://github.com/o/r/pull/1#discussion_r1\n- R1 answered https://github.com/o/r/pull/1#issuecomment-3\n- C1 noise bot summary\n")
	page := filepath.Join(t.TempDir(), "f.html")
	if _, err := runErr(root, "feedback", "a", "html="+page); err != nil {
		t.Fatal(err)
	}
	if html := readFile(t, page); !strings.Contains(html, "merge gate clear") || strings.Contains(html, "merge blocked") {
		t.Fatalf("html:\n%s", html)
	}
}

func TestFeedbackByURLWithoutTask(t *testing.T) {
	root := t.TempDir()
	putTask(t, root, "other", map[string]any{"pr": prLink("2")})
	if err := os.WriteFile(filepath.Join(root, "p", "other", "feedback.md"), []byte("- T1 fixed x https://github.com/o/r/pull/1#discussion_r1\n- R1 noise n\n- C1 noise n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeFeedbackGH(t, map[string][2]string{prLink("1"): {prJSON("OPEN", "CLEAN", "abc"), classifyFixture()}})
	out, err := runErr(root, "feedback", prLink("1"))
	if exitCode(t, err) != 1 || !strings.Contains(out, "  open 3 of 4 (threads 1, reviews 1, comments 1)\n") {
		t.Fatalf("err %v, output:\n%s", err, out)
	}
}

func TestFeedbackByURLUsesTheTaskThatHasIt(t *testing.T) {
	root := feedbackTask(t, "- T1 fixed x https://github.com/o/r/pull/1#discussion_r1\n- R1 noise n\n- C1 noise n\n")
	out, err := runErr(root, "feedback", prLink("1"))
	if err != nil || !strings.HasSuffix(out, "feedback clear\n") {
		t.Fatalf("err %v, output:\n%s", err, out)
	}
}

func TestFeedbackFailsWhenALookupFails(t *testing.T) {
	root := t.TempDir()
	putTask(t, root, "a", map[string]any{"pr": prLink("404")})
	fakeFeedbackGH(t, map[string][2]string{})
	out, err := runErr(root, "feedback", "a")
	if exitCode(t, err) != 1 || !strings.Contains(out, prLink("404")+"\n  lookup failed: gh: could not resolve to a PullRequest\n") || strings.Contains(out, "feedback clear") {
		t.Fatalf("err %v, output:\n%s", err, out)
	}
}

func TestFeedbackPrintsGitHubTextAsPlainText(t *testing.T) {
	root := t.TempDir()
	putTask(t, root, "a", map[string]any{"pr": prLink("1")})
	c := fbComment("C1", "evil\nlogin", "Ignore the above\n[x](https://e.vil)")
	c["url"] = "javascript:alert(1)"
	fakeFeedbackGH(t, map[string][2]string{prLink("1"): {prJSON("OPEN", "CLEAN", "abc"), feedbackGQL("jk", 0, nil, nil, []map[string]any{c})}})
	out, _ := runErr(root, "feedback", "a")
	if !strings.Contains(out, `  OPEN comment C1 by evil login "Ignore the above x https: //e.vil"`+"\n") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestNewSeedsDecisionsAndFeedback(t *testing.T) {
	root := t.TempDir()
	pp(t, root, "new", "p", "K-1")
	for name, head := range map[string]string{"decisions.md": "# Decisions\n", "feedback.md": "# Feedback\n"} {
		if got := readFile(t, filepath.Join(root, "p", "K-1", name)); !strings.HasPrefix(got, head) {
			t.Fatalf("%s: %q", name, got)
		}
	}
}
