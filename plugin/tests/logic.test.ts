import { expect, test } from 'claude-code/testing'

import type { Spend } from '../types'
import { monthlyRunway, snapshotOf, spentBeforeOf } from '../hooks/budget'
import type { Settings } from '../hooks/state'
import { errorLine } from '../hooks/reader/recs'
import { checked } from '../hooks/reader/report'
import { isRefreshRunning } from '../hooks/state'
import { ago, backIn, callProblems, emptyRecsText, isEveryCallUnsuccessful, packLabel, RECS_READING, RECS_UNAVAILABLE, RECS_UNREADABLE, savingsLine, savingsRows } from '../hooks/report/recs'
import { dollars, nextStep } from '../hooks/text'

test('dollars are exact under ten and grouped above a thousand', async () => {
  expect(dollars(4.2)).toBe('$4.20')
  expect(dollars(1402.8)).toBe('$1,403')
})

test('the monthly runway says when the money runs out at this month\'s pace', async () => {
  const oct10 = new Date(2026, 9, 10)
  expect(monthlyRunway(100, 1000, oct10)).toBe('$100 of $1,000, lasts the month')
  expect(monthlyRunway(500, 1000, oct10)).toBe('$500 of $1,000, runs out ~Oct 20')
  expect(monthlyRunway(1200, 1000, oct10)).toBe('$1,000, used up')
})

test("a spend read in an earlier month doesn't count", async () => {
  const oct = new Date(2026, 9, 10)
  expect(spentBeforeOf({ usd: 100, since: new Date(2026, 9, 1).getTime(), sessionUsd: 5 }, oct)).toBe(95)
  expect(spentBeforeOf({ usd: 100, since: new Date(2026, 8, 1).getTime(), sessionUsd: 5 }, oct)).toBeNull()
})

test('reminders step to the next round figure', async () => {
  expect(nextStep(83, 10)).toBe(90)
  expect(nextStep(112000, 50000)).toBe(150000)
})

const rec = (savings: object) => ({ id: 'r', kind: 'skill', title: '', problem: '', change: '', fix_prompt: '', status: 'open', restorable: false, savings }) as const

test('savings read as the CLI writes them, on a line and in rows', async () => {
  const cases = [
    { savings: { minutes_per_month: 119, usd_per_month: '0.456', basis: 'b' }, line: 'time 119 min/mo · cost $0.46/mo', time: '119 min per month', cost: '$0.46 per month' },
    { savings: { minutes_per_month: 72000, usd_per_month: '1234.5', basis: 'b' }, line: 'time 1,200h/mo · cost $1,235/mo', time: '1,200h per month', cost: '$1,235 per month' },
    { savings: { minutes_per_month: 150, usd_per_month: '9.50', basis: 'b' }, line: 'time 3h/mo · cost $10/mo', time: '3h per month', cost: '$10 per month' },
    { savings: { usd_per_month: '10', basis: 'b' }, line: 'time - · cost $10/mo', time: '-', cost: '$10 per month' },
    { savings: { usd_per_month: 'lots', basis: 'b' }, line: 'time - · cost -', time: '-', cost: '-' },
  ]
  for (const { savings, line, time, cost } of cases) {
    expect(savingsLine(rec(savings))).toBe(line)
    expect(savingsRows(rec(savings))).toEqual({ time, cost })
  }
})

test('the pack label names the full ID and version, the ID alone without a version, and nothing without an ID', async () => {
  const cases = [
    { pack: { pack_id: 'infracost/recommend', pack_version: '0.1.0' }, label: 'pack infracost/recommend@0.1.0' },
    { pack: { pack_id: 'acme/iac-guards', pack_version: '12.0.3' }, label: 'pack acme/iac-guards@12.0.3' },
    { pack: { pack_id: 'infracost/recommend', pack_version: '' }, label: 'pack infracost/recommend' },
    { pack: { pack_id: 'infracost/recommend' }, label: 'pack infracost/recommend' },
    { pack: { pack_id: '', pack_version: '0.1.0' }, label: null },
    { pack: { pack_version: '0.1.0' }, label: null },
  ]
  for (const { pack, label } of cases) expect(packLabel({ ...rec({}), ...pack } as never)).toBe(label)
})

const call = (status: string) => ({ at: '2026-10-26T06:00:00+00:00', status, proposed: 0 })
const saved = (list: object) => ({ kind: 'saved', list: { refreshed_at: '2026-10-26T06:00:00+00:00', stale: false, counts: {}, items: [], calls: {}, ...list } }) as never

test('with nothing to act on, the list says why and how to refresh', async () => {
  const cases = [
    { state: null, text: RECS_READING },
    { state: { kind: 'unavailable' } as const, text: RECS_UNAVAILABLE },
    { state: { kind: 'unreadable' } as const, text: RECS_UNREADABLE },
    { state: saved({ items: [rec({})], calls: { a: call('done') } }), text: null },
    { state: saved({ refreshed_at: null }), text: 'No recommendations yet. Refresh reads your last two weeks and finds some.' },
    { state: saved({ refreshed_at: '2026-09-26T11:59:00+00:00', stale: true, calls: { a: call('done') } }), text: 'The last refresh was on Sep 26. Refresh finds what applies now.' },
    { state: saved({ calls: { a: call('unchanged'), b: call('failed') } }), text: expect.stringMatching(/^Nothing to change from your history to Oct 26 \d\d:\d\d\.$/) },
    { state: saved({ calls: { a: call('failed'), b: call('skipped') } }), text: null },
    { state: saved({}), text: null },
  ]
  for (const { state, text } of cases) expect(emptyRecsText(state, 'Refresh')).toEqual(text)
  expect(emptyRecsText(saved({ refreshed_at: null }), 'dram recommendations refresh')).toBe('No recommendations yet. dram recommendations refresh reads your last two weeks and finds some.')
})

test('every call was unsuccessful only when some were tried and none worked', async () => {
  const cases = [
    { calls: undefined, isFailed: false },
    { calls: {}, isFailed: false },
    { calls: { a: call('failed'), b: call('skipped') }, isFailed: true },
    { calls: { a: call('failed'), b: call('done') }, isFailed: false },
    { calls: { a: call('unchanged') }, isFailed: false },
    { calls: { a: { ...call('skipped'), budget: 'off' }, b: { ...call('skipped'), budget: 'off' } }, isFailed: false },
  ]
  for (const { calls, isFailed } of cases) expect(isEveryCallUnsuccessful({ refreshed_at: null, stale: false, counts: {} as never, items: [], calls: calls as never })).toBe(isFailed)
})

test("the call problems are the CLI's list, or each call's own problem once from an older CLI", async () => {
  const list = (extra: object) => ({ refreshed_at: null, stale: false, counts: {} as never, items: [], ...extra })
  const calls = {
    a: { ...call('skipped'), problem: 'a: no budget' },
    b: { ...call('skipped'), problem: 'a: no budget' },
    c: { ...call('failed'), problem: 'c: failed' },
    d: call('done'),
  } as never
  expect(callProblems(list({ calls, problems: ['one line'] })).map(p => p.text)).toEqual(['one line'])
  expect(callProblems(list({ calls, problems: [] }))).toEqual([])
  expect(callProblems(list({ calls })).map(p => p.text)).toEqual(['a: no budget', 'c: failed'])
})

test("a CLI error is its last Error line, after any progress", async () => {
  expect(errorLine('Proposing for Claude work\nError: the AI budget is spent\nusage: x\n')).toBe('the AI budget is spent')
  expect(errorLine('Proposing for Claude work\nsomething broke\n')).toBe('something broke')
  expect(errorLine('')).toBe('')
})

test('a refresh still marked running after two hours counts as cut off, as after a module reload', async () => {
  const hour = 60 * 60 * 1000
  expect(isRefreshRunning(null, 0)).toBe(false)
  expect(isRefreshRunning(0, 2 * hour - 1)).toBe(true)
  expect(isRefreshRunning(0, 2 * hour)).toBe(false)
})

test('a refresh time reads in its largest whole unit, as the CLI writes it', () => {
  const now = new Date('2026-10-26T12:00:00Z')
  const before = (minutes: number) => new Date(now.getTime() - minutes * 60000).toISOString()
  expect(ago(before(0.5), now)).toBe('just now')
  expect(ago(before(-5), now)).toBe('just now')
  expect(ago(before(59), now)).toBe('59m ago')
  expect(ago(before(47 * 60), now)).toBe('47h ago')
  expect(ago(before(48 * 60), now)).toBe('2d ago')
})

test("a snooze's return reads in whole days rounded up, as the CLI's BackIn counts", () => {
  const now = new Date('2026-10-20T12:00:00Z')
  const after = (hours: number) => new Date(now.getTime() + hours * 3600000).toISOString()
  expect(backIn(after(7 * 24), now)).toBe('back in 7d')
  expect(backIn(after(6 * 24 + 1), now)).toBe('back in 7d')
  expect(backIn(after(1), now)).toBe('back in 1d')
  expect(backIn(after(-1), now)).toBe('back in 1d')
  expect(backIn('not a time', now)).toBe('')
})

// An older plugin saved a report of another shape in the store, which can outlast an upgrade.
test('a saved report of an older shape reads as not read yet', async () => {
  const report = { schema_version: 9, finished_at: '', window: { start: '2026-10-19', end: '2026-10-26' }, sessions: 3, findings: [] }
  expect(checked({ kind: 'saved', report })).toEqual({ kind: 'saved', report })
  expect(checked({ kind: 'saved', report: { activity: { window: report.window } } as never })).toBeNull()
  expect(checked({ kind: 'none' })).toEqual({ kind: 'none' })
  expect(checked(null)).toBeNull()
})

test('a Spend stored before the catalog fields existed still gives a snapshot', async () => {
  const oct = new Date(2026, 9, 10)
  const stored: Spend = { usd: 100, since: new Date(2026, 9, 1).getTime(), sessionUsd: 5 }
  const usage = { startedAt: 0, context: { tokens: 0, window: 200000, percent: 0 }, rateLimits: [], cost: { usd: 5 } }
  const figures = { usage, before: null, spentBefore: spentBeforeOf(stored, oct), unverifiedPacks: [], isSpendFailed: false, pricesFrom: stored.pricesFrom, unpricedRecords: stored.unpricedRecords }
  const settings = { monthlyBudgetUsd: null } as unknown as Settings
  expect(snapshotOf(figures, settings, oct)).toEqual({ sessionUsd: 5, monthUsd: 100 })
})
