package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tierProfile(t *testing.T, root string) {
	t.Helper()
	writeProfile(t, root, map[string]any{
		"sensitivePaths": []string{"auth", "secret"},
		"reviewers":      map[string]any{"_note": "x", "code": "my-code", "security": "my-sec", "architecture": "arch"},
	})
}

func writePlan(t *testing.T, root, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "p", "a", "plan.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func lines(n int) string { return strings.Repeat("x\n", n) }

func tierOf(t *testing.T, root string) (out string, got task) {
	t.Helper()
	out = pp(t, root, "tier", "a")
	got, err := find(root, "a")
	if err != nil {
		t.Fatal(err)
	}
	return out, got
}

func wantTier(t *testing.T, got task, tier, effort, roles string) {
	t.Helper()
	if got.s("tier") != tier || got.s("reviewEffort") != effort || strings.Join(stringList(got.m["reviewers"]), ",") != roles {
		t.Fatalf("want %s %s %s, got %s %s %v (%v)", tier, effort, roles, got.s("tier"), got.s("reviewEffort"), got.m["reviewers"], got.m["tierReasons"])
	}
}

func TestTierIsLightForASmallChangeWithoutAPlanClassAndTestsDoNotCount(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	commitFile(t, wt, "main.go", lines(10))
	head := commitFile(t, wt, "src/__tests__/big.ts", lines(400))
	out, got := tierOf(t, root)
	wantTier(t, got, "light", "medium", "code,sceptic,lens")
	want := "tier: light\nreasons: 10 non-test lines changed, 410 in total; no plan class\neffort: medium\n" +
		"code=code-review -> evidence/review-" + head[:7] + "/code.md\nsceptic=sceptic brief -> evidence/review-" + head[:7] + "/sceptic.md\nlens=j-peer-review lens -> evidence/review-" + head[:7] + "/lens.md\n"
	if out != want {
		t.Fatalf("output:\n%s", out)
	}
	if got.s("tierHead") != head || len(stringList(got.m["tierReasons"])) != 2 {
		t.Fatalf("stored: %+v", got.m)
	}
}

func TestTestPathsAreTestFoldersAndTestFileNamesOnly(t *testing.T) {
	for path, want := range map[string]bool{
		"src/__tests__/big.ts": true, "tests/a.py": true, "Core.Tests/Foo.cs": true, "pkg/x_test.go": true,
		"web/cart.spec.ts": true, "web/cart.test.tsx": true, "Core/FooTests.cs": true, "Core/FooTest.cs": true,
		"src/latest.cs": false, "src/contest/rules.go": false, "src/inspector.ts": false, "docs/attestation.md": false,
	} {
		if got := isTestPath(path); got != want {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
}

func TestTierIsStandardForAHundredLinesOrANormalPlan(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	commitFile(t, wt, "main.go", lines(100))
	out, got := tierOf(t, root)
	wantTier(t, got, "standard", "high", "code,sceptic,lean,lens")
	if !strings.Contains(out, "lean=ponytail:ponytail-review -> ") || strings.Contains(out, "testCoverage=") {
		t.Fatalf("output:\n%s", out)
	}
	if strings.Contains(out, noAgent) {
		t.Fatalf("a role without an agent is listed:\n%s", out)
	}
	root, wt = repoFixture(t, nil)
	writePlan(t, root, "# Plan\n\nClass: normal\n")
	commitFile(t, wt, "main.go", lines(3))
	_, got = tierOf(t, root)
	wantTier(t, got, "standard", "high", "code,sceptic,lean,lens")
}

func TestTierIsFullWithMaxEffortForAHardPlan(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	writePlan(t, root, "# Plan\n\nClass: hard (touches the hooks)\n")
	commitFile(t, wt, "main.go", lines(3))
	_, got := tierOf(t, root)
	wantTier(t, got, "full", "max", "code,sceptic,lean,lens,security,project-architecture,project-code,project-security")
}

func TestTierIsFullWithMaxEffortForASensitivePathInCode(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	commitFile(t, wt, "src/Auth/Login.cs", lines(2))
	out, got := tierOf(t, root)
	wantTier(t, got, "full", "max", "code,sceptic,lean,lens,security,project-architecture,project-code,project-security")
	if !strings.Contains(out, "sensitive path in code: src/Auth/Login.cs") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestTierIsFullWithHighEffortForMoreThanSixHundredLines(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	commitFile(t, wt, "main.go", lines(601))
	_, got := tierOf(t, root)
	wantTier(t, got, "full", "high", "code,sceptic,lean,lens,security,project-architecture,project-code,project-security")
}

func TestTierUsesProfileReviewersOnlyAtFull(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	commitFile(t, wt, "main.go", lines(100))
	out, _ := tierOf(t, root)
	if !strings.Contains(out, "code=code-review -> ") || strings.Contains(out, "project-") || strings.Contains(out, "my-code") {
		t.Fatalf("standard output:\n%s", out)
	}
	writePlan(t, root, "# Plan\n\nClass: hard\n")
	out, _ = tierOf(t, root)
	for _, want := range []string{"code=code-review -> ", "project-code=my-code -> ", "/project-code.md\n", "project-architecture=arch -> "} {
		if !strings.Contains(out, want) {
			t.Fatalf("full output lacks %q:\n%s", want, out)
		}
	}
}

func TestTierSkipsAProfileReviewerThatIsAGenericOne(t *testing.T) {
	root, wt := repoFixture(t, nil)
	writeProfile(t, root, map[string]any{"reviewers": map[string]any{"security": "security-review", "empty": ""}})
	writePlan(t, root, "# Plan\n\nClass: hard\n")
	commitFile(t, wt, "main.go", lines(3))
	_, got := tierOf(t, root)
	wantTier(t, got, "full", "max", "code,sceptic,lean,lens,security")
}

func TestTierAddsSecurityForASmallSensitiveConfigChange(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	commitFile(t, wt, "infra/secrets.bicep", lines(5))
	out, got := tierOf(t, root)
	wantTier(t, got, "standard", "high", "code,sceptic,lean,lens,security")
	if !strings.Contains(out, "security=security-review -> ") || !strings.Contains(out, "(D2)") {
		t.Fatalf("output:\n%s", out)
	}
	root, wt = repoFixture(t, nil)
	tierProfile(t, root)
	commitFile(t, wt, "infra/secrets.bicep", lines(6))
	_, got = tierOf(t, root)
	wantTier(t, got, "standard", "high", "code,sceptic,lean,lens")
}

func TestReviewFloorInThePlanRaisesTheTier(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	writePlan(t, root, "# Plan\n\nClass: simple\n\n## Decisions\n\n- **Review floor:** full\n")
	commitFile(t, wt, "main.go", lines(3))
	out, got := tierOf(t, root)
	wantTier(t, got, "full", "high", "code,sceptic,lean,lens,security,project-architecture,project-code,project-security")
	if !strings.Contains(out, "plan sets Review floor: full") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestSetRefusesATierBelowTheComputedOneUnlessForcedAndRaisesFreely(t *testing.T) {
	root, wt := repoFixture(t, nil)
	tierProfile(t, root)
	commitFile(t, wt, "main.go", lines(100))
	pp(t, root, "tier", "a")
	if _, err := runErr(root, "set", "a", "tier=light"); err == nil || !strings.Contains(err.Error(), "below the computed tier standard") || !strings.Contains(err.Error(), `force="reason"`) {
		t.Fatalf("err: %v", err)
	}
	if _, err := runErr(root, "set", "a", "tier=huge"); err == nil {
		t.Fatal("an unknown tier is refused")
	}
	pp(t, root, "set", "a", "tier=full")
	got, _ := find(root, "a")
	wantTier(t, got, "full", "high", "code,sceptic,lean,lens,security,project-architecture,project-code,project-security")
	pp(t, root, "set", "a", "tier=light", "force=one-line rename")
	got, _ = find(root, "a")
	wantTier(t, got, "light", "medium", "code,sceptic,lens")
	if got.s("force") != "" || strings.Join(overrides(t, root), "|") != "one-line rename" {
		t.Fatalf("force is an override event, not a field: %+v", got.m)
	}
}
