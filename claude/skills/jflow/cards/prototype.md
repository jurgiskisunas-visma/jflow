# Mode: prototype

`/jflow prototype <key or description>` (also "fast prototype"). For work to be shown working, not shipped: an MVP, a spike, a demo. The implement track runs from launch to a final report with no gate and no question.

Nothing leaves the machine: never push, open a PR, write Jira or Slack, publish, merge, or touch a shared environment. Local branches `proto/<key>` in worktrees. A launch that says "with a draft PR" allows pushing the branch and a draft PR, nothing more.

| Stage | In prototype mode |
|---|---|
| Intake | The fit check never stops the run; unclear points are decided. |
| Plan | An existing `plan.md` is used as it is. Otherwise the planner writes milestones that each end in something that can be shown. No gate; you settle its options. Design options run; the planner's choice stands, the others go into the report. |
| Implement, verify | Per milestone in plan order; independent milestones may share a wave. Flags stay. |
| Review | One pass per milestone: `/code-review high` and the lens reviewer. Fix wrong results, data loss and broken builds; the rest goes to "before production". |
| Browser | As the browser card for milestones a page can show; a test that cannot run is recorded and the run goes on. |
| PR, land | Skipped unless the launch asked for a draft PR. |
| Evidence gate | Replaced by the final report. |

**Deciding without asking.** Every question that would go to the human is decided by you: the option that fits the goal, changes least, and is cheapest to reverse. Write it to `decisions.md` when made:

```
## D<n>: <the question in one line>
Options: <a> | <b> | <c>
Chosen: <which>, because <one sentence>
To change later: <what it costs>
Where: <file:line or milestone>
```

Decisions already recorded (`plan.md`, `handoff.md`, the ticket) are not reopened.

**Never stuck.** A milestone that fails three fix rounds is `partial`: commit what works, write `notes/partial-<milestone>.md`, go on. A dependent milestone uses the simplest stand-in, marked `PROTOTYPE:` in the code; nothing can stand in: `skipped` with the reason. Missing input is generated or estimated, and said so. A forbidden, destructive or secret-needing action goes under "needs you". A planner hand-back revises the plan and continues.

**Long runs.** After every milestone: commit, `jplan set <key> status=active next="<next milestone>"`, rewrite `handoff.md`. A restarted session continues from there.

**Final report** (`report.md` and the chat), three minutes to read: (1) ledger line, what works as a list a person can try, and `Worth taking further:` yes, no or not shown yet, with the evidence; (2) each milestone done, partial or skipped; (3) decisions made for you, costliest to reverse first; (4) stand-ins and estimates; (5) before production: open findings, missing tests, skipped gates, `jplan debt <key>`; (6) needs you. Then `status=waiting next="human reads the prototype report"`.
