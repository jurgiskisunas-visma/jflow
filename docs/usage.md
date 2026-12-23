# Using jflow

What you type, what happens, and where you are asked. For installation see the [README](../README.md); for the reasons and the build log, [how-it-works.md](how-it-works.md); for the Mayor, [mayor.md](mayor.md).

## The short version

```text
/jflow PROJ-123                     implement a ticket, ends in a draft PR
/jflow PROJ-1 PROJ-2 PROJ-3         a batch: all plans first, one plan gate
/jflow investigate <question>       answer a question, ends in findings and ticket drafts
/jflow prototype <idea>             an MVP end to end on this machine, no gates, ends in a report
/jflow watch [project]              scan production logs since the last run, ends in ticket drafts by severity
/jpeerreview                        review the PRs that request your review, ends in drafted comments
/j-release <app>                    check the release candidate, stop for your decision, watch the deploy you start
jplan ls                            what is open, and what each task waits for
```

You decide twice per task: the plan and the evidence. Between them the flow runs on its own, and `jplan` refuses the steps whose evidence is missing.

## How a task moves

```mermaid
flowchart LR
    I[Intake] --> P[Plan]
    P -->|simple / flag removal| W[Worktree + baseline]
    P --> G1{{Plan gate: you}}
    G1 --> W
    W --> B[Implement]
    B --> V[jplan verify]
    V --> R[Review Workflow]
    R -->|findings, max 3 rounds| B
    R --> T[Browser]
    T --> D[Draft PR]
    D --> G2{{Evidence gate: you}}
    G2 --> L[Land]
    L --> C[Close]
```

| Status | Meaning | Who moves it on |
|---|---|---|
| `todo` | Registered, nobody works on it | You, with `/jflow <key>` |
| `active` | A stage is running; `stage` says which | The flow |
| `waiting` | A gate or a question; `next` says what is needed | You |
| `review` | Draft PR open with full evidence | You and your reviewers |
| `done` | Merged and closed out | `jplan reconcile`, daily |
| `dropped` | Abandoned | You |

## Implement a ticket

1. **Intake.** The flow finds or creates the task, prints the `Ledger:` line, loads the profile and the project notes, and writes the ticket's what, why and done criteria to `task.md`. An unclear task stops with one question and a recommended answer. `jplan new` refuses when more than 10 tasks already wait on you.
2. **Plan.** The planner reads the code and writes `plan.md`. It holds:
   - the class (simple, normal or hard)
   - a `Flag: yes|no` line with its reason
   - per acceptance criterion, an oracle that observes what the user or the caller sees
   - per new file, the existing file it copies
   - where a real choice exists, a minimal and a robust option

   If the change touches a public type, message or package, the planner runs `jplan consumers <key> <name>...` to list who else uses it, across every repo of the profile, and judges every hit in the plan's `## Consumers` section. When logs would settle a question the plan depends on, the flow checks the log login first, asks you if it fails, and saves what the logs show to `evidence/telemetry.md`.
3. **Plan gate.** You get:
   - the approach in five lines
   - the options, with a recommendation
   - the risks and what is not covered
   - the flag decision

   Answer with approve, an option, or a change. A plan of class simple, and a flag removal, approve themselves and say so.
4. **Worktree and baseline.** The flow creates a worktree from origin's default branch and runs `jplan verify <key> baseline`. A check that already fails on the base is recorded, so later it is not blamed on the change and cannot be used as an excuse either.
5. **Implement.** `j-the-implementer` builds exactly the plan, commits after each item, and writes a receipt that the build, lint and tests ran, with the number of tests. A hook stops it from finishing on red, on zero tests, or on a tree changed after the last green run. A question the plan does not settle comes back to the flow, not guessed.
6. **Verify.** `jplan verify <key>` runs the profile's checks itself and writes `evidence/verify-<sha>.md`. The flow appends what each acceptance criterion's oracle showed.
7. **Review.** `jplan tier <key>` computes the depth from the diff. Then the `jflow-review` Workflow starts every reviewer of the tier at once. Each finding needs a concrete failing case; preference is dropped. Fixes go back to the implementer, then verify, then a review of only what changed. There are three rounds at most.

   | Tier | When | Reviewers | `/code-review` |
   |---|---|---|---|
   | light | under 100 changed lines, no sensitive path, simple plan | code, sceptic, lens | `medium` |
   | standard | everything else | code, sceptic, lean, lens | `high` |
   | full | hard plan, sensitive code, over 600 lines, or `Review floor: full` in the plan | code, sceptic, lean, lens, security, and every reviewer in the profile | `high`, `max` for hard or sensitive |

8. **Browser.** The flow decides whether a page can show the change.
   - If it can, it takes a validation slot, clicks through the new behaviour with the flag on and the old with the flag off, and saves screenshots.
   - If it cannot, one line says why.
   - A testable change whose test could not run keeps the PR a draft.
9. **Draft PR.** The flow pushes and opens a draft PR, then runs `jplan set <key> status=review`. That step refuses while the verify file or a reviewer's report is missing.
10. **Evidence gate.** You get:
    - what changed and the verify result
    - the tier and what review found and fixed
    - the browser proof
    - each criterion with what its oracle showed
    - what was not tested
    - the shortcuts the change takes on (`jplan debt`)

    Answer ready, more work, or drop.
11. **Follow-up.** From the draft PR on, the flow watches the PR until it is merged. On every check result, review, comment, or message from you, it runs the `followup` card and the `jflow-followup` Workflow:
    1. `jplan feedback <key>` lists every unresolved thread, every review with text and every comment not yet dealt with.
    2. Each item is judged against the code and `decisions.md`, and gets one of six outcomes: fix, answer, decline (citing a decision), defer (with a ticket draft), noise, or a question for you.
    3. Fixes go through the implementer, verify and a light review of the fix.
    4. The flow pushes, then drafts one reply per item. You say yes once to post them all.
    5. Each item gets a line in `feedback.md`.

    In T3 a page shows the checks and every item with its status, from `jplan feedback <key> html=<path>`.
12. **Land.** The flow merges the base in when the branch is behind (never a rebase). It asks your reviewers and marks the PR ready. The hook asks you before `gh pr ready` and before adding reviewers. It blocks `gh pr merge` while `jplan feedback` lists open items. Only `JFLOW_FORCE_MERGE="<reason>"`, after your yes, gets past it, and you still see the items being ignored.
13. **Close.** `jplan reconcile apply`, run daily by the Mayor, closes a task once its PRs merged.

## Investigate a question

```text
/jflow investigate why the pricing cache serves stale rows
```

No code changes. Read-only agents gather facts into `notes/`, each starting with a `Coverage:` line that says what it read and what it did not. At least three explanations are kept open until the evidence rules out all but one. A decisive fact is checked with a second method.

You get `findings.md`, with the answer first, and options spread over configuration, code, architecture, process and doing nothing. Each option says what share of the measured problem it can remove. For the options you choose, the flow drafts tickets and creates them in Jira after your yes.

## Prototype

```text
/jflow prototype a CSV import for the price list
```

The implement track runs with no gates and no questions, and nothing leaves the machine. Branches are named `proto/<key>`. Every decision the flow takes for you goes into `decisions.md`, so you can reverse it later. `report.md` covers:
- what works and how to try it
- the decisions made for you, costliest to reverse first
- the stand-ins it used
- what is left before production

## Review a colleague's PR

```text
/jpeerreview                 every open PR that requests your review
/jpeerreview repo#1234       one PR
/jpeerreview replies         answers to comments you posted earlier
```

The flow reads the PR in a detached worktree and runs the reviewers the diff earns, plus `/code-review` and your personal lens. It drops preference remarks, anything already raised by someone else, and anything it could not confirm on the actual lines. `review.md` holds at most seven comments, written as they would be posted. Nothing is posted until you pick them.

## Release an app

```text
/j-release <app>             from the candidate environment to production, or back
```

No ledger task. `jplan release` reads the deploy runs, the test runs, the telemetry and the fired alerts itself, so a verdict is computed, not judged by the model. Each command prints a few lines, a `verdict:`, the evidence file and a `next:` line that names the following step. It only reads: nothing in it starts, reruns or cancels a deploy.

| Command | Shows | Verdicts |
|---|---|---|
| `jplan release candidate <app>` | The version on the candidate environment, production now, tests, telemetry, the commits since production | clean, not-clean, none |
| `jplan release tests <app>` | The test runs of that version | green, mixed, red, missing, uncounted, pending |
| `jplan release telemetry <app>` | The time since the deploy against the seven days before it | ok, unusual, no-data, pending |
| `jplan release accept <app> <version> reason="..."` | Records that you let a non-green test result through | - |
| `jplan release deploy <app> wait version=<v>` | The production deploy run of that version, polled until it ends; `not-started` while no run of it exists, or only a run of it that ended before the version was shown (`candidate.md` or `rollback.md`); without that receipt the newest run is reported as it is | deployed, deployed-with-failures, failed, no-deploy, running, not-started |
| `jplan release watch <app> wait version=<v>` | One tick after the deploy: telemetry, fired alerts, the tests on production | ok, unusual, no-data, pending, complete |
| `jplan release rollback <app>` | The previous version that really deployed, the commits that would go, how to deploy it | target, none |
| `jplan release status <app>` | Where the newest release stands and what comes next | - |

Put the project before the app when more than one profile holds an app of that name. `version=<v>` pins a version, and the `next:` lines after the candidate block carry it, so `deploy` and `watch` never report another version; `at=<time>` replays a check at an earlier moment. Exit code 0 is ok, 2 means wait and run again, 1 needs attention. A lookup that fails prints `blocked:` and writes no verdict.

How it judges:
- A deploy is a run in which the deploy job succeeded, whatever the run itself concluded. That job's end is the start of the telemetry window. Production now is the deploy whose job ended last, in any attempt of its run: also when its run is an older one that was rerun or approved late, while that run is being rerun, and after a rerun that deployed nothing. `deploy` says `running` until the run has ended and then judges the newest attempt: a rerun that deployed nothing is `no-deploy`, though the earlier deploy still serves.
- Tests are `mixed` when the newest run passed and an earlier one of the same version failed. A run whose counts cannot be read is `uncounted`, never green.
- A run that concluded successfully is still `red` when no test passed or its failed count is above zero. An earlier run is held to the same rule: when its log shows a failed test, no passed test or no counts, a green run after it gives `mixed`.
- An acceptance covers the verdict and the ids of every run that was not good. The newest run is one of them when it is red or uncounted, also when the run itself concluded successfully.
- In a watch tick, tests on production that are red, mixed or uncounted make the tick `unusual`. Pending or missing tests are shown and do not change the verdict.
- Telemetry waits for the profile's soak time (`pending`). A pinned version that a later run replaced before that is judged on its closed window, and the line says `short soak: <n> min`; no requests in a closed window is `no-data`. A later run that failed in its deploy job or deployed nothing does not close the window: the version still runs.
- Telemetry is compared per request, so a quiet night and a burst after a deploy do not distort it. `unusual` means a problem that was not there before, a problem that grew past the profile's factor, or more server failures or error traces than expected.
- `no-data` means the baseline has no requests, or no request was served although the deploy is ten minutes old. The first watch tick can already say it.
- An alert counts when its rule did not fire in the baseline days, or when the profile says its monitor service always counts.

Two gates:
1. **Tests not green.** `candidate` refuses until you accepted exactly that result. The flow investigates first and shows you what failed and why; `jplan release accept` then records your reason, and the hook asks you before it runs. A new failed run needs a new acceptance.
2. **The candidate.** The flow shows the candidate block and stops. You start the deploy by hand. The hook asks before any `gh workflow run` and any `gh run rerun`, and `deploy` prints `gate: NOT SHOWN` for a deploy that reached production without that block. A block shown before the deploy that this one replaced, the newest deploy of another version, does not count: a version that comes back after another one is shown again, a second run of the same version is not.

After the deploy the watch runs at 10, 20, 30 and 60 minutes. An `unusual` tick is investigated and reported to you at once. The ticks belong to one deploy run: a version that is deployed again, as after a rollback, is watched again, and `status` lists the ticks of the deploy watched last, none while `deploy.md` names a newer deploy, of another run or of a rerun of the same one, that has no tick yet. A tick's window on production runs to now less the ingestion lag, also in a replay with `at=`: a later run on production that waits for approval or has not deployed does not close it. Once another deploy has replaced the watched one the watch is `complete` with a `replaced` line; its `next:` line names the watch of the deploy that took over.

The profile's `release` section holds every name the track uses: `org`, `envs`, `runTitle`, `versionTag`, `tests`, `telemetry` (login text, query files, baseline, thresholds), `alerts`, `watch.ticksMin`, `links`, and per app `repo`, `cd`, `deployJob`, `roles`, `tests`, `deployHow`, `rollbackNote`. The starter profile carries a disabled `_release` block to copy from.

## Watch production logs

```text
/jflow watch                 the only project whose profile has a watch entry
/jflow watch shop            a named project
```

The daily check of a project's production telemetry. No code changes, and read-only against production.

`jplan watch scan` does the exact part without a model. It runs the profile's sign-in check and prints the fix when that fails. Then it runs one query per source, each from the day of that source's last good scan minus an overlap of 2 days. The first scan reads 7 days. A window never starts more than 14 days back: the skipped days are named on every scan until one with `cap=<days>` reads them. Counts are kept per signature and day in `_watch/<project>/patterns.jsonl`. A scanned day replaces what was stored, so the overlap, a rerun and a source that failed yesterday cannot count twice. Every scan is a line in `runs.jsonl`. The run is a ledger task, `watch-<date>`: it is created past the queue limit and reused until its gate is answered.

`worklist.md` starts with a `Coverage:` line: how many sources ran, which days, and what was not scanned. A source that returns nothing after it had events counts as failed: its stored counts and verdicts stay and the same days are read again next time, so a broken query does not pass as a quiet day. A source that has never returned a row is named there until it does, and every scan until then reads its first 7 days again. Each source line gives the day rows the query returned and the patterns they make: a pattern seen on three days is three day rows.

Below that the worklist has two parts. First the rows to judge:
- `new`: a signature nobody judged yet; it stays `new` until it gets a verdict. It is a row when its count or its reach is at or over a `bad` number of the profile, or when it is recurring or a spike.
- `recurring`: seen on 3 of the last 7 days.
- `spike`: a day count at 5 times the pattern's usual day and at least 20, also for a pattern that already has a ticket or is ignored. Recording its verdict again acknowledges what the last scan stored: only a later day, or more events on the newest day that scan stored, raises it again.

A row's `count` is the events after the pattern's verdict, or of the last 7 days and today when nobody judged it. `affected (peak day)` is the highest day in that span, not a total over it. Neither depends on the days a scan read, so a second scan on an open run changes no row unless new events came in. `days` is the days with events in the last 7, `first` the first sighting, `last` the newest day with events. A legend line under the table says the same.

Then the quiet list: every other unjudged pattern, one line each, under a heading with the totals. The session does not classify it and it gets no verdict. A quiet pattern becomes a row by itself when it crosses a number. A profile without `bad` numbers has no quiet list: every unjudged pattern is a row.

Patterns with a verdict are listed under `known` with their count since the verdict and are not raised again. The numbers come from the profile.

The session sorts the rows:
- **CRITICAL**: users are stopped now or soon will be. You get a card at once: what happens, who is hit, since when, which change, which flag can be turned off, which version to roll back to. The flow never turns a flag off and never rolls back.
- **BAD**: a real defect with limited reach. A ticket draft with evidence, a suggested fix, a proposed assignee and one attempt to reproduce. A row tied to recent work names that work's ticket and goes to its owner.
- **TO IMPROVE**: only a recurring row with a visible cost. A draft without assignee.

One gate per run shows the coverage line, the CRITICAL cards, at most 10 drafts, the proposed ignores and the size of the quiet list. After your yes the flow creates the tickets and records every row with `jplan watch set`: a ticket key, `ignore` with a reason, or `watch`, which hides the row for 14 days and shows it again only if it still recurs. A run with nothing to report closes itself with one line.

The profile's `watch` entry names the sources and the recipes (tracker search, recent work, flags, rollback, assignee). `_watch` in `_profiles/_template.json` shows the shape and the rows a source must return.

## The ledger

```text
<planning root>/
  BOARD.md, INDEX.md, IDEAS.md
  _profiles/<project>.json     repos, checks, reviewers, sensitive paths, slots, PR reviewers
  _profiles/<project>.md       project notes the flow keeps: traps, what works
  _profiles/_template.json     the starter profile for a new project
  _release/<project>/<app>/<version>/
                               one release: tests, telemetry, candidate, deploy, watch ticks, rollback
  _watch/<project>/            log watch: runs.jsonl (every scan), patterns.jsonl (counts per signature and day, verdicts)
  <project>/<key>/
    task.json                  status, stage, next, worktree, branch, PR, tier, events
    task.md, plan.md, decisions.md, handoff.md
    notes/                     facts, each with sources and a Coverage line
    evidence/                  baseline, verify, review reports, browser proof, consumers
    scratch/                   logs; removed by jplan clean after close
```

```sh
jplan ls                                   # open tasks with status and next step
jplan show PROJ-123                        # one task in full
jplan new shop PROJ-123 title="..." type=implement
jplan set PROJ-123 stage=review status=active next="round 2"
jplan verify PROJ-123                      # run the checks, write the verify file
jplan tier PROJ-123                        # review depth, reviewers, report paths
jplan pr PROJ-123                          # CI, merge state, review decision
jplan consumers PROJ-123                   # who else uses what this change touches
jplan debt PROJ-123                        # shortcut: comments this change adds
jplan event PROJ-123 correction "plan missed the flag-off path"
jplan stats detail                         # repeating problem classes
jplan mine days=7                          # failed-then-fixed tool calls in your transcripts
jplan idea "numbered validation slots"
jplan watch scan shop                      # scan the log sources since the last good scan, write worklist.md
jplan watch set shop ticket=PROJ-456 p-1a2b3c4d   # or ignore="reason", watch, clear
jplan clean                                # add apply to remove scratch of closed tasks
```

## Sessions

- One task per session. A new task gets a new session.
- The main session has no size limit. After a compaction, the current stage's card comes back on its own.
- When a task pauses for the day, the flow writes `handoff.md`. `/jflow <key>` in a fresh session continues from it.

## What stops and asks

| Situation | What happens |
|---|---|
| Plan gate, evidence gate | The flow stops; status `waiting`, `next` names the decision |
| Ready for review, adding reviewers, merge, PR comments, Jira, Slack | The outbound hook asks you before the call runs |
| A release candidate | The flow shows the candidate block and stops; you start the deploy yourself |
| `jplan release accept`, `gh workflow run`, `gh run rerun` | The outbound hook asks you before the call runs |
| `git add -A`, `git add .` and their variants | Denied; paths are staged one by one |
| A `jplan` step refuses | The flow supplies what is missing; `force="reason"` only for a reason you would accept, and it is recorded |
| A check fails twice for the same reason | Stop and report |
| Three fix rounds with open findings | Stop; the list goes to you |

## A new project

Nothing to set up in advance. On the first `/jflow` in a project, the flow copies `_profiles/_template.json` to `<project>.json` and fills in what the repo tells it. It asks you once for the rest. Reviewers come from the profile, and a project that names none gets the general ones. Another project's reviewers are never used.

## Models

Planning, implementing and reviewing run on your session's model at high effort. Cheaper models only do work with no judgment in it. The usage gauge never decides a model, a tier or a skipped stage: cost is looked at after the fact, in Improve.
