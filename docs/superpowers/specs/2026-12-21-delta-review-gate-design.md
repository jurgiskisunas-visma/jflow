# Delta review gate

## Why

hot-reload (ATO-19073): four side PRs in core, Recon, taxation and tna were spun off after the jflow review gate had run on the ato-host branch. An ad-hoc edit agent wrote them; no jflow reviewer ever saw them. A human reviewer then found that a clone path with an apostrophe broke the build, and a CI bot found a race in the same new `Exec` line. Two defects of one class reached a PR because nothing tied "a commit leaves the machine" to "someone reviewed that commit".

## Goals

- **Every pushed commit of a jflow task was reviewed.** A push, or `gh pr create`, from a repo of an open implement task is refused unless the task records that repo's HEAD as reviewed.
- **Every delta gets the sceptic and the code reviewer**, whatever its size.
- **Bigger or riskier deltas get more**: the tier rules run on the delta itself, and their roles are added (standard: test coverage, feature flag, lean, lens; full: every profile reviewer; sensitive config: security).
- **A repo the task did not plan for is still in scope**: its first push is refused until it is registered and reviewed from origin's default branch.
- Reviewers look for hostile input: every value interpolated into a shell, SQL, URL, regex or path string is tried with `'`, a space, `&`, `%` and non-ASCII.

## Non-goals

- `jplan verify` for side repos (it still checks the task worktree only).
- Gating sessions that own no jflow task, and peer-review tasks.

## Approaches

1. **Push hook plus a per-repo reviewed marker (chosen).** Deterministic, covers every path a commit can take to GitHub, small.
2. Card text only: advisory, and the card was not followed for the side PRs.
3. Review on every commit (post-commit hook): too many reviews of half-done work; the push is the moment that matters.

Delta size: the owner chose sceptic plus code on every delta, with the tier rules adding roles for bigger or riskier deltas.

## Design

- `task.json` gains `reviewed`: repo top-level path (lower case, forward slashes) to the last reviewed full SHA.
- `jplan delta <key> [dir]`: the range `reviewed..HEAD` (new repo: merge base with origin's default branch), the files in scope (changed in that range and also changed by the branch against its base, so a clean base merge is out of scope), the delta tier, the roles with agent and report path `evidence/delta-<head7>/<role>.md`. No file in scope: says so.
- `jplan delta <key> [dir] done`: refuses unless every role's report exists with a `Coverage:` first line, then records HEAD as reviewed. No file in scope: records it directly.
- `jplan delta <key> done review=full`: after a clean `jflow-review`, records the task worktree HEAD when every tier role has its `evidence/review-*/<role>.md`.
- `jplan push-gate dir=<dir> session=<id>`: exit 0 allows, exit 1 refuses with the commands to run. The repo matches an open implement task by worktree or `reviewed` key; else, when this session owns exactly one open implement task, the push is refused as an unregistered repo of that task; else allowed.
- `user-guard.ps1`: `git push` and `gh pr create` call the push gate (dir from `git -C`, a leading `cd`, else the payload cwd). Refused: deny. `JFLOW_FORCE_PUSH="reason"`: ask the human instead. Gate could not run: ask.
- `rolesFor` always includes `sceptic`. Default agent for a profile without one: a general-purpose agent with the sceptic brief.
- `jflow-followup`: the light review is replaced by the delta review (roles from `jplan delta`, two fix rounds, then `done`). `jflow-review`: records `done review=full` when clean. Both prompts carry the hostile-input line.
- Cards: SKILL.md, implement, review, followup and pr say every change goes through the implementer, verify and `jplan delta` before a push, including a repo added mid-task.

## Left to the builder

Exact output format of `jplan delta`, test layout.
