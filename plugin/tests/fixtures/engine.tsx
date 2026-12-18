import { mock } from 'claude-code/testing'
import type { TestBody } from 'claude-code/testing'
import type { SessionUsage } from 'claude-code'

import { OCT_26 } from './report'

export type On = Parameters<TestBody>[1]

/** A recommendations list the fake keeps: its actions change the statuses in it, as the CLI saves them. */
export type FakeRecs = { items: { pattern_id: string; item_id?: string; status: string }[] } & object

/**
 * The fake dram: its spend or 'failing', its saved report, 'none', or 'old' for a dram without
 * `recommendations --summary`, its recommendations (or
 * 'garbage' for JSON the plugin can't read), whether it is bundled in the plugin, or 'missing'. `gate`,
 * when given, makes each run of a command wait on it; `refreshGate` does the same for a recommendations
 * refresh, which streams. `recsError` makes the recommendations commands that change something fail
 * with that message after a progress line; `refreshError` does the same for a refresh.
 */
export type Infracost =
  | {
      spend?: object | 'failing' | (() => object)
      report?: object | 'none' | 'old' | 'older'
      recs?: FakeRecs | 'garbage'
      recsError?: string
      refreshError?: string
      refreshGate?: () => Promise<void>
      /** What `recommendations match` prints for a run, given its argv and stdin; 'failing' exits 1. */
      match?: ((argv: readonly string[], stdin: string) => object) | 'failing'
      isBundled?: boolean
      /** An older dram, which rejects the flags only usage counting reads. */
      isOld?: boolean
      gate?: (command?: string) => Promise<void>
    }
  | 'missing'

export type EngineOptions = {
  usage: () => SessionUsage
  /** Makes each usage reading wait on it, so a test can draw a site mid-measurement. */
  hold?: () => Promise<void>
  infracost?: Infracost
  model?: () => string
  /** Makes the prompt box refuse every fill. */
  isFillRefused?: boolean
}

const printed = (value: object) => ({ exitCode: 0, stdout: JSON.stringify(value), stderr: '', isStdoutTruncated: false, isStderrTruncated: false })
const DAY = 24 * 60 * 60 * 1000
const failed = (stderr: string) => ({ ...printed({}), exitCode: 1, stdout: '', stderr })

/** Stands in for the engine under the plugin. */
export function engine(on: On, { usage, hold, infracost = 'missing', model = () => 'claude-opus-5-5', isFillRefused }: EngineOptions) {
  const toasts: string[] = []
  const submits: string[] = []
  const fills: string[] = []
  const opened: string[] = []
  const runs: string[][] = []
  const cwds: (string | undefined)[] = []
  const envs: (Record<string, string> | undefined)[] = []
  const stdins: string[] = []
  const logs: string[] = []
  const clock = mock.clock(on, { now: OCT_26 })
  on('session.cwd', () => ({ value: '/work/dram' }))
  on('command.list', () => ({ value: [{ name: 'compact', description: 'Compact the conversation', source: 'builtin' }] }))
  on('session.usage', async () => {
    await hold?.()
    return { value: usage() }
  })
  on('session.start', (_, e) => ({ cwd: e.cwd }) as never)
  on('env.get', () => ({ value: undefined }))
  on('fs.exists', (_, e) => ({ value: infracost !== 'missing' && infracost.isBundled === true && /[\\/]plugin[\\/]bin[\\/]dram(\.exe)?$/.test(e.path) }) as never)
  on('process.run', async (_, e) => {
    runs.push([...e.argv])
    cwds.push(e.init?.cwd)
    envs.push(e.init?.env)
    if (infracost === 'missing') throw new Error('dram: command not found')
    await infracost.gate?.(e.argv[1])
    const counted = e.argv.find(arg => arg.startsWith('--opened') || arg.startsWith('--via'))
    if (infracost.isOld && counted) return { value: failed(`Error: unknown flag: ${counted.split('=')[0]}`) }
    const { spend, report, recs, match } = infracost
    if (e.argv[1] === 'recommendations' && e.argv[2] === 'match') {
      stdins.push(e.init?.stdin ?? '')
      if (match === 'failing') return { value: failed('Error: could not read the statuses') }
      return { value: printed(match ? match(e.argv, e.init?.stdin ?? '') : { item: null }) }
    }
    if (e.argv[1] === 'recommendations' && e.argv[2] === '--summary') {
      if (report === 'old') return { value: failed('Error: unknown flag: --summary') }
      if (report === 'older') return { value: failed('Error: unknown command "recommendations" for "dram"') }
      if (report === 'none') return { value: failed('Error: no saved report yet; run dram run to build one') }
      return { value: report ? printed(report) : { ...printed({}), exitCode: 1 } }
    }
    if (e.argv[1] === 'recommendations' && recs) {
      const [, , verb, id] = e.argv
      if (recs === 'garbage') return { value: { ...printed({}), stdout: '{oops' } }
      if (verb === '--all') return { value: printed(recs) }
      if (infracost.recsError) return { value: failed(`Proposing for Claude work\nError: ${infracost.recsError}\nusage: dram recommendations`) }
      const item = recs.items.find(candidate => (candidate.item_id ?? candidate.pattern_id) === id)
      const next = { fix: 'in_progress', done: 'fixed', snooze: 'snoozed', dismiss: 'dismissed', restore: 'open' }[String(verb)]
      if (item && next) {
        const snoozedUntil = next === 'snoozed' ? new Date(OCT_26 + 7 * DAY).toISOString() : undefined
        Object.assign(item, { status: next, restorable: next !== 'open', snoozed_until: snoozedUntil })
      }
      return { value: printed(item ?? {}) }
    }
    if (e.argv[1] === 'stats' && spend === 'failing') return { value: failed('Error: boom') }
    if (e.argv[1] === 'stats' && spend) return { value: printed(typeof spend === 'function' ? spend() : spend) }
    return { value: { ...printed({}), exitCode: 1 } }
  })
  on('process.spawn', async function* (_: unknown, e: { argv: readonly string[]; env?: Record<string, string> }) {
    runs.push([...e.argv])
    envs.push(e.env)
    if (infracost === 'missing') throw new Error('dram: command not found')
    await infracost.refreshGate?.()
    if (infracost.refreshError) {
      yield { stream: 'stderr', text: 'Proposing for Claude work\n' }
      yield { stream: 'stderr', text: `Error: ${infracost.refreshError}\n` }
      return { value: { code: 1, signal: null } }
    }
    yield { stream: 'stdout', text: JSON.stringify(infracost.recs ?? {}) }
    return { value: { code: 0, signal: null } }
  } as never)
  const store = new Map<string, unknown>()
  on('store.get', (_, e) => ({ value: store.get(e.key) }) as never)
  on('store.set', (_, e) => (store.set(e.key, e.value), { value: undefined }) as never)
  on('ui.invalidate', () => ({ value: undefined }))
  on('ui.log', (_, e) => (logs.push(e.text), { value: undefined }))
  on('ui.toast', (_, e) => (toasts.push(e.text), { value: undefined }))
  const copies: string[] = []
  on('ui.copy', (_, e) => (copies.push(e.text), { value: { isCopied: true } }))
  on('ui.open', (_, e) => (opened.push(e.id), { value: { isPlaced: true } }))
  on('ui.panes', () => ({ value: opened.map(id => ({ id, title: id, isShown: true, isFocused: false, isPlaced: true })) }))
  on('ui.close', (_, e) => (opened.splice(opened.indexOf(e.id), 1), { value: undefined }))
  on('prompt.fill', (_, e) => {
    if (isFillRefused) return { isFilled: false, text: '', cursor: 0 } as never
    fills.push(e.text)
    return { isFilled: true } as never
  })
  on('command.register', (_, e) => ({ value: { command: e.name } }))
  on('tool.register', (_, e) => ({ value: { tool: `mcp__dram__${e.name}` } }))
  on('command.run', (_, e) => (submits.push(`/${e.command}${e.args ? ` ${e.args}` : ''}`), { text: '' }))
  on('session.measure', (_, e) => ({ changed: e.changed }))
  on('turn.complete', (_, e) => ({ text: e.answer }))
  on('prompt.submit', (_, e) => (submits.push(e.text), { text: e.text }) as never)
  on('session.model', () => ({ value: model() }))
  on('prompt.read', () => ({ value: { text: fills.at(-1) ?? '', cursor: 0 } }))
  on('ui.render', ($, e) => {
    const { Text } = $.ui.resolve(e)
    return <Text>{e.component === 'TurnDuration' ? 'Baked for 1s' : 'engine'}</Text>
  })
  return { toasts, fills, opened, clock, runs, cwds, envs, submits, copies, stdins, logs, store }
}
