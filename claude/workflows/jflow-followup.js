export const meta = {
  name: 'jflow-followup',
  description: 'jflow follow-up on an open PR: collect feedback, triage against code and decisions, fix, delta review, push, draft one reply per item',
  whenToUse: 'The followup stage of a jflow task: a PR event woke the session, or the owner added input while the PR is open. args: {key, taskDir, worktree, input?}',
  phases: [
    { title: 'Collect', detail: 'jplan feedback json, jplan tier' },
    { title: 'Triage', detail: 'each item judged against the code and decisions.md' },
    { title: 'Fix', detail: 'implementer fixes, jplan verify' },
    { title: 'Review', detail: 'delta review: sceptic and code on every fix range, more reviewers when jplan delta says so' },
    { title: 'Reply', detail: 'push, then one reply draft per item' },
  ],
}

const DELTA_ROUNDS = 2
const SKILL_REVIEWERS = new Set(['code-review', 'security-review', 'ponytail:ponytail-review', 'j-peer-review lens', 'sceptic brief'])
const SCEPTIC_BRIEF = 'Review as a sceptic: how does this change fail in production? Hostile or unusual input, races and ordering, partial failure and retries, a dependency that is slow or gone, what an operator sees when it breaks. Report only failures you can show on the lines.'
const HOSTILE_INPUT = 'Every value interpolated into a shell command, SQL, a URL, a regex or a path: try it with an apostrophe, a double quote, a space, &, %, $ and non-ASCII text. A value that breaks the string is a finding.'

const DELTA = {
  type: 'object',
  properties: {
    range: { type: 'string' },
    files: { type: 'array', items: { type: 'string' } },
    tier: { type: 'string' },
    effort: { type: 'string' },
    roles: {
      type: 'array',
      items: { type: 'object', properties: { role: { type: 'string' }, agent: { type: 'string' }, report: { type: 'string' } }, required: ['role', 'agent', 'report'] },
    },
    error: { type: 'string' },
  },
  required: ['range', 'files', 'roles'],
}

const deltaReviewerPrompt = (r, d, context) => {
  const how = r.agent === 'sceptic brief'
    ? SCEPTIC_BRIEF
    : r.agent === 'j-peer-review lens'
      ? 'Review with the lens of the j-peer-review skill: read its lens.md next to its SKILL.md and apply it.'
      : r.agent === 'code-review'
        ? `Invoke the code-review skill at effort ${d.effort || 'high'} on the range ${d.range}, without --comment and without --fix.`
        : SKILL_REVIEWERS.has(r.agent) ? `Invoke the ${r.agent} skill on the range ${d.range}.` : 'Review as your role defines.'
  return [
    `Delta review, role ${r.role}, of task ${key} in ${worktree}: only the range ${d.range} (files: ${d.files.join(', ')}), and what those lines touch.`,
    how,
    context,
    HOSTILE_INPUT,
    `A finding needs a concrete failing case: this input leads to this wrong result. No preference findings. Read ${taskDir}/decisions.md: a recorded decision is not a finding.`,
    `First write ${taskDir}/${r.report}; its line 1 is \`Coverage: complete|partial|unknown; read <what>; not read <what>\`. Then return the findings.`,
  ].join('\n\n')
}

const COLLECT = {
  type: 'object',
  properties: {
    head: { type: 'string' },
    effort: { type: 'string' },
    items: {
      type: 'array',
      items: {
        type: 'object',
        properties: {
          id: { type: 'string' }, kind: { type: 'string' }, author: { type: 'string' }, url: { type: 'string' },
          path: { type: 'string' }, line: { type: 'integer' }, excerpt: { type: 'string' }, prUrl: { type: 'string' },
        },
        required: ['id', 'kind', 'author', 'excerpt'],
      },
    },
    error: { type: 'string' },
  },
  required: ['head', 'items'],
}

const TRIAGE = {
  type: 'object',
  properties: {
    items: {
      type: 'array',
      items: {
        type: 'object',
        properties: {
          id: { type: 'string' },
          class: { type: 'string', enum: ['fix', 'answer', 'decline', 'defer', 'noise', 'ask'] },
          reason: { type: 'string', description: 'what you checked in the code and why this class' },
          decision: { type: 'string', description: 'D<n> from decisions.md this rests on or adds, if any' },
          fix: { type: 'string', description: 'for fix: the defect and the change wanted, as a defect report' },
          question: { type: 'string', description: 'for ask: the question for the owner, with your recommended answer' },
        },
        required: ['id', 'class', 'reason'],
      },
    },
  },
  required: ['items'],
}

const FIXED = {
  type: 'object',
  properties: {
    verifyResult: { type: 'string', enum: ['pass', 'fail'] },
    head: { type: 'string' },
    commits: { type: 'array', items: { type: 'object', properties: { id: { type: 'string' }, sha: { type: 'string' }, what: { type: 'string' } }, required: ['id', 'sha', 'what'] } },
    notFixed: { type: 'array', items: { type: 'string' } },
  },
  required: ['verifyResult', 'head', 'commits'],
}

const REVIEW = {
  type: 'object',
  properties: {
    filesRead: { type: 'array', items: { type: 'string' } },
    findings: {
      type: 'array',
      items: {
        type: 'object',
        properties: { file: { type: 'string' }, line: { type: 'integer' }, summary: { type: 'string' }, failure: { type: 'string' } },
        required: ['file', 'summary', 'failure'],
      },
    },
  },
  required: ['filesRead', 'findings'],
}

const REPLIES = {
  type: 'object',
  properties: {
    pushed: { type: 'boolean' },
    head: { type: 'string' },
    repliesFile: { type: 'string' },
    replies: {
      type: 'array',
      items: {
        type: 'object',
        properties: {
          id: { type: 'string' }, url: { type: 'string' }, kind: { type: 'string' }, body: { type: 'string' },
          disposition: { type: 'string', enum: ['fixed', 'answered', 'declined', 'deferred', 'noise'] },
          evidence: { type: 'string' }, resolve: { type: 'boolean' },
        },
        required: ['id', 'kind', 'body', 'disposition', 'resolve'],
      },
    },
    error: { type: 'string' },
  },
  required: ['pushed', 'head', 'replies'],
}

const { key, taskDir, worktree, input } = args || {}
if (!key || !taskDir || !worktree) {
  return { error: 'args must be {key, taskDir, worktree, input?}' }
}

phase('Collect')
const got = await agent(
  [
    `In ${worktree}: run \`jplan feedback ${key} json=1\` (if jplan is not on PATH: $HOME/.claude/bin/jplan, jplan.exe on Windows). It exits 1 when items are open; that is not an error.`,
    `Return every item whose status is "open", with prUrl set to its PR's url. Put the first PR's head in head (short, 7 chars).`,
    `Then run \`jplan tier ${key}\` and put the /code-review effort it prints in effort.`,
    `If either command failed for another reason, put its message in error.`,
  ].join('\n'),
  { label: 'collect', model: 'haiku', effort: 'low', schema: COLLECT },
)
if (!got || got.error) return { error: (got && got.error) || 'collect failed', stop: true }
const items = got.items.slice()
if (input) items.push({ id: 'owner-input', kind: 'input', author: 'owner', excerpt: input })
if (!items.length) return { result: 'nothing open', head: got.head }
log(`${items.length} open item(s), tier effort ${got.effort || 'unknown'}`)

phase('Triage')
const triage = await agent(
  [
    `Triage the open follow-up items of task ${key}. Worktree ${worktree}, task folder ${taskDir}.`,
    JSON.stringify(items, null, 1),
    `Read ${taskDir}/decisions.md and ${taskDir}/plan.md first, then for each item read the code it is about before you judge it. Classes:`,
    `- fix: the item names a real defect or a change the owner asked for, and it fits the task's scope.`,
    `- answer: a question or a misreading; the code is right and a reply explains it. If the code confused the reviewer, prefer fix (make it clearer).`,
    `- decline: a recorded decision (D<n>) already settles it and the item brings no new fact. Cite the decision. A decline with no recorded decision adds one.`,
    `- defer: valid but out of this task's scope; write a ticket draft to ${taskDir}/notes/followup-<id>.md.`,
    `- noise: a bot status or summary with no request in it.`,
    `- ask: design-level, a scope change, a new fact against a recorded decision, or anything you cannot verify. The owner decides; give your recommended answer.`,
    `The owner's own input (kind input) is a fix or an ask, never declined.`,
    `Verify, do not agree by default: a comment is judged on the code, not on who wrote it.`,
    `First write ${taskDir}/notes/feedback-triage.md (one line per item: id, class, reason). Then append to ${taskDir}/decisions.md one entry per new decision: "## D<n> <title>" with Decision, Why, Rejected, By: triage, Date. Then return the classes.`,
  ].join('\n\n'),
  { label: 'triage', phase: 'Triage', schema: TRIAGE },
)
if (!triage) return { error: 'triage failed', stop: true }
const asks = triage.items.filter(t => t.class === 'ask')
if (asks.length) {
  return { stop: true, ask: asks.map(a => ({ id: a.id, question: a.question || a.reason })), triage: triage.items }
}

let head = got.head
const fixes = triage.items.filter(t => t.class === 'fix')
let commits = []
if (fixes.length) {
  phase('Fix')
  const fixPrompt = list => [
    `Fix these follow-up items in worktree ${worktree} for task ${key}; plan ${taskDir}/plan.md, decisions ${taskDir}/decisions.md. Treat each as a defect report: reproduce, fix, add or adjust a test, one commit per item.`,
    JSON.stringify(list, null, 1),
    `Then run \`jplan verify ${key}\` and report its result line, the new short HEAD and, per item, its commit sha.`,
  ].join('\n\n')
  let fixed = await agent(fixPrompt(fixes.map(f => ({ id: f.id, fix: f.fix || f.reason }))), { label: 'fix', phase: 'Fix', agentType: 'j-the-implementer', schema: FIXED })
  if (!fixed || fixed.verifyResult !== 'pass') return { error: 'fix or verify failed', stop: true, fix: fixed, triage: triage.items }
  commits = fixed.commits
  head = fixed.head

  phase('Review')
  // Every delta: sceptic and code at least; jplan delta adds reviewers for a bigger or riskier delta.
  for (let round = 1; round <= DELTA_ROUNDS; round++) {
    const d = await agent(
      `In ${worktree}: run \`jplan delta ${key} "${worktree}"\` with the folder quoted exactly so (if jplan is not on PATH: $HOME/.claude/bin/jplan, jplan.exe on Windows) and report what it printed: range, files (empty when it says nothing to review), tier, effort, and each role=agent -> report line. If it failed, put its message in error.`,
      { label: `delta r${round}`, phase: 'Review', model: 'haiku', effort: 'low', schema: DELTA },
    )
    if (!d || d.error) return { error: (d && d.error) || 'jplan delta failed', stop: true, triage: triage.items }
    if (!d.files.length) break
    const context = round === 1
      ? `These commits answer these PR items; check each one actually fixes its item:\n${JSON.stringify(fixes.map(f => ({ id: f.id, item: items.find(i => i.id === f.id), fix: f.fix })), null, 1)}`
      : 'These commits fix the findings of the previous delta round; check each fix and what it touches.'
    const reports = await parallel(d.roles.map(r => () =>
      agent(deltaReviewerPrompt(r, d, context), {
        label: `${r.role} r${round}`, phase: 'Review', schema: REVIEW,
        ...(SKILL_REVIEWERS.has(r.agent) ? {} : { agentType: r.agent }),
      }).then(rep => ({ r, rep }))))
    const missing = d.roles.filter(r => !reports.some(x => x && x.r.role === r.role && x.rep && x.rep.filesRead.length)).map(r => r.role)
    if (missing.length) return { error: `delta review: no usable report from ${missing.join(', ')}`, stop: true, triage: triage.items }
    const findings = reports.flatMap(x => x.rep.findings.map(f => ({ ...f, role: x.r.role })))
    if (!findings.length) break
    if (round === DELTA_ROUNDS) return { error: 'delta review findings still open after the last round', stop: true, open: findings, triage: triage.items }
    fixed = await agent(fixPrompt(findings), { label: `fix r${round}`, phase: 'Review', agentType: 'j-the-implementer', schema: FIXED })
    if (!fixed || fixed.verifyResult !== 'pass') return { error: 'review fix or verify failed', stop: true, fix: fixed, triage: triage.items }
    head = fixed.head
  }
  const marked = await agent(
    `In ${worktree}: run \`jplan delta ${key} "${worktree}" done\` with the folder quoted exactly so, and report its output. If it refused, put its message in error.`,
    { label: 'delta done', phase: 'Review', model: 'haiku', effort: 'low', schema: { type: 'object', properties: { output: { type: 'string' }, error: { type: 'string' } }, required: ['output'] } },
  )
  if (!marked || marked.error) return { error: (marked && marked.error) || 'jplan delta done failed', stop: true, triage: triage.items }
}

phase('Reply')
const replies = await agent(
  [
    `Task ${key}, worktree ${worktree}, task folder ${taskDir}.`,
    fixes.length
      ? `First push: \`git push\` from ${worktree} (no force, no rebase). Then confirm \`git rev-parse --short=7 HEAD\` equals the remote branch head; if not, stop and put the reason in error with pushed false.`
      : `No fixes this round: do not push; set pushed true and head to the current short HEAD.`,
    `Then draft one reply per item. Items, triage and fix commits:`,
    JSON.stringify({ items, triage: triage.items, commits }, null, 1),
    `Reply rules: at most 4 lines; no thanks, no "you're right", no apology.`,
    `- fix: "Fixed in <sha>: <what changed>." disposition fixed, evidence the sha, resolve true for a thread.`,
    `- answer: the explanation with a file:line. disposition answered, resolve false.`,
    `- decline: the reason and "(decision D<n>)". disposition declined, evidence D<n>, resolve false.`,
    `- defer: what is deferred and the ticket draft path. disposition deferred, resolve false.`,
    `- noise: no reply body needed (empty string), disposition noise, evidence the reason, resolve true for a thread.`,
    `- owner-input: a short summary line for the owner, not a PR reply.`,
    `Write all drafts to ${taskDir}/notes/replies-<head>.md (one section per item with its url) and return them with repliesFile set. Do not post anything.`,
  ].join('\n\n'),
  { label: 'reply drafts', phase: 'Reply', schema: REPLIES },
)
if (!replies || !replies.pushed) return { error: (replies && replies.error) || 'push or drafting failed', stop: true, triage: triage.items }
return { result: 'replies drafted', head: replies.head, pushed: true, replies: replies.replies, repliesFile: replies.repliesFile, triage: triage.items }
