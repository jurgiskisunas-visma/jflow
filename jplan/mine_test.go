package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func use(id, tool, command string) string {
	return fmt.Sprintf(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":%q,"name":%q,"input":{"command":%q}}]}}`, id, tool, command)
}

func result(id string, failed bool, text string) string {
	return fmt.Sprintf(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":%q,"is_error":%t,"content":[{"type":"text","text":%q}]}]}}`, id, failed, text)
}

func putTranscript(t *testing.T, name string, lines ...string) string {
	t.Helper()
	path := filepath.Join(claudeDir(), "projects", "proj", name+".jsonl")
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func mineFixture(t *testing.T) string {
	t.Helper()
	isolate(t)
	now = func() time.Time { return base }
	return t.TempDir()
}

func TestMineGroupsAFailureThatWorkedWithinThreeCallsOfTheSameTool(t *testing.T) {
	root := mineFixture(t)
	putTranscript(t, "a",
		use("1", "Bash", "git show origin/master:x.yml"), result("1", true, "fatal: bad path"),
		use("2", "Read", `C:/x`), result("2", false, "ok"),
		use("3", "Bash", "MSYS_NO_PATHCONV=1 git show origin/master:x.yml"), result("3", false, "content"),
		use("4", "Bash", "git log --bad"), result("4", true, "unknown option"),
		use("5", "Bash", "git log -1"), result("5", false, "abc"),
		use("6", "Grep", `{"pattern":"x"}`), result("6", true, "regex parse error"),
		use("7", "Grep", `{"pattern":"y"}`), result("7", false, "match"))
	putTranscript(t, "b",
		use("1", "PowerShell", "Get-Content x"), result("1", true, "not found"),
		use("2", "PowerShell", "Get-Content y"), result("2", false, "text"))
	out := pp(t, root, "mine")
	for _, want := range []string{
		"2 transcripts from the last 7 days",
		"\n2  Bash git\n  fail:  git show origin/master:x.yml\n  error: fatal: bad path\n  then:  MSYS_NO_PATHCONV=1 git show origin/master:x.yml\n",
		"\n1  Grep\n",
		"\n1  PowerShell Get-Content\n  fail:  Get-Content x\n  error: not found\n  then:  Get-Content y\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("mine lacks %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "Bash git") > strings.Index(out, "Grep") {
		t.Fatalf("groups are sorted by count:\n%s", out)
	}
}

func TestMineIgnoresARecoveryAfterThreeCallsAndOldTranscripts(t *testing.T) {
	root := mineFixture(t)
	putTranscript(t, "late",
		use("1", "Bash", "make x"), result("1", true, "e"),
		use("2", "Bash", "make y"), result("2", true, "e"),
		use("3", "Bash", "make z"), result("3", true, "e"),
		use("4", "Bash", "make w"), result("4", true, "e"),
		use("5", "Bash", "ls"), result("5", false, "ok"))
	old := putTranscript(t, "old", use("1", "Bash", "npm x"), result("1", true, "e"), use("2", "Bash", "npm y"), result("2", false, "ok"))
	at := base.Add(-8 * 24 * time.Hour)
	os.Chtimes(old, at, at)
	out := pp(t, root, "mine")
	if !strings.Contains(out, "1 transcripts") || strings.Contains(out, "npm") {
		t.Fatalf("the old transcript is outside the window:\n%s", out)
	}
	if !strings.Contains(out, "\n3  Bash make\n  fail:  make y\n") {
		t.Fatalf("only the failures with a success within 3 calls count:\n%s", out)
	}
	if out := pp(t, root, "mine", "days=9"); !strings.Contains(out, "Bash npm") {
		t.Fatalf("days widens the window:\n%s", out)
	}
}

func TestMineCutsEachExampleTo160Characters(t *testing.T) {
	root := mineFixture(t)
	long := strings.Repeat("x", 300)
	putTranscript(t, "a", use("1", "Bash", "echo "+long), result("1", true, long), use("2", "Bash", "echo ok"), result("2", false, "ok"))
	for _, line := range strings.Split(pp(t, root, "mine"), "\n") {
		if strings.HasPrefix(line, "  ") && len([]rune(strings.TrimSpace(line[strings.Index(line, ":")+1:]))) > 160 {
			t.Fatalf("line over 160: %q", line)
		}
	}
}

func TestImproveSectionCarriesTheTopFiveMinedGroupsAsData(t *testing.T) {
	f := newFixture(t, map[string]any{"orphanSince": base.Format(time.RFC3339)})
	withGuard(t, f.root)
	putPatterns(t, f.root)
	var lines []string
	for i, tool := range []string{"A", "B", "C", "D", "E", "F"} {
		for n := 0; n <= i; n++ {
			id := fmt.Sprintf("%s%d", tool, n)
			lines = append(lines, use(id+"f", tool, "run "+tool), result(id+"f", true, "e"), use(id+"s", tool, "fixed "+tool), result(id+"s", false, "ok"))
		}
	}
	putTranscript(t, "a", lines...)
	f.sync()
	out := f.brief()
	if !strings.Contains(out, "Tool calls that failed and then worked, last 7 days") || !strings.Contains(out, "- 6 F <<<run F>>> then <<<fixed F>>>\n") {
		t.Fatalf("brief:\n%s", out)
	}
	if strings.Contains(out, "- 1 A ") || !strings.Contains(out, "- 2 B ") {
		t.Fatalf("only the top five groups:\n%s", out)
	}
}
