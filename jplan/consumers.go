package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	maxNames     = 50
	maxConsumers = 20
)

var (
	hunkHeader   = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)
	consumerName = regexp.MustCompile(`^[@A-Za-z_$][\w$@./-]*$`)
	packageName  = regexp.MustCompile(`^\s*"name"\s*:\s*"([^"]+)"`)
	declarations = []struct {
		exts []string
		re   *regexp.Regexp
	}{
		{[]string{".cs"}, regexp.MustCompile(`\b(?:public|internal|protected)\s+(?:(?:static|sealed|abstract|partial|readonly|unsafe|new|virtual|override|ref)\s+)*(?:record\s+(?:class|struct)|class|interface|record|enum|struct)\s+([A-Za-z_]\w*)`)},
		{[]string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"}, regexp.MustCompile(`\bexport\s+(?:default\s+)?(?:class|interface|type|enum|const|function)\s+([A-Za-z_$][\w$]*)`)},
		{[]string{".go"}, regexp.MustCompile(`^(?:func\s+(?:\([^)]*\)\s*)?|type\s+)([A-Z]\w*)`)},
		{[]string{".proto"}, regexp.MustCompile(`^\s*(?:message|service)\s+([A-Za-z_]\w*)`)},
	}
)

type diffLine struct {
	file    string
	line    int
	added   bool
	changed bool
	text    string
}

// parseDiff reads git diff -U0 output; changed marks lines of a hunk that both removes and adds.
func parseDiff(diff string) []diffLine {
	var lines, hunk []diffLine
	var file string
	header := false
	oldN, newN := 0, 0
	flush := func() {
		removes, adds := false, false
		for _, l := range hunk {
			removes, adds = removes || !l.added, adds || l.added
		}
		for i := range hunk {
			hunk[i].changed = removes && adds
		}
		lines, hunk = append(lines, hunk...), nil
	}
	for _, l := range strings.Split(strings.ReplaceAll(diff, "\r\n", "\n"), "\n") {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			flush()
			header = true
		case header && strings.HasPrefix(l, "--- a/"):
			file = strings.TrimPrefix(l, "--- a/")
		case header && strings.HasPrefix(l, "+++ b/"):
			file = strings.TrimPrefix(l, "+++ b/")
		case strings.HasPrefix(l, "@@"):
			flush()
			header = false
			if m := hunkHeader.FindStringSubmatch(l); m != nil {
				oldN, _ = strconv.Atoi(m[1])
				newN, _ = strconv.Atoi(m[2])
			}
		case header:
		case strings.HasPrefix(l, "+"):
			hunk = append(hunk, diffLine{file: file, line: newN, added: true, text: l[1:]})
			newN++
		case strings.HasPrefix(l, "-"):
			hunk = append(hunk, diffLine{file: file, line: oldN, text: l[1:]})
			oldN++
		}
	}
	flush()
	return lines
}

func branchDiff(wt string) ([]diffLine, error) {
	base, err := baseRef(wt)
	if err != nil {
		return nil, err
	}
	diff, err := gitOut(wt, "diff", "-U0", "--no-renames", "--no-color", "--no-ext-diff", base+"...HEAD")
	if err != nil {
		return nil, err
	}
	return parseDiff(diff), nil
}

func declaredNames(lines []diffLine) []string {
	var names []string
	seen := map[string]bool{}
	for _, l := range lines {
		if l.added && !l.changed {
			continue
		}
		var found []string
		if path.Base(l.file) == "package.json" {
			if m := packageName.FindStringSubmatch(l.text); m != nil {
				found = append(found, m[1])
			}
		}
		ext := strings.ToLower(path.Ext(l.file))
		for _, d := range declarations {
			if contains(d.exts, ext) {
				for _, m := range d.re.FindAllStringSubmatch(l.text, -1) {
					found = append(found, m[1])
				}
			}
		}
		for _, n := range found {
			if !seen[n] && len(names) < maxNames {
				seen[n] = true
				names = append(names, n)
			}
		}
	}
	return names
}

// cmdConsumers searches the given names, or without names those the branch changed or removed.
func cmdConsumers(root string, pos []string, out io.Writer) error {
	if len(pos) == 0 {
		return errors.New("usage: jplan consumers <key> [name...]")
	}
	t, err := find(root, pos[0])
	if err != nil {
		return err
	}
	p, err := loadProfile(root, t.s("project"))
	if err != nil {
		return err
	}
	if p.Root == "" || len(p.Repos) == 0 {
		return fmt.Errorf("%s needs \"root\" and \"repos\" to search for consumers", p.path)
	}
	var b strings.Builder
	file, names := "consumers-plan.md", pos[1:]
	skip := func(string, string) bool { return false }
	if len(names) > maxNames {
		return fmt.Errorf("%d names; give at most %d", len(names), maxNames)
	}
	if len(names) > 0 {
		for _, n := range names {
			if !consumerName.MatchString(n) {
				return fmt.Errorf("name %q: give a type, member or package name", n)
			}
		}
		fmt.Fprintf(&b, "# Consumers of %s, names given by the planner\n\nSearched with git grep -w on each profile repo's origin/HEAD, not fetched.\n\n", taskKey(t))
	} else {
		file = "consumers.md"
		if names, skip, err = branchNames(root, t, &b); err != nil {
			return err
		}
	}
	summary, repos := searchConsumers(p, names, skip, &b)
	if len(names) == 0 {
		b.WriteString("\nNo declared names on removed or changed lines.\n")
	}
	if err := os.MkdirAll(filepath.Join(t.dir, "evidence"), 0o755); err != nil {
		return err
	}
	file = filepath.Join(t.dir, "evidence", file)
	if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
		return err
	}
	for _, s := range summary {
		fmt.Fprintln(out, s)
	}
	fmt.Fprintf(out, "%d names, %d with consumers in %d repos; wrote %s\n", len(names), len(summary), repos, file)
	return nil
}

// branchNames writes the diff-mode header and returns the names declared on removed or changed lines of the branch.
func branchNames(root string, t task, b *strings.Builder) ([]string, func(repo, file string) bool, error) {
	_, wt, err := taskWorktree(root, taskKey(t))
	if err != nil {
		return nil, nil, err
	}
	lines, err := branchDiff(wt)
	if err != nil {
		return nil, nil, err
	}
	head, err := headSHA(wt)
	if err != nil {
		return nil, nil, err
	}
	own := worktreeRepo(wt)
	changed := map[string]bool{}
	for _, l := range lines {
		changed[l.file] = true
	}
	names := declaredNames(lines)
	fmt.Fprintf(b, "# Consumers of %s at %s\n\nNames declared on removed or changed lines of BASE...HEAD, searched with git grep -w on each profile repo's origin/HEAD, not fetched.\n\n", taskKey(t), short(head))
	skip := func(repo, file string) bool { return strings.EqualFold(filepath.Base(repo), own) && changed[file] }
	return names, skip, nil
}

// searchConsumers greps each name on origin/HEAD of every profile repo into b; it returns one line per name with hits and the repos searched.
func searchConsumers(p profile, names []string, skip func(repo, file string) bool, b *strings.Builder) ([]string, int) {
	type repo struct{ name, dir string }
	var repos []repo
	for _, r := range p.Repos {
		dir := filepath.Join(p.Root, r)
		if _, err := os.Stat(dir); err != nil {
			fmt.Fprintf(b, "- %s: folder missing, skipped\n", r)
			continue
		}
		info, err := gitOut(dir, "log", "-1", "--format=%H %cI", "origin/HEAD")
		f := strings.Fields(info)
		if err != nil || len(f) != 2 {
			fmt.Fprintf(b, "- %s: no origin/HEAD, skipped\n", r)
			continue
		}
		fmt.Fprintf(b, "- %s: origin/HEAD %s, committed %s\n", r, short(f[0]), f[1])
		repos = append(repos, repo{r, dir})
	}
	var summary []string
	for _, name := range names {
		var hits []string
		more := false
		for _, r := range repos {
			found, _ := gitOut(r.dir, "grep", "-F", "-w", "-l", "-e", name, "origin/HEAD")
			for _, f := range strings.Split(strings.TrimSpace(found), "\n") {
				f = strings.TrimPrefix(f, "origin/HEAD:")
				if f == "" || skip(r.name, f) {
					continue
				}
				if len(hits) == maxConsumers {
					more = true
					break
				}
				hits = append(hits, r.name+": "+f)
			}
		}
		fmt.Fprintf(b, "\n## %s\n\n", name)
		if len(hits) == 0 {
			b.WriteString("(none)\n")
		}
		for _, h := range hits {
			fmt.Fprintf(b, "- %s\n", h)
		}
		if more {
			fmt.Fprintf(b, "- (more than %d files, not listed)\n", maxConsumers)
		}
		if len(hits) > 0 {
			summary = append(summary, fmt.Sprintf("%s: %d files", name, len(hits)))
		}
	}
	return summary, len(repos)
}
