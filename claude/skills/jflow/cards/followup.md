# Stage: followup

Runs every time something happens on an open PR of the task: a check finishes, a review or comment arrives, or the owner sends a message while the PR is open. The owner does not explain this procedure again; it runs on its own.

1. **Look.** Run `jplan pr <key>` and `jplan feedback <key> html=<taskDir>/scratch/pr.html`. In T3, show the page with `html_preview` and then `html_render`. Elsewhere, give the page's path.
2. **Red check.** Sort each failure into the `fix-red-pr` classes, with the log line as evidence:
   - PR_BUG: goes to the loop as an item.
   - FLAKY or INFRA: rerun once and record it as a `gate-failure` event.
   - MASTER_BUG: never fixed on this branch. Draft a separate fix for the owner.
3. **Loop.** Run the Workflow `jflow-followup` with `{key, taskDir, worktree, input}`. `input` is the owner's message, if one woke you. Without the Workflow tool, do its steps by hand in the same order: collect, triage, fix, verify, delta review (`jplan delta`, its reviewers, `jplan delta ... done`), push, draft replies. A fix in another repo of the task gets its own delta review there before its push.
4. **It stops with `ask`.** Ask the owner every question in one round, each with your recommendation. Record each answer in `decisions.md` and run the loop again.
5. **It stops with an error.** Report it and stop: a failed verify, review findings still open after the last round, or a push that did not land.
6. **Replies.** Show the drafts as one list and post them in one batch, on the owner's yes:
   - A thread gets a reply in the thread, through `pulls/{n}/comments/{id}/replies`.
   - A review body or a top-level comment gets one PR comment that quotes it.
   - Then resolve every thread marked `resolve`, unless the profile says `resolveThreads: "commenter"`.
   - Never resolve a design thread you did not settle.
7. **Record.** Append one line per item to `feedback.md`: `- <id> <disposition> <evidence> <reply URL>`. Run `jplan feedback <key>` again and render the page again.
8. **Events.** Record each fix that came from a real defect as `review-finding`, ending with `Generator: <step>`. Record each owner correction as `correction`.
9. **Watch.** Leave the PR watch on.

Scope change in the owner's input: ask whether it belongs in this PR or in a new task. Never widen the PR silently.

Only the owner's word, or the profile's `autoMerge`, merges, and only after both `jplan pr <key>` and `jplan feedback <key>` exit 0. If `jplan feedback` lists open items, show them and ask: "force merge ignoring these?" Only after a yes may you run `JFLOW_FORCE_MERGE="<their reason>" gh pr merge ...`. The hook blocks every other merge.
