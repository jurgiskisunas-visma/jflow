---
description: JTI — J the Implementer. Take a JTPS instruction document and implement it literally, with tests and a verified build gate; no design decisions, no review round — review happens once, before the PR.
argument-hint: <path to approach doc | PROJ-123 | "continue">
---

Launch the `j-the-implementer` agent (JTI) via the Agent tool with this task:

$ARGUMENTS

Resolving the instruction document:
- If the argument is a file path, pass it through.
- If it is a Jira key, look for `plan.md` in the task's ledger folder (`<root>/<project>/<KEY>/`, root from `jplan root`), then for `$HOME/.claude/j/plans/<KEY>-approach.md`. Pass the one that exists.
- If no instruction document exists, say so and offer to run `/jtps` first. Do not let JTI invent the plan itself.

JTI works in a worktree and never creates one: pass the worktree path and branch. If there is none yet, create it from the default branch of origin first.

Do not implement in the main thread — the agent owns the code changes. When it returns, relay its status (`done implementing` / `handed back to JTPS` / `blocked`), the branch and worktree, the files it changed, and the real build/lint/test output it reported.
