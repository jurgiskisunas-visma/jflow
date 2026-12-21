# Stage: implement and verify

**Worktree.** You create it. Fetch, branch from origin's default branch (never `HEAD`), `git worktree add`, provision it as the project notes say, `jplan set <key> worktree=<path> branch=<name>`.

**Baseline.** Before the first commit: `jplan verify <key> baseline`. It runs the profile's checks on the untouched base and writes `evidence/baseline-<sha>.md`, so a failure that was already there is a recorded fact, not a claim. No checks in the profile: it says how to add them; add them from the repo's own docs, then run it.

**Implement.** Launch `j-the-implementer` in the worktree with `plan.md` as the instruction and the relevant project-note lines. It commits after each work item. A question the plan does not settle comes back to you, not guessed; you answer it or take it to the human. You do not write product code yourself: a fix goes back to the implementer.

**Verify.** `jplan verify <key>`. It refuses an empty branch or a dirty tree, runs every check, logs to `scratch/`, and writes `evidence/verify-<sha>.md`: each check's exit code and test count, failures that also failed on the baseline marked `base`, and `result: pass|fail`. A check with zero tests run fails. Then run the oracle of each acceptance criterion that can run before a PR, and append to the same file one line per criterion: its oracle and what it showed, or `pending: <CI, rollout>`.

**Side repos.** A change the plan did not foresee in another repo (a fix a measurement showed, a guard a sibling needs) is part of this task, not a side job. Make its worktree the same way, launch `j-the-implementer` there, run the repo's checks, then `jplan delta <key> <dir>` and its reviewers before any push. The push hook refuses it otherwise.

Fail: back to the implementer with the log tail. The same check failing twice for the same reason: stop and report. Any new commit needs a new verify.
