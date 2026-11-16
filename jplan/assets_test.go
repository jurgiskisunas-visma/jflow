package main

import (
	"regexp"
	"strings"
	"testing"
)

func assetText(t *testing.T, name string) string {
	t.Helper()
	data, err := readAsset(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func flatten(s string) string { return strings.Join(strings.Fields(s), " ") }

func TestPromptsCallJmayorAndNeverJplan(t *testing.T) {
	calls := regexp.MustCompile(`jmayor mayor|jmayor health`)
	for _, name := range []string{"daily.md", "self-review.md"} {
		text := assetText(t, name)
		if !calls.MatchString(text) || strings.Contains(text, "jplan") {
			t.Errorf("%s must call jmayor and never name jplan", name)
		}
	}
}

func TestPromptsNameTheOnlyToolsAndTheDenialRules(t *testing.T) {
	tools := regexp.MustCompile("Read` (of files )?under `~/\\.claude/mayor/` and one `jmayor` command per shell call")
	for _, name := range []string{"daily.md", "self-review.md"} {
		flat := flatten(assetText(t, name))
		if !tools.MatchString(flat) {
			t.Errorf("%s must name the only tools", name)
		}
		if !strings.Contains(flat, "denied `jmayor` command: stop") || !strings.Contains(flat, "Any other denied call: do not retry it, continue with the procedure") {
			t.Errorf("%s must tell a denied jmayor command from any other denial", name)
		}
	}
	if !strings.Contains(flatten(assetText(t, "daily.md")), "invoke a skill, search for tools, write a todo list, start an agent or create a task does not apply to this run") {
		t.Error("daily.md must say other instructions do not apply")
	}
}

func TestSelfReviewDoesNotListTheOrphanRatioAsAMetric(t *testing.T) {
	if strings.Contains(assetText(t, "self-review.md"), "orphan-ratio") {
		t.Fatal("self-review.md lists the informational orphan ratio")
	}
}

func TestDailyKnowsTheFiledHealthLine(t *testing.T) {
	if !strings.Contains(assetText(t, "daily.md"), "HEALTH ok (filed)") {
		t.Fatal("daily.md does not know the filed health line")
	}
}

func TestGuardTemplateRegistersJmayorHook(t *testing.T) {
	if !strings.Contains(assetText(t, "project-settings.json"), `"jmayor hook"`) {
		t.Fatal("the guard template must register jmayor hook")
	}
}
