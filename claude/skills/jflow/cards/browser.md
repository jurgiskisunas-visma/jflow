# Stage: browser

Decide from the diff whether a browser can exercise the change; the answer and its reason are line 1 of `evidence/browser-<sha>.md`.

- **testable**: the change can be seen or triggered from a page (template, component, style, route, an endpoint a page calls, data a page shows, a flag that switches any of these). The test starts now, without asking.
- **not testable**: clicking would not exercise it (dependency bump, CI or build change, background job with no page, refactor with no behaviour change). The reason line is the whole file.

When in doubt it is testable. "The unit tests cover it" is not a reason.

**The test.** Take a free slot from the profile's `validationSlots` (`acquire`), `start` it, drive the pages with Playwriter (the slot's `exercise` names the agent or urls). Call `mcp__playwriter__reset` once first; a bridge with more than one extension or no tab: ask the human once with the exact fix. Exercise the new behaviour with the flag on, then the old with it off. Write: commit, what was clicked, expected, seen, console state, screenshot paths. Then `stop` and `release`. A busy slot: try the next before waiting. Stop only the slot you started.

**Scope, a touch wider than the diff:** the changed behaviour always; a subtask's parent flow when siblings interact with it (the parent is the ceiling); a shared element: few uses, test each, many, the two or three that differ most, name the rest; a design link: compare a screenshot side by side (alignment, paddings, separators); per-row state: open two, change one, check the other. Past about 15 minutes of clicking, cut to the most telling paths and write the cut down.

After every action read what the application says: modals, toasts, alert bars at the top, field messages, console errors, failed calls. Snapshot the whole page. An unexpected error message is a finding.

**Discovery log.** `<root>/_profiles/<project>.browser.md`: login, test data, setup failures and fixes, where errors show, unreliable selectors. Read before, add dated lines after.

A failed browser test goes through the fix loop and runs again. A later commit needs a new run, unless the fix is under 10 lines and touches no template, component, endpoint or serialised shape; say so in the file. A testable change whose test could not run is blocked: the PR stays a draft.
