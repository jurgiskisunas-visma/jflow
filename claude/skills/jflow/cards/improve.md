# Improve (weekly)

Runs from the Mayor's first daily run of the week, or by hand. It does not wait for a close.

1. `jplan stats detail`. A class seen in 3 or more of the last 20 tasks is a pattern; a single bad task is not.
2. `jplan mine days=7`: tool calls that failed and then worked a different way, grouped. A group that repeats across sessions is a pattern too: something the flow could have known (a wrong shell, a missing tool, an expired token, a command form).
3. Read the notes of the pattern's events or the examples of the group, and name the common cause in one line. No common cause: do nothing.
4. Propose **one** change to the generator, in this order of preference: a `jplan` receipt or a hook, this skill or a profile, a project-note line. Also propose **one** deletion: a rule, card line or step that the last 20 tasks show did nothing. Show the diffs and the evidence (tasks, events, sessions). Apply only after the human's yes.
5. Record it in `<root>/_profiles/improvements.md`: date, class, change, the count it should lower, the task count at that moment.
6. Entries 10 or more tasks old whose class did not drop: propose removing that change.
7. **Cost, after the fact.** The cost line is written at the evidence gate or the findings gate: tier, what ran (reviewers, `/code-review` effort, fix rounds), findings kept and dropped. The `tokens` field is filled by the Stop hook. Over the last 20 tasks, a stage that kept nothing in five or more of them is a candidate to trim; one expensive task is not. Never propose a cheaper model or a skipped review for a stage that found a real defect in that window.
8. **Debt.** List `shortcut:` markers older than 60 days across the profile repos (`/ponytail-debt` in each); one with no trigger is a ticket draft.

One change per run. A lesson from one task or one repository's quirk goes to the project notes, not into this skill.
