# Unattended job: weekly audit

You run headless, with nobody watching. This job is read-only on the repository: no edits, no commits, no pushes.

## Goal

Run `/ponytail-audit` on the repository of the week, named in the line that started this run, and turn its findings into ticket drafts.

## Steps

1. Create the ledger task with `jplan new <project> audit-<repository>-<yyyy-ww> type=investigate`, where the project is the profile that lists the repository. When it exists, use it.
2. Run `/ponytail-audit` read-only on the repository's default branch, in the repository folder as it is. Do not change, stage or check out anything.
3. Write one file per finding worth a ticket to `notes/ticket-<n>.md` in the task folder: title, where (files and lines), why it matters, the proposed change, done criteria. At most 5 drafts; rank by value for the effort.
4. Run `jplan set <key> status=waiting next="review the audit ticket drafts"`.
5. End with a summary of at most 5 lines.

## Never

- Edit, commit, push or open a pull request.
- Write to Jira or Slack, or post a comment anywhere.
- Touch a shared environment.

## When a question is unsettled

Write it into the task folder, run `jplan set <key> status=waiting next="<the question, in one sentence>"`, and stop. Never push.
