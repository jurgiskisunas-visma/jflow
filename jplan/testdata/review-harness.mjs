// Runs the jflow-review Workflow script against stub agents keyed by label: node review-harness.mjs <script>
import { readFileSync } from 'node:fs'
import { isDeepStrictEqual } from 'node:util'

const source = readFileSync(process.argv[2], 'utf8').replace(/^export const meta/m, 'const meta')
const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor
const script = new AsyncFunction('args', 'agent', 'parallel', 'phase', 'log', 'workflow', source)

const CHANGED = ['src/a.go']
const ROLES = {
  code: { role: 'code', agent: 'code-review', report: 'r/code.md' },
  lean: { role: 'lean', agent: 'ponytail:ponytail-review', report: 'r/lean.md' },
  lens: { role: 'lens', agent: 'j-peer-review lens', report: 'r/lens.md' },
}
const finding = (summary, severity = 'must') => ({ file: 'src/a.go', line: 3, summary, failure: 'input x gives y', severity })
const tier = extra => ({
  tier: 'standard', effort: 'high', head: 'aaa1111', base: 'origin/main', changedFiles: CHANGED,
  roles: [ROLES.code, ROLES.lens], consumers: '2 names, 0 with consumers in 3 repos; wrote c.md', ...extra,
})
const reviews = (rounds, roles = ['code', 'lens']) => Object.fromEntries(
  rounds.flatMap(n => roles.map(r => [`${r} r${n}`, { filesRead: CHANGED, findings: [] }])))
const coord = (...kept) => ({ kept, dismissed: [] })
const fix = (head, notFixed = []) => ({ verifyResult: 'pass', head, notFixed })

async function run(given) {
  const answers = { 'mark reviewed': { output: 'ok' }, ...given }
  const calls = []
  const events = []
  const agent = async (prompt, opts) => {
    calls.push({ label: opts.label, prompt })
    events.push(`start ${opts.label}`)
    const answer = answers[opts.label]
    const value = typeof answer === 'function' ? await answer() : answer
    events.push(`end ${opts.label}`)
    return value
  }
  const parallel = thunks => Promise.all(thunks.map(f => f().catch(() => null)))
  const result = await script({ key: 'p/a', taskDir: 'T', worktree: 'W' }, agent, parallel, () => {}, () => {}, async () => null)
  const prompt = label => (calls.find(c => c.label === label) || { prompt: '' }).prompt
  return { result, events, prompt, called: label => calls.some(c => c.label === label) }
}

const A = finding('A: total not reset')
const B = finding('B: name could be clearer', 'should')
const later = () => new Promise(resolve => setTimeout(resolve, 20))

const scenarios = {
  'clean in round 1': async () => {
    const { result, prompt, called } = await run({ 'jplan tier': tier(), ...reviews([1]), 'coordinate r1': coord() })
    return result.result === 'clean' && result.rounds === 1 && isDeepStrictEqual(result.nonBlocking, []) && called('mark reviewed')
      && result.consumers === tier().consumers && prompt('coordinate r1').includes('consumers.md')
  },
  'a fix round that changes nothing stops': async () => {
    const { result, called } = await run({
      'jplan tier': tier(), ...reviews([1, 2]), 'coordinate r1': coord(A), 'fix r1': fix('aaa1111abc', ['A: not reproducible']),
    })
    return result.stop === true && result.result === 'fix round changed nothing'
      && isDeepStrictEqual(result.notFixed, ['A: not reproducible']) && !called('code r2')
  },
  'a fix that returns no commit sha fails, it is not a stall': async () => {
    const results = []
    for (const head of ['', 'HEAD']) {
      results.push((await run({ 'jplan tier': tier(), ...reviews([1, 2]), 'coordinate r1': coord(A), 'fix r1': fix(head) })).result)
    }
    return results.every(r => r.stop === true && r.error === 'fix returned no commit sha')
  },
  'round 2 with only should findings is clean and lists them as not blocking': async () => {
    const { result, prompt, called } = await run({
      'jplan tier': tier(), ...reviews([1, 2]), 'coordinate r1': coord(A), 'fix r1': fix('bbb2222'), 'coordinate r2': coord(B),
    })
    return result.result === 'clean' && result.rounds === 2 && isDeepStrictEqual(result.nonBlocking, [B])
      && !called('fix r2') && prompt('coordinate r2').includes('Not blocking (round 2)')
  },
  'a finding that returns after its fix reaches the fix prompt': async () => {
    const { result, prompt } = await run({
      'jplan tier': tier(), ...reviews([1, 2, 3]),
      'coordinate r1': coord(A), 'fix r1': fix('bbb2222', ['C: out of scope']),
      'coordinate r2': coord({ ...A, returned: true }), 'fix r2': fix('ccc3333'), 'coordinate r3': coord(),
    })
    const coordinator = prompt('coordinate r2')
    return result.result === 'clean' && result.rounds === 3 && !prompt('coordinate r1').includes('returned: true')
      && coordinator.includes(A.summary) && coordinator.includes('returned: true') && coordinator.includes('C: out of scope')
      && prompt('fix r2').includes('did not hold') && !prompt('fix r1').includes('did not hold')
  },
  'a finding the implementer declined is not sent as fixed earlier': async () => {
    const D = finding('D: export renamed')
    const { prompt } = await run({
      'jplan tier': tier(), ...reviews([1, 2]), 'coordinate r1': coord(A, D), 'fix r1': fix('bbb2222', [`${D.summary}: out of scope`]), 'coordinate r2': coord(),
    })
    const sent = prompt('coordinate r2').split('Sent to fixing in earlier rounds:\n')[1]?.split('\n')[0] || ''
    return sent.includes(A.summary) && !sent.includes(D.summary)
  },
  'a clean or three-round outcome keeps what the implementer did not fix': async () => {
    const declined = ['A: out of scope']
    const clean = await run({ 'jplan tier': tier(), ...reviews([1, 2]), 'coordinate r1': coord(A), 'fix r1': fix('bbb2222', declined), 'coordinate r2': coord() })
    const capped = await run({
      'jplan tier': tier(), ...reviews([1, 2, 3]), 'coordinate r1': coord(A), 'fix r1': fix('bbb2222'),
      'coordinate r2': coord(A), 'fix r2': fix('ccc3333', declined), 'coordinate r3': coord(A),
    })
    return clean.result.result === 'clean' && isDeepStrictEqual(clean.result.notFixed, declined)
      && capped.result.stop === true && isDeepStrictEqual(capped.result.notFixed, declined)
  },
  'a round without findings but with a rejected reviewer is not clean': async () => {
    const { result } = await run({
      'jplan tier': tier(), 'code r1': { filesRead: CHANGED, findings: [] }, 'lens r1': { filesRead: ['other.go'], findings: [] }, 'coordinate r1': coord(),
    })
    return result.result !== 'clean' && result.stop === true && isDeepStrictEqual(result.missing, ['lens'])
  },
  'a round with no usable report stops': async () => {
    const { result, called } = await run({ 'jplan tier': tier(), 'code r1': { filesRead: ['other.go'], findings: [] }, 'coordinate r1': coord() })
    return result.error === 'no usable review report' && result.stop === true && !called('coordinate r1')
  },
  'at full tier or effort max code starts after the other reviewers return': async () => {
    const slow = { filesRead: CHANGED, findings: [] }
    const codeLast = async extra => {
      const { result, events } = await run({
        'jplan tier': tier({ roles: [ROLES.code, ROLES.lean, ROLES.lens], ...extra }),
        'code r1': slow, 'lean r1': () => later().then(() => slow), 'lens r1': () => later().then(() => slow), 'coordinate r1': coord(),
      })
      const start = events.indexOf('start code r1')
      return result.result === 'clean' && start > events.indexOf('end lean r1') && start > events.indexOf('end lens r1')
    }
    return await codeLast({ effort: 'max' }) && await codeLast({ tier: 'full', effort: 'high' }) && !await codeLast({ tier: 'standard', effort: 'high' })
  },
  'the coordinator checks consumers.md whenever jplan consumers printed a line': async () => {
    const { prompt } = await run({ 'jplan tier': tier({ consumers: 'Widget: 3 files; wrote c.md' }), ...reviews([1]), 'coordinate r1': coord() })
    const without = await run({ 'jplan tier': tier({ consumers: undefined }), ...reviews([1]), 'coordinate r1': coord() })
    return prompt('coordinate r1').includes('T/evidence/consumers.md') && prompt('coordinate r1').includes('## Consumers')
      && !without.prompt('coordinate r1').includes('consumers.md')
  },
}

let failed = 0
for (const [name, check] of Object.entries(scenarios)) {
  let ok = false
  try {
    ok = await check()
  } catch (e) {
    console.log(`${name}: threw ${e.stack}`)
  }
  console.log(`${ok ? 'pass' : 'FAIL'}: ${name}`)
  if (!ok) failed++
}
process.exit(failed ? 1 : 0)
