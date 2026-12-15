import { expect, test } from 'claude-code/testing'

import { engine } from './fixtures/engine'
import { usageAt } from './fixtures/report'
import { band, buttonLabel, closingLine, pressInBand, turn } from './fixtures/sites'

test('a large context shows in the status with no band and no warning', async ($, on) => {
  engine(on, { usage: () => usageAt(150000) })
  await turn($, 't1')
  expect(await band($)).not.toContain('Context')
  expect(await closingLine($, 'line-1')).toContain('context 150k')
  expect(await closingLine($, 'line-1')).not.toContain('(large)')
})

test("the budget band shows past an organization's spend limit warning threshold and opens the summary", async ($, on) => {
  const { opened } = engine(on, { usage: () => ({ ...usageAt(20000), rateLimits: [{ kind: 'spend_limit', percentUsed: 83, resetsAt: new Date(2026, 10, 1).toISOString() }] }) })
  await turn($, 't1')
  expect(await band($)).toContain('Organization spend limit 83% used, resets Nov 1')
  expect(await band($)).not.toContain('team')
  expect(await buttonLabel($, 'remind')).toBe('2 Remind me at 90%')

  await pressInBand($, 'summary')
  expect(opened).toContain('summary')
})
