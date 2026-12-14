# Stage: plan

Launch `j-the-problem-solver` (read-only) with the task folder path. Run `jplan consumers <key>` first when the task changes an existing type, message, contract or package, and pass `evidence/consumers.md`: the planner marks every hit changed, untouched-because, or out of scope.

The plan's first line is its class:

| Class | When |
|---|---|
| simple | one repo, a known pattern, a handful of files |
| normal | the default |
| hard | cross-repo coupling, data migration, concurrency, security-sensitive design, new architecture, or a very large scope; one sentence on why |

Only real difficulty earns hard; length is not thoroughness. A plan that grows past what one reviewer reads in ten minutes means the task should be split.

What the plan must carry, besides approach, files, tests, risks and rollout:

- `Flag: yes|no, <reason>`. Yes for a behaviour change users or other services can see; the gate decides.
- Per acceptance criterion an oracle that observes the outermost surface the ticket names (the page, the endpoint, the message). A unit test for a user-visible criterion is marked `proxy`.
- Per new file `copies: <path:line>`, the existing file it follows.
- Before any new code: does it need to exist, and is it already in the codebase? Reuse first, then the platform, then an installed dependency, then the least new code.
- Where a real choice exists: a minimal and a robust option, with a recommendation.
- Open questions in one round, each with a recommended answer.

**Design options.** The plan's `Design:` line says `needed: <screen>` when the task adds or reshapes something a person looks at and more than one sound layout exists. Then launch `j-the-designer` with the task folder, the screen, the profile's `design` entry and `<root>/_profiles/<project>.design.md`; mode `system` with a `design` entry (`system-bold` when the human asks for braver), else `modern`. It writes `design/options.html`, screenshots and `design.md`. Send `design.md` back to the planner, which records the option it builds on. The designer never edits the repo.

**Self-approval.** Class simple: record `Auto-approved: class simple` and go on. A flag removal (a task that only retires a rolled-out flag, titled `REMOVE FEATURE FLAG - …` / `REMOVE MINOR FLAG - …`, or "remove flag X") skips the planner: treat the flag as hard-set to its rolled-out value, delete the check and the branch that can no longer run, then only what that makes dead (parameters, fields, helpers, off-path tests, the enum entry). Map every reference yourself (case-insensitive, every spelling) and write a class simple `plan.md`. A profile `flagRemoval` procedure is followed for edits, commits and checks. Record `Auto-approved: flag removal` with the rollout evidence. Stop at the gate after all when the kept value is not clear (kill-switch, rollback flag, off in production), the flag is not in production, another PR already removes it, or the removal touches a schema, data, a public contract or another flag.

Then the plan gate of SKILL.md.
