package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	hookProbeRuns    = 20
	hookProbePayload = `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"jmayor ls"},"cwd":"."}`
)

func (s *setup) status() error {
	var config mayorConfig
	configErr := readJSON(s.configPath, &config)
	hasConfig := configErr == nil
	if configErr != nil && !errors.Is(configErr, fs.ErrNotExist) {
		return configErr
	}
	settings, err := readSettings(s.settings)
	if err != nil {
		return err
	}
	var state mayorState
	if err := readJSON(mayorPath(s.root, "state.json"), &state); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	ib, err := loadInbox(s.root)
	if err != nil {
		return err
	}

	if hasConfig {
		s.say("config: %s enabled=%s link=%s", s.configPath, pwshBool(config.Enabled), pwshBool(config.Link))
		s.say("runner: %s", config.Runner)
		for _, line := range t3ProjectLines(config) {
			s.say("%s", line)
		}
	} else {
		s.say("config: missing")
		s.say("runner: n/a")
	}
	for _, event := range hookEvents {
		s.say("hook %s: %s", event, registeredWord(hasMayorEntry(settings.obj, event)))
	}
	s.say("task %s: %s", syncTask, s.taskLine(syncTask))
	s.say("task %s: %s", dailyTask, s.taskLine(dailyTask))
	s.say("guard file: %s", presentWord(pathExists(s.guardFile)))
	s.say("last sync: %s", orDefault(state.SyncedAt, "never"))
	s.say("last prune: %s", orDefault(state.LastPrune, "never"))
	s.say("open inbox items: %d", openItems(ib))
	s.reportBinaries()
	return nil
}

func pwshBool(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

func registeredWord(registered bool) string {
	if registered {
		return "registered"
	}
	return "not registered"
}

func presentWord(present bool) string {
	if present {
		return "present"
	}
	return "missing"
}

func openItems(ib inbox) int {
	n := 0
	for _, item := range ib.Items {
		if item.State == "open" {
			n++
		}
	}
	return n
}

func hasMayorEntry(settings orderedObject, event string) bool {
	raw, ok := settings.get("hooks")
	if !ok {
		return false
	}
	hooks, err := parseOrdered(raw)
	if err != nil {
		return false
	}
	var entries []json.RawMessage
	if raw, ok := hooks.get(event); !ok || json.Unmarshal(raw, &entries) != nil {
		return false
	}
	for _, entry := range entries {
		if isMayorEntry(entry) {
			return true
		}
	}
	return false
}

func (s *setup) taskLine(name string) string {
	if hostOS != "windows" {
		return "n/a"
	}
	out, err := schtasks("/Query", "/TN", name, "/FO", "LIST", "/V")
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		return "not registered"
	case err != nil:
		return "unknown (" + err.Error() + ")"
	}
	state, last := taskField(string(out), "Status:"), taskField(string(out), "Last Result:")
	if state == "" {
		return "registered"
	}
	return fmt.Sprintf("%s, last result %s", state, last)
}

func taskField(text, label string) string {
	for _, line := range strings.Split(text, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), label); ok {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// Projects whose thread lists are identical point at the same T3 project, so the later ones are reported as duplicates.
func t3ProjectLines(config mayorConfig) []string {
	t3 := orDefault(config.T3Command, "t3")
	seen := map[string]string{}
	var lines []string
	for _, project := range config.T3Projects {
		out, err := execCmd("", 0, t3, "thread", "list", "--project", project, "--json")
		if err != nil {
			lines = append(lines, fmt.Sprintf("t3 project %s: error: %s", project, firstLine(out, err)))
			continue
		}
		var threads []struct {
			ThreadID string `json:"threadId"`
		}
		if err := json.Unmarshal(out, &threads); err != nil {
			lines = append(lines, fmt.Sprintf("t3 project %s: error: %s", project, err))
			continue
		}
		ids := make([]string, len(threads))
		for i, thread := range threads {
			ids[i] = thread.ThreadID
		}
		sort.Strings(ids)
		signature := strings.Join(ids, ",")
		if first, ok := seen[signature]; ok {
			lines = append(lines, fmt.Sprintf("t3 project %s: duplicate of %s", project, first))
			continue
		}
		if signature != "" {
			seen[signature] = project
		}
		lines = append(lines, fmt.Sprintf("t3 project %s: ok (%d threads)", project, len(ids)))
	}
	return lines
}

func firstLine(out []byte, err error) string {
	text := strings.TrimSpace(string(out))
	if text == "" {
		text = err.Error()
	}
	line, _, _ := strings.Cut(text, "\n")
	return strings.TrimSpace(line)
}

func (s *setup) reportBinaries() {
	if pathExists(s.jmayor) {
		s.say("jmayor present: yes")
		if p95, err := hookLatencyP95(s.jmayor); err != nil {
			s.say("jmayor hook p95 of %d calls: unavailable (%v)", hookProbeRuns, err)
		} else {
			s.say("jmayor hook p95 of %d calls: %d ms", hookProbeRuns, p95)
		}
	} else {
		s.say("jmayor present: no (%s is missing; rerun install)", s.jmayor)
	}
	switch {
	case !pathExists(s.jplan):
		s.say("jplan knows hook: no (%s is missing)", s.jplan)
	case knowsHook(s.jplan):
		s.say("jplan knows hook: yes (session linking active)")
	default:
		s.say("jplan knows hook: no (session linking inactive; rerun install)")
	}
}

// The probe root holds an enabled config, so every call takes the full allowlist path of the guard.
func hookLatencyP95(binary string) (int64, error) {
	probe, err := os.MkdirTemp("", "jmayor-probe-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(probe)
	if err := os.MkdirAll(filepath.Join(probe, "_mayor"), 0o755); err != nil {
		return 0, err
	}
	if err := os.WriteFile(filepath.Join(probe, "_mayor", "config.json"), []byte(`{"enabled": true}`), 0o644); err != nil {
		return 0, err
	}
	times := make([]time.Duration, hookProbeRuns)
	for i := range times {
		cmd := exec.Command(binary, "hook")
		cmd.Env = append(os.Environ(), "JPLAN_ROOT="+probe)
		cmd.Stdin = strings.NewReader(hookProbePayload)
		start := time.Now()
		err := cmd.Run()
		times[i] = time.Since(start)
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			return 0, err
		}
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	return int64(math.Round(float64(times[hookProbeRuns*95/100-1]) / float64(time.Millisecond))), nil
}
