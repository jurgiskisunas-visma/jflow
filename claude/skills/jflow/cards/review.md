# Stage: review and fix loop

**Tier.** `jplan tier <key>` computes it from the diff, the plan class and the profile's sensitive paths, and prints the reviewer roles, the agent for each, the report path for each and the `/code-review` effort. You never lower it; the human may, with `jplan set <key> tier=<x> force="<their reason>"`.

**Run.** Start the saved Workflow `jflow-review` with the task key, the task folder and the worktree. It reads the tier and starts every reviewer of the round at once. The `code` role runs `/code-review <effort>` (no `--comment`, no `--fix`); at full tier the profile's own reviewers run beside the general ones as `project-<role>`; at full tier or effort `max`, `code` starts after the others return. It rejects a report whose reviewer opened none of the changed files, stops when a round has no usable report, gives each round the list of findings already dismissed, and stops after three rounds. Without the Workflow tool, do the same by hand in that order.

**Briefing reviewers.** Each gets the diff, the task folder and the plan's acceptance criteria; the plan's own claims come last, as claims to test, not facts. Never tell a reviewer what to ignore. The Tier phase runs `jplan consumers <key>`; when it finds hits, the coordinator checks `evidence/consumers.md` against the plan's `## Consumers` section and keeps a finding for a name with hits the section does not cover, when the hit breaks on its lines.

**Coordinating** (as `j-peer-review` step 5): merge duplicates, confirm each finding on the actual lines, keep findings about behaviour, correctness, security, real test gaps and rollout, drop code preference. A finding needs a concrete failing case: this input leads to this wrong result. A `shortcut:` comment that names its limit is a decision, not a finding. The approach check runs too: what was built is judged, not only whether it matches the plan.

**Every reviewer** also tries each value interpolated into a shell command, SQL, a URL, a regex or a path with an apostrophe, a quote, a space, `&`, `%`, `$` and non-ASCII text. The sceptic is in every tier.

**Fix loop.** At most three rounds: the implementer fixes, `jplan verify`, re-review only the changed parts. From round 2 only `must` findings block; kept `should` findings are listed as not blocking for the evidence gate. A fix round that changes nothing stops, with the implementer's reasons, for the human. A finding is raised once. In a batch, a finding fixed in one unit is grepped for in the siblings and fixed there in the same round. Still open after round three: stop and hand the list to the human. A clean end runs `jplan delta <key> done review=full head=<sha the last round read>`, which records the worktree HEAD as reviewed for the push hook.

**After review.** Any later commit, in the worktree or another repo of the task, is a delta: `jplan delta <key> [dir]`, its reviewers (sceptic and code always, more as it says), fix and re-review at most twice, `jplan delta <key> [dir] done`, then push.
>>>>>>> origin/main

Kept findings are events: `jplan event <key> review-finding "<what> Generator: <step>"`.
