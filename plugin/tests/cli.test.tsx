import { expect, test } from 'claude-code/testing'

import { engine } from './fixtures/engine'
import { REPORT, usageAt } from './fixtures/report'
import { askForSummary, turn } from './fixtures/sites'

test('the copy bundled in the plugin wins over a configured path and PATH', { options: { dram_path: '/tmp/fake-dram' } }, async ($, on) => {
  const { runs } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, isBundled: true } })
  await turn($, 't1')
  await askForSummary($)
  expect(runs[0]?.[0]).toMatch(/[\\/]plugin[\\/]bin[\\/]dram(\.exe)?$/)
})

test('dram runs from the plugin folder, not the session repo', async ($, on) => {
  const { cwds } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT } })
  await turn($, 't1')
  await askForSummary($)
  expect(cwds.length).toBeGreaterThan(0)
  expect(cwds.every(cwd => cwd !== undefined && cwd !== '/work')).toBe(true)
})

test('a relative dram path is ignored', { options: { dram_path: './bin/dram' } }, async ($, on) => {
  const { runs } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT } })
  await turn($, 't1')
  await askForSummary($)
  expect(runs[0]?.[0]).toBe('dram')
})

test('an absolute dram path is used as given', { options: { dram_path: 'C:\\Tools\\dram.exe' } }, async ($, on) => {
  const { runs } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT } })
  await turn($, 't1')
  await askForSummary($)
  expect(runs[0]?.[0]).toBe('C:\\Tools\\dram.exe')
})

test('every dram the plugin runs is told the Claude Code plugin ran it', async ($, on) => {
  const { envs } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT } })
  await turn($, 't1')
  await askForSummary($)
  expect(envs.length).toBeGreaterThan(0)
  expect(envs.every(env => env?.DRAM_CLIENT === 'claude-code')).toBe(true)
})
