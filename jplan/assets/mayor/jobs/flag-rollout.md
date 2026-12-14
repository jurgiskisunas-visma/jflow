# Unattended job: flag rollout

You run headless, with nobody watching. The run ends when you stop or hit the turn cap, so finish one task cleanly before you start the next.

## Goal

Find feature flags that are rolled out and have a removal ticket, and take the approved or self-approving flag-removal tasks through `/jflow` up to a draft pull request with green CI.

## Steps

1. Read the profiles under `<planning root>/_profiles/`. The `flagRemoval` and `jira` entries say where removal tickets live and how removal pull requests are named.
2. List the removal tickets that are open and assigned to the owner or to the removal service account. Read Jira; never write to it. Skip a ticket whose flag is not yet fully rolled out, and say why in the summary.
3. For each remaining ticket, find or create its ledger task with `jplan new` or `jplan show`. Take it only when its plan is approved, or when it is a flag removal, whose plan approves itself.
4. Run `/jflow` on the task in its own git worktree, never in the owner's checkout. Stop when the draft pull request exists and every CI check is green. Record the pull request with `jplan set <key> pr=<url>`.
5. End with a summary of at most 10 lines: tickets seen, tasks taken, pull requests opened, tasks left waiting and why.

## Never

- Mark a pull request ready, request reviewers, approve or merge.
- Write to Jira or Slack, or post a comment anywhere.
- Touch a shared environment: test, stage or production, shared databases, App Configuration or Key Vault.
- Work outside a worktree you created for the task.

## When a question is unsettled

Commit what you have to the task's branch, run `jplan set <key> status=waiting next="<the question, in one sentence>"`, do not push that branch, and go on with the next task.
