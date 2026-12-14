# Stage: intake

1. Resolve the task: `jplan show <key>`. Missing: `jplan new <project> <key> title=... type=implement|investigate|review`. Work without a ticket gets a slug. When `jplan new` refuses because too many tasks wait on the human, say so and stop: clearing the queue comes first.
2. Write the ledger line. The key never changes: when a slug task later gets a ticket, `jplan set <key> jira=<JIRA-KEY>` and keep using the slug. When the profile has a Jira prefix and the task has no ticket, the ticket key is a question for the plan gate, so no branch, commit or PR title carries a placeholder. A `sources` recipe in the profile may say a small fix needs no ticket.
3. Load the profile and the project notes. Read `handoff.md` and `plan.md` if they exist and continue from the recorded `next`.
4. For a Jira key, fetch the ticket with the profile's `jira.tool` (a key with the `jira.legacy` prefix: `jira.legacy.tool`) and write what, why, source and done criteria into `task.md`.
5. Fit check: clear enough to plan, and one task? If not: `status=waiting`, state the question with your recommended answer, stop.
6. Preflight: the drives of the planning root and the worktrees have at least 10 GB free. Less: say so and stop.

## A list of findings instead of a task

Scanner screenshots, an export, an alert digest. Follow the profile's `sources.<name>` recipe; none: ask how findings group and when a ticket is needed, write the recipe, continue.

1. One batch task (`jplan new <project> <source>-<date> type=investigate`); every finding a row in its `task.md`: id, severity, location, what the source recommends, due date. Confirm rows against the source system when a tool exists.
2. Group rows into fix units: one unit is what one PR set fixes.
3. Sort each unit: **fix now** (an implement task), **hand off** (a ticket draft in `tickets/<n>-<slug>.md` with the finding, the proposed fix, a proposed assignee), **ignore** (false positive or accepted risk, with the reason).
4. One gate for the sorting. After the yes: fix-now units run as a batch, tickets and ignores go through the approval gate.
5. Close when every row has a PR, a ticket key or an ignore reason.
