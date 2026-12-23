# jflow

**Hand Claude Code a ticket. Get back a draft PR you can trust, with the evidence attached.**

jflow is a development pipeline for Claude Code. It turns "here's a ticket" into a planned, implemented, verified, reviewed and browser-tested pull request. Along the way it stops twice for you: once at the plan and once at the evidence. Everything in between runs on its own, and the steps that matter cannot be skipped. `jplan` checks the evidence of each step and refuses to go on without it. A prompt alone cannot guarantee that.

It works on any repository through a **profile**. Presets ship for two products, and a starter profile covers everything else. It runs on Windows, macOS and Linux.

```text
you      /jflow SHOP-142
jflow    Ledger: shop/SHOP-142 - ~/project-planning/shop/SHOP-142/
         plan written (class normal, Flag: yes, checkout.newTotals). 2 options, I recommend B.
         Waiting: approve plan?
you      B
         ... worktree, baseline, implement, verify, review (tier standard, 5 reviewers, 2 rounds),
         ... browser test on slot 1, draft PR pushed
jflow    Evidence: verify pass at 3f9c2a1 (412 tests), 3 findings fixed, 1 dismissed,
         browser: totals update on quantity change, flag off unchanged (4 screenshots).
         Shortcuts taken: 1 (shortcut: rounding per line, switch at multi-currency).
         Ready for review?
you      yes
```

## What you get

| | |
|---|---|
| **Two decisions, not twenty** | You approve the plan and the evidence. Everything else is decided, written down and listed for you. Simple plans approve themselves. |
| **Steps that cannot be skipped** | `jplan` runs the checks itself, computes the review depth from the diff, and refuses the draft PR without a passing verify and every reviewer's report. Zero tests run counts as a failure, not a pass. |
| **Review depth that follows risk** | A 30-line fix gets one reviewer. A change near auth, SQL or tenant data gets the full panel and `/code-review max`. Only you can lower the tier. |
| **Less code** | Every plan starts from "does this need to exist, is it already in the codebase". With the `lean` set, the implementer also works under [ponytail](https://github.com/DietrichGebert/ponytail)'s rules: the smallest change that fully solves the task, with a test where the logic needs one. A lean reviewer looks for code that should not exist. |
| **State in files, not in chat** | Every task is a folder in a ledger. A fresh session, or a colleague, continues from the files. After a context compaction the current stage card comes back by itself. |
| **Nothing leaves without your yes** | Pushing a branch and opening a draft PR is free. Marking it ready, adding reviewers, merging, PR comments, Jira and Slack all ask you first, enforced by a hook. |
| **A morning page, not a chat log** | The Mayor shows every task that waits on you, oldest first. You answer the whole list in one message. |
| **It improves itself, carefully** | Every week, Improve reads the ledger's events and your transcripts and proposes one change and one deletion, applied only after your yes. |

## How one task moves

![The jflow pipeline: a task moves as a dot through eleven stops, two of them gates that wait for you](docs/img/pipeline.svg)

The white dot is one task. The two amber stops are yours. The dashed arc is the fix loop, at most three rounds.

```mermaid
flowchart LR
    I[Intake] --> P[Plan]
    P -->|class simple or flag removal| W
    P --> G1{{Plan gate<br/>you}}
    G1 --> W[Worktree + baseline]
    W --> M[Implement]
    M --> V[jplan verify]
    V --> R[Review Workflow<br/>tier from jplan tier]
    R -->|findings, max 3 rounds| M
    R --> B[Browser test]
    B --> D[Draft PR<br/>jplan set status=review]
    D --> G2{{Evidence gate<br/>you}}
    G2 --> L[Land: CI green,<br/>ready + merge on your word]
    L --> C[Close: jplan reconcile]
```

| Stage | Who works | What it leaves behind |
|---|---|---|
| Intake | the orchestrator | `task.md`: what, why, done criteria |
| Plan | `j-the-problem-solver`, plus `j-the-designer` when a screen needs options | `plan.md`: class, `Flag:` line, an oracle per criterion, `copies: path:line` per new file |
| **Plan gate** | **you** | your choice, recorded under Decisions |
| Implement | `j-the-implementer` in its own worktree | small commits; a receipt that the build, lint and tests ran |
| Verify | `jplan verify` | `evidence/verify-<sha>.md`: exit codes, test counts, failures that were already there |
| Review | the `jflow-review` Workflow | one report per reviewer, kept and dismissed findings |
| Browser | a tester on a validation slot | `evidence/browser-<sha>.md`: what was clicked, screenshots |
| Draft PR | the orchestrator | the PR; `jplan` refuses this step while evidence is missing |
| **Evidence gate** | **you** | ready, more work, or drop |
| Land | the orchestrator; you merge | CI green, conflicts merged, reviewers asked |

Other tracks use the same ledger: **investigate** a question (findings, options, ticket drafts), **review** a colleague's PR (`/jpeerreview`), **prototype** an MVP end to end on your machine with no gates (`/jflow prototype ...`), and **watch** a project's production logs every day (`/jflow watch`): a scan since the last run, ticket drafts sorted CRITICAL, BAD and TO IMPROVE, one gate. **Release** (`/j-release <app>`) takes an app from its candidate environment to production with no ledger task: `jplan release` computes the verdicts on tests, telemetry and alerts, you decide and start the deploy, and it watches the hour after.

## What the agent cannot skip

Instructions in a prompt work most of the time, not every time. The rules a model was seen breaking in practice are therefore checked by `jplan` and the hooks, from files on disk:

| Step | Checked by | Refuses when |
|---|---|---|
| Start a task | `jplan new` | more than 10 tasks already wait on you |
| Before coding | `jplan verify <key> baseline` | the branch already has commits, so the baseline would not be clean |
| Verify | `jplan verify <key>` | the branch is empty, the tree is dirty, a check fails, or a test suite ran 0 tests |
| Review depth | `jplan tier <key>` | (computes it) the orchestrator tries to lower it without `force="reason"` |
| Draft PR to review | `jplan set <key> status=review` | there is no passing verify for HEAD, or a report is missing for a reviewer of the tier |
| Implementer stops | `jti-gate` hook | build, lint or tests are red, 0 tests ran, or the tree changed after the last green run |
| Ready, reviewers, merge | `user-guard` hook | always asks you first |
| A release candidate | `jplan release candidate` | the tests are not green and you have not accepted exactly that result |
| Accept a test result, start a deploy | `user-guard` hook | always asks you first, on `jplan release accept`, `gh workflow run` and `gh run rerun` |
| A review round | `jflow-review` Workflow | a reviewer opened none of the changed files: its report is rejected |

Every refusal says what is missing and names its override, `force="reason"`. An override is recorded in the ledger and read by Improve.

## Review depth follows risk

`jplan tier` reads the diff, the plan's class and the profile's sensitive paths:

| Tier | When | Reviewers | `/code-review` |
|---|---|---|---|
| light | under 100 changed lines, no sensitive path, simple plan | code, sceptic, lens | `medium` |
| standard | everything else | code, sceptic, lean, lens | `high` |
| full | hard plan, sensitive code, or over 600 lines | code, sceptic, lean, lens, security, and every reviewer the profile names | `high`; `max` for hard plans or sensitive code |

A one-line change to a config value on a sensitive path stays standard, with the security reviewer added. Test files do not count towards the size. The profile's own reviewers run at full tier only, beside the general ones. Every reviewer of a round starts at once; at full tier, `/code-review` starts after the others return.

## Profiles: one pipeline, any project

Everything project-specific lives in one JSON file per project, `<planning root>/_profiles/<project>.json`, next to a notes file the flow keeps up to date:

```json
{
  "project": "shop",
  "root": "~/code/shop",
  "repos": ["api", "web"],
  "checks": {
    "api": [{ "name": "test", "run": "dotnet test", "tests": "Total tests: (\\d+)" }],
    "web": [{ "name": "build", "run": "npm run build" },
            { "name": "test",  "run": "npm test -- --watch=false", "tests": "(\\d+) total" }]
  },
  "reviewers": { "security": "security-review" },
  "sensitivePaths": ["auth", "payment", "migration"],
  "prReviewers": { "web": ["alice"] },
  "validationSlots": [{ "name": "local", "start": "npm run dev", "exercise": "Playwriter on http://localhost:3000" }]
}
```

| Preset | For | What it brings |
|---|---|---|
| **starter** (`sets/core/profiles/_template.json`) | any repository | check blocks for Node, .NET, Go and Python, general reviewers, one local validation slot |
| **ato** (`-PluginSets ato`) | Visma Advisory Tools: core, Recon, taxation, tna | nine specialised reviewers at full tier, production logs in planning, Jira Cloud TAC, validation slots, Confluence lookup, flag-removal procedure, the daily log watch over Application Insights, the release track for core, tna, Recon and taxation |
| **eaccounting** (`-PluginSets eaccounting`) | Visma eAccounting | PR guidelines checked line by line, Spiris design system, local-app slots |

No profile yet? On the first `/jflow` in a new project, the flow copies the starter, fills in what the repo tells it (build and test commands from its README, CLAUDE.md, package or solution files), and asks you once for the rest. A project's tooling stays in that project: ATO's reviewers never review your side project.

## Many tasks at once

![Six task lanes fan out from one point; two amber dots are parked at a gate, one dashed lane is a session with no task](docs/img/many.svg)

`jplan ls` lists every open task with its status and what it waits for. The **Mayor** is an opt-in overseer. Every 10 minutes it joins GitHub, your sessions and the ledger into `BOARD.md`, at zero tokens. Once a day it writes the morning digest:

- **Waiting on you**: a numbered list, oldest first, so you can answer "1 yes, 2 drop, 3 B" in one message.
- **Merge order** for approved, green PRs.
- A **Slack draft** asking for reviewers, written to a file and never sent.
- **Night jobs**, off until you switch them on: a flag-rollout check that drafts flag-removal PRs up to green CI, and a weekly read-only audit of one repo that writes ticket drafts. A job counts as a success only when the headless run really succeeded, with no permission denials.

Details in [docs/mayor.md](docs/mayor.md).

## It improves itself, carefully

Every correction you make and every real defect review finds is recorded as an event in the ledger. Each week **Improve**:

1. finds event classes that repeat across tasks (`jplan stats detail`),
2. finds tool calls that failed and then worked a different way (`jplan mine`),
3. proposes **one** change to the generator: a receipt or hook first, then a skill line, then a project note,
4. proposes **one** deletion: a rule the last 20 tasks show did nothing.

A change is applied only after your yes. One that does not lower its number within ten tasks is proposed for removal.

## Install

Needs Claude Code (signed in), PowerShell 7 (`pwsh`), `git` and `gh` (`gh auth login`). The installer fetches Go (to build `jplan`) when it is missing.

```sh
gh repo clone jurgiskisunas-visma/jflow
pwsh -File jflow/install.ps1                      # any project
pwsh -File jflow/install.ps1 -PluginSets lean     # plus ponytail (recommended; third-party hooks, needs node)
pwsh -File jflow/install.ps1 -PluginSets ato      # plus the ATO preset
pwsh -File jflow/install.ps1 -PlanningRoot ~/plans  # ledger somewhere else
pwsh -File jflow/install.ps1 -WhatIf              # show what would change
```

Then restart Claude Code and run `/jflow <ticket or description>` in any repository.

What the installer does, in order. It is safe to re-run, and every replaced file is backed up to `~/.claude/backups/`.

1. Installs the missing tools.
2. Adds the marketplaces and plugins of the chosen sets, from `plugins.json`. Core is superpowers and frontend-design; `lean` adds ponytail.
3. Copies `claude/` into `~/.claude`: the skill and its stage cards, the agents, the hooks and the review Workflow.
4. Adds one import line to your `CLAUDE.md`. Your own rules stay.
5. Registers the hooks and two settings: `CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS` and `PONYTAIL_SUBAGENT_MATCHER`.
6. Tests and builds `jplan` into `~/.claude/bin`.
7. Seeds the planning root with the profiles.

| Command | Result |
|---|---|
| `install.ps1` | the flow, `jplan`, the hooks, the starter profile, core plugins |
| `install.ps1 -PluginSets lean` | plus ponytail and `node`; its rules reach the main session and the implementer only |
| `install.ps1 -PluginSets ato` | plus the ATO marketplace (private), its reviewers and skills, the ATO profile, `dotnet`, `az` |
| `install.ps1 -PluginSets eaccounting` | plus the eAccounting profile and notes |
| `install.ps1 -Personal` | every set, and `personal/CLAUDE.md` replaces `~/.claude/CLAUDE.md` (owner only) |

The Mayor is installed separately and stays off until you enable it: see [docs/mayor.md](docs/mayor.md).

## What is in here

| Path | Content |
|---|---|
| `claude/skills/jflow` | the pipeline: `SKILL.md` (the core, about 1,400 words) and `cards/<stage>.md` (one card per stage) |
| `claude/workflows/jflow-review.js` | the review loop: tier, every reviewer at once, coordination, fixes, three rounds at most |
| `claude/agents` | planner, implementer, designer, muse |
| `claude/hooks` | `user-guard` (secret files, outbound actions), `jti-gate` and `jti-receipt` (implementer receipt), slot lock, tests |
| `claude/skills/*` | `j-peer-review`, `j-unflag`, `j-release`, `write-for-review`, `clean-code`, `friction-to-skill` |
| `jplan/` | the ledger, receipts, tier, PR state, the Mayor; Go, with tests |
| `sets/<set>/` | presets: profiles, notes and project-only skills (`core`, `ato`, `eaccounting`, `personal`); `lean` is plugins only |
| `plugins.json` | marketplaces, plugins, skills and tools per set |
| `docs/` | [usage](docs/usage.md), [how it works](docs/how-it-works.md), [the Mayor](docs/mayor.md) |

## Measured so far

- **Before this version.** 47 pipeline runs were mined from the owner's sessions:
  - the review tier was cut by the orchestrator in 4 of 12 runs;
  - the orchestrator wrote code itself in about 10 of 23;
  - 33 of 73 tasks sat waiting on the owner.

  This version's receipts and computed tier answer the first two, and the digest and the queue limit answer the third.
- **Targets for the next 10 runs.**
  - The tier is cut 0 times.
  - At most 3 owner messages per run (median).
  - Fewer than 10 tasks wait on the owner, with a median age under 3 days.
  - At least 3 unattended runs end in a usable draft.
- **First task through `/jflow`.** A CI run went from 36 to 41 minutes down to 18m31s, with the same 8,163 tests.
- **Speed of `jplan`.** Each call takes 25 ms, cheap enough to run after every stage.
