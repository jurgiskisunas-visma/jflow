# Mayor M4-M7 report

Branch `level5-mayor` in `D:/Projects/jflow-l5-mayor`, from `level5` at 55d6620. Plan: `D:/project-planning/personal/jflow-level5/plan.md` (D9-D16, M4-M7).

## What was built

1. **Compaction card (M4, D16).** New hook entry point `jplan card` (`card.go`). On `SessionStart` with `source` `compact` it reads the last `Ledger: p/k - ` line of the transcript (any line type, the regex from `usage.go`), finds the task and prints `hookSpecificOutput.additionalContext`: `Ledger: <project>/<key> - <dir>`, `Status:`, `Next:`, `Stage:`, then `<claude home>/skills/jflow/cards/<stage>.md` when it exists. Any other event, source, payload, missing transcript, unknown task: no output, exit 0. The Mayor switch does not gate it. A stage is only used as a file name when it matches `^[a-z][a-z0-9-]{0,40}$`. `stage` is a free field: `jplan set <key> stage=...`; the known values are in the usage line. It is a separate command, not `jplan hook`, because `jplan setup remove` strips every `jplan hook` entry and the card must outlive the Mayor.
2. **Morning digest (M5, D9-D11).** `BOARD.md` (rewritten by every sync) gets, after the last digest: "Waiting on you" (numbered, tasks with status waiting, oldest `updated` first, `(<n>d)` age, then next or title) and "Merge order" (numbered; my non-draft PRs that are `APPROVED` with checks `SUCCESS`; a PR whose base is the head branch of another open PR of mine in the same repo comes after it, then oldest `createdAt` first; each row shows its base and `auto-merge on|off|not set`). The GraphQL query now asks for `createdAt` and `baseRefName`. Each sync writes `_mayor/drafts/slack-<date>.md` when a non-draft PR of mine has review decision `REVIEW_REQUIRED`: title, link, `@reviewers` from the profile or "no reviewers in the profile". Never sent. `prReviewers` (`{"<repo>": ["login"]}`) and `autoMerge` (`{"<repo>": true}`) are read from every `_profiles/*.json`; the repo matches the part after `owner/`, case ignored. When no profile sets one of the keys, the Merge order section says so once. Reconcile still runs before the sync in `jplan mayor run daily` (unchanged; its test still passes).
3. **Unattended jobs (M6, D13, D14).** `jobs` in `_mayor/config.json`: `{name, prompt, every: daily|weekly, enabled, maxTurns, checks: ["az","docker"]}`. `jplan mayor run daily` runs the due jobs after the daily model run, whatever its outcome; `jplan mayor run jobs` runs them alone. A job runs `claude -p "Read <claude home>/mayor/jobs/<prompt> and follow it exactly. Planning root: <root>. Repository of the week: <repo>." --output-format json --max-turns <n>` in `_mayor/jobs/<name>/` (outside the guarded `_mayor/run`), timeout 45 minutes, output kept in `last-run.json`. Preflight: 10 GB free on the planning-root drive (`GetDiskFreeSpaceExW` / `statfs`), then per job `az account get-access-token` and `docker info`. A failed preflight logs `skipped` with the reason and does not count, so the job is tried again next time. Success only when the result JSON has `type` result, `subtype` success, `is_error` false, no `permission_denials` and the process exited 0; otherwise `failed` with the reason (`subtype error_max_turns`, `is_error true`, `2 permission denials, first Bash`, `exit ...`, `timeout`). Results go to `runs.log` as `job:<name>`; the board's "Jobs" section shows each job's last result. Daily means once per local day, weekly once per ISO week. The config template ships both jobs with `enabled: false`; `jplan setup install` writes the prompts to `<claude home>/mayor/jobs/`. The weekly repo rotates over the plain repo names of every profile (`root` + `repos`), one per ISO week.
4. **Transcript mining (M7).** `jplan mine [days=7]` (`mine.go`), read-only. Reads `<claude home>/projects/*/*.jsonl` modified within the window, pairs `tool_use` with `tool_result`, finds a failed call followed by a success of the same tool within its next 3 calls of that tool, groups by tool plus the first word of the command (Bash, PowerShell) or the tool name, prints the top 15 with count, the failed call, its error and the call that worked, each cut to 160 characters. The weekly Improve section of the brief carries the top 5 as `<<<data>>>`. Run on this machine (2 days, 10 transcripts) it found `PowerShell cd` 7, `Bash cd` 4, `Bash jmayor` 3 (the Mayor's own `inbox add` without `health`).
5. **One binary.** See the next section.

## Item 5: binaries and hook entries

What `jplan setup install` wrote before this branch: it copied the running program to both `~/.claude/bin/jmayor.exe` and `~/.claude/bin/jplan.exe` (same build), and registered `SessionStart` (matcher `startup|resume`) and `Stop` (no matcher), each `<home>/bin/jmayor.exe hook`. The scheduled tasks and the guard ran `jmayor.exe`. The `jplan.exe usage` entries on `Stop` and `UserPromptSubmit` came from `install.ps1`, not from setup. That matches this machine's `settings.json`.

Now: setup copies only `jplan.exe`, deletes a left-over `jmayor.exe` (renames it to `.old` when in use), registers `<home>/bin/jplan.exe hook`, and the scheduled tasks, cron lines, guard file, guard allowlist and daily prompts all use `jplan`. Reinstalling recognises the old `jmayor.exe hook` entries and replaces them, leaving `jplan.exe usage` and `jplan.exe card` alone (tested). Checked end to end into a scratch home: settings.json got the two `jplan.exe hook` entries, `bin` holds only `jplan.exe`, the guard file calls `jplan.exe hook`, `setup status` reports that jplan knows hook, with a p95 of 54 ms.

Hook entries a fresh install should have in `~/.claude/settings.json` (`<home>` = the Claude home with forward slashes, `.exe` on Windows only):

| Event | Matcher | Command | Written by |
|---|---|---|---|
| `SessionStart` | `compact` | `<home>/bin/jplan.exe card` | install.ps1 (core, new) |
| `Stop` | none | `<home>/bin/jplan.exe usage` | install.ps1 (core, as today) |
| `UserPromptSubmit` | none | `<home>/bin/jplan.exe usage` | install.ps1 (core, as today) |
| `SessionStart` | `startup\|resume` | `<home>/bin/jplan.exe hook` | `jplan setup install` (Mayor, opt-in) |
| `Stop` | none | `<home>/bin/jplan.exe hook` | `jplan setup install` (Mayor, opt-in) |

Plus the existing non-jplan ones install.ps1 already writes (`PreToolUse` user-guard.ps1, `SubagentStop` jti-gate.ps1). The Mayor's `PreToolUse` guard (`matcher .*`, `jplan.exe hook`) goes only into `<planning root>/_mayor/run/.claude/settings.json`, never into the user's settings. install.ps1's "already registered" check (line 192) needs a `jplan(\.exe)? card` test next to the `usage` count. On this machine, `jplan setup install` must be rerun once so the two `jmayor.exe hook` entries become `jplan.exe hook`.

## Deviations, with reasons

- **`jplan card` instead of `jplan hook`.** Setup's remove strips every `jplan hook` entry; a separate command keeps the card independent of the Mayor.
- **Digest = the board.** "Waiting on you", "Merge order", the missing-profile note and job results are on `BOARD.md`, the page the owner reads; the 120-word model digest and `daily.md` are unchanged, so the daily run's token cost stays as it was.
- **Success check also needs exit 0.** Stricter than the three conditions asked for: a success JSON from a process that exited non-zero counts as a failure.
- **Audit prompt on an unsettled question** writes the question into the task folder instead of committing to a branch: the audit job is read-only and has no branch. It sets `waiting` with the question and never pushes, as asked.
- **Long-path-safe open.** No such helper exists in the repo; Go's `os.Open` on Windows already prefixes `\\?\` for long absolute paths, so `os.Open` is used.
- **Daily task limit raised from 20 minutes to 2 hours** (`schedule.go`), so jobs started by the daily run are not killed by the Task Scheduler. With runner `t3` no `jmayor-daily` task exists, so jobs only run when `jplan mayor run jobs` is scheduled separately; that is not registered by setup.
- **Permission mode of jobs** is not passed: a job inherits the owner's `defaultMode`. Any denial makes the run a failure, so this fails closed.
- **Labels kept:** the guard's messages still say `jmayor guard` and `jmayor allowlist`, the scheduled tasks are still named `jmayor-sync` and `jmayor-daily`, and the state and backup folders keep `jmayor` in their names. Renaming them would break existing installs for no gain.
- **Grouping in `jplan mine`** follows the spec literally (first word), so `cd ...;` commands group as `cd`. Skipping a leading `cd <dir> &&` or a variable assignment would give sharper groups; not done.
- **Security review note:** repo names from profiles reach the job prompt; only plain names (`^[A-Za-z0-9._-]+$`, not `.` or `..`) are used.
- **Not touched, needs an owner:** `docs/mayor.md` and `README.md` still describe `jmayor` as a binary; `mayor.ps1` and `mayor.sh` still build a temp `jmayor.exe` (works: setup installs it as `jplan`). A scratch folder `D:/tmp-l5-mayor-e2e` from the end-to-end install check is left behind: the shell's removal guard refused to delete it.

## Commits

```
2e0d63a jplan card: stage card back into context after compaction
7c5f15c Mayor board: waiting list, merge order, Slack reviewer draft
bdd1ad1 Mayor jobs: unattended headless runs after the daily run
0962196 jplan mine: tool calls that failed, then worked
62a64e9 One binary: jplan runs every hook, task and Mayor command
```

Plus the commit that adds this report.

## go test tail

```
$ go test -count=1 ./...
ok  	jplan	20.774s
```

`go vet` passes for windows and `GOOS=linux`.

## New usage lines

```
  jplan card                                        hook entry point (SessionStart compact): ledger line, status, next, stage and its card
                                                    stage: jplan set <key> stage=intake|plan|implement|verify|review|browser|pr|evidence|land|close|investigate|prototype
  jplan mine [days=7]                               read-only: tool calls in Claude Code transcripts that failed, then worked within 3 calls
  jplan mayor brief daily | verdict <id> <verdict> [note=] | done daily <nothing|reported> [note=] | run daily|jobs
                                                    Mayor daily run (opt-in); run starts the headless claude runner, then the due jobs
```

main.go changes are limited to the dispatch cases `card` and `mine` and these usage lines.
