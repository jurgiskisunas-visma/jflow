# PR follow-up loop and merge gate Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** jflow owns a PR until it is merged. A follow-up Workflow triages, fixes, reviews and replies. `jplan feedback` blocks a merge while feedback is open, and it renders an HTML overview.

**Architecture:**
- A new `jplan feedback` command (Go) reads the PR's feedback through `gh api graphql` and `gh pr view`. It matches each item against `<task>/feedback.md`, prints text, JSON or HTML, and exits 1 while items are open.
- `user-guard.ps1` calls it before `gh pr merge`.
- A new Workflow `jflow-followup.js` runs the loop. The cards (`followup.md`, `pr.md`) wire it in.

**Tech Stack:** Go 1.27 (stdlib only), PowerShell 7 hook, Workflow JS, Markdown cards.

**Spec:** `docs/superpowers/specs/2026-12-15-pr-followup-design.md`

## Global Constraints

- No new Go dependencies. `gh` is called only through `execCmd`.
- The hook fails into "ask", never into "allow", when the feedback check cannot run. It still fails open, with exit 0, on an unreadable payload, as it does today.
- The force marker is exactly the text `JFLOW_FORCE_MERGE=` anywhere in the command.
- Every disposition except `noise` needs an `https://` reply URL.
- `jplan help` must list `jplan feedback`, because `docs_test.go` checks it.

## Review Focus

1. **A PR with more than 100 threads or comments.** The output says `truncated at 100` and the PR counts as open; a cap must never look like "clear". Test: `TestFeedbackTruncationKeepsItOpen`.
2. **A PR author who also posts review comments, as replies.** These are not items. Test: in `TestFeedbackClassifiesItems`.
3. **A review whose body is only whitespace.** It is not an item. Test: in `TestFeedbackClassifiesItems`.
4. **`gh pr merge` with a number and no `--repo`.** The hook resolves the PR URL with `gh pr view <n> --json url` in the payload's `cwd`. Test: hook case with a stub.
5. **A `feedback.md` line with a disposition but no URL.** The item stays open with the note `needs reply URL`. Test: `TestFeedbackLedgerLineValidation`.

---

### Task 1: `jplan feedback` (Go)

**Files:**
- Create: `jplan/feedback.go`
- Create: `jplan/feedback_html.go`
- Test: `jplan/feedback_test.go`
- Modify: `jplan/main.go`
  - add `case "feedback": return cmdFeedback(root, pos, kv, out)` next to `case "pr"`
  - add a usage line after the `jplan pr` line
  - add `decisions.md` and `feedback.md` to the `seed` map in `cmdNew`

**Interfaces:**
- Produces: the CLI `jplan feedback <key|pr-url> [json=1] [html=<path>]`.
  - **Exit codes:** 0 when every PR has zero open items; 1 (`exitError`) when any are open or the lookup failed.
  - **Text output, per PR:**
    - `<url>`
    - `  open N of M (threads a, reviews b, comments c)`
    - one line per open item: `  OPEN <kind> <id> by <author> [<path>:<line>] "<excerpt 120>" <url>[ note]`
  - **Final line:** `feedback clear` or `feedback open: N`.
  - **`json=1`** prints `{"open":N,"prs":[{"url","state","head","checks":{"passed":n,"failed":[..],"pending":[..]},"truncated":bool,"items":[{"id","kind":"thread|review|comment","author","url","path","line","outdated","excerpt","status":"open|resolved|fixed|answered|declined|deferred|noise","evidence","note"}]}]}`. It prints that instead of the text and keeps the same exit code.
  - **`html=<path>`** also writes a self-contained HTML page: no external assets, inline CSS, light and dark through `prefers-color-scheme`. The page has a header with the PR state and draft flag, a check pill row, and a table of items colour-coded by status with links. An open count of 0 shows a green "merge gate clear" banner; otherwise a red banner says "N open - merge blocked".
- Key resolution: an argument that starts with `https://` is a PR URL. The task is the one whose `pr` field contains that URL; it may be absent. Any other argument goes through `find(root, key)`, and `prURLs(t.s("pr"))` gives the PRs.
- GraphQL (one `gh api graphql` call per PR, with `-f query=...`, `-F owner=`, `-F name=`, `-F number=`): `pullRequest { author{login} reviewThreads(first:100){totalCount nodes{id isResolved isOutdated path line comments(first:1){nodes{author{login} body url}}}} reviews(first:100){totalCount nodes{id state body url author{login}}} comments(first:100){totalCount nodes{id body url author{login}}} }`. State and checks come from the existing `gh pr view <url> --json prFields`, using `checkOutcome`.

- [ ] **Step 1: Write the failing tests in `jplan/feedback_test.go`.** Fake `execCmd` in the style of `fakeGH` in `pr_test.go`: answer `gh pr view` with `prJSON(...)` and `gh api graphql` with fixture JSON.
  - `TestFeedbackClassifiesItems`. Fixture:
    - one unresolved thread by `mihai`
    - one resolved thread
    - an APPROVED review by `mihai` whose body is "Before merge: make X internal"
    - a COMMENTED review whose body is `"  "`
    - an issue comment by `claude[bot]`
    - an issue comment by the PR author

    Expect exit code 1, `open 3 of 4`, the three OPEN lines, and no line for the author's comment or the empty review.
  - `TestFeedbackLedgerClosesItems`. `feedback.md` holds `- <threadId> fixed abc1234 https://github.com/o/r/pull/1#discussion_r1`, `- <reviewId> declined D2 https://github.com/o/r/pull/1#issuecomment-2` and `- <commentId> noise CI status summary`. Expect exit 0 and `feedback clear`.
  - `TestFeedbackLedgerLineValidation`. `- <reviewId> answered see thread`. Expect the item to stay open, with the note `needs reply URL`.
  - `TestFeedbackTruncationKeepsItOpen`. `reviewThreads.totalCount` is 101 and every node is resolved. Expect exit code 1 and `truncated at 100`.
  - `TestFeedbackJSONAndHTML`. With `json=1`, the output unmarshals and `open` is 3. With `html=<tmp>/f.html`, the file contains `merge blocked` and the review's URL.
  - `TestFeedbackByURLWithoutTask`. The argument is a PR URL that no task has. Only resolved threads count as closed.
  - `TestNewSeedsDecisionsAndFeedback`. After `jplan new`, `decisions.md` starts with `# Decisions` and `feedback.md` starts with `# Feedback`.
- [ ] **Step 2:** In `jplan/`, run `go test ./... -run 'Feedback|NewSeeds'`. Expect FAIL: undefined `cmdFeedback`.
- [ ] **Step 3: Implement.**
  - **In `feedback.go`:**
    - `type feedbackItem struct{ID, Kind, Author, URL, Path string; Line int; Outdated bool; Excerpt, Status, Evidence, Note string}`
    - `func fetchFeedback(url string) (prStatus, []feedbackItem, bool /*truncated*/, error)`
    - `func applyLedger(items []feedbackItem, ledger string) []feedbackItem`. The ledger regex is `(?m)^- (\S+) (fixed|answered|declined|deferred|noise)\b(.*)$`.
    - `func cmdFeedback(root string, pos []string, kv map[string]string, out io.Writer) error`
    - Owner, name and number are parsed from the URL `https://github.com/<o>/<n>/pull/<num>`.
    - `plainText` cleans every string that comes from GitHub.
  - **In `feedback_html.go`:** `func renderFeedbackHTML(prs []feedbackPR) []byte`, using `html/template`.
  - **Seeds:**
    - `decisions.md`: `# Decisions\n\nOne entry per decision: ## D<n> <title>, then Decision, Why, Rejected, By (human|planner|review|triage), Date.\n`
    - `feedback.md`: `# Feedback\n\nOne line per PR feedback item: - <nodeId> <fixed|answered|declined|deferred|noise> <evidence>. Every disposition but noise carries the reply URL.\n`
- [ ] **Step 4:** In `jplan/`, run `go test ./...`. Expect `ok`.
- [ ] **Step 5:** `go build -o ~/.claude/bin/jplan.exe .` is not run here. The install step builds it.
- [ ] **Step 6:** Commit `jplan/feedback.go jplan/feedback_html.go jplan/feedback_test.go jplan/main.go` with the message `jplan feedback: open PR feedback vs the task ledger, text/json/html`.

### Task 2: Merge gate in `user-guard.ps1`

**Files:**
- Modify: `claude/hooks/user-guard.ps1`, the section 3a `gh pr ... merge` branch
- Test: `claude/hooks/tests/user-guard.tests.ps1`

**Interfaces:**
- Consumes: the `jplan feedback <url>` exit code (0 or 1) and its stdout, from Task 1.
- Test seam: when `$env:JFLOW_FEEDBACK_STUB` is set, the hook does not call `gh` or `jplan`. The stub's value is `<exitcode>|<text>`.

- [ ] **Step 1: Add test cases.** The harness passes an optional 4th element as the stub value, setting `$env:JFLOW_FEEDBACK_STUB` for that case and clearing it afterwards.
  - `@('deny','Bash','gh pr merge 202 --merge','1|OPEN review R1 by mihai')`
  - `@('ask','Bash','JFLOW_FORCE_MERGE="owner accepts" gh pr merge 202','1|OPEN review R1')`, where the ask reason contains `FORCE MERGE`
  - `@('ask','Bash','gh pr merge 202 --squash','0|feedback clear')`
  - `@('ask','Bash','gh pr merge 202 --auto','err|jplan not found')`
  - The existing `gh pr merge 123 --squash` case gets the stub `0|feedback clear`.
- [ ] **Step 2:** Run `pwsh -NoProfile -File claude/hooks/tests/user-guard.tests.ps1`. Expect the new deny and force cases to FAIL.
- [ ] **Step 3: Implement.**
  - Before the generic `Ask` for `merge`, call `Test-MergeFeedback $cmd $payload.cwd`.
  - That function resolves the URL in one of two ways:
    - Command has a URL: use it.
    - Otherwise: run `gh pr view <num> [--repo r] --json url -q .url` in that cwd.
  - It then runs `jplan feedback <url>`. `jplan` comes from PATH, else `$HOME/.claude/bin/jplan(.exe)`.
  - Exit 1 without the marker: `Deny` with `BLOCKED: open PR feedback (merge gate).`, then the first 15 lines of output, then `Address it (jflow follow-up), or get the owner's explicit yes and prefix JFLOW_FORCE_MERGE="<reason>".`
  - Exit 1 with the marker: `Ask` with `FORCE MERGE ignoring open feedback:` followed by the lines.
  - Exit 0: `Ask` with `gh pr merge, feedback clear`.
  - Anything else: `Ask` with `gh pr merge, feedback check failed: <msg>`.
- [ ] **Step 4:** Run the tests. Expect `0 failed`.
- [ ] **Step 5:** Commit the two hook files with the message `user-guard: block gh pr merge while PR feedback is open`.

### Task 3: Follow-up Workflow `claude/workflows/jflow-followup.js`

**Files:**
- Create: `claude/workflows/jflow-followup.js`
- Modify: `claude/workflows/jflow-review.js`. The coordinator prompt reads `${taskDir}/decisions.md` as well as `plan.md`, and appends each dismissal that has a reason as a `D<n>` entry with `By: review`.

**Interfaces:**
- **args:** `{key, taskDir, worktree, input?}`. `input` is the owner's message, as plain text.
- **Returns:** one of these
  - `{result:'nothing open'}`
  - `{stop:true, ask:[{id,question,recommendation}], triage}`
  - `{stop:true, error, ...}`
  - `{result:'replies drafted', head, pushed:true, replies:[{id,url,kind,body,disposition,evidence,resolve}], repliesFile}`
- **Phases:**
  - **Collect.** Effort `low`, `model:'haiku'`. Runs `jplan feedback <key> json=1` and `jplan tier <key>`.
  - **Triage.** Uses the session model. It writes `notes/feedback-triage.md` first, then appends `decline` decisions to `decisions.md`.
  - **Fix.** `agentType:'j-the-implementer'`. Commits each item, then runs `jplan verify <key>`.
  - **Review.** When the tier effort is `max`: `workflow('jflow-review', {key,taskDir,worktree})`. Otherwise one reviewer pass on `<headBefore>..HEAD`, plus a fix round, 2 rounds at most.
  - **Reply.** `git push`, checks that the remote head equals the local head, then drafts the replies into `notes/replies-<head>.md`.
- **Triage rules in the prompt:**
  - Verify each item against the code before classifying it.
  - No performative agreement.
  - An item that a `D<n>` in `decisions.md` already settles is `decline`, citing it, unless the item brings a new fact. Then it is `ask`.
  - An item that is design-level or changes scope is `ask`.
  - A bot status or summary with no request is `noise`.
  - `defer` needs a follow-up ticket draft in `notes/`.
- **Reply rules:**
  - A `fix` reply reads `Fixed in <sha>: <what changed>`.
  - A `decline` reply gives the reason and `(decision D<n>)`.
  - A `defer` reply names the ticket draft.
  - At most 4 lines. No thanks, no "you're right".
  - `resolve` is true only for `fix` and `noise` threads.

- [ ] **Step 1:** Write the script, modelled on `jflow-review.js`. It must have `export const meta` with the phases Collect, Triage, Fix, Review and Reply, and use schemas for every agent.
- [ ] **Step 2:** Run `node --check` on a copy with `export const meta` stripped, wrapped in an async function. Expect no syntax error.
- [ ] **Step 3:** Commit `claude/workflows/jflow-followup.js claude/workflows/jflow-review.js` with the message `jflow-followup workflow: triage, fix, light review, reply`.

### Task 4: Cards, skill, docs

**Files:**
- Create: `claude/skills/jflow/cards/followup.md`
- Modify:
  - `claude/skills/jflow/cards/pr.md`, the Land section
  - `claude/skills/jflow/SKILL.md`: the stage table, the Plan gate line "Record the human's choice under Decisions in `plan.md`", the "Do not break" list and the task-folder list
  - `docs/usage.md`

- [ ] **Step 1: `followup.md`.** It is the stage card `followup`.
  - **Trigger:** any PR wake (checks, review, comment) or an owner message while a PR exists. The message goes in as `input`.
  - **Steps:**
    1. Run `jplan pr <key>` and `jplan feedback <key> html=<taskDir>/scratch/pr.html`. In T3, show the page with `html_preview` and then `html_render`; elsewhere, give its path.
    2. Classify a red check with the `fix-red-pr` classes. Rerun FLAKY or INFRA once and record a `gate-failure`. Send a PR_BUG as an item.
    3. Run the Workflow `jflow-followup`.
    4. For `ask`: stop and ask, in one round, with recommendations.
    5. Show the reply batch and post it once. The hook asks the owner.
    6. Resolve the threads marked `resolve`, unless the profile has `resolveThreads: "commenter"`.
    7. Append one `feedback.md` line per item, with the reply URL.
    8. Run `jplan feedback <key>` again, then render again.
    9. Keep the watch on.
  - A scope change goes to the human as a new task.
- [ ] **Step 2: `pr.md` Land.**
  - The watch starts as soon as the draft PR exists, with `until:"merged"`. It is never removed when checks go green or the PR is approved; only when the PR is merged or closed, or the human says stop.
  - Every wake goes to `cards/followup.md`.
  - Before any merge: `jplan pr <key>` passes and `jplan feedback <key>` exits 0. Otherwise the open items go to the human, together with the question "force merge ignoring these?"
- [ ] **Step 3: `SKILL.md`.**
  - Add the row `followup | followup.md | you, jflow-followup Workflow | feedback.md clear, replies posted` after `pr`.
  - The Plan gate records to `decisions.md`.
  - Add a "Do not break" line: no merge while `jplan feedback` reports open items, unless the human forces it with those items shown.
  - The task folder includes `decisions.md` and `feedback.md`.
- [ ] **Step 4: `docs/usage.md`.** Add the follow-up paragraph after the PR section.
- [ ] **Step 5:** In `jplan/`, run `go test ./...`, which includes the docs test. Expect `ok`.
- [ ] **Step 6:** Commit the cards, `SKILL.md` and `docs/usage.md` with the message `jflow: follow-up stage, watch until merged, decisions.md`.

### Task 5: Install and smoke test

- [ ] Run `pwsh -File install.ps1` from the worktree. It copies `claude/` and builds `jplan`. Expect `jplan.exe` to be rebuilt and the workflows to be copied.
- [ ] Run `jplan feedback https://github.com/Visma-AO-Solutions-AdvisoryTools/common.common/pull/202`. Expect exit 1, listing Mihai's APPROVED review body, since PR #202 has no `feedback.md` lines.
- [ ] Render `html=` for PR #202 and show it with `html_render`.
