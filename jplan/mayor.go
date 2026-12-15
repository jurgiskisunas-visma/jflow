package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"
)

const mayorDisabled = "mayor disabled"

var (
	lockWait    = 5 * time.Second
	lockStale   = 120 * time.Second
	errLockBusy = errors.New("mayor lock is held by another jplan")
	lookPath    = exec.LookPath
)

type mayorConfig struct {
	Enabled          bool       `json:"enabled"`
	Link             bool       `json:"link"`
	Runner           string     `json:"runner"`
	ClaudeCommand    string     `json:"claudeCommand"`
	T3Command        string     `json:"t3Command"`
	T3Projects       []string   `json:"t3Projects"`
	OrphanSince      string     `json:"orphanSince"`
	OrphanIdleHours  int        `json:"orphanIdleHours"`
	MaxOrphansPerRun int        `json:"maxOrphansPerRun"`
	StallDays        int        `json:"stallDays"`
	RetentionDays    int        `json:"retentionDays"`
	T3PollMinutes    int        `json:"t3PollMinutes"`
	IncludeDrafts    bool       `json:"includeDrafts"`
	Jobs             []mayorJob `json:"jobs"`
}

func defaultConfig() mayorConfig {
	return mayorConfig{ClaudeCommand: "claude", T3Command: "t3", OrphanIdleHours: 20, MaxOrphansPerRun: 10, StallDays: 3, RetentionDays: 30, T3PollMinutes: 60, IncludeDrafts: true}
}

// A missing or unknown runner is t3 only when the t3 command exists; the Mayor must work without T3.
func (c mayorConfig) runner() string {
	if c.Runner == "t3" || c.Runner == "claude" {
		return c.Runner
	}
	if _, err := lookPath(c.T3Command); err == nil {
		return "t3"
	}
	return "claude"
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
	cmd.WaitDelay = 2 * time.Second
	killProcessTreeOnCancel(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return out, fmt.Errorf("%s timed out after %s: %w", name, timeout, context.DeadlineExceeded)
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	if err != nil {
		return out, fmt.Errorf("%s: %w: %s", name, err, capRunes(strings.TrimSpace(stderr.String()), 300))
	}
	return out, nil
}

// loadConfig treats an absent or unreadable file as disabled, so a broken config can never switch the Mayor on.
func loadConfig(root string) mayorConfig {
	cfg := defaultConfig()
	if data, err := os.ReadFile(mayorPath(root, "config.json")); err == nil {
		if json.Unmarshal(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), &cfg) != nil {
			cfg = defaultConfig()
		}
	}
	for _, n := range []struct {
		v   *int
		def int
	}{{&cfg.OrphanIdleHours, 20}, {&cfg.MaxOrphansPerRun, 10}, {&cfg.StallDays, 3}, {&cfg.RetentionDays, 30}, {&cfg.T3PollMinutes, 60}} {
		if *n.v <= 0 {
			*n.v = n.def
		}
	}
	cfg.Runner = cfg.runner()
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

type heldLock struct{ path, token string }

func (l heldLock) release() { releaseLock(l.path, l.token) }

func (l heldLock) touch() bool { return touchLock(l.path, l.token) }

func acquireLock(root string, wait time.Duration) (release func(), err error) {
	l, err := acquireHeldLock(root, wait)
	if err != nil {
		return nil, err
	}
	return l.release, nil
}

func acquireHeldLock(root string, wait time.Duration) (heldLock, error) {
	if err := os.MkdirAll(mayorPath(root), 0o755); err != nil {
		return heldLock{}, err
	}
	path := mayorPath(root, ".lock")
	token := randomToken()
	deadline := time.Now().Add(wait)
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			_, writeErr := f.WriteString(token)
			f.Close()
			if writeErr != nil {
				os.Remove(path)
				return heldLock{}, writeErr
			}
			return heldLock{path, token}, nil
		}
		if !errors.Is(err, fs.ErrExist) && !errors.Is(err, fs.ErrPermission) {
			return heldLock{}, err
		}
		if takeOverStaleLock(path) {
			continue
		}
		if !time.Now().Before(deadline) {
			return heldLock{}, errLockBusy
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func randomToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// A holder that ran past the stale limit may find its lock taken over; it must not delete the new holder's.
func releaseLock(path, token string) {
	if held, err := os.ReadFile(path); err == nil && string(held) == token {
		os.Remove(path)
	}
}

// A holder whose lock still carries its token marks it fresh, so a long run is not mistaken for a dead one.
func touchLock(path, token string) bool {
	if held, err := os.ReadFile(path); err != nil || string(held) != token {
		return false
	}
	at := time.Now()
	return os.Chtimes(path, at, at) == nil
}

func lockIsStale(path string) bool {
	info, err := os.Stat(path)
	return err == nil && time.Since(info.ModTime()) > lockStale
}

// One waiter at a time takes a stale lock over, under a guard file, and renames it away instead of removing it:
// two waiters that both saw the stale file can no longer delete the fresh lock the first of them created.
func takeOverStaleLock(path string) bool {
	if !lockIsStale(path) {
		return false
	}
	guard := path + ".takeover"
	f, err := os.OpenFile(guard, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		if lockIsStale(guard) {
			os.Remove(guard)
		}
		return false
	}
	f.Close()
	defer os.Remove(guard)
	seen, _ := os.ReadFile(path)
	if !lockIsStale(path) {
		return false
	}
	moved := path + "." + randomToken() + ".stale"
	if os.Rename(path, moved) != nil {
		return false
	}
	if got, _ := os.ReadFile(moved); !bytes.Equal(got, seen) {
		os.Rename(moved, path)
		return false
	}
	os.Remove(moved)
	return true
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
	if err := replaceKeepingMode(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func replaceKeepingMode(tmp, path string) error {
	if info, err := os.Stat(path); err == nil && runtime.GOOS != "windows" {
		if err := os.Chmod(tmp, info.Mode().Perm()); err != nil {
			return err
		}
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

var (
	markupPunctuation = strings.NewReplacer("[", " ", "]", " ", "(", " ", ")", " ", "<", " ", ">", " ", "|", " ", "`", " ", "://", ": //")
	bareWebAddress    = regexp.MustCompile(`(?i)www\.`)
)

// plainText is the only way text from a PR, thread, session or the model reaches BOARD.md, IDEAS.md, inbox.json or runs.log:
// no line breaks, no markup that renders as a link, a table cell or a data marker, and no bare address a viewer would turn into a link.
func plainText(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r) || unicode.IsSpace(r):
			return ' '
		case unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
	s = bareWebAddress.ReplaceAllStringFunc(markupPunctuation.Replace(s), func(m string) string { return m[:3] + " ." })
	return strings.TrimSpace(capRunes(strings.Join(strings.Fields(s), " "), max))
}

var safeThreadLink = regexp.MustCompile(`^t3-thread://[A-Za-z0-9._~:/?=&%@+,-]*$`)

// A link on the board is one the code built or a T3 thread link; anything else is dropped.
func threadLink(link string) string {
	if safeThreadLink.MatchString(link) {
		return link
	}
	return ""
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
	// Last entry = current owner; the follow-up gate acts only for the owner.
	promote(t.m, "sessions", session)
	if thread := os.Getenv("T3CODE_THREAD_ID"); thread != "" {
		promote(t.m, "threads", thread)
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
	const usage = "usage: jplan inbox add health key=<key> title=<text> [detail=<text>]"
	if err := requireGuardInForce(root); err != nil {
		return err
	}
	if len(pos) != 1 || pos[0] != "health" {
		return errors.New(usage + "; only kind health can be added")
	}
	if _, ok := kv["link"]; ok {
		return errors.New(usage + "; a health item takes no link")
	}
	key, title := oneLine(kv["key"]), plainText(kv["title"], 200)
	if key == "" || title == "" {
		return errors.New(usage)
	}
	if err := requireTrippedHealthKey(root, key); err != nil {
		return err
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
		it := ib.add(inboxItem{Key: key, Kind: "health", Title: title, Detail: plainText(kv["detail"], 1000), Source: "mayor"})
		if err := saveInbox(root, ib); err != nil {
			return err
		}
		fmt.Fprintf(out, "added %d %s\n", it.ID, key)
		return nil
	})
}

// The Mayor may only file what the brief showed it; any other key could suppress a real alert, because sync skips keys that exist.
func requireTrippedHealthKey(root, key string) error {
	week := isoWeekLabel(now())
	parts := strings.Split(key, ":")
	if len(parts) != 3 || parts[0] != "health" || parts[2] != week {
		return fmt.Errorf("key %q must be health:<metric>:%s", key, week)
	}
	in, err := loadHealthInput(root)
	if err != nil {
		return err
	}
	for _, m := range computeHealth(in) {
		if m.name != parts[1] {
			continue
		}
		if !m.tripped {
			return fmt.Errorf("metric %s is not tripped now", m.name)
		}
		return nil
	}
	return fmt.Errorf("%q is not a health metric", parts[1])
}

func isoWeekLabel(t time.Time) string {
	year, week := t.ISOWeek()
	return fmt.Sprintf("%d-W%02d", year, week)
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

const (
	runTimeout       = 15 * time.Minute
	briefLimit       = 12000
	digestLimit      = 1000
	verdictNoteLimit = 300
	guardStampTTL    = 2 * time.Minute
)

var verdictKinds = []string{"nothing", "idea", "unfinished", "waiting-on-owner", "unknown"}

func cmdMayor(root string, pos []string, kv map[string]string, out io.Writer) error {
	if !loadConfig(root).Enabled {
		fmt.Fprintln(out, mayorDisabled)
		return nil
	}
	if len(pos) > 0 {
		switch pos[0] {
		case "brief":
			return cmdBrief(root, pos[1:], out)
		case "verdict":
			return cmdVerdict(root, pos[1:], kv, out)
		case "done":
			return cmdDone(root, pos[1:], kv, out)
		case "run":
			return cmdRun(root, pos[1:], out)
		}
	}
	return errors.New("usage: jplan mayor brief daily | verdict <id> <verdict> [note=...] | done daily <nothing|reported> [note=...] | run daily|jobs")
}

func requireGuard(root string) error {
	path := filepath.Join(mayorDir(root), ".claude", "settings.json")
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		return fmt.Errorf("guard file %s is missing; run jplan setup guard", path)
	}
	return nil
}

// The commands that print or accept untrusted text only run in a session whose PreToolUse guard has recently fired.
func requireGuardInForce(root string) error {
	if err := requireGuard(root); err != nil {
		return err
	}
	if cwd, err := os.Getwd(); err != nil || !underDir(cwd, mayorDir(root)) {
		return fmt.Errorf("refused: run it inside the Mayor folder %s", mayorDir(root))
	}
	id := os.Getenv("CLAUDE_CODE_SESSION_ID")
	if !sessionIDPat.MatchString(id) {
		return errors.New("refused: CLAUDE_CODE_SESSION_ID is missing or malformed")
	}
	data, err := os.ReadFile(guardStampPath(id))
	at, ok := parseTime(strings.TrimSpace(string(data)))
	if err != nil || !ok || now().Sub(at) > guardStampTTL {
		return errors.New("refused: no fresh guard stamp for this session, so the PreToolUse guard is not in force")
	}
	return nil
}

func isDailyDone(run runInfo) bool {
	return run.Type == "daily" && (run.Result == "nothing" || run.Result == "reported")
}

func countDailyDone(root string) int {
	n := 0
	for _, run := range readRuns(root) {
		if isDailyDone(run) {
			n++
		}
	}
	return n
}

func appendRunLine(root string, run runInfo) error {
	line, err := json.Marshal(run)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(mayorPath(root, "runs.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}

func (s mayorState) candidate(id string) (orphan, bool) {
	for _, c := range s.Candidates {
		if c.ID == id {
			return c.orphan, true
		}
	}
	return orphan{}, false
}

func cmdVerdict(root string, args []string, kv map[string]string, out io.Writer) error {
	const usage = "usage: jplan mayor verdict <id> <nothing|idea|unfinished|waiting-on-owner|unknown> [note=<text>]"
	if err := requireGuardInForce(root); err != nil {
		return err
	}
	if len(args) != 2 || !contains(verdictKinds, args[1]) {
		return errors.New(usage)
	}
	id, kind, note := args[0], args[1], plainText(kv["note"], verdictNoteLimit)
	if kind == "idea" && note == "" {
		return errors.New("an idea verdict needs note=<the idea in one sentence>")
	}
	return withLock(root, func() error {
		var st mayorState
		readJSON(mayorPath(root, "state.json"), &st)
		c, ok := st.candidate(id)
		if !ok {
			return fmt.Errorf("%q is not a current candidate; run jplan mayor brief daily", id)
		}
		verdicts, err := loadVerdicts(root)
		if err != nil {
			return err
		}
		if v, judged := verdicts[id]; judged && v.UpdatedAt == c.UpdatedAt {
			fmt.Fprintf(out, "exists %s\n", id)
			return nil
		}
		if err := applyVerdict(root, c, kind, note); err != nil {
			return err
		}
		verdicts[id] = verdict{UpdatedAt: c.UpdatedAt, Verdict: kind, Note: note, At: stamp()}
		if err := writeJSON(mayorPath(root, "verdicts.json"), verdicts); err != nil {
			return err
		}
		fmt.Fprintf(out, "recorded %s %s\n", id, kind)
		return nil
	})
}

func applyVerdict(root string, c orphan, kind, note string) error {
	switch kind {
	case "idea":
		ref := c.Link
		if ref == "" {
			ref = plainText(c.ID, 100)
		}
		return cmdIdea(root, []string{note + " (" + ref + ")"}, io.Discard)
	case "unfinished", "waiting-on-owner":
		title := "Unfinished: " + c.Title
		if kind == "waiting-on-owner" {
			title = "Waiting on you: " + c.Title
		}
		ib, err := loadInbox(root)
		if err != nil {
			return err
		}
		key := "orphan:" + c.ID
		if ib.hasKey(key, "open", "dismissed") {
			return nil
		}
		ib.add(inboxItem{Key: key, Kind: "orphan", Title: plainText(title, 200), Detail: note, Link: c.Link, Source: "mayor"})
		return saveInbox(root, ib)
	}
	return nil
}

func cmdDone(root string, args []string, kv map[string]string, out io.Writer) error {
	if err := requireGuardInForce(root); err != nil {
		return err
	}
	if len(args) != 2 || args[0] != "daily" || (args[1] != "nothing" && args[1] != "reported") {
		return errors.New("usage: jplan mayor done daily <nothing|reported> [note=<text>]; quote a note that has spaces")
	}
	run := runInfo{At: stamp(), Type: "daily", Result: args[1], Note: plainText(kv["note"], digestLimit)}
	return withLock(root, func() error {
		if err := appendRunLine(root, run); err != nil {
			return err
		}
		var st mayorState
		if err := readJSON(mayorPath(root, "state.json"), &st); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		st.LastRun, st.ReportedThrough, st.Reconciled = &run, st.BriefedThrough, nil
		if st.ImproveBriefed != "" {
			st.ImproveWeek = st.ImproveBriefed
		}
		if err := writeJSON(mayorPath(root, "state.json"), st); err != nil {
			return err
		}
		if err := refreshBoard(root); err != nil {
			return fmt.Errorf("done was recorded, but the board could not be rewritten: %w", err)
		}
		fmt.Fprintf(out, "recorded daily %s\n", run.Result)
		return nil
	})
}

// The daily run starts the due jobs after its own model run, whatever that run's outcome.
func cmdRun(root string, args []string, out io.Writer) error {
	if len(args) != 1 || (args[0] != "daily" && args[0] != "jobs") {
		return errors.New("usage: jplan mayor run daily|jobs")
	}
	if args[0] == "jobs" {
		return runJobs(root, out)
	}
	if err := requireGuard(root); err != nil {
		return err
	}
	return errors.Join(runDailyModel(root), runJobs(root, out))
}

func runDailyModel(root string) error {
	if err := reconcileDaily(root); err != nil {
		return failDaily(root, "reconcile: "+plainText(err.Error(), 200))
	}
	if err := cmdSync(root, io.Discard); err != nil {
		return failDaily(root, "sync: "+plainText(err.Error(), 200))
	}
	before := countDailyDone(root)
	prompt := "Read " + filepath.ToSlash(filepath.Join(claudeDir(), "mayor", "daily.md")) + " and follow it exactly."
	stdout, err := execCmd(mayorDir(root), runTimeout, loadConfig(root).ClaudeCommand,
		"-p", prompt, "--model", "sonnet", "--permission-mode", "dontAsk", "--max-budget-usd", "1", "--output-format", "json",
		"--strict-mcp-config", "--tools", "Bash,PowerShell,Read")
	writeErr := writeFileAtomic(mayorPath(root, "last-run.json"), stdout)
	if countDailyDone(root) > before {
		return writeErr
	}
	return failDaily(root, runFailure(err))
}

func failDaily(root, note string) error {
	if logErr := withLock(root, func() error {
		return appendRunLine(root, runInfo{At: stamp(), Type: "daily", Result: "failed", Note: note})
	}); logErr != nil {
		return logErr
	}
	return fmt.Errorf("daily run failed: %s", note)
}

func runFailure(err error) string {
	var exit *exec.ExitError
	switch {
	case err == nil:
		return "exit 0, no done line"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.As(err, &exit):
		return fmt.Sprintf("exit %d", exit.ExitCode())
	}
	return plainText(err.Error(), 200)
}

// The brief only reads files the last sync wrote: it runs no sync, no t3 and no git.
func cmdBrief(root string, args []string, out io.Writer) error {
	if len(args) != 1 || args[0] != "daily" {
		return errors.New("usage: jplan mayor brief daily")
	}
	if err := requireGuardInForce(root); err != nil {
		return err
	}
	in, err := loadHealthInput(root)
	if err != nil {
		return err
	}
	text, printedThrough := renderBrief(in)
	improve := ""
	if week := isoWeekLabel(now()); strings.Contains(text, "\nIMPROVE week="+week+"\n") && in.state.ImproveBriefed != week {
		improve = week
	}
	if printedThrough > in.state.BriefedThrough || improve != "" {
		if err := markBriefed(root, printedThrough, improve); err != nil {
			return err
		}
	}
	_, err = io.WriteString(out, text)
	return err
}

// The done line acknowledges what the brief printed, not what the inbox holds by then.
func markBriefed(root string, through int, improveWeek string) error {
	return withLock(root, func() error {
		var st mayorState
		if err := readJSON(mayorPath(root, "state.json"), &st); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		st.BriefedThrough = max(st.BriefedThrough, through)
		if improveWeek != "" {
			st.ImproveBriefed = improveWeek
		}
		return writeJSON(mayorPath(root, "state.json"), st)
	})
}

// printedThrough is the highest inbox item id that fit into the brief.
func renderBrief(in healthInput) (text string, printedThrough int) {
	news := newInboxItems(in.inbox, in.state.ReportedThrough)
	candidates := in.state.Candidates
	week := isoWeekLabel(now())
	var unfiled []healthMetric
	trips := 0
	improve := false
	for _, m := range computeHealth(in) {
		if !m.tripped {
			continue
		}
		trips++
		if !in.inbox.hasKey("health:" + m.name + ":" + week) {
			unfiled = append(unfiled, m)
			improve = improve || (m.name == patternMetric && in.state.ImproveWeek != week)
		}
	}
	tripped := trippedLines(unfiled)

	var body strings.Builder
	if improve {
		body.WriteString(improveSection(in, week))
	}
	if n := len(in.state.Reconciled); n > 0 {
		fmt.Fprintf(&body, "RECONCILED (%d closed)\n", n)
		for _, line := range in.state.Reconciled {
			body.WriteString("- " + line + "\n")
		}
	}
	if len(news) > 0 {
		fmt.Fprintf(&body, "INBOX (%d new)\n", len(news))
		for _, it := range news {
			fmt.Fprintf(&body, "- #%d %s: %s %s\n", it.ID, it.Kind, data(it.Title), it.Link)
		}
	}
	if len(candidates) > 0 {
		fmt.Fprintf(&body, "CANDIDATES (%d)\n", len(candidates))
		for _, c := range candidates {
			body.WriteString(describe(c))
		}
	}
	head, health := "NOTHING\n", "HEALTH ok\n"
	if len(news)+len(candidates)+len(tripped)+len(in.state.Reconciled) > 0 {
		head = "WORK\n"
	}
	switch {
	case len(tripped) > 0:
		health = fmt.Sprintf("HEALTH tripped week=%s\n%s\n", week, strings.Join(tripped, "\n"))
	case trips > 0:
		health = "HEALTH ok (filed)\n"
	}
	freshness := syncLines(in.state)
	room := briefLimit - len([]rune(head)) - len([]rune(freshness)) - len([]rune(health))
	cut := cutAtLine(body.String(), room)
	for _, it := range news {
		if strings.Contains(cut, fmt.Sprintf("\n- #%d ", it.ID)) {
			printedThrough = max(printedThrough, it.ID)
		}
	}
	return head + freshness + cut + health, printedThrough
}

const improveInstruction = "Improve is owed for the pattern classes below; this section replaces the self-review for " + patternMetric + ". " +
	"Name the common cause of each pattern class in one line. " +
	"When a common cause exists, propose exactly one change to the generator - a hook or script, a skill, a project profile, a project-notes line, in that order of preference - " +
	"as one inbox item with the evidence (task keys, notes): jplan inbox add health key=health:" + patternMetric + ":%s title=\"<the common cause>\" detail=\"<task keys, notes, the one change>\". " +
	"When no common cause exists, say so in the digest and propose nothing. Never apply a change. " +
	"A lesson from one task or one repository's quirk goes to project notes, not to a skill.\n"

// The instruction comes first so that a cut brief loses evidence lines, never the instruction.
func improveSection(in healthInput, week string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "IMPROVE week=%s\n"+improveInstruction, week, week)
	for _, p := range unaddressedPatterns(in) {
		fmt.Fprintf(&b, "- %s (%d tasks): %s\n", plainText(p.class, 60), len(p.tasks), p.keys())
		for _, t := range p.tasks {
			for _, e := range t.events {
				fmt.Fprintf(&b, "  - %s %s <<<%s>>>\n", t.key, day(e.at), plainText(e.note, 300))
			}
		}
	}
	if groups, _ := mineTranscripts(7); len(groups) > 0 {
		b.WriteString("Tool calls that failed and then worked, last 7 days (count, group, failed call, the call that worked):\n")
		for _, g := range groups[:min(5, len(groups))] {
			fmt.Fprintf(&b, "- %d %s %s then %s\n", g.count, plainText(g.key, 60), data(g.fail), data(g.success))
		}
	}
	return b.String()
}

func syncLines(st mayorState) string {
	age := "never"
	if at, ok := parseTime(st.SyncedAt); ok {
		age = fmt.Sprintf("%dm", max(0, int(now().Sub(at).Minutes())))
	}
	lines := "SYNC age=" + age + "\n"
	for _, name := range sortedKeys(st.Sources) {
		if s := st.Sources[name]; s.Status == "stale" {
			lines += fmt.Sprintf("STALE %s since %s\n", name, s.staleSince())
		}
	}
	return lines
}

func newInboxItems(ib inbox, reportedThrough int) []inboxItem {
	var items []inboxItem
	for _, it := range ib.Items {
		if it.State == "open" && it.ID > reportedThrough {
			items = append(items, it)
		}
	}
	return items
}

// Text from PRs and threads is untrusted: the markers tell the model it is data, and plainText leaves no marker characters inside.
func data(s string) string { return "<<<" + plainText(s, briefLimit) + ">>>" }

func cutAtLine(s string, limit int) string {
	if len([]rune(s)) <= limit {
		return s
	}
	const mark = "[cut]\n"
	cut := capRunes(s, limit-len(mark))
	if i := strings.LastIndex(cut, "\n"); i >= 0 {
		cut = cut[:i+1]
	}
	return cut + mark
}

func describe(c candidate) string {
	head := fmt.Sprintf("- %s %s updated=%s", c.Kind, c.ID, c.UpdatedAt)
	if c.Status != "" {
		head += " status=" + c.Status
	}
	text := head + "\n  title: " + data(c.Title) + "\n"
	if facts := c.facts(); facts != "" {
		text += "  " + facts + "\n"
	}
	return text + "  tail: " + data(c.Tail) + "\n"
}
