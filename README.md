# jflow

An agentic development workflow for Claude Code: a task ledger (`jplan`), a pipeline (`/jflow`), safety hooks, agents, skills and the plugin sets they rely on. This repo is the source of truth; `~/.claude` holds an installed copy.

Runs on Windows, macOS and Linux. What you type and where you are asked is in [docs/usage.md](docs/usage.md). The idea, the build log and the improvement paths are in [docs/how-it-works.md](docs/how-it-works.md).

## Why

Mining five weeks of the owner's own Claude sessions (to 2026-11-11) gave three numbers. Each one became a part of the design.

| Finding | What it showed | The part that answers it |
|---|---|---|
| 65% of all weighted tokens sat in nine chat sessions older than a week | The task lived in the chat | The ledger: state in files, one task per session |
| "What's left?" was asked 17 times | Nobody, human or agent, knew the state | A status and a `next` line per task: `jplan ls` |
| 15 stray PR approvals from one prompt | Nothing stood between the agent and the outside | Gates in hooks and scripts, not in prompts |

## The idea

The agent writes the code. You decide twice: once at the plan, before anything is written, and once at the evidence, before anything is merged. Between those two points nothing depends on the agent remembering an instruction. Every gate is a hook or a script.

## How one task moves

![The jflow pipeline: a task moves as a dot through eleven stops, two of them gates that wait for you](docs/img/pipeline.svg)

The white dot is one task. The two amber stops are yours. The dashed arc is the fix loop.

| Stop | Ledger status | What happens |
|---|---|---|
| Intake | `todo` | The task gets a folder in the ledger |
| Plan | `active` | The planner reads the code and writes `plan.md` |
| **Plan gate** | `waiting` | The task does not move until you approve the plan |
| Implement, Verify, Review | `active` | Code in a worktree, the project's own build and tests, review at a depth that follows risk. Findings go back to Implement, three rounds at most |
| Validate, Draft PR | `active`, then `review` | A check on a running stack, then a draft PR |
| **Evidence gate** | `waiting` | You read the evidence before the PR leaves draft |
| Close, Improve | `done` | After merge the task closes. Improve reads the statistics across tasks and proposes one change to the workflow |

Every stop writes its state to the ledger (`task.json`, `plan.md`, `evidence/`, `handoff.md`), so a fresh session picks the task up from the files alone.

## Many tasks at once

![Six task lanes fan out from one point; two amber dots are parked at a gate, one dashed lane is a session with no task](docs/img/many.svg)

One task is easy to hold in your head. In practice several run at once, each in its own thread, and each stops at a different gate. `jplan ls` lists every open task with its status and what it waits for.

The Mayor is an opt-in overseer for exactly this: a small program that the OS scheduler starts every 10 minutes, at zero tokens, to join GitHub, threads, sessions and the ledger into one board and an inbox. It is on trial on branch `trial/jmayor` and is not part of `main` until the trial has passed.

## Measured so far

- First task through `/jflow`: a CI run for a pull request went from 36 to 41 minutes down to 18m31s, with the same 8,163 tests.
- The ledger tool takes 25 ms per call, against 343 to 538 ms for the PowerShell script it replaced. That is cheap enough to update after every stage.

## Why

Mining five weeks of the owner's own Claude sessions (to 2026-11-11) gave three numbers. Each one became a part of the design.

| Finding | What it showed | The part that answers it |
|---|---|---|
| 65% of all weighted tokens sat in nine chat sessions older than a week | The task lived in the chat | The ledger: state in files, one task per session |
| "What's left?" was asked 17 times | Nobody, human or agent, knew the state | A status and a `next` line per task: `jplan ls` |
| 15 stray PR approvals from one prompt | Nothing stood between the agent and the outside | Gates in hooks and scripts, not in prompts |

## The idea

The agent writes the code. You decide twice: once at the plan, before anything is written, and once at the evidence, before anything is merged. Between those two points nothing depends on the agent remembering an instruction. Every gate is a hook or a script.

## How one task moves

![The jflow pipeline: a task moves as a dot through eleven stops, two of them gates that wait for you](docs/img/pipeline.svg)

The white dot is one task. The two amber stops are yours. The dashed arc is the fix loop.

| Stop | Ledger status | What happens |
|---|---|---|
| Intake | `todo` | The task gets a folder in the ledger |
| Plan | `active` | The planner reads the code and writes `plan.md` |
| **Plan gate** | `waiting` | The task does not move until you approve the plan |
| Implement, Verify, Review | `active` | Code in a worktree, the project's own build and tests, review at a depth that follows risk. Findings go back to Implement, three rounds at most |
| Validate, Draft PR | `active`, then `review` | A check on a running stack, then a draft PR |
| **Evidence gate** | `waiting` | You read the evidence before the PR leaves draft |
| Close, Improve | `done` | After merge the task closes. Improve reads the statistics across tasks and proposes one change to the workflow |

Every stop writes its state to the ledger (`task.json`, `plan.md`, `evidence/`, `handoff.md`), so a fresh session picks the task up from the files alone.

## Many tasks at once

![Six task lanes fan out from one point; two amber dots are parked at a gate, one dashed lane is a session with no task](docs/img/many.svg)

One task is easy to hold in your head. In practice several run at once, each in its own thread, and each stops at a different gate. `jplan ls` lists every open task with its status and what it waits for.

The Mayor is an opt-in overseer for exactly this: a small program that the OS scheduler starts every 10 minutes, at zero tokens, to join GitHub, threads, sessions and the ledger into one board and an inbox. It is on trial on branch `trial/jmayor` and is not part of `main` until the trial has passed.

## Measured so far

- First task through `/jflow`: a CI run for a pull request went from 36 to 41 minutes down to 18m31s, with the same 8,163 tests.
- The ledger tool takes 25 ms per call, against 343 to 538 ms for the PowerShell script it replaced. That is cheap enough to update after every stage.

## New machine

1. Install Claude Code and sign in.
2. Install PowerShell 7 (`pwsh`). The installer and the hooks are PowerShell on every platform.
   - Windows: `winget install Microsoft.PowerShell`
   - macOS: `brew install powershell`
   - Linux: see https://learn.microsoft.com/powershell/scripting/install/installing-powershell-on-linux
3. Install `git` and `gh`, then `gh auth login`. Windows and macOS: the installer installs both when they are missing. Linux: install them with your package manager.
4. Clone and install:

```sh
gh repo clone jurgiskisunas-visma/jflow
pwsh -File jflow/install.ps1
```

5. Open a new terminal and restart Claude Code.
6. Do the steps under "Not automated".

`install.ps1` is safe to re-run. It adds the marketplaces and plugins from `plugins.json`, copies `claude/` into `~/.claude` (a differing file is backed up to `~/.claude/backups/` first), registers the hooks in `settings.json`, tests and builds `jplan` into `~/.claude/bin`, puts that folder on the PATH, seeds the planning root and runs the hook tests.

Go is needed only to build `jplan`, and the installer gets it: `winget` on Windows, Homebrew on macOS, and otherwise a private copy under `~/.claude/tools/go` (downloaded from go.dev, checksum verified, no `sudo`).

### Who installs what

| Command | For | Result |
|---|---|---|
| `install.ps1` | anyone | The flow, `jplan`, hooks, the `core` plugins (`superpowers`, `context7`). Your `~/.claude/CLAUDE.md` is kept; one line is added that imports `jflow-rules.md`. |
| `install.ps1 -PluginSets ato` | ATO developers | The same, plus the ATO marketplace, its plugins, the ATO-only skills, the ATO seed profile and `node`, `dotnet`, `az`. Needs access to the private marketplace. |
| `install.ps1 -Personal` | the owner | Every set, and `personal/CLAUDE.md` replaces `~/.claude/CLAUDE.md` (the old file is backed up). |

The `ato` set is for the ATO products only. Its agents, skills and reviewers know ATO's repos and conventions, so `/jflow` uses them only for a task whose project is `ato`; every other project uses what its own profile names. Without the set, nothing ATO-specific is installed.

### Planning root

The planning root holds the task ledger, the live profiles and the project notes. It is a per-machine choice:

```sh
pwsh -File jflow/install.ps1 -PlanningRoot ~/plans
```

Without the parameter the installer keeps the root it used before, and on a first run it uses `~/project-planning`. The choice is stored in `~/.claude/jflow.json`. `jplan root` prints it, and the skills ask `jplan` for the root, so no file names a drive or a home folder. `JPLAN_ROOT` overrides the file for one shell.

## What is in here

| Path | Content |
|---|---|
| `claude/jflow-rules.md` | The rules the flow needs in every session; imported from `~/.claude/CLAUDE.md` |
| `claude/skills/jflow` | Pipeline v2: implement, investigate and review tracks |
| `claude/skills/j-peer-review` | Review of a colleague's PR: inbox scope, risk tier, the owner's lens (`lens.md`), drafted comments, gate, posting. `/jpeerreview` |
| `claude/skills/*` | General skills: `write-for-review`, `clean-code`, `friction-to-skill` |
| `claude/agents` | JTPS (planner, `j-the-problem-solver`) and JTI (implementer, `j-the-implementer`) |
| `claude/commands` | `/jflow`, `/jpeerreview`, `/jtps`, `/jti` |
| `claude/hooks` | `user-guard.ps1` (secret-file guard and outbound approval gate), `jcrew-ui-lock.ps1` (validation slot lock), implementer gate, tests |
| `jplan/` | The ledger tool in Go, with tests; also the Mayor (opt-in) and its setup command, with the prompts and templates embedded from `jplan/assets/mayor`; see "Mayor" below |
| `mayor.ps1`, `mayor.sh` | Entry scripts for the Mayor setup: build `jplan` into a temp folder, run `jmayor setup <action> ...` |
| `sets/ato/claude` | ATO only: `j-crew` and `/jcrew`, `harden-pr`, `write-for-review-ato`, `ato-company-id-lookup`, `handling-bug-bounty-reports`, `servicebus-lock-storm` |
| `sets/<set>/profiles` | That project's profile (`<project>.json`) and notes (`<project>.md`); seeds for the planning root |
| `sets/personal/claude` | The owner's status line |
| `personal/CLAUDE.md` | The owner's own user-level rules; installed only with `-Personal` |
| `plugins.json` | Marketplaces, plugins and tools in sets: `core`, `ato`, `eaccounting`, `personal` |
| `docs/` | Usage guide; how it works, build log, improvement paths |

## Daily use

```sh
jplan ls                         # what is open
jplan new myproject PROJ-123 title="..." type=implement
jplan idea "something to look at later"
```

In Claude Code: `/jflow PROJ-123`, `/jflow investigate <question>`, or `/jpeerreview` for the PRs that request your review. Each stage, both gates and every `jplan` command are in [docs/usage.md](docs/usage.md). A project without a profile gets one on first use: the flow asks for the repos, the check commands and the Jira prefix, and writes `<planning root>/_profiles/<project>.json`.

## Mayor

The Mayor watches every task at once and tells you which one waits for you. How to install it, the daily look, a sample board and what lands in the inbox are in [docs/mayor.md](docs/mayor.md).

![The same task lanes with an amber beam sweeping across them, and an example board with an inbox of two items](docs/img/mayor.svg)

The amber beam is the Mayor. The two parked amber dots are what ends up in the inbox. Where the data comes from:

```mermaid
flowchart LR
    GH[GitHub] --> S
    T3[T3 threads] --> S
    CS[Claude sessions] -->|hook| S
    L[Ledger] --> S
    S[sync: every 10 min, 0 tokens] --> B[BOARD.md: the whole picture]
    S --> X[Inbox: only what changed]
    S --> D[Daily run: one Sonnet session, sandboxed]
    D --> B
    D --> X
```

### Crons watch, models act

| Part | When | Cost | What it does |
|---|---|---|---|
| Hook | Every session start and stop | 41 ms at the 95th percentile, no tokens | One record per Claude session. A session that touches the ledger is linked to its task. One that never does is an orphan |
| Sync | Every 10 minutes | No tokens | Polls GitHub and the threads, joins them with the ledger, rewrites the board, raises an inbox item only on a change |
| Daily run | 09:30 on working days | One fresh Sonnet session | Judges only what the sensors cannot, and writes a digest of at most 120 words |

There is no model on every tick, because a fresh session spends 66 to 72 thousand input tokens before it does any work (measured on ten local transcripts).

### Sessions that never became a task

Not every session needs a task, and the Mayor does not force one. After 20 idle hours the daily run reads the last lines of the session once and gives one verdict:

| Verdict | Meaning | Result |
|---|---|---|
| `nothing` | Answered or finished | Recorded, not shown |
| `idea` | A thought worth keeping | One sentence in `IDEAS.md`, with a link back to the session |
| `unfinished` | Open PR, unpushed commits or stated next steps | Inbox item |
| `waiting-on-owner` | The session ended on a question | Inbox item "Waiting on you: ..." |

The verdict is stored with the session's last change, so a session is read again only when it changes.

### What the Mayor cannot do

- **Act outside its folder.** A hook denies every tool call except reading its own prompt files and one `jmayor` command from a fixed list. No `git`, no `gh`, no edits, no MCP servers, no plugins.
- **Run unguarded.** Without a guard stamp from the last two minutes there is no run. A guard that failed to load stops everything.
- **Change the workflow.** It files a proposal with evidence. You apply it or dismiss it.

### The pipeline reviews itself

Every sync computes eight metrics from the ledger, for free: gate failures, rework rounds, stalled tasks, missed runs, the Mayor's own token use and others. A model looks only when one of them passes its limit. The daily run then reads the tasks behind the number and proposes one change to the generator: a hook first, then a skill, then a note. The change is applied only after your yes, and proposed for removal when the number did not drop in ten more tasks.

### Not proven yet

The Mayor has not run for real. Review before its first run led to 30 fixes (14 and 9 from two full rounds, 7 from the review of the Go setup port), among them a guard that failed open. A trial of 10 working days decides whether it merges. Its pass criteria include a token budget, zero outbound actions and correct orphan verdicts.

### Exact rules of each part

Opt-in and off by default: with no `<planning root>/_mayor/config.json`, or `"enabled": false`, `jplan` behaves as before. When enabled it joins the ledger, GitHub, T3 Code threads and Claude sessions. The sensors spend no tokens; only the daily run below does. Install copies the program that runs it twice: as `jmayor` for everything the Mayor runs (hooks, scheduled tasks, guard) and as `jplan` for session linking, so a `jplan` rebuilt from `main` loses only the linking and nothing errors.

- `jmayor hook` records every Claude session (SessionStart and Stop, which stay silent on any payload) under `~/.claude/state/jmayor`; `jplan new|set|event` inside a session adds the session id and T3 thread id to the task.
- `jmayor sync`, run every 10 minutes by the OS scheduler, polls `gh` and, only when a session record changed or the last poll is older than `t3PollMinutes` (default 60), each `t3Projects` entry. It writes `<root>/BOARD.md` and `_mayor/state.json`, and puts review requests, PR changes (a failure or conflict is keyed by head commit; pending checks keep the previous state; drafts raise failures and conflicts), waiting threads, stalled tasks and sources stale for over an hour in `jmayor inbox`. A failed source (each T3 project on its own) is marked stale and resolves nothing; when it answers again it is compared against the state it kept, so nothing that arrived meanwhile is lost. Only a source that never answered or was off is baselined. It also reads the candidates for the daily run, once per thread or session change. Once a day it prunes old records and logs.
- `jmayor health` computes eight deterministic pipeline metrics (patterns without an improvement, gate failures, rework, stalled tasks, the orphan ratio as information only, dismissed ratio, Mayor tokens per day with a Mayor session, missed daily runs); every `sync` puts them on the board.
- One LLM run per working day (Sonnet, fresh session, default 09:30) judges idle orphan threads and sessions, reads the health lines and writes a digest to the board. `jmayor mayor brief daily` only reads what the last sync wrote and starts with `SYNC age=<m>m` and the stale sources; `verdict` and `done` record the result (`done` rewrites the board), and the prompts are `jplan/assets/mayor/daily.md` and `self-review.md`, embedded in the program and written to `~/.claude/mayor` by install (the second is read only when a metric tripped and its item is not yet filed). Two runners start it: `t3` (a T3 scheduled task on a pinned Mayor thread; the default when the `t3` command exists) and `claude` (`jmayor mayor run daily` syncs, then starts headless `claude -p` with `--strict-mcp-config` and `--tools Bash,PowerShell,Read` from the OS scheduler, so the Mayor works without T3).
- The run is sandboxed by a PreToolUse hook that only loads in `<root>/_mayor/run`, together with a guard file that turns every user-level plugin off there. Everything is denied and logged to `_mayor/denials.log` except `Read` of the installed `mayor` folder and one `jmayor` command from a fixed list; allowed calls go to `_mayor/calls.log`. It denies on every error, on `%`, on misspelled `command` keys and on background or sandbox-override flags, and denies everything when `enabled` is false. The hook stamps each session, and `brief`, `verdict`, `done` and `inbox add` refuse without a stamp under two minutes old for the calling session, so a guard that is not loaded stops the run before it sees any text.
- Text from pull requests, threads and the model reaches the board, inbox, ideas file and run log only as plain text (no markup, no bare `://` or `www.` addresses, no links except `https://github.com/<repo>/pull/<n>` and `t3-thread://` that the code builds), and `inbox add` accepts only `health:<metric>:<this ISO week>` for a metric that is tripped now, with no link.

```sh
./mayor.ps1 install runner=t3     # Windows; prints the T3 steps, then set "enabled": true in the config
./mayor.ps1 guard                 # runner t3: after the T3 schedule exists
./mayor.ps1 status
./mayor.ps1 remove [purge]
./mayor.sh install runner=claude  # Linux, macOS
```

The entry scripts build `jplan` into a temp folder and run `jmayor setup <action> ...` from it, so they need Go (on `PATH`, or under `~/.claude/tools/go`). After install the same commands work without them: `jmayor setup status`. Arguments are `key=value` words: `runner=t3|claude`, `time=HH:MM`, `home=<dir>` (default `~/.claude`), `root=<dir>` (default the planning root), `schedule=off`, and the plain words `dry-run` (print every change, make none) and `purge` (remove only). `setup` is not gated by `enabled`, and the Mayor's own guard denies it to the model.

Fill `t3Projects` in the config with the project paths `sync` should list; `status` checks each one (ok, the error, or duplicate of another). `runner` defaults to `t3` when the `t3` command exists, else `claude`; `time` (default 09:30) sets the daily run for both runners. With `runner=claude`, install also registers the daily run and writes the guard; with `runner=t3` it prints the T3 steps and leaves the guard to `guard`. `remove` also deletes `BOARD.md` and the `jmayor` binary, restores the previous `jplan` when install had to back one up, and ends with the manual step of deleting the T3 `jmayor: daily` schedule; `purge` also deletes the session records and `_mayor`, after checking both folders lie strictly inside `home` and `root`, and removes a link instead of following it; when `<root>/_mayor/config.json` does not exist it says there is nothing of the Mayor under that root and deletes nothing under it. Every action starts by printing the resolved `home:` and `root:`. Install edits `settings.json` in place (through a symlink to its target), keeping the key order, the line endings, the BOM and every other hook, after copying it to `<home>/backups/jmayor/settings.json.<timestamp>`. It refuses a `home` that holds anything but letters, digits and `: / \ . _ -`, because the hook command is registered unquoted. Windows registers the `jmayor-sync` (and for runner `claude` the `jmayor-daily`) scheduled task through `schtasks.exe`; elsewhere the command prints the crontab lines. Linux and macOS are untested.

## Changing the workflow

Edit files in this repo, not in `~/.claude`. Then:

```sh
pwsh -File jflow/install.ps1 -SkipTools -SkipPlugins
```

Commit with a message that says why. The Improve step of `/jflow` proposes changes from `jplan stats`; each accepted change is a commit here and a line in `_profiles/improvements.md` in the planning root.

## Not automated

- **MCP servers.** Jira, Slack and any others are configured per machine and hold credentials. Set them up with `claude mcp` and the claude.ai connector settings. The outbound gate covers Jira, Atlassian and Slack tools under any server name.
- **Language servers** (personal set). The two commands under `languageServers` in `plugins.json`.
- **Task data.** The planning root (tasks, research, ideas, live profiles and notes) is not in this repo. Restore it from its own backup.
- **Repos.** Clone your project repos. A seed profile names the owner's paths (`D:\Projects\ATO`); `/jflow` asks and fixes the live profile on first use when a path does not exist.
- **Other `settings.json` values.** Permission mode, auto-mode rules and effort level are not copied.

## Tested

- Windows 11: full flow in daily use; 64 hook tests, 6 `jplan` tests.
- Linux (the `mcr.microsoft.com/powershell` container, 2026-11-16): install from scratch including the Go download, a second run with `-PluginSets ato`, `jplan`, the slot lock, the guard as a hook, all 64 hook tests.
- macOS: not tested. It uses the same code path as Linux, plus Homebrew for tools.

## Known limits

- The outbound gate answers `ask` for a post to GitHub, Jira or Slack. Whether that shows a prompt depends on the client and its permission mode: in a mode that skips permission prompts, the command can run without one. Check once in your own setup with a harmless `gh pr comment --help`.
- Linux has no single package manager, so missing `git`, `gh` and the `ato` set's tools are reported, not installed.
- `sqlcmd` and `Invoke-Sqlcmd` checks in the guard matter on machines that have those tools; elsewhere they are inert.
