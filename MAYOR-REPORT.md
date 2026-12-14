# Mayor M4-M7 report

Branch `level5-mayor` in `D:/Projects/jflow-l5-mayor`, from `level5` at 55d6620. Plan: `D:/project-planning/personal/jflow-level5/plan.md` (D9-D16, M4-M7).

## Design

1. **Compaction card (M4, D16).** New command `jplan card`, a hook entry point of its own, so `jplan setup remove` (which strips the Mayor's `jplan hook` entries) never removes it and the Mayor switch does not gate it. On `SessionStart` with `source` `compact` it reads the last `Ledger: p/k - ` line of the transcript, finds the task and prints `hookSpecificOutput.additionalContext`: the ledger line, status, next, stage, and `<claude home>/skills/jflow/cards/<stage>.md` when it exists. Any other input: no output, exit 0. `stage` is a free field set with `jplan set <key> stage=...`; the known values are listed in the usage line.
2. **Morning digest (M5, D9-D11).** The board (`BOARD.md`, rewritten by every sync) gets three sections: a numbered "Waiting on you" list (waiting tasks, oldest first, age in days, next), "Merge order" (my non-draft PRs that are approved with green checks; a PR whose base is another open PR's head comes after it, then oldest first), and the profile note. Sync writes `_mayor/drafts/slack-<date>.md` listing my non-draft PRs whose review decision is `REVIEW_REQUIRED`, with the profile's reviewers. `prReviewers` and `autoMerge` are read from every `_profiles/*.json` as `{ "<repo>": [...] }` and `{ "<repo>": true }`; repo names match the part after `owner/`, case ignored. When no profile has the key, the board says so once.
3. **Unattended jobs (M6, D13, D14).** `jobs` in `_mayor/config.json`. `jplan mayor run daily` runs the due jobs after the daily model run; `jplan mayor run jobs` runs them alone. Preflight, success rule and run log as specified; results go to `runs.log` as `job:<name>` and the board shows the last result of each job.
4. **Transcript mining (M7).** new command mine `[days=7]`, read-only; top 5 go into the brief's weekly Improve section as data.
5. **One binary.** See the last section.

## Progress

(updated per item)
