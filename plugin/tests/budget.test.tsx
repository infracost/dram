import { expect, test } from 'claude-code/testing'

import { engine } from './fixtures/engine'
import { HELD, REPORT, SPEND, usageAt } from './fixtures/report'
import { askForSummary, band, closingLine, start, submit, summaryPane, turn } from './fixtures/sites'

test('a plan limit is shown but never warns, since Claude Code enforces it', async ($, on) => {
  engine(on, { usage: () => usageAt(20000, 4.2, 83) })
  await turn($, 't1')
  expect(await band($)).not.toContain('83%')
  expect(await closingLine($, 'line-1')).toContain('Weekly plan 83% used')
  await askForSummary($)
  const pane = await summaryPane($)
  expect(pane).toContain('Weekly plan 83% used, resets Nov 3')
  expect(pane).not.toContain('Warns at')
})

test(
  'a monthly budget takes precedence over a plan limit, which stays as information',
  { options: { monthly_budget_usd: 500, budget_level: 'enforce' } },
  async ($, on) => {
    const { clock } = engine(on, { usage: () => usageAt(20000, 4.2, 99), infracost: { spend: SPEND, report: REPORT } })
    await start($, clock)
    expect(await submit($, 'go')).not.toHaveProperty('drop')
    await turn($, 't1')
    expect(await closingLine($, 'line-1')).toContain('Budget $301 of $500')
    await askForSummary($)
    const pane = await summaryPane($)
    expect(pane).toContain('Monthly budget $500 60% used, resets Nov 1')
    expect(pane).toContain('Weekly plan 99% used, resets Nov 3')
  },
)

test('an enforced policy never holds on an organization spend limit, and says it only warns', { options: { budget_level: 'enforce' } }, async ($, on) => {
  const { clock } = engine(on, { usage: () => ({ ...usageAt(20000), rateLimits: [{ kind: 'spend_limit', percentUsed: 120 }] }), infracost: { report: REPORT } })
  await start($, clock)
  expect(await submit($, 'go')).not.toHaveProperty('drop')
  await turn($, 't1')
  await askForSummary($)
  const pane = await summaryPane($)
  expect(pane).toContain('Organization spend limit 120% used')
  expect(pane).toContain('Warns at 80%.')
  expect(pane).not.toContain('holds new prompts')
})

test('without a budget or a plan, the status shows the month and the summary has no meter', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { spend: SPEND, report: REPORT } })
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).toContain('This month $301, this turn $0.00 · context 20k')
  expect(await band($)).not.toContain('Budget')
  await askForSummary($)
  expect(await summaryPane($)).not.toContain('Budget')
})

test('a plan window that resets today names the time', async ($, on) => {
  engine(on, { usage: () => ({ ...usageAt(20000, 4.2, 30), rateLimits: [{ kind: 'five_hour', percentUsed: 30, resetsAt: new Date(2026, 9, 26, 15).toISOString() }] }) })
  await turn($, 't1')
  expect(await askForSummary($)).toContain('5-hour plan 30% used, resets 3:00 PM.')
})

test('spend read with no prices cached is not measured, not $0', { options: { monthly_budget_usd: 500 } }, async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { spend: { ...SPEND, high_usd: '0', catalog_unavailable: true } } })
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).toContain('Budget not measured')
})

test('a monthly budget whose spend fails says it is not measured', { options: { monthly_budget_usd: 500 } }, async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { spend: 'failing', report: REPORT } })
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).toContain('Budget not measured (dram stats failed), this session $4.20')
  expect(await askForSummary($)).toContain("Your monthly budget isn't measured")
  expect(await summaryPane($)).toContain("Your monthly budget isn't measured")
})

test('an enforced monthly budget waits for the spend before letting the first prompt through', { options: { monthly_budget_usd: 300, budget_level: 'enforce' } }, async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { spend: SPEND } })
  await $.session.start({ cwd: '/work', surface: 'terminal', isInteractive: true })
  const submitted = await submit($, 'go')
  await clock.advance(100)
  expect(submitted).toEqual(HELD)
})

test(
  "once this month's spend is known, an enforced budget's prompts don't wait on a refresh read",
  { options: { monthly_budget_usd: 500, budget_level: 'enforce' } },
  async ($, on) => {
    let gate: Promise<void> | null = null
    const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { spend: SPEND, gate: command => (command === 'stats' && gate) || Promise.resolve() } })
    await start($, clock)
    gate = new Promise(() => {})
    await clock.advance(16 * 60 * 1000)
    let isDone = false
    const submitted = submit($, 'go').then(result => ((isDone = true), result))
    await clock.settle()
    expect(isDone).toBe(true)
    expect(await submitted).not.toHaveProperty('drop')
  },
)

test('the spend is read again once it is old', { options: { monthly_budget_usd: 500 } }, async ($, on) => {
  let usd = '100'
  const { clock, runs } = engine(on, { usage: () => usageAt(20000), infracost: { spend: () => ({ ...SPEND, high_usd: usd }) } })
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).toContain('Budget $100 of $500')
  usd = '200'
  await clock.advance(16 * 60 * 1000)
  await turn($, 't2')
  await clock.settle()
  expect(runs.filter(argv => argv[1] === 'stats')).toHaveLength(2)
  await turn($, 't3')
  expect(await closingLine($, 'line-3')).toContain('Budget $200 of $500')
})

test('a held prompt reads the spend again, and the next prompt goes by the new figure', { options: { monthly_budget_usd: 300, budget_level: 'enforce' } }, async ($, on) => {
  let usd = '300.5'
  const { clock } = engine(on, { usage: () => usageAt(20000, 0), infracost: { spend: () => ({ ...SPEND, high_usd: usd }) } })
  await start($, clock)
  expect(await submit($, 'go')).toEqual(HELD)
  usd = '0'
  await clock.advance(16 * 60 * 1000)
  // This month's spend is known, so the prompt goes by it while the new read runs.
  expect(await submit($, 'go')).toEqual(HELD)
  await clock.settle()
  expect(await submit($, 'go')).not.toHaveProperty('drop')
})

test('a session open across a month counts only its spend since the month began', { options: { monthly_budget_usd: 300, budget_level: 'enforce' } }, async ($, on) => {
  let usd = '350'
  const { clock } = engine(on, { usage: () => usageAt(20000, 350), infracost: { spend: () => ({ ...SPEND, high_usd: usd }) } })
  await start($, clock)
  expect(await submit($, 'go')).toHaveProperty('drop')
  usd = '0'
  await clock.advance(7 * 24 * 60 * 60 * 1000)
  expect(await submit($, 'go')).not.toHaveProperty('drop')
})

test(
  "a new month's prompt is not held on last month's spend while stats is still reading",
  { options: { monthly_budget_usd: 300, budget_level: 'enforce' } },
  async ($, on) => {
    let gate: Promise<void> | null = null
    const { clock } = engine(on, { usage: () => usageAt(20000, 350), infracost: { spend: { ...SPEND, high_usd: '350' }, gate: command => (command === 'stats' && gate) || Promise.resolve() } })
    await start($, clock)
    expect(await submit($, 'go')).toHaveProperty('drop')
    gate = new Promise(() => {})
    await clock.advance(7 * 24 * 60 * 60 * 1000)
    const submitted = submit($, 'go')
    await clock.advance(10000)
    expect(await submitted).not.toHaveProperty('drop')
  },
)

test('what the session spends after stats reads it is added to the month', { options: { monthly_budget_usd: 500 } }, async ($, on) => {
  let sessionUsd = 4.2
  const { clock } = engine(on, { usage: () => usageAt(20000, sessionUsd), infracost: { spend: { ...SPEND, high_usd: '100' } } })
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).toContain('Budget $100 of $500')
  sessionUsd = 54.2
  await turn($, 't2')
  expect(await closingLine($, 'line-2')).toContain('Budget $150 of $500')
})

test("a spend that fails after an earlier one goes by this month's last reading", { options: { monthly_budget_usd: 500 } }, async ($, on) => {
  let isFailing = false
  const { clock } = engine(on, {
    usage: () => usageAt(20000),
    infracost: {
      spend: () => {
        if (isFailing) throw new Error('boom')
        return SPEND
      },
    },
  })
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).toContain('Budget $301 of $500')
  isFailing = true
  await clock.advance(16 * 60 * 1000)
  await turn($, 't2')
  await clock.settle()
  await turn($, 't3')
  const line = await closingLine($, 'line-3')
  expect(line).toContain('Budget $301 of $500')
  expect(line).toContain('last reading (dram stats failed)')
  expect(await askForSummary($)).toContain("goes by this month's last reading")
})

test('an enforced budget used up at its last reading stays held when stats then fails', { options: { monthly_budget_usd: 300, budget_level: 'enforce' } }, async ($, on) => {
  let isFailing = false
  const { clock } = engine(on, {
    usage: () => usageAt(20000, 0),
    infracost: {
      spend: () => {
        if (isFailing) throw new Error('boom')
        return { ...SPEND, high_usd: '300.5' }
      },
    },
  })
  await start($, clock)
  expect(await submit($, 'go')).toEqual(HELD)
  isFailing = true
  await clock.advance(16 * 60 * 1000)
  expect(await submit($, 'go')).toEqual(HELD)
  await clock.settle()
  expect(await submit($, 'go')).toEqual(HELD)
})

test('a stale catalog names the date its prices are from', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { spend: { ...SPEND, catalog: { taken_at: '2026-10-17T12:00:00Z', stale: true } } } })
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).toContain('This month $301, this turn $0.00, prices from Oct 17')
})

test('a stale catalog from an earlier year names the year', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { spend: { ...SPEND, catalog: { taken_at: '2025-12-16T12:00:00Z', stale: true } } } })
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).toContain('prices from Dec 16 2025')
})

test('a fresh catalog with nothing unpriced adds nothing', { options: { monthly_budget_usd: 500 } }, async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { spend: { ...SPEND, unpriced_records: 0, catalog: { taken_at: '2026-10-25T00:00:00Z', stale: false } } } })
  await start($, clock)
  await turn($, 't1')
  const line = await closingLine($, 'line-1')
  expect(line).not.toContain('prices from')
  expect(line).not.toContain('unpriced')
})

test('unpriced records show with a monthly budget', { options: { monthly_budget_usd: 300, budget_level: 'suggest' } }, async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { spend: { ...SPEND, unpriced_records: 3 } } })
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).toContain('3 records unpriced')
  expect(await band($)).toContain("3 usage records have no price and aren't counted.")
})

test('unpriced records show nothing without a budget', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { spend: { ...SPEND, unpriced_records: 3 } } })
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).not.toContain('unpriced')
})

test('a monthly budget with no prices at all names the cause', { options: { monthly_budget_usd: 500 } }, async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { spend: { ...SPEND, high_usd: '0', catalog_unavailable: true } } })
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).toContain('Budget not measured (no prices cached yet)')
})

test('a later read with no prices keeps the last reading and names the cause', { options: { monthly_budget_usd: 500 } }, async ($, on) => {
  let spend: object = SPEND
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { spend: () => spend } })
  await start($, clock)
  await turn($, 't1')
  spend = { ...SPEND, high_usd: '0', catalog_unavailable: true }
  await clock.advance(16 * 60 * 1000)
  await turn($, 't2')
  await clock.settle()
  await turn($, 't3')
  expect(await closingLine($, 'line-3')).toContain('lasts the month, last reading (no prices cached yet)')
})
