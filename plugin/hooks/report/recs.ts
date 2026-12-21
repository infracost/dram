import type { CallStatus, Rec, RecList, RecsState, RecStatus } from '../../types'
import { shortDate } from '../text'

/** The recommendation statuses, by name. */
export const REC_STATUS = { open: 'open', inProgress: 'in_progress', snoozed: 'snoozed', fixed: 'fixed', dismissed: 'dismissed' } as const satisfies Record<string, RecStatus>

/** The proposal call statuses, by name. */
export const CALL_STATUS = { done: 'done', unchanged: 'unchanged', skipped: 'skipped', failed: 'failed' } as const satisfies Record<string, CallStatus>

export const RECS_UNAVAILABLE = "dram couldn't be run, so there are no recommendations. Install it, or set the \"dram command\" option to its absolute path."
export const RECS_UNREADABLE = "The recommendations can't be read by this plugin. Update dram."
export const RECS_READING = 'Reading your recommendations…'
export const ALL_CALLS_FAILED = "Every account's last refresh failed or was skipped."

/** The open and in-progress recommendations, in the order the CLI lists them: in progress first, then most valuable. */
export const activeRecs = (list: RecList) => list.items.filter(rec => rec.status === REC_STATUS.inProgress || rec.status === REC_STATUS.open)

/** The recommendations the summary names. */
export const topRecs = (list: RecList) => activeRecs(list).slice(0, 3)

/** "pack infracost/recommend@0.1.0", the pack that produced an item, without the version when it is unknown. Null without an ID. */
export function packLabel(rec: Rec): string | null {
  if (!rec.pack_id) return null
  return rec.pack_version ? `pack ${rec.pack_id}@${rec.pack_version}` : `pack ${rec.pack_id}`
}

const grouped = (value: number) => value.toLocaleString('en-US')

/** Minutes under two hours as they are, else whole hours, as the CLI writes them. */
const timeText = (minutes: number) => (minutes < 120 ? `${minutes} min` : `${grouped(Math.floor((minutes + 30) / 60))}h`)

/** A decimal amount as the CLI writes it: to the cent under $1, else whole dollars. Null when it isn't a number. */
function dollarsText(usd: string): string | null {
  if (!/^\d+(\.\d+)?$/.test(usd)) return null
  const value = Number(usd)
  return value < 1 ? `$${value.toFixed(2)}` : `$${grouped(Math.round(value))}`
}

/** A saving's time and cost figures, each null when it has no figure. */
export function savingsFigures(rec: Rec): { time: string | null; cost: string | null } {
  const { minutes_per_month: minutes, usd_per_month: usd } = rec.savings ?? {}
  return {
    time: typeof minutes === 'number' ? timeText(minutes) : null,
    cost: typeof usd === 'string' ? dollarsText(usd) : null,
  }
}

/** A saving as one line, "time 40 min/mo · cost $12/mo", a missing figure "-". */
export function savingsLine(rec: Rec): string {
  const { time, cost } = savingsFigures(rec)
  return `time ${time ? `${time}/mo` : '-'} · cost ${cost ? `${cost}/mo` : '-'}`
}

/** A saving as the Recommendations tab's two rows say it, "7h per month" and "$200 per month", a missing figure "-". */
export function savingsRows(rec: Rec): { time: string; cost: string } {
  const { time, cost } = savingsFigures(rec)
  const perMonth = (figure: string | null) => (figure ? `${figure} per month` : '-')
  return { time: perMonth(time), cost: perMonth(cost) }
}

/** "back in 3d", when a snoozed item returns: whole days rounded up, at least one, as the CLI's `text.BackIn` counts; empty for a time that doesn't parse. */
export function backIn(iso: string, now: Date): string {
  const day = 24 * 60 * 60 * 1000
  const days = Math.ceil((new Date(iso).getTime() - now.getTime()) / day)
  return Number.isFinite(days) ? `back in ${Math.max(1, days)}d` : ''
}

/** "6h ago", how long before now a refresh was, in the largest whole unit, or "just now" under a minute, as the CLI writes it. */
export function ago(iso: string, now: Date): string {
  const minutes = Math.max(0, Math.floor((now.getTime() - new Date(iso).getTime()) / 60000))
  if (minutes < 1) return 'just now'
  if (minutes < 60) return `${minutes}m ago`
  if (minutes < 48 * 60) return `${Math.floor(minutes / 60)}h ago`
  return `${Math.floor(minutes / 1440)}d ago`
}

/**
 * The warning lines about the last refresh's proposal calls: one for each budget that stopped calls, then each
 * failed call's own line; the CLI writes them. An older CLI sends no `problems`, so each call's problem is used,
 * without exact repeats.
 */
export function callProblems(list: RecList): { key: string; text: string }[] {
  const texts = Array.isArray(list.problems)
    ? list.problems
    : Object.keys(list.calls ?? {})
        .sort()
        .flatMap(key => list.calls![key]!.problem ?? [])
  return [...new Set(texts)].filter(Boolean).map((text, i) => ({ key: `${i}:${text}`, text }))
}

/** True when every account's last call failed or was skipped, apart from calls a $0 budget stopped on purpose. */
export function isEveryCallUnsuccessful(list: RecList): boolean {
  const calls = Object.values(list.calls ?? {}).filter(call => call.budget !== 'off')
  return calls.length > 0 && calls.every(call => call.status === CALL_STATUS.failed || call.status === CALL_STATUS.skipped)
}

/** "Oct 26 06:00", the plugin's own date order, which the CLI's "26 Oct, 06:00" does not share. */
const dayAndTime = (iso: string) => {
  const when = new Date(iso)
  return `${shortDate(when)} ${when.toLocaleTimeString('en-US', { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })}`
}

/**
 * The text shown in place of an empty list, as the CLI words it, or null when there is something to act on
 * or every call failed. `howToRefresh` names how to refresh from where it is shown.
 */
export function emptyRecsText(state: RecsState | null, howToRefresh: string): string | null {
  if (!state) return RECS_READING
  if (state.kind === 'unavailable') return RECS_UNAVAILABLE
  if (state.kind === 'unreadable') return RECS_UNREADABLE
  const { list } = state
  if (activeRecs(list).length > 0) return null
  if (!list.refreshed_at) return `No recommendations yet. ${howToRefresh} reads your last two weeks and finds some.`
  if (list.stale) return `The last refresh was on ${shortDate(new Date(list.refreshed_at))}. ${howToRefresh} finds what applies now.`
  const hasCalled = Object.values(list.calls ?? {}).some(call => call.status === CALL_STATUS.done || call.status === CALL_STATUS.unchanged)
  return hasCalled ? `Nothing to change from your history to ${dayAndTime(list.refreshed_at)}.` : null
}
