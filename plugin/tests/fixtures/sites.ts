import type { Engine } from 'claude-code/testing'
import type { PromptSubmitCommand } from 'claude-code'
import type { mock } from 'claude-code/testing'

export type Site = Parameters<Engine['ui']['mount']>[0]

/** Draws a site through the plugin and returns its texts. */
export async function texts($: Engine, site: Site) {
  const ui = await $.ui.mount(site)
  const found = await ui.findAll({ type: 'Text' })
  await ui.unmount()
  return found.map(t => t.text)
}

export const words = async ($: Engine, site: Site) => (await texts($, site)).join(' ')

export const closingLine = ($: Engine, id: string) =>
  words($, { plugin: 'dram', surface: 'desktop', component: 'TurnDuration', requestId: id, props: { word: 'Baked', durationMs: 1000 } })

export const message = ($: Engine, id: string, surface: 'desktop' | 'terminal' = 'desktop') =>
  words($, { plugin: 'dram', surface, component: 'AssistantMessage', requestId: id, props: { text: 'An answer.', isFirstOfReply: true } })

export const BAND: Site = {
  plugin: 'dram', surface: 'terminal', component: 'AbovePrompt', requestId: 'band',
  props: { hasSurvey: false, isWorking: false, maxRows: 10, bodyColumns: 100, scroll: { offset: 0, bodyRows: 10 }, view: {} },
}

export const band = ($: Engine) => words($, BAND)

export async function buttonLabel($: Engine, key: string) {
  const ui = await $.ui.mount(BAND)
  const found = await ui.find({ type: 'Button', key })
  await ui.unmount()
  return found?.props.label
}

export async function pressInBand($: Engine, key: string) {
  const ui = await $.ui.mount(BAND)
  await ui.press({ key })
  await ui.unmount()
}

/** The hrefs of a site's links. */
export async function links($: Engine, site: Site) {
  const ui = await $.ui.mount(site)
  const found = await ui.findAll({ type: 'Link' })
  await ui.unmount()
  return found.map(link => link.props.href)
}

export const paneSite = (bodyColumns = 100, surface: 'desktop' | 'terminal' = 'desktop'): Site => ({
  plugin: 'dram', surface, component: 'Pane', requestId: 'summary',
  props: { title: 'Your AI summary', isFocused: false, bodyColumns, placement: 'dock', scroll: { offset: 0, bodyRows: 40 }, view: {} },
})

export const summaryPane = ($: Engine, bodyColumns = 100) => words($, paneSite(bodyColumns))

export const askForSummary = async ($: Engine) => JSON.stringify(await $.tool.call({ tool: 'mcp__dram__usage_summary' } as never))

export const submit = ($: Engine, text: string, command?: PromptSubmitCommand) =>
  $.prompt.submit({ text, wait: false, origin: { kind: 'composer' }, ...(command && { command }) })

export const turnEnd = (turnId: string) => ({ answer: 'done', durationMs: 1, isAborted: false, turnId, reason: 'answer' }) as const

export const turn = async ($: Engine, id: string) => {
  await submit($, 'go')
  await $.turn.complete(turnEnd(id))
}

/** Starts the session, as Claude Code does before the first prompt, and lets its reads settle. */
export async function start($: Engine, clock: ReturnType<typeof mock.clock>) {
  await $.session.start({ cwd: '/work', surface: 'terminal', isInteractive: true })
  await clock.settle()
}

/** The pane's button labels. */
export async function paneButtons($: Engine) {
  const ui = await $.ui.mount(paneSite())
  const found = await ui.findAll({ type: 'Button' })
  await ui.unmount()
  return found.map(button => String(button.props.label))
}

/** Presses a button in the pane by its key, then lets what it started finish. */
export async function pressInPane($: Engine, clock: ReturnType<typeof mock.clock>, key: string) {
  const ui = await $.ui.mount(paneSite())
  await ui.press({ key })
  await ui.unmount()
  await clock.settle()
}

/** Opens the summary pane and switches to its Recommendations tab. */
export async function openRecs($: Engine, clock: ReturnType<typeof mock.clock>) {
  await $.command.run({ command: 'dram', args: '' } as never)
  await clock.settle()
  await pressInPane($, clock, 'tab/recs')
}
