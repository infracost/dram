import { expect, test } from 'claude-code/testing'

import { engine } from './fixtures/engine'
import { OCT_26, RECS, REPORT, SPEND, usageAt } from './fixtures/report'
import { askForSummary, closingLine, start, summaryPane, turn } from './fixtures/sites'

const UPDATE = "This dram is older than the plugin, or its saved report can't be read. Update dram."

test('the summary pane shows the last run, the top recommendations and the month spend', async ($, on) => {
  const { opened, runs, clock } = engine(on, { usage: () => usageAt(20000, 4.2, 42), infracost: { spend: SPEND, report: REPORT, recs: RECS() } })
  await start($, clock)
  await turn($, 't1')
  const answer = await askForSummary($)
  expect(opened).toContain('summary')
  expect(runs).toContainEqual(['dram', 'stats', '--since', new Date(2026, 9, 1).toISOString(), '--until', new Date(OCT_26).toISOString(), '--json'])
  expect(runs).toContainEqual(['dram', 'recommendations', '--summary', '--opened=agent', '--json'])
  expect(answer).toContain('Weekly plan 42% used, resets Nov 3.')
  expect(answer).toContain('This month so far, $301 at API price across your agents, this session included: what the usage would cost at published rates, not a bill.')
  expect(answer).toContain('The last run covered Oct 19 – Oct 26, 42 sessions.')
  expect(answer).toContain('Top recommendations: Check CI before pushing (time 45 min/mo · cost $12/mo); Write PR descriptions with a skill (time 45 min/mo · cost $12/mo); Start fresh sessions after a break (time 5h/mo · cost $48/mo).')
  expect(answer).not.toContain('grade')

  const pane = await summaryPane($)
  expect(pane).toContain('Oct 19 – Oct 26 · 42 sessions')
  expect(pane).not.toContain('run from')
  expect(pane.indexOf('Recommendations')).toBeLessThan(pane.indexOf('Spend $301'))
  expect(pane).toContain('$301 at API price this month, across your agents.')
})

test('a run older than a day names its date', async ($, on) => {
  engine(on, { usage: () => usageAt(20000), infracost: { report: { ...REPORT, finished_at: '2026-10-22T09:05:00+00:00' } } })
  await turn($, 't1')
  await askForSummary($)
  expect(await summaryPane($)).toContain('Oct 19 – Oct 26 · 42 sessions · run from Oct 22')
})

test("without dram, the status shows the session's cost and the summary says how to fix it", async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000) })
  await start($, clock)
  await turn($, 't1')
  expect(await closingLine($, 'line-1')).toContain('This session $4.20 · this turn $0.00')
  expect(await askForSummary($)).toContain("dram couldn't be run")
  const pane = await summaryPane($)
  expect(pane).toContain("dram couldn't be run")
  expect(pane).toContain('$4.20 this session.')
})

test('with no saved report, the summary says how to build one', async ($, on) => {
  engine(on, { usage: () => usageAt(20000), infracost: { spend: SPEND, report: 'none' } })
  await turn($, 't1')
  const fix = 'No saved report yet. Run dram run, or turn on the background run with dram schedule on.'
  expect(await askForSummary($)).toContain(fix)
  expect(await summaryPane($)).toContain(fix)
})

test('a summary the plugin cannot read asks for an update', async ($, on) => {
  engine(on, { usage: () => usageAt(20000), infracost: { report: { window: REPORT.window } } })
  await turn($, 't1')
  expect(await askForSummary($)).toContain(UPDATE)
})

for (const report of ['old', 'older'] as const) {
  test(`a dram without recommendations --summary (${report}) asks for an update, not an install`, async ($, on) => {
    engine(on, { usage: () => usageAt(20000), infracost: { report } })
    await turn($, 't1')
    const answer = await askForSummary($)
    expect(answer).toContain(UPDATE)
    expect(answer).not.toContain('Install it')
    expect(await summaryPane($)).toContain(UPDATE)
  })
}

test('an open summary reads the report again after each spend read, and a closed one does not', { options: { monthly_budget_usd: 500 } }, async ($, on) => {
  const { clock, runs } = engine(on, { usage: () => usageAt(20000), infracost: { spend: SPEND, report: REPORT } })
  await start($, clock)
  const reads = () => runs.filter(argv => argv[2] === '--summary')
  expect(reads()).toHaveLength(0)
  await askForSummary($)
  await clock.advance(16 * 60 * 1000)
  await turn($, 't1')
  await clock.settle()
  expect(reads()).toHaveLength(2)
  // Only the read someone asked for counts as a view.
  expect(reads().filter(argv => argv.some(arg => arg.startsWith('--opened')))).toHaveLength(1)

  await $.command.run({ command: 'dram', args: '' } as never)
  await clock.advance(16 * 60 * 1000)
  await turn($, 't2')
  await clock.settle()
  expect(reads()).toHaveLength(2)
})

test('running the command again closes the pane', async ($, on) => {
  const { opened, runs } = engine(on, { usage: () => usageAt(20000) })
  await $.command.run({ command: 'dram', args: '' } as never)
  expect(opened).toContain('summary')
  expect(runs).toContainEqual(['dram', 'recommendations', '--summary', '--opened=command', '--json'])
  await $.command.run({ command: 'dram', args: '' } as never)
  expect(opened).not.toContain('summary')
})
