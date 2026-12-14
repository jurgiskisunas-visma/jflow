# Stages: pr, evidence, land, close

**Draft PR.** Test the title against the repo's checker when it has one (`.github/checkers/pr-title-checker_config.json`). Push the branch, open a draft PR with the repo's template as the body, `jplan set <key> pr=<url>`, then `jplan set <key> status=review`. When that refuses, it lists the missing verify file or reviewer reports: produce them, do not force.

With `prGuidelines` in the profile: go through every point that applies to this diff, fix what fails, write `evidence/pr-guidelines.md` with one line per point and its proof. Tick the template's guidelines box as the profile's `checkbox` says, only when that file shows every point met.

**Evidence gate.** As in SKILL.md. Wait for the human.

**Land**, after the human's ready. You own the PR until it can merge:

- `jplan pr <key>` is the state: checks, merge state, review decision, whether the PR head is your worktree head. Use it every time you look at the PR, and wait with the session's PR watch tool, not a sleep loop.
- A real CI or bot finding goes through the fix loop; answer the thread you fixed. A runner fault is rerun once and recorded as `gate-failure`.
- `CONFLICTING`, `DIRTY`, or `BEHIND` when the repo requires an up-to-date branch: merge the base in the worktree (no rebase, no force-push), keep both sides' intent (both entries of a list or enum; regenerate lockfiles and generated files; for ATO the conflict classes of `ato-workflow:sync-pr-with-master`), verify again, push. When two people changed the same behaviour and the winner is unclear, ask. `UNKNOWN`: ask GitHub again after a moment.
- A merge that touched this change's files needs a new verify and browser run; a clean merge of unrelated files needs the verify only.
- Reviewers from the profile's `prReviewers`; none: ask once and write them in.
- Mark ready only with `evidence/browser-<sha>.md` for the head commit. Re-read the PR body first when the profile has `prGuidelines`; tick the box again when a push reset it. The hook asks the human before `gh pr ready` runs.
- Merge, or auto-merge, only on the human's word or the profile's `autoMerge` for the repo. The hook asks before `gh pr merge`.

Report: CI, review state, who reviews, what is left for the human.

**Close.** `jplan reconcile apply` closes a task whose PRs all merged; the Mayor runs it daily. Add the project-note lines this task taught.
