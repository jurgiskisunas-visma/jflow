---
description: JTPS — J the Problem Solver. Turn a Jira ticket or task description into a reviewed, battle-tested implementation instruction.
argument-hint: <PROJ-123 | task description>
---

Launch the `j-the-problem-solver` agent (JTPS) via the Agent tool with this task:

$ARGUMENTS

If no argument was given, ask which Jira key or task description to work on before launching.

Pass the current repo path and the path the plan goes to: `plan.md` in the task's ledger folder (`<root>/<project>/<KEY>/`, root from `jplan root`; create the task with `jplan new` when it is missing).

Do not do the analysis yourself in the main thread — the agent owns it. When it returns, relay its summary and the path to the plan, and offer to hand it to `/jti`.
