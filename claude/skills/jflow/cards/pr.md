# Stages: pr, evidence, land, close

**Draft PR.** Test the title against the repo's checker when it has one (`.github/checkers/pr-title-checker_config.json`). Push the branch, open a draft PR with the repo's template as the body, `jplan set <key> pr=<url>`, then `jplan set <key> status=review`. When that refuses, it lists the missing verify file or reviewer reports: produce them, do not force.

With `prGuidelines` in the profile: go through every point that applies to this diff, fix what fails, write `evidence/pr-guidelines.md` with one line per point and its proof. Tick the template's guidelines box as the profile's `checkbox` says, only when that file shows every point met.

**Evidence gate.** As in SKILL.md. Wait for the human.

**Watch from the draft on.** As soon as the draft PR exists, start the session's PR watch until the PR is merged (T3: `watch_pull_request` with `until:"merged"`). Never stop it because checks went green or the PR was approved. It stops only when the PR is merged or closed, or when the human says stop. Every wake, and every message from the owner while the PR is open, runs `cards/followup.md`. Feedback on a draft is handled the same way as feedback on a ready PR. The `jplan followup-gate` hook enforces this:
- The turn cannot end while the task's open PR has no watch with `until:"merged"`.
- It cannot end once while there is open feedback the session has not seen yet.
- A watch that would end before the merge is denied.
- An unwatch asks the owner.

**Land**, after the human's ready. You own the PR until it is merged:

- `jplan pr <key>` is the state: checks, merge state, review decision, whether the PR head is your worktree head. `jplan feedback <key>` lists the review threads, review bodies and comments that are still open. Run both every time you look at the PR. Wait with the PR watch, not a sleep loop.
- CI failures, bot findings and review comments go through `cards/followup.md`. Every item gets a reply, not only the ones that were fixed.
- `CONFLICTING`, `DIRTY`, or `BEHIND` when the repo requires an up-to-date branch: merge the base in the worktree (no rebase, no force-push), keep both sides' intent (both entries of a list or enum; regenerate lockfiles and generated files; for ATO the conflict classes of `ato-workflow:sync-pr-with-master`), verify again, push. When two people changed the same behaviour and the winner is unclear, ask. `UNKNOWN`: ask GitHub again after a moment.
- A merge that touched this change's files needs a new verify and browser run; a clean merge of unrelated files needs the verify only.
- Reviewers from the profile's `prReviewers`; none: ask once and write them in.
- Mark ready only with `evidence/browser-<sha>.md` for the head commit. Re-read the PR body first when the profile has `prGuidelines`; tick the box again when a push reset it. The hook asks the human before `gh pr ready` runs.
- Merge, or auto-merge, only on the human's word or the profile's `autoMerge` for the repo, and only when `jplan pr <key>` and `jplan feedback <key>` both exit 0. When feedback is open, show the items and ask "force merge ignoring these?". The hook blocks `gh pr merge` while feedback is open, unless the command carries `JFLOW_FORCE_MERGE="<reason>"`.

Report: CI, review state, who reviews, open feedback, what is left for the human.

**Close.** `jplan reconcile apply` closes a task whose PRs all merged; the Mayor runs it daily. Add the project-note lines this task taught.
