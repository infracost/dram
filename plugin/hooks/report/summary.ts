import type { RecsState, Report, ReportState, Snapshot } from '../../types'
import { policySentence } from '../budget'
import { checked } from '../reader/report'
import type { Settings } from '../state'
import { dayOf, dollars, limitText, units } from '../text'
import { savingsLine, topRecs } from './recs'

export const NOT_MEASURED = "Your monthly budget isn't measured: dram stats failed, so this month's spend is unknown."
export const LAST_READING = "dram stats failed, so your monthly budget goes by this month's last reading of your spend."
export const UNAVAILABLE = "dram couldn't be run, so there's no report or month's spend. Install it, or set the \"dram command\" option to its absolute path."
export const UNREADABLE = "This dram is older than the plugin, or its saved report can't be read. Update dram."
export const NO_REPORT = 'No saved report yet. Run dram run, or turn on the background run with dram schedule on.'

/** How old a run is before the summary names its date, so a stale one doesn't pass for today's. */
const STALE_MS = 24 * 60 * 60 * 1000

/** What the pane and the agent's tool say about the last saved run, worked out once. */
export function summaryOf(r: Report, now: Date) {
  const period = `${dayOf(r.window.start)} – ${dayOf(r.window.end)}`
  const covered = `${period} · ${units(r.sessions, 'session')}`
  const isStale = r.finished_at && now.getTime() - new Date(r.finished_at).getTime() > STALE_MS
  return {
    period,
    sessions: r.sessions,
    header: isStale ? `${covered} · run from ${dayOf(r.finished_at)}` : covered,
  }
}

export type Summary = ReturnType<typeof summaryOf>

/** The message for a state with no saved run to show. */
export const stateText = (kind: Exclude<ReportState['kind'], 'saved'>) => ({ unavailable: UNAVAILABLE, unreadable: UNREADABLE, none: NO_REPORT })[kind]

/** What a set monthly budget whose last spend read failed goes by, or null when the read worked. */
export function spendFailedText(latest: Snapshot, isSpendFailed: boolean, settings: Settings): string | null {
  if (settings.monthlyBudgetUsd === null || !isSpendFailed) return null
  return latest.monthUsd !== undefined ? LAST_READING : NOT_MEASURED
}

/** The summary the agent's tool returns: the pane's facts as plain sentences. */
export function summaryText(latest: Snapshot, saved: ReportState, recs: RecsState | null, isSpendFailed: boolean, settings: Settings, now: Date): string {
  const state = checked(saved) ?? { kind: 'unreadable' }
  const parts: string[] = []
  if (latest.budget) parts.push(`${limitText(latest.budget)}. ${policySentence(settings, latest.budget.kind === 'monthly')}`)
  if (latest.plan) parts.push(`${limitText(latest.plan)}.`)
  if (latest.monthUsd !== undefined) {
    parts.push(`This month so far, ${dollars(latest.monthUsd)} at API price across your agents, this session included: what the usage would cost at published rates, not a bill.`)
  } else {
    parts.push(`This session so far, ${dollars(latest.sessionUsd)}.`)
  }
  const failed = spendFailedText(latest, isSpendFailed, settings)
  if (failed) parts.push(failed)
  if (state.kind !== 'saved') return [...parts, stateText(state.kind)].join(' ')
  const s = summaryOf(state.report, now)
  parts.push(`The last run covered ${s.period}, ${units(s.sessions, 'session')}.`)
  const top = recs?.kind === 'saved' ? topRecs(recs.list) : []
  if (top.length > 0) parts.push(`Top recommendations: ${top.map(rec => `${rec.name} (${savingsLine(rec)})`).join('; ')}.`)
  return parts.join(' ')
}
