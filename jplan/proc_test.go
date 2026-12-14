package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestProcessTreeHelper is the child the process tests start; without its environment variable it does nothing.
func TestProcessTreeHelper(t *testing.T) {
	switch os.Getenv("JPLAN_TREE_HELPER") {
	case "parent", "leaver":
		grandchild := exec.Command(os.Args[0], "-test.run=^TestProcessTreeHelper$")
		grandchild.Env = append(os.Environ(), "JPLAN_TREE_HELPER=grandchild")
		grandchild.Stdout = os.Stdout
		if err := grandchild.Start(); err != nil {
			t.Fatal(err)
		}
		if os.Getenv("JPLAN_TREE_HELPER") == "leaver" {
			fmt.Print("complete")
			return
		}
		time.Sleep(30 * time.Second)
	case "grandchild":
		os.WriteFile(os.Getenv("JPLAN_TREE_BEAT")+".pid", []byte(strconv.Itoa(os.Getpid())), 0o644)
		for i := 0; i < 100; i++ {
			os.WriteFile(os.Getenv("JPLAN_TREE_BEAT"), []byte(strconv.Itoa(i)), 0o644)
			time.Sleep(100 * time.Millisecond)
		}
	}
}

func TestRunCommandKillsTheWholeProcessTreeOnTimeout(t *testing.T) {
	beat := filepath.Join(t.TempDir(), "beat")
	t.Setenv("JPLAN_TREE_HELPER", "parent")
	t.Setenv("JPLAN_TREE_BEAT", beat)
	timeout := 2 * time.Second
	start := time.Now()
	_, err := runCommand("", timeout, os.Args[0], "-test.run=^TestProcessTreeHelper$")
	if elapsed := time.Since(start); elapsed > timeout+5*time.Second {
		t.Fatalf("returned after %s, want within the timeout plus 5 seconds", elapsed)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err: %v", err)
	}
	before := readFile(t, beat)
	time.Sleep(600 * time.Millisecond)
	if after := readFile(t, beat); after != before {
		t.Fatalf("the grandchild still runs: beat %s then %s", before, after)
	}
}

// The left-behind grandchild would keep the test binary open and break its clean-up.
func killLeftBehind(t *testing.T, beat string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(beat + ".pid"); err == nil {
			if pid, err := strconv.Atoi(string(data)); err == nil {
				if p, err := os.FindProcess(pid); err == nil {
					p.Kill()
				}
				time.Sleep(300 * time.Millisecond)
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestRunCommandReturnsOnceTheCommandSucceededEvenIfADescendantKeepsThePipe(t *testing.T) {
	beat := filepath.Join(t.TempDir(), "beat")
	t.Setenv("JPLAN_TREE_HELPER", "leaver")
	t.Setenv("JPLAN_TREE_BEAT", beat)
	t.Cleanup(func() { killLeftBehind(t, beat) })
	start := time.Now()
	out, err := runCommand("", 20*time.Second, os.Args[0], "-test.run=^TestProcessTreeHelper$")
	if elapsed := time.Since(start); elapsed > 8*time.Second {
		t.Fatalf("returned after %s, the wait for the pipe must be bounded", elapsed)
	}
	if err != nil || !strings.HasPrefix(string(out), "complete") {
		t.Fatalf("out=%q err=%v", out, err)
	}
}
