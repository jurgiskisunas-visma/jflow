# Using the Mayor

The Mayor watches every task, pull request, T3 thread and Claude session you have, and tells you what needs you. It is opt-in and off by default, and runs from the same `jplan` binary as the ledger. This page is how to use it; the build log is in [how-it-works.md](how-it-works.md).

## The idea in four lines

- **Crons watch, models act.** A scheduler runs a Go program every 10 minutes. It costs no tokens.
- **The ledger knows, not a chat.** There is no long-lived Mayor session to rot or die; every run starts fresh and reads files.
- **One short model run per working day** judges only what the sensors could not: was that untracked session an idea, unfinished work, or nothing?
- **It proposes, you decide.** The Mayor cannot edit a repo, post anywhere or merge. It writes a board and an inbox.

## How it works

```mermaid
flowchart TB
    subgraph work [Your work]
        T1[jflow task]
        T2[jflow task]
        S1[session without a task]
        PR[pull requests]
    end
    H[jplan hook: one record per session] --> ST
    work --> H
    SY[jplan sync, every 10 minutes, no tokens] --> ST[(ledger, state.json, session records)]
    PR --> SY
    ST --> BO[BOARD.md]
    ST --> IN[inbox]
    ST --> HE[health: 8 metrics]
    D[Daily run 09:30, Sonnet, sandboxed] -->|reads the brief| ST
    D -->|verdicts and digest| BO
    D -->|ideas, unfinished work, health proposals| IN
    BO --> Y((You, 3 minutes a day))
    IN --> Y
```

| Part | Runs | Cost | Does |
|---|---|---|---|
| `jplan hook` | At every session start and stop | Under 100 ms, no tokens | Writes one record per Claude session. `jplan new`, `set` or `event` inside a session links it to that task. A session that never touches `jplan` is an orphan. |
| `jplan sync` | Every 10 minutes, from the OS scheduler | No tokens | Polls GitHub and T3, joins them with the ledger, rewrites `BOARD.md` (waiting list, merge order, jobs), writes the Slack draft, and raises inbox items on transitions only. |
| `jplan health` | Inside every sync | No tokens | Eight pipeline metrics on the board; a tripped one is flagged for the daily run. |
| Daily run | 09:30 on working days | One fresh Sonnet session, target under 150K weighted tokens | Runs `jplan reconcile apply`, gives each idle orphan a verdict, files at most two health proposals, writes a digest of at most 120 words, or "Nothing to report." |
| Jobs | After the daily run, when enabled | One headless session per due job | Unattended work from approved tasks, up to a draft PR; see "Night jobs" below. |

## Install

From the repo root, after `install.ps1`. The entry scripts need Go; they build the binary and pass the arguments on.

```powershell
.\mayor.ps1 install runner=t3 dry-run   # prints every change, makes none
.\mayor.ps1 install runner=t3           # Windows, daily run as a T3 scheduled task
./mayor.sh install runner=claude        # Linux, macOS, or Windows without T3
```

Install copies `jplan` into `~/.claude/bin` (and removes an old `jmayor` binary), adds the `jplan hook` entries to SessionStart and Stop in `settings.json` (backed up first, everything else left byte for byte), registers the `jmayor-sync` task (the name is kept so older installs update in place), writes the job prompts to `~/.claude/mayor/jobs/`, and creates `<planning root>/_mayor/config.json` with `"enabled": false` and both jobs off.

Then:

1. In the config, fill `t3Projects` with the T3 project paths to watch (runner `t3` only).
2. Runner `t3`: follow the printed steps (add `<planning root>/_mayor/run` as a T3 project, open one pinned thread named `Mayor` on Sonnet, paste the printed text that creates the `jmayor: daily` schedule), then run `.\mayor.ps1 guard`.
3. Set `"enabled": true`.
4. `.\mayor.ps1 status` shows the binaries, hooks, tasks, guard and each T3 project.

## The daily look

About three minutes.

```sh
jplan inbox                        # open items
jplan inbox accept 4               # I will act on this
jplan inbox accept 4 missed        # and I would have missed it without the Mayor
jplan inbox dismiss 5 "not mine"   # noise; counts against the Mayor's dismissed ratio
jplan inbox all                    # history
```

`<planning root>/BOARD.md` is the whole picture on one page. A real one, with names changed:

```markdown
# Mayor board

Updated: 2026-11-18 09:22

## Last digest

Two new inbox items, one review request and one failed check. Three verdicts, one idea, two nothing. No health items filed.

## Review requests (1)

- [acme/infra#1757](https://github.com/acme/infra/pull/1757) PROJ-74 enable key ring persistence (updated 2026-11-16)

## My PRs (2)

- [acme/core#9569](https://github.com/acme/core/pull/9569) PROJ-73 Export telemetry over OTLP (draft, review required)
- [acme/billing#412](https://github.com/acme/billing/pull/412) PROJ-80 Retry failed document generation (checks failing)

## Open tasks (2)

- demo/PROJ-101 [active] 2026-11-18: plan gate
- demo/pricing-question [waiting] 2026-11-18: owner picks option

## Orphan threads and sessions (1)

- session demo (2026-11-18)

## Pipeline health

- pattern-without-improvement: 0 (limit over 0) ok
- gate-failures-14d: 0 (limit over 3) ok
- rework-max-per-task: 0 (limit over 2) ok
- stalled-tasks: 0 (limit over 2) ok
- orphan-ratio-14d: 1/0 (under 10) (limit informational) ok
- inbox-dismissed-ratio: 0/0 (under 10) (limit over 0.5, at least 10) ok
- mayor-tokens-per-day-7d: 0 (limit over 150000) ok
- daily-run-missed: 0 (limit over 1) ok

## Sources

- gh: ok
- t3: not configured
```

## What lands in the inbox

| Kind | Raised when | By |
|---|---|---|
| `review-request` | A PR starts requesting your review | sync |
| `pr-attention` | One of your PRs gets a failed check or a conflict (once per head commit) | sync |
| `thread-waiting` | A T3 thread waits for your answer | sync |
| `mayor-blocked` | The Mayor's own run hangs on an approval card | sync |
| `stalled-task` | A ledger task has not moved for `stallDays` (default 3) | sync |
| `source-stale` | GitHub or a T3 project has not answered for over an hour | sync |
| `orphan` | An untracked session or thread was judged unfinished or waiting on you | daily run |
| `health` | A pipeline metric tripped; the item carries evidence and one proposed change | daily run |

The first sync after install only records a baseline, so existing PRs and requests do not flood the inbox. Items are raised on what changes after that.

## Sessions without a task

Not every session needs a ledger task, and the Mayor does not force one. Once an orphan has been idle for `orphanIdleHours` (default 20), the daily run reads its last lines and gives one verdict:

| Verdict | Result |
|---|---|
| `nothing` | Recorded, not shown |
| `idea` | One sentence goes to `IDEAS.md` with a link back |
| `unfinished` | Inbox item "Unfinished: ..." |
| `waiting-on-owner` | Inbox item "Waiting on you: ..." |
| `unknown` | Recorded; the tail was not enough to decide |

A verdict is stored with the session's last change, so an orphan is read once and judged again only when it changes.

## The pipeline reviews itself

Every sync computes eight metrics from the ledger and the Mayor's own logs: patterns with no recorded improvement, gate failures, rework rounds, stalled tasks, the orphan ratio (shown, never trips), the inbox dismissed ratio, the Mayor's tokens per day, and missed daily runs. That costs nothing. Only when one trips does the daily run gather the evidence and file one inbox item with one proposed change. You apply it through jflow's Improve step; the Mayor never changes a skill, hook or rule itself.

## What the Mayor cannot do

The daily run starts in `<planning root>/_mayor/run`, where a PreToolUse hook denies every tool call except reading its own prompt folder and one `jplan` command from a fixed list. No `git`, no `gh`, no edits, no MCP, no plugins. Denied calls go to `_mayor/denials.log`, allowed ones to `_mayor/calls.log`. The run refuses to start unless the hook stamped the session in the last two minutes, so a guard that failed to load stops the run instead of leaving it open. Text from pull requests and threads reaches the model only as marked data, and reaches the board only as plain text.

## Switch it off

```powershell
# instant: set "enabled": false in <planning root>/_mayor/config.json
.\mayor.ps1 remove          # hooks, tasks, binary, board; restores the previous jplan
.\mayor.ps1 remove purge    # also session records and _mayor
```

After `remove` with runner `t3`, delete the `jmayor: daily` schedule in T3 by hand; the command prints the text.

## The morning page

Every sync rewrites three sections of `BOARD.md` for you:

- **Waiting on you.** Tasks in status `waiting`, oldest first, numbered, with their age and their `next`. Answer the whole list in one message: "1 approve B, 2 drop, 3 ready".
- **Merge order.** Your non-draft PRs that are approved and green. A PR stacked on another comes after it, then the oldest first. Each row shows its base and whether auto-merge is on.
- **Jobs.** The last result of each night job.

When one of your PRs needs reviewers, the sync also writes `_mayor/drafts/slack-<date>.md`: the PR, its link and the reviewers from the profile's `prReviewers`. It is a draft and is never sent. `prReviewers` and `autoMerge` come from the profiles, per repo; when no profile sets them, the board says so once.

## Night jobs

Three jobs ship in the config, all off:

| Job | Every | What it does | Never |
|---|---|---|---|
| `flag-rollout` | day | finds rolled-out flags with removal tickets and runs the self-approving flag-removal tasks through `/jflow` up to a draft PR with green CI | marks ready, merges, writes Jira or Slack, touches shared environments |
| `audit` | week | runs `/ponytail-audit` read-only on one profile repo (rotating) and writes ticket drafts into a ledger task | changes code |
| `ai-radar` | day | reads new posts in the Slack channels listed in `_mayor/jobs/ai-radar/channels.json`, judges each as adopt, imitate, watch or skip against what jflow already does, and writes at most 3 candidate drafts a day into the standing task `personal/ai-radar` | installs or runs what a post links, changes jflow, writes Jira or Slack |

`ai-radar` needs the standing task (`jplan new personal ai-radar type=investigate`) and a `channels.json` such as `{"channels": [{"id": "C04QB7EM2NM", "name": "#ai-tools-for-developers", "lastTs": ""}]}`; an empty `lastTs` reads the last 7 days. Take a candidate you want through `/jflow`.

Switch one on with `"enabled": true` in its entry of `jobs` in `_mayor/config.json`. Watch the first three runs before trusting it.

- **When they run.** A job runs after the daily run, in its own folder `_mayor/jobs/<name>/`, with `--max-turns` from its entry and a 45-minute limit. With runner `t3`, schedule `jplan mayor run jobs` yourself.
- **Before a job.** Preflight needs at least 10 GB free on the planning-root drive, and per job, a working `az` token or `docker`. A failed preflight skips the job and says why.
- **What counts as success.** The headless result is `success`, `is_error` is false, there are no permission denials, and the process exited 0. Anything else is a failure, with the reason on the board.
- **An unsettled question.** The job commits to its branch, sets the task to `waiting` with the question as `next`, and never pushes. The question then shows up on your morning page.

## Settings

`<planning root>/_mayor/config.json`:

| Key | Default | Meaning |
|---|---|---|
| `enabled` | `false` | Master switch; when false every Mayor command except `setup` does nothing and the guard denies everything |
| `runner` | `t3` when the `t3` command exists, else `claude` | What starts the daily run |
| `t3Projects` | `[]` | T3 project paths whose threads are listed |
| `orphanIdleHours` | `20` | Idle time before an orphan is judged |
| `maxOrphansPerRun` | `10` | Cap per daily run |
| `stallDays` | `3` | Days without change before a task counts as stalled |
| `retentionDays` | `30` | Session records older than this are pruned; logs are capped at 500 lines |

## Not built yet

Friction mining is now `jplan mine`, read by Improve each week. Automatic launch of `/jpeerreview` for a new review request, nudging a stuck thread, and auto-merge behind a deterministic gate are phase 2 and 3. They wait for the trial result. Linux and macOS are cross-compiled but not run.
