package main

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

var debtMarker = regexp.MustCompile(`(#|//|/\*|--|<!--)\s*(shortcut|ponytail|PROTOTYPE):`)

func cmdDebt(root string, pos []string, out io.Writer) error {
	if len(pos) != 1 {
		return errors.New("usage: jplan debt <key>")
	}
	_, wt, err := taskWorktree(root, pos[0])
	if err != nil {
		return err
	}
	lines, err := branchDiff(wt)
	if err != nil {
		return err
	}
	markers, noTrigger := 0, 0
	for _, l := range lines {
		loc := debtMarker.FindStringIndex(l.text)
		if !l.added || loc == nil {
			continue
		}
		markers++
		tag := ""
		if !strings.Contains(l.text[loc[1]:], ",") {
			noTrigger++
			tag = "  no-trigger"
		}
		fmt.Fprintf(out, "%s:%d %s%s\n", l.file, l.line, strings.TrimSpace(l.text), tag)
	}
	fmt.Fprintf(out, "%d markers, %d with no trigger\n", markers, noTrigger)
	return nil
}
