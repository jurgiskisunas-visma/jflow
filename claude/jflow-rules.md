# jflow rules

Installed by jflow and imported from `~/.claude/CLAUDE.md`. Edit it in the jflow repo, not here.

- One task per session. A new task gets a new session, not another prompt in an old one.
- Tasks live in the ledger at `<root>/<project>/<KEY-or-slug>/`, where `<root>` is what `jplan root` prints. When `jplan` is not on PATH, call `$HOME/.claude/bin/jplan` (`jplan.exe` on Windows). A task folder holds `task.json`, `task.md`, `plan.md`, `notes/`, `evidence/`, and `scratch/` for anything large.
- Use `jplan` (`jplan help`): `jplan ls` for what is open instead of scanning folders, `jplan new` at task start, `jplan set <key> status=... next=... stage=...` whenever state changes, `jplan event <key> <class> <note>` when the user corrects you or a review finds something, `jplan idea` to park an idea. `/jflow` runs a task through the pipeline.
- A session whose jflow task has an open PR owns it until merged: every PR event and every owner message about it runs the jflow `followup` card (triage, fix, delta review, reply to every item, watch CI). A `type=review` task (a colleague's PR) runs `j-peer-review` step 8 instead and never touches the author's branch. Never merge while `jplan feedback <key>` lists open items unless the owner said to force it with those items shown.
- The main session has no size limit: keep working in it past any context size, and keep subagent contexts small instead (narrow briefs, short output contracts). The context gate hook is off unless `handoffTokens` is set in `~/.claude/jflow.json`.
- When a task pauses for the day: write a hand-off file (state, decisions, next step, open questions, paths) to `<root>/<project>/<KEY-or-slug>/handoff.md` and continue from it in a fresh session. An idle gap alone is no reason to restart.
