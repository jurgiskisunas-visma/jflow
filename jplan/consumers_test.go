package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pushBase commits files to main, pushes them to origin and restarts branch feat on top.
func pushBase(t *testing.T, wt string, files map[string]string) {
	t.Helper()
	gitT(t, wt, "checkout", "-q", "main")
	commitFiles(t, wt, files)
	gitT(t, wt, "push", "-q", "origin", "main")
	gitT(t, wt, "checkout", "-q", "-B", "feat", "main")
}

func TestConsumersListsFilesThatUseANameTheBranchChangedOrRemoved(t *testing.T) {
	root, wt := repoFixture(t, nil)
	repos := filepath.Dir(wt)
	pushBase(t, wt, map[string]string{
		"src/Widget.cs": "namespace A;\npublic sealed class Widget {}\ninternal enum Color { Red }\n",
		"src/Use.cs":    "var w = new Widget(); var c = Color.Red;\n",
		"web/api.ts":    "export const fetchAll = 1;\nexport default function helper() {}\n",
		"proto/x.proto": "message Order {}\n",
		"package.json":  "{\n  \"name\": \"@acme/web\"\n}\n",
		"go/a.go":       "package a\n\nfunc Exported() {}\n\nfunc hidden() {}\n",
	})
	originClone(t, filepath.Join(repos, "other"), map[string]string{
		"client/Uses.cs":      "new Widget();\n",
		"client/Factory.cs":   "new WidgetFactory();\n",
		"client/order.proto":  "Order o = 1;\n",
		"client/package.json": "{\"dependencies\": {\"@acme/web\": \"1.0.0\"}}\n",
		"client/go.go":        "a.Exported()\n",
		"client/brand.ts":     "brandNew\n",
	})
	writeProfile(t, root, map[string]any{"root": repos, "repos": []string{"app", "other", "missing"}})
	head := commitFiles(t, wt, map[string]string{
		"src/Widget.cs": "namespace A;\npublic sealed class Gadget {}\ninternal enum Color { Red }\n",
		"web/api.ts":    "export default function helper() {}\nexport const brandNew = 2;\n",
		"proto/x.proto": "message Order2 {}\n",
		"package.json":  "{\n  \"name\": \"@acme/web2\"\n}\n",
		"go/a.go":       "package a\n\nfunc Exported(x int) {}\n\nfunc hidden() {}\n",
	})
	out := pp(t, root, "consumers", "a")
	doc := evidence(t, root, "consumers.md")
	for _, want := range []string{
		"# Consumers of p/a at " + head[:7] + "\n",
		"- app: origin/HEAD ", "- other: origin/HEAD ", "- missing: folder missing, skipped\n",
		"## Exported\n\n- other: client/go.go\n",
		"## @acme/web\n\n- other: client/package.json\n",
		"## @acme/web2\n\n(none)\n",
		"## Order\n\n- other: client/order.proto\n",
		"## Order2\n\n(none)\n",
		"## Widget\n\n- app: src/Use.cs\n- other: client/Uses.cs\n",
		"## Gadget\n\n(none)\n",
		"## fetchAll\n\n(none)\n",
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("consumers.md lacks %q:\n%s", want, doc)
		}
	}
	for _, unwanted := range []string{"## brandNew", "## Color", "## hidden", "## helper", "Factory.cs"} {
		if strings.Contains(doc, unwanted) {
			t.Fatalf("consumers.md has %q:\n%s", unwanted, doc)
		}
	}
	if !strings.Contains(out, "Widget: 2 files\n") || !strings.Contains(out, "8 names, 4 with consumers in 2 repos; wrote ") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestConsumersListsAtMostTwentyFilesPerName(t *testing.T) {
	root, wt := repoFixture(t, nil)
	pushBase(t, wt, map[string]string{"src/Widget.cs": "public class Widget {}\n"})
	files := map[string]string{}
	for i := 0; i < 25; i++ {
		files[fmt.Sprintf("use%02d.cs", i)] = "Widget\n"
	}
	originClone(t, filepath.Join(filepath.Dir(wt), "other"), files)
	writeProfile(t, root, map[string]any{"root": filepath.Dir(wt), "repos": []string{"other"}})
	commitFile(t, wt, "src/Widget.cs", "public class Gadget {}\n")
	pp(t, root, "consumers", "a")
	doc := evidence(t, root, "consumers.md")
	if strings.Count(doc, "- other: use") != 20 || !strings.Contains(doc, "- (more than 20 files, not listed)\n") {
		t.Fatalf("consumers.md:\n%s", doc)
	}
}

func TestConsumersSearchesNamesWithoutAWorktree(t *testing.T) {
	root, wt := repoFixture(t, nil)
	pp(t, root, "set", "a", "worktree=")
	repos := filepath.Dir(wt)
	originClone(t, filepath.Join(repos, "web"), map[string]string{"package.json": "{\"dependencies\": {\"@acme/web\": \"1.0.0\"}}\n", "src/w.ts": "new Widget()\n"})
	originClone(t, filepath.Join(repos, "api"), map[string]string{"Widget.cs": "public class Widget {}\n", "Factory.cs": "new WidgetFactory();\n"})
	writeProfile(t, root, map[string]any{"root": repos, "repos": []string{"web", "api"}})
	out := pp(t, root, "consumers", "a", "Widget", "@acme/web")
	doc := evidence(t, root, "consumers-plan.md")
	for _, want := range []string{
		"# Consumers of p/a, names given by the planner\n",
		"## Widget\n\n- web: src/w.ts\n- api: Widget.cs\n",
		"## @acme/web\n\n- web: package.json\n",
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("consumers-plan.md lacks %q:\n%s", want, doc)
		}
	}
	if strings.Contains(doc, "Factory.cs") || !strings.Contains(out, "2 names, 2 with consumers in 2 repos; wrote ") {
		t.Fatalf("output:\n%s\n%s", out, doc)
	}
	if _, err := os.Stat(filepath.Join(root, "p", "a", "evidence", "consumers.md")); err == nil {
		t.Fatal("name mode wrote consumers.md")
	}
}

func TestConsumersRefusesAMalformedName(t *testing.T) {
	root, wt := repoFixture(t, nil)
	writeProfile(t, root, map[string]any{"root": filepath.Dir(wt), "repos": []string{"app"}})
	for _, name := range []string{"a b", "-e"} {
		if _, err := runErr(root, "consumers", "a", "Widget", name); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%q", name)) {
			t.Fatalf("%s: err %v", name, err)
		}
	}
}

func TestConsumersRefusesMoreThanFiftyNames(t *testing.T) {
	root, wt := repoFixture(t, nil)
	writeProfile(t, root, map[string]any{"root": filepath.Dir(wt), "repos": []string{"app"}})
	args := []string{"consumers", "a"}
	for i := 0; i <= maxNames; i++ {
		args = append(args, fmt.Sprintf("Name%d", i))
	}
	if _, err := runErr(root, args...); err == nil || !strings.Contains(err.Error(), "51 names; give at most 50") {
		t.Fatalf("err: %v", err)
	}
}

func TestConsumersNeedsTheProfileRootAndRepos(t *testing.T) {
	root, wt := repoFixture(t, nil)
	commitFile(t, wt, "main.go", lines(1))
	if _, err := runErr(root, "consumers", "a"); err == nil || !strings.Contains(err.Error(), `needs "root" and "repos"`) {
		t.Fatalf("err: %v", err)
	}
}
