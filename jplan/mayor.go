package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

const mayorDisabled = "mayor disabled"

var (
	lockWait    = 5 * time.Second
	lockStale   = 120 * time.Second
	errLockBusy = errors.New("mayor lock is held by another jplan")
)

type mayorConfig struct {
	Enabled          bool     `json:"enabled"`
	Link             bool     `json:"link"`
	Runner           string   `json:"runner"`
	ClaudeCommand    string   `json:"claudeCommand"`
	T3Command        string   `json:"t3Command"`
	T3Projects       []string `json:"t3Projects"`
	OrphanSince      string   `json:"orphanSince"`
	OrphanIdleHours  int      `json:"orphanIdleHours"`
	MaxOrphansPerRun int      `json:"maxOrphansPerRun"`
	StallDays        int      `json:"stallDays"`
	RetentionDays    int      `json:"retentionDays"`
}

func defaultConfig() mayorConfig {
	return mayorConfig{Runner: "t3", ClaudeCommand: "claude", T3Command: "t3", OrphanIdleHours: 20, MaxOrphansPerRun: 10, StallDays: 3, RetentionDays: 30}
}

func mayorPath(root string, parts ...string) string {
	return filepath.Join(append([]string{root, "_mayor"}, parts...)...)
}

func mayorDir(root string) string { return mayorPath(root, "run") }

func defaultClaudeDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

func defaultStateDir() string { return filepath.Join(defaultClaudeDir(), "state", "jmayor") }

func runCommand(dir string, timeout time.Duration, name string, args ...string) ([]byte, error) {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return out, fmt.Errorf("%s timed out after %s: %w", name, timeout, context.DeadlineExceeded)
	}
	if err != nil {
		return out, fmt.Errorf("%s: %w: %s", name, err, capRunes(strings.TrimSpace(stderr.String()), 300))
	}
	return out, nil
}

// loadConfig treats an absent or unreadable file as disabled, so a broken config can never switch the Mayor on.
func loadConfig(root string) mayorConfig {
	cfg := defaultConfig()
	data, err := os.ReadFile(mayorPath(root, "config.json"))
	if err != nil {
		return cfg
	}
	if json.Unmarshal(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), &cfg) != nil {
		return defaultConfig()
	}
	for _, n := range []struct {
		v   *int
		def int
	}{{&cfg.OrphanIdleHours, 20}, {&cfg.MaxOrphansPerRun, 10}, {&cfg.StallDays, 3}, {&cfg.RetentionDays, 30}} {
		if *n.v <= 0 {
			*n.v = n.def
		}
	}
	if cfg.Runner != "claude" {
		cfg.Runner = "t3"
	}
	return cfg
}

// An unset or unreadable orphanSince means "now", so a half-written config never floods the board with the backlog.
func (c mayorConfig) orphanSince() time.Time {
	if t, ok := parseTime(c.OrphanSince); ok {
		return t
	}
	return now()
}

func parseTime(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, s)
	return t, err == nil
}

// readRuns skips lines that are not a run entry, so a damaged log never stops a command.
func readRuns(root string) []runInfo {
	data, err := os.ReadFile(mayorPath(root, "runs.log"))
	if err != nil {
		return nil
	}
	var runs []runInfo
	for _, line := range strings.Split(string(data), "\n") {
		var run runInfo
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &run) == nil && run.Type != "" {
			runs = append(runs, run)
		}
	}
	return runs
}

func acquireLock(root string, wait time.Duration) (release func(), err error) {
	if err := os.MkdirAll(mayorPath(root), 0o755); err != nil {
		return nil, err
	}
	path := mayorPath(root, ".lock")
	deadline := time.Now().Add(wait)
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			f.Close()
			return func() { os.Remove(path) }, nil
		}
		if !errors.Is(err, fs.ErrExist) && !errors.Is(err, fs.ErrPermission) {
			return nil, err
		}
		if info, statErr := os.Stat(path); statErr == nil && time.Since(info.ModTime()) > lockStale {
			os.Remove(path)
			continue
		}
		if !time.Now().Before(deadline) {
			return nil, errLockBusy
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func withLock(root string, fn func() error) error {
	release, err := acquireLock(root, lockWait)
	if err != nil {
		return err
	}
	defer release()
	return fn()
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(data, '\n'))
}

// readJSON returns an error wrapping fs.ErrNotExist when the file is absent.
func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func comparablePaths(a, b string) (string, string, bool) {
	pa, errA := filepath.Abs(a)
	pb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return "", "", false
	}
	if runtime.GOOS == "windows" {
		pa, pb = strings.ToLower(pa), strings.ToLower(pb)
	}
	return pa, pb, true
}

func samePath(a, b string) bool {
	pa, pb, ok := comparablePaths(a, b)
	return ok && pa == pb
}

func underDir(path, dir string) bool {
	p, d, ok := comparablePaths(path, dir)
	sep := string(filepath.Separator)
	return ok && (p == d || strings.HasPrefix(p, strings.TrimSuffix(d, sep)+sep))
}

func capRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func oneLine(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s))
}

func linkSession(root string, t task) {
	cfg := loadConfig(root)
	session := os.Getenv("CLAUDE_CODE_SESSION_ID")
	if !cfg.Enabled || !cfg.Link || session == "" {
		return
	}
	if cwd, err := os.Getwd(); err == nil && underDir(cwd, mayorDir(root)) {
		return
	}
	addUnique(t.m, "sessions", session)
	if thread := os.Getenv("T3CODE_THREAD_ID"); thread != "" {
		addUnique(t.m, "threads", thread)
	}
}

func addUnique(m map[string]any, key, value string) {
	list, _ := m[key].([]any)
	for _, v := range list {
		if v == value {
			return
		}
	}
	m[key] = append(list, value)
}

type inboxItem struct {
	ID      int    `json:"id"`
	Key     string `json:"key"`
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Detail  string `json:"detail"`
	Link    string `json:"link"`
	Source  string `json:"source"`
	State   string `json:"state"`
	Created string `json:"created"`
	Closed  string `json:"closed"`
	Note    string `json:"note"`
}

type inbox struct {
	Next  int         `json:"next"`
	Items []inboxItem `json:"items"`
}

func loadInbox(root string) (inbox, error) {
	ib := inbox{Next: 1}
	if err := readJSON(mayorPath(root, "inbox.json"), &ib); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return inbox{}, err
	}
	if ib.Next < 1 {
		ib.Next = 1
	}
	return ib, nil
}

func saveInbox(root string, ib inbox) error { return writeJSON(mayorPath(root, "inbox.json"), ib) }

func (ib *inbox) hasKey(key string, states ...string) bool {
	for _, it := range ib.Items {
		if it.Key == key && (len(states) == 0 || contains(states, it.State)) {
			return true
		}
	}
	return false
}

func (ib *inbox) add(it inboxItem) inboxItem {
	it.ID, it.State, it.Created = ib.Next, "open", stamp()
	ib.Next++
	ib.Items = append(ib.Items, it)
	return it
}

func (ib *inbox) find(id int) *inboxItem {
	for i := range ib.Items {
		if ib.Items[i].ID == id {
			return &ib.Items[i]
		}
	}
	return nil
}

func cmdInbox(root string, pos []string, kv map[string]string, out io.Writer) error {
	if !loadConfig(root).Enabled {
		fmt.Fprintln(out, mayorDisabled)
		return nil
	}
	if len(pos) > 0 {
		switch pos[0] {
		case "add":
			return cmdInboxAdd(root, pos[1:], kv, out)
		case "accept", "dismiss":
			return cmdInboxClose(root, pos, out)
		}
	}
	ib, err := loadInbox(root)
	if err != nil {
		return err
	}
	all := contains(pos, "all")
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tKIND\tSTATE\tCREATED\tTITLE\tLINK")
	shown := 0
	for _, it := range ib.Items {
		if all || it.State == "open" {
			fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\n", it.ID, it.Kind, it.State, day(it.Created), clip(it.Title, 90), it.Link)
			shown++
		}
	}
	w.Flush()
	fmt.Fprintf(out, "%d shown, %d total\n", shown, len(ib.Items))
	return nil
}

func cmdInboxAdd(root string, pos []string, kv map[string]string, out io.Writer) error {
	const usage = "usage: jplan inbox add health key=<key> title=<text> [detail=<text>] [link=https://...]"
	if len(pos) != 1 || pos[0] != "health" {
		return errors.New(usage + "; only kind health can be added")
	}
	key, title := oneLine(kv["key"]), capRunes(oneLine(kv["title"]), 200)
	if key == "" || title == "" {
		return errors.New(usage)
	}
	link := kv["link"]
	if link != "" && (!strings.HasPrefix(link, "https://") || strings.ContainsAny(link, " \t\r\n")) {
		return fmt.Errorf("link %q must be empty or an https:// URL without spaces", link)
	}
	return withLock(root, func() error {
		ib, err := loadInbox(root)
		if err != nil {
			return err
		}
		if ib.hasKey(key) {
			fmt.Fprintf(out, "exists %s\n", key)
			return nil
		}
		it := ib.add(inboxItem{Key: key, Kind: "health", Title: title, Detail: capRunes(oneLine(kv["detail"]), 1000), Link: link, Source: "mayor"})
		if err := saveInbox(root, ib); err != nil {
			return err
		}
		fmt.Fprintf(out, "added %d %s\n", it.ID, key)
		return nil
	})
}

func cmdInboxClose(root string, pos []string, out io.Writer) error {
	verb := pos[0]
	if len(pos) < 2 {
		return fmt.Errorf("usage: jplan inbox %s <id> [note]", verb)
	}
	id, err := strconv.Atoi(pos[1])
	if err != nil {
		return fmt.Errorf("inbox id %q is not a number", pos[1])
	}
	return withLock(root, func() error {
		ib, err := loadInbox(root)
		if err != nil {
			return err
		}
		it := ib.find(id)
		if it == nil {
			return fmt.Errorf("no inbox item %d", id)
		}
		if it.State != "open" {
			return fmt.Errorf("inbox item %d is %s, not open", id, it.State)
		}
		it.State, it.Closed, it.Note = verb+"ed", stamp(), strings.Join(pos[2:], " ")
		if err := saveInbox(root, ib); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s %d\n", it.State, id)
		return nil
	})
}
