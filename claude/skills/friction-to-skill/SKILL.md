---
name: friction-to-skill
description: Use when the same friction happened twice in a session (a repeated correction, a knowable environment failure, a bug class a local gate could have caught, context rediscovered), or the user says "stop making me repeat this" or "fix the skill, not the output".
---

# Friction to skill

The trigger and the order of preference are in the "Self-improvement" block of the user's `CLAUDE.md`. This skill is the procedure: fix the generator, not only the current output.

## Mechanisms, strongest first

| Mechanism | Guarantees | Use when | Lives in |
|---|---|---|---|
| **Hook** | Yes: runs every time, no model judgment | The rule can be checked mechanically (a command shape, a file pattern, a build after an edit) | `~/.claude/hooks/*.ps1` + `settings.json`, or a plugin's `hooks.json` |
| **Skill** | No: the model must invoke it | A multi-step procedure or a judgment call recurs | `~/.claude/skills/<name>/SKILL.md`, or the repo's `.claude/skills/` |
| **CLAUDE.md line** | Advisory | A short always-on constraint that cannot be checked mechanically | `~/.claude/CLAUDE.md` or the repo's |
| **Memory note** | Recall only | A fact worth remembering that prescribes no behaviour | the project memory folder |

## Procedure

1. **Name the friction in one line.**
2. **Pick the mechanism** from the table.
3. **Find the existing generator first.** Grep the skills, `CLAUDE.md` files and hooks before creating anything: the rule usually exists and is too weak, scoped wrong, or not registered (a hook script with no `settings.json` entry never runs).
4. **Edit, do not add.** A new rule deletes or narrows the one it overlaps, and a contradiction with an old rule is resolved, not stacked on.
5. **Match the form to the failure.** A skipped rule needs a prohibition with the specific loophole closed. Output of the wrong shape needs a positive recipe of what the output is; a prohibition backfires there. A missing element needs a required slot in a template.
6. **Say the path, then apply.** Repo files and shared plugins: propose and wait. The user's `CLAUDE.md`, a user-level skill or a memory note: apply and report in one line what will now happen differently.
7. **Verify it fires.** A hook gets a payload smoke test (`echo '<json>' | pwsh -NoProfile -File <script>`; exit 2 blocks, 0 passes). A skill gets tried on the next real instance.

Not a rule: a one-off, or taste that varies per artifact.

If the table sends you to the wrong mechanism twice, fix this file.
