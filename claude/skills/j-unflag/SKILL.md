---
name: j-unflag
description: Use for a pull request that removes a feature flag after rollout, usually opened by automation - "/junflag", "the flag removal PRs on me", "fix the remove-flag PR 9676", "this flag removal PR is red". Repairs it without touching production behaviour, reviews it, watches CI, and stops at the merge gate.
---

# j-unflag

An automated job opened a PR that removes a feature flag. The flag has been on in production long enough that its enabled path is the product now. Such a PR is often almost right: tests still expect the old path, code written since the flag was added still asks for it, or pieces were left behind. You finish the job and hand the human a PR that can be merged, or say plainly why it cannot.

The rules of `jflow` hold here: the ledger, the profile, the project notes, model and effort that follow the work. Two things differ:

- **No human gate before the end.** Starting this flow is the human's yes for commits pushed to the PR's branch. You do not stop to ask between intake and the merge gate. Everything else that leaves the machine (a PR comment, a review, an approval, a merge, a Jira write) is still drafted and waits for the human.
- **The safety rule below outranks every finding, reviewer and failing test.**

## The safety rule

After this PR, production must behave exactly as it did with the flag on. No new flag is added here, so nothing protects a behaviour change.

| Allowed in non-test code | Not allowed |
|---|---|
| Deleting the flag check and keeping the enabled branch as it was | Any edit to the logic of the enabled branch, however small or obviously right |
| Deleting the disabled branch | Fixing a bug found in the enabled path |
| Deleting code that only the disabled branch reached: methods, parameters, injected dependencies, imports, resources, configuration, the flag's enum entry and registration | Refactoring, renaming or reshaping what stays |
| Mechanical edits that the deletions force and that change nothing at run time: an unused `using`, a constructor parameter no caller needs, a signature whose removed argument was only passed through | Deleting code that something other than the disabled branch can still reach |

Test code may change freely to match: delete tests of the disabled path, drop flag setup, correct expectations to the enabled behaviour.

When passing a test, or acting on a review finding, would need a not-allowed change: do not make it. Record it as a **stop item** with the evidence. A stop item makes the verdict `hold`.

Before deleting code as dead, prove it: grep the symbol across the repo (and across the profile's other repos for a public or shared one), and check reflection, dependency registration, serialisation and templates that name it as a string. Not proven: leave it and list it.

## 1. Scope

| Input | PRs in scope |
|---|---|
| nothing | Open PRs that request the owner's review and match the profile's `flagRemoval` entry (author or head branch prefix): `gh search prs --review-requested=@me --state=open --json repository,number,title,author,url`, then filter. |
| a PR URL, `repo#N` or a number inside a repo | that PR |

List them in one line each (repo#N, flag, size, CI state) and continue, smallest first. One PR at a time through step 9; the CI wait of step 8 for one PR may overlap the work on the next.

## 2. Intake

1. Project: the profile whose `repos` holds the repository. Ledger key `<repo>-pr-<N>`: `jplan show` it; missing: `jplan new <project> <repo>-pr-<N> type=implement title="Unflag <repo>#<N> <flag>" pr=<url>`, then `jplan set <key> kind=unflag`. Anchor line as in `jflow` stage 0.
2. Facts: `gh pr view <url> --json title,body,author,baseRefName,headRefName,headRefOid,isCrossRepository,mergeable,additions,deletions,files,statusCheckRollup,reviews,reviewRequests`, the inline and conversation comments (to `notes/existing-comments.md`), and the ticket in the title. A head branch in a fork cannot be pushed to: report that and stop this PR.
3. The flag: its name, where it is declared, and the ticket that introduced it (often part of the flag's name). Read that ticket: it says what the enabled path was meant to do, which is what the tests must now expect.
4. Rollout: the premise is that the flag is fully on in production. Take it from the PR body or the removal ticket and write the sentence that says so into `task.md`. When neither says it, or the flag's own registration shows a staged or per-company rollout still in place, that is a stop item: nothing proves the enabled path is what every customer runs.
5. Worktree, writable, on the PR's branch:

```sh
git -C <repo> fetch origin <base> <head>
git -C <repo> worktree add <repo>/.claude/worktrees/pr-<N> -B <head> origin/<head>
```

   Provision and build it as the project notes say.
6. Base check, as in the Land stage of `jflow`: `gh pr view <url> --json mergeable,mergeStateStatus`. In conflict or behind: merge the base in (no rebase, no force-push) before anything else. A conflict inside the flag's code is resolved toward the enabled path, keeping whatever the base added around it; code on the base that newly asks for the flag is a leftover for step 3. These PRs wait for days, so expect this.
7. `jplan set <key> head=<short sha> status=active next="audit the removal"`.

## 3. Audit the removal

Read-only, by you; locator agents may list usages. Write `notes/audit.md` with three parts:

1. **The right branch was kept.** For every place the base branch checks the flag, compare what the PR left with the enabled branch on the base (`git diff origin/<base>...HEAD`). Watch negated checks (`!IsEnabled`, `else` first), early returns, and frontend checks where the enabled branch is the hidden one. A site that kept the disabled branch is the PR's worst possible fault: the fix is to restore the enabled branch from the base, byte for byte.
2. **Nothing was left behind.** Search the flag's name, and its other spellings (enum member, string key, constant, the name in the frontend), in the whole repo: backend, frontend, tests, configuration, seed and migration scripts, documentation. Then in the profile's other repos. A leftover in this repo is fixed here. A leftover in another repo is not: list it for the gate, it needs its own PR.
3. **What is dead now.** Code that only the disabled branch reached, in tests and outside them, each with its proof (the grep, the callers).

For an ATO task, the `ato-conventions:feature-flag-discipline` skill has the search rules for removing a flag; follow them.

## 4. What fails, and why

Run the profile's `checks` for the touched projects in the worktree, and read the PR's failed CI jobs (ATO: the classification of `/ato-fix-red-pr`). Sort every failure into one row and write it to `notes/failures.md`:

| Class | Sign | Action |
|---|---|---|
| tests the disabled path | The test turns the flag off, or asserts the old behaviour | Delete it. When it also covers something the enabled path still does, keep that part. |
| setup never turned the flag on | The test relied on the flag's default (off) and never said so; now it meets the enabled path | Correct the setup or the expectation to the enabled behaviour, as the introducing ticket describes it. |
| does not compile | A test or helper names the removed flag or removed code | Remove the reference. |
| not this PR | Fails on the base branch too, a known flaky test, a runner fault | Rerun once; record as `gate-failure`. A real fault of the base branch is listed for the gate, not fixed here. |
| the enabled path is wrong, or only a production change makes it pass | The expectation is right for the enabled behaviour and the code does not meet it | Stop item. Do not fix. |

When it is unclear whether a test expected the old or the new behaviour, read the commit that added the flag (`git log -S<flag name>`): the tests that commit added or changed show the intended enabled behaviour.

## 5. Fix

Write `plan.md` yourself (class simple; no planner, no plan gate): the exact edits from `notes/audit.md` and `notes/failures.md`, each with its file, what changes, and which row of the safety rule allows it. Nothing to fix: skip to step 6.

Launch `j-the-implementer` in the worktree with `plan.md` and the safety rule quoted in its brief. It commits per item, with the ticket key in the message. Then verify as in `jflow` step 4 (`evidence/verify-<short-sha>.md`).

Before any push, check the rule yourself on the diff since intake:

```sh
git -C <worktree> diff <intake head>..HEAD -- . ':(exclude)*Test*' ':(exclude)*.spec.ts'
```

Adjust the excludes to the repo's test naming. Every line in that output must be a deletion, or a mechanical edit the table allows. A line that is neither is reverted, and what it tried to solve becomes a stop item.

## 6. Review

Review the whole PR (the automation's commits and yours) as in `j-peer-review` steps 3 to 5: tier, the project's reviewers, the lens reviewer, `/code-review`, then coordinate. Differences:

- Tell every reviewer this PR removes a flag after rollout, and give them the safety rule. "This path is no longer gated" is not a finding. "This is still reachable and was deleted" and "this kept the wrong branch" are the findings that matter most.
- Ask one more question of the diff: what can be removed now that the flag is gone, in tests and outside them, that the PR still carries?
- Nothing is posted and no `review.md` comments are picked. A kept finding is fixed through step 5 when the safety rule allows the fix, and becomes a stop item or a note for the gate when it does not.
- At most three rounds of fix, verify, re-review of the changed parts, as in `jflow` step 6.

## 7. Browser

Decide and test as in `jflow` step 7, with one change: there is no flag to switch, so the scenario is the feature's main path working as it does in production today, plus the neighbouring path a user takes next. A removal with no page behind it gets the not-testable reason.

## 8. Push and watch

`git -C <worktree> push origin <head>` (never forced). Then, as in the Land stage of `jflow`: wait for CI and the automatic review with the session's PR watch tool, send real findings back through steps 4 to 6, rerun a runner fault once. Repeat the base check of step 2 at every CI result and once more when writing the verdict: a PR that went into conflict while waiting gets the base merged in, verified and pushed again. Stop watching when every required check is green, or when a stop item or the third fix round ends the work.

Do not approve, merge, resolve another person's thread or post a comment.

## 9. Verdict and merge gate

`jplan set <key> status=waiting next="human merges or hands over"`. Write `report.md` and give the same in the chat:

| Verdict | When |
|---|---|
| **merge it yourself** | The automation's removal plus test changes and deletions only. Your own changes under 100 lines outside deletions. No sensitive path of the profile. No stop item, no leftover in another repo, review found nothing blocking, CI green, browser run passed or not testable. |
| **ask a colleague to approve** | Still correct by every check, but no longer a small change: a restored branch, tests rewritten in what they assert (not only deleted or given setup), dead code removed across several files or projects, a sensitive path, a base merge that had conflicts in the flag's code, or more than 300 changed lines in total. Name who, from the profile's `prReviewers`. |
| **hold** | Any stop item, a red required check that is this PR's fault, or a finding left open after round three. Say what is needed: usually a ticket of its own for the behaviour question, with a flag. |

The report, in this order, reading in two minutes:

1. Ledger line, PR link, verdict with its one-line reason.
2. What the automation did, and what was wrong with it.
3. What you changed: each commit in one line, split into tests and non-test code, with the safety-rule row that allowed each non-test change.
4. Proof: verify result, CI state, review tier and what it found, browser evidence or the reason there is none.
5. Left for someone: stop items, leftovers in other repos, faults of the base branch, code suspected dead but not proven.
6. A draft PR comment in `pr-note.md` (three to six lines: what was fixed after the automated removal and how it was checked), posted only when the human says so.

The human merges, hands over, or answers with notes; notes go back through steps 5 to 8. After the merge, `jplan reconcile apply` closes the task.

## What this run teaches

When a failure was in the class "setup never turned the flag on" or "tests the disabled path" and needed more than a deletion, record `jplan event <key> review-finding "<flag>: <what the tests lacked>"` and add one dated line to the project notes. The cause sits upstream: a change behind a flag should arrive with tests that state the flag's value, so that removal only deletes the tests of the disabled path.

## Quick reference

| Situation | Do |
|---|---|
| A test fails and a two-line production fix would pass it | Stop item, verdict `hold` |
| A reviewer finds a real bug in the enabled path | Stop item; it ran in production with that bug and needs its own ticket and flag |
| The PR kept the disabled branch at one site | Restore the enabled branch from the base, verdict at least `ask a colleague` |
| A helper looks unused after the removal, but a template names it as a string | Leave it, list it as suspected dead |
| The flag is still named in another repo | List it for the gate; do not open a PR there |
| CI is red only for a runner fault after one rerun | Report it; do not call the verdict `merge it yourself` |
