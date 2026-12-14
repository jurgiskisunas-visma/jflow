package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"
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

type sandbox struct {
	dir, home, root string
	tasks           *fakeScheduler
}

func newSandbox(t *testing.T) sandbox {
	t.Helper()
	isolate(t)
	execCmd = runCommand
	realExecutable, realSchtasks, realHost := executablePath, schtasks, hostOS
	executablePath = func() (string, error) { return fakeProgram(t, true), nil }
	tasks := &fakeScheduler{t: t, documents: map[string]string{}, registered: map[string]bool{}}
	schtasks = tasks.run
	t.Cleanup(func() { executablePath, schtasks, hostOS = realExecutable, realSchtasks, realHost })
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return sandbox{dir: dir, home: filepath.Join(dir, "home"), root: filepath.Join(dir, "root"), tasks: tasks}
}

// fakeScheduler records schtasks calls so no test ever registers a real task.
type fakeScheduler struct {
	t          *testing.T
	calls      []string
	documents  map[string]string
	files      []string
	registered map[string]bool
	failCreate error
}

func (f *fakeScheduler) run(args ...string) ([]byte, error) {
	f.t.Helper()
	f.calls = append(f.calls, strings.Join(args, " "))
	if len(args) < 3 || args[1] != "/TN" {
		f.t.Errorf("unexpected schtasks call %v", args)
		return nil, os.ErrInvalid
	}
	name := args[2]
	switch args[0] {
	case "/Create":
		if f.failCreate != nil {
			return nil, f.failCreate
		}
		f.files = append(f.files, args[4])
		f.documents[name] = decodeTaskFile(f.t, args[4])
		f.registered[name] = true
		return nil, nil
	case "/Query":
		if !f.registered[name] {
			return nil, fmt.Errorf("schtasks.exe: %w: ERROR: the system cannot find the file specified", exitFailure(f.t))
		}
		return []byte("TaskName: \\" + name + "\r\nStatus: Ready\r\nLast Result: 0\r\n"), nil
	case "/Delete":
		if !f.registered[name] {
			f.t.Errorf("delete of %s, which is not registered", name)
		}
		delete(f.registered, name)
		return nil, nil
	}
	f.t.Errorf("unexpected schtasks call %v", args)
	return nil, os.ErrInvalid
}

func (f *fakeScheduler) callsTo(verb string) []string {
	var found []string
	for _, call := range f.calls {
		if strings.HasPrefix(call, verb+" ") {
			found = append(found, call)
		}
	}
	return found
}

func exitFailure(t *testing.T) error {
	t.Helper()
	err := exec.Command(fakeProgram(t, false)).Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("want an exit error, got %v", err)
	}
	return err
}

func decodeTaskFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xFE || len(data)%2 != 0 {
		t.Fatalf("task file %s is not UTF-16LE with a BOM", path)
	}
	units := make([]uint16, 0, len(data)/2)
	for i := 2; i < len(data); i += 2 {
		units = append(units, uint16(data[i])|uint16(data[i+1])<<8)
	}
	return string(utf16.Decode(units))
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
	return strings.ReplaceAll(sb.home, `\`, "/") + "/bin/jplan" + exeSuffix() + " hook"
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

func TestInstallReplacesOldJmayorEntriesAndKeepsTheCoreJplanEntries(t *testing.T) {
	sb := newSandbox(t)
	bin := strings.ReplaceAll(sb.home, `\`, `/`) + "/bin/"
	sb.writeSettings(t, `{"hooks":{
  "SessionStart":[{"matcher":"startup|resume","hooks":[{"type":"command","command":"`+bin+`jmayor.exe hook"}]},{"matcher":"compact","hooks":[{"type":"command","command":"`+bin+`jplan.exe card"}]}],
  "Stop":[{"hooks":[{"type":"command","command":"`+bin+`jmayor.exe hook"}]},{"hooks":[{"type":"command","command":"`+bin+`jplan.exe usage"}]}]}}`)

	sb.mustRun(t, "install", "runner=t3")

	hooks := readSettingsView(t, sb.settingsPath()).Hooks
	for event, keep := range map[string]string{"SessionStart": bin + "jplan.exe card", "Stop": bin + "jplan.exe usage"} {
		commands := strings.Join(commandsOf(hooks[event]), "\n")
		if strings.Contains(commands, "jmayor") || !strings.Contains(commands, sb.hookCommand()) || !strings.Contains(commands, keep) {
			t.Errorf("%s: %s", event, commands)
		}
	}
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

func TestInstallStopsBeforeAnyChangeWhenSettingsCannotBeWritten(t *testing.T) {
	sb := newSandbox(t)
	sb.writeSettings(t, userSettingsFixture)
	if err := os.Chmod(sb.settingsPath(), 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(sb.settingsPath(), 0o644) })
	if f, err := os.OpenFile(sb.settingsPath(), os.O_WRONLY, 0); err == nil {
		f.Close()
		t.Skip("file permissions are not enforced for this user")
	}
	before := snapshot(t, sb.dir)

	_, err := sb.run("install", "runner=claude")

	if err == nil || !strings.Contains(err.Error(), "settings.json") {
		t.Fatalf("want an error naming settings.json, got %v", err)
	}
	if after := snapshot(t, sb.dir); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("a refused install changed the machine:\n%v", after)
	}
}

func TestInstallLeavesNoProbeFileBehind(t *testing.T) {
	sb := newSandbox(t)
	sb.writeSettings(t, userSettingsFixture)

	sb.mustRun(t, "install", "runner=claude")

	if pathExists(sb.settingsPath() + ".jmayor-probe") {
		t.Fatal("the write probe was not deleted")
	}
}

func TestFailedAtomicWriteRemovesItsTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.MkdirAll(filepath.Join(target, "child"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := writeFileAtomic(target, []byte("x")); err == nil {
		t.Fatal("renaming a file over a folder must fail")
	}

	if pathExists(target + ".tmp") {
		t.Fatal("the temporary file was left behind")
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

	for _, name := range append([]string{"daily.md", "self-review.md"}, jobPrompts...) {
		want, err := readAsset(name)
		if err != nil {
			t.Fatal(err)
		}
		if got := readText(t, filepath.Join(sb.home, "mayor", name)); got != string(want) {
			t.Errorf("%s differs from the embedded copy", name)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(sb.home, "mayor")); len(entries) != 3 {
		t.Errorf("the Mayor folder holds %d entries, want the two prompts and jobs", len(entries))
	}
	if entries, _ := os.ReadDir(filepath.Join(sb.home, "mayor", "jobs")); len(entries) != len(jobPrompts) {
		t.Errorf("the jobs folder holds %d files, want the job prompts", len(entries))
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

func TestInstallCopiesTheRunningProgramAsJplanAndDeletesAnOldJmayor(t *testing.T) {
	sb := newSandbox(t)
	jmayor := filepath.Join(sb.home, "bin", "jmayor"+exeSuffix())
	writeFiles(t, map[string]string{jmayor: "old"})
	sb.mustRun(t, "install", "runner=t3")

	if readText(t, filepath.Join(sb.home, "bin", "jplan"+exeSuffix())) != readText(t, fakeProgram(t, true)) {
		t.Error("jplan is not a copy of the running program")
	}
	if pathExists(jmayor) {
		t.Error("the old jmayor must be deleted: jplan is the only binary")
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
	running := filepath.Join(sb.home, "bin", "jplan"+exeSuffix())
	if err := os.MkdirAll(filepath.Dir(running), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(running, []byte(readText(t, fakeProgram(t, true))), 0o755); err != nil {
		t.Fatal(err)
	}
	executablePath = func() (string, error) { return running, nil }

	out := sb.mustRun(t, "install", "runner=t3")

	if !strings.Contains(out, "skipped") {
		t.Fatalf("the running jplan must be skipped:\n%s", out)
	}
	if readText(t, running) != readText(t, fakeProgram(t, true)) {
		t.Fatal("the running program was overwritten")
	}
}

func keepRunning(t *testing.T, program string) (stop func()) {
	t.Helper()
	proc := exec.Command(program, "sleep")
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop = func() {
		if !stopped {
			stopped = true
			proc.Process.Kill()
			proc.Wait()
		}
	}
	t.Cleanup(stop)
	return stop
}

func TestInstallReplacesAProgramThatIsRunningOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows refuses to overwrite a running program")
	}
	sb := newSandbox(t)
	target := filepath.Join(sb.home, "bin", "jplan.exe")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	running := readText(t, fakeProgram(t, true))
	if err := os.WriteFile(target, []byte(running), 0o755); err != nil {
		t.Fatal(err)
	}
	stop := keepRunning(t, target)
	executablePath = func() (string, error) { return fakeProgram(t, false), nil }

	sb.mustRun(t, "install", "runner=t3")

	if readText(t, target) != readText(t, fakeProgram(t, false)) || readText(t, target+".old") != running {
		t.Fatal("the new program must be in place and the running one kept as .old")
	}
	stop()
	sb.mustRun(t, "install", "runner=t3")
	if pathExists(target + ".old") {
		t.Fatal("the next run must delete jplan.exe.old")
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

type taskDoc struct {
	Triggers struct {
		Time *struct {
			Repetition    struct{ Interval, Duration string }
			StartBoundary string
			Enabled       bool
		} `xml:"TimeTrigger"`
		Calendar *struct {
			StartBoundary  string
			Enabled        bool
			ScheduleByWeek struct {
				DaysOfWeek struct {
					Monday, Tuesday, Wednesday, Thursday, Friday, Saturday, Sunday *struct{}
				}
				WeeksInterval int
			}
		} `xml:"CalendarTrigger"`
	}
	Principals struct {
		Principal struct{ LogonType, RunLevel string }
	}
	Settings struct {
		MultipleInstancesPolicy                            string
		DisallowStartIfOnBatteries, StopIfGoingOnBatteries bool
		StartWhenAvailable, Enabled                        bool
		ExecutionTimeLimit                                 string
	}
	Actions struct {
		Exec struct{ Command, Arguments string }
	}
}

func parseTaskDoc(t *testing.T, text string) taskDoc {
	t.Helper()
	if !strings.HasPrefix(text, `<?xml version="1.0" encoding="UTF-16"?>`) {
		t.Fatalf("task XML must declare UTF-16:\n%s", text)
	}
	var doc taskDoc
	if err := xml.Unmarshal([]byte(strings.Replace(text, `encoding="UTF-16"`, `encoding="UTF-8"`, 1)), &doc); err != nil {
		t.Fatalf("task XML does not parse: %v\n%s", err, text)
	}
	return doc
}

func onWindows(t *testing.T) {
	t.Helper()
	hostOS = "windows"
}

func freezeNow(t *testing.T) {
	t.Helper()
	now = func() time.Time { return time.Date(2026, 11, 16, 8, 15, 0, 0, time.Local) }
}

func TestSyncTaskRunsEveryTenMinutesWithoutADuration(t *testing.T) {
	sb := newSandbox(t)
	onWindows(t)
	freezeNow(t)

	sb.mustRun(t, "install", "runner=t3")

	doc := parseTaskDoc(t, sb.tasks.documents[syncTask])
	jplan := filepath.Join(sb.home, "bin", "jplan"+exeSuffix())
	if doc.Actions.Exec.Command != "conhost.exe" || doc.Actions.Exec.Arguments != `--headless "`+jplan+`" sync` {
		t.Errorf("action = %+v", doc.Actions.Exec)
	}
	trigger := doc.Triggers.Time
	if trigger == nil || doc.Triggers.Calendar != nil || trigger.Repetition.Interval != "PT10M" || trigger.Repetition.Duration != "" || !trigger.Enabled || trigger.StartBoundary != "2026-11-16T08:15:00" {
		t.Errorf("trigger = %+v", trigger)
	}
	want := taskDoc{}
	want.Settings.MultipleInstancesPolicy, want.Settings.StartWhenAvailable, want.Settings.ExecutionTimeLimit, want.Settings.Enabled = "IgnoreNew", true, "PT5M", true
	if doc.Settings != want.Settings {
		t.Errorf("settings = %+v", doc.Settings)
	}
	if doc.Principals.Principal.LogonType != "InteractiveToken" || doc.Principals.Principal.RunLevel != "LeastPrivilege" {
		t.Errorf("principal = %+v", doc.Principals.Principal)
	}
}

func TestDailyTaskRunsOnWeekdaysAtTheGivenTime(t *testing.T) {
	sb := newSandbox(t)
	onWindows(t)
	freezeNow(t)

	out := sb.mustRun(t, "install", "runner=claude", "time=07:45")

	doc := parseTaskDoc(t, sb.tasks.documents[dailyTask])
	jplan := filepath.Join(sb.home, "bin", "jplan"+exeSuffix())
	if doc.Actions.Exec.Command != "conhost.exe" || doc.Actions.Exec.Arguments != `--headless "`+jplan+`" mayor run daily` {
		t.Errorf("action = %+v", doc.Actions.Exec)
	}
	trigger := doc.Triggers.Calendar
	if trigger == nil || doc.Triggers.Time != nil || trigger.StartBoundary != "2026-11-16T07:45:00" || !trigger.Enabled || trigger.ScheduleByWeek.WeeksInterval != 1 {
		t.Fatalf("trigger = %+v", trigger)
	}
	days := trigger.ScheduleByWeek.DaysOfWeek
	if days.Monday == nil || days.Tuesday == nil || days.Wednesday == nil || days.Thursday == nil || days.Friday == nil || days.Saturday != nil || days.Sunday != nil {
		t.Errorf("days = %+v", days)
	}
	if doc.Settings.ExecutionTimeLimit != "PT2H" || doc.Settings.MultipleInstancesPolicy != "IgnoreNew" || !doc.Settings.StartWhenAvailable || doc.Settings.DisallowStartIfOnBatteries || doc.Settings.StopIfGoingOnBatteries {
		t.Errorf("settings = %+v", doc.Settings)
	}
	for _, want := range []string{"task jmayor-sync runs: conhost.exe --headless", "task jmayor-daily schedule: Monday to Friday 07:45", "registered jmayor-sync (every 10 minutes)", "registered jmayor-daily"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if regexp.MustCompile(`runs: conhost\.exe --headless "[^"]*jmayor`).MatchString(out) {
		t.Errorf("the tasks must run jplan, never jmayor:\n%s", out)
	}
}

func TestDailyTaskDefaultsToHalfPastNine(t *testing.T) {
	sb := newSandbox(t)
	onWindows(t)

	out := sb.mustRun(t, "install", "runner=claude")

	if !strings.Contains(out, "task jmayor-daily schedule: Monday to Friday 09:30") || !strings.HasSuffix(parseTaskStart(t, sb.tasks.documents[dailyTask]), "T09:30:00") {
		t.Fatalf("daily task is not at 09:30:\n%s", out)
	}
}

func parseTaskStart(t *testing.T, text string) string {
	t.Helper()
	doc := parseTaskDoc(t, text)
	if doc.Triggers.Calendar == nil {
		t.Fatal("no calendar trigger")
	}
	return doc.Triggers.Calendar.StartBoundary
}

func TestTaskFilesAreDeletedAfterTheCall(t *testing.T) {
	sb := newSandbox(t)
	onWindows(t)

	sb.mustRun(t, "install", "runner=claude")

	if len(sb.tasks.files) != 2 {
		t.Fatalf("want two task files, got %v", sb.tasks.files)
	}
	for _, file := range sb.tasks.files {
		if pathExists(file) {
			t.Errorf("%s was left behind", file)
		}
	}
}

func TestT3RunnerUnregistersTheDailyTaskOnlyWhenItExists(t *testing.T) {
	sb := newSandbox(t)
	onWindows(t)

	sb.mustRun(t, "install", "runner=t3")
	if got := sb.tasks.callsTo("/Delete"); len(got) != 0 {
		t.Fatalf("nothing to delete, got %v", got)
	}

	sb.tasks.registered[dailyTask] = true
	out := sb.mustRun(t, "install", "runner=t3")
	if sb.tasks.registered[dailyTask] || !strings.Contains(out, "unregistered jmayor-daily") {
		t.Fatalf("the daily task must be gone:\n%s", out)
	}
	if got := sb.tasks.callsTo("/Delete"); len(got) != 1 || got[0] != "/Delete /TN jmayor-daily /F" {
		t.Fatalf("delete calls = %v", got)
	}
	if got := sb.tasks.callsTo("/Create"); len(got) != 2 {
		t.Fatalf("the t3 runner registers only the sync task, got %v", got)
	}
}

func TestScheduleOffAndDryRunMakeNoSchedulerCall(t *testing.T) {
	sb := newSandbox(t)
	onWindows(t)

	off := sb.mustRun(t, "install", "runner=claude", "schedule=off")
	dry := sb.mustRun(t, "install", "runner=claude", "dry-run")

	if len(sb.tasks.calls) != 0 {
		t.Fatalf("scheduler calls: %v", sb.tasks.calls)
	}
	if !strings.Contains(off, "skipped  scheduled tasks") {
		t.Errorf("schedule=off must say so:\n%s", off)
	}
	for _, want := range []string{"task jmayor-sync runs: conhost.exe --headless", "dry-run: would register scheduled task jmayor-daily"} {
		if !strings.Contains(dry, want) {
			t.Errorf("dry-run output lacks %q:\n%s", want, dry)
		}
	}
}

func TestDryRunMakesNoUnregisterCallEither(t *testing.T) {
	sb := newSandbox(t)
	onWindows(t)

	out := sb.mustRun(t, "install", "runner=t3", "dry-run")

	if len(sb.tasks.calls) != 0 || !strings.Contains(out, "would unregister scheduled task jmayor-daily") {
		t.Fatalf("calls %v\n%s", sb.tasks.calls, out)
	}
}

func TestAFailedTaskRegistrationNamesTheTask(t *testing.T) {
	sb := newSandbox(t)
	onWindows(t)
	sb.tasks.failCreate = errors.New("schtasks.exe: access denied")

	_, err := sb.run("install", "runner=t3")

	if err == nil || !strings.Contains(err.Error(), "jmayor-sync") || !strings.Contains(err.Error(), "access denied") {
		t.Fatalf("got %v", err)
	}
}

func TestTaskDocumentEscapesTheCommandLine(t *testing.T) {
	def := taskDefinition{command: "conhost.exe", arguments: `--headless "C:\a & b\<x>.exe" sync`, trigger: taskTrigger{start: time.Now(), interval: "PT10M"}, limit: "PT5M"}

	text, err := def.document()
	if err != nil {
		t.Fatal(err)
	}

	if got := parseTaskDoc(t, text).Actions.Exec.Arguments; got != def.arguments {
		t.Fatalf("arguments came back as %q", got)
	}
}

func TestNonWindowsHostsPrintCrontabLinesAndRegisterNothing(t *testing.T) {
	sb := newSandbox(t)
	hostOS = "linux"

	claude := sb.mustRun(t, "install", "runner=claude", "time=07:05")
	t3 := sb.mustRun(t, "install", "runner=t3")

	for _, want := range []string{"add to your crontab:", "*/10 * * * * $HOME/.claude/bin/jplan sync", "5 7 * * 1-5 $HOME/.claude/bin/jplan mayor run daily"} {
		if !strings.Contains(claude, want) {
			t.Errorf("claude output lacks %q:\n%s", want, claude)
		}
	}
	if strings.Contains(t3, "mayor run daily") || !strings.Contains(t3, "jplan sync") {
		t.Errorf("t3 output must hold only the sync line:\n%s", t3)
	}
	if len(sb.tasks.calls) != 0 {
		t.Errorf("scheduler calls: %v", sb.tasks.calls)
	}
}

func TestSchtasksAcceptsTheTaskXML(t *testing.T) {
	if runtime.GOOS != "windows" || os.Getenv("JMAYOR_SCHTASKS_TEST") != "1" {
		t.Skip("set JMAYOR_SCHTASKS_TEST=1 on Windows to register and delete one disabled task")
	}
	name := "jmayor-selftest-" + randomToken()
	t.Cleanup(func() {
		out, err := runSchtasks("/Delete", "/TN", name, "/F")
		t.Logf("schtasks /Delete /TN %s /F -> err=%v out=%q", name, err, out)
	})
	def := taskDefinition{command: "cmd.exe", arguments: "/c exit 0", trigger: taskTrigger{start: time.Now().Add(24 * time.Hour), interval: "PT10M", disabled: true}, limit: "PT5M"}

	if err := createTask(name, def); err != nil {
		t.Fatal(err)
	}
	out, err := runSchtasks("/Query", "/TN", name, "/FO", "LIST", "/V")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("schtasks /Query /TN %s /FO LIST /V ->\n%s", name, out)
	if !strings.Contains(string(out), name) {
		t.Fatalf("the query does not show the task:\n%s", out)
	}
}

func (sb sandbox) editConfig(t *testing.T, edit func(map[string]any)) {
	t.Helper()
	cfg := map[string]any{}
	readInto(t, sb.configPath(), &cfg)
	edit(cfg)
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sb.configPath(), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStatusReportsConfigRunnerHooksAndGuardWithoutBinaries(t *testing.T) {
	sb := newSandbox(t)
	sb.mustRun(t, "install", "runner=claude", "schedule=off")
	sb.editConfig(t, func(cfg map[string]any) { cfg["enabled"] = true })
	if err := os.RemoveAll(filepath.Join(sb.home, "bin")); err != nil {
		t.Fatal(err)
	}

	out := sb.mustRun(t, "status")

	for _, want := range []string{
		"config: " + sb.configPath() + " enabled=True link=True", "runner: claude",
		"hook SessionStart: registered", "hook Stop: registered", "guard file: present",
		"last sync: never", "last prune: never", "open inbox items: 0",
		"jplan knows hook: no",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
}

func TestStatusWithNothingInstalled(t *testing.T) {
	sb := newSandbox(t)

	out := sb.mustRun(t, "status")

	for _, want := range []string{"config: missing", "runner: n/a", "hook SessionStart: not registered", "hook Stop: not registered", "guard file: missing", "jplan knows hook: no"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
	if pathExists(sb.home) || pathExists(sb.root) {
		t.Error("status wrote something")
	}
}

func TestStatusReportsGuardMissingBeforeTheGuardActionForT3(t *testing.T) {
	sb := newSandbox(t)
	sb.mustRun(t, "install", "runner=t3", "schedule=off")
	if out := sb.mustRun(t, "status"); !strings.Contains(out, "guard file: missing") {
		t.Fatalf("before the guard action:\n%s", out)
	}
	sb.mustRun(t, "guard")
	if out := sb.mustRun(t, "status"); !strings.Contains(out, "guard file: present") {
		t.Fatalf("after the guard action:\n%s", out)
	}
}

func TestStatusMeasuresTheInstalledHookAndNoticesAStaleJplan(t *testing.T) {
	sb := newSandbox(t)
	sb.mustRun(t, "install", "runner=t3", "schedule=off")

	out := sb.mustRun(t, "status")
	if !regexp.MustCompile(`jplan hook p95 of 20 calls: \d+ ms`).MatchString(out) || !strings.Contains(out, "jplan knows hook: yes (session linking active)") || strings.Contains(out, "jmayor present") {
		t.Fatalf("status after install:\n%s", out)
	}

	stale := filepath.Join(sb.home, "bin", "jplan"+exeSuffix())
	if err := os.WriteFile(stale, []byte(readText(t, fakeProgram(t, false))), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, map[string]string{filepath.Join(sb.home, "bin", "jmayor"+exeSuffix()): "old"})
	out = sb.mustRun(t, "status")
	if !strings.Contains(out, "jplan knows hook: no (session linking inactive; rerun install)") || !strings.Contains(out, "jmayor present: yes") || strings.Contains(out, "p95 of 20 calls") {
		t.Fatalf("status with a stale jplan and a left-over jmayor:\n%s", out)
	}
}

func TestStatusReportsEachT3ProjectOkDuplicateOrFailed(t *testing.T) {
	sb := newSandbox(t)
	sb.mustRun(t, "install", "runner=t3", "schedule=off")
	sb.editConfig(t, func(cfg map[string]any) {
		cfg["t3Command"] = "fake-t3"
		cfg["t3Projects"] = []string{"a", "b", "c", "empty", "empty2", "bad", "garbled"}
	})
	failure := exitFailure(t)
	execCmd = func(dir string, timeout time.Duration, name string, args ...string) ([]byte, error) {
		if name != "fake-t3" {
			return runCommand(dir, timeout, name, args...)
		}
		if strings.Join(args[:3], " ") != "thread list --project" || args[4] != "--json" {
			t.Errorf("unexpected t3 call %v", args)
		}
		switch args[3] {
		case "a":
			return []byte(`[{"threadId":"t1"},{"threadId":"t2"}]`), nil
		case "b":
			return []byte(`[{"threadId":"t2"},{"threadId":"t1"}]`), nil
		case "c":
			return []byte(`[{"threadId":"t9"}]`), nil
		case "empty", "empty2":
			return []byte(`[]`), nil
		case "garbled":
			return []byte(`not json`), nil
		}
		return []byte("No T3 project matches " + args[3] + "\nsecond line"), failure
	}

	out := sb.mustRun(t, "status")

	for _, want := range []string{
		"t3 project a: ok (2 threads)", "t3 project b: duplicate of a", "t3 project c: ok (1 threads)",
		"t3 project empty: ok (0 threads)", "t3 project empty2: ok (0 threads)",
		"t3 project bad: error: No T3 project matches bad\n", "t3 project garbled: error: invalid character",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
}

func TestStatusShowsTheTaskStateOnWindowsAndNotApplicableElsewhere(t *testing.T) {
	sb := newSandbox(t)
	onWindows(t)
	sb.tasks.registered[syncTask] = true

	out := sb.mustRun(t, "status")

	if !strings.Contains(out, "task jmayor-sync: Ready, last result 0") || !strings.Contains(out, "task jmayor-daily: not registered") {
		t.Fatalf("on Windows:\n%s", out)
	}
	if got := sb.tasks.callsTo("/Query"); len(got) != 2 || got[0] != "/Query /TN jmayor-sync /FO LIST /V" {
		t.Fatalf("queries = %v", got)
	}

	hostOS = "linux"
	if out := sb.mustRun(t, "status"); !strings.Contains(out, "task jmayor-sync: n/a") || !strings.Contains(out, "task jmayor-daily: n/a") {
		t.Fatalf("elsewhere:\n%s", out)
	}
}

func TestStatusReportsLastSyncPruneAndOpenInboxItems(t *testing.T) {
	sb := newSandbox(t)
	sb.mustRun(t, "install", "runner=t3", "schedule=off")
	state := `{"syncedAt": "2026-11-16T08:00:00+01:00", "lastPrune": "2026-11-10T08:00:00+01:00"}`
	inbox := `{"next": 4, "items": [{"id": 1, "state": "open"}, {"id": 2, "state": "accepted"}, {"id": 3, "state": "open"}]}`
	for name, text := range map[string]string{"state.json": state, "inbox.json": inbox} {
		if err := os.WriteFile(filepath.Join(sb.root, "_mayor", name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	out := sb.mustRun(t, "status")

	for _, want := range []string{"last sync: 2026-11-16T08:00:00+01:00", "last prune: 2026-11-10T08:00:00+01:00", "open inbox items: 2"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
}

func TestStatusFailsOnAConfigOrSettingsFileItCannotRead(t *testing.T) {
	sb := newSandbox(t)
	sb.mustRun(t, "install", "runner=t3", "schedule=off")
	if err := os.WriteFile(sb.configPath(), []byte(`{"enabled": `), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := sb.run("status"); err == nil || out != "home: "+sb.home+"\nroot: "+sb.root+"\n" {
		t.Fatalf("a broken config must fail before any output beyond home and root: %v %q", err, out)
	}
	if err := os.WriteFile(sb.configPath(), []byte(`{"enabled": false}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sb.writeSettings(t, `[]`)
	if _, err := sb.run("status"); err == nil {
		t.Fatal("a settings file that is not an object must fail")
	}
}

func failingQuery(sb sandbox, t *testing.T, message string) {
	t.Helper()
	exit := exitFailure(t)
	schtasks = func(args ...string) ([]byte, error) {
		if args[0] == "/Query" {
			return nil, fmt.Errorf("schtasks.exe: %w: %s", exit, message)
		}
		return sb.tasks.run(args...)
	}
}

func TestInstallStopsAndNamesTheTaskWhenTheQueryFailsForAnotherReason(t *testing.T) {
	sb := newSandbox(t)
	onWindows(t)
	failingQuery(sb, t, "ERROR: Access is denied.")

	_, err := sb.run("install", "runner=t3")

	if err == nil || !strings.Contains(err.Error(), dailyTask) || !strings.Contains(err.Error(), "Access is denied") {
		t.Fatalf("want an error naming %s and the cause, got %v", dailyTask, err)
	}
}

func TestMissingTaskIsRecognisedWhateverTheCase(t *testing.T) {
	sb := newSandbox(t)
	onWindows(t)
	failingQuery(sb, t, "ERROR: The system CANNOT FIND the file specified.")

	exists, err := taskExists(syncTask)

	if exists || err != nil {
		t.Fatalf("exists = %v, err = %v", exists, err)
	}
}

func TestStatusPrintsTheFirstLineOfAQueryFailure(t *testing.T) {
	sb := newSandbox(t)
	onWindows(t)
	failingQuery(sb, t, "ERROR: Access is denied.")

	out := sb.mustRun(t, "status")

	if !strings.Contains(out, "task jmayor-sync: error: schtasks.exe: ") || !strings.Contains(out, "Access is denied") || strings.Contains(out, "task jmayor-sync: not registered") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestStatusTaskLineSurvivesALocalisedQuery(t *testing.T) {
	sb := newSandbox(t)
	onWindows(t)
	schtasks = func(...string) ([]byte, error) { return []byte("Tillstand: Klar\r\n"), nil }

	if out := sb.mustRun(t, "status"); !strings.Contains(out, "task jmayor-sync: registered") {
		t.Fatalf("output:\n%s", out)
	}
}

func makeLink(t *testing.T, link, target string) {
	t.Helper()
	if os.Symlink(target, link) == nil {
		return
	}
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Skipf("cannot create a link: %v %s", err, out)
		}
		return
	}
	t.Skip("cannot create a link here")
}

func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			files[path] = "<link>"
			return nil
		}
		if d.IsDir() {
			files[path] = "<dir>"
			return nil
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func writeFiles(t *testing.T, files map[string]string) {
	t.Helper()
	for path, text := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func lastLines(text string, n int) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	return lines[len(lines)-n:]
}

func TestRemoveStripsTheMayorEntriesAndKeepsEverythingElse(t *testing.T) {
	sb := newSandbox(t)
	oldJplan := `\"` + strings.ReplaceAll(sb.home, `\`, `/`) + `/bin/jplan\" hook`
	sb.writeSettings(t, settingsWithExistingEvents(oldJplan))
	sb.mustRun(t, "install", "runner=t3")

	sb.mustRun(t, "remove")

	hooks := readSettingsView(t, sb.settingsPath()).Hooks
	if got := commandsOf(hooks["SessionStart"]); len(got) != 1 || got[0] != "other-start" {
		t.Errorf("SessionStart = %v", got)
	}
	if got := commandsOf(hooks["Stop"]); len(got) != 1 || got[0] != "other-stop" {
		t.Errorf("Stop = %v", got)
	}
	if got := commandsOf(hooks["PreToolUse"]); len(got) != 2 {
		t.Errorf("PreToolUse = %v", got)
	}
	if keys := topLevelKeys(t, readText(t, sb.settingsPath())); strings.Join(keys, ",") != "permissions,hooks,enabledPlugins,statusLine,env" {
		t.Errorf("keys = %v", keys)
	}
}

func TestInstallThenRemoveRestoresTheOriginalSettingsFile(t *testing.T) {
	sb := newSandbox(t)
	sb.writeSettings(t, userSettingsFixture)
	sb.mustRun(t, "install", "runner=claude")
	installed := readText(t, sb.settingsPath())

	sb.mustRun(t, "remove")

	if got := readText(t, sb.settingsPath()); got != userSettingsFixture {
		t.Fatalf("remove did not restore the file:\n%s", got)
	}
	backups, _ := filepath.Glob(filepath.Join(sb.home, "backups", "jmayor", "settings.json.*"))
	found := false
	for _, backup := range backups {
		found = found || readText(t, backup) == installed
	}
	if len(backups) != 2 || !found {
		t.Fatalf("remove must back up the installed file first, backups: %v", backups)
	}
}

func TestInstallThenRemoveRestoresACrlfFileWithABomByteForByte(t *testing.T) {
	sb := newSandbox(t)
	original := string(utf8BOM) + strings.ReplaceAll(userSettingsFixture, "\n", "\r\n")
	sb.writeSettings(t, original)

	sb.mustRun(t, "install", "runner=claude")
	installed := readText(t, sb.settingsPath())
	sb.mustRun(t, "remove")

	if !strings.HasPrefix(installed, string(utf8BOM)) || strings.Contains(strings.ReplaceAll(installed, "\r\n", ""), "\n") {
		t.Errorf("install must keep the BOM and CRLF line endings:\n%q", installed)
	}
	if got := readText(t, sb.settingsPath()); got != original {
		t.Fatalf("remove did not restore the original bytes:\n%q", got)
	}
}

func TestInstallKeepsCrlfAndAddsNoBomToAFileWithout(t *testing.T) {
	sb := newSandbox(t)
	sb.writeSettings(t, strings.ReplaceAll(userSettingsFixture, "\n", "\r\n"))

	sb.mustRun(t, "install", "runner=t3")

	installed := readText(t, sb.settingsPath())
	if strings.HasPrefix(installed, string(utf8BOM)) || strings.Contains(strings.ReplaceAll(installed, "\r\n", ""), "\n") {
		t.Fatalf("want CRLF throughout and no BOM:\n%q", installed)
	}
}

func TestRemoveLeavesAnUnrelatedEmptyEventArrayAlone(t *testing.T) {
	sb := newSandbox(t)
	sb.writeSettings(t, `{"hooks": {"SessionStart": [{"hooks": [{"type": "command", "command": "`+sb.hookCommand()+`"}]}], "Stop": []}}`)

	sb.mustRun(t, "remove")

	got := readText(t, sb.settingsPath())
	if !strings.Contains(got, `"Stop": []`) || strings.Contains(got, "SessionStart") {
		t.Fatalf("only the Mayor entry may go, the empty Stop array stays:\n%s", got)
	}
}

func TestInstallAndRemoveEditTheTargetOfASymlinkedSettingsFile(t *testing.T) {
	sb := newSandbox(t)
	target := sb.path("dotfiles", "settings.json")
	writeFiles(t, map[string]string{target: userSettingsFixture})
	if err := os.MkdirAll(sb.home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, sb.settingsPath()); err != nil {
		t.Skipf("cannot create a symlink: %v", err)
	}

	sb.mustRun(t, "install", "runner=t3")

	if info, err := os.Lstat(sb.settingsPath()); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("settings.json must stay a link: %v %v", info, err)
	}
	if !strings.Contains(readText(t, target), sb.hookCommand()) {
		t.Fatal("the link target did not get the hooks")
	}
	sb.mustRun(t, "remove")
	if got := readText(t, target); got != userSettingsFixture {
		t.Fatalf("remove did not restore the link target:\n%s", got)
	}
}

func TestAtomicWriteKeepsTheModeOfTheFileItReplaces(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no file modes to keep")
	}
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := writeFileAtomic(path, []byte("{\"a\": 1}")); err != nil {
		t.Fatal(err)
	}

	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, err = %v", info.Mode(), err)
	}
}

func TestStaleBinaryCleanupDeletesOnlyOurLeftovers(t *testing.T) {
	dir := t.TempDir()
	ours := []string{"jmayor.exe.old", "jplan.exe.old", "jmayor.old", "jplan.old", "jmayor.exe.new", "jplan.exe.new", "jmayor.new", "jplan.new"}
	theirs := []string{"other-tool.exe.old", "notes.old", "other.new", "jmayor.exe", "jplan.exe", "jmayor.exe.bak"}
	for _, name := range append(append([]string{}, ours...), theirs...) {
		writeFiles(t, map[string]string{filepath.Join(dir, name): name})
	}

	removeStaleBinaries(dir)

	for _, name := range ours {
		if pathExists(filepath.Join(dir, name)) {
			t.Errorf("%s was not deleted", name)
		}
	}
	for _, name := range theirs {
		if !pathExists(filepath.Join(dir, name)) {
			t.Errorf("%s must stay", name)
		}
	}
}

func TestRemoveDropsTheHooksKeyOfAFileInstallCreated(t *testing.T) {
	sb := newSandbox(t)
	sb.mustRun(t, "install", "runner=t3")

	sb.mustRun(t, "remove")

	if keys := topLevelKeys(t, readText(t, sb.settingsPath())); len(keys) != 0 {
		t.Fatalf("keys = %v", keys)
	}
}

func TestRemoveLeavesASettingsFileWithoutMayorEntriesByteForByte(t *testing.T) {
	sb := newSandbox(t)
	original := "{\n    \"model\":   \"sonnet\",\n    \"hooks\": {\"Stop\": [{\"hooks\": [{\"type\": \"command\", \"command\": \"other-stop\"}]}]}\n}"
	sb.writeSettings(t, original)

	out := sb.mustRun(t, "remove")

	if readText(t, sb.settingsPath()) != original || pathExists(filepath.Join(sb.home, "backups")) {
		t.Fatal("a file without Mayor entries must stay as it was, without a backup")
	}
	if !strings.Contains(out, "no Mayor hook entries") {
		t.Errorf("output:\n%s", out)
	}
}

func TestRemoveDeletesWhatInstallCreatedAndKeepsTheData(t *testing.T) {
	sb := newSandbox(t)
	sb.mustRun(t, "install", "runner=claude")
	sb.editConfig(t, func(cfg map[string]any) { cfg["enabled"] = true })
	stateFile := filepath.Join(sb.home, "state", "jmayor", "sessions", "x.json")
	board := filepath.Join(sb.root, "BOARD.md")
	writeFiles(t, map[string]string{stateFile: "{}", board: "# board"})

	out := sb.mustRun(t, "remove")

	for _, gone := range []string{sb.guardPath(), filepath.Join(sb.home, "mayor"), filepath.Join(sb.home, "bin", "jmayor"+exeSuffix()), board} {
		if pathExists(gone) {
			t.Errorf("%s was not deleted", gone)
		}
	}
	for _, kept := range []string{stateFile, sb.configPath(), filepath.Join(sb.home, "bin", "jplan"+exeSuffix())} {
		if !pathExists(kept) {
			t.Errorf("%s must stay", kept)
		}
	}
	var cfg mayorConfig
	readInto(t, sb.configPath(), &cfg)
	if cfg.Enabled {
		t.Error("remove must set enabled to false")
	}
	notice := lastLines(out, 3)
	for _, line := range notice {
		if !strings.HasPrefix(line, "!! ") {
			t.Errorf("notice line %q is not marked", line)
		}
	}
	if joined := strings.Join(notice, " "); !strings.Contains(joined, "MANUAL STEP") || !strings.Contains(joined, "jmayor: daily") {
		t.Errorf("notice = %v", notice)
	}
}

func TestRemoveTwiceIsHarmless(t *testing.T) {
	sb := newSandbox(t)
	sb.mustRun(t, "install", "runner=claude")
	sb.mustRun(t, "remove")
	sb.mustRun(t, "remove")
}

func TestRemoveWithNothingInstalledCreatesNothing(t *testing.T) {
	sb := newSandbox(t)

	out := sb.mustRun(t, "remove", "purge")

	if pathExists(sb.home) || pathExists(sb.root) || !strings.Contains(out, "MANUAL STEP") {
		t.Fatalf("home %v root %v\n%s", pathExists(sb.home), pathExists(sb.root), out)
	}
}

func TestRemoveRestoresTheBackedUpJplanAndLeavesAnUnbackedOneInPlace(t *testing.T) {
	sb := newSandbox(t)
	installed := filepath.Join(sb.home, "bin", "jplan"+exeSuffix())
	backup := filepath.Join(sb.home, "backups", "jmayor", "jplan"+exeSuffix())
	old := readText(t, fakeProgram(t, false))
	writeFiles(t, map[string]string{installed: old})
	sb.mustRun(t, "install", "runner=t3")

	out := sb.mustRun(t, "remove")

	if readText(t, installed) != old || pathExists(backup) || !strings.Contains(out, "restored the previous jplan") {
		t.Fatalf("the old jplan must come back and its backup go:\n%s", out)
	}

	other := newSandbox(t)
	other.mustRun(t, "install", "runner=t3")
	other.mustRun(t, "remove")
	if !pathExists(filepath.Join(other.home, "bin", "jplan"+exeSuffix())) {
		t.Fatal("a jplan that was never backed up must stay in place")
	}
}

func TestPurgeDeletesOnlyTheStateFolderAndTheMayorRoot(t *testing.T) {
	sb := newSandbox(t)
	sb.mustRun(t, "install", "runner=t3")
	keep := map[string]string{
		filepath.Join(sb.home, "state", "other", "keep.txt"):   "keep",
		filepath.Join(sb.root, "project", "task", "task.json"): "{}",
		filepath.Join(sb.root, "IDEAS.md"):                     "ideas",
	}
	writeFiles(t, keep)
	gone := map[string]string{
		filepath.Join(sb.home, "state", "jmayor", "sessions", "x.json"): "{}",
		filepath.Join(sb.root, "_mayor", "inbox.json"):                  "{}",
		filepath.Join(sb.root, "BOARD.md"):                              "# board",
	}
	writeFiles(t, gone)

	out := sb.mustRun(t, "remove", "purge")

	for path := range gone {
		if pathExists(path) {
			t.Errorf("%s was not purged", path)
		}
	}
	for _, path := range []string{filepath.Join(sb.home, "state", "jmayor"), filepath.Join(sb.root, "_mayor")} {
		if pathExists(path) {
			t.Errorf("%s was not purged", path)
		}
	}
	for path, text := range keep {
		if readText(t, path) != text {
			t.Errorf("%s changed", path)
		}
	}
	if last := lastLines(out, 1)[0]; !strings.HasPrefix(last, "!! ") || !strings.Contains(last, "jmayor: daily") {
		t.Errorf("a purge must still end with the T3 notice, got %q", last)
	}
}

func TestEverySetupActionPrintsTheResolvedHomeAndRootFirst(t *testing.T) {
	for _, args := range [][]string{{"install", "runner=t3", "schedule=off"}, {"guard"}, {"status"}, {"remove", "schedule=off"}, {"remove", "purge", "dry-run"}} {
		sb := newSandbox(t)

		out := sb.mustRun(t, args...)

		lines := strings.Split(out, "\n")
		if lines[0] != "home: "+sb.home || lines[1] != "root: "+sb.root {
			t.Errorf("%v: first lines are %q", args, lines[:2])
		}
	}
}

func TestPurgeLeavesTheRootAloneWhenItHoldsNoMayorConfig(t *testing.T) {
	sb := newSandbox(t)
	kept := map[string]string{
		filepath.Join(sb.root, "_mayor", "notes.txt"):  "keep",
		filepath.Join(sb.root, "BOARD.md"):             "# board",
		filepath.Join(sb.root, "project", "task.json"): "{}",
	}
	writeFiles(t, kept)
	stateFile := filepath.Join(sb.home, "state", "jmayor", "sessions", "x.json")
	writeFiles(t, map[string]string{stateFile: "{}"})

	out := sb.mustRun(t, "remove", "purge")

	for path, text := range kept {
		if readText(t, path) != text {
			t.Errorf("%s changed", path)
		}
	}
	if pathExists(stateFile) {
		t.Error("the session records under home must still be purged")
	}
	if !strings.Contains(out, "nothing of the Mayor under "+sb.root) {
		t.Errorf("output lacks the explanation:\n%s", out)
	}
}

func TestPurgeRefusesAFolderThatResolvesOutsideHomeAndChangesNothing(t *testing.T) {
	sb := newSandbox(t)
	sb.writeSettings(t, userSettingsFixture)
	sb.mustRun(t, "install", "runner=claude")
	outside := sb.path("outside")
	writeFiles(t, map[string]string{filepath.Join(outside, "jmayor", "keep.txt"): "keep"})
	makeLink(t, filepath.Join(sb.home, "state"), outside)
	before := snapshot(t, sb.dir)

	_, err := sb.run("remove", "purge")

	if err == nil || !strings.Contains(err.Error(), "refusing to purge") {
		t.Fatalf("want a refusal, got %v", err)
	}
	if after := snapshot(t, sb.dir); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatal("a refused purge changed the machine")
	}
	if readText(t, filepath.Join(outside, "jmayor", "keep.txt")) != "keep" {
		t.Fatal("the folder outside home was touched")
	}
}

func TestPurgeRemovesALinkWithoutFollowingIt(t *testing.T) {
	sb := newSandbox(t)
	outside := sb.path("outside")
	sentinel := filepath.Join(outside, "keep.txt")
	writeFiles(t, map[string]string{sentinel: "keep", filepath.Join(outside, "config.json"): "{}", filepath.Join(sb.root, "other.txt"): "other"})
	makeLink(t, filepath.Join(sb.root, "_mayor"), outside)

	sb.mustRun(t, "remove", "purge")

	if _, err := os.Lstat(filepath.Join(sb.root, "_mayor")); err == nil {
		t.Error("the link was not removed")
	}
	if readText(t, sentinel) != "keep" || readText(t, filepath.Join(sb.root, "other.txt")) != "other" {
		t.Fatal("the purge walked through the link")
	}
}

func TestRemoveDryRunChangesNothingAndStillPrintsTheNotice(t *testing.T) {
	sb := newSandbox(t)
	onWindows(t)
	sb.writeSettings(t, userSettingsFixture)
	sb.mustRun(t, "install", "runner=claude")
	writeFiles(t, map[string]string{filepath.Join(sb.home, "state", "jmayor", "s.json"): "{}", filepath.Join(sb.root, "BOARD.md"): "b"})
	before, calls := snapshot(t, sb.dir), len(sb.tasks.calls)

	out := sb.mustRun(t, "remove", "purge", "dry-run")

	if after := snapshot(t, sb.dir); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatal("dry-run changed files")
	}
	if len(sb.tasks.calls) != calls {
		t.Fatalf("dry-run called the scheduler: %v", sb.tasks.calls[calls:])
	}
	for _, want := range []string{"dry-run: would delete " + sb.guardPath(), "dry-run: would remove the Mayor hook entries", "dry-run: would set enabled to false", "MANUAL STEP"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestRemoveUnregistersTheTasksThatExistAndScheduleOffSkipsThem(t *testing.T) {
	sb := newSandbox(t)
	onWindows(t)
	sb.tasks.registered[syncTask] = true

	out := sb.mustRun(t, "remove")

	if sb.tasks.registered[syncTask] || !strings.Contains(out, "unregistered jmayor-sync") || strings.Contains(out, "unregistered jmayor-daily") {
		t.Fatalf("output:\n%s", out)
	}
	if got := sb.tasks.callsTo("/Delete"); len(got) != 1 {
		t.Fatalf("deletes = %v", got)
	}

	sb.tasks.registered[syncTask] = true
	calls := len(sb.tasks.calls)
	off := sb.mustRun(t, "remove", "schedule=off")
	if len(sb.tasks.calls) != calls || !strings.Contains(off, "skipped  scheduled tasks") {
		t.Fatalf("schedule=off still called the scheduler:\n%s", off)
	}
}

func TestRemoveRenamesTheRunningJmayorOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows cannot delete a running program")
	}
	sb := newSandbox(t)
	sb.mustRun(t, "install", "runner=t3")
	running := filepath.Join(sb.home, "bin", "jmayor.exe")
	writeFiles(t, map[string]string{running: readText(t, fakeProgram(t, true))})
	stop := keepRunning(t, running)
	executablePath = func() (string, error) { return running, nil }

	out := sb.mustRun(t, "remove")

	if pathExists(running) || !pathExists(running+".old") || !strings.Contains(out, "in use and cannot be deleted") {
		t.Fatalf("output:\n%s", out)
	}
	stop()
	executablePath = func() (string, error) { return fakeProgram(t, true), nil }
	sb.mustRun(t, "remove")
	if pathExists(running + ".old") {
		t.Fatal("the next run must delete jmayor.exe.old")
	}
}

func TestRemoveFinishesEverythingElseWhenJmayorIsInUse(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows cannot delete a program in use")
	}
	sb := newSandbox(t)
	sb.writeSettings(t, userSettingsFixture)
	sb.mustRun(t, "install", "runner=claude")
	sb.editConfig(t, func(cfg map[string]any) { cfg["enabled"] = true })
	board := filepath.Join(sb.root, "BOARD.md")
	writeFiles(t, map[string]string{board: "# board"})
	inUse := filepath.Join(sb.home, "bin", "jmayor.exe")
	writeFiles(t, map[string]string{inUse: readText(t, fakeProgram(t, true))})
	keepRunning(t, inUse)

	out, err := sb.run("remove")

	if err != nil {
		t.Fatalf("remove must exit 0 when jmayor.exe is in use: %v\n%s", err, out)
	}
	if pathExists(inUse) || !pathExists(inUse+".old") || !strings.Contains(out, "in use") {
		t.Fatalf("jmayor.exe must be renamed to .old with a line saying so:\n%s", out)
	}
	for _, gone := range []string{board, sb.guardPath(), filepath.Join(sb.home, "mayor")} {
		if pathExists(gone) {
			t.Errorf("%s was not deleted", gone)
		}
	}
	var cfg mayorConfig
	readInto(t, sb.configPath(), &cfg)
	if cfg.Enabled {
		t.Error("enabled must be false")
	}
	if got := readText(t, sb.settingsPath()); got != userSettingsFixture {
		t.Errorf("the hooks were not removed:\n%s", got)
	}
}

func TestRemoveRefusesAnUnreadableSettingsFileBeforeAnyChange(t *testing.T) {
	sb := newSandbox(t)
	sb.mustRun(t, "install", "runner=claude")
	sb.writeSettings(t, `[]`)
	before := snapshot(t, sb.dir)

	if _, err := sb.run("remove", "purge"); err == nil {
		t.Fatal("remove must fail")
	}
	if after := snapshot(t, sb.dir); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatal("a refused remove changed the machine")
	}
}
