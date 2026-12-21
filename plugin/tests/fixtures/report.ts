import type { SessionUsage } from 'claude-code'

export const OCT_26 = new Date(2026, 9, 26, 12).getTime()

export const usageAt = (tokens: number, usd = 4.2, weekly?: number): SessionUsage => ({
  startedAt: 0,
  context: { tokens, window: 200000, percent: Math.round((tokens / 200000) * 100) },
  rateLimits: weekly === undefined ? [] : [{ kind: 'seven_day', percentUsed: weekly, resetsAt: new Date(2026, 10, 3).toISOString() }],
  cost: { usd },
})

/** A fake `recommendations --json --summary`: the last saved run's period and sessions. */
export const REPORT = {
  schema_version: 9,
  finished_at: '2026-10-26T09:05:00+00:00',
  window: { start: '2026-10-19T09:00:00+00:00', end: '2026-10-26T09:00:00+00:00' },
  sessions: 42,
  packs: [],
  findings: [],
}

export const SPEND = { high_usd: '300.5' }

export const HELD = { drop: "Held by your team's budget policy. Your prompt is kept as a draft." }

export const rec = (id: string, name: string, extra: object = {}) => ({
  pack_id: 'infracost/recommend',
  pack_version: '0.1.0',
  pattern_id: 'infracost/recommend',
  item_id: id,
  kind: 'new-skill',
  tag: 'skill',
  name,
  text: { report: `${name} problem.`, next_step: `${name} change.`, fix_prompt: `Fix ${name}.` },
  savings: { minutes_per_month: 45, usd_per_month: '12', basis: 'two sessions a week' },
  evidence: { count: 3, sessions: 2 },
  status: 'open',
  restorable: false,
  ...extra,
})

/** A recommendation from an older CLI that sends no `key` at all. */
export const recWithout = (key: 'pack_id' | 'pack_version', id: string, name: string, extra: object = {}) => {
  const item: Record<string, unknown> = rec(id, name, extra)
  delete item[key]
  return item
}

/** A fake `recommendations --all` list: one in progress, four open, one fixed the latest refresh still has and one dismissed it no longer has. */
export const RECS = () => ({
  refreshed_at: '2026-10-26T06:00:00+00:00',
  stale: false,
  counts: { in_progress: 1, open: 4, snoozed: 0, fixed: 1, dismissed: 1 },
  items: [
    rec('r-wip', 'Check CI before pushing', { status: 'in_progress' }),
    rec('r-pr', 'Write PR descriptions with a skill', {
      text: { summary: '6 prompts that paste a PR body', report: 'Write PR descriptions with a skill problem.', next_step: 'Write PR descriptions with a skill change.', fix_prompt: 'Fix Write PR descriptions with a skill.' },
    }),
    rec('r-ctx', 'Start fresh sessions after a break', { savings: { minutes_per_month: 300, usd_per_month: '48.40', basis: 'a break a day' } }),
    rec('r-model', 'Use a mid-tier model for bug fixes', { kind: 'model', tag: 'model', savings: { usd_per_month: '9.5', basis: 'six tasks' }, pack_id: 'acme/x', pack_version: '2.3.0', pack_note: 'Proposed by acme/x, an unverified pack from github.com/acme/x' }),
    rec('r-none', 'Name tickets in prompts', { savings: { minutes_per_month: 20, basis: 'Too small to show a figure.' } }),
    rec('r-fixed', 'Pin the lint command', { status: 'fixed', restorable: true }),
    rec('r-no', 'Rename the repo', { status: 'dismissed' }),
  ],
  calls: {},
})
