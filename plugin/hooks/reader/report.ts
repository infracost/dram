import type { EngineInterface } from 'claude-code'

import type { Report, ReportState } from '../../types'
import type { Settings } from '../state'
import { writeReport } from '../store'
import { runCliCounted } from './cli'

/** Who opened the summary: the developer's `/dram`, or the agent's tool. */
export type Opener = 'command' | 'agent'

/** Whether a value has the summary's shape: a report an older plugin saved in the store does not. */
export function isReport(value: unknown): value is Report {
  const r = value as Partial<Report> | null
  return typeof r?.window?.start === 'string' && typeof r.window.end === 'string' && typeof r.sessions === 'number' && Array.isArray(r.findings)
}

/** The state as the pane reads it: a report an older plugin saved reads as not read yet, since opening the summary reads it again. */
export function checked(state: ReportState | null): ReportState | null {
  return state?.kind === 'saved' && !isReport(state.report) ? null : state
}

/**
 * Reads the last saved run with `dram recommendations --json --summary`. `openedBy` says someone opened the
 * summary, which the CLI counts as a report view; refresh reads pass none. A dram older than the
 * flag or the command reads as unreadable, which asks for an update.
 */
export async function loadReport($: EngineInterface, settings: Settings, openedBy?: Opener): Promise<ReportState> {
  const run = await runCliCounted($, settings, ['recommendations', '--summary'], openedBy ? [`--opened=${openedBy}`] : [])
  let state: ReportState = { kind: 'unavailable' }
  if (run?.exitCode === 0) {
    state = { kind: 'unreadable' }
    try {
      const saved: unknown = JSON.parse(run.stdout)
      if (isReport(saved)) state = { kind: 'saved', report: saved }
    } catch (error) {
      $.ui.log(`dram recommendations --summary printed JSON the plugin can't read: ${String(error)}`)
    }
  } else if (run?.stderr.includes('no saved report')) {
    state = { kind: 'none' }
  } else if (run?.stderr.includes('unknown flag') || run?.stderr.includes('unknown command')) {
    state = { kind: 'unreadable' }
  } else if (run) {
    $.ui.log(`dram recommendations --summary exited ${run.exitCode}: ${run.stderr.trim()}`)
  }
  await writeReport($, state)
  return state
}
