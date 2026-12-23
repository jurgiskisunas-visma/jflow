export const meta = {
  name: 'jflow-review',
  description: 'jflow review loop: tier from jplan, all reviewers at once (code last at full tier or effort max), coordinate, fix, verify, at most three rounds',
  whenToUse: 'The review stage of a jflow implement task. args: {key, taskDir, worktree}',
  phases: [
    { title: 'Tier', detail: 'jplan tier: reviewers, effort, changed files; jplan consumers' },
    { title: 'Review', detail: 'every reviewer of the round at once' },
    { title: 'Coordinate', detail: 'merge, confirm on the lines, keep or dismiss' },
    { title: 'Fix', detail: 'implementer fixes, jplan verify' },
  ],
}

const SKILL_REVIEWERS = new Set(['code-review', 'security-review', 'ponytail:ponytail-review', 'j-peer-review lens', 'sceptic brief'])
const SCEPTIC_BRIEF = 'Review as a sceptic: how does this change fail in production? Hostile or unusual input, races and ordering, partial failure and retries, a dependency that is slow or gone, what an operator sees when it breaks. Report only failures you can show on the lines.'
const HOSTILE_INPUT = 'Every value interpolated into a shell command, SQL, a URL, a regex or a path: try it with an apostrophe, a double quote, a space, &, %, $ and non-ASCII text. A value that breaks the string is a finding.'
const MAX_ROUNDS = 3

const TIER = {
  type: 'object',
  properties: {
    tier: { type: 'string' },
    effort: { type: 'string' },
    head: { type: 'string' },
    base: { type: 'string' },
    changedFiles: { type: 'array', items: { type: 'string' } },
    roles: {
      type: 'array',
      items: {
        type: 'object',
        properties: { role: { type: 'string' }, agent: { type: 'string' }, report: { type: 'string' } },
        required: ['role', 'agent', 'report'],
      },
    },
    consumers: { type: 'string', description: 'the last line jplan consumers printed, or its refusal' },
    error: { type: 'string' },
  },
  required: ['tier', 'roles', 'changedFiles', 'head'],
}

const FINDING = {
  type: 'object',
  properties: {
    file: { type: 'string' },
    line: { type: 'integer' },
    summary: { type: 'string' },
    failure: { type: 'string', description: 'the concrete input or situation and the wrong result it leads to' },
    severity: { type: 'string', enum: ['must', 'should'] },
  },
  required: ['file', 'summary', 'failure', 'severity'],
}

const REPORT = {
  type: 'object',
  properties: {
    filesRead: { type: 'array', items: { type: 'string' }, description: 'changed files you opened and read, repo-relative' },
    findings: { type: 'array', items: FINDING },
  },
  required: ['filesRead', 'findings'],
}

const COORD = {
  type: 'object',
  properties: {
    kept: {
      type: 'array',
      items: { ...FINDING, properties: { ...FINDING.properties, returned: { type: 'boolean', description: 'repeats a finding fixed in an earlier round' } } },
    },
    dismissed: {
      type: 'array',
      items: { type: 'object', properties: { summary: { type: 'string' }, reason: { type: 'string' } }, required: ['summary', 'reason'] },
    },
  },
  required: ['kept', 'dismissed'],
}

const FIXED = {
  type: 'object',
  properties: {
    verifyResult: { type: 'string', enum: ['pass', 'fail'] },
    head: { type: 'string' },
    notFixed: { type: 'array', items: { type: 'string' } },
    note: { type: 'string' },
  },
  required: ['verifyResult', 'head'],
}

const { key, taskDir, worktree } = args || {}
if (!key || !taskDir || !worktree) {
  return { error: 'args must be {key, taskDir, worktree}' }
}

phase('Tier')
const tier = await agent(
  `Run \`jplan tier ${key}\` (if jplan is not on PATH: $HOME/.claude/bin/jplan, jplan.exe on Windows) and report what it printed: the tier, the /code-review effort, and each role=agent -> report path line. Also run, in ${worktree}, \`git rev-parse --short=7 HEAD\` for head, the merge base with origin's default branch for base, and \`git diff --name-only <base>...HEAD\` for changedFiles. If jplan refused or failed, put its message in error and return empty roles. Then run \`jplan consumers ${key}\` and put the last line it printed in consumers; if it refused or failed, put its message in consumers, not in error.`,
  { label: 'jplan tier', model: 'haiku', effort: 'low', schema: TIER },
)
if (!tier || tier.error || !tier.roles.length) {
  return { error: (tier && tier.error) || 'jplan tier gave no reviewers', stop: true, nonBlocking: [], consumers: tier && tier.consumers }
}
log(`tier ${tier.tier}, effort ${tier.effort}, ${tier.roles.length} reviewers, ${tier.changedFiles.length} changed files`)

const reviewerPrompt = (r, round, scope, dismissed) => {
  const how = SKILL_REVIEWERS.has(r.agent)
    ? r.agent === 'sceptic brief'
      ? SCEPTIC_BRIEF
      : r.agent === 'j-peer-review lens'
      ? 'Review with the lens of the j-peer-review skill: read its lens.md next to its SKILL.md and apply it.'
      : r.agent === 'code-review'
        ? `Invoke the code-review skill at effort ${tier.effort} on this branch, without --comment and without --fix.`
        : r.agent === 'ponytail:ponytail-review'
          ? 'Invoke the ponytail:ponytail-review skill on this branch. If it is not installed, review the diff for code that should not exist: dead code or options nobody asked for, a helper the repo already has (name its path), a standard-library or platform feature that does it, an abstraction with one implementation, near-copies that must change together.'
          : `Invoke the ${r.agent} skill on this branch.`
    : 'Review as your role defines.'
  return [
    `Review role: ${r.role}. Task ${key}, worktree ${worktree}, task folder ${taskDir}.`,
    how,
    `Scope: ${scope}. Open and read every changed file in your scope before judging; list them in filesRead.`,
    `Read ${taskDir}/plan.md acceptance criteria. Read the plan's claims last: they are claims to test, not facts.`,
    `A finding needs a concrete failing case: this input or situation leads to this wrong result. No case, no finding. A \`shortcut:\` comment that names its limit is a decision, not a finding.`,
    HOSTILE_INPUT,
    dismissed.length ? `Already dismissed in earlier rounds, do not raise again:\n${dismissed.map(d => `- ${d.summary} (${d.reason})`).join('\n')}` : '',
    `First write your report to ${taskDir}/${r.report}; its line 1 is \`Coverage: complete|partial|unknown; read <what>; not read <what>\`. Then return the findings.`,
  ].filter(Boolean).join('\n\n')
}

const dismissed = []
const nonBlocking = []
const fixedEarlier = []
let notFixed = []
let open = []
let head = tier.head
let scope = `the whole branch, ${tier.base}...HEAD (${tier.changedFiles.length} files)`
let rounds = 0
const outcome = extra => ({ tier: tier.tier, effort: tier.effort, rounds, open, dismissed, nonBlocking, notFixed, consumers: tier.consumers, head, ...extra })
const SHA = /^[0-9a-f]{7,40}$/i
const sameCommit = (a, b) => Boolean(a && b) && (a.startsWith(b) || b.startsWith(a))

for (let round = 1; round <= MAX_ROUNDS; round++) {
  rounds = round
  phase('Review')
  const review = roles => parallel(roles.map(r => () =>
    agent(reviewerPrompt(r, round, scope, dismissed), {
      label: `${r.role} r${round}`,
      phase: 'Review',
      schema: REPORT,
      ...(SKILL_REVIEWERS.has(r.agent) ? {} : { agentType: r.agent }),
    }).then(rep => ({ r, rep }))))
  // /code-review spawns its own agents; beside a full or max round they could pass the harness cap of 20.
  const reports = tier.tier === 'full' || tier.effort === 'max'
    ? [...await review(tier.roles.filter(r => r.role !== 'code')), ...await review(tier.roles.filter(r => r.role === 'code'))]
    : await review(tier.roles)

  const usable = []
  for (const x of reports.filter(Boolean)) {
    if (!x.rep) { log(`${x.r.role}: no report (agent failed or skipped)`); continue }
    const read = x.rep.filesRead.filter(f => tier.changedFiles.some(c => c.endsWith(f) || f.endsWith(c)))
    if (!read.length) { log(`${x.r.role}: rejected, opened none of the changed files`); continue }
    usable.push(x)
  }
  const missing = tier.roles.filter(r => !usable.some(u => u.r.role === r.role)).map(r => r.role)
  if (missing.length) log(`round ${round}: no usable report from ${missing.join(', ')}`)
  if (!usable.length) return outcome({ error: 'no usable review report', stop: true, missing })

  phase('Coordinate')
  const coord = await agent(
    [
      `You coordinate review round ${round} of task ${key} (worktree ${worktree}). Findings by reviewer:`,
      JSON.stringify(usable.map(u => ({ role: u.r.role, findings: u.rep.findings })), null, 1),
      `Merge duplicates. Confirm each finding on the actual lines. Keep only behaviour, correctness, security, real test gaps and rollout; dismiss code preference, findings without a concrete failing case, and anything already dismissed:`,
      JSON.stringify(dismissed),
      fixedEarlier.length ? `Sent to fixing in earlier rounds:\n${JSON.stringify(fixedEarlier.map(f => ({ file: f.file, summary: f.summary })))}\nA kept finding that repeats one of these gets returned: true. Judge by meaning, not by line: lines move.` : '',
      notFixed.length ? `The implementer did not fix these last round, with its reasons; dismiss an item whose reason holds and keep the rest:\n${notFixed.map(n => `- ${n}`).join('\n')}` : '',
      tier.consumers ? `jplan consumers said: "${tier.consumers}". If ${taskDir}/evidence/consumers.md lists files that use names this branch changed or removed, compare it with the plan's \`## Consumers\` section: keep a finding for a name with hits that section does not cover, but only when the hit breaks on its lines.` : '',
      `Also judge the approach against ${taskDir}/plan.md and ${taskDir}/decisions.md: what was built is judged, not only whether it matches the plan.`,
      `Append this round to ${taskDir}/evidence/review-findings.md (kept with file:line and failing case, dismissed with reason).`,
      round > 1 ? `From this round on only must findings block: in review-findings.md, write the kept should findings under "Not blocking (round ${round})".` : '',
      `A dismissal that a PR reviewer could raise again (a trade-off, not a false alarm) also goes to ${taskDir}/decisions.md as "## D<n> <title>" with Decision, Why, Rejected, By: review, Date, so a later PR reply can cite it.`,
    ].filter(Boolean).join('\n\n'),
    { label: `coordinate r${round}`, phase: 'Coordinate', schema: COORD },
  )
  if (!coord) return outcome({ error: 'coordinator failed', missing })
  dismissed.push(...coord.dismissed)
  open = round === 1 ? coord.kept : coord.kept.filter(f => f.severity === 'must')
  if (round > 1) nonBlocking.push(...coord.kept.filter(f => f.severity === 'should'))
  log(`round ${round}: ${open.length} blocking, ${coord.kept.length - open.length} not blocking, ${coord.dismissed.length} dismissed`)
  if (!open.length && missing.length) return outcome({ error: `round ${round} is clean only because ${missing.join(', ')} gave no usable report`, stop: true, missing })
  if (!open.length) {
    // The push gate only lets a reviewed HEAD leave the machine.
    const marked = await agent(
      `In ${worktree}: run \`jplan delta ${key} done review=full head=${head}\` (if jplan is not on PATH: $HOME/.claude/bin/jplan, jplan.exe on Windows) and report its output. If it refused, put its message in error.`,
      { label: 'mark reviewed', model: 'haiku', effort: 'low', schema: { type: 'object', properties: { output: { type: 'string' }, error: { type: 'string' } }, required: ['output'] } },
    )
    if (!marked || marked.error) return outcome({ error: `clean, but jplan delta done review=full refused: ${(marked && marked.error) || 'no answer'}`, open: [], missing, stop: true })
    return outcome({ open: [], missing, result: 'clean' })
  }
  if (round === MAX_ROUNDS) break

  phase('Fix')
  const returned = open.filter(f => f.returned)
  const fixed = await agent(
    [
      `Fix these review findings in worktree ${worktree} for task ${key}; plan ${taskDir}/plan.md. Treat each as a defect report: reproduce, fix, commit after each.`,
      JSON.stringify(open, null, 1),
      returned.length ? `These came back after an earlier fix: that fix did not hold, so find out why before fixing again: ${returned.map(f => f.summary).join('; ')}` : '',
      `Then run \`jplan verify ${key}\` and report its result line and the new short HEAD. Findings you could not fix go in notFixed, each entry starting with the finding's summary, then why.`,
    ].filter(Boolean).join('\n\n'),
    { label: `fix r${round}`, phase: 'Fix', agentType: 'j-the-implementer', schema: FIXED },
  )
  if (!fixed || fixed.verifyResult !== 'pass') {
    return outcome({ error: 'fix or verify failed', missing, fix: fixed, stop: true })
  }
  if (!SHA.test(fixed.head)) return outcome({ error: 'fix returned no commit sha', missing, fix: fixed, stop: true })
  notFixed = fixed.notFixed || []
  fixedEarlier.push(...open.filter(f => !notFixed.some(n => n.startsWith(f.summary))))
  if (sameCommit(fixed.head, head)) return outcome({ stop: true, result: 'fix round changed nothing' })
  scope = `only what changed in ${head}..${fixed.head}, and whether it fixed: ${open.map(f => f.summary).join('; ')}`
  head = fixed.head
}

return outcome({ result: 'open findings after three rounds: hand to the human', stop: true })
