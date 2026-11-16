package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const fakeProgramSource = `package main

import (
	"fmt"
	"os"
	"time"
)

var knows string

func main() {
	if len(os.Args) > 1 && os.Args[1] == "sleep" {
		time.Sleep(2 * time.Minute)
		return
	}
	if knows == "yes" && len(os.Args) > 1 && os.Args[1] == "hook" {
		return
	}
	fmt.Fprintf(os.Stderr, "jplan: unknown command %q; run jplan help\n", os.Args[1:])
	os.Exit(1)
}
`

var fakePrograms struct {
	sync.Mutex
	dir   string
	built map[bool]string
}

func TestMain(m *testing.M) {
	code := m.Run()
	if fakePrograms.dir != "" {
		os.RemoveAll(fakePrograms.dir)
	}
	os.Exit(code)
}

// fakeProgram builds a real executable that answers `hook` with exit 0 (a new jplan) or with "unknown command" (an old one).
func fakeProgram(t *testing.T, answersHook bool) string {
	t.Helper()
	fakePrograms.Lock()
	defer fakePrograms.Unlock()
	if path, ok := fakePrograms.built[answersHook]; ok {
		return path
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	if fakePrograms.dir == "" {
		if fakePrograms.dir, err = os.MkdirTemp("", "jmayor-fake-"); err != nil {
			t.Fatal(err)
		}
		fakePrograms.built = map[bool]string{}
	}
	name := "old"
	flags := ""
	if answersHook {
		name, flags = "new", "-X main.knows=yes"
	}
	src := filepath.Join(fakePrograms.dir, "src-"+name)
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	for file, text := range map[string]string{"go.mod": "module fake\n\ngo 1.22\n", "main.go": fakeProgramSource} {
		if err := os.WriteFile(filepath.Join(src, file), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(fakePrograms.dir, name+exeSuffix())
	build := exec.Command(goTool, "build", "-C", src, "-ldflags", flags, "-o", path, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fake program: %v\n%s", err, out)
	}
	fakePrograms.built[answersHook] = path
	return path
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

type sandbox struct{ dir, home, root string }

func newSandbox(t *testing.T) sandbox {
	t.Helper()
	isolate(t)
	execCmd = runCommand
	realExecutable := executablePath
	executablePath = func() (string, error) { return fakeProgram(t, true), nil }
	t.Cleanup(func() { executablePath = realExecutable })
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return sandbox{dir: dir, home: filepath.Join(dir, "home"), root: filepath.Join(dir, "root")}
}

func (sb sandbox) run(args ...string) (string, error) {
	full := append([]string{"setup"}, args...)
	full = append(full, "home="+sb.home, "root="+sb.root)
	var out bytes.Buffer
	err := run(full, sb.root, &out)
	return out.String(), err
}

func (sb sandbox) mustRun(t *testing.T, args ...string) string {
	t.Helper()
	out, err := sb.run(args...)
	if err != nil {
		t.Fatalf("setup %v: %v\n%s", args, err, out)
	}
	return out
}

func (sb sandbox) path(parts ...string) string {
	return filepath.Join(append([]string{sb.dir}, parts...)...)
}

func (sb sandbox) hookCommand() string {
	return strings.ReplaceAll(sb.home, `\`, "/") + "/bin/jmayor" + exeSuffix() + " hook"
}

func (sb sandbox) settingsPath() string { return filepath.Join(sb.home, "settings.json") }

func (sb sandbox) configPath() string { return filepath.Join(sb.root, "_mayor", "config.json") }

func (sb sandbox) guardPath() string {
	return filepath.Join(sb.root, "_mayor", "run", ".claude", "settings.json")
}

func (sb sandbox) writeSettings(t *testing.T, text string) {
	t.Helper()
	if err := os.MkdirAll(sb.home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sb.settingsPath(), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func readInto(t *testing.T, path string, v any) {
	t.Helper()
	if err := readJSON(path, v); err != nil {
		t.Fatal(err)
	}
}

type settingsView struct {
	Hooks          map[string][]hookEntry `json:"hooks"`
	EnabledPlugins map[string]bool        `json:"enabledPlugins"`
}

func readSettingsView(t *testing.T, path string) settingsView {
	t.Helper()
	var v settingsView
	readInto(t, path, &v)
	return v
}

func commandsOf(entries []hookEntry) []string {
	var commands []string
	for _, e := range entries {
		for _, h := range e.Hooks {
			commands = append(commands, h.Command)
		}
	}
	return commands
}

func mayorEntries(entries []hookEntry) []hookEntry {
	var found []hookEntry
	for _, e := range entries {
		for _, h := range e.Hooks {
			if mayorHookCommand.MatchString(h.Command) {
				found = append(found, e)
				break
			}
		}
	}
	return found
}

func topLevelKeys(t *testing.T, text string) []string {
	t.Helper()
	obj, err := parseOrdered([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(obj))
	for _, m := range obj {
		keys = append(keys, m.key)
	}
	return keys
}

const userGuardCommand = "pwsh -NoProfile -File C:/Users/owner/.claude/hooks/user-guard.ps1"

const userSettingsFixture = `{
  "permissions": {
    "allow": [
      "Bash(git status:*)"
    ],
    "defaultMode": "acceptEdits"
  },
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "` + userGuardCommand + `"
          }
        ]
      },
      {
        "matcher": "Edit|Write",
        "hooks": [
          {
            "type": "command",
            "command": "` + userGuardCommand + `"
          }
        ]
      }
    ],
    "SubagentStop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "pwsh -File done.ps1 && echo <done> & more \u00e4 \u2028"
          }
        ]
      }
    ]
  },
  "enabledPlugins": {
    "superpowers@marketplace": true,
    "caveman@marketplace": true,
    "off@marketplace": false
  },
  "statusLine": {
    "type": "command",
    "command": "pwsh -NoProfile -File C:/Users/owner/.claude/statusline.ps1"
  },
  "env": {
    "BASH_DEFAULT_TIMEOUT_MS": "120000",
    "ANTHROPIC_MODEL": "sonnet"
  }
}
`

func settingsWithExistingEvents(oldJplan string) string {
	return strings.Replace(userSettingsFixture, `    "SubagentStop": [`, `    "SessionStart": [
      {
        "matcher": "startup",
        "hooks": [
          {
            "type": "command",
            "command": "other-start"
          }
        ]
      },
      {
        "matcher": "startup|resume",
        "hooks": [
          {
            "type": "command",
            "command": "`+oldJplan+`"
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "other-stop"
          }
        ]
      },
      {
        "hooks": [
          {
            "type": "command",
            "command": "`+oldJplan+`"
          }
        ]
      }
    ],
    "SubagentStop": [`, 1)
}

func TestInstallTwiceLeavesOneMayorEntryPerEvent(t *testing.T) {
	sb := newSandbox(t)
	oldJplan := `\"` + strings.ReplaceAll(sb.home, `\`, `/`) + `/bin/jplan\" hook`
	sb.writeSettings(t, settingsWithExistingEvents(oldJplan))

	sb.mustRun(t, "install", "runner=t3")
	sb.mustRun(t, "install", "runner=t3")

	hooks := readSettingsView(t, sb.settingsPath()).Hooks
	for _, event := range []string{"SessionStart", "Stop"} {
		mine := mayorEntries(hooks[event])
		if len(mine) != 1 || mine[0].Hooks[0].Command != sb.hookCommand() || strings.Contains(mine[0].Hooks[0].Command, `"`) {
			t.Errorf("%s: want one unquoted entry %q, got %+v", event, sb.hookCommand(), mine)
		}
		for _, command := range commandsOf(hooks[event]) {
			if strings.HasSuffix(command, `jplan" hook`) {
				t.Errorf("%s still has the old quoted jplan hook: %s", event, command)
			}
		}
	}
	if got := mayorEntries(hooks["SessionStart"])[0].Matcher; got != "startup|resume" {
		t.Errorf("SessionStart matcher = %q", got)
	}
	if got := commandsOf(hooks["Stop"]); len(got) != 2 || got[0] != "other-stop" {
		t.Errorf("the other Stop hook must stay first: %v", got)
	}
	if got := commandsOf(hooks["SessionStart"]); len(got) != 2 || got[0] != "other-start" {
		t.Errorf("the other SessionStart hook must stay first: %v", got)
	}
	if got := commandsOf(hooks["PreToolUse"]); len(got) != 2 || got[0] != userGuardCommand || got[1] != userGuardCommand {
		t.Errorf("PreToolUse hooks must be untouched: %v", got)
	}
}

func blockOf(event string) *regexp.Regexp {
	return regexp.MustCompile(`(?s)("` + event + `": )\[.*?\n    \]`)
}

func TestInstallChangesTheSettingsFileOnlyInsideSessionStartAndStop(t *testing.T) {
	sb := newSandbox(t)
	oldJplan := `\"` + strings.ReplaceAll(sb.home, `\`, `/`) + `/bin/jplan\" hook`
	input := settingsWithExistingEvents(oldJplan)
	sb.writeSettings(t, input)

	sb.mustRun(t, "install", "runner=t3")

	output := readText(t, sb.settingsPath())
	for _, event := range hookEvents {
		input = blockOf(event).ReplaceAllString(input, "${1}[]")
		output = blockOf(event).ReplaceAllString(output, "${1}[]")
	}
	if output != input {
		t.Fatalf("settings.json differs outside SessionStart and Stop:\n--- input\n%s\n--- output\n%s", input, output)
	}
}

func TestInstallOnlyAppendsTwoMembersToHooksWhenTheFileHasNeither(t *testing.T) {
	sb := newSandbox(t)
	sb.writeSettings(t, userSettingsFixture)

	sb.mustRun(t, "install", "runner=t3")

	output := readText(t, sb.settingsPath())
	for _, event := range hookEvents {
		output = regexp.MustCompile(`(?s),\n    "`+event+`": \[.*?\n    \]`).ReplaceAllString(output, "")
	}
	if output != userSettingsFixture {
		t.Fatalf("settings.json differs outside SessionStart and Stop:\n%s", output)
	}
	if got, want := topLevelKeys(t, readText(t, sb.settingsPath())), []string{"permissions", "hooks", "enabledPlugins", "statusLine", "env"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("key order = %v", got)
	}
}

func TestSettingsBackupIsWrittenOnceWithTheOriginalBytes(t *testing.T) {
	sb := newSandbox(t)
	sb.writeSettings(t, userSettingsFixture)

	sb.mustRun(t, "install", "runner=t3")
	sb.mustRun(t, "install", "runner=t3")

	backups, _ := filepath.Glob(filepath.Join(sb.home, "backups", "jmayor", "settings.json.*"))
	if len(backups) != 1 || readText(t, backups[0]) != userSettingsFixture {
		t.Fatalf("want one backup holding the original, got %v", backups)
	}
}

func TestMissingSettingsFileIsCreatedWithOnlyTheHooksKey(t *testing.T) {
	sb := newSandbox(t)

	sb.mustRun(t, "install", "runner=t3")

	if got := topLevelKeys(t, readText(t, sb.settingsPath())); len(got) != 1 || got[0] != "hooks" {
		t.Fatalf("keys = %v", got)
	}
	hooks := readSettingsView(t, sb.settingsPath()).Hooks
	if len(hooks["SessionStart"]) != 1 || len(hooks["Stop"]) != 1 {
		t.Fatalf("hooks = %+v", hooks)
	}
}

func TestSettingsThatIsNotAJSONObjectStopsWithNoChange(t *testing.T) {
	for _, content := range []string{`[]`, `"text"`, `null`, `{"hooks": `, `{} {}`, `{"hooks": []}`, `{"hooks": {"Stop": {}}}`} {
		sb := newSandbox(t)
		sb.writeSettings(t, content)

		_, err := sb.run("install", "runner=claude")

		if err == nil {
			t.Errorf("%q: install must fail", content)
		}
		if readText(t, sb.settingsPath()) != content {
			t.Errorf("%q: settings.json changed", content)
		}
		for _, untouched := range []string{filepath.Join(sb.home, "bin"), filepath.Join(sb.home, "mayor"), filepath.Join(sb.home, "backups"), sb.root} {
			if pathExists(untouched) {
				t.Errorf("%q: %s was created", content, untouched)
			}
		}
	}
}

func TestBlankSettingsFileIsTreatedAsEmpty(t *testing.T) {
	sb := newSandbox(t)
	sb.writeSettings(t, "\n")

	sb.mustRun(t, "install", "runner=t3")

	if got := topLevelKeys(t, readText(t, sb.settingsPath())); len(got) != 1 || got[0] != "hooks" {
		t.Fatalf("keys = %v", got)
	}
}

func TestHomeWithAnUnsafeCharacterIsRefusedBeforeAnyChange(t *testing.T) {
	sb := newSandbox(t)
	for _, bad := range []string{"home with space", "home'quote", "a$b", "home`tick", "home;semi"} {
		for _, action := range []string{"install", "guard"} {
			var out bytes.Buffer
			err := run([]string{"setup", action, "home=" + sb.path(bad), "root=" + sb.root}, sb.root, &out)
			if err == nil || !strings.Contains(err.Error(), "other than letters, digits") || !strings.Contains(err.Error(), "nothing was changed") {
				t.Errorf("%s with home %q: got %v", action, bad, err)
			}
		}
		if pathExists(sb.path(bad)) || pathExists(sb.root) {
			t.Errorf("home %q: something was written", bad)
		}
	}
}

func TestSetupRejectsWhatItDoesNotTake(t *testing.T) {
	sb := newSandbox(t)
	for _, args := range [][]string{{"install", "runner=docker"}, {"install", "time=9:30"}, {"install", "time=24:00"}, {"install", "colour=red"}, {"install", "purge"}, {"guard", "dry-run"}, {"bogus"}, {}} {
		var out bytes.Buffer
		full := append(append([]string{"setup"}, args...), "home="+sb.home, "root="+sb.root)
		if err := run(full, sb.root, &out); err == nil {
			t.Errorf("setup %v must fail", args)
		}
	}
	if err := run([]string{"setup"}, sb.root, &bytes.Buffer{}); err == nil {
		t.Error("setup without an action must fail")
	}
	if pathExists(sb.home) || pathExists(sb.root) {
		t.Error("a rejected command wrote something")
	}
}

func TestRunnerDefaultsToT3OnlyWhenTheT3CommandIsOnPath(t *testing.T) {
	sb := newSandbox(t)
	lookPath = func(string) (string, error) { return "t3", nil }
	out := sb.mustRun(t, "install")
	var cfg map[string]any
	readInto(t, sb.configPath(), &cfg)
	if cfg["runner"] != "t3" || !strings.Contains(out, "schedule_task") || pathExists(sb.guardPath()) {
		t.Fatalf("with t3: runner=%v guard=%v\n%s", cfg["runner"], pathExists(sb.guardPath()), out)
	}

	other := newSandbox(t)
	out = other.mustRun(t, "install")
	readInto(t, other.configPath(), &cfg)
	if cfg["runner"] != "claude" || strings.Contains(out, "schedule_task") || !pathExists(other.guardPath()) {
		t.Fatalf("without t3: runner=%v guard=%v\n%s", cfg["runner"], pathExists(other.guardPath()), out)
	}
}

func TestInstallCreatesTheConfigDisabledAndKeepsItOnReinstall(t *testing.T) {
	sb := newSandbox(t)
	sb.mustRun(t, "install", "runner=t3")

	var cfg mayorConfig
	readInto(t, sb.configPath(), &cfg)
	since, ok := parseTime(cfg.OrphanSince)
	if cfg.Enabled || !cfg.Link || cfg.Runner != "t3" || !ok || time.Since(since) > 5*time.Minute {
		t.Fatalf("config = %+v", cfg)
	}
	if !pathExists(filepath.Join(sb.root, "_mayor", "run")) {
		t.Fatal("the Mayor folder is missing")
	}

	sb.mustRun(t, "install", "runner=claude")
	var again mayorConfig
	readInto(t, sb.configPath(), &again)
	if again.Runner != "claude" || again.OrphanSince != cfg.OrphanSince || again.Enabled {
		t.Fatalf("after runner=claude: %+v", again)
	}
	sb.mustRun(t, "install")
	readInto(t, sb.configPath(), &again)
	if again.Runner != "claude" {
		t.Fatalf("a re-install without runner= must keep the runner, got %q", again.Runner)
	}
}

func TestReinstallKeepsConfigKeysAndTheirOrder(t *testing.T) {
	sb := newSandbox(t)
	sb.mustRun(t, "install", "runner=t3")
	text := readText(t, sb.configPath())
	text = strings.Replace(text, `"enabled": false,`, `"zzz": 1,`+"\n  "+`"enabled": true,`, 1)
	if err := os.WriteFile(sb.configPath(), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	want := topLevelKeys(t, text)

	sb.mustRun(t, "install", "runner=t3")

	if got := topLevelKeys(t, readText(t, sb.configPath())); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("key order %v, want %v", got, want)
	}
}

func TestInstallWritesTheEmbeddedPromptsToTheMayorFolder(t *testing.T) {
	sb := newSandbox(t)
	sb.mustRun(t, "install", "runner=t3")

	for _, name := range []string{"daily.md", "self-review.md"} {
		want, err := readAsset(name)
		if err != nil {
			t.Fatal(err)
		}
		if got := readText(t, filepath.Join(sb.home, "mayor", name)); got != string(want) {
			t.Errorf("%s differs from the embedded copy", name)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(sb.home, "mayor")); len(entries) != 2 {
		t.Errorf("the Mayor folder holds %d files, want the two prompts", len(entries))
	}
}

func TestClaudeRunnerWritesTheGuardAndPrintsNoT3Steps(t *testing.T) {
	sb := newSandbox(t)
	sb.writeSettings(t, userSettingsFixture)

	out := sb.mustRun(t, "install", "runner=claude")

	var guard guardFile
	readInto(t, sb.guardPath(), &guard)
	entries := guard.Hooks["PreToolUse"]
	if len(guard.Hooks) != 1 || len(entries) != 1 || entries[0].Matcher != ".*" || entries[0].Hooks[0].Command != sb.hookCommand() {
		t.Fatalf("guard hooks = %+v", guard.Hooks)
	}
	if len(guard.EnabledPlugins) != 3 {
		t.Fatalf("enabledPlugins = %v, want all three user plugins", guard.EnabledPlugins)
	}
	for id, enabled := range guard.EnabledPlugins {
		if enabled {
			t.Errorf("plugin %s is enabled in the guard file", id)
		}
	}
	user := readSettingsView(t, sb.settingsPath()).Hooks
	if len(user["PreToolUse"]) != 2 || len(mayorEntries(user["PreToolUse"])) != 0 {
		t.Errorf("the user-level settings must get no Mayor PreToolUse guard: %+v", user["PreToolUse"])
	}
	if strings.Contains(out, "schedule_task") {
		t.Error("the claude runner printed T3 steps")
	}
}

func TestGuardFileIsRegeneratedFromTheCurrentPlugins(t *testing.T) {
	sb := newSandbox(t)
	sb.writeSettings(t, userSettingsFixture)
	sb.mustRun(t, "install", "runner=claude")
	first := readText(t, sb.guardPath())
	sb.mustRun(t, "install", "runner=claude")
	if readText(t, sb.guardPath()) != first {
		t.Error("a second install changed the guard file")
	}

	changed := strings.Replace(readText(t, sb.settingsPath()), `"off@marketplace": false`, `"new@marketplace": true`, 1)
	sb.writeSettings(t, changed)
	sb.mustRun(t, "guard")

	var guard guardFile
	readInto(t, sb.guardPath(), &guard)
	_, hasNew := guard.EnabledPlugins["new@marketplace"]
	_, hasOff := guard.EnabledPlugins["off@marketplace"]
	if len(guard.EnabledPlugins) != 3 || !hasNew || hasOff {
		t.Fatalf("enabledPlugins = %v", guard.EnabledPlugins)
	}
}

func TestGuardWithoutUserPluginsHasNoEnabledPluginsKey(t *testing.T) {
	sb := newSandbox(t)
	sb.mustRun(t, "install", "runner=t3")
	if pathExists(sb.guardPath()) {
		t.Fatal("the t3 runner must not write the guard file")
	}
	before := readText(t, sb.configPath())

	sb.mustRun(t, "guard")
	sb.mustRun(t, "guard")

	if keys := topLevelKeys(t, readText(t, sb.guardPath())); len(keys) != 1 || keys[0] != "hooks" {
		t.Fatalf("guard keys = %v", keys)
	}
	if readText(t, sb.configPath()) != before {
		t.Fatal("the guard action touched the config")
	}
}

func TestGuardRefusesASettingsFileItCannotRead(t *testing.T) {
	sb := newSandbox(t)
	sb.writeSettings(t, `{"enabledPlugins": [`)
	if _, err := sb.run("guard"); err == nil || pathExists(sb.guardPath()) {
		t.Fatalf("guard must fail and write nothing: %v", err)
	}
	sb.writeSettings(t, `{"enabledPlugins": []}`)
	if _, err := sb.run("guard"); err == nil || pathExists(sb.guardPath()) {
		t.Fatalf("a plugin list that is not an object must fail the guard: %v", err)
	}
}

func TestT3RunnerPrintsTheSetupSteps(t *testing.T) {
	sb := newSandbox(t)

	out := sb.mustRun(t, "install", "runner=t3", "time=07:45")

	dailyFile := strings.ReplaceAll(sb.home, `\`, "/") + "/mayor/daily.md"
	for _, want := range []string{
		`schedule_task`, `"jmayor: daily"`, `type: "fixed_time"`, `timeOfDay: "07:45"`, `weekdays: [1,2,3,4,5]`,
		`bindToCurrentThread: true`, `freshSession: true`, `approval-required`, `Sonnet`, `pin it`, `titled Mayor`,
		filepath.Join(sb.root, "_mayor", "run"), "Read " + dailyFile + " and follow it exactly.",
		"setup guard home=" + sb.home + " root=" + sb.root, `Set "enabled": true in ` + sb.configPath(),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the T3 text lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "09:30") {
		t.Error("the default time leaked into the T3 text")
	}
	if pathExists(sb.guardPath()) {
		t.Error("the t3 runner wrote the guard file")
	}
}

func TestT3GuardCommandQuotesARootWithSpaces(t *testing.T) {
	sb := newSandbox(t)
	sb.root = sb.path("my root")
	out := sb.mustRun(t, "install", "runner=t3")
	if !strings.Contains(out, `"root=`+sb.root+`"`) {
		t.Fatalf("root with a space must be quoted:\n%s", out)
	}
}

func TestDryRunInstallWritesNothing(t *testing.T) {
	sb := newSandbox(t)
	for _, runner := range []string{"claude", "t3"} {
		out := sb.mustRun(t, "install", "runner="+runner, "dry-run")
		if !strings.Contains(out, "dry-run: would") {
			t.Errorf("runner %s: dry-run printed no plan:\n%s", runner, out)
		}
		if pathExists(sb.home) || pathExists(sb.root) {
			t.Fatalf("runner %s: dry-run created files", runner)
		}
	}
}

func TestInstallCopiesTheRunningProgramAsJmayorAndJplan(t *testing.T) {
	sb := newSandbox(t)
	sb.mustRun(t, "install", "runner=t3")

	want := readText(t, fakeProgram(t, true))
	for _, name := range []string{"jmayor", "jplan"} {
		if readText(t, filepath.Join(sb.home, "bin", name+exeSuffix())) != want {
			t.Errorf("%s is not a copy of the running program", name)
		}
	}
}

func TestOldJplanWithoutHookIsBackedUpOnceAndNewOneIsNot(t *testing.T) {
	sb := newSandbox(t)
	installed := filepath.Join(sb.home, "bin", "jplan"+exeSuffix())
	backup := filepath.Join(sb.home, "backups", "jmayor", "jplan"+exeSuffix())
	if err := os.MkdirAll(filepath.Dir(installed), 0o755); err != nil {
		t.Fatal(err)
	}
	old := readText(t, fakeProgram(t, false))
	if err := os.WriteFile(installed, []byte(old), 0o755); err != nil {
		t.Fatal(err)
	}

	sb.mustRun(t, "install", "runner=t3")
	if readText(t, installed) == old || readText(t, backup) != old {
		t.Fatal("the old jplan must be replaced and backed up")
	}
	sb.mustRun(t, "install", "runner=t3")
	if readText(t, backup) != old {
		t.Fatal("a second install overwrote the backup")
	}

	other := newSandbox(t)
	installed = filepath.Join(other.home, "bin", "jplan"+exeSuffix())
	if err := os.MkdirAll(filepath.Dir(installed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(installed, []byte(readText(t, fakeProgram(t, true))), 0o755); err != nil {
		t.Fatal(err)
	}
	other.mustRun(t, "install", "runner=t3")
	if pathExists(filepath.Join(other.home, "backups", "jmayor", "jplan"+exeSuffix())) {
		t.Fatal("a jplan that already answers hook was backed up")
	}
}

func TestInstallSkipsTheCopyOntoTheRunningProgram(t *testing.T) {
	sb := newSandbox(t)
	running := filepath.Join(sb.home, "bin", "jmayor"+exeSuffix())
	if err := os.MkdirAll(filepath.Dir(running), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(running, []byte(readText(t, fakeProgram(t, false))), 0o755); err != nil {
		t.Fatal(err)
	}
	executablePath = func() (string, error) { return running, nil }

	out := sb.mustRun(t, "install", "runner=t3")

	if !strings.Contains(out, "skipped") || !pathExists(filepath.Join(sb.home, "bin", "jplan"+exeSuffix())) {
		t.Fatalf("the running jmayor must be skipped and jplan still installed:\n%s", out)
	}
	if readText(t, running) != readText(t, fakeProgram(t, false)) {
		t.Fatal("the running program was overwritten")
	}
}

func TestInstallReplacesAProgramThatIsRunningOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows refuses to overwrite a running program")
	}
	sb := newSandbox(t)
	target := filepath.Join(sb.home, "bin", "jmayor.exe")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	running := readText(t, fakeProgram(t, true))
	if err := os.WriteFile(target, []byte(running), 0o755); err != nil {
		t.Fatal(err)
	}
	proc := exec.Command(target, "sleep")
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			proc.Process.Kill()
			proc.Wait()
		}
	}
	t.Cleanup(stop)
	executablePath = func() (string, error) { return fakeProgram(t, false), nil }

	sb.mustRun(t, "install", "runner=t3")

	if readText(t, target) != readText(t, fakeProgram(t, false)) || readText(t, target+".old") != running {
		t.Fatal("the new program must be in place and the running one kept as .old")
	}
	stop()
	sb.mustRun(t, "install", "runner=t3")
	if pathExists(target + ".old") {
		t.Fatal("the next run must delete jmayor.exe.old")
	}
}

func TestOrderedObjectKeepsKeyOrderAndRawValues(t *testing.T) {
	input := `{"b": [1,   2], "a": {"x": "<&>"}, "c": null}`
	obj, err := parseOrdered([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	obj, err = obj.with("d", true)
	if err != nil {
		t.Fatal(err)
	}
	obj, err = obj.with("b", "<new>")
	if err != nil {
		t.Fatal(err)
	}
	compact, err := obj.compact()
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"b":"<new>","a":{"x": "<&>"},"c":null,"d":true}`; string(compact) != want {
		t.Fatalf("got %s, want %s", compact, want)
	}
	if got := obj.without("a"); len(got) != 3 || got[0].key != "b" || got[2].key != "d" {
		t.Fatalf("without kept the wrong members: %v", got)
	}
	var back map[string]json.RawMessage
	if json.Unmarshal(compact, &back) != nil {
		t.Fatal("compact output is not valid JSON")
	}
}
