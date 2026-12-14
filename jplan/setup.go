package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

const setupUsage = `usage:
  jplan setup install [runner=t3|claude] [time=HH:MM] [home=<dir>] [root=<dir>] [schedule=off] [dry-run]
  jplan setup guard   [home=<dir>] [root=<dir>]
  jplan setup status  [home=<dir>] [root=<dir>]
  jplan setup remove  [purge] [home=<dir>] [root=<dir>] [schedule=off] [dry-run]`

var (
	executablePath = os.Executable
	homePattern    = regexp.MustCompile(`^[A-Za-z0-9:/\\._-]+$`)
	dailyTimeForm  = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)
)

type setupAction struct {
	keys  []string
	flags []string
	run   func(*setup) error
}

var setupActions = map[string]setupAction{
	"install": {keys: []string{"runner", "time", "home", "root", "schedule"}, flags: []string{"dry-run"}, run: (*setup).install},
	"guard":   {keys: []string{"home", "root"}, run: (*setup).guard},
	"status":  {keys: []string{"home", "root"}, run: (*setup).status},
	"remove":  {keys: []string{"home", "root", "schedule"}, flags: []string{"purge", "dry-run"}, run: (*setup).remove},
}

type setup struct {
	out         io.Writer
	dry         bool
	purge       bool
	scheduleOff bool
	runner      string
	dailyTime   string
	homeGiven   bool
	rootGiven   bool
	home        string
	root        string
	bin         string
	jmayor      string
	jplan       string
	backups     string
	mayorHome   string
	mayorRoot   string
	configPath  string
	guardFile   string
	settings    string

	hookCommand string
}

func cmdSetup(root string, pos []string, kv map[string]string, out io.Writer) error {
	if len(pos) == 0 {
		return errors.New(setupUsage)
	}
	action, ok := setupActions[pos[0]]
	if !ok {
		return fmt.Errorf("setup %q is not an action\n%s", pos[0], setupUsage)
	}
	for key := range kv {
		if !contains(action.keys, key) {
			return fmt.Errorf("setup %s does not take %s=", pos[0], key)
		}
	}
	for _, flag := range pos[1:] {
		if !contains(action.flags, flag) {
			return fmt.Errorf("setup %s does not take %q", pos[0], flag)
		}
	}
	s, err := newSetup(root, kv, pos[1:], out)
	if err != nil {
		return err
	}
	s.say("home: %s", s.home)
	s.say("root: %s", s.root)
	return action.run(s)
}

func newSetup(root string, kv map[string]string, flags []string, out io.Writer) (*setup, error) {
	home, homeGiven, err := pathArg(kv, "home", claudeDir())
	if err != nil {
		return nil, err
	}
	planningRoot, rootGiven, err := pathArg(kv, "root", root)
	if err != nil {
		return nil, err
	}
	s := &setup{out: out, dry: contains(flags, "dry-run"), purge: contains(flags, "purge"), homeGiven: homeGiven, rootGiven: rootGiven, home: home, root: planningRoot, dailyTime: "09:30"}
	if v, ok := kv["time"]; ok {
		if !dailyTimeForm.MatchString(v) {
			return nil, fmt.Errorf("time=%q is not HH:MM", v)
		}
		s.dailyTime = v
	}
	if v, ok := kv["schedule"]; ok {
		if v != "off" {
			return nil, fmt.Errorf("schedule=%q; the only value is off", v)
		}
		s.scheduleOff = true
	}
	if v, ok := kv["runner"]; ok {
		if v != "t3" && v != "claude" {
			return nil, fmt.Errorf("runner=%q; use t3 or claude", v)
		}
		s.runner = v
	}
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	s.bin = filepath.Join(home, "bin")
	s.jmayor = filepath.Join(s.bin, "jmayor"+suffix)
	s.jplan = filepath.Join(s.bin, "jplan"+suffix)
	s.backups = filepath.Join(home, "backups", "jmayor")
	s.mayorHome = filepath.Join(home, "mayor")
	if s.settings, err = resolveSymlink(filepath.Join(home, "settings.json")); err != nil {
		return nil, err
	}
	s.mayorRoot = filepath.Join(planningRoot, "_mayor")
	s.configPath = filepath.Join(s.mayorRoot, "config.json")
	s.guardFile = filepath.Join(s.mayorRoot, "run", ".claude", "settings.json")
	s.hookCommand = forwardSlashes(home) + "/bin/jplan" + suffix + " hook"
	return s, nil
}

func pathArg(kv map[string]string, key, fallback string) (path string, given bool, err error) {
	path = fallback
	if v, ok := kv[key]; ok {
		if v == "" {
			return "", false, fmt.Errorf("%s= is empty", key)
		}
		path, given = v, true
	}
	path, err = filepath.Abs(path)
	return path, given, err
}

func resolveSymlink(path string) (string, error) {
	if info, err := os.Lstat(path); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		return path, nil
	}
	return filepath.EvalSymlinks(path)
}

func forwardSlashes(path string) string { return strings.ReplaceAll(path, `\`, "/") }

func (s *setup) step(text string) { fmt.Fprintln(s.out, "==", text) }

func (s *setup) say(format string, args ...any) { fmt.Fprintf(s.out, format+"\n", args...) }

func (s *setup) do(what string, change func() error) error {
	if s.dry {
		s.say("dry-run: would %s", what)
		return nil
	}
	return change()
}

func (s *setup) checkHome() error {
	if homePattern.MatchString(s.home) {
		return nil
	}
	return fmt.Errorf("home %q holds a character other than letters, digits and : / \\ . _ -, so the hook command cannot be registered unquoted; use a path made only of those characters; nothing was changed", s.home)
}

func (s *setup) install() error {
	if err := s.checkHome(); err != nil {
		return err
	}
	settings, err := readSettings(s.settings)
	if err != nil {
		return err
	}
	hooked, err := addMayorHooks(settings.obj, s.hookCommand)
	if err != nil {
		return err
	}
	config, runner, err := s.configForInstall()
	if err != nil {
		return err
	}
	var plugins []string
	if runner == "claude" {
		if plugins, err = enabledPlugins(settings.obj); err != nil {
			return err
		}
	}
	exe, err := executablePath()
	if err != nil {
		return fmt.Errorf("locate the running program: %w", err)
	}
	if err := s.checkSettingsWritable(); err != nil {
		return err
	}
	if err := s.installBinaries(exe); err != nil {
		return err
	}
	if err := s.installPrompts(); err != nil {
		return err
	}
	if err := s.installHooks(settings, hooked); err != nil {
		return err
	}
	if err := s.installConfig(config); err != nil {
		return err
	}
	if err := s.scheduleTasks(runner); err != nil {
		return err
	}
	if runner == "claude" {
		s.step("Guard")
		return s.writeGuard(plugins)
	}
	s.printT3Steps()
	return nil
}

func (s *setup) checkSettingsWritable() error {
	if s.dry || !pathExists(filepath.Dir(s.settings)) {
		return nil
	}
	probe := s.settings + ".jmayor-probe"
	if err := os.WriteFile(probe, nil, 0o600); err != nil {
		return fmt.Errorf("cannot write next to %s: %w; nothing was changed", s.settings, err)
	}
	if err := os.Remove(probe); err != nil {
		return fmt.Errorf("cannot delete %s: %w; nothing was changed", probe, err)
	}
	if !pathExists(s.settings) {
		return nil
	}
	f, err := os.OpenFile(s.settings, os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("cannot write %s: %w; nothing was changed", s.settings, err)
	}
	return f.Close()
}

func (s *setup) guard() error {
	if err := s.checkHome(); err != nil {
		return err
	}
	settings, err := readSettings(s.settings)
	if err != nil {
		return err
	}
	plugins, err := enabledPlugins(settings.obj)
	if err != nil {
		return err
	}
	s.step("Guard")
	return s.writeGuard(plugins)
}

type settingsFile struct {
	original []byte
	obj      orderedObject
	bom      bool
	crlf     bool
}

func (f settingsFile) encode(obj orderedObject) ([]byte, error) {
	data, err := obj.pretty()
	if err != nil {
		return nil, err
	}
	if f.crlf {
		data = bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n"))
	}
	if f.bom {
		data = append(append([]byte(nil), utf8BOM...), data...)
	}
	return data, nil
}

// A missing or blank file reads as an empty object; anything else must be a JSON object or nothing is touched.
func readSettings(path string) (settingsFile, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return settingsFile{obj: orderedObject{}}, nil
	}
	if err != nil {
		return settingsFile{}, err
	}
	text := bytes.TrimPrefix(data, utf8BOM)
	file := settingsFile{original: data, obj: orderedObject{}, bom: len(text) < len(data), crlf: bytes.Contains(text, []byte("\r\n"))}
	if len(bytes.TrimSpace(text)) == 0 {
		return file, nil
	}
	obj, err := parseOrdered(text)
	if err != nil {
		return settingsFile{}, fmt.Errorf("%s is not a JSON object (%w); nothing was changed", path, err)
	}
	file.obj = obj
	return file, nil
}

func enabledPlugins(settings orderedObject) ([]string, error) {
	raw, ok := settings.get("enabledPlugins")
	if !ok {
		return nil, nil
	}
	plugins, err := parseOrdered(raw)
	if err != nil {
		return nil, fmt.Errorf("enabledPlugins in settings.json: %w", err)
	}
	ids := make([]string, 0, len(plugins))
	for _, p := range plugins {
		ids = append(ids, p.key)
	}
	sort.Strings(ids)
	return ids, nil
}

func (s *setup) configForInstall() (orderedObject, string, error) {
	data, err := os.ReadFile(s.configPath)
	source := s.configPath
	if errors.Is(err, fs.ErrNotExist) {
		data, err = readAsset("config.template.json")
		source = "config.template.json"
	}
	if err != nil {
		return nil, "", err
	}
	config, err := parseOrdered(bytes.TrimPrefix(data, utf8BOM))
	if err != nil {
		return nil, "", fmt.Errorf("%s is not a JSON object (%w); nothing was changed", source, err)
	}
	if stringField(config, "orphanSince") == "" {
		if config, err = config.with("orphanSince", stamp()); err != nil {
			return nil, "", err
		}
	}
	runner := stringField(config, "runner")
	switch {
	case s.runner != "":
		runner = s.runner
	case runner == "t3" || runner == "claude":
		return config, runner, nil
	default:
		runner = mayorConfig{T3Command: orDefault(stringField(config, "t3Command"), "t3")}.runner()
	}
	config, err = config.with("runner", runner)
	return config, runner, err
}

func stringField(obj orderedObject, key string) string {
	raw, ok := obj.get(key)
	var v string
	if !ok || json.Unmarshal(raw, &v) != nil {
		return ""
	}
	return v
}

func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func (s *setup) installBinaries(exe string) error {
	s.step("jplan")
	if err := s.do(fmt.Sprintf("copy %s to %s", exe, s.jplan), func() error {
		removeStaleBinaries(s.bin)
		if err := os.MkdirAll(s.backups, 0o755); err != nil {
			return err
		}
		if err := os.MkdirAll(s.bin, 0o755); err != nil {
			return err
		}
		if err := s.backUpOldJplan(); err != nil {
			return err
		}
		if samePath(exe, s.jplan) {
			s.say("skipped  %s is the running program", s.jplan)
			return nil
		}
		if err := installFile(exe, s.jplan); err != nil {
			return err
		}
		s.say("installed %s", s.jplan)
		return nil
	}); err != nil {
		return err
	}
	if samePath(exe, s.jmayor) {
		return nil
	}
	return s.removeJmayor()
}

func (s *setup) backUpOldJplan() error {
	kept := filepath.Join(s.backups, filepath.Base(s.jplan))
	if !pathExists(s.jplan) || pathExists(kept) || knowsHook(s.jplan) {
		return nil
	}
	if err := installFile(s.jplan, kept); err != nil {
		return err
	}
	s.say("backed up %s to %s", s.jplan, kept)
	return nil
}

func knowsHook(binary string) bool {
	out, err := execCmd("", 0, binary, "hook")
	text := string(out)
	if err != nil {
		text += err.Error()
	}
	return !strings.Contains(text, "unknown command")
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func removeStaleBinaries(dir string) {
	for _, program := range []string{"jmayor.exe", "jplan.exe", "jmayor", "jplan"} {
		for _, suffix := range []string{".old", ".new"} {
			os.Remove(filepath.Join(dir, program+suffix))
		}
	}
}

// A running .exe cannot be overwritten on Windows but can be renamed, so the old file steps aside as .old.
func installFile(src, dst string) error {
	tmp := dst + ".new"
	if err := copyFile(src, tmp); err != nil {
		os.Remove(tmp)
		return err
	}
	err := os.Rename(tmp, dst)
	if err != nil && runtime.GOOS == "windows" {
		old := dst + ".old"
		os.Remove(old)
		if os.Rename(dst, old) == nil {
			if err = os.Rename(tmp, dst); err != nil {
				os.Rename(old, dst)
			}
		}
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func (s *setup) installPrompts() error {
	s.step("Mayor files")
	for _, name := range append([]string{"daily.md", "self-review.md"}, jobPrompts...) {
		data, err := readAsset(name)
		if err != nil {
			return err
		}
		target := filepath.Join(s.mayorHome, name)
		if err := s.do("write "+target, func() error {
			if err := writeFileAtomic(target, data); err != nil {
				return err
			}
			s.say("installed %s", target)
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *setup) installHooks(before settingsFile, after orderedObject) error {
	s.step("Hooks in settings.json")
	data, err := before.encode(after)
	if err != nil {
		return err
	}
	return s.do("register SessionStart and Stop hooks in "+s.settings, func() error {
		if err := s.backUpSettings(before, data); err != nil {
			return err
		}
		if err := writeFileAtomic(s.settings, data); err != nil {
			return err
		}
		s.say("registered SessionStart and Stop hooks")
		return nil
	})
}

// The copy is only made when the file is about to change, and never overwrites an earlier one.
func (s *setup) backUpSettings(before settingsFile, next []byte) error {
	if before.original == nil || bytes.Equal(before.original, next) {
		return nil
	}
	if err := os.MkdirAll(s.backups, 0o755); err != nil {
		return err
	}
	path := filepath.Join(s.backups, "settings.json."+now().Format("20060102T150405.000"))
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(before.original); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	s.say("backed up %s to %s", s.settings, path)
	return nil
}

func (s *setup) installConfig(config orderedObject) error {
	s.step("Config")
	data, err := config.pretty()
	if err != nil {
		return err
	}
	return s.do("create or update "+s.configPath, func() error {
		if err := os.MkdirAll(filepath.Join(s.mayorRoot, "run"), 0o755); err != nil {
			return err
		}
		if err := writeFileAtomic(s.configPath, data); err != nil {
			return err
		}
		s.say("config: %s (enabled stays false until you set it)", s.configPath)
		return nil
	})
}

type guardFile struct {
	Hooks          map[string][]hookEntry `json:"hooks"`
	EnabledPlugins map[string]bool        `json:"enabledPlugins,omitempty"`
}

func (s *setup) writeGuard(plugins []string) error {
	template, err := readAsset("project-settings.json")
	if err != nil {
		return err
	}
	var guard guardFile
	if err := json.Unmarshal(template, &guard); err != nil {
		return fmt.Errorf("project-settings.json: %w", err)
	}
	guard.Hooks["PreToolUse"][0].Hooks[0].Command = s.hookCommand
	if len(plugins) > 0 {
		guard.EnabledPlugins = map[string]bool{}
		for _, id := range plugins {
			guard.EnabledPlugins[id] = false
		}
	}
	data, err := marshalIndent(guard)
	if err != nil {
		return err
	}
	return s.do("write the guard file "+s.guardFile, func() error {
		if err := writeFileAtomic(s.guardFile, data); err != nil {
			return err
		}
		s.say("guard file: %s", s.guardFile)
		return nil
	})
}

func (s *setup) printT3Steps() {
	prompt := "Read " + forwardSlashes(s.home) + "/mayor/daily.md and follow it exactly."
	s.say(`Runner t3: set up the daily run in T3 Code once.
  1. Add this folder as a T3 project: %s
  2. Open one thread in it titled Mayor, with a Sonnet model and runtime mode approval-required, and pin it.
  3. Paste this into that thread:
       Call schedule_task with title "jmayor: daily", prompt "%s", schedule {type: "fixed_time", timeOfDay: "%s", weekdays: [1,2,3,4,5]}, bindToCurrentThread: true, freshSession: true.
  4. Run the guard, which must come after the schedule exists because it blocks the mcp tools:
       %s
  5. Set "enabled": true in %s`, filepath.Join(s.mayorRoot, "run"), prompt, s.dailyTime, s.guardCommand(), s.configPath)
}

func (s *setup) guardCommand() string {
	command := s.jplan + " setup guard"
	if s.homeGiven {
		command += " home=" + s.home
	}
	if s.rootGiven {
		command += " " + quoteIfSpaced("root="+s.root)
	}
	return command
}

func quoteIfSpaced(arg string) string {
	if strings.ContainsAny(arg, " \t") {
		return `"` + arg + `"`
	}
	return arg
}
