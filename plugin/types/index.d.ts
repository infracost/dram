/** How far the organization takes a practice. */
export type Level = 'monitor' | 'suggest' | 'enforce'

/** A budget or plan limit: what it is, how much is used, and when it resets ("Nov 1", or a time when it's today). */
export type Limit = { kind: string; label: string; percent: number; resetsOn?: string }

/** The latest figures the status, the bands and the summary read. */
export type Snapshot = {
  /** The monthly budget when set ("monthly"), otherwise an organization's spend limit. Absent until a set budget's spend is known. */
  budget?: Limit
  /** The plan's fullest rate-limit window, shown for information only. */
  plan?: Limit
  sessionUsd: number
  /** This month's spend across agents, including this session. Absent until known. */
  monthUsd?: number
  /** This month's usage records with no price, left out of `monthUsd`. */
  unpricedRecords?: number
}

/**
 * From `dram stats`: spend at API price since `since` (the read's month start, in ms), and the session's cost at the read.
 * The catalog and unpriced fields are optional: a Spend stored by an older version lacks them.
 */
export type Spend = {
  usd: number
  since: number
  sessionUsd: number
  unverifiedPacks?: string[]
  /** When the prices were taken, set only when they are stale. */
  pricesFrom?: string
  unpricedRecords?: number
}

/**
 * `dram recommendations --json --summary`: when the last run finished and what it covered.
 * `findings` is empty: the plugin lists recommendations from `dram recommendations --all`.
 */
export type Report = {
  schema_version: number
  finished_at: string
  window: { start: string; end: string }
  sessions: number
  findings: unknown[]
}

/** The saved report, none when no run has saved one, unreadable when the plugin can't read it, or unavailable when dram can't run. */
export type ReportState = { kind: 'saved'; report: Report } | { kind: 'none' } | { kind: 'unreadable' } | { kind: 'unavailable' }

/** Where a recommendation stands: in progress and open ones are the ones to act on. */
export type RecStatus = 'open' | 'in_progress' | 'snoozed' | 'fixed' | 'dismissed'

/** The Recommendations list's filters: todo (open and in progress), then a closed status each. */
export type ListFilter = 'todo' | Extract<RecStatus, 'fixed' | 'snoozed' | 'dismissed'>

/** How an account's last proposal call went. */
export type CallStatus = 'done' | 'unchanged' | 'skipped' | 'failed'

/** What a recommendation saves in a month, each figure with a `basis` that says how it was worked out. */
export type RecSavings = { minutes_per_month?: number; usd_per_month?: string; basis?: string }

/** How many prompts, job runs and command sessions a recommendation cites, the sessions they span, and their spend. */
export type RecEvidence = { count: number; sessions: number; spend_usd?: string }

/** The copy a pack wrote, by slot. A slot it left empty is absent. */
export type RecText = {
  /** The evidence in a line: the count code made, then what was counted. */
  summary?: string
  report?: string
  next_step?: string
  /** The text to send to the agent to make the change. */
  fix_prompt?: string
}

/** One recommendation from `dram recommendations --all --json`, with its status. */
export type Rec = {
  pack_id: string
  /** The version of the pack that produced this item; empty when unknown. */
  pack_version: string
  /** The pattern that produced it, and the item within it when a model proposed several. */
  pattern_id: string
  item_id?: string
  kind: string
  /** The kind as its tag reads: script, skill, config, instructions or model. */
  tag: string
  name: string
  text?: RecText
  /** Absent where the pattern works out no figures. */
  savings?: RecSavings
  evidence?: RecEvidence
  /** The key of the agent account it was proposed for; its label is on the list's `calls`. */
  account_key?: string
  /** The file or setting the change edits, when it edits one that exists. */
  existing?: string
  effect?: string
  status: RecStatus
  /** When the status last changed. */
  at?: string
  /** Whether `restore` can bring it back: it is in progress, or snoozed, fixed or dismissed and the latest refresh still has it. */
  restorable: boolean
  /** When a snoozed item reads as open again; set only while snoozed. */
  snoozed_until?: string
  /** A caution about the pack that proposed it: local, or unverified. */
  pack_note?: string
}

/** How the last proposal call for one account went. */
export type RecCall = {
  /** The account's label, as a person would know it. */
  account_label: string
  at: string
  status: CallStatus
  model?: string
  error?: string
  /** What the person can do about a skipped call, when it waits on them. */
  action?: string
  /** Which budget stopped a skipped call: pace, total, added or off. */
  budget?: 'pace' | 'total' | 'added' | 'off'
  /** What the person is told about a call that failed, or was skipped until they act. */
  problem?: string
  proposed: number
}

/** The recommendations, in-progress first, then open (most valuable first), fixed and dismissed. */
export type RecList = {
  /** When the list was last refreshed, or null before the first refresh. */
  refreshed_at: string | null
  /** Whether the last refresh is too old for its open items to be listed. */
  stale: boolean
  counts: Record<RecStatus, number>
  items: Rec[]
  /** The last proposal call for each account, by its key. */
  calls?: Record<string, RecCall>
  /** The warning lines about the calls: one for each budget that stopped calls, then each other call's problem. */
  problems?: string[]
  /** Lines to show muted, such as the note that a $0 budget makes no new reviews. */
  notes?: string[]
  /** Whether a scheduled review is running now. */
  reviewing?: boolean
  /** Whether that review is the first: none has finished before it. */
  first_review?: boolean
}

/** The recommendations the CLI lists, unreadable when the plugin can't read them, or unavailable when dram can't run. */
export type RecsState = { kind: 'saved'; list: RecList } | { kind: 'unavailable' } | { kind: 'unreadable' }

/**
 * How many open recommendations the person hasn't seen listed, and whether they have seen none before, as after
 * the first review. While that first review is still running, `isReviewing` is set.
 */
export type RecNews = { count: number; isFirst: boolean; isReviewing: boolean }

/** The pane's tabs. */
export type PaneTab = 'summary' | 'recs'

declare module 'claude-code' {
  interface PluginState {
    'dram': {
      snapshot: Snapshot | null
      /** Where the budget band shows again after "Remind me at…", in percent; null for its threshold. */
      budgetRemindAt: number | null
      isBudgetDismissed: boolean
      /** The text of a prompt an enforced budget held back, kept as a draft. */
      held: string | null
      spend: Spend | null
      /** True when the last `dram stats` failed, so a set budget can't be measured. */
      isSpendFailed: boolean
      /** True when the last `dram stats` failed because it has no prices at all: none cached and none fetched. */
      isSpendUnpriced: boolean
      report: ReportState | null
      recs: RecsState | null
      paneTab: PaneTab
      /** When the running `dram recommendations refresh` started, in ms, or null when none runs. */
      recsRefreshStartedAt: number | null
      /** The recommendation whose fix waits on "replace" because the prompt box holds a draft. */
      replacing: string | null
      /** The recommendation whose card the Recommendations tab shows, by its ref; null for the first. */
      selectedRec: string | null
      /** Which of the Recommendations list's filters are on: todo by default, the closed ones off. */
      listFilters: Record<ListFilter, boolean>
      /** The open recommendation the latest prompt looks related to, shown above the prompt until the next one. */
      hint: Rec | null
      /** The open recommendations the person hasn't had listed in front of them yet. */
      recNews: RecNews
    }
  }
}
