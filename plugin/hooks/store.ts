import { atom, read, update } from 'claude-code'
import type { EngineInterface } from 'claude-code'

import type { ListFilter, PaneTab, Rec, RecNews, RecsState, ReportState, Snapshot, Spend } from '../types'
import { isRefreshRunning } from './state'

// Every value the plugin keeps lives here: the engine reads and writes an atom through the one const
// that made it, so a value one module writes is the one another reads.

const snapshot = atom({ plugin: 'dram', key: 'snapshot' } as const, null)
const budgetRemindAt = atom({ plugin: 'dram', key: 'budgetRemindAt' } as const, null)
const isBudgetDismissed = atom({ plugin: 'dram', key: 'isBudgetDismissed' } as const, false)
const held = atom({ plugin: 'dram', key: 'held' } as const, null)
const spend = atom({ plugin: 'dram', key: 'spend' } as const, null)
const isSpendFailed = atom({ plugin: 'dram', key: 'isSpendFailed' } as const, false)
const isSpendUnpriced = atom({ plugin: 'dram', key: 'isSpendUnpriced' } as const, false)
const report = atom({ plugin: 'dram', key: 'report' } as const, null)
const recs = atom({ plugin: 'dram', key: 'recs' } as const, null)
const paneTab = atom({ plugin: 'dram', key: 'paneTab' } as const, 'summary')
const recsRefreshStartedAt = atom({ plugin: 'dram', key: 'recsRefreshStartedAt' } as const, null)
const replacing = atom({ plugin: 'dram', key: 'replacing' } as const, null)
const selectedRec = atom({ plugin: 'dram', key: 'selectedRec' } as const, null)
/** The list's filters as the pane opens: todo only. */
const TODO_ONLY = { todo: true, fixed: false, snoozed: false, dismissed: false } as const
const listFilters = atom({ plugin: 'dram', key: 'listFilters' } as const, TODO_ONLY)
const hint = atom({ plugin: 'dram', key: 'hint' } as const, null)
const recNews = atom({ plugin: 'dram', key: 'recNews' } as const, { count: 0, isFirst: false, isReviewing: false })

export function readSnapshot($: EngineInterface) {
  return read($, snapshot)
}
export function writeSnapshot($: EngineInterface, value: Snapshot) {
  return update($, snapshot, () => value)
}

export function readBudgetRemindAt($: EngineInterface) {
  return read($, budgetRemindAt)
}
export function writeBudgetRemindAt($: EngineInterface, value: number | null) {
  return update($, budgetRemindAt, () => value)
}
export function readIsBudgetDismissed($: EngineInterface) {
  return read($, isBudgetDismissed)
}
export function writeIsBudgetDismissed($: EngineInterface, value: boolean) {
  return update($, isBudgetDismissed, () => value)
}

export function readHeld($: EngineInterface) {
  return read($, held)
}
export function writeHeld($: EngineInterface, value: string | null) {
  return update($, held, () => value)
}

export function readSpend($: EngineInterface) {
  return read($, spend)
}
export function readIsSpendFailed($: EngineInterface) {
  return read($, isSpendFailed)
}
/**
 * A spend, or null for a failed read, which keeps the last reading and notes the failure. Within a
 * month spend only grows, so a reading from earlier in the month can only be lower than the spend now:
 * a budget it already puts at 100% is used up, and breaking the read doesn't release a held prompt.
 */
export async function writeSpend($: EngineInterface, value: Spend | null, isUnpriced: boolean) {
  if (value) await update($, spend, () => value)
  await update($, isSpendFailed, () => value === null)
  await update($, isSpendUnpriced, () => value === null && isUnpriced)
}
export function readIsSpendUnpriced($: EngineInterface) {
  return read($, isSpendUnpriced)
}

export function readReport($: EngineInterface) {
  return read($, report)
}
export function writeReport($: EngineInterface, value: ReportState) {
  return update($, report, () => value)
}

export function readRecs($: EngineInterface) {
  return read($, recs)
}
export function writeRecs($: EngineInterface, value: RecsState) {
  return update($, recs, () => value)
}

export function readPaneTab($: EngineInterface) {
  return read($, paneTab)
}
export function writePaneTab($: EngineInterface, value: PaneTab) {
  return update($, paneTab, () => value)
}

/**
 * Whether a recommendations refresh is running. The start time is kept rather than a flag, so a refresh
 * that a module reload cut off stops counting once it is older than any refresh runs.
 */
export async function readIsRecsRefreshing($: EngineInterface, now: number) {
  return isRefreshRunning(await read($, recsRefreshStartedAt), now)
}
/** Marks a refresh started at `now` and returns true, or returns false when one is already running. */
export async function startRecsRefresh($: EngineInterface, now: number) {
  let isStarted = false
  await update($, recsRefreshStartedAt, startedAt => {
    isStarted = !isRefreshRunning(startedAt, now)
    return isStarted ? now : startedAt
  })
  return isStarted
}
/** Ends the refresh that started at `startedAt`; a newer one keeps running. */
export function endRecsRefresh($: EngineInterface, startedAt: number) {
  return update($, recsRefreshStartedAt, current => (current === startedAt ? null : current))
}

export function readReplacing($: EngineInterface) {
  return read($, replacing)
}
export function writeReplacing($: EngineInterface, recId: string | null) {
  return update($, replacing, () => recId)
}

export function readHint($: EngineInterface) {
  return read($, hint)
}
export function writeHint($: EngineInterface, value: Rec | null) {
  return update($, hint, () => value)
}

export function readSelectedRec($: EngineInterface) {
  return read($, selectedRec)
}
export function writeSelectedRec($: EngineInterface, ref: string | null) {
  return update($, selectedRec, () => ref)
}

export function readListFilters($: EngineInterface) {
  return read($, listFilters)
}
export function toggleListFilter($: EngineInterface, filter: ListFilter) {
  return update($, listFilters, filters => ({ ...filters, [filter]: !filters[filter] }))
}
export function resetListFilters($: EngineInterface) {
  return update($, listFilters, () => ({ ...TODO_ONLY }))
}

export function readRecNews($: EngineInterface) {
  return read($, recNews)
}
export function writeRecNews($: EngineInterface, value: RecNews) {
  return update($, recNews, () => value)
}
