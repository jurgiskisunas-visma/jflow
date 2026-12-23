package main

import (
	"os/exec"
	"testing"
)

func TestJflowReviewWorkflowScenarios(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH")
	}
	out, err := exec.Command(node, "testdata/review-harness.mjs", "../claude/workflows/jflow-review.js").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
