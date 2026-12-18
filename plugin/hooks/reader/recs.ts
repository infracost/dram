import type { EngineInterface, RenderSurface } from 'claude-code'

import type { PaneTab, Rec, RecList, RecsState } from '../../types'
import { type Settings, SUMMARY_PANE, SUMMARY_TITLE } from '../state'
import { backIn, REC_STATUS } from '../report/recs'
import { endRecsRefresh, readPaneTab, readRecs, startRecsRefresh, writePaneTab, writeRecs, writeReplacing, writeSelectedRec, writeRecNews } from '../store'
import { runCli, runCliCounted, spawnCli } from './cli'
import { loadReport, type Opener } from './report'

/**
 * The CLI's error from what it printed on stderr: the last "Error:" line without the prefix, since
 * progress lines can come first, else the last line printed.
 */
export function errorLine(stderr: string): string {
  const lines = stderr.split('\n').map(line => line.trim()).filter(line => line !== '')
  const error = lines.findLast(line => line.startsWith('Error:'))
  return error ? error.replace(/^Error:\s*/, '') : (lines.at(-1) ?? '')
}

/** How a recommendation is named on the command line: the item, else the pattern that made it. */
export function refOf(rec: Rec): string {
  return rec.item_id !== undefined && rec.item_id !== '' ? rec.item_id : rec.pattern_id
}

/** How a status command names rec: with its pack where another listed item has its id, as the CLI asks. */
export async function cliRefOf($: EngineInterface, rec: Rec): Promise<string> {
  const state = await readRecs($)
  const isShared = state?.kind === 'saved' && state.list.items.some(item => item.pack_id !== rec.pack_id && refOf(item) === refOf(rec))
  return isShared ? `${rec.pack_id}:${refOf(rec)}` : refOf(rec)
}

/** The text to send to the agent to make the change, where the pattern wrote one. */
export function fixPromptOf(rec: Rec): string {
  return rec.text?.fix_prompt ?? ''
}

/** A list the plugin can draw: items, each naming the pattern that made it and its status. */
function isList(value: unknown): value is RecList {
  const items = typeof value === 'object' && value !== null ? (value as RecList).items : undefined
  return Array.isArray(items) && items.every(item => typeof item === 'object' && item !== null && typeof item.pattern_id === 'string' && typeof item.status === 'string' && typeof item.tag === 'string')
}

/** Who opened the recommendations: the summary's openers, or Show on a hint. */
export type RecsOpener = Opener | 'hint'

/**
 * Reads every recommendation, open and closed, with `dram recommendations --all`. `openedBy` says someone
 * opened them, which the CLI counts as a view; background, refresh and after-change reads pass none.
 */
export async function loadRecs($: EngineInterface, settings: Settings, openedBy?: RecsOpener): Promise<RecsState> {
  const run = await runCliCounted($, settings, ['recommendations', '--all'], openedBy ? [`--opened=${openedBy}`] : [])
  let state: RecsState = { kind: 'unavailable' }
  if (run?.exitCode === 0) {
    state = { kind: 'unreadable' }
    try {
      const list: unknown = JSON.parse(run.stdout)
      if (isList(list)) state = { kind: 'saved', list }
    } catch (error) {
      $.ui.log(`dram recommendations printed JSON the plugin can't read: ${String(error)}`)
    }
  } else if (run) {
    $.ui.log(`dram recommendations exited ${run.exitCode}: ${run.stderr.trim()}`)
  }
  await writeRecs($, state)
  await countUnseen($, state)
  return state
}

/** The store's key for the recommendations the person has had listed in front of them, by ref, kept across sessions. */
const SEEN_RECS = 'seenRecs'

/**
 * Counts the open recommendations the person hasn't seen listed, which the status names, and notes whether
 * the first review is still running. A list read while the Recommendations tab is open counts as seen,
 * whatever each item's status, so one reopened later isn't news. A list that can't be read clears both.
 */
async function countUnseen($: EngineInterface, state: RecsState) {
  if (state.kind !== 'saved') {
    // A list that can't be read is no grounds for a claim, so the status says nothing rather than what it last knew.
    await writeRecNews($, { count: 0, isFirst: false, isReviewing: false })
    return
  }
  const stored: unknown = await $.store.get(SEEN_RECS)
  const seen = new Set<string>(Array.isArray(stored) ? (stored as string[]) : [])
  // Seen none yet, not "none saved": the tab opened on an empty list saves an empty record.
  const isFirst = seen.size === 0
  const isShown = (await readPaneTab($)) === 'recs' && (await $.ui.panes()).some(pane => pane.id === SUMMARY_PANE)
  if (isShown) {
    for (const rec of state.list.items) seen.add(refOf(rec))
    await $.store.set(SEEN_RECS, [...seen])
  }
  const count = state.list.items.filter(rec => rec.status === REC_STATUS.open && !seen.has(refOf(rec))).length
  // Only the first review says it is running: later ones work without a word. The CLI says which is the
  // first, since a list never refreshed can't: a refresh that fails leaves it that way.
  const isReviewing = state.list.reviewing === true && state.list.first_review === true
  await writeRecNews($, { count, isFirst: isFirst && !isShown, isReviewing })
}

/**
 * Runs an `dram recommendations` change, then reads the list again. A failed one toasts the
 * CLI's message and leaves the list as it was, so the pane never shows a status the CLI didn't save.
 */
async function change($: EngineInterface, settings: Settings, args: string[], counted: string[] = []): Promise<boolean> {
  const run = await runCliCounted($, settings, ['recommendations', ...args], counted)
  if (run?.exitCode !== 0) {
    $.ui.toast((run && errorLine(run.stderr)) || `dram recommendations ${args[0]} didn't run.`)
    return false
  }
  await loadRecs($, settings)
  $.ui.invalidate('ui.render')
  return true
}

/** Dismisses a recommendation, saying where it went: its row hides behind the dismissed filter, and restore, where the CLI offers it. */
export async function dismissRec($: EngineInterface, settings: Settings, rec: Rec) {
  if (!(await change($, settings, ['dismiss', await cliRefOf($, rec)]))) return
  const isRestorable = (await listed($, rec)).item?.restorable === true
  $.ui.toast(`Dismissed ${rec.name}${isRestorable ? '; turn on ⊘ dismissed to restore it' : ''}.`)
}

/** The item as the list read after a change has it; undefined once it has left the list, or the list isn't readable. */
async function listed($: EngineInterface, rec: Rec): Promise<{ isRead: boolean; item: Rec | undefined }> {
  const state = await readRecs($)
  if (state?.kind !== 'saved') return { isRead: false, item: undefined }
  return { isRead: true, item: state.list.items.find(item => refOf(item) === refOf(rec)) }
}

/**
 * Snoozes a recommendation, saying so by its name and when it is back, counted from the CLI's `snoozed_until`;
 * false when the CLI refused. `isFromHint` tells the CLI the hint's Snooze did it, so the action says so.
 */
export async function snoozeRec($: EngineInterface, settings: Settings, rec: Rec, isFromHint = false) {
  if (!(await change($, settings, ['snooze', await cliRefOf($, rec)], isFromHint ? ['--via=hint'] : []))) return false
  const { item } = await listed($, rec)
  const back = item?.snoozed_until ? backIn(item.snoozed_until, new Date(await $.clock.now())) : ''
  $.ui.toast(`Snoozed ${rec.name}${back ? `, ${back}` : ''}${item?.restorable ? '; turn on ◷ snoozed to restore it sooner' : ''}.`)
  return true
}

/** Marks a recommendation in progress as fixed. */
export async function markRecFixed($: EngineInterface, settings: Settings, rec: Rec) {
  return change($, settings, ['done', await cliRefOf($, rec)])
}

/**
 * Brings a recommendation in progress, snoozed, fixed or dismissed back as open. A canceled fix the latest
 * refresh no longer has leaves the list, so the toast says where it went and nothing stays selected.
 */
export async function restoreRec($: EngineInterface, settings: Settings, rec: Rec) {
  if (!(await change($, settings, ['restore', await cliRefOf($, rec)]))) return
  const after = await listed($, rec)
  if (!after.isRead || after.item) return
  await writeSelectedRec($, null)
  $.ui.invalidate('ui.render')
  const what = rec.status === REC_STATUS.inProgress ? 'Canceled the fix' : `${rec.name} is open again`
  $.ui.toast(`${what}, but the latest refresh no longer finds ${rec.name}, so it isn't listed.`)
}

/** A list row's key, which the pane's focus ring reports when an arrow lands on it. */
export const ROW_PREFIX = 'row/'

/** Selects the recommendation whose card the tab shows, dropping a fix waiting to replace a draft. */
export async function selectRec($: EngineInterface, ref: string) {
  await writeSelectedRec($, ref)
  await writeReplacing($, null)
  $.ui.invalidate('ui.render')
}

/**
 * Selects a clicked row and moves the pane's focus ring onto it, so ↑/↓ go on from there. A click leaves the
 * keyboard with the prompt, so the pane asks for it first; the surface grants that only over an empty prompt
 * box, and otherwise ctrl+x tab hands it over, the ring starting on the row (its `autoFocus`). A desktop's
 * arrows scroll the pane rather than move the ring, so there a click only selects and the prompt box keeps the keyboard.
 */
export async function clickRec($: EngineInterface, ref: string, surface: RenderSurface) {
  await selectRec($, ref)
  if (surface !== 'terminal') return
  await $.ui.open({ id: SUMMARY_PANE, title: SUMMARY_TITLE, focus: true })
  await $.ui.focus({ requestId: SUMMARY_PANE, key: `${ROW_PREFIX}${ref}` })
}

/** Leaves a fix unstarted and the draft in the prompt box as it was. */
export async function cancelFix($: EngineInterface) {
  await writeReplacing($, null)
  $.ui.invalidate('ui.render')
}

/**
 * Fixes a recommendation in this session: puts its prompt in the prompt box to send. A draft there is
 * only replaced once the developer says so (`isReplacing`). The fix is recorded only when the box took
 * the prompt, so a refused fill leaves the recommendation open.
 */
export async function fixRec($: EngineInterface, settings: Settings, rec: Rec, isReplacing = false) {
  if (!isReplacing && (await $.prompt.read()).text.trim() !== '') {
    await writeReplacing($, refOf(rec))
    $.ui.invalidate('ui.render')
    return
  }
  await writeReplacing($, null)
  const filled = await $.prompt.fill({ text: fixPromptOf(rec) })
  if (!filled.isFilled) {
    $.ui.toast(filled.refusal === 'no_composer' ? 'This session has no prompt box. Copy the prompt instead.' : "The prompt box couldn't take the prompt just now.")
    $.ui.invalidate('ui.render')
    return
  }
  if (!(await change($, settings, ['fix', await cliRefOf($, rec), '--how', 'session']))) $.ui.invalidate('ui.render')
}

/** Copies a recommendation's prompt. Copying doesn't start the fix, so nothing is recorded. */
export async function copyPrompt($: EngineInterface, rec: Rec, surface: RenderSurface) {
  await writeReplacing($, null)
  const copied = await $.ui.copy({ text: fixPromptOf(rec), surface })
  $.ui.toast(copied.isCopied ? 'Copied the prompt.' : "Couldn't reach the clipboard.")
  $.ui.invalidate('ui.render')
}

/**
 * Refreshes the list with `dram recommendations refresh`, one at a time. It has no time limit, since
 * a killed refresh can leave its budget charged and its agent running.
 */
export async function refreshRecs($: EngineInterface, settings: Settings) {
  const startedAt = await $.clock.now()
  if (!(await startRecsRefresh($, startedAt))) return
  $.ui.invalidate('ui.render')
  try {
    const run = await spawnCli($, settings, ['recommendations', 'refresh'])
    if (run?.exitCode !== 0) $.ui.toast((run && errorLine(run.stderr)) || "The recommendations couldn't be refreshed.")
  } finally {
    await endRecsRefresh($, startedAt)
  }
  await loadRecs($, settings)
  $.ui.invalidate('ui.render')
}

/** Switches the pane's tab and reads what that tab shows again. Switching to Recommendations is someone opening them. */
export async function openTab($: EngineInterface, settings: Settings, tab: PaneTab) {
  const isSwitchToRecs = tab === 'recs' && (await readPaneTab($)) !== 'recs'
  await writePaneTab($, tab)
  await writeReplacing($, null)
  $.ui.invalidate('ui.render')
  if (tab === 'summary') await loadReport($, settings)
  await loadRecs($, settings, isSwitchToRecs ? 'command' : undefined)
  $.ui.invalidate('ui.render')
}
