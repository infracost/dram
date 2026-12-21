import type { EngineInterface, SessionUsage } from 'claude-code'

import type { Snapshot, Spend } from '../types'
import { contextTokensOf, monthlyRunway, sessionUsdOf, snapshotOf, spentBeforeOf, type Figures } from './budget'
import { KEPT_NOTES, type Settings } from './state'
import { readIsSpendFailed, readIsSpendUnpriced, readSpend, writeBudgetRemindAt, writeIsBudgetDismissed, writeSnapshot } from './store'
import { dayOf, dollars, thousands, units } from './text'

/** One part of a status: a figure, and whether it is past its threshold. */
export type StatusPart = { text: string; isWarning?: boolean }

/** What one turn's status says, kept per answer so earlier answers keep their own figures. */
export type TurnNote = {
  /** The status's parts, in order. Only a part with something to say is a warning; the rest draw dim. */
  parts: StatusPart[]
  /** What this answer's status said was new when its Show was pressed, so the line stays as it was. */
  shownNews?: string
}

/**
 * The budget's level with this turn's movement, then the context: two parts, each joined inside by commas. A set budget whose spend failed goes
 * by this month's last reading and says so, or says it isn't measured when there is none. With no budget it shows the plan's fullest window, else the month's spend, or the
 * session's when that isn't known.
 */
function noteFor(figures: Figures, { budget, plan, sessionUsd: session }: Snapshot, settings: Settings, now: Date): Pick<TurnNote, 'parts'> {
  const { usage, before, spentBefore } = figures
  const spend: string[] = []
  const turn = `this turn ${dollars(session - sessionUsdOf(before))}`
  // A window's movement this turn, against the same window when the turn began.
  const moved = (kind: string, percent: number) => {
    const earlier = before?.rateLimits.find(window => window.kind === kind)
    const points = earlier ? Math.round(percent - earlier.percentUsed) : 0
    return points >= 1 ? [`+${points}% this turn`] : []
  }
  // Whether a figure shown is priced from the catalog, so its age matters.
  let isCatalogPriced = false
  const cause = figures.isSpendUnpriced ? 'no prices cached yet' : 'dram stats failed'
  if (settings.monthlyBudgetUsd !== null && spentBefore !== null) {
    const lastReading = figures.isSpendFailed ? [`last reading (${cause})`] : []
    const unpriced = figures.unpricedRecords ? [`${units(figures.unpricedRecords, 'record')} unpriced`] : []
    spend.push(`Budget ${monthlyRunway(spentBefore + session, settings.monthlyBudgetUsd, now)}`, ...lastReading, turn, ...unpriced)
    isCatalogPriced = true
  } else if (settings.monthlyBudgetUsd !== null && figures.isSpendFailed) {
    spend.push(`Budget not measured (${cause}), this session ${dollars(session)}`, turn)
  } else if (budget) {
    spend.push(`Spend limit ${Math.round(budget.percent)}% used`, ...moved(budget.kind, budget.percent))
  } else if (plan) {
    spend.push(`${plan.label} ${Math.round(plan.percent)}% used`, ...moved(plan.kind, plan.percent))
  } else if (spentBefore === null) {
    spend.push(`This session ${dollars(session)}`, turn)
  } else {
    spend.push(`This month ${dollars(spentBefore + session)}`, turn)
    isCatalogPriced = true
  }
  if (isCatalogPriced && figures.pricesFrom) {
    // The year only when it isn't this year's, so last year's prices don't read as recent.
    const from = new Date(figures.pricesFrom)
    spend.push(`prices from ${dayOf(figures.pricesFrom)}${from.getFullYear() === now.getFullYear() ? '' : ` ${from.getFullYear()}`}`)
  }
  // The budget and this turn's movement are one part, joined by commas, and it alone warns: the context stays dim beside it.
  const parts: StatusPart[] = [{ text: spend.join(', '), isWarning: (budget?.percent ?? 0) >= settings.budgetWarnPercent }]
  parts.push({ text: `context ${thousands(contextTokensOf(usage))}` })
  // Only when one is loaded: most people have no added packs, and a standing
  // indicator for them would be noise.
  const unverified = figures.unverifiedPacks
  if (unverified.length > 0) parts.push({ text: unverified.length === 1 ? `${unverified[0]} unverified` : `${unverified.length} unverified packs` })
  return { parts }
}

/**
 * Takes the latest figures: rewrites the turn's status, stores what the bands read, and clears a band's
 * snooze or dismissal once its figure drops back below the threshold. The spend is read after the usage,
 * so a spend that arrives meanwhile is the one stored. `spent` is a read's own result, for a hook that
 * may not yet see what the read wrote.
 */
export async function refresh($: EngineInterface, note: TurnNote | null, before: SessionUsage | null, settings: Settings, spent?: Spend | null) {
  const usage = await $.session.usage()
  const now = new Date(await $.clock.now())
  const known = spent ?? (await readSpend($))
  const isFailed = spent === undefined ? await readIsSpendFailed($) : spent === null
  const spentBefore = spentBeforeOf(known, now)
  const figures: Figures = {
    usage,
    before,
    spentBefore,
    unverifiedPacks: known?.unverifiedPacks ?? [],
    isSpendFailed: isFailed,
    isSpendUnpriced: isFailed && (await readIsSpendUnpriced($)),
    // Only facts about a reading this month: an older one's prices aren't behind any figure shown.
    ...(spentBefore !== null ? { pricesFrom: known?.pricesFrom, unpricedRecords: known?.unpricedRecords } : {}),
  }
  const latest = snapshotOf(figures, settings, now)
  await writeSnapshot($, latest)
  if (note) Object.assign(note, noteFor(figures, latest, settings, now))
  if (latest.budget && latest.budget.percent < settings.budgetWarnPercent) {
    await writeBudgetRemindAt($, null)
    await writeIsBudgetDismissed($, false)
  }
  return latest
}

/** Adds to a map or set, dropping the oldest entries past KEPT_NOTES. */
function remember<K>(kept: Map<K, unknown> | Set<K>, key: K, value?: unknown) {
  if (kept instanceof Map) kept.set(key, value)
  else kept.add(key)
  for (const oldest of kept.keys()) {
    if (kept.size <= KEPT_NOTES) break
    kept.delete(oldest)
  }
}

/**
 * Pairs each turn's note with where it's drawn. The terminal draws a closing line after each answer
 * ("Baked for 3s"), before or after `turn.complete` runs, so a note waits for its line or a line for its
 * note. Lines drawn outside a turn, such as a resumed session's history, stay untouched. Other surfaces
 * have no closing line, so the note sits under the turn's last message, moved to a later one if the
 * reply's final block is drawn after the turn completes. The latest note keeps updating until the next prompt.
 */
export function newStatusTracker() {
  const lineNotes = new Map<string, TurnNote>()
  const seenLines = new Set<string>()
  const messageNotes = new Map<string, TurnNote>()
  const seenMessages = new Set<string>()
  let waitingLine: string | null = null
  let waitingNote: TurnNote | null = null
  let lastMessage: string | null = null
  const tracker = {
    openNote: null as TurnNote | null,
    isTurnRunning: false,
    promptSent() {
      tracker.isTurnRunning = true
      tracker.openNote = waitingNote = waitingLine = lastMessage = null
    },
    turnEnded() {
      tracker.isTurnRunning = false
    },
    /** Pairs a new note with its line before the figures are read: the line may be drawn meanwhile. */
    turnAnswered(): TurnNote {
      const note: TurnNote = { parts: [] }
      tracker.openNote = note
      if (lastMessage) remember(messageNotes, lastMessage, note)
      if (waitingLine) remember(lineNotes, waitingLine, note)
      else waitingNote = note
      waitingLine = null
      tracker.isTurnRunning = false
      return note
    },
    lineNote(requestId: string) {
      if (!seenLines.has(requestId)) {
        remember(seenLines, requestId)
        if (waitingNote) {
          remember(lineNotes, requestId, waitingNote)
          waitingNote = null
        } else if (tracker.isTurnRunning) {
          waitingLine = requestId
        }
      }
      return lineNotes.get(requestId)
    },
    messageNote(requestId: string, isSummary: boolean) {
      if (!seenMessages.has(requestId)) {
        remember(seenMessages, requestId)
        if (!isSummary && (tracker.isTurnRunning || tracker.openNote)) {
          if (!tracker.isTurnRunning && tracker.openNote) {
            if (lastMessage) messageNotes.delete(lastMessage)
            remember(messageNotes, requestId, tracker.openNote)
          }
          lastMessage = requestId
        }
      }
      return messageNotes.get(requestId)
    },
  }
  return tracker
}
