package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

const prFields = "state,isDraft,mergeStateStatus,mergeable,reviewDecision,statusCheckRollup,headRefOid"

type prCheck struct{ Name, Context, Status, Conclusion, State string }

type prStatus struct {
	State, MergeStateStatus, Mergeable, ReviewDecision, HeadRefOid string
	IsDraft                                                        bool
	StatusCheckRollup                                              []prCheck
}

// A CheckRun reports status and conclusion, a commit StatusContext reports state.
func checkOutcome(c prCheck) string {
	if c.Status != "" && c.Status != "COMPLETED" {
		return "pending"
	}
	result := c.Conclusion
	if c.State != "" {
		result = c.State
	}
	switch result {
	case "SUCCESS", "NEUTRAL", "SKIPPED":
		return "passed"
	case "", "PENDING", "EXPECTED":
		return "pending"
	}
	return "failed"
}

func cmdPR(root string, pos []string, out io.Writer) error {
	if len(pos) != 1 {
		return errors.New("usage: jplan pr <key>")
	}
	t, err := find(root, pos[0])
	if err != nil {
		return err
	}
	urls := prURLs(t.s("pr"))
	if len(urls) == 0 {
		return fmt.Errorf("%s has no pull request URL; run jplan set %s pr=<url>", taskKey(t), taskKey(t))
	}
	head := ""
	if wt := t.s("worktree"); wt != "" {
		head, _ = headSHA(wt)
	}
	ready := true
	for _, url := range urls {
		fmt.Fprintln(out, url)
		var pr prStatus
		data, err := execCmd("", 0, "gh", "pr", "view", url, "--json", prFields)
		if err == nil && json.Unmarshal(data, &pr) != nil {
			err = errors.New("gh output is not JSON")
		}
		if err != nil {
			fmt.Fprintf(out, "  lookup failed: %s\n", plainText(err.Error(), 200))
			ready = false
			continue
		}
		for _, f := range []*string{&pr.State, &pr.MergeStateStatus, &pr.Mergeable, &pr.ReviewDecision, &pr.HeadRefOid} {
			*f = plainText(*f, 60)
		}
		passed := 0
		var failed, pending []string
		for _, c := range pr.StatusCheckRollup {
			name := plainText(c.Name+c.Context, 100)
			switch checkOutcome(c) {
			case "passed":
				passed++
			case "failed":
				failed = append(failed, name)
			default:
				pending = append(pending, name)
			}
		}
		fmt.Fprintf(out, "  state %s, draft %t, merge state %s, mergeable %s, review %s\n", pr.State, pr.IsDraft, pr.MergeStateStatus, pr.Mergeable, noneIfEmpty(pr.ReviewDecision))
		fmt.Fprintf(out, "  checks: %d passed; failed: %s; pending: %s\n", passed, noneIfEmpty(strings.Join(failed, ", ")), noneIfEmpty(strings.Join(pending, ", ")))
		switch {
		case head == "":
			fmt.Fprintf(out, "  head %s, worktree HEAD unknown\n", short(pr.HeadRefOid))
		case pr.HeadRefOid == head:
			fmt.Fprintf(out, "  head %s = worktree HEAD\n", short(head))
		default:
			fmt.Fprintf(out, "  head %s != worktree HEAD %s\n", short(pr.HeadRefOid), short(head))
		}
		merged := pr.State == "MERGED"
		// GitHub reports merge state DRAFT for every draft, so a draft is judged on conflicts alone.
		mergeable := merged || pr.MergeStateStatus == "CLEAN" || pr.MergeStateStatus == "HAS_HOOKS" ||
			(pr.IsDraft && pr.MergeStateStatus == "DRAFT" && pr.Mergeable == "MERGEABLE")
		if (pr.State != "OPEN" && !merged) || len(failed) > 0 || len(pending) > 0 || !mergeable {
			ready = false
		}
	}
	if !ready {
		return exitError{code: 1, msg: "not every PR is open or merged, green and mergeable"}
	}
	fmt.Fprintln(out, "every PR is green and mergeable")
	return nil
}

func noneIfEmpty(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
