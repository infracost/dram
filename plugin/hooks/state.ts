import type { EngineInterface, PluginOptions } from 'claude-code'

import type { Level } from '../types'

const PLUGIN = 'dram'

export const COMMAND = 'dram'
const TOOL_NAME = 'usage_summary'
export const TOOL = { name: TOOL_NAME, id: `mcp__${PLUGIN}__${TOOL_NAME}` }
export const SUMMARY_PANE = 'summary'
export const SUMMARY_TITLE = 'Your AI summary'

/** How long a read of this month's spend stands before a prompt reads it again. */
export const SPEND_FRESH_MS = 15 * 60 * 1000
/** `dram stats` reads the month's history, which can take minutes. */
export const STATS_TIMEOUT_MS = 5 * 60 * 1000
/** Past this, a recommendations refresh still marked running is taken to have been cut off, as by a module reload. */
export const REFRESH_STALE_MS = 2 * 60 * 60 * 1000

/** Whether a refresh that started at `startedAt` (ms, or null for none) counts as running at `now`. */
export const isRefreshRunning = (startedAt: number | null, now: number) => startedAt !== null && now - startedAt < REFRESH_STALE_MS
/** How long an enforced budget's first prompt waits for the month's spend. */
export const ENFORCE_WAIT_MS = 10 * 1000
/** When a held prompt goes back into the composer, after the engine has cleared it. */
export const REFILL_DELAY_MS = 50
/** How long a prompt's recommendation match may run before it is killed. */
export const HINT_TIMEOUT_MS = 5 * 1000
/** How often the recommendations are read again while the first review runs, so the status says when it ends. */
export const REVIEW_POLL_MS = 30 * 1000
/** How many turns' statuses are kept for redraws. */
export const KEPT_NOTES = 200

export type Settings = {
  monthlyBudgetUsd: number | null
  budgetWarnPercent: number
  budgetLevel: Level
  budgetOwner: string
  /** The model a held prompt can still be sent on past the budget, or null for none. */
  fallbackModel: string | null
  /** An https or mailto link to ask for an exception, or null. */
  exceptionUrl: string | null
  hintLevel: 'suggest' | 'off'
  /** The configured dram command, or null to use the bundled copy or PATH. */
  cli: string | null
}

/** Runs work nothing waits on, logging a failure. The log can fail too once the session has ended. */
export function background($: EngineInterface, what: string, work: () => Promise<unknown>) {
  void work().catch(error => {
    try {
      $.ui.log(`${what} failed: ${String(error)}`)
    } catch {
      // The session ended.
    }
  })
}

export const isWindowsPath = (path: string) => /^[A-Za-z]:[\\/]/.test(path) || path.startsWith('\\\\')

/** A name on PATH or an absolute path; a relative path would resolve inside whichever repo the session is in. */
const cliFrom = (value: unknown) =>
  typeof value === 'string' && (/^[\w.-]+$/.test(value) || value.startsWith('/') || isWindowsPath(value)) ? value : null

/** plugin.json fills each option's default and drops a value outside its options, so only types are checked here. */
export function settingsFrom(options: PluginOptions): Settings {
  const text = (key: string) => String(options[key] ?? '')
  const number = (key: string) => (typeof options[key] === 'number' ? options[key] : null)
  const fallback = text('budget_fallback_model')
  const url = text('budget_exception_url')
  return {
    monthlyBudgetUsd: number('monthly_budget_usd'),
    budgetWarnPercent: number('budget_warn_percent')!,
    budgetLevel: text('budget_level') as Level,
    budgetOwner: text('budget_owner'),
    fallbackModel: fallback !== 'none' && /^[\w.\[\]-]+$/.test(fallback) ? fallback : null,
    exceptionUrl: /^(https:\/\/|mailto:)\S+$/.test(url) ? url : null,
    hintLevel: text('hint_level') === 'off' ? 'off' : 'suggest',
    cli: cliFrom(options.dram_path),
  }
}
