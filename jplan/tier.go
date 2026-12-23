package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const projectRole = "project-"

var (
	tiers            = []string{"light", "standard", "full"}
	configExts       = []string{".json", ".yml", ".yaml", ".bicep", ".config", ".xml", ".tf", ".ini", ".env.example"}
	defaultReviewers = map[string]string{"code": "code-review", "security": "security-review", "lean": "ponytail:ponytail-review", "lens": "j-peer-review lens", "sceptic": "sceptic brief"}
	classLine        = regexp.MustCompile(`(?i)Class:\W*(simple|normal|hard)\b`)
	floorLine        = regexp.MustCompile(`(?mi)^\W*Review floor:\W*(light|standard|full)\b`)
)

type tierResult struct {
	tier, effort   string
	reasons, roles []string
}

func tierRank(tier string) int {
	for i, x := range tiers {
		if x == tier {
			return i
		}
	}
	return -1
}

var (
	testDirOrSuffix = regexp.MustCompile(`(?i)(^|/)(tests?|specs?|__tests__|[^/]*\.tests?)/|[._-](tests?|spec)\.[a-z]+$`)
	testClassName   = regexp.MustCompile(`[a-z0-9]Tests?\.[a-z]+$`)
)

func isTestPath(path string) bool {
	path = filepath.ToSlash(path)
	return testDirOrSuffix.MatchString(path) || testClassName.MatchString(path)
}

func isConfigPath(path string) bool {
	path = strings.ToLower(path)
	for _, ext := range configExts {
		if strings.HasSuffix(path, ext) {
			return true
		}
	}
	return false
}

func planClass(dir string) (class, floor string) {
	data, _ := os.ReadFile(filepath.Join(dir, "plan.md"))
	lines := strings.SplitN(string(data), "\n", 6)
	for _, line := range lines[:min(5, len(lines))] {
		if m := classLine.FindStringSubmatch(line); m != nil {
			class = strings.ToLower(m[1])
			break
		}
	}
	if m := floorLine.FindStringSubmatch(string(data)); m != nil {
		floor = strings.ToLower(m[1])
	}
	return class, floor
}

func effortFor(tier string, max bool) string {
	switch {
	case max:
		return "max"
	case tier == "light":
		return "medium"
	}
	return "high"
}

// rolesFor runs the general reviewers at every tier and adds the profile's own as project-<role> at full only.
func rolesFor(tier string, p profile, security bool) []string {
	roles := []string{"code", "sceptic", "lens"}
	if tier != "light" {
		roles = []string{"code", "sceptic", "lean", "lens"}
	}
	if tier == "full" || security {
		roles = append(roles, "security")
	}
	if tier == "full" {
		for _, role := range sortedKeys(p.Reviewers) {
			if !strings.HasPrefix(role, "_") && !hasAgent(p, roles, p.Reviewers[role]) {
				roles = append(roles, projectRole+role)
			}
		}
	}
	return staffed(p, roles)
}

func hasAgent(p profile, roles []string, agent string) bool {
	for _, role := range roles {
		if agentFor(p, role) == agent {
			return true
		}
	}
	return false
}

func agentFor(p profile, role string) string {
	a := defaultReviewers[role]
	if name, ok := strings.CutPrefix(role, projectRole); ok {
		a = p.Reviewers[name]
	}
	if a == "" {
		return noAgent
	}
	return a
}

const noAgent = "(none in profile)"

func computeTier(t task, wt string, p profile) (tierResult, error) {
	base, err := baseRef(wt)
	if err != nil {
		return tierResult{}, err
	}
	numstat, err := gitOut(wt, "diff", "--numstat", "--no-renames", base+"...HEAD")
	if err != nil {
		return tierResult{}, err
	}
	class, floor := planClass(t.dir)
	classText := "no plan class"
	if class != "" {
		classText = "plan class " + class
	}
	return classify(numstat, class, floor, classText, p), nil
}

func classify(numstat, class, floor, classText string, p profile) tierResult {
	total, nonTest := 0, 0
	var codeHits, configHits []string
	for _, line := range strings.Split(strings.TrimSpace(numstat), "\n") {
		f := strings.SplitN(line, "\t", 3)
		if len(f) != 3 {
			continue
		}
		added, _ := strconv.Atoi(f[0])
		deleted, _ := strconv.Atoi(f[1])
		total += added + deleted
		if !isTestPath(f[2]) {
			nonTest += added + deleted
		}
		for _, s := range p.SensitivePaths {
			if s != "" && strings.Contains(strings.ToLower(f[2]), strings.ToLower(s)) {
				if isConfigPath(f[2]) {
					configHits = append(configHits, f[2])
				} else {
					codeHits = append(codeHits, f[2])
				}
				break
			}
		}
	}
	r := tierResult{tier: "standard", reasons: []string{fmt.Sprintf("%d non-test lines changed, %d in total", nonTest, total), classText}}
	for _, h := range codeHits {
		r.reasons = append(r.reasons, "sensitive path in code: "+h)
	}
	for _, h := range configHits {
		r.reasons = append(r.reasons, "sensitive path in config: "+h)
	}
	security := false
	switch {
	case class == "hard" || len(codeHits) > 0 || nonTest > 600:
		r.tier = "full"
	case len(configHits) > 0 && total <= 5:
		security = true
		r.reasons = append(r.reasons, "sensitive config change of 5 lines or fewer: standard with security (D2)")
	case nonTest < 100 && len(configHits) == 0 && (class == "simple" || class == ""):
		r.tier = "light"
	}
	if tierRank(floor) > tierRank(r.tier) {
		r.tier = floor
		r.reasons = append(r.reasons, "plan sets Review floor: "+floor)
	}
	r.effort = effortFor(r.tier, class == "hard" || len(codeHits) > 0)
	r.roles = rolesFor(r.tier, p, security)
	return r
}

func cmdTier(root string, pos []string, out io.Writer) error {
	if len(pos) != 1 {
		return errors.New("usage: jplan tier <key>")
	}
	t, wt, err := taskWorktree(root, pos[0])
	if err != nil {
		return err
	}
	p, err := loadProfile(root, t.s("project"))
	if err != nil {
		return err
	}
	r, err := computeTier(t, wt, p)
	if err != nil {
		return err
	}
	head, err := headSHA(wt)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "tier: %s\nreasons: %s\neffort: %s\n", r.tier, strings.Join(r.reasons, "; "), r.effort)
	for _, role := range r.roles {
		fmt.Fprintf(out, "%s=%s -> evidence/review-%s/%s.md\n", role, agentFor(p, role), short(head), role)
	}
	t.m["tier"], t.m["tierHead"], t.m["reviewEffort"] = r.tier, head, r.effort
	t.m["tierReasons"], t.m["reviewers"] = r.reasons, r.roles
	return save(t)
}

// setTier refuses a tier below the computed one and keeps the reviewer list and effort in step with the tier.
func setTier(root string, t task, kv map[string]string) error {
	v := kv["tier"]
	if tierRank(v) < 0 {
		return fmt.Errorf("tier %q; use one of %s", v, strings.Join(tiers, ", "))
	}
	cur := t.s("tier")
	if tierRank(v) < tierRank(cur) {
		if err := refuse(t, kv, fmt.Sprintf("tier %s is below the computed tier %s; only the owner lowers it", v, cur)); err != nil {
			return err
		}
	}
	if cur == "" || v == cur {
		return nil
	}
	p, err := loadProfile(root, t.s("project"))
	if err != nil {
		return err
	}
	t.m["reviewers"] = staffed(p, rolesFor(v, p, cur != "full" && contains(stringList(t.m["reviewers"]), "security")))
	t.m["reviewEffort"] = effortFor(v, t.s("reviewEffort") == "max")
	return nil
}
