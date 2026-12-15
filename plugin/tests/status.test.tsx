import { expect, test } from 'claude-code/testing'

import { engine } from './fixtures/engine'
import { usageAt } from './fixtures/report'
import { closingLine, message, submit, turn, turnEnd } from './fixtures/sites'

test('each answer keeps its own figures', async ($, on) => {
  let tokens = 30000
  engine(on, { usage: () => usageAt(tokens) })

  await turn($, 't1')
  expect(await closingLine($, 'line-1')).toContain('context 30k')

  tokens = 120000
  await turn($, 't2')
  expect(await closingLine($, 'line-2')).toContain('context 120k')
  expect(await closingLine($, 'line-2')).not.toContain('◐')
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
