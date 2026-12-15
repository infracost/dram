import { expect, test } from 'claude-code/testing'

import { engine } from './fixtures/engine'
import { HELD, SPEND, usageAt } from './fixtures/report'
import { BAND, band, buttonLabel, links, pressInBand, start, submit } from './fixtures/sites'

test(
  'an enforced, used-up monthly budget holds the prompt as a draft and says who grants exceptions',
  { options: { monthly_budget_usd: 300, budget_level: 'enforce', budget_owner: 'the platform team' } },
  async ($, on) => {
    const { fills, clock } = engine(on, { usage: () => usageAt(20000), infracost: { spend: SPEND } })
    await start($, clock)

    const submitted = await submit($, 'add a retry to the uploader')
    await clock.advance(100)
    expect(submitted).toEqual(HELD)
    expect(fills).toEqual(['add a retry to the uploader'])
    expect(await band($)).toContain('Your team holds new prompts at 100% of the budget until it resets Nov 1, except on Sonnet. The platform team grants exceptions.')

    await pressInBand($, 'keep')
    expect(await band($)).not.toContain('kept as a draft')
  },
)

test(
  'a held prompt can be sent on the fallback model, which an enforced budget lets through',
  { options: { monthly_budget_usd: 300, budget_level: 'enforce', budget_fallback_model: 'sonnet' } },
  async ($, on) => {
    let model = 'claude-opus-5-5'
    const { clock, submits } = engine(on, { usage: () => usageAt(20000), infracost: { spend: SPEND }, model: () => model })
    await start($, clock)
    expect(await submit($, 'add a retry')).toHaveProperty('drop')
    await clock.advance(100)
    expect(await buttonLabel($, 'fallback')).toBe('1 Send on Sonnet')
    await pressInBand($, 'fallback')
    await clock.settle()
    expect(submits).toContain('/model sonnet')
    expect(submits).not.toContain('add a retry')
    expect(await band($)).toContain('kept as a draft')

    model = 'claude-sonnet-5-5'
    await pressInBand($, 'fallback')
    await clock.settle()
    expect(submits).toContain('add a retry')
    expect(await submit($, 'and another')).not.toHaveProperty('drop')
  },
)

test(
  'a held prompt links to where to ask for an exception',
  { options: { monthly_budget_usd: 300, budget_level: 'enforce', budget_exception_url: 'https://example.com/ask' } },
  async ($, on) => {
    const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { spend: SPEND } })
    await start($, clock)
    await submit($, 'go')
    await clock.advance(100)
    expect(await links($, BAND)).toEqual(['https://example.com/ask'])
    expect(await band($)).toContain('Ask your admin for an exception')
    expect(await buttonLabel($, 'exception')).toBeUndefined()
  },
)

test(
  'without a link, asking for an exception shows the request to send, and an invalid link is ignored',
  { options: { monthly_budget_usd: 300, budget_level: 'enforce', budget_fallback_model: 'none', budget_exception_url: 'file:///etc/passwd' } },
  async ($, on) => {
    const { clock, toasts } = engine(on, { usage: () => usageAt(20000), infracost: { spend: SPEND } })
    await start($, clock)
    await submit($, 'go')
    await clock.advance(100)
    expect(await buttonLabel($, 'fallback')).toBeUndefined()
    expect(await links($, BAND)).toEqual([])
    expect(await buttonLabel($, 'exception')).toBe('1 Ask your admin for an exception')
    await pressInBand($, 'exception')
    expect(toasts.at(-1)).toBe('Ask your admin: "My AI budget is used up, and it resets Nov 1. Could I have an exception so I can keep working?"')
  },
)

test(
  'a fallback model matches a whole part of the model id, not any letters in it',
  { options: { monthly_budget_usd: 300, budget_level: 'enforce', budget_fallback_model: 'o' } },
  async ($, on) => {
    const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { spend: SPEND }, model: () => 'claude-opus-5-5' })
    await start($, clock)
    expect(await submit($, 'go')).toHaveProperty('drop')
  },
)

test(
  'a fallback model given as a full id matches its dated and context-sized ids',
  { options: { monthly_budget_usd: 300, budget_level: 'enforce', budget_fallback_model: 'claude-sonnet-4-5' } },
  async ($, on) => {
    let model = 'claude-sonnet-4-5-20250929'
    const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { spend: SPEND }, model: () => model })
    await start($, clock)
    expect(await submit($, 'go')).not.toHaveProperty('drop')
    model = 'claude-sonnet-4-5[1m]'
    expect(await submit($, 'go')).not.toHaveProperty('drop')
    model = 'claude-sonnet-4-50'
    expect(await submit($, 'go')).toHaveProperty('drop')
  },
)
