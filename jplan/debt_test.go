package main

import (
	"testing"
)

func TestDebtListsShortcutMarkersTheBranchAddsAndTagsThoseWithoutATrigger(t *testing.T) {
	root, wt := repoFixture(t, nil)
	pushBase(t, wt, map[string]string{"main.go": "package main\n// shortcut: old one, kept\n"})
	commitFiles(t, wt, map[string]string{
		"main.go":    "package main\n\n// shortcut: no retry, add one when the API flakes\nfunc f() {} /* shortcut: fixed size */\n// Shortcut: capitalised, not a marker\n",
		"run.py":     "x = 1  # ponytail: global state\n",
		"db.sql":     "-- PROTOTYPE: hardcoded tenant, replace before rollout\n",
		"index.html": "<p>\n<!-- shortcut: inline css, move it when themed -->\n",
	})
	want := "db.sql:1 -- PROTOTYPE: hardcoded tenant, replace before rollout\n" +
		"index.html:2 <!-- shortcut: inline css, move it when themed -->\n" +
		"main.go:3 // shortcut: no retry, add one when the API flakes\n" +
		"main.go:4 func f() {} /* shortcut: fixed size */  no-trigger\n" +
		"run.py:1 x = 1  # ponytail: global state  no-trigger\n" +
		"5 markers, 2 with no trigger\n"
	if out := pp(t, root, "debt", "a"); out != want {
		t.Fatalf("output:\n%s", out)
	}
}

func TestDebtWithNoMarkersSaysSo(t *testing.T) {
	root, wt := repoFixture(t, nil)
	commitFile(t, wt, "main.go", "package main\n")
	if out := pp(t, root, "debt", "a"); out != "0 markers, 0 with no trigger\n" {
		t.Fatalf("output:\n%s", out)
	}
}
