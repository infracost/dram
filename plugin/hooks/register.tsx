/**
 * Dram inside Claude Code: a status after each answer, bands above the prompt, an enforced
 * budget's held prompts, and a summary pane. See README.md.
 */
import type { ElementTable, EngineInterface, Register, RenderElement, RenderNode, SessionUsage } from 'claude-code'

import type { Rec, RecNews, Spend } from '../types'
import { spentBeforeOf } from './budget'
import { isOnFallback } from './exception'
import { clearHint, hintDrawn, newHints, recordHint, startHint, type Hints } from './reader/hint'
import { loadRecs, type RecsOpener, refOf, ROW_PREFIX, selectRec } from './reader/recs'
import { loadReport } from './reader/report'
import { isSpendReadDue, loadSpend, newSpendReads, type SpendReads } from './reader/spend'
import { summaryText } from './report/summary'
import { units } from './text'
import { background, COMMAND, ENFORCE_WAIT_MS, REFILL_DELAY_MS, REVIEW_POLL_MS, settingsFrom, SUMMARY_PANE, SUMMARY_TITLE, TOOL, type Settings } from './state'
import { newStatusTracker, refresh, type TurnNote } from './status'
import { readIsSpendFailed, readRecs, readReplacing, readSpend, readRecNews, resetListFilters, writeHeld, writeHint, writePaneTab, writeSelectedRec } from './store'
import { aboveBand } from './views/bands'
import { statusRow, type Show } from './views/kit'
import { summaryPane } from './views/pane'

const TOOL_DESCRIPTION =
  "Shows the developer a panel with their AI budget, this month's spend, the period and sessions their last run covered, and the top recommendations to save time or money. " +
  'Call it when the developer asks how much budget they have left, what a session cost, or how to stretch their budget. ' +
  'The panel is already on screen when this returns, so answer in a sentence or two without repeating it.'

/** What a spend read redraws when it lands: the latest turn's note, against the usage when that turn began. */
type Latest = { reads: SpendReads; note: () => TurnNote | null; before: () => SessionUsage | null; poll: ReviewPoll }

/** Whether a read of the recommendations is already waiting out REVIEW_POLL_MS, so a second one isn't started beside it. */
type ReviewPoll = { isWaiting: boolean }

export const register: Register = (on, options) => {
  const settings = settingsFrom(options)
  const status = newStatusTracker()
  const hints = newHints()
  let before: SessionUsage | null = null
  const latest: Latest = { reads: newSpendReads(), note: () => status.openNote, before: () => before, poll: { isWaiting: false } }

  on('session.start', async ($, e, next) => {
    const started = await next(e)
    // A reload or resume starts the module's guards afresh, so a hint left in state would show again.
    await writeHint($, null)
    try {
      await $.tool.register({ name: TOOL.name, description: TOOL_DESCRIPTION })
    } catch (error) {
      $.ui.log(`the summary tool was not registered: ${String(error)}`)
    }
    try {
      await $.command.register({ name: COMMAND, description: "Show your AI budget, this month's spend, where spend went and recommendations" })
    } catch (error) {
      $.ui.log(`/${COMMAND} was not registered: ${String(error)}`)
    }
    before = await $.session.usage()
    await refresh($, null, before, settings)
    readSpendIfDue($, settings, latest, new Date(await $.clock.now()))
    background($, 'reading the recommendations', () => readRecsUntilReviewed($, settings, latest.poll))
    return started
  })

  on('command.run', async ($, e, next) => {
    if (isTyped(e.origin) && e.command.split(':').pop() !== COMMAND) {
      // Claude Code's own commands are housekeeping: they end the last hint but match nothing.
      if (await isBuiltin($, e.command)) await clearHint($, hints)
      else await startHint($, settings, hints, e.args, e.command)
    }
    return next(e)
  })

  on('command.run', { command: COMMAND }, async $ => {
    if (await isSummaryOpen($)) {
      await $.ui.close({ id: SUMMARY_PANE })
      return { text: 'Your AI summary closed.' }
    }
    await openSummary($, settings, 'command')
    return { text: `Your AI summary opened. Run /${COMMAND} again to close it.` }
  })

  on('tool.call', { tool: TOOL.id }, async $ => {
    const state = await openSummary($, settings, 'agent')
    const figures = await refresh($, null, before, settings)
    return { result: summaryText(figures, state, await readRecs($), await readIsSpendFailed($), settings, new Date(await $.clock.now())) }
  })

  on('ui.render', { component: 'Pane', requestId: SUMMARY_PANE }, async ($, e) => summaryPane($, $.ui.resolve(e), e.props, e.surface, settings))

  // ↑/↓ on the Recommendations list moves the pane's focus ring; a row it lands on is selected. While a fix
  // asks to replace a draft, the ring passes over rows to reach its buttons, so they select nothing.
  on('ui.focus', { requestId: SUMMARY_PANE }, async ($, e, next) => {
    if (e.element?.startsWith(ROW_PREFIX) && !(await readReplacing($))) await selectRec($, e.element.slice(ROW_PREFIX.length))
    return next(e)
  })

  on('ui.render', { component: 'AbovePrompt' }, async ($, e, next) => {
    if (e.props.hasSurvey) return next(e)
    const band = await aboveBand(
      $,
      $.ui.resolve(e),
      settings,
      () => background($, 'opening the summary', () => openSummary($, settings, 'command')),
      {
        drawn: rec => hintDrawn($, settings, hints, rec),
        show: rec => background($, 'opening the recommendation', () => openHinted($, settings, hints, rec)),
        hidden: rec => recordHint($, settings, hints, rec, 'hidden'),
      },
    )
    return band ?? next(e)
  })

  on('prompt.submit', async ($, e, next) => {
    // Slash commands hint from command.run, which a forked skill raises and prompt.submit does not.
    if (e.command) return next(e)
    if (!e.isMeta) {
      // A prompt reads the spend again once it's old or a new month began, before the budget decides whether to hold it.
      const now = new Date(await $.clock.now())
      readSpendIfDue($, settings, latest, now)
      const reading = latest.reads.reading
      let fresh: Spend | null | undefined
      if (settings.budgetLevel === 'enforce' && settings.monthlyBudgetUsd !== null && reading && spentBeforeOf(await readSpend($), now) === null) {
        // Only while this month's spend is unknown, so a first prompt isn't let through on no figure. The
        // read's own result is used, since this hook may not yet see what the read wrote.
        fresh = await Promise.race([reading, new Promise<undefined>(resolve => $.clock.after(ENFORCE_WAIT_MS, () => resolve(undefined)))])
      }
      const figures = await refresh($, null, before, settings, fresh)
      if (figures.budget?.kind === 'monthly' && settings.budgetLevel === 'enforce' && figures.budget.percent >= 100 && !(await isOnFallback($, settings))) {
        // The hint showing was the previous prompt's.
        if (isTyped(e.origin)) await clearHint($, hints)
        await writeHeld($, e.text)
        $.clock.after(REFILL_DELAY_MS, () => background($, 'refilling the held prompt', () => $.prompt.fill({ text: e.text })))
        return { drop: "Held by your team's budget policy. Your prompt is kept as a draft." }
      }
      // Only a prompt the person typed replaces the hint; a task notification or a plugin's prompt leaves it.
      if (isTyped(e.origin)) await startHint($, settings, hints, e.text)
    }
    status.promptSent()
    before = await $.session.usage()
    return next(e)
  })

  on('ui.render', { component: 'TurnDuration' }, async ($, e, next) => {
    const engine = await next(e)
    const note = status.lineNote(e.requestId)
    if (!note?.parts.length || e.props.isExpanded) return engine
    return withStatus($.ui.resolve(e), engine, note, 2, e.requestId, await showFor($, settings, note, status.openNote))
  })

  on('ui.render', { component: 'AssistantMessage' }, async ($, e, next) => {
    const engine = await next(e)
    if (e.surface === 'terminal') return engine
    const note = status.messageNote(e.requestId, e.props.isSummary ?? false)
    if (!note?.parts.length) return engine
    return withStatus($.ui.resolve(e), engine, note, 0, e.requestId, await showFor($, settings, note, status.openNote))
  })

  on('session.measure', async ($, e, next) => {
    const measured = await next(e)
    if (status.openNote && !status.isTurnRunning) {
      await refresh($, status.openNote, before, settings)
      $.ui.invalidate('ui.render')
    }
    return measured
  })

  on('turn.complete', async ($, e, next) => {
    const completed = await next(e)
    // A subagent's answer doesn't end the session's turn.
    if (e.agentId !== undefined) return completed
    if (e.reason !== 'answer') {
      status.turnEnded()
      return completed
    }
    const note = status.turnAnswered()
    await refresh($, note, before, settings)
    $.ui.invalidate('ui.render')
    return completed
  })
}

/** What the status says is new: every open recommendation after the first review, and only the new ones after that. */
function newsText({ count, isFirst }: RecNews): string | null {
  if (count === 0) return null
  return isFirst ? `${units(count, 'recommendation')} ready` : `${count} new ${count === 1 ? 'recommendation' : 'recommendations'}`
}

/**
 * A status's Show button. On the latest answer, while the first review runs, the line says so and Show stays
 * quiet. On the latest answer with recommendations the person hasn't seen, it opens them. An
 * answer whose Show did that keeps its line as it was, so the line doesn't change under the press. Every
 * other answer's opens the summary as `/dram` does.
 */
async function showFor($: EngineInterface, settings: Settings, note: TurnNote, latest: TurnNote | null): Promise<Show> {
  const recNews = note === latest ? await readRecNews($) : null
  const news = note.shownNews ?? (recNews ? newsText(recNews) : null)
  return {
    news,
    isReviewing: news === null && recNews?.isReviewing === true,
    onPress: () => {
      if (news) note.shownNews = news
      background($, 'opening the summary', () => (news ? openRecs($, settings) : openSummary($, settings, 'command')))
    },
  }
}

/**
 * Reads the recommendations, and while the first review is running reads them again every REVIEW_POLL_MS, so
 * the latest status goes from saying a review is running to naming what it found without waiting for a prompt.
 */
async function readRecsUntilReviewed($: EngineInterface, settings: Settings, poll: ReviewPoll) {
  await loadRecs($, settings)
  $.ui.invalidate('ui.render')
  await pollWhileReviewing($, settings, poll)
}

/**
 * Reads the recommendations again in REVIEW_POLL_MS when the last read found the first review running. Any
 * read can find that, so a review that starts after the session did is followed to its end as well.
 */
async function pollWhileReviewing($: EngineInterface, settings: Settings, poll: ReviewPoll) {
  if (!(await readRecNews($)).isReviewing || poll.isWaiting) return
  poll.isWaiting = true
  $.clock.after(REVIEW_POLL_MS, () => {
    poll.isWaiting = false
    background($, 'reading the recommendations', () => readRecsUntilReviewed($, settings, poll))
  })
}

/** Whether `command` is Claude Code's own, such as /clear or /model: housekeeping, not a request for work. */
async function isBuiltin($: EngineInterface, command: string) {
  return (await $.command.list()).some(c => c.name === command && c.source === 'builtin')
}

/** Whether the person typed it: their Enter, here or through Remote Control. */
function isTyped(origin: { kind: string } | undefined) {
  return origin?.kind === 'composer' || origin?.kind === 'bridge'
}

async function isSummaryOpen($: EngineInterface) {
  return (await $.ui.panes()).some(pane => pane.id === SUMMARY_PANE)
}

/**
 * Opens the summary and reads the report and recommendations it shows, so the pane draws from the latest.
 * Either tab shows recommendations, so each opening counts as them seen; a hint's Show opens them, not the report.
 */
async function openSummary($: EngineInterface, settings: Settings, openedBy: RecsOpener) {
  // A pane not yet open starts the Recommendations list on todo alone, at its top; a toggle or a selection
  // lasts until the pane closes, so the tool or band reopening it changes neither.
  if (!(await isSummaryOpen($))) {
    await resetListFilters($)
    await writeSelectedRec($, null)
  }
  await $.ui.open({ id: SUMMARY_PANE, title: SUMMARY_TITLE })
  const state = await loadReport($, settings, openedBy === 'hint' ? undefined : openedBy)
  await loadRecs($, settings, openedBy)
  $.ui.invalidate('ui.render')
  return state
}

/** Opens the summary on the Recommendations tab. */
async function openRecs($: EngineInterface, settings: Settings, openedBy: RecsOpener = 'command') {
  await writePaneTab($, 'recs')
  await openSummary($, settings, openedBy)
}

/** Opens the summary on the Recommendations tab with `rec`'s card shown. */
async function openHinted($: EngineInterface, settings: Settings, hints: Hints, rec: Rec) {
  recordHint($, settings, hints, rec, 'opened')
  await openRecs($, settings, 'hint')
  await selectRec($, refOf(rec))
}

/** Reads the month's spend, then redraws the latest status; an open summary reads the report and recommendations again too. */
async function readSpendAndRedraw($: EngineInterface, settings: Settings, latest: Latest) {
  const spent = await loadSpend($, settings)
  if (await isSummaryOpen($)) await loadReport($, settings)
  // Read with every spend read, open summary or not, so the status learns of a refresh that finished since.
  await loadRecs($, settings)
  await pollWhileReviewing($, settings, latest.poll)
  await refresh($, latest.note(), latest.before(), settings, spent)
  $.ui.invalidate('ui.render')
  return spent
}

/** Starts a spend read in the background when one is due, without delaying the session: it can take minutes. */
function readSpendIfDue($: EngineInterface, settings: Settings, latest: Latest, now: Date) {
  if (!isSpendReadDue(latest.reads, now)) return
  latest.reads.reading = readSpendAndRedraw($, settings, latest)
    .catch(error => {
      $.ui.log(`reading the month's spend failed: ${String(error)}`)
      return null
    })
    .finally(() => (latest.reads.reading = null))
}

/** The engine's own element with a turn's status under it. */
function withStatus(t: Pick<ElementTable, 'Box' | 'Text' | 'Button'>, engine: RenderNode, note: TurnNote, indent: number, id: string, show: Show): RenderElement {
  const { Box } = t
  return (
    <Box flexDirection="column">
      {engine}
      {statusRow(t, note, indent, id, show)}
    </Box>
  )
}
