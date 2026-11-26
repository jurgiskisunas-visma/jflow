---
description: JTD - J the Designer. UI options for a new or reshaped screen, as one HTML prototype with a variant switcher and screenshots.
argument-hint: <screen or feature> [bolder | modern]
---

Launch the `j-the-designer` agent (JTD) via the Agent tool with this task:

$ARGUMENTS

If no argument was given, ask which screen or feature to design before launching.

Pass: the task's ledger folder (`<root>/<project>/<KEY>/`, root from `jplan root`; create the task with `jplan new` when it is missing), the repo path, and the `design` entry of the project's profile with the path of its notes file when the profile has one. The mode follows the agent's own table: a project with a `design` entry gets `system`, or `system-bold` when the words ask for more; a project without one gets `modern`.

Do not design in the main thread. When the agent returns, show the path of `options.html` and the screenshots, and relay its table of variants. The human picks.
