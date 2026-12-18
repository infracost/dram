import { expect, test } from 'claude-code/testing'
import type { Engine } from 'claude-code/testing'

import { engine } from './fixtures/engine'
import { HELD, RECS, REPORT, SPEND, usageAt } from './fixtures/report'
import { band, pressInBand, start, submit, summaryPane } from './fixtures/sites'

const recNamed = (id: string) => RECS().items.find(rec => rec.item_id === id)!
/** A match that finds `id` for any prompt mentioning `word`, as the CLI would print it. */
const finds = (word: string, id: string) => (_: readonly string[], stdin: string) => ({ item: stdin.includes(word) ? recNamed(id) : null, by: 'keywords' })

test('a matching prompt shows a hint, and the prompt is not held for it', async ($, on) => {
  let release = () => {}
  const gate = new Promise<void>(resolve => (release = resolve))
  const { clock, stdins } = engine(on, {
    usage: () => usageAt(20000),
    infracost: { report: REPORT, recs: RECS(), match: finds('terraform', 'r-none'), gate: async command => (command === 'recommendations' ? gate : undefined) },
  })
  await submit($, 'run the terraform plan')
  expect(await band($)).not.toContain('Recommendation:')
  release()
  await clock.settle()
  expect(await band($)).toContain('Recommendation:  Name tickets in prompts · related to this prompt')
  expect(stdins).toEqual(['run the terraform plan'])
})

test('a prompt that matches nothing shows nothing', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, recs: RECS(), match: finds('terraform', 'r-none') } })
  await submit($, 'hello')
  await clock.settle()
  expect(await band($)).not.toContain('Recommendation:')
})

/** A slash command as typed: a forked skill raises only this, never prompt.submit. */
const typed = ($: Engine, command: string, args: string, kind = 'composer') =>
  $.command.run({ command, args, origin: { kind } } as never)

test('a slash command matches on its name, with its arguments on stdin, even when its skill forks', async ($, on) => {
  const { clock, runs, stdins } = engine(on, {
    usage: () => usageAt(20000),
    infracost: { report: REPORT, recs: RECS(), match: (argv: readonly string[]) => ({ item: argv.includes('review') ? recNamed('r-pr') : null, by: 'signal' }) },
  })
  await typed($, 'review', 'the diff')
  await clock.settle()
  expect(await band($)).toContain('Write PR descriptions with a skill')
  const match = runs.find(argv => argv[2] === 'match')!
  expect(match).toEqual(expect.arrayContaining(['--skill', 'review', '--cwd', '/work/dram']))
  expect(match.join(' ')).not.toContain('the diff')
  expect(stdins).toEqual(['the diff'])
})

test("the plugin's own command, a built-in command, a plugin's command run, and meta prompts are never matched", async ($, on) => {
  const { clock, runs } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, recs: RECS(), match: finds('', 'r-none') } })
  await typed($, 'dram', '')
  await typed($, 'dram:dram', '')
  await typed($, 'compact', 'keep the terraform notes')
  await typed($, 'review', 'x', 'plugin')
  await submit($, '/review x', { name: 'review', args: 'x' })
  await $.prompt.submit({ text: 'a reminder', wait: false, origin: { kind: 'composer' }, isMeta: true } as never)
  await clock.settle()
  expect(runs.filter(argv => argv[2] === 'match')).toEqual([])
})

test("an older prompt's match that lands after a newer prompt is dropped", async ($, on) => {
  const releases: (() => void)[] = []
  const { clock } = engine(on, {
    usage: () => usageAt(20000),
    infracost: { report: REPORT, recs: RECS(), match: finds('terraform', 'r-none'), gate: async command => (command === 'recommendations' ? new Promise<void>(resolve => releases.push(resolve)) : undefined) },
  })
  await submit($, 'run the terraform plan')
  await submit($, 'something else')
  releases[1]!()
  await clock.settle()
  releases[0]!()
  await clock.settle()
  expect(await band($)).not.toContain('Recommendation:')
})

test('the next prompt clears the hint, and a recommendation hints once a session', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, recs: RECS(), match: finds('terraform', 'r-none') } })
  await submit($, 'run the terraform plan')
  await clock.settle()
  expect(await band($)).toContain('Recommendation:')
  await submit($, 'run the terraform plan again')
  await clock.settle()
  expect(await band($)).not.toContain('Recommendation:')
})

test('a prompt the person did not type, such as a task notification, keeps the hint', async ($, on) => {
  const { clock, runs } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, recs: RECS(), match: finds('terraform', 'r-none') } })
  await submit($, 'run the terraform plan')
  await clock.settle()
  await $.prompt.submit({ text: 'a background task finished', wait: false, origin: { kind: 'task-notification' } })
  await clock.settle()
  expect(await band($)).toContain('Recommendation:')
  expect(runs.filter(argv => argv[2] === 'match')).toHaveLength(1)
})

test('a built-in command such as /clear clears the hint and runs no match', async ($, on) => {
  const { clock, runs } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, recs: RECS(), match: finds('terraform', 'r-none') } })
  await submit($, 'run the terraform plan')
  await clock.settle()
  await typed($, 'compact', 'keep the terraform notes')
  await clock.settle()
  expect(await band($)).not.toContain('Recommendation:')
  expect(runs.filter(argv => argv[2] === 'match')).toHaveLength(1)
})

test('a prompt the budget holds clears the hint', { options: { monthly_budget_usd: 300, budget_level: 'enforce' } }, async ($, on) => {
  let usd = 0
  const { clock } = engine(on, { usage: () => usageAt(20000, usd), infracost: { spend: { ...SPEND, high_usd: '0' }, report: REPORT, recs: RECS(), match: finds('terraform', 'r-none') } })
  await start($, clock)
  await submit($, 'run the terraform plan')
  await clock.settle()
  expect(await band($)).toContain('Recommendation:')
  usd = 400
  expect(await submit($, 'go')).toEqual(HELD)
  await pressInBand($, 'keep')
  await clock.settle()
  expect(await band($)).not.toContain('Recommendation:')
})

test('a budget band beats the hint', async ($, on) => {
  const { clock } = engine(on, {
    usage: () => ({ ...usageAt(20000), rateLimits: [{ kind: 'spend_limit', percentUsed: 83, resetsAt: new Date(2026, 10, 1).toISOString() }] }),
    infracost: { report: REPORT, recs: RECS(), match: finds('terraform', 'r-none') },
  })
  await submit($, 'run the terraform plan')
  await clock.settle()
  expect(await band($)).toContain('Organization spend limit 83% used')
  expect(await band($)).not.toContain('Recommendation:')
  // A hint the budget band hid was never seen, so it shows once that band is dismissed.
  await pressInBand($, 'dismiss')
  await clock.settle()
  expect(await band($)).toContain('Recommendation:')
})

test('hint_level off never runs the match', { options: { hint_level: 'off' } }, async ($, on) => {
  const { clock, runs } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, recs: RECS(), match: finds('terraform', 'r-none') } })
  await submit($, 'run the terraform plan')
  await clock.settle()
  expect(runs.filter(argv => argv[2] === 'match')).toEqual([])
  expect(await band($)).not.toContain('Recommendation:')
})

test("Show opens the Recommendations tab on the hinted item's card", async ($, on) => {
  const { clock, opened } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, recs: RECS(), match: finds('terraform', 'r-pr') } })
  await submit($, 'run the terraform plan')
  await clock.settle()
  await pressInBand($, 'show')
  await clock.settle()
  expect(opened).toContain('summary')
  expect(await summaryPane($)).toContain('Write PR descriptions with a skill problem.')
  expect(await band($)).not.toContain('Recommendation:')
})

test('Snooze snoozes the recommendation and clears the band', async ($, on) => {
  const recs = RECS()
  const { clock, runs } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, recs, match: finds('terraform', 'r-none') } })
  await submit($, 'run the terraform plan')
  await clock.settle()
  await pressInBand($, 'snooze')
  await clock.settle()
  expect(runs).toContainEqual(expect.arrayContaining(['recommendations', 'snooze', 'r-none']))
  expect(recs.items.find(rec => rec.item_id === 'r-none')?.status).toBe('snoozed')
  expect(await band($)).not.toContain('Recommendation:')
})

test('Hide clears the band and changes no status', async ($, on) => {
  const { clock, runs } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, recs: RECS(), match: finds('terraform', 'r-none') } })
  await submit($, 'run the terraform plan')
  await clock.settle()
  await pressInBand($, 'hide')
  await clock.settle()
  expect(await band($)).not.toContain('Recommendation:')
  expect(runs.filter(argv => ['snooze', 'dismiss'].includes(argv[2] ?? ''))).toEqual([])
})

test('a failing match logs its error, never the prompt', async ($, on) => {
  const { clock, logs } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, recs: RECS(), match: 'failing' } })
  await submit($, 'my secret prompt text')
  await clock.settle()
  expect(logs.join('\n')).toContain('could not read the statuses')
  expect(logs.join('\n')).not.toContain('my secret prompt text')
  expect(await band($)).not.toContain('Recommendation:')
})

/** The `recommendations hinted` runs: what became of each hint, as the CLI is told it. */
const hinted = (runs: string[][]) => runs.filter(argv => argv[2] === 'hinted').map(argv => argv.slice(3, -1))

test('a hint drawn again and again is recorded as shown once, with what matched it', async ($, on) => {
  const { clock, runs } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, recs: RECS(), match: finds('terraform', 'r-none') } })
  await submit($, 'run the terraform plan')
  await clock.settle()
  await band($)
  await band($)
  await clock.settle()
  expect(hinted(runs)).toEqual([['r-none', '--outcome=shown', '--by=keywords']])
})

test("Show records the hint opened and counts as the recommendations seen from it, not the report", async ($, on) => {
  const { clock, runs } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, recs: RECS(), match: finds('terraform', 'r-pr') } })
  await submit($, 'run the terraform plan')
  await clock.settle()
  await pressInBand($, 'show')
  await clock.settle()
  expect(hinted(runs)).toEqual([
    ['r-pr', '--outcome=shown', '--by=keywords'],
    ['r-pr', '--outcome=opened', '--by=keywords'],
  ])
  expect(runs).toContainEqual(['dram', 'recommendations', '--all', '--opened=hint', '--json'])
  expect(runs.filter(argv => argv[1] === 'report' && argv.some(arg => arg.startsWith('--opened')))).toEqual([])
})

test('Snooze from the hint tells the snooze so, and records no hint outcome of its own', async ($, on) => {
  const { clock, runs } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, recs: RECS(), match: finds('terraform', 'r-none') } })
  await submit($, 'run the terraform plan')
  await clock.settle()
  await pressInBand($, 'snooze')
  await clock.settle()
  expect(runs.filter(argv => argv[2] === 'snooze')).toEqual([['dram', 'recommendations', 'snooze', 'r-none', '--via=hint', '--json']])
  expect(hinted(runs)).toEqual([['r-none', '--outcome=shown', '--by=keywords']])
})

test('Hide records the hint hidden once; a later prompt clearing it records nothing', async ($, on) => {
  const { clock, runs } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, recs: RECS(), match: finds('terraform', 'r-none') } })
  await submit($, 'run the terraform plan')
  await clock.settle()
  await pressInBand($, 'hide')
  await clock.settle()
  expect(hinted(runs)).toEqual([
    ['r-none', '--outcome=shown', '--by=keywords'],
    ['r-none', '--outcome=hidden', '--by=keywords'],
  ])
  await submit($, 'something else')
  await clock.settle()
  expect(hinted(runs)).toHaveLength(2)
})

test('an older dram that rejects the counting flags still snoozes from the hint and opens the list', async ($, on) => {
  const { clock, runs, toasts } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, recs: RECS(), match: finds('terraform', 'r-none'), isOld: true } })
  await submit($, 'run the terraform plan')
  await clock.settle()
  await pressInBand($, 'snooze')
  await clock.settle()
  expect(runs.filter(argv => argv[2] === 'snooze')).toEqual([
    ['dram', 'recommendations', 'snooze', 'r-none', '--via=hint', '--json'],
    ['dram', 'recommendations', 'snooze', 'r-none', '--json'],
  ])
  expect(toasts.some(toast => toast.startsWith('Snoozed'))).toBe(true)
})

test('an older dram that rejects the counting flags still opens the list from the hint', async ($, on) => {
  const { clock, runs } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, recs: RECS(), match: finds('terraform', 'r-pr'), isOld: true } })
  await submit($, 'run the terraform plan')
  await clock.settle()
  await pressInBand($, 'show')
  await clock.settle()
  const lists = runs.filter(argv => argv[2] === '--all')
  expect(lists).toContainEqual(['dram', 'recommendations', '--all', '--opened=hint', '--json'])
  expect(lists[lists.indexOf(lists.find(argv => argv.includes('--opened=hint'))!) + 1]).toEqual(['dram', 'recommendations', '--all', '--json'])
})
