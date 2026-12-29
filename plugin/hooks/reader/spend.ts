import type { EngineInterface } from 'claude-code'

import type { Spend } from '../../types'
import { monthStart, sessionUsdOf } from '../budget'
import { SPEND_FRESH_MS, STATS_TIMEOUT_MS, type Settings } from '../state'
import { writeSpend } from '../store'
import { runCli } from './cli'

/** The fields of `dram stats --json` the plugin reads. */
type StatsOutput = {
  high_usd: string
  unpriced_records?: number
  catalog_unavailable?: boolean
  catalog?: { taken_at: string | null; stale: boolean }
  unverified_packs?: string[]
}

/**
 * Reads this month's spend from `dram stats` at the high estimate, with the session's cost at
 * the read. Stats stops at the session's reading, so spend during a slow read isn't counted twice. A
 * failed read, or one with no prices to measure by, is never $0: the budget goes by this month's last
 * reading, or isn't measured when there is none.
 */
export async function loadSpend($: EngineInterface, settings: Settings): Promise<Spend | null> {
  const now = new Date(await $.clock.now())
  const since = monthStart(now)
  const sessionUsd = sessionUsdOf(await $.session.usage())
  let spent: Spend | null = null
  let isUnpriced = false
  try {
    const run = await runCli($, settings, ['stats', '--since', since.toISOString(), '--until', now.toISOString()], { timeoutMs: STATS_TIMEOUT_MS })
    if (!run) {
      // runCli has logged why.
      await writeSpend($, null, false)
      return null
    }
    const out = run.exitCode === 0 ? (JSON.parse(run.stdout) as StatsOutput) : null
    if (out?.catalog_unavailable) {
      isUnpriced = true
      throw new Error('no prices cached and the price catalog could not be reached')
    }
    const usd = out ? Number(out.high_usd) : NaN
    if (!Number.isFinite(usd)) throw new Error(`exit ${run.exitCode}: ${run.stderr.trim()}`)
    spent = {
      usd,
      since: since.getTime(),
      sessionUsd,
      unverifiedPacks: out?.unverified_packs ?? [],
      ...(out?.catalog?.stale && out.catalog.taken_at ? { pricesFrom: out.catalog.taken_at } : {}),
      unpricedRecords: out?.unpriced_records ?? 0,
    }
  } catch (error) {
    $.ui.log(`dram stats gave no spend: ${String(error)}`)
  }
  await writeSpend($, spent, isUnpriced)
  return spent
}

/** The background read of the month's spend: at most one at a time, and none while this month's last one is fresh. */
export type SpendReads = { reading: Promise<Spend | null> | null; readAt: number; readMonth: number }

export const newSpendReads = (): SpendReads => ({ reading: null, readAt: 0, readMonth: -1 })

/** Whether a new read is due, marking it started when it is. */
export function isSpendReadDue(reads: SpendReads, now: Date): boolean {
  if (reads.reading || (now.getTime() - reads.readAt <= SPEND_FRESH_MS && now.getMonth() === reads.readMonth)) return false
  reads.readAt = now.getTime()
  reads.readMonth = now.getMonth()
  return true
}
