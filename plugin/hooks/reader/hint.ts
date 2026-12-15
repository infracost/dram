import type { EngineInterface } from 'claude-code'

import type { Rec } from '../../types'
import { background, HINT_TIMEOUT_MS, type Settings } from '../state'
import { writeHint } from '../store'
import { runCli } from './cli'
import { errorLine, refOf } from './recs'

/**
 * The latest prompt's number and the recommendations whose hint was drawn this session. It lives in the
 * module, not in plugin state, so a reload can't show an older prompt's match.
 */
export type Hints = { latest: number; shown: Set<string> }

export const newHints = (): Hints => ({ latest: 0, shown: new Set() })

/**
 * Clears the last hint and matches a prompt in the background: `stdin` is its text, or a slash command's
 * arguments with `skill` its name. A recommendation whose hint was drawn this session hints no more.
 */
export async function startHint($: EngineInterface, settings: Settings, hints: Hints, stdin: string, skill?: string) {
  const seq = await clearHint($, hints)
  if (settings.hintLevel === 'off') return
  background($, 'matching the prompt to a recommendation', async () => {
    const rec = await matchPrompt($, settings, stdin, skill)
    if (seq !== hints.latest || !rec || hints.shown.has(refOf(rec))) return
    await writeHint($, rec)
    $.ui.invalidate('ui.render')
  })
}

/** Clears the hint, and any match still running, for a prompt that starts none. Returns the new prompt number. */
export async function clearHint($: EngineInterface, hints: Hints) {
  const seq = ++hints.latest
  await writeHint($, null)
  return seq
}

/** The open recommendation `dram recommendations match` finds for a prompt, or null. The prompt goes on stdin only. */
async function matchPrompt($: EngineInterface, settings: Settings, stdin: string, skill?: string): Promise<Rec | null> {
  const args = ['recommendations', 'match', '--cwd', await $.session.cwd(), ...(skill ? ['--skill', skill] : [])]
  const run = await runCli($, settings, args, { stdin, timeoutMs: HINT_TIMEOUT_MS })
  if (!run) return null
  if (run.exitCode !== 0) {
    $.ui.log(`dram recommendations match exited ${run.exitCode}: ${errorLine(run.stderr)}`)
    return null
  }
  try {
    const found: unknown = JSON.parse(run.stdout)
    const item = typeof found === 'object' && found !== null ? (found as { item?: unknown }).item : null
    return typeof item === 'object' && item !== null && typeof (item as Rec).pattern_id === 'string' ? (item as Rec) : null
  } catch {
    $.ui.log("dram recommendations match printed JSON the plugin can't read")
    return null
  }
}
