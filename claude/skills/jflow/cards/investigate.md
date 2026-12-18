# Track: investigate

For a question, a security concern or an improvement idea. No code changes.

1. **Scope.** Into `task.md`: the question, what is in and out, what a useful answer looks like. Four more lines: what a senior person in this field would look at that the question does not ask; the rawest material to start from (logs, rows, source, the ledger's own records), not a summary of it; the method and tool; what, other than this session and the human, would show the answer is right. Unclear scope: one round of questions with recommended answers.
2. **Evidence.** Read-only agents gather facts (code, history, telemetry, tickets), each into `notes/<topic>.md` with sources and the `Coverage:` line. Logs are read as the **Logs** paragraph of `cards/plan.md` says: login check first, stop and ask on failure. Hold at least three competing explanations until the evidence rules all but one out. Verify a decisive fact with a second method. The agent that checks a conclusion gets the raw sources and the question, not the draft answer.
3. **Findings.** `findings.md`: answer first, then findings with evidence, then what is unknown.
4. **Options.** `plan.md`: options with effort, risk and a recommendation, spread over the layers where the problem can be attacked (configuration and infrastructure, code, architecture, process, doing nothing); three sizes of one idea are one option. At least one the asker did not name, and the one a person will ask next. Per option, the share of the measured problem it can remove at best, from `findings.md`. Estimates marked as estimates.
5. **Gate.** Present findings and options; write the cost line of Improve to `learnings.md`; stop until the human chooses.
6. **Tickets.** For chosen items `tickets/<n>-<slug>.md`: title, context, what to do, done criteria, links; 1 to 3 minutes to read, standing alone. After approval create them in the profile's Jira project (`jira.host` / `jira.keyPrefix`, never the legacy one) and `jplan set <key> tickets=...`.
7. **Close.** `jplan set <key> status=done`. A ticket the human wants done now becomes a new implement task.
