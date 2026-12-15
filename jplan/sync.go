package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	prQuery = `fragment pr on PullRequest { number url title isDraft createdAt updatedAt headRefName baseRefName headRefOid reviewDecision mergeable repository { nameWithOwner } commits(last: 1) { nodes { commit { statusCheckRollup { state } } } } }
query { mine: search(query: "is:pr is:open author:@me archived:false", type: ISSUE, first: 50) { nodes { ...pr } } requested: search(query: "is:pr is:open review-requested:@me archived:false", type: ISSUE, first: 50) { nodes { ...pr } } }`

	boardRows       = 50
	logLines        = 500
	inboxRetainDays = 90
	pruneEvery      = 24 * time.Hour
	staleItemAfter  = 60 * time.Minute
	boardStampLine  = "Updated: "
)

type prInfo struct {
	Repo           string `json:"repo"`
	Number         int    `json:"number"`
	URL            string `json:"url"`
	Title          string `json:"title"`
	Draft          bool   `json:"draft"`
	CreatedAt      string `json:"createdAt,omitempty"`
	UpdatedAt      string `json:"updatedAt"`
	Branch         string `json:"branch"`
	Base           string `json:"base,omitempty"`
	HeadSha        string `json:"headSha"`
	ReviewDecision string `json:"reviewDecision"`
	Mergeable      string `json:"mergeable"`
	Checks         string `json:"checks"`
}

type threadInfo struct {
	ID        string   `json:"threadId"`
	Title     string   `json:"title"`
	Link      string   `json:"link"`
	Status    string   `json:"status"`
	Settled   bool     `json:"settled"`
	Snoozed   bool     `json:"snoozed"`
	PRs       []string `json:"pullRequests"`
	ItemCount int      `json:"itemCount"`
	UpdatedAt string   `json:"updatedAt"`
	Pending   int      `json:"pendingRequestCount,omitempty"`
	Project   string   `json:"project,omitempty"`
}

type orphan struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	Title     string `json:"title"`
	Link      string `json:"link,omitempty"`
	Status    string `json:"status,omitempty"`
	UpdatedAt string `json:"updatedAt"`
}

type sourceState struct {
	Status string `json:"status"`
	LastOK string `json:"lastOk,omitempty"`
	Since  string `json:"since,omitempty"`
	Error  string `json:"error,omitempty"`
}

// A source that never answered has no last-ok time, so the start of its stale run stands in.
func (s sourceState) staleSince() string {
	if s.LastOK != "" {
		return s.LastOK
	}
	if s.Since != "" {
		return s.Since
	}
	return "never"
}

type runInfo struct {
	At     string `json:"at"`
	Type   string `json:"type"`
	Result string `json:"result"`
	Note   string `json:"note"`
}

type verdict struct {
	UpdatedAt string `json:"updatedAt"`
	Verdict   string `json:"verdict"`
	Note      string `json:"note"`
	At        string `json:"at"`
}

// Conditions holds, per source, the identity and inbox key of every condition seen at the last fresh poll;
// a source that never answered, or was off at the previous run, is only baselined on its first good poll.
// BriefedThrough and ReportedThrough are inbox item ids: the highest one the brief printed, and the one the last done line acknowledged.
// Reconciled lists the tasks the daily run closed since the last done line.
// ImproveBriefed and ImproveWeek are ISO weeks: the one whose Improve section the brief printed, and the one a done line acknowledged.
type mayorState struct {
	SyncedAt        string                       `json:"syncedAt"`
	T3PolledAt      string                       `json:"t3PolledAt,omitempty"`
	Sources         map[string]sourceState       `json:"sources"`
	PRs             []prInfo                     `json:"prs"`
	ReviewRequests  []prInfo                     `json:"reviewRequests"`
	Threads         []threadInfo                 `json:"threads"`
	MayorThreads    []threadInfo                 `json:"mayorThreads"`
	Orphans         []orphan                     `json:"orphans"`
	Candidates      []candidate                  `json:"candidates"`
	Conditions      map[string]map[string]string `json:"conditions"`
	LastRun         *runInfo                     `json:"lastRun,omitempty"`
	LastPrune       string                       `json:"lastPrune,omitempty"`
	Reconciled      []string                     `json:"reconciled,omitempty"`
	BriefedThrough  int                          `json:"briefedThrough,omitempty"`
	ReportedThrough int                          `json:"reportedThrough,omitempty"`
	ImproveBriefed  string                       `json:"improveBriefed,omitempty"`
	ImproveWeek     string                       `json:"improveWeek,omitempty"`
}

type condition struct{ id, key, kind, title, link string }

type sessionFile struct {
	rec  sessionRecord
	path string
	mod  time.Time
}

func (s sessionFile) activity() time.Time {
	if t, ok := parseTime(activityStamp(s.rec)); ok {
		return t
	}
	return s.mod
}

func activityStamp(rec sessionRecord) string {
	if rec.LastStop != "" {
		return rec.LastStop
	}
	return rec.Started
}

func cmdSync(root string, out io.Writer) error {
	cfg := loadConfig(root)
	if !cfg.Enabled {
		fmt.Fprintln(out, mayorDisabled)
		return nil
	}
	lock, err := acquireHeldLock(root, 0)
	if errors.Is(err, errLockBusy) {
		fmt.Fprintln(out, "busy")
		return nil
	}
	if err != nil {
		return err
	}
	defer lock.release()
	r := &syncRun{root: root, cfg: cfg, lock: lock}
	if err := r.run(); errors.Is(err, errLockBusy) {
		fmt.Fprintln(out, "busy")
		return nil
	} else if err != nil {
		return err
	}
	if r.created+r.resolved == 0 {
		fmt.Fprintln(out, "unchanged")
		return nil
	}
	fmt.Fprintf(out, "changed %d %d\n", r.created, r.resolved)
	return nil
}

type syncRun struct {
	root     string
	cfg      mayorConfig
	lock     heldLock
	lockLost bool
	prev, st mayorState
	tasks    []task
	sessions []sessionFile
	ib       inbox
	verdicts map[string]verdict

	taskSessions  map[string]string
	threadTask    map[string]string
	prTask        map[string]string
	ibDirty       bool
	verdictsDirty bool
	created       int
	resolved      int
}

func (r *syncRun) run() error {
	var err error
	if r.tasks, err = loadAll(r.root); err != nil {
		return err
	}
	if r.ib, err = loadInbox(r.root); err != nil {
		return err
	}
	if r.verdicts, err = loadVerdicts(r.root); err != nil {
		return err
	}
	r.sessions = loadSessions()
	readJSON(mayorPath(r.root, "state.json"), &r.prev)
	r.st = mayorState{SyncedAt: stamp(), Sources: map[string]sourceState{}, Conditions: map[string]map[string]string{}, LastRun: r.prev.LastRun, LastPrune: r.prev.LastPrune,
		Reconciled: r.prev.Reconciled, BriefedThrough: r.prev.BriefedThrough, ReportedThrough: r.prev.ReportedThrough,
		ImproveBriefed: r.prev.ImproveBriefed, ImproveWeek: r.prev.ImproveWeek}

	r.pollGitHub()
	r.pollT3()
	r.dropUnsafeThreadLinks()
	r.join()
	r.st.Orphans = r.findOrphans()
	r.st.Candidates = r.findCandidates()
	if r.lockLost {
		return errLockBusy
	}
	r.applyConditions("gh", r.githubConditions())
	for _, e := range r.t3Entries() {
		r.applyConditions(e.name, r.t3Conditions(e))
	}
	r.applyConditions("ledger", append(r.stalledConditions(), feedbackConditions(r.tasks)...))
	r.applyConditions("sources", r.sourceConditions())
	r.prune()

	if r.ibDirty {
		if err := saveInbox(r.root, r.ib); err != nil {
			return err
		}
	}
	if r.verdictsDirty {
		if err := writeJSON(mayorPath(r.root, "verdicts.json"), r.verdicts); err != nil {
			return err
		}
	}
	if err := writeJSON(mayorPath(r.root, "state.json"), r.st); err != nil {
		return err
	}
	if err := writeSlackDraft(r.root, r.st.PRs, loadRepoPolicy(r.root)); err != nil {
		return err
	}
	return r.writeBoard()
}

// Every external command refreshes the lock; once the lock is found taken over, no more commands run and the run ends without writing.
func (r *syncRun) exec(dir string, timeout time.Duration, name string, args ...string) ([]byte, error) {
	if r.lockLost {
		return nil, errLockBusy
	}
	out, err := execCmd(dir, timeout, name, args...)
	r.lockLost = !r.lock.touch()
	return out, err
}

// refreshBoard renders the board from the files alone, so a command that changes what it shows does not wait for the next tick.
func refreshBoard(root string) error {
	r := &syncRun{root: root, cfg: loadConfig(root)}
	err := readJSON(mayorPath(root, "state.json"), &r.st)
	if errors.Is(err, os.ErrNotExist) || (err == nil && r.st.SyncedAt == "") {
		return nil
	}
	if err != nil {
		return err
	}
	if r.tasks, err = loadAll(root); err != nil {
		return err
	}
	if r.ib, err = loadInbox(root); err != nil {
		return err
	}
	if r.verdicts, err = loadVerdicts(root); err != nil {
		return err
	}
	r.sessions = loadSessions()
	r.join()
	return r.writeBoard()
}

func loadVerdicts(root string) (map[string]verdict, error) {
	v := map[string]verdict{}
	if err := readJSON(mayorPath(root, "verdicts.json"), &v); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return v, nil
}

func loadSessions() []sessionFile {
	dir := filepath.Join(stateDir(), "sessions")
	entries, _ := os.ReadDir(dir)
	var files []sessionFile
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || e.IsDir() {
			continue
		}
		sf := sessionFile{path: filepath.Join(dir, e.Name()), mod: info.ModTime()}
		if strings.HasSuffix(e.Name(), ".json") {
			readJSON(sf.path, &sf.rec)
		}
		files = append(files, sf)
	}
	return files
}

func (r *syncRun) staleSource(name string, err error) sourceState {
	prev := r.prev.Sources[name]
	since := r.st.SyncedAt
	if prev.Status == "stale" && prev.Since != "" {
		since = prev.Since
	}
	return sourceState{Status: "stale", LastOK: prev.LastOK, Since: since, Error: plainText(err.Error(), 200)}
}

type ghPR struct {
	Number         int    `json:"number"`
	URL            string `json:"url"`
	Title          string `json:"title"`
	IsDraft        bool   `json:"isDraft"`
	CreatedAt      string `json:"createdAt"`
	UpdatedAt      string `json:"updatedAt"`
	HeadRefName    string `json:"headRefName"`
	BaseRefName    string `json:"baseRefName"`
	HeadRefOid     string `json:"headRefOid"`
	ReviewDecision string `json:"reviewDecision"`
	Mergeable      string `json:"mergeable"`
	Repository     struct {
		NameWithOwner string `json:"nameWithOwner"`
	} `json:"repository"`
	Commits struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup *struct {
					State string `json:"state"`
				} `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
}

// The board links only to an address built from the repository and the number, never to one the API text supplied.
func (p prInfo) boardURL() string {
	return fmt.Sprintf("https://github.com/%s/pull/%d", p.Repo, p.Number)
}

func (p ghPR) info() prInfo {
	checks := ""
	if len(p.Commits.Nodes) > 0 && p.Commits.Nodes[0].Commit.StatusCheckRollup != nil {
		checks = p.Commits.Nodes[0].Commit.StatusCheckRollup.State
	}
	return prInfo{Repo: p.Repository.NameWithOwner, Number: p.Number, URL: p.URL, Title: oneLine(p.Title), Draft: p.IsDraft, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
		Branch: p.HeadRefName, Base: p.BaseRefName, HeadSha: p.HeadRefOid, ReviewDecision: p.ReviewDecision, Mergeable: p.Mergeable, Checks: checks}
}

func (r *syncRun) pollGitHub() {
	prs, requests, err := r.fetchPRs()
	if err != nil {
		r.st.PRs, r.st.ReviewRequests = r.prev.PRs, r.prev.ReviewRequests
		r.st.Sources["gh"] = r.staleSource("gh", err)
		return
	}
	r.st.PRs, r.st.ReviewRequests = prs, requests
	r.st.Sources["gh"] = sourceState{Status: "ok", LastOK: r.st.SyncedAt}
}

func (r *syncRun) fetchPRs() (mine, requested []prInfo, err error) {
	out, err := r.exec("", 0, "gh", "api", "graphql", "-f", "query="+prQuery)
	if err != nil {
		return nil, nil, err
	}
	var resp struct {
		Data struct {
			Mine      struct{ Nodes []ghPR } `json:"mine"`
			Requested struct{ Nodes []ghPR } `json:"requested"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, nil, fmt.Errorf("gh output is not JSON: %w", err)
	}
	if len(resp.Errors) > 0 {
		return nil, nil, fmt.Errorf("gh graphql: %s", resp.Errors[0].Message)
	}
	for _, p := range resp.Data.Mine.Nodes {
		mine = append(mine, p.info())
	}
	for _, p := range resp.Data.Requested.Nodes {
		requested = append(requested, p.info())
	}
	return mine, requested, nil
}

// Each T3 project is its own source, so one bad entry marks only itself stale; the Mayor folder is one more entry with runner t3.
type t3Entry struct {
	name, project string
	mayor         bool
}

func (r *syncRun) t3Entries() []t3Entry {
	var entries []t3Entry
	if r.cfg.Runner == "t3" {
		entries = append(entries, t3Entry{name: "t3:mayor", project: mayorDir(r.root), mayor: true})
	}
	for _, project := range r.cfg.T3Projects {
		entries = append(entries, t3Entry{name: "t3:" + project, project: project})
	}
	return entries
}

func (r *syncRun) pollT3() {
	entries := r.t3Entries()
	if len(entries) == 0 {
		r.st.Sources["t3"] = sourceState{Status: "off"}
		return
	}
	r.st.T3PolledAt = r.prev.T3PolledAt
	if !r.t3PollDue(entries) {
		for _, e := range entries {
			r.st.Sources[e.name] = r.prev.Sources[e.name]
		}
		r.st.Threads, r.st.MayorThreads = r.prev.Threads, r.prev.MayorThreads
		return
	}
	r.st.T3PolledAt = r.st.SyncedAt
	seen := map[string]bool{}
	for _, e := range entries {
		threads, err := r.listEntry(e)
		if err != nil {
			r.st.Sources[e.name] = r.staleSource(e.name, err)
			threads = r.cachedRows(e)
		} else {
			r.st.Sources[e.name] = sourceState{Status: "ok", LastOK: r.st.SyncedAt}
		}
		for _, th := range threads {
			switch {
			case e.mayor:
				seen[th.ID] = true
				r.st.MayorThreads = append(r.st.MayorThreads, th)
			case !seen[th.ID]:
				seen[th.ID] = true
				r.st.Threads = append(r.st.Threads, th)
			}
		}
	}
}

// Every T3 CLI call leaves a row in T3's auth_sessions table, so T3 is asked again only when a session changed, a source is not ok, or the poll is old.
func (r *syncRun) t3PollDue(entries []t3Entry) bool {
	last, ok := parseTime(r.prev.T3PolledAt)
	if !ok || now().Sub(last) >= time.Duration(r.cfg.T3PollMinutes)*time.Minute {
		return true
	}
	for _, e := range entries {
		if r.prev.Sources[e.name].Status != "ok" {
			return true
		}
	}
	for _, sf := range r.sessions {
		if sf.activity().After(last) {
			return true
		}
	}
	return false
}

func (r *syncRun) cachedRows(e t3Entry) []threadInfo {
	previous := r.prev.Threads
	if e.mayor {
		previous = r.prev.MayorThreads
	}
	var rows []threadInfo
	for _, th := range previous {
		if th.Project == e.name {
			rows = append(rows, th)
		}
	}
	return rows
}

func (r *syncRun) listEntry(e t3Entry) ([]threadInfo, error) {
	threads, err := r.listThreads(e.project)
	if err != nil {
		return nil, err
	}
	for i := range threads {
		threads[i].Project = e.name
		if e.mayor {
			if threads[i].Pending, err = r.pendingRequests(threads[i].ID); err != nil {
				return nil, err
			}
		}
	}
	return threads, nil
}

func (r *syncRun) t3Fresh() bool {
	fresh := false
	for name, s := range r.st.Sources {
		if !strings.HasPrefix(name, "t3") {
			continue
		}
		if s.Status == "stale" {
			return false
		}
		fresh = fresh || s.Status == "ok"
	}
	return fresh
}

func (r *syncRun) dropUnsafeThreadLinks() {
	for _, threads := range [][]threadInfo{r.st.Threads, r.st.MayorThreads} {
		for i := range threads {
			threads[i].Link = threadLink(threads[i].Link)
		}
	}
}

func (r *syncRun) listThreads(project string) ([]threadInfo, error) {
	out, err := r.exec("", 0, r.cfg.T3Command, "thread", "list", "--project", project, "--json")
	if err != nil {
		return nil, err
	}
	var listed []struct {
		ThreadID       string `json:"threadId"`
		Title          string `json:"title"`
		Link           string `json:"link"`
		Status         string `json:"status"`
		Settled        bool   `json:"settled"`
		Snoozed        bool   `json:"snoozed"`
		ParentThreadID string `json:"parentThreadId"`
		ItemCount      int    `json:"itemCount"`
		UpdatedAt      string `json:"updatedAt"`
		PullRequests   []struct {
			URL string `json:"url"`
		} `json:"pullRequests"`
	}
	if err := json.Unmarshal(out, &listed); err != nil {
		return nil, fmt.Errorf("t3 thread list output is not a JSON array: %w", err)
	}
	var threads []threadInfo
	for _, l := range listed {
		if l.ParentThreadID != "" {
			continue
		}
		th := threadInfo{ID: l.ThreadID, Title: oneLine(l.Title), Link: l.Link, Status: l.Status, Settled: l.Settled, Snoozed: l.Snoozed, ItemCount: l.ItemCount, UpdatedAt: l.UpdatedAt}
		for _, pr := range l.PullRequests {
			th.PRs = append(th.PRs, pr.URL)
		}
		threads = append(threads, th)
	}
	return threads, nil
}

func (r *syncRun) pendingRequests(threadID string) (int, error) {
	out, err := r.exec("", 0, r.cfg.T3Command, "thread", "show", "--messages", "1", "--json", threadID)
	if err != nil {
		return 0, err
	}
	var shown struct {
		Thread struct {
			PendingRequestCount int `json:"pendingRequestCount"`
		} `json:"thread"`
	}
	if err := json.Unmarshal(out, &shown); err != nil {
		return 0, fmt.Errorf("t3 thread show output is not JSON: %w", err)
	}
	return shown.Thread.PendingRequestCount, nil
}

func taskKey(t task) string { return t.s("project") + "/" + t.s("id") }

func stringList(v any) []string {
	var list []string
	items, _ := v.([]any)
	for _, i := range items {
		if s, ok := i.(string); ok {
			list = append(list, s)
		}
	}
	return list
}

func (r *syncRun) join() {
	r.taskSessions, r.threadTask, r.prTask = map[string]string{}, map[string]string{}, map[string]string{}
	for _, t := range r.tasks {
		key := taskKey(t)
		for _, id := range stringList(t.m["sessions"]) {
			r.taskSessions[id] = key
		}
		for _, id := range stringList(t.m["threads"]) {
			r.threadTask[id] = key
		}
		if pr := t.s("pr"); pr != "" {
			r.prTask[pr] = key
		}
	}
	for _, sf := range r.sessions {
		key, linked := r.taskSessions[sf.rec.ID]
		if _, known := r.threadTask[sf.rec.Thread]; linked && sf.rec.Thread != "" && !known {
			r.threadTask[sf.rec.Thread] = key
		}
	}
	for _, th := range r.st.Threads {
		key, tracked := r.threadTask[th.ID]
		for _, pr := range th.PRs {
			if _, known := r.prTask[pr]; tracked && !known {
				r.prTask[pr] = key
			}
		}
	}
}

func (r *syncRun) findOrphans() []orphan {
	since := r.cfg.orphanSince()
	var found []orphan
	for _, th := range r.st.Threads {
		if _, tracked := r.threadTask[th.ID]; tracked {
			continue
		}
		if at, ok := parseTime(th.UpdatedAt); ok && !at.Before(since) {
			found = append(found, orphan{Kind: "thread", ID: th.ID, Title: th.Title, Link: th.Link, Status: th.Status, UpdatedAt: th.UpdatedAt})
		}
	}
	t3Fresh := r.t3Fresh()
	for _, sf := range r.sessions {
		rec := sf.rec
		if _, tracked := r.taskSessions[rec.ID]; tracked || rec.ID == "" || rec.Mayor || (rec.Thread != "" && t3Fresh) {
			continue
		}
		if sf.activity().Before(since) {
			continue
		}
		found = append(found, orphan{Kind: "session", ID: rec.ID, Title: sessionTitle(rec), UpdatedAt: sf.activity().Format(time.RFC3339)})
	}
	sortNewestFirst(found)
	return found
}

func sessionTitle(rec sessionRecord) string {
	title := rec.Title
	if title == "" {
		title = filepath.Base(rec.Cwd)
	}
	return plainText(title, 200)
}

func sortNewestFirst(found []orphan) {
	sort.SliceStable(found, func(i, j int) bool {
		a, _ := parseTime(found[i].UpdatedAt)
		b, _ := parseTime(found[j].UpdatedAt)
		return a.After(b)
	})
}

var busyStatuses = []string{"running", "queued", "starting", "preparing", "waiting"}

func (r *syncRun) findCandidates() []candidate {
	since := r.cfg.orphanSince()
	idle := time.Duration(r.cfg.OrphanIdleHours) * time.Hour
	eligible := func(id, updatedAt string) bool {
		at, ok := parseTime(updatedAt)
		if !ok || at.Before(since) || now().Sub(at) < idle {
			return false
		}
		v, judged := r.verdicts[id]
		return !judged || v.UpdatedAt != updatedAt
	}
	var found []orphan
	for _, th := range r.st.Threads {
		if _, tracked := r.threadTask[th.ID]; tracked || th.Settled || th.Snoozed || contains(busyStatuses, th.Status) || !eligible(th.ID, th.UpdatedAt) {
			continue
		}
		found = append(found, orphan{Kind: "thread", ID: th.ID, Title: th.Title, Link: th.Link, Status: th.Status, UpdatedAt: th.UpdatedAt})
	}
	for _, sf := range r.sessions {
		rec := sf.rec
		if rec.ID == "" || rec.Thread != "" || rec.Mayor || rec.LastStop == "" || !eligible(rec.ID, rec.LastStop) {
			continue
		}
		if _, tracked := r.taskSessions[rec.ID]; !tracked {
			found = append(found, orphan{Kind: "session", ID: rec.ID, Title: sessionTitle(rec), UpdatedAt: rec.LastStop})
		}
	}
	sortNewestFirst(found)
	if len(found) > r.cfg.MaxOrphansPerRun {
		found = found[:r.cfg.MaxOrphansPerRun]
	}
	candidates := make([]candidate, len(found))
	for i, o := range found {
		candidates[i] = candidate{orphan: o}
	}
	r.enrichCandidates(candidates)
	return candidates
}

const (
	flagClear = iota
	flagRaised
	flagUnknown
)

func checksFlag(rollup string) int {
	switch rollup {
	case "FAILURE", "ERROR":
		return flagRaised
	case "SUCCESS":
		return flagClear
	}
	return flagUnknown
}

func conflictFlag(mergeable string) int {
	switch mergeable {
	case "CONFLICTING":
		return flagRaised
	case "MERGEABLE":
		return flagClear
	}
	return flagUnknown
}

// A failure or a conflict belongs to a head commit, so its key carries the first seven characters of it.
// While GitHub has no answer (checks pending, mergeable unknown) the previous condition is kept as it was.
func (r *syncRun) githubConditions() []condition {
	prior := r.prev.Conditions["gh"]
	var conds []condition
	for _, p := range r.st.ReviewRequests {
		key := fmt.Sprintf("review:%s#%d", p.Repo, p.Number)
		conds = append(conds, condition{id: key, key: key, kind: "review-request", title: fmt.Sprintf("Review requested: %s#%d %s", p.Repo, p.Number, p.Title), link: p.boardURL()})
	}
	for _, p := range r.st.PRs {
		if p.Draft && !r.cfg.IncludeDrafts {
			continue
		}
		ref := fmt.Sprintf("%s#%d", p.Repo, p.Number)
		sha := p.HeadSha[:min(7, len(p.HeadSha))]
		attention := func(id, key, flag string) condition {
			return condition{id: id, key: key, kind: "pr-attention", title: fmt.Sprintf("%s %s: %s", ref, flag, p.Title), link: p.boardURL()}
		}
		for _, flag := range []struct {
			name  string
			state int
		}{{"checks-failed", checksFlag(p.Checks)}, {"conflict", conflictFlag(p.Mergeable)}} {
			prefix := "pr:" + ref + ":" + flag.name + ":"
			switch flag.state {
			case flagRaised:
				conds = append(conds, attention(prefix+sha, prefix+sha, flag.name))
			case flagUnknown:
				for _, id := range sortedKeys(prior) {
					if strings.HasPrefix(id, prefix) {
						conds = append(conds, attention(id, prior[id], flag.name))
					}
				}
			}
		}
		if p.Draft {
			continue
		}
		for _, flag := range []struct {
			name   string
			raised bool
		}{{"changes-requested", p.ReviewDecision == "CHANGES_REQUESTED"}, {"approved", p.ReviewDecision == "APPROVED"}} {
			if flag.raised {
				key := "pr:" + ref + ":" + flag.name
				conds = append(conds, attention(key, key, flag.name))
			}
		}
	}
	return conds
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (r *syncRun) t3Conditions(e t3Entry) []condition {
	var conds []condition
	for _, th := range r.st.MayorThreads {
		if e.mayor && th.Project == e.name && (th.Status == "waiting" || th.Pending > 0) {
			id := "mayor-blocked:" + th.ID
			conds = append(conds, condition{id: id, key: id + ":" + th.UpdatedAt, kind: "mayor-blocked", title: "Mayor thread is blocked on an approval: " + th.Title, link: th.Link})
		}
	}
	for _, th := range r.st.Threads {
		if !e.mayor && th.Project == e.name && th.Status == "waiting" {
			id := "waiting:" + th.ID
			conds = append(conds, condition{id: id, key: id + ":" + th.UpdatedAt, kind: "thread-waiting", title: "Thread waiting: " + th.Title, link: th.Link})
		}
	}
	return conds
}

func (r *syncRun) sourceConditions() []condition {
	var conds []condition
	for _, name := range sortedKeys(r.st.Sources) {
		s := r.st.Sources[name]
		since, ok := parseTime(s.staleSince())
		if s.Status != "stale" || !ok || now().Sub(since) <= staleItemAfter {
			continue
		}
		id := "source:" + name
		title := fmt.Sprintf("Source %s has been stale since %s: %s", name, s.staleSince(), s.Error)
		conds = append(conds, condition{id: id, key: id + ":" + s.staleSince(), kind: "source-stale", title: title})
	}
	return conds
}

func (r *syncRun) stalledConditions() []condition {
	var conds []condition
	for _, t := range stalledTasks(r.tasks, r.cfg.StallDays) {
		key := fmt.Sprintf("stalled:%s:%s", taskKey(t), day(t.s("updated")))
		conds = append(conds, condition{id: key, key: key, kind: "stalled-task", title: fmt.Sprintf("Stalled task %s: %s", taskKey(t), t.s("title"))})
	}
	return conds
}

func stalledTasks(tasks []task, stallDays int) []task {
	var stalled []task
	limit := time.Duration(stallDays) * 24 * time.Hour
	for _, t := range tasks {
		if status := t.s("status"); status != "active" && status != "review" {
			continue
		}
		if updated, ok := parseTime(t.s("updated")); ok && now().Sub(updated) > limit {
			stalled = append(stalled, t)
		}
	}
	return stalled
}

// Items follow transitions: one is created when a condition appears and resolved when it is gone.
// A stale source carries its old conditions over and decides nothing; an off source keeps none.
// A polled source that never answered, or was off at the previous run, is baselined on its first good poll: its conditions are recorded and no item is created.
// One that was stale compares against the conditions it kept.
func (r *syncRun) applyConditions(source string, conds []condition) {
	status := r.st.Sources[source].Status
	prior, seen := r.prev.Conditions[source]
	switch status {
	case "off":
		return
	case "stale":
		if seen {
			r.st.Conditions[source] = prior
		}
		return
	}
	current := map[string]string{}
	for _, c := range conds {
		current[c.id] = c.key
		if key, was := prior[c.id]; was {
			current[c.id] = key
		}
	}
	r.st.Conditions[source] = current
	if !seen {
		return
	}
	before := r.prev.Sources[source]
	baselining := status != "" && (before.Status == "off" || before.LastOK == "")
	for _, c := range conds {
		if _, was := prior[c.id]; !was && !baselining && !r.ib.hasKey(c.key, "open", "dismissed") {
			r.ib.add(inboxItem{Key: c.key, Kind: c.kind, Title: plainText(c.title, 200), Link: c.link, Source: "sync"})
			r.created++
			r.ibDirty = true
		}
	}
	for id, key := range prior {
		if _, still := current[id]; still {
			continue
		}
		for i := range r.ib.Items {
			if it := &r.ib.Items[i]; it.Key == key && it.State == "open" {
				it.State, it.Closed = "resolved", stamp()
				r.resolved++
				r.ibDirty = true
			}
		}
	}
}

func (r *syncRun) prune() {
	if last, ok := parseTime(r.st.LastPrune); ok && now().Sub(last) < pruneEvery {
		return
	}
	cutoff := now().AddDate(0, 0, -r.cfg.RetentionDays)
	live := map[string]bool{}
	kept := r.sessions[:0]
	for _, sf := range r.sessions {
		if sf.activity().Before(cutoff) {
			os.Remove(sf.path)
			continue
		}
		kept = append(kept, sf)
		live[sf.rec.ID] = true
	}
	r.sessions = kept
	trimLog(mayorPath(r.root, "runs.log"), logLines)
	trimLog(mayorPath(r.root, "denials.log"), logLines)
	trimLog(mayorPath(r.root, "calls.log"), logLines)
	pruneGuardStamps()

	t3Fresh := r.t3Fresh()
	if t3Fresh {
		for _, th := range r.st.Threads {
			live[th.ID] = true
		}
	}
	for id, v := range r.verdicts {
		at, ok := parseTime(v.At)
		if (ok && at.Before(cutoff)) || (t3Fresh && !live[id]) {
			delete(r.verdicts, id)
			r.verdictsDirty = true
		}
	}

	closedBefore := now().AddDate(0, 0, -inboxRetainDays)
	items := r.ib.Items[:0]
	for _, it := range r.ib.Items {
		if closed, ok := parseTime(it.Closed); ok && closed.Before(closedBefore) {
			r.ibDirty = true
			continue
		}
		items = append(items, it)
	}
	r.ib.Items = items
	r.st.LastPrune = stamp()
}

func pruneGuardStamps() {
	dir := filepath.Join(stateDir(), "guard")
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		data, _ := os.ReadFile(path)
		if at, ok := parseTime(strings.TrimSpace(string(data))); !ok || now().Sub(at) > pruneEvery {
			os.Remove(path)
		}
	}
}

func trimLog(path string, keep int) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := strings.Split(strings.TrimRight(string(data), "\r\n"), "\n")
	if len(lines) > keep {
		writeFileAtomic(path, []byte(strings.Join(lines[len(lines)-keep:], "\n")+"\n"))
	}
}

func (r *syncRun) writeBoard() error {
	body := r.renderBoard()
	path := filepath.Join(r.root, "BOARD.md")
	if old, err := os.ReadFile(path); err == nil && withoutStamp(string(old)) == withoutStamp(body) {
		return nil
	}
	return writeFileAtomic(path, []byte(body))
}

func withoutStamp(board string) string {
	var kept []string
	for _, line := range strings.Split(strings.ReplaceAll(board, "\r\n", "\n"), "\n") {
		if !strings.HasPrefix(line, boardStampLine) {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

func (r *syncRun) renderBoard() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Mayor board\n\n%s%s\n\n", boardStampLine, now().Format("2006-01-02 15:04"))
	b.WriteString("## Last digest\n\n")
	b.WriteString(digestLine(r.st.LastRun) + "\n\n")
	policy := loadRepoPolicy(r.root)
	numbered(&b, "Waiting on you", waitingRows(r.tasks), "")
	numbered(&b, "Merge order", r.mergeRows(policy), policy.missing())
	section(&b, "Review requests", r.reviewRows())
	section(&b, "My PRs", r.prRows())
	section(&b, "Open tasks", r.taskRows())
	section(&b, "Orphan threads and sessions", r.orphanRows())
	if len(r.cfg.Jobs) > 0 {
		section(&b, "Jobs", r.jobRows())
	}
	b.WriteString("## Pipeline health\n\n")
	for _, m := range computeHealth(healthInput{root: r.root, cfg: r.cfg, tasks: r.tasks, state: r.st, sessions: r.sessions, inbox: r.ib}) {
		b.WriteString("- " + m.line() + "\n")
	}
	b.WriteString("\n## Sources\n\n")
	for _, name := range sortedKeys(r.st.Sources) {
		b.WriteString("- " + r.sourceLine(name) + "\n")
	}
	return b.String()
}

func digestLine(run *runInfo) string {
	if run == nil {
		return "none yet"
	}
	note := run.Note
	if note == "" {
		note = run.Result
	}
	return day(run.At) + ": " + plainText(note, digestLimit)
}

func section(b *strings.Builder, title string, rows []string) {
	fmt.Fprintf(b, "## %s (%d)\n\n", title, len(rows))
	if len(rows) == 0 {
		b.WriteString("none\n\n")
		return
	}
	for i, row := range rows {
		if i == boardRows {
			fmt.Fprintf(b, "- and %d more\n", len(rows)-boardRows)
			break
		}
		b.WriteString("- " + row + "\n")
	}
	b.WriteString("\n")
}

func (r *syncRun) sourceLine(name string) string {
	s := r.st.Sources[name]
	switch s.Status {
	case "ok":
		return name + ": ok"
	case "off":
		return name + ": not configured"
	}
	lastOK := s.LastOK
	if lastOK == "" {
		lastOK = "never"
	}
	return fmt.Sprintf("%s: stale (last ok %s): %s", name, lastOK, s.Error)
}

func (r *syncRun) reviewRows() []string {
	var rows []string
	for _, p := range r.st.ReviewRequests {
		draft := ""
		if p.Draft {
			draft = ", draft"
		}
		rows = append(rows, fmt.Sprintf("[%s#%d](%s) %s (updated %s%s)", p.Repo, p.Number, p.boardURL(), plainText(p.Title, 100), day(p.UpdatedAt), draft))
	}
	return rows
}

func (r *syncRun) prRows() []string {
	var rows []string
	for _, p := range r.st.PRs {
		state := "ready"
		if p.Draft {
			state = "draft"
		}
		row := fmt.Sprintf("[%s#%d](%s) %s (%s, review %s, checks %s, %s)", p.Repo, p.Number, p.boardURL(), plainText(p.Title, 100), state, orNone(p.ReviewDecision), orNone(p.Checks), orNone(p.Mergeable))
		if key := r.prTask[p.URL]; key != "" {
			row += " task " + key
		}
		rows = append(rows, row)
	}
	return rows
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return strings.ToLower(s)
}

func (r *syncRun) taskRows() []string {
	var rows []string
	for _, t := range r.tasks {
		if !t.open() {
			continue
		}
		next := t.s("next")
		if next == "" {
			next = t.s("title")
		}
		rows = append(rows, fmt.Sprintf("%s [%s] %s: %s", taskKey(t), t.s("status"), day(t.s("updated")), clip(oneLine(next), 100)))
	}
	return rows
}

func (r *syncRun) orphanRows() []string {
	var rows []string
	for _, o := range r.st.Orphans {
		title := plainText(o.Title, 100)
		if o.Link != "" {
			title = fmt.Sprintf("[%s](%s)", title, o.Link)
		}
		row := fmt.Sprintf("%s %s (%s)", o.Kind, title, day(o.UpdatedAt))
		if o.Status != "" {
			row = fmt.Sprintf("%s %s (%s, %s)", o.Kind, title, o.Status, day(o.UpdatedAt))
		}
		if v, ok := r.verdicts[o.ID]; ok && v.UpdatedAt == o.UpdatedAt {
			row += " verdict " + v.Verdict
			if v.Note != "" {
				row += ": " + plainText(v.Note, 100)
			}
		}
		rows = append(rows, row)
	}
	return rows
}
