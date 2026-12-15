# PR follow-up loop and merge gate - design

Approved 2026-12-15.

## Intent

Once a jflow task has a PR, the session owns it until it is merged or closed. Every review comment, bot finding, red check and new message from the owner goes through one short, fixed procedure, and the owner never has to type that procedure again. No merge happens while feedback is open, unless the owner forces it with the open items in front of them.

Why: in 20-38 past sessions the owner typed the same steps by hand (read every comment, judge it, fix the valid ones, review and retest, reply to each, resolve, watch CI until green). In 9 sessions they had to ask for CI watching more than once. In TAC-119 PR #202 merged while three notes in the approving review were unread, because the merge prompt showed only the command line. The earlier `j-crew` step 12 had most of this loop. It was replaced on 2026-11-26 by the Land step, which only says "wait with the PR watch tool".

## Goals

- **Watch until the end.** The watch runs from the draft PR until it is merged or closed (`until:"merged"`), not only until checks go green.
- **One loop for all follow-up.** PR events and the owner's own input both run through the follow-up loop: collect, triage against the code and `decisions.md`, fix with the implementer, verify, light review, push, reply to every item, resolve, then record it in the ledger.
- **`decisions.md` in every task.** It is where replies get their reasons.
- **A deterministic merge gate.** `gh pr merge` is blocked while feedback is open. Only `JFLOW_FORCE_MERGE="<reason>"` gets past it, and even then the human is asked, with the ignored items listed.
- **A visual overview.** `jplan feedback html=<path>` writes one self-contained HTML page with the PR state, the checks and every feedback item with its disposition. In T3 it is shown with `html_preview` and `html_render`.

## Non-goals

- No new T3 or Claude Code plugin panel. The page is shown with the T3 tools that already exist.
- `jplan pr` output is unchanged. The cards run `jplan feedback` next to it.
- Replies are not posted automatically. Posting stays behind the existing hook, as one batch the human says yes to.

## Anti-goals

- Agreeing with every comment, or writing "Thanks, fixed" without a commit SHA.
- Replying before the push.
- Resolving a design thread that the agent did not settle.
- Merging on approval alone.

## Decided

- **Open feedback.** An item is open when it is an unresolved review thread, a review with a non-empty body, or an issue comment, written by anyone other than the PR author, and it has no valid line in `<task>/feedback.md`. A resolved thread is closed even without a line.
- **`feedback.md` lines.** Each line has the form `- <nodeId> <fixed|answered|declined|deferred|noise> <evidence>`. Every disposition except `noise` must include the `https://` URL of the reply. `noise` needs a reason. A line that breaks these rules leaves the item open and says why.
- **PRs outside the ledger.** They are checked the same way, with no `feedback.md`. Only resolved threads count as closed, so merging one with comments needs the force marker.
- **Triage classes.** The classes are `fix`, `answer`, `decline`, `defer`, `noise` and `ask`. An item that is design-level, changes scope, or brings a new fact against a recorded decision goes to `ask`, and the human decides.
- **Light review.** It covers the fix diff only, with at most 2 rounds. When `jplan tier` says effort `max`, the full `jflow-review` Workflow runs instead.
- **Red CI.** Failures are sorted first into PR_BUG, MASTER_BUG, FLAKY and INFRA, the `fix-red-pr` classes. Only a PR_BUG enters the fix loop. A flaky or infra failure is rerun once.
- **Thread resolution.** The profile setting `resolveThreads` decides it: `"agent"` (the default) resolves threads that were fixed or were bot noise; `"commenter"` never resolves.

## Left to the builder

The HTML layout, the wording of the text output, and the names of internal helpers.
