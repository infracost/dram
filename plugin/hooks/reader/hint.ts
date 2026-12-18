import type { EngineInterface } from 'claude-code'

import type { Rec } from '../../types'
import { background, HINT_TIMEOUT_MS, type Settings } from '../state'
import { writeHint } from '../store'
import { runCli } from './cli'
import { cliRefOf, errorLine, refOf } from './recs'

/**
 * The latest prompt's number, the recommendations whose hint was drawn this session, and what matched each
 * hint (`signal` or `keywords`). It lives in the module, not in plugin state, so a reload can't show an
 * older prompt's match.
 */
export type Hints = { latest: number; shown: Set<string>; by: Map<string, string> }

export const newHints = (): Hints => ({ latest: 0, shown: new Set(), by: new Map() })

/** What became of a hint, which `dram recommendations hinted` records; a snooze is recorded by the snooze itself. */
export type HintOutcome = 'shown' | 'opened' | 'hidden'

/** Tells the CLI what became of `rec`'s hint, without waiting on it; a failure only loses the count. */
export function recordHint($: EngineInterface, settings: Settings, hints: Hints, rec: Rec, outcome: HintOutcome) {
  const by = hints.by.get(refOf(rec))
  background($, 'recording the hint', async () => runCli($, settings, ['recommendations', 'hinted', await cliRefOf($, rec), `--outcome=${outcome}`, ...(by ? [`--by=${by}`] : [])]))
}

/** Marks `rec`'s hint drawn, so it hints no more this session; the first draw is recorded as shown. */
export function hintDrawn($: EngineInterface, settings: Settings, hints: Hints, rec: Rec) {
  if (hints.shown.has(refOf(rec))) return
  hints.shown.add(refOf(rec))
  recordHint($, settings, hints, rec, 'shown')
}

/**
 * Clears the last hint and matches a prompt in the background: `stdin` is its text, or a slash command's
 * arguments with `skill` its name. A recommendation whose hint was drawn this session hints no more.
 */
export async function startHint($: EngineInterface, settings: Settings, hints: Hints, stdin: string, skill?: string) {
  const seq = await clearHint($, hints)
  if (settings.hintLevel === 'off') return
  background($, 'matching the prompt to a recommendation', async () => {
    const match = await matchPrompt($, settings, stdin, skill)
    if (seq !== hints.latest || !match || hints.shown.has(refOf(match.rec))) return
    if (match.by) hints.by.set(refOf(match.rec), match.by)
    await writeHint($, match.rec)
    $.ui.invalidate('ui.render')
  })
}

/** Clears the hint, and any match still running, for a prompt that starts none. Returns the new prompt number. */
export async function clearHint($: EngineInterface, hints: Hints) {
  const seq = ++hints.latest
  await writeHint($, null)
  return seq
}

/** The open recommendation `dram recommendations match` finds for a prompt and what matched it, or null. The prompt goes on stdin only. */
async function matchPrompt($: EngineInterface, settings: Settings, stdin: string, skill?: string): Promise<{ rec: Rec; by: string | undefined } | null> {
  const args = ['recommendations', 'match', '--cwd', await $.session.cwd(), ...(skill ? ['--skill', skill] : [])]
  const run = await runCli($, settings, args, { stdin, timeoutMs: HINT_TIMEOUT_MS })
  if (!run) return null
  if (run.exitCode !== 0) {
    $.ui.log(`dram recommendations match exited ${run.exitCode}: ${errorLine(run.stderr)}`)
    return null
  }
  try {
    const found: unknown = JSON.parse(run.stdout)
    const { item, by } = typeof found === 'object' && found !== null ? (found as { item?: unknown; by?: unknown }) : {}
    if (typeof item !== 'object' || item === null || typeof (item as Rec).pattern_id !== 'string') return null
    return { rec: item as Rec, by: typeof by === 'string' ? by : undefined }
  } catch {
    $.ui.log("dram recommendations match printed JSON the plugin can't read")
    return null
  }
}
