# Using the Mayor

The Mayor watches every task, pull request, T3 thread and Claude session you have, and tells you what needs you. It is a trial on branch `trial/jmayor`, opt-in and off by default. The exact rules of each part are in the [README](../README.md#mayor); this page is how to use it.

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
    H[jmayor hook: one record per session] --> ST
    work --> H
    SY[jmayor sync, every 10 minutes, no tokens] --> ST[(ledger, state.json, session records)]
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
| `jmayor hook` | At every session start and stop | Under 100 ms, no tokens | Writes one record per Claude session. `jplan new`, `set` or `event` inside a session links it to that task. A session that never touches `jplan` is an orphan. |
| `jmayor sync` | Every 10 minutes, from the OS scheduler | No tokens | Polls GitHub and T3, joins them with the ledger, rewrites `BOARD.md`, and raises inbox items on transitions only. |
| `jmayor health` | Inside every sync | No tokens | Eight pipeline metrics on the board; a tripped one is flagged for the daily run. |
| Daily run | 09:30 on working days | One fresh Sonnet session, target under 150K weighted tokens | Gives each idle orphan a verdict, files at most two health proposals, writes a digest of at most 120 words, or "Nothing to report." |

## Install

From the repo root on `trial/jmayor`. The entry scripts need Go; they build the binary and pass the arguments on.

```powershell
.\mayor.ps1 install runner=t3 dry-run   # prints every change, makes none
.\mayor.ps1 install runner=t3           # Windows, daily run as a T3 scheduled task
./mayor.sh install runner=claude        # Linux, macOS, or Windows without T3
```

Install copies `jmayor` and `jplan` into `~/.claude/bin`, adds the SessionStart and Stop hooks to `settings.json` (backed up first, everything else left byte for byte), registers the `jmayor-sync` task, and creates `<planning root>/_mayor/config.json` with `"enabled": false`.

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

The daily run starts in `<planning root>/_mayor/run`, where a PreToolUse hook denies every tool call except reading its own prompt folder and one `jmayor` command from a fixed list. No `git`, no `gh`, no edits, no MCP, no plugins. Denied calls go to `_mayor/denials.log`, allowed ones to `_mayor/calls.log`. The run refuses to start unless the hook stamped the session in the last two minutes, so a guard that failed to load stops the run instead of leaving it open. Text from pull requests and threads reaches the model only as marked data, and reaches the board only as plain text.

## Switch it off

```powershell
# instant: set "enabled": false in <planning root>/_mayor/config.json
.\mayor.ps1 remove          # hooks, tasks, binary, board; restores the previous jplan
.\mayor.ps1 remove purge    # also session records and _mayor
```

After `remove` with runner `t3`, delete the `jmayor: daily` schedule in T3 by hand; the command prints the text.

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

## Not in this trial

Weekly friction mining across sessions, automatic launch of `/jpeerreview` for a new review request, nudging a stuck thread, and auto-merge behind a deterministic gate are phase 2 and 3. They wait for the trial result. Linux and macOS are cross-compiled but not run.
