import { expect, test } from 'claude-code/testing'

import { engine } from './fixtures/engine'
import { OCT_26, rec, RECS, recWithout, REPORT, usageAt } from './fixtures/report'
import { openRecs, paneButtons, paneSite, pressInPane, summaryPane, texts, turn } from './fixtures/sites'

const WITH = (recs = RECS()) => ({ report: REPORT, recs })

/** Waits for a condition the plugin's background work brings about, for work clock.settle() would wait out. */
async function until(condition: () => boolean | Promise<boolean>) {
  for (let tries = 0; tries < 200; tries++) {
    if (await condition()) return
    await new Promise(resolve => setTimeout(resolve, 5))
  }
  throw new Error('the condition never held')
}

test('the pane has a Summary tab and a Recommendations tab, and a tab reloads what it shows', async ($, on) => {
  const { clock, runs } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await turn($, 't1')
  await $.command.run({ command: 'dram', args: '' } as never)
  await clock.settle()
  expect(await paneButtons($)).toEqual(expect.arrayContaining(['Summary', 'Recommendations']))
  expect(await summaryPane($)).toContain('Spend')

  const listed = () => runs.filter(argv => argv[2] === '--all').length
  const before = listed()
  await pressInPane($, clock, 'tab/recs')
  expect(listed()).toBeGreaterThan(before)
  const pane = await summaryPane($)
  expect(pane).toContain('Write PR descriptions with a skill')
  expect(pane).not.toContain('42 sessions')

  await pressInPane($, clock, 'tab/summary')
  expect(runs.filter(argv => argv[2] === '--summary' && !argv.some(arg => arg.startsWith('--opened'))).length).toBeGreaterThan(0)
  expect(await summaryPane($)).toContain('42 sessions')
})

test('the Summary tab names the top three recommendations', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await turn($, 't1')
  await $.command.run({ command: 'dram', args: '' } as never)
  await clock.settle()
  const pane = await summaryPane($)
  expect(pane).toContain('Recommendations')
  // In progress first, then open by value; the fourth, fixed and dismissed ones are left out.
  expect(pane).toContain('Check CI before pushing')
  expect(pane).toContain('Write PR descriptions with a skill')
  expect(pane).toContain('Start fresh sessions after a break')
  expect(pane).not.toContain('Use a mid-tier model for bug fixes')
  expect(pane).not.toContain('Pin the lint command')
  expect(pane).toContain('time 45 min/mo · cost $12/mo')
  expect(await paneButtons($)).toContain('all recommendations')

  await pressInPane($, clock, 'open-recs')
  expect(await summaryPane($)).toContain('problem')
})

test('a recommendation on the Summary tab opens the Recommendations tab with it selected, its filter on', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await turn($, 't1')
  await openRecs($, clock)
  await pressInPane($, clock, 'filter/todo')
  await pressInPane($, clock, 'tab/summary')
  await pressInPane($, clock, 'top/r-pr')
  const pane = await summaryPane($)
  expect(pane).toMatch(/▶\s+·\s+Write PR descriptions with a skill/)
  expect(pane).toContain('Write PR descriptions with a skill problem.')
})

const CALL = (status: string, problem?: string) => ({ account_label: 'Claude work', at: '2026-10-26T06:00:00+00:00', status, proposed: 0, ...(problem ? { problem } : {}) })

test('the Summary tab says when every account failed and not that nothing applies', async ($, on) => {
  const list = { ...RECS(), items: [], calls: { 'claude/a1': CALL('failed', "Claude work: the last refresh couldn't propose: timed out"), 'codex/a2': CALL('skipped') } }
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list as never) })
  await turn($, 't1')
  await $.command.run({ command: 'dram', args: '' } as never)
  await clock.settle()
  const pane = await summaryPane($)
  expect(pane).toContain("Every account's last refresh failed or was skipped.")
  expect(pane).not.toContain('Nothing to change')
})

test('the Summary tab shows the $0 budget note, not that every account failed', async ($, on) => {
  const note = 'The AI budget is $0, so recommendations reuse earlier reviews.'
  const list = { ...RECS(), items: [], calls: { 'claude/a1': { ...CALL('skipped'), budget: 'off' } }, notes: [note] }
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list as never) })
  await turn($, 't1')
  await $.command.run({ command: 'dram', args: '' } as never)
  await clock.settle()
  const pane = await summaryPane($)
  expect(pane).toContain(note)
  expect(pane).not.toContain("Every account's last refresh failed or was skipped.")
  const ui = await $.ui.mount(paneSite())
  const noteText = (await ui.findAll({ type: 'Text' })).find(t => t.text === note)
  await ui.unmount()
  expect(noteText?.props.dimColor).toBe(true)
  expect(noteText?.props.color).toBeUndefined()
})

test('the Summary tab names the budget that stopped every call', async ($, on) => {
  const line = 'The last refresh skipped calls for Claude work: the AI budget has too little left for the last 30 days.'
  const list = { ...RECS(), items: [], calls: { 'claude/a1': { ...CALL('skipped'), budget: 'total' } }, problems: [line] }
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list as never) })
  await turn($, 't1')
  await $.command.run({ command: 'dram', args: '' } as never)
  await clock.settle()
  const pane = await summaryPane($)
  expect(pane).toContain("Every account's last refresh failed or was skipped.")
  expect(pane).toContain(line)
  const ui = await $.ui.mount(paneSite())
  const lineText = (await ui.findAll({ type: 'Text' })).find(t => t.text === line)
  await ui.unmount()
  expect(lineText?.props.color).toBe('warning')
})

test('the Summary tab leaves out budget lines when some account was called', async ($, on) => {
  const line = 'The last refresh skipped calls for Codex: the AI budget has too little left for the last 30 days.'
  const list = { ...RECS(), items: [], calls: { 'claude/a1': CALL('done'), 'codex/a2': { ...CALL('skipped'), budget: 'total' } }, problems: [line] }
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list as never) })
  await turn($, 't1')
  await $.command.run({ command: 'dram', args: '' } as never)
  await clock.settle()
  expect(await summaryPane($)).not.toContain(line)
})

/** Selects a recommendation's row, as a click or the focus ring landing on it does. */
const select = ($: Parameters<typeof openRecs>[0], clock: Parameters<typeof openRecs>[1], ref: string) => pressInPane($, clock, `row/${ref}`)

/** The Boxes drawn with a border, by their border color. */
async function borders($: Parameters<typeof openRecs>[0]) {
  const ui = await $.ui.mount(paneSite())
  const framed = (await ui.findAll({ type: 'Box' })).filter(box => box.props.borderStyle)
  await ui.unmount()
  return framed.map(box => box.props.borderColor)
}

/** The pane as the terminal draws it. */
const terminalPane = async ($: Parameters<typeof summaryPane>[0]) => (await texts($, paneSite(100, 'terminal'))).join(' ')

test('every item is a row with its status mark, and the first one is selected with its card below', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  const pane = await summaryPane($)
  expect(pane).toMatch(/updated \d+[mhd] ago/)
  expect(pane).toMatch(/▶\s+◐\s+Check CI before pushing\s+skill\s+·\s+Write PR descriptions with a skill\s+skill/)
  expect(pane).toMatch(/✓\s+fixed 1\s+◷\s+snoozed 0\s+⊘\s+dismissed 1/)
  expect(pane).not.toContain('Pin the lint command')
  expect(pane).not.toContain('Rename the repo')
  expect(pane).toContain('◐ fixing')
  expect(pane).toContain('Check CI before pushing problem.')
  expect(pane).not.toContain('Write PR descriptions with a skill problem.')
  expect(await paneButtons($)).toEqual(expect.arrayContaining(['↻', 'mark fixed', 'Write PR descriptions with a skill']))
})

test('selecting an open row shows its problem, change and savings', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  await select($, clock, 'r-pr')
  const pane = await summaryPane($)
  expect(pane).toMatch(/▶\s+·\s+Write PR descriptions with a skill/)
  expect(pane).toContain('6 prompts that paste a PR body')
  expect(pane).toContain('Write PR descriptions with a skill problem.')
  expect(pane).toContain('Write PR descriptions with a skill change.')
  expect(pane).toMatch(/time\s+45 min per month\s+cost\s+\$12 per month/)
  expect(pane).not.toContain('Check CI before pushing problem.')
})

test('a click on a row selects it on either surface', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  await pressInPane($, clock, 'row/r-ctx')
  expect(await summaryPane($)).toMatch(/▶\s+·\s+Start fresh sessions after a break/)
  expect(await terminalPane($)).toMatch(/▸\s+·\s+Start fresh sessions after a break/)
})

test('a fixed row opens its full card dimmed, under its status, in a green border', async ($, on) => {
  const list = RECS()
  list.items[5] = { ...list.items[5], at: new Date(OCT_26 - 50 * 60 * 60 * 1000).toISOString() }
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list) })
  await openRecs($, clock)
  await pressInPane($, clock, 'filter/fixed')
  await select($, clock, 'r-fixed')
  const pane = await summaryPane($)
  expect(pane).toMatch(/✓ fixed 2d ago\s+Pin the lint command/)
  expect(pane).toContain('Pin the lint command problem.')
  const buttons = await paneButtons($)
  expect(buttons).toContain('restore')
  expect(buttons).not.toContain('fix')
  expect(await borders($)).toEqual(['success'])
})

test('snoozed and dismissed rows hide until their filter button, with its icon and count, shows them', async ($, on) => {
  const list = RECS()
  list.items[1] = { ...list.items[1], status: 'snoozed', restorable: true }
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list) })
  await openRecs($, clock)
  let pane = await summaryPane($)
  expect(pane).toMatch(/◷\s+snoozed 1\s+⊘\s+dismissed 1/)
  expect(pane).not.toContain('Write PR descriptions with a skill')
  expect(pane).not.toContain('Rename the repo')
  const ui = await $.ui.mount(paneSite())
  const icons = (await ui.findAll({ type: 'Text' })).filter(t => ['✓', '◷', '⊘'].includes(t.text)).map(t => [t.text, t.props.color])
  await ui.unmount()
  expect(icons).toEqual([
    ['✓', 'success'],
    ['◷', 'warning'],
    ['⊘', undefined],
  ])

  await pressInPane($, clock, 'filter/snoozed')
  pane = await summaryPane($)
  expect(pane).toMatch(/◷\s+Write PR descriptions with a skill/)
  expect(pane).not.toContain('Rename the repo')
  await pressInPane($, clock, 'filter/dismissed')
  expect(await summaryPane($)).toMatch(/⊘\s+Rename the repo/)
  await pressInPane($, clock, 'filter/snoozed')
  expect(await summaryPane($)).not.toContain('Write PR descriptions with a skill')
})

test('todo lists open and in-progress rows and starts on; an on filter is a primary button in the terminal, a brand label on a desktop; an off one dim; with nothing listed the list says so', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  const labelColor = async (text: string) => {
    const ui = await $.ui.mount(paneSite())
    const found = (await ui.findAll({ type: 'Text' })).find(t => t.text === text)
    await ui.unmount()
    return found?.props.color
  }
  expect(await labelColor('todo 5')).toBe('autoAccept')
  expect(await labelColor('fixed 1')).toBeUndefined()
  const states = async () => {
    const ui = await $.ui.mount(paneSite(100, 'terminal'))
    const found = (await ui.findAll({ type: 'Button' })).filter(button => String(button.props.key ?? '').startsWith('filter/'))
    await ui.unmount()
    return found.map(button => [button.props.label, button.props.variant ?? null, button.props.dimColor ?? null])
  }
  expect(await states()).toEqual([
    ['todo 5', 'primary', false],
    ['fixed 1', null, true],
    ['snoozed 0', null, true],
    ['dismissed 1', null, true],
  ])
  expect(await summaryPane($)).toMatch(/☐\s+todo 5/)

  await pressInPane($, clock, 'filter/todo')
  let pane = await summaryPane($)
  expect(pane).not.toContain('Check CI before pushing')
  expect(pane).not.toContain('Write PR descriptions with a skill')
  expect(pane).toContain('Nothing listed under the filters that are on.')
  await pressInPane($, clock, 'filter/fixed')
  pane = await summaryPane($)
  expect(pane).toMatch(/▶\s+✓\s+Pin the lint command/)
  expect((await states())[1]).toEqual(['fixed 1', 'primary', false])
})

test('rules are drawn in the terminal only; the desktop gets a gap it cannot overrun', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  const terminal = (await texts($, paneSite(60, 'terminal'))).filter(text => text.startsWith('─'))
  expect(terminal.length).toBeGreaterThan(1)
  expect(terminal.every(text => text.length === 60 - 3)).toBe(true)
  expect((await texts($, paneSite(60, 'desktop'))).some(text => text.includes('─'))).toBe(false)
})

test('each time the pane opens the list is filtered to todo alone', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  await pressInPane($, clock, 'filter/fixed')
  await pressInPane($, clock, 'filter/todo')
  await select($, clock, 'r-fixed')
  expect(await summaryPane($)).toContain('Pin the lint command')
  await $.command.run({ command: 'dram', args: '' } as never)
  await clock.settle()
  await openRecs($, clock)
  const pane = await summaryPane($)
  expect(pane).not.toContain('Pin the lint command')
  // The selection resets too, so the card is the top row's, not the last todo row before the hidden one.
  expect(pane).toMatch(/▶\s+◐\s+Check CI before pushing/)
})

test('a status the plugin does not know is listed under its own name, never as dismissed', async ($, on) => {
  const list = RECS()
  list.items.push({ ...list.items.find(rec => rec.item_id === 'r-no')!, item_id: 'r-new', name: 'A newer status', status: 'deferred' as never })
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list) })
  await openRecs($, clock)
  await select($, clock, 'r-new')
  const pane = await summaryPane($)
  expect(pane).toMatch(/deferred\s+A newer status/)
  expect(pane).not.toMatch(/dismissed\s+A newer status/)
})

test('a dismissed row the latest refresh no longer has is in a muted gray border and offers no restore', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  await pressInPane($, clock, 'filter/dismissed')
  await select($, clock, 'r-no')
  const pane = await summaryPane($)
  expect(pane).toMatch(/⊘\s+dismissed\s+Rename the repo/)
  expect(await paneButtons($)).not.toContain('restore')
  expect(await borders($)).toEqual(['subtle'])
})

test('fix with an empty prompt box fills it, then records the fix for this session', async ($, on) => {
  const { clock, fills, runs } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  await select($, clock, 'r-pr')
  expect(await paneButtons($)).toEqual(expect.arrayContaining(['fix', 'copy', 'dismiss']))
  await pressInPane($, clock, 'fix/r-pr')
  expect(fills).toEqual(['Fix Write PR descriptions with a skill.'])
  expect(runs).toContainEqual(['dram', 'recommendations', 'fix', 'r-pr', '--how', 'session', '--json'])
  const pane = await summaryPane($)
  expect(pane).toMatch(/▶\s+◐\s+Write PR descriptions with a skill/)
  expect(pane).toContain('◐ fixing')
})

test('fix with a draft in the box asks to replace; cancel keeps the draft, replace fills', async ($, on) => {
  const { clock, fills, runs } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  await select($, clock, 'r-pr')
  await $.prompt.fill({ text: 'half a thought', mode: 'replace', origin: { kind: 'composer' } } as never)
  await pressInPane($, clock, 'fix/r-pr')
  expect(await summaryPane($)).toContain('Your prompt box has a draft. Replace it?')
  expect(await paneButtons($)).toEqual(expect.arrayContaining(['replace', 'cancel']))
  expect(fills).toEqual(['half a thought'])
  expect(runs.some(argv => argv[2] === 'fix')).toBe(false)

  await pressInPane($, clock, 'cancel/r-pr')
  expect(await summaryPane($)).not.toContain('Replace it?')
  expect(fills).toEqual(['half a thought'])
  expect(runs.some(argv => argv[2] === 'fix')).toBe(false)

  await pressInPane($, clock, 'fix/r-pr')
  await pressInPane($, clock, 'replace/r-pr')
  expect(fills.at(-1)).toBe('Fix Write PR descriptions with a skill.')
  expect(runs).toContainEqual(['dram', 'recommendations', 'fix', 'r-pr', '--how', 'session', '--json'])
})

test("a fill the prompt box refuses toasts why and records nothing", async ($, on) => {
  const { clock, toasts, runs } = engine(on, { usage: () => usageAt(20000), infracost: WITH(), isFillRefused: true })
  await openRecs($, clock)
  await select($, clock, 'r-pr')
  await pressInPane($, clock, 'fix/r-pr')
  expect(toasts).toEqual(["The prompt box couldn't take the prompt just now."])
  expect(runs.some(argv => argv[2] === 'fix')).toBe(false)
  expect(await summaryPane($)).toContain('Write PR descriptions with a skill problem.')
})

test('dismiss, mark fixed and restore run the CLI and read the list again', async ($, on) => {
  const { clock, runs, toasts } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  await select($, clock, 'r-pr')
  await pressInPane($, clock, 'dismiss/r-pr')
  expect(runs).toContainEqual(['dram', 'recommendations', 'dismiss', 'r-pr', '--json'])
  expect(toasts).toEqual(['Dismissed Write PR descriptions with a skill; turn on ⊘ dismissed to restore it.'])
  // The dismissed row hides and the next one is selected; the dismissed filter brings it back to restore.
  let pane = await summaryPane($)
  expect(pane).not.toContain('Write PR descriptions with a skill')
  expect(pane).toMatch(/▶\s+·\s+Start fresh sessions after a break/)
  await pressInPane($, clock, 'filter/dismissed')
  // The card on screen stays selected when a filter shows the dismissed row again.
  expect(await summaryPane($)).toMatch(/▶\s+·\s+Start fresh sessions after a break/)
  await select($, clock, 'r-pr')
  expect(await summaryPane($)).toMatch(/⊘\s+dismissed\s+Write PR descriptions with a skill/)

  await pressInPane($, clock, 'restore/r-pr')
  expect(runs).toContainEqual(['dram', 'recommendations', 'restore', 'r-pr', '--json'])
  expect(await paneButtons($)).toContain('fix')
  expect(toasts).toHaveLength(1)

  await select($, clock, 'r-wip')
  await pressInPane($, clock, 'done/r-wip')
  expect(runs).toContainEqual(['dram', 'recommendations', 'done', 'r-wip', '--json'])
  pane = await summaryPane($)
  expect(pane).toMatch(/✓\s+fixed 2/)
  expect(pane).not.toContain('Check CI before pushing')
  await pressInPane($, clock, 'filter/fixed')
  expect(await summaryPane($)).toMatch(/✓\s+Check CI before pushing/)
})

test('an id another pack shares goes to the CLI with its pack', async ($, on) => {
  const list = RECS()
  list.items.push(rec('r-pr', 'Write PR bodies', { pack_id: 'acme/x', status: 'fixed' }))
  const { clock, runs } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list) })
  await openRecs($, clock)
  await select($, clock, 'r-pr')
  await pressInPane($, clock, 'dismiss/r-pr')
  expect(runs).toContainEqual(['dram', 'recommendations', 'dismiss', 'infracost/recommend:r-pr', '--json'])
})

test('a fix just started can be cancelled back to open', async ($, on) => {
  const { clock, runs, toasts } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  await select($, clock, 'r-pr')
  await pressInPane($, clock, 'fix/r-pr')
  expect(await paneButtons($)).toEqual(expect.arrayContaining(['cancel', 'mark fixed']))
  await pressInPane($, clock, 'cancel-fix/r-pr')
  expect(runs).toContainEqual(['dram', 'recommendations', 'restore', 'r-pr', '--json'])
  expect(await paneButtons($)).toContain('fix')
  expect(toasts).toEqual([])
})

test('canceling a fix the latest refresh no longer has says it left the list, and selects the top row', async ($, on) => {
  const list = RECS()
  list.items[0]!.restorable = true
  const { clock, toasts } = engine(on, {
    usage: () => usageAt(20000),
    infracost: { ...WITH(list), gate: async () => void (list.items = list.items.filter(rec => rec.item_id !== 'r-wip' || rec.status === 'in_progress')) },
  })
  await openRecs($, clock)
  await select($, clock, 'r-wip')
  // The fake CLI drops r-wip once it is no longer in progress, as the real one does for a canceled fix the refresh no longer has.
  await pressInPane($, clock, 'cancel-fix/r-wip')
  expect(toasts).toEqual(["Canceled the fix, but the latest refresh no longer finds Check CI before pushing, so it isn't listed."])
  const pane = await summaryPane($)
  expect(pane).not.toContain('Check CI before pushing')
  expect(pane).toMatch(/▶\s+·\s+Write PR descriptions with a skill/)
})

test('a dismiss the CLI says it cannot restore, on a stale list, promises no restore', async ($, on) => {
  const list = RECS()
  const { clock, toasts } = engine(on, {
    usage: () => usageAt(20000),
    infracost: { ...WITH(list), gate: async () => list.items.forEach(rec => rec.status === 'dismissed' && (rec.restorable = false)) },
  })
  await openRecs($, clock)
  await select($, clock, 'r-pr')
  await pressInPane($, clock, 'dismiss/r-pr')
  expect(toasts).toEqual(['Dismissed Write PR descriptions with a skill.'])
})

test('a filter toggle drops a pending replace, so the card offers its actions again', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  await select($, clock, 'r-pr')
  await $.prompt.fill({ text: 'half a thought', mode: 'replace', origin: { kind: 'composer' } } as never)
  await pressInPane($, clock, 'fix/r-pr')
  expect(await summaryPane($)).toContain('Replace it?')
  await pressInPane($, clock, 'filter/fixed')
  expect(await summaryPane($)).not.toContain('Replace it?')
  expect(await paneButtons($)).toContain('fix')
})

test('open and in-progress cards sit in a gray border', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  expect(await borders($)).toEqual(['subtle'])
  await select($, clock, 'r-pr')
  expect(await borders($)).toEqual(['subtle'])
})

test("an open card offers fix, snooze and dismiss in the terminal's order, then copy", async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  await select($, clock, 'r-pr')
  const buttons = await paneButtons($)
  const first = buttons.indexOf('fix')
  expect(buttons.slice(first, first + 4)).toEqual(['fix', 'snooze', 'dismiss', 'copy'])
  const pane = await summaryPane($)
  expect(pane).toContain('change')
  expect(pane).not.toContain('solution')
  // Fix is the terminal's primary button; on a desktop all four are the same dark pill.
  const variants = async (surface: 'desktop' | 'terminal') => {
    const ui = await $.ui.mount(paneSite(100, surface))
    const found = await ui.findAll({ type: 'Button' })
    await ui.unmount()
    return ['fix', 'snooze', 'dismiss', 'copy'].map(action => found.find(b => b.props.key === `${action}/r-pr`)?.props.variant ?? null)
  }
  expect(await variants('terminal')).toEqual(['primary', null, null, null])
  expect(await variants('desktop')).toEqual([null, null, null, null])
})

test('snooze runs the CLI, says for how long, and the item shows as snoozed until restored', async ($, on) => {
  const { clock, runs, toasts } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  await select($, clock, 'r-pr')
  await pressInPane($, clock, 'snooze/r-pr')
  expect(runs).toContainEqual(['dram', 'recommendations', 'snooze', 'r-pr', '--json'])
  expect(toasts).toEqual(['Snoozed Write PR descriptions with a skill, back in 7d; turn on ◷ snoozed to restore it sooner.'])
  let pane = await summaryPane($)
  expect(pane).not.toContain('Write PR descriptions with a skill')
  expect(pane).toMatch(/◷\s+snoozed 1/)
  await pressInPane($, clock, 'filter/snoozed')
  await select($, clock, 'r-pr')
  pane = await summaryPane($)
  expect(pane).toMatch(/◷\s+Write PR descriptions with a skill/)
  expect(pane).toMatch(/◷\s+snoozed, back in 7d\s+Write PR descriptions with a skill/)
  expect(pane).toContain('Write PR descriptions with a skill problem.')
  expect(await paneButtons($)).toContain('restore')
  expect(await borders($)).toEqual(['warning'])

  await pressInPane($, clock, 'restore/r-pr')
  expect(runs).toContainEqual(['dram', 'recommendations', 'restore', 'r-pr', '--json'])
  pane = await summaryPane($)
  expect(pane).toContain('Write PR descriptions with a skill problem.')
  expect(pane).not.toContain('back in')
})

test('a failed snooze toasts the CLI and not that it snoozed', async ($, on) => {
  const { clock, toasts } = engine(on, { usage: () => usageAt(20000), infracost: { ...WITH(), recsError: 'that recommendation is not in the latest refresh' } })
  await openRecs($, clock)
  await select($, clock, 'r-pr')
  await pressInPane($, clock, 'snooze/r-pr')
  expect(toasts).toEqual(['that recommendation is not in the latest refresh'])
})

test("a card from a local or unverified pack carries the CLI's caution", async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  await select($, clock, 'r-model')
  const pane = await summaryPane($)
  expect(pane.match(/Proposed by acme\/x, an unverified pack from github\.com\/acme\/x/g)).toHaveLength(1)
})

/** The selected card's Texts from its title to its problem label, as one surface draws them. */
async function cardHead($: Parameters<typeof openRecs>[0], surface: 'desktop' | 'terminal', name: string) {
  const ui = await $.ui.mount(paneSite(100, surface))
  const found = await ui.findAll({ type: 'Text' })
  await ui.unmount()
  const first = found.map(t => t.text).lastIndexOf(name)
  const last = found.findIndex((t, i) => i > first && t.text === 'problem')
  return found.slice(first, last)
}

test('a card names its pack in a dim line under its title and tag, before its headline and caution, each shown once', async ($, on) => {
  const list = RECS()
  const local = 'From mine/tools, a local pack read from a working directory'
  list.items.push(rec('r-local', 'Lint in a hook', { pack_id: 'mine/tools', pack_version: '', pack_note: local }) as never)
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list) })
  await openRecs($, clock)
  const cases = [
    { ref: 'r-pr', name: 'Write PR descriptions with a skill', label: 'pack infracost/recommend@0.1.0', after: ['6 prompts that paste a PR body'] },
    { ref: 'r-model', name: 'Use a mid-tier model for bug fixes', label: 'pack acme/x@2.3.0', after: ['Proposed by acme/x, an unverified pack from github.com/acme/x'] },
    { ref: 'r-local', name: 'Lint in a hook', label: 'pack mine/tools', after: [local] },
  ]
  for (const { ref, name, label, after } of cases) {
    await select($, clock, ref)
    for (const surface of ['desktop', 'terminal'] as const) {
      const head = await cardHead($, surface, name)
      const at = head.findIndex(t => t.text === label)
      // The title and its tag come first, then the pack line, then the headline or caution.
      expect(at).toBe(2)
      expect(head[at]?.props.dimColor).toBe(true)
      expect(head[at]?.props.color).toBeUndefined()
      expect(head.slice(at + 1).map(t => t.text)).toEqual(after)
      for (const note of after.filter(text => text !== '6 prompts that paste a PR body')) expect(head.find(t => t.text === note)?.props.color).toBe('warning')
    }
    const pane = await summaryPane($)
    for (const text of after) expect(pane.split(text)).toHaveLength(2)
  }
})

test('the pack line has a gap on each side without doubling the gap before the problem', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  for (const ref of ['r-pr', 'r-model', 'r-wip']) {
    await select($, clock, ref)
    for (const surface of ['terminal', 'desktop'] as const) {
      const ui = await $.ui.mount(paneSite(100, surface))
      const pack = (await ui.findAll({ type: 'Box' })).find(box => box.text.startsWith('pack '))
      await ui.unmount()
      expect(pack?.props.marginTop).toBe(1)
      // Without a headline or caution, the problem section supplies the gap.
      expect(pack?.props.marginBottom).toBe(ref === 'r-wip' ? 0 : 1)
    }
  }
})

test('a card without a pack ID has no pack line and no gap, even with a version', async ($, on) => {
  const list = RECS()
  list.items.push(rec('r-empty', 'Empty id', { pack_id: '', pack_version: '1.0.0' }) as never)
  list.items.push(recWithout('pack_id', 'r-missing', 'Missing id') as never)
  list.items.push(recWithout('pack_version', 'r-old', 'Older record') as never)
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list) })
  await openRecs($, clock)
  for (const { ref, name } of [
    { ref: 'r-empty', name: 'Empty id' },
    { ref: 'r-missing', name: 'Missing id' },
  ]) {
    await select($, clock, ref)
    for (const surface of ['desktop', 'terminal'] as const) {
      const head = await cardHead($, surface, name)
      expect(head).toHaveLength(2)
      expect(head.some(t => t.text.startsWith('pack ') || t.text === '')).toBe(false)
    }
  }
  await select($, clock, 'r-old')
  expect((await cardHead($, 'desktop', 'Older record')).map(t => t.text)).toContain('pack infracost/recommend')
})

test('open, in-progress, fixed, snoozed and dismissed cards all name their pack', async ($, on) => {
  const list = RECS()
  list.items[1] = { ...list.items[1], status: 'snoozed', restorable: true }
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list) })
  await openRecs($, clock)
  for (const filter of ['fixed', 'snoozed', 'dismissed']) await pressInPane($, clock, `filter/${filter}`)
  for (const { ref, name } of [
    { ref: 'r-wip', name: 'Check CI before pushing' },
    { ref: 'r-ctx', name: 'Start fresh sessions after a break' },
    { ref: 'r-fixed', name: 'Pin the lint command' },
    { ref: 'r-pr', name: 'Write PR descriptions with a skill' },
    { ref: 'r-no', name: 'Rename the repo' },
  ]) {
    await select($, clock, ref)
    const label = (await cardHead($, 'terminal', name)).find(t => t.text === 'pack infracost/recommend@0.1.0')
    expect(label?.props.dimColor).toBe(true)
  }
  // The list rows and the Summary tab stay as they were.
  expect((await summaryPane($)).split('pack infracost/recommend')).toHaveLength(2)
  await pressInPane($, clock, 'tab/summary')
  expect(await summaryPane($)).not.toContain('pack infracost/recommend')
})

test("tags and the open tab are filled in the terminal's colors for their roles", async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  const fills = async (surface: 'desktop' | 'terminal') => {
    const ui = await $.ui.mount(paneSite(100, surface))
    const found = await ui.findAll({ type: 'Text' })
    await ui.unmount()
    return (text: string) => found.filter(t => t.text === text).map(t => [t.props.backgroundColor, t.props.color])
  }
  let fillOf = await fills('terminal')
  expect(fillOf(' skill ')[0]).toEqual(['#FC5B9B', '#171512'])
  expect(fillOf(' Recommendations ')[0]).toEqual(['#FC5B9B', '#171512'])
  // A desktop draws no fill behind text, so the label takes the role's theme key, which reads in light and dark.
  fillOf = await fills('desktop')
  expect(fillOf('skill')[0]).toEqual([undefined, 'autoAccept'])
  expect(fillOf('Recommendations')[0]).toEqual([undefined, 'autoAccept'])
  await select($, clock, 'r-model')
  fillOf = await fills('terminal')
  expect(fillOf(' model ')[0]).toEqual(['#FFBA08', '#171512'])
  fillOf = await fills('desktop')
  expect(fillOf('model')[0]).toEqual([undefined, 'warning'])
  // A tag is a label, not a control: no Button on either surface.
  for (const surface of ['desktop', 'terminal'] as const) {
    const ui = await $.ui.mount(paneSite(100, surface))
    const keys = (await ui.findAll({ type: 'Button' })).map(button => String(button.props.key ?? ''))
    await ui.unmount()
    expect(keys.filter(key => key.startsWith('tag/'))).toEqual([])
  }
})

test('nothing the plugin writes on a card scores the person', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  // The fixture's own wording has none of these, so a hit is the plugin's text.
  expect(await summaryPane($)).not.toMatch(/%|\b\d+ of \d+\b|streak|score/i)
})

test("a failed action toasts the CLI's message and changes nothing", async ($, on) => {
  const { clock, toasts } = engine(on, { usage: () => usageAt(20000), infracost: { ...WITH(), recsError: 'that recommendation is not in the latest refresh' } })
  await openRecs($, clock)
  await select($, clock, 'r-pr')
  await pressInPane($, clock, 'dismiss/r-pr')
  expect(toasts).toEqual(['that recommendation is not in the latest refresh'])
  const pane = await summaryPane($)
  expect(pane).toContain('Write PR descriptions with a skill problem.')
  expect(pane).toMatch(/▶\s+·\s+Write PR descriptions with a skill/)
})

// A streaming refresh holds clock.settle() until it ends, so these tests wait on the fake CLI's runs.
test('refresh runs once at a time and reads the list again when it ends', async ($, on) => {
  let finish = () => {}
  const gate = new Promise<void>(resolve => (finish = resolve))
  const list = RECS()
  const { clock, runs, envs } = engine(on, { usage: () => usageAt(20000), infracost: { ...WITH(list), refreshGate: () => gate } })
  await openRecs($, clock)
  const refreshes = () => runs.filter(argv => argv[2] === 'refresh')

  // Two presses before either settles: the second finds the first running and starts nothing.
  const ui = await $.ui.mount(paneSite())
  await Promise.all([ui.press({ key: 'refresh' }), ui.press({ key: 'refresh' })])
  await until(() => refreshes().length > 0)
  await ui.unmount()
  expect(await summaryPane($)).toContain('refreshing')
  expect(await paneButtons($)).not.toContain('↻')
  expect(refreshes()).toEqual([['dram', 'recommendations', 'refresh', '--json']])
  expect(envs[runs.findIndex(argv => argv[2] === 'refresh')]?.DRAM_CLIENT).toBe('claude-code')

  const listed = runs.filter(argv => argv[2] === '--all').length
  list.items.splice(1, 1)
  finish()
  await clock.settle()
  expect(refreshes()).toHaveLength(1)
  expect(runs.filter(argv => argv[2] === '--all').length).toBeGreaterThan(listed)
  expect(await paneButtons($)).toContain('↻')
  expect(await summaryPane($)).not.toContain('Write PR descriptions with a skill')
})

test("a failed refresh toasts the CLI's error, not its progress", async ($, on) => {
  const { clock, toasts } = engine(on, { usage: () => usageAt(20000), infracost: { ...WITH(), refreshError: 'the AI budget is spent' } })
  await openRecs($, clock)
  await pressInPane($, clock, 'refresh')
  expect(toasts).toEqual(['the AI budget is spent'])
  expect(await paneButtons($)).toContain('↻')
})

test('a failed call is a warning naming its account, a skipped one is quiet, and one waiting on the person says what to do', async ($, on) => {
  const list = {
    ...RECS(),
    calls: {
      'claude/a1': { account_label: 'Claude work', at: '2026-10-26T06:00:00+00:00', status: 'failed', error: 'the model call timed out', problem: "Claude work: the last refresh couldn't propose: the model call timed out", proposed: 0 },
      'codex/a2': { account_label: 'Codex', at: '2026-10-26T06:00:00+00:00', status: 'skipped', error: 'Codex has MCP servers it cannot turn off', proposed: 0 },
      'claude/a4': { account_label: 'Claude', at: '2026-10-26T06:00:00+00:00', status: 'skipped', error: 'the AI budget has $0.00 left', action: 'raise it', problem: "Claude: the last refresh didn't propose: the AI budget has $0.00 left. raise it.", proposed: 0 },
      'claude/a3': { account_label: 'Claude personal', at: '2026-10-26T06:00:00+00:00', status: 'done', proposed: 2 },
    },
  }
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list) })
  await openRecs($, clock)
  const pane = await summaryPane($)
  expect(pane).toContain("Claude work: the last refresh couldn't propose: the model call timed out")
  expect(pane).not.toContain('MCP servers')
  expect(pane).toContain("Claude: the last refresh didn't propose: the AI budget has $0.00 left. raise it.")
  expect(pane).not.toContain('Claude personal')
})

test('a budget state is one warning line, a failed pattern keeps its line, a note is dim, and no control is added', async ($, on) => {
  const at = '2026-10-26T06:00:00+00:00'
  const skip = (account_label: string) => ({ account_label, at, status: 'skipped', budget: 'pace', action: 'act', problem: `${account_label}: the last refresh didn't propose`, proposed: 0 })
  const budgetLine = 'The last refresh skipped calls for Claude, Codex: the last 7 days\' share of the AI budget has too little left.'
  const failedLine = "Codex: acme/x: the last refresh couldn't propose: boom"
  const note = 'The AI budget is $0, so recommendations reuse earlier reviews.'
  const plain = RECS()
  const list = {
    ...RECS(),
    calls: { 'claude/a1': skip('Claude'), 'claude/a1/acme/x': skip('Claude'), 'codex/a2': skip('Codex'), 'codex/a2/acme/y': skip('Codex'), 'codex/a2/acme/x': { account_label: 'Codex', at, status: 'failed', problem: failedLine, proposed: 0 } },
    problems: [budgetLine, failedLine],
    notes: [note],
  }
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(plain) })
  await openRecs($, clock)
  const without = await paneButtons($)
  Object.assign(plain, list)
  await pressInPane($, clock, 'tab/recs')
  const pane = await summaryPane($)
  expect(pane.split(budgetLine)).toHaveLength(2)
  expect(pane).toContain(failedLine)
  expect(pane).not.toContain("didn't propose")
  const ui = await $.ui.mount(paneSite())
  const found = await ui.findAll({ type: 'Text' })
  await ui.unmount()
  const noteText = found.find(t => t.text === note)
  expect(noteText?.props.dimColor).toBe(true)
  expect(noteText?.props.color).toBeUndefined()
  expect(found.find(t => t.text === budgetLine)?.props.color).toBe('warning')
  expect(await paneButtons($)).toEqual(without)
})

test('a list never refreshed says so', async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH({ ...RECS(), refreshed_at: null, items: [] }) })
  await openRecs($, clock)
  const pane = await summaryPane($)
  expect(pane).toContain('not refreshed yet')
  expect(pane).toContain('No recommendations yet. Refresh reads your last two weeks and finds some.')
})

test('the tab says nothing applies once an account was called, and nothing more when every call failed', async ($, on) => {
  const list = { ...RECS(), items: [] as ReturnType<typeof RECS>['items'], calls: { 'claude/a1': CALL('done') } as Record<string, object> }
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list) })
  await openRecs($, clock)
  expect(await summaryPane($)).toMatch(/Nothing to change from your history to Oct 2\d \d\d:\d\d\./)

  list.calls = { 'claude/a1': CALL('failed', "Claude work: the last refresh couldn't propose: timed out") }
  await pressInPane($, clock, 'tab/recs')
  const pane = await summaryPane($)
  expect(pane).not.toContain('Nothing to change')
  expect(pane).toContain("Claude work: the last refresh couldn't propose: timed out")
})

test('with only closed items the tab says nothing applies, once', async ($, on) => {
  const list = { ...RECS(), calls: { 'claude/a1': CALL('done') } }
  list.items = list.items.filter(rec => rec.status !== 'open' && rec.status !== 'in_progress')
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list) })
  await openRecs($, clock)
  const pane = await summaryPane($)
  expect(pane).toContain('Nothing to change from your history')
  expect(pane).not.toContain('Nothing listed under the filters that are on.')
})

test("JSON the plugin can't read is said so, and the tool still answers", async ($, on) => {
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: { report: REPORT, recs: 'garbage' } })
  await openRecs($, clock)
  expect(await summaryPane($)).toContain("The recommendations can't be read by this plugin.")
})

test('an item with no status makes the list unreadable rather than breaking the pane', async ($, on) => {
  const list = RECS()
  delete (list.items[0] as { status?: string }).status
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list) })
  await openRecs($, clock)
  expect(await summaryPane($)).toContain("The recommendations can't be read by this plugin.")
})

test('an item with no tag makes the list unreadable rather than breaking the pane', async ($, on) => {
  const list = RECS()
  delete (list.items[0] as { tag?: string }).tag
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list) })
  await openRecs($, clock)
  expect(await summaryPane($)).toContain("The recommendations can't be read by this plugin.")
})

test('an empty tag draws nothing, not an empty fill', async ($, on) => {
  const list = RECS()
  list.items[0]!.tag = ''
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list) })
  await openRecs($, clock)
  const ui = await $.ui.mount(paneSite(100, 'terminal'))
  const fills = (await ui.findAll({ type: 'Text' })).filter(t => t.props.backgroundColor && t.text.trim() === '')
  await ui.unmount()
  expect(fills).toEqual([])
})

test('a long name in the terminal row is cut whole characters at a time', async ($, on) => {
  const list = RECS()
  list.items[0]!.name = '🙂'.repeat(80)
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list) })
  await openRecs($, clock)
  const row = (await texts($, paneSite(60, 'terminal'))).find(text => text.includes('🙂') && text.endsWith('…'))
  expect(row).toBeDefined()
  expect(row).not.toMatch(/[\uD800-\uDBFF](?![\uDC00-\uDFFF])/)
})

test('a snoozed card with no back-in time says when it was snoozed', async ($, on) => {
  const list = RECS()
  list.items[1] = { ...list.items[1]!, status: 'snoozed', restorable: true, at: new Date(OCT_26 - 50 * 60 * 60 * 1000).toISOString() } as never
  const { clock } = engine(on, { usage: () => usageAt(20000), infracost: WITH(list) })
  await openRecs($, clock)
  await pressInPane($, clock, 'filter/snoozed')
  await select($, clock, 'r-pr')
  expect(await summaryPane($)).toMatch(/◷\s+snoozed 2d ago/)
})

test('copy puts the prompt on the clipboard and records nothing', async ($, on) => {
  const { clock, runs, copies, toasts } = engine(on, { usage: () => usageAt(20000), infracost: WITH() })
  await openRecs($, clock)
  await select($, clock, 'r-pr')
  await pressInPane($, clock, 'copy/r-pr')
  expect(copies).toEqual(['Fix Write PR descriptions with a skill.'])
  expect(toasts).toEqual(['Copied the prompt.'])
  expect(runs.some(argv => argv[2] === 'fix')).toBe(false)
  expect(await paneButtons($)).toEqual(expect.arrayContaining(['fix', 'copy', 'dismiss']))
})

test('only someone opening the recommendations counts as a view: never a background, refresh or after-change read', { options: { monthly_budget_usd: 500 } }, async ($, on) => {
  const { clock, runs, envs } = engine(on, { usage: () => usageAt(20000), infracost: { ...WITH(), spend: {} } })
  const lists = () => runs.filter(argv => argv[1] === 'recommendations' && argv[2] === '--all')
  const opened = () => lists().map(argv => argv.find(arg => arg.startsWith('--opened')) ?? null)
  await $.command.run({ command: 'dram', args: '' } as never)
  await clock.settle()
  expect(opened()).toEqual(['--opened=command'])

  // A spend read redraws the open pane in the background.
  await clock.advance(16 * 60 * 1000)
  await turn($, 't1')
  await clock.settle()
  expect(opened()).toEqual(['--opened=command', null])
  await pressInPane($, clock, 'tab/recs')
  await pressInPane($, clock, 'tab/recs')
  await select($, clock, 'r-pr')
  await pressInPane($, clock, 'snooze/r-pr')
  await pressInPane($, clock, 'tab/summary')
  expect(opened().filter(Boolean)).toEqual(['--opened=command', '--opened=command'])

  await $.tool.call({ tool: 'mcp__dram__usage_summary' } as never)
  await clock.settle()
  expect(opened().filter(Boolean)).toEqual(['--opened=command', '--opened=command', '--opened=agent'])
  expect(envs.every(env => env?.DRAM_CLIENT === 'claude-code')).toBe(true)
})
