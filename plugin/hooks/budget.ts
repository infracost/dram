import type { SessionUsage } from 'claude-code'

import type { Limit, Snapshot, Spend } from '../types'
import type { Settings } from './state'
import { dollars, resetLabel, shortDate } from './text'

/** The session's figures now and when the turn began. */
export type Figures = {
  usage: SessionUsage
  before: SessionUsage | null
  /** This month's spend at API price, less the session's cost at the read. Null if unknown or read in an earlier month. */
  spentBefore: number | null
  /** The packs loaded from a source that is neither built in nor allowed. */
  unverifiedPacks: string[]
  /** Whether `dram stats` failed, so a set budget goes by this month's last reading, if any. */
  isSpendFailed: boolean
  /** Whether `dram stats` failed because it has no prices at all. */
  isSpendUnpriced?: boolean
  /** From the spend read: when its prices were taken, whether they are old, and the records left unpriced. */
  catalogTakenAt?: string
  catalogStale?: boolean
  unpricedRecords?: number
}

export const sessionUsdOf = (usage: SessionUsage | null) => usage?.cost?.usd ?? 0
export const contextTokensOf = (usage: SessionUsage) => usage.context.tokens ?? 0

/** The first moment of the month `offset` months from now's. */
export const monthStart = (now: Date, offset = 0) => new Date(now.getFullYear(), now.getMonth() + offset, 1)

/**
 * Takes off the session's cost at the read, so adding its current cost counts only later spend and
 * a session open across a month isn't charged its earlier spend. A read from an earlier month is unknown.
 */
export const spentBeforeOf = (spent: Spend | null, now: Date) =>
  spent?.since === monthStart(now).getTime() ? spent.usd - spent.sessionUsd : null

/** "lasts the month" when this month's pace leaves money over, otherwise the day it runs out. */
export function monthlyRunway(spent: number, budget: number, now: Date): string {
  const day = now.getDate()
  const daysInMonth = new Date(monthStart(now, 1).getTime() - 1).getDate()
  const perDay = spent / day
  if (spent >= budget) return `${dollars(budget)}, used up`
  if (perDay === 0) return `${dollars(spent)} of ${dollars(budget)}`
  const daysLeft = (budget - spent) / perDay
  if (day + daysLeft >= daysInMonth) return `${dollars(spent)} of ${dollars(budget)}, lasts the month`
  const runsOut = new Date(now.getFullYear(), now.getMonth(), day + Math.floor(daysLeft))
  return `${dollars(spent)} of ${dollars(budget)}, runs out ~${shortDate(runsOut)}`
}

const PLAN_LIMITS: Record<string, string> = { five_hour: '5-hour plan', seven_day: 'Weekly plan' }

const limitOf = (label: string, window: SessionUsage['rateLimits'][number], now: Date): Limit => ({
  kind: window.kind,
  label,
  percent: window.percentUsed,
  ...(window.resetsAt ? { resetsOn: resetLabel(new Date(window.resetsAt), now) } : {}),
})

/** The monthly budget when set (none until this month's spend is known), otherwise the organization's spend limit. Never a plan limit. */
function budgetOf({ usage, spentBefore }: Figures, settings: Settings, now: Date): Limit | undefined {
  if (settings.monthlyBudgetUsd !== null) {
    if (spentBefore === null) return undefined
    return {
      kind: 'monthly',
      label: `Monthly budget ${dollars(settings.monthlyBudgetUsd)}`,
      percent: ((spentBefore + sessionUsdOf(usage)) / settings.monthlyBudgetUsd) * 100,
      resetsOn: resetLabel(monthStart(now, 1), now),
    }
  }
  const limit = usage.rateLimits.find(window => window.kind === 'spend_limit')
  return limit ? limitOf('Organization spend limit', limit, now) : undefined
}

/** The plan's fullest window, shown for information. */
function planOf(usage: SessionUsage, now: Date): Limit | undefined {
  const [fullest] = usage.rateLimits.filter(window => PLAN_LIMITS[window.kind]).sort((a, b) => b.percentUsed - a.percentUsed)
  return fullest ? limitOf(PLAN_LIMITS[fullest.kind]!, fullest, now) : undefined
}

export function snapshotOf(figures: Figures, settings: Settings, now: Date): Snapshot {
  const budget = budgetOf(figures, settings, now)
  const plan = planOf(figures.usage, now)
  const sessionUsd = sessionUsdOf(figures.usage)
  return {
    ...(budget ? { budget } : {}),
    ...(plan ? { plan } : {}),
    sessionUsd,
    ...(figures.spentBefore !== null ? { monthUsd: figures.spentBefore + sessionUsd } : {}),
    ...(figures.unpricedRecords ? { unpricedRecords: figures.unpricedRecords } : {}),
  }
}

/** What the policy does at the budget's thresholds. Only a monthly budget holds prompts; a spend limit is enforced where it's set. */
export function policySentence(settings: Settings, isMonthly: boolean): string {
  if (settings.budgetLevel === 'enforce' && isMonthly) {
    const unless = settings.fallbackModel ? ` unless they're on ${settings.fallbackModel}` : ''
    return `Warns at ${settings.budgetWarnPercent}% and holds new prompts at 100%${unless}; ${settings.budgetOwner} grants exceptions.`
  }
  if (settings.budgetLevel !== 'monitor') return `Warns at ${settings.budgetWarnPercent}%.`
  return 'No warnings, only the status.'
}
