import { expect, test } from 'claude-code/testing'

import { engine } from './fixtures/engine'
import { RECS, SPEND, usageAt } from './fixtures/report'
import { closingLine, message, paneButtons, start, submit, turn, turnEnd, type Site } from './fixtures/sites'

test('each answer keeps its own figures', async ($, on) => {
  let tokens = 30000
  engine(on, { usage: () => usageAt(tokens) })

  await turn($, 't1')
  expect(await closingLine($, 'line-1')).toContain('context 30k')

  tokens = 120000
  await turn($, 't2')
  expect(await closingLine($, 'line-2')).toContain('context 120k')
  expect(await closingLine($, 'line-2')).not.toContain('⚠️')
  expect(await closingLine($, 'line-1')).toContain('context 30k')
})

test("a line drawn before the turn ends gets that turn's figures", async ($, on) => {
  let weekly = 14
  engine(on, { usage: () => usageAt(20000, 4.2, weekly) })

  await turn($, 't1')
  await closingLine($, 'line-1')
  await submit($, 'go')
  await closingLine($, 'line-2')
  weekly = 17
  await $.turn.complete(turnEnd('t2'))
  expect(await closingLine($, 'line-2')).toContain('Weekly plan 17% used, +3% this turn')
})

test("figures that arrive after the turn ends update that turn's status, not the next one's", async ($, on) => {
  let tokens = 84000
  engine(on, { usage: () => usageAt(tokens) })
  const measure = () => $.session.measure({ ...usageAt(tokens), changed: ['context'] } as never)

  await turn($, 't1')
  expect(await closingLine($, 'line-1')).toContain('context 84k')

  tokens = 108000
  await measure()
  expect(await closingLine($, 'line-1')).toContain('context 108k')

  await submit($, 'go')
  tokens = 130000
  await measure()
  expect(await closingLine($, 'line-1')).toContain('context 108k')
})

test('a plan limit moves against the same window, not whichever was fullest before', async ($, on) => {
  let limits = [
    { kind: 'five_hour', percentUsed: 30 },
    { kind: 'seven_day', percentUsed: 20 },
  ]
  engine(on, { usage: () => ({ ...usageAt(20000), rateLimits: limits }) })
  await turn($, 't1')
  await submit($, 'go')
  await closingLine($, 'line-2')
  limits = [
    { kind: 'five_hour', percentUsed: 5 },
    { kind: 'seven_day', percentUsed: 22 },
  ]
  await $.turn.complete(turnEnd('t2'))
  expect(await closingLine($, 'line-2')).toContain('Weekly plan 22% used, +2% this turn')
})

test('a slash command between turns does not hand the next status to an older line', async ($, on) => {
  engine(on, { usage: () => usageAt(20000) })
  await submit($, '/dram', { name: 'dram', args: '' })
  await closingLine($, 'older-line')
  await turn($, 't1')
  expect(await closingLine($, 'older-line')).not.toContain('session')
  expect(await closingLine($, 'line-1')).toContain('context 20k')
})

test("on the desktop, the status sits under the turn's last message", async ($, on) => {
  engine(on, { usage: () => usageAt(20000) })
  await submit($, 'go')
  await message($, 'before-a-tool')
  await message($, 'final-answer')
  await $.turn.complete(turnEnd('t1'))
  expect(await message($, 'final-answer')).toContain('context 20k')
  expect(await message($, 'before-a-tool')).not.toContain('session')
})

test('on the desktop, a final message drawn after the turn ends takes the status', async ($, on) => {
  engine(on, { usage: () => usageAt(20000) })
  await submit($, 'go')
  await message($, 'before-a-tool')
  await $.turn.complete(turnEnd('t1'))
  await message($, 'final-answer')
  expect(await message($, 'final-answer')).toContain('context 20k')
  expect(await message($, 'before-a-tool')).not.toContain('session')
})

test("the terminal's messages stay as they are, since its status sits under the closing line", async ($, on) => {
  engine(on, { usage: () => usageAt(20000) })
  await submit($, 'go')
  await message($, 'final-answer', 'terminal')
  await $.turn.complete(turnEnd('t1'))
  expect(await message($, 'final-answer', 'terminal')).not.toContain('session')
})

test("a closing line drawn while the turn is still being measured gets that turn's status", async ($, on) => {
  let tokens = 20000
  const releases: (() => void)[] = []
  let isHolding = false
  const { clock } = engine(on, {
    usage: () => usageAt(tokens),
    hold: async () => {
      if (isHolding) await new Promise<void>(resolve => releases.push(resolve))
    },
  })

  await submit($, 'go')
  isHolding = true
  const ending = $.turn.complete(turnEnd('t1'))
  await clock.settle()
  await closingLine($, 'line-1')
  isHolding = false
  for (const release of releases) release()
  await ending
  expect(await closingLine($, 'line-1')).toContain('context 20k')

  tokens = 30000
  await turn($, 't2')
  expect(await closingLine($, 'line-2')).toContain('context 30k')
  expect(await closingLine($, 'line-1')).toContain('context 20k')
})

const lineSite = (id: string): Site => ({ plugin: 'dram', surface: 'desktop', component: 'TurnDuration', requestId: id, props: { word: 'Baked', durationMs: 1000 } })

/** The color of a closing line's Show button. */
async function showColor($: Parameters<typeof closingLine>[0], id: string) {
  const ui = await $.ui.mount(lineSite(id))
  const texts = await ui.findAll({ type: 'Text' })
  await ui.unmount()
  return texts.find(text => text.text === 'Show')?.props.color
}

/** Presses Show on a closing line, then lets what it started finish. */
async function pressShow($: Parameters<typeof closingLine>[0], clock: { settle: () => Promise<unknown> }, id: string) {
  const ui = await $.ui.mount(lineSite(id))
  await ui.press({ key: `show/${id}` })
  await ui.unmount()
  await clock.settle()
}

test('recommendations not yet looked at are named on the latest answer in the accent color; Show opens them and its line stays as it was', async ($, on) => {
  const { clock, opened } = engine(on, { usage: () => usageAt(20000), infracost: { recs: RECS() } })
  await start($, clock)

  await turn($, 't1')
  await closingLine($, 'line-1')
  await turn($, 't2')
  expect(await closingLine($, 'line-2')).toContain('● 4 recommendations ready · ')
  expect(await showColor($, 'line-2')).toBe('suggestion')
  expect(await closingLine($, 'line-1')).not.toContain('ready')
  expect(await showColor($, 'line-1')).toBe('subtle')

  await pressShow($, clock, 'line-2')
  expect(opened).toEqual(['summary'])
  expect(await paneButtons($)).toContain('todo 5')
  expect(await closingLine($, 'line-2')).toContain('● 4 recommendations ready · ')
  expect(await showColor($, 'line-2')).toBe('suggestion')

  await turn($, 't3')
  expect(await closingLine($, 'line-3')).not.toContain('ready')
  expect(await showColor($, 'line-3')).toBe('subtle')
})

test('every status ends with a dim Show that opens the summary as /dram does', async ($, on) => {
  const recs = RECS()
  const { clock, opened, store } = engine(on, { usage: () => usageAt(20000), infracost: { recs } })
  store.set('seenRecs', recs.items.map(item => item.item_id))
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).toContain('Show')
  expect(await showColor($, 'line-1')).toBe('subtle')

  await pressShow($, clock, 'line-1')
  expect(opened).toEqual(['summary'])
  expect(await paneButtons($)).not.toContain('todo 5')
})

test('after the first, only recommendations not seen before are named, and a review that finds none says nothing', async ($, on) => {
  const recs = RECS()
  const { clock, store } = engine(on, { usage: () => usageAt(20000), infracost: { recs } })
  store.set('seenRecs', recs.items.map(item => item.item_id))
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).not.toContain('recommendation')

  recs.refreshed_at = '2026-10-26T11:00:00+00:00'
  await clock.advance(16 * 60 * 1000)
  await turn($, 't2')
  await clock.settle()
  expect(await closingLine($, 'line-2')).not.toContain('recommendation')

  recs.items.push({ ...recs.items[1]!, item_id: 'r-new', name: 'Cache the test fixtures' })
  await clock.advance(16 * 60 * 1000)
  await turn($, 't3')
  await clock.settle()
  expect(await closingLine($, 'line-3')).toContain('● 1 new recommendation · ')
  expect(await showColor($, 'line-3')).toBe('suggestion')
})

test('with no open recommendations, the status offers nothing', async ($, on) => {
  const recs = RECS()
  for (const item of recs.items) item.status = 'fixed'
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { recs } })
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).not.toContain('ready')
})

test('past the budget threshold only the budget warns, with the warning sign; the rest stays dim', { options: { monthly_budget_usd: 300 } }, async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { spend: SPEND } })
  await start($, clock)
  await turn($, 't1')
  const ui = await $.ui.mount(lineSite('line-1'))
  const texts = await ui.findAll({ type: 'Text' })
  await ui.unmount()
  const warned = texts.filter(text => text.props.color === 'warning').map(text => text.text)
  expect(warned).toHaveLength(1)
  expect(warned[0]).toBe('⚠️ Budget $300, used up, this turn $0.00')
  expect(await closingLine($, 'line-1')).toContain('⚠️ Budget $300, used up, this turn $0.00 · context 20k')
})

test('while the first review runs, the latest answer says so, dim, until the review ends and its recommendations are ready', async ($, on) => {
  const recs: ReturnType<typeof RECS> & { reviewing?: boolean; first_review?: boolean } = { ...RECS(), refreshed_at: null as never, items: [], reviewing: true, first_review: true }
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { recs } })
  await start($, clock)

  await turn($, 't1')
  await closingLine($, 'line-1')
  await turn($, 't2')
  expect(await closingLine($, 'line-2')).toContain('⏳ Dram is reviewing your sessions · ')
  expect(await showColor($, 'line-2')).toBe('subtle')
  expect(await closingLine($, 'line-1')).not.toContain('reviewing')

  Object.assign(recs, RECS(), { reviewing: false, first_review: false })
  await clock.advance(30 * 1000)
  await clock.settle()
  expect(await closingLine($, 'line-2')).toContain('● 4 recommendations ready · ')
  expect(await closingLine($, 'line-2')).not.toContain('reviewing')
})

test('a later review runs without the status saying so, even when no refresh has worked yet', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { recs: { ...RECS(), refreshed_at: null as never, items: [], reviewing: true } as never } })
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).not.toContain('reviewing')
})

test('a first review that starts after the session did is followed to its end', async ($, on) => {
  const recs: Record<string, unknown> = { ...RECS(), refreshed_at: null, items: [] }
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { recs: recs as never } })
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).not.toContain('reviewing')

  Object.assign(recs, { reviewing: true, first_review: true })
  await clock.advance(16 * 60 * 1000)
  await turn($, 't2')
  await clock.settle()
  expect(await closingLine($, 'line-2')).toContain('⏳ Dram is reviewing your sessions · ')

  Object.assign(recs, RECS(), { reviewing: false, first_review: false })
  await clock.advance(30 * 1000)
  await clock.settle()
  expect(await closingLine($, 'line-2')).toContain('● 4 recommendations ready · ')
})

test('the Recommendations tab opened before the first review ends leaves its recommendations ready, not new', async ($, on) => {
  const { clock, store } = engine(on, { usage: () => usageAt(20000), infracost: { recs: RECS() } })
  store.set('seenRecs', [])
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).toContain('● 4 recommendations ready · ')
})

test("a list that can't be read takes the first review's line off the status and stops the rereading", async ($, on) => {
  const recs: Record<string, unknown> = { ...RECS(), refreshed_at: null, items: [], reviewing: true, first_review: true }
  const { clock, runs } = engine(on, { usage: () => usageAt(20000), infracost: { recs: recs as never } })
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).toContain('⏳ Dram is reviewing your sessions')

  recs.items = null
  await clock.advance(30 * 1000)
  await clock.settle()
  expect(await closingLine($, 'line-1')).not.toContain('reviewing')
  const reads = () => runs.filter(argv => argv[1] === 'recommendations').length
  const before = reads()
  await clock.advance(60 * 1000)
  await clock.settle()
  expect(reads()).toBe(before)
})
