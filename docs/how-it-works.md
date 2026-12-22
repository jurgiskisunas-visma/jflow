# How the workflow is built

Living document. It explains what the system is, why each piece exists and what happened while building it, so that slides for the team can be made from it later. Decisions and the full action list are in `..\OVERVIEW.md`; evidence is in `..\research\`.

## 1. The idea in one paragraph

Own the process, not the code. The agent reads and writes the code; the human decides at the first step (the plan) and the last step (the evidence), and deterministic gates sit in between. State lives in files, not in chats. Review effort follows risk. Nothing leaves the machine without a yes. Token spend is measured per task.

## 2. Why: what the research showed

| Problem | Number |
|---|---|
| Task state lives in long chat sessions | Nine sessions older than 7 days held 65% of weighted tokens; "what's left" was asked 17 times in 5 weeks |
| Review is expensive and untiered | `/code-review` took 17.8% of weighted tokens; a `max` run costs 18 times a `high` run |
| Nothing gated outbound actions | 15 stray PR approvals from one prompt; a wrong-session prompt changed a Jira ticket |
| The guard for secret files had holes | `git -C <dir> add .` passed |
| PR bots miss from shallow depth | ATO's CI reviewer stopped after 8 to 16 turns on two security misses |
| A fan-out without a budget check | 12 agents used a whole 5-hour window in 25 minutes |

## 3. The layers

| Layer | What it is | State |
|---|---|---|
| Gates | Hooks that deny or ask: secret-file guard, outbound-action approval | Built 2026-11-13 |
| Ledger | A folder per task under `D:\project-planning\`, Markdown for notes, JSON for structure, a generated overview, an ideas file, one fast command-line tool, a cleanup command | Design next |
| Pipeline | One pipeline, three task types: implement (ends in a draft PR), investigate (ends in findings and ticket drafts), review (ends in drafted comments). Plan gate, verify script bound to the commit, tiered review, fix loop of at most three rounds, validation slots declared per project | After the ledger |
| Skills for hand-typed work | Colleague-PR review with a personal lens and no code-preference findings, close-out, CI babysitting, batch refresh, drafting | Alongside |
| Self-improvement | A retrospective after each task, statistics across tasks, a change only when a problem class shows up in several tasks, and a check afterwards that the change helped | With the ledger |
| Team rollout | Proven pieces contributed to the marketplace with evidence | Last |

## 4. Design rules

1. A gate is a hook or a script. An instruction is not a gate. But not one hook per rule: a rule the model was seen breaking becomes a receipt `jplan` checks, or a fact `jplan` computes. Judgment (planning, review content, investigation) stays prose.
2. Every loop has a round limit and ends with a human.
3. Files carry state; any fresh session can resume from the task folder.
4. Model and effort follow the work, never the budget; cost is reviewed after the fact.
5. A rule change needs evidence from several tasks and gets removed when it does not help. Delete before adding.
6. Everything runs in plain Claude Code; other shells are optional.
7. Nothing is hardcoded to one project; each project has a profile.

## 5. Build log

### 2026-11-11: research
Thirteen research units and seven addenda: own configuration, the ATO marketplace, e-accounting, PR review reality, session mining, token economics, the workspace, T3 Code, official guidance, OpenAI and community practice, the Advisor factory. Lesson: the first 12-agent wave hit the usage limit; fan-outs now go in small waves after a gauge check.

### 2026-11-13: decisions and first build
- Decisions Q1 to Q11 taken (decision log in the overview).
- ATO marketplace refreshed after four weeks of silent staleness; four plugins updated.
- Plugins: `sdw` (Visma maturity check) and `mattpocock-skills` installed; duplicate `superpowers` removed.
- Session rule added to the user-level `CLAUDE.md`: one task per session, hand-off file above about 150K tokens of context.
- `user-guard.ps1` rewritten. The secret-file guard now catches `git -C <dir> add .`, `./`, `-Av`, `:/`, `*` and `git stage`. A new outbound gate asks before `gh pr review`, `comment`, `merge` and `close`, `gh issue comment`, `create` and `close`, `gh api` writes including GraphQL mutations, and Jira and Slack writes through MCP. 50 table-driven tests pass (`~/.claude/hooks/tests/user-guard.tests.ps1`). The previous script is kept as `user-guard.ps1.bak`.
- JCrew validation lock fixed: wait time now longer than stale time, an unreadable lock file is reclaimed, and check plus takeover run under a mutex. Before: 6 of 40 simultaneous stale takeovers let two tasks in. After: 8 rounds of 6 simultaneous takeovers, one winner each.
- Token rules added to `CLAUDE.md`: usage gauge read before a wave of agents, a model named on every agent call, report file first, `/code-review` at `high` by default.
- Ledger tool `pp` built in Go (`D:\project-planning\_tools\pp`, binary in `_tools\bin`, on the user PATH). Commands: `new`, `ls`, `show`, `set`, `event`, `stats`, `idea`, `index`, `clean`. One `task.json` per task, a generated `INDEX.md`, a root `IDEAS.md`. Five tests pass. Measured: 25 ms per call, against 343 to 538 ms for a PowerShell script. This rework is registered as the first task.
- Self-improvement, first half: `pp event` records a problem class on a task; `pp stats` counts in how many of the last 20 tasks each class occurs and marks a class seen in 3 or more tasks as a pattern. The second half (proposing a change, checking afterwards that it helped) is not built.
- Ledger tool renamed from `pp` to `jplan` (same commands; root variable `JPLAN_ROOT`).
- Pipeline v2, first version: skill `~/.claude/skills/jflow/SKILL.md` and command `/jflow`. One orchestrator, three tracks. Implement: intake, plan (limit 1,500 words, minimal and robust option), human plan gate, implementation in a worktree, verify file bound to the commit, review tiered by risk (light, standard, full), fix loop of at most three rounds, validation in a slot the project profile declares, draft PR, human evidence gate, close. Investigate: scope, evidence, findings, options, human gate, ticket drafts for other people, Jira creation through the approval gate. Review: drafted comments without code-preference findings. Project profiles in `D:\project-planning\_profiles\` (`ato.json`, `eaccounting.json`; check commands not filled in yet). JCrew is left in place for comparison. Not yet run on a real task.
- `jflow` refined: plan length follows difficulty (simple 600 words, normal 1,500, hard 4,000 with a stated reason); project notes per project (`_profiles\<project>.md`: traps, environment, what works) read at intake and extended at close; profiles fill themselves in while working; an Improve step after every close (pattern from `jplan stats`, one proposed change with evidence, a record in `_profiles\improvements.md`, removal of changes that did not help after 10 tasks).
- e-accounting's slot idea checked against ATO. Usable today: two stacks side by side (native on 5xxx, Aspire on 15xxx), both now in the ATO profile. Numbered slots beyond two need a change in `ato-host` (ports are constants in `AtoEndpoints.cs`, and the CORS and login-redirect env files repeat them); parked in `IDEAS.md`.
- Not yet verified: how the approval prompt behaves in a live session and in a session nobody is watching.

### 2026-11-13: first real task and what it changed

- First `/jflow` run: task `ato/core-docker-ci-speed` (later ATO-19607), Core Docker CI. Measured result: PR run 18m31s against 36 to 41 minutes, the same 8,163 tests, one core PR (#9585). The flow held where it mattered: measurements went to `notes\` before the plan, the plan gate was used twice (the human changed the option), review ran at the light tier and found one defect, evidence files are named after the commit, and every outbound text was drafted to `scratch\` and posted only after a yes.
- What broke, and the fix made in the same day:
  - `jplan` was not on PATH in a session started before the install, and the skill named a fixed drive. Now `jplan` lives in `~/.claude/bin`, the planning root is stored in `~/.claude/jflow.json`, `jplan root` prints it, and the skill and `CLAUDE.md` ask for the root and name the fallback path.
  - A context compaction lost the ledger key, and `jplan set ATO-19607` failed because the task id was a slug. Intake now prints a `Ledger:` line that every report repeats, and `jplan` finds a task by its `jira` field.
  - Branch and commits carried the placeholder `ATO-10` until the real ticket arrived. The plan gate now asks for the ticket key.
- Portability for other people: user-specific paths in the agents, commands, `j-crew` and the ATO seed profile are `$HOME/.claude`; the agents and the crew skill are named `j-the-problem-solver`, `j-the-implementer` and `j-crew`; the shared rules are a separate `jflow-rules.md` that a person's own `CLAUDE.md` imports; `plugins.json` is split into `core`, `ato` and `personal` sets; the installer takes `-PlanningRoot`, remembers it, and installs Go when it is missing.
- ATO stays with ATO: ATO-only skills (`j-crew`, `harden-pr`, `write-for-review-ato`, three domain skills) and the project seed profiles live in `sets/<set>/` and are installed only with that set; `jflow` uses `ato-*` agents and skills only for a task whose project is `ato`. `write-for-review` was split into a generic core and the ATO half.
- Cross-platform (2026-11-16): the installer and hooks run under PowerShell 7 on Windows, macOS and Linux. Tools come from winget or Homebrew; Go falls back to a private download under `~/.claude/tools`. Hooks use the system temp folder, not `%TEMP%`. Tested from scratch in a Linux container; macOS not tested.
- Outbound gate, live check: `gh pr comment --help` in a T3 session ran without being blocked. Whether a prompt was shown is not visible to the agent, so the gate's value depends on the client's permission mode.
- Seen and not fixed: the plan was 1,600 words plus a 5 KB appendix against a 1,500 limit; `tokens` was never recorded on the task; a workflow that pushes images was reviewed at the light tier because the tier follows line count and `sensitivePaths` has no entry for CI workflows.

### 2026-11-16: the Mayor, phase 1a

- Branch `trial/jmayor`, built from a plan in the ledger (`personal/jmayor`). Not merged into `main` until a ten-day trial has passed.
- Zero-token sensors first: `jplan hook` writes one record per Claude session, `jplan sync` polls GitHub and the T3 CLI every 10 minutes and writes `BOARD.md` and the inbox only on observed transitions, and a failed source goes stale instead of resolving anything. State is pruned once a day, so nothing under `_mayor` or the session folder grows without bound.
- The PreToolUse guard is fail-closed and denies every call in this build; the allowlist, the health metrics and the daily LLM run (T3 schedule or headless `claude -p`) are phase 1b.
- `jmayor setup install|status|remove` installs, reports on and removes it; install twice and remove leave `settings.json` as it was apart from the hook entries.

### 2026-11-16: the Mayor, phase 1b

- The guard allowlist replaces the deny-everything build: `Read` of `~/.claude/mayor` and `BOARD.md`, and one installed `jplan` command from a fixed list. Anything else, any shell metacharacter or control character, the words `gh`, `git` and `sqlcmd`, and every error path is denied with exit code 2 and logged.
- `jplan health`, `jplan mayor brief|verdict|done|run` and the prompt files `daily.md` and `self-review.md` make the daily run: the model only judges candidates the sensors already selected and files a digest.
- Both runners work from one prompt: `t3` through a scheduled task that `setup install` prints the text for, `claude` through `jplan mayor run daily`; `setup guard` writes the sandbox file, which for runner `t3` must come after the schedule exists.

### 2026-11-16: the Mayor, fix round 1

- Three reviews of `1675248` (code, security, sceptic) found problems that would have broken the trial; every item was fixed on the branch, one commit each, with a test that failed before.
- Binary: the Mayor runs as `jmayor` (hooks, scheduled tasks, guard); `jplan` is built from the same code only for session linking. `install.ps1` from `main` can no longer break the hooks. The hook command is registered unquoted (a quoted program path followed by an argument is a PowerShell parse error, exit 1, which does not block a tool call).
- The guard no longer trusts that it is loaded: it stamps `_mayor`-folder sessions, and `brief`, `verdict`, `done` and `inbox add` refuse without a fresh stamp. It also denies `%`, case-variant `command` and `file_path` keys, background and sandbox-override flags, and `Read` of `BOARD.md`; it logs allowed calls to `calls.log`; the guard file turns every plugin off in the Mayor folder. Hook payload errors no longer fail SessionStart and Stop.
- Untrusted text is written as plain text with bare addresses broken (`://` becomes `: //`, `www.` becomes `www .`), links on the board are built by the code, `inbox add` is limited to tripped metrics of the current week, and a timeout kills the whole process tree.
- The brief reads files only; `sync` fetches the candidates, reports its age, flags stale sources and raises an item after an hour. T3 is polled per project and only when a session changed or an hour passed (every CLI call leaves a row in T3's `auth_sessions`). PR items are keyed by head commit, drafts raise failures and conflicts, the lock carries an owner token, and `done` rewrites the board.
- Metrics: the orphan ratio is information only; tokens divide by the days with a Mayor session; the dismissed ratio ignores items that resolved on their own; the brief hides trips already filed this week. Setup: daily time 09:30, runner default by `t3` availability, `-Purge`, plugin lockout, backup only of a `jplan` that cannot answer `hook`.
- Not done in this round: moving the Mayor into its own Go package and binary source tree (before merge to `main`); budget enforcement on runner `t3` (the token metric senses it).

### 2026-11-16: the Mayor, Go port of the setup

- The repo's scripts are Go; the only PowerShell and bash left for the Mayor are the two entry scripts, `mayor.ps1` and `mayor.sh`, which build `jplan` into a temp folder and run `jmayor setup <action> ...` (`./mayor.ps1 install runner=t3`, `./mayor.sh status`). The same commands run from the installed binary: `jmayor setup install|guard|status|remove`. Arguments are `key=value` words plus `dry-run` and `purge`; `setup` is not gated by `enabled` and the guard denies it to the model.
- No source folder at run time: the prompts and templates live in `jplan/assets/mayor` and are embedded. Install does not build; it copies its own executable as `jmayor` and as `jplan` (a running `.exe` that cannot be overwritten is renamed to `.old` first and deleted on the next run).
- `settings.json` keeps its key order: it is read as an ordered object, only the `SessionStart` and `Stop` arrays under `hooks` change, and the file goes back through a temp file and rename after a timestamped backup. A file that is not a JSON object stops the command before any change.
- Windows tasks are created from XML through `schtasks.exe` (no PowerShell). A test behind `JMAYOR_SCHTASKS_TEST=1` registers and deletes one disabled task to prove the XML is accepted; every other test records the calls instead.
- `purge` resolves `<home>/state/jmayor` and `<root>/_mayor`, refuses when either is not strictly inside `home` or `root`, and removes a link without walking through it.

### 2026-12-14: Level 5, robust and smaller

Evidence: 47 pipeline runs mined from the owner's sessions, the public practice of Anthropic's docs and six process-skill repositories (superpowers, gstack, GSD, BMAD, agent-skills, ECC), and a quiz with the owner (16 decisions, D1-D16, in the plan of the ledger task `personal/jflow-level5`).

What the runs showed, and the answer to each:

| Seen | Answer |
|---|---|
| The orchestrator cut the review tier in 4 of 12 runs | `jplan tier` computes it from the diff; only the owner lowers it, with a recorded reason |
| The orchestrator wrote product code itself in about 10 of 23 runs | The implement card says it does not; fixes go back to the implementer |
| The ledger line survived compaction in 51% of runs before, 3% after | The skill is a 1,350-word core plus one card per stage; `jplan` re-injects the current card after a compaction |
| The Jira note and the terms file were used in 0 of 73 tasks | Deleted, with the plan word limits and the name-the-model rule |
| 33 of 73 tasks parked on the owner; gate waits of 162 and 177 hours | Decided defaults instead of questions, self-approving simple plans, a queue limit in `jplan new`, a numbered morning digest |
| A context-limit hook stopped 5 sessions | No blocking Stop hooks; every refusal names `force="reason"` |
| Public repos: suites that ran 0 tests reported green; reviewers approved without reading | Receipts fail closed (exit 0 and more than 0 tests); a review report whose author opened no changed file is rejected |

Built:
- `jplan verify` (baseline and branch), `tier`, `pr`, `consumers`, `debt`, the receipt check on `status=review`, and the queue limit.
- The `jflow-review` Workflow.
- The compaction card.
- The digest with merge order and a Slack draft.
- Night jobs, off by default, with a strict success check.
- `jplan mine` for Improve.
- The guard asks before `gh pr ready` and before reviewer edits.
- Ponytail as the opt-in `lean` set: its smallest-complete-change rules reach the implementer only among subagents.
- The starter profile for any project.

Not done, on purpose:
- a second-agent plan review
- agent teams
- one hook per rule
- blocking Stop hooks
- unattended merge

Acceptance over the next 10 runs:
- The tier is cut 0 times.
- At most 3 owner messages per run (median).
- Fewer than 10 tasks wait on the owner, with a median age under 3 days.
- At least 3 unattended runs end in a usable draft.

### 2026-12-21: the release track

The owner deploys two apps to production several times a day. The checks before and after were the same each time and were done by hand or by a model reading prose: nothing computed them, nothing recorded them, and nothing stopped a model from letting a failed test run through or from starting a deploy.

Built: `jplan release` (`tests`, `telemetry`, `accept`, `candidate`, `deploy`, `watch`, `rollback`, `status`), the `j-release` skill, three ask rules in `user-guard`, and a `release` section in the profile that holds every repo, workflow, workspace and role name.

| Decision | Reason |
|---|---|
| Go subcommands that call `gh` and `az` themselves, not a Workflow or a prompt | A verdict has to be the same for the same input, and a model cannot hold a human gate or a 60-minute wait. Every command ends with a `next:` line, so the script carries the sequence |
| State under `_release/<project>/<app>/<version>/`, no ledger task | A task per release would hit the queue limit within days |
| "Deployed" means the deploy job succeeded | In the recorded history one run concluded `failure` and had deployed; another was green and had deployed nothing |
| "Production now" is the deploy job that ended last, not the run created last | A rerun and a late approval keep the creation time of the run: 30 of the last 600 CD runs were reruns. A run counts by the deploy it made in any attempt: a rerun of some jobs lists the deploy job as it ended, a rerun of every job lists only new jobs, so the attempts before are read, also after a rerun that deployed nothing |
| The steps after the gate follow one deploy run, by run id and deploy time, not the version | A rollback deploys a version a second time. Its ticks, the run `deploy` reports, its gate receipt and its window are its own, and the watch ends when another deploy replaces it |
| Test counts come from the run log | A green run with zero tests, or one whose counts cannot be read, is not green |
| A failed run of a version needs the owner's acceptance, also after a green rerun | The acceptance is tied to a fingerprint of the result, so a new failed run asks again |
| Telemetry is compared per request against the seven days before the deploy | The candidate environment is idle at night and bursts after every deploy; per-hour counts would show both as findings |
| When the OpenTelemetry share of requests shifts, exceptions are judged by type | The deploy that changes a service's telemetry shape would otherwise make every problem id look new |
| Fired alerts come from Azure Resource Graph | It is the source the alert channels are fed from, and it needs no chat read |
| Ticks at 10, 20, 30 and 60 minutes, each over the whole window | Before 10 minutes ingestion lag leaves the window nearly empty, and a later tick contains every earlier one |
| The code only reads; the test fake fails on any command outside a read-only allowlist | The owner starts every deploy. `user-guard` asks before `gh workflow run` and `gh run rerun` in every project: a rerun of a production run is a deploy too |
| The query file is passed as `@file` | It removes the quoting problems of a query inside a shell string, and no call changes the active subscription |

Not done, on purpose: browser telemetry (it needs its own noise calibration), CPU and memory trends (platform alerts cover the thresholds, the dashboard is a link), a check of who started the production run.

Known limit: a model can still write `accept.md` by hand. The candidate block prints the acceptance and its reason, so one the owner did not give is in front of them at the second gate.

## 6. Improvement paths

- Measure first: tokens and wall time per task, review passes per ticket, findings accepted against findings raised.
- Deeper CI reviewer for the team, with e-accounting as precedent.
- Evaluation set from past PRs, re-run when a model or a skill changes.
- Port the gates to a cross-shell form so that teammates on other setups can use them.
- Share the investigation track: findings and ticket drafts that read in 1 to 3 minutes.

## 7. Slide outline (draft)

1. The principle: own the process, not the code.
2. What the numbers said (section 2).
3. Gates: two incidents, one hook, 50 tests.
4. The ledger: a task survives the chat.
5. One pipeline, three exits.
6. Review that scales with risk, without code-preference noise.
7. A system that improves itself with evidence.
8. Results after ten tasks (to be measured).
9. What the team can take today.
