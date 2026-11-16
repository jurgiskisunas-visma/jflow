# jflow

An agentic development workflow for Claude Code: a task ledger (`jplan`), a pipeline (`/jflow`), safety hooks, agents, skills and the plugin sets they rely on. This repo is the source of truth; `~/.claude` holds an installed copy.

Runs on Windows, macOS and Linux. The idea, the build log and the improvement paths are in [docs/how-it-works.md](docs/how-it-works.md).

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
| `claude/skills/*` | General skills: `write-for-review`, `clean-code`, `friction-to-skill` |
| `claude/agents` | JTPS (planner, `j-the-problem-solver`) and JTI (implementer, `j-the-implementer`) |
| `claude/commands` | `/jflow`, `/jtps`, `/jti` |
| `claude/hooks` | `user-guard.ps1` (secret-file guard and outbound approval gate), `jcrew-ui-lock.ps1` (validation slot lock), implementer gate, tests |
| `claude/mayor` | The Mayor (opt-in): setup script, prompts and config template; see "Mayor" below |
| `jplan/` | The ledger tool in Go, with tests |
| `sets/ato/claude` | ATO only: `j-crew` and `/jcrew`, `harden-pr`, `write-for-review-ato`, `ato-company-id-lookup`, `handling-bug-bounty-reports`, `servicebus-lock-storm` |
| `sets/<set>/profiles` | That project's profile (`<project>.json`) and notes (`<project>.md`); seeds for the planning root |
| `sets/personal/claude` | The owner's status line |
| `personal/CLAUDE.md` | The owner's own user-level rules; installed only with `-Personal` |
| `plugins.json` | Marketplaces, plugins and tools in sets: `core`, `ato`, `eaccounting`, `personal` |
| `docs/` | How it works, build log, improvement paths |

## Daily use

```sh
jplan ls                         # what is open
jplan new myproject PROJ-123 title="..." type=implement
jplan idea "something to look at later"
```

In Claude Code: `/jflow PROJ-123`, or `/jflow investigate <question>`. A project without a profile gets one on first use: the flow asks for the repos, the check commands and the Jira prefix, and writes `<planning root>/_profiles/<project>.json`.

## Mayor

Opt-in and off by default: with no `<planning root>/_mayor/config.json`, or `"enabled": false`, `jplan` behaves as before. When enabled it joins the ledger, GitHub, T3 Code threads and Claude sessions. The sensors spend no tokens; only the daily run below does:

- `jplan hook` records every Claude session (SessionStart and Stop) under `~/.claude/state/jmayor`; `jplan new|set|event` inside a session adds the session id and T3 thread id to the task.
- `jplan sync`, run every 10 minutes by the OS scheduler, polls `gh` and `t3`, writes `<root>/BOARD.md` and `_mayor/state.json`, and puts review requests, PR changes, waiting threads and stalled tasks in `jplan inbox`. A failed source is marked stale and resolves nothing. Once a day it prunes old records and logs.
- `jplan health` computes eight deterministic pipeline metrics (patterns without an improvement, gate failures, rework, stalled tasks, orphan and dismissed ratios, Mayor tokens, missed daily runs); every `sync` puts them on the board.
- One LLM run per working day (Sonnet, fresh session) judges idle orphan threads and sessions, reads the health lines and writes a digest to the board. `jplan mayor brief daily` builds its input, `verdict` and `done` record its result, and its prompts are `claude/mayor/daily.md` and `self-review.md` (the second is read only when a metric tripped). Two runners start it: `t3` (a T3 scheduled task on a pinned Mayor thread, the default) and `claude` (`jplan mayor run daily` starting headless `claude -p` from the OS scheduler, so the Mayor works without T3).
- The run is sandboxed by a PreToolUse hook that only loads in `<root>/_mayor/run`: everything is denied and logged to `_mayor/denials.log` except `Read` of the installed `mayor` folder and `BOARD.md`, and one `jplan` command from a fixed list. It denies on every error, and everything when `enabled` is false.

```sh
pwsh -NoProfile -File claude/mayor/mayor-setup.ps1 -Action install -Runner t3   # prints the T3 steps; then set "enabled": true in the config
pwsh -NoProfile -File claude/mayor/mayor-setup.ps1 -Action guard                # runner t3: after the T3 schedule exists
pwsh -NoProfile -File claude/mayor/mayor-setup.ps1 -Action status
pwsh -NoProfile -File claude/mayor/mayor-setup.ps1 -Action remove
```

Fill `t3Projects` in the config with the project paths `sync` should list. With `-Runner claude`, install also registers the daily run and writes the guard; with `-Runner t3` it prints the T3 steps and leaves the guard to `-Action guard`. Remove leaves the data under `_mayor`. Windows registers the `jmayor-sync` (and for runner `claude` the `jmayor-daily`) scheduled task; elsewhere the script prints the crontab lines. Linux and macOS are untested.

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
