import type { ElementTable, EngineInterface, RenderElement, RenderSurface } from 'claude-code'

import type { ListFilter, PaneTab, Rec, RecList, RecsState } from '../../types'
import { cancelFix, clickRec, copyPrompt, dismissRec, fixRec, markRecFixed, openTab, refOf, refreshRecs, restoreRec, ROW_PREFIX, selectRec, snoozeRec } from '../reader/recs'
import { ago, ALL_CALLS_FAILED, backIn, callProblems, emptyRecsText, isEveryCallUnsuccessful, packLabel, REC_STATUS, savingsLine, savingsRows, topRecs } from '../report/recs'
import { background, type Settings } from '../state'
import { readListFilters, toggleListFilter, writeReplacing, writeSelectedRec } from '../store'
import { PANE_PADDING_RIGHT } from './kit'
import { FILL, ON_FILL, TAG_ROLES, TEXT_KEYS } from './palette'

export type RecsUi = Pick<ElementTable, 'Box' | 'Text' | 'Button'>

/**
 * What the Recommendations tab draws besides the list: the pane's width and surface, whether a refresh is running,
 * the selected item's ref, which list filters are on, and the fix being started.
 */
export type RecsView = { now: Date; columns: number; surface: RenderSurface; isRefreshing: boolean; selected: string | null; listFilters: Record<ListFilter, boolean>; replacing: string | null }

/**
 * A rule across the pane, inside its padding, in the terminal. Elsewhere a blank line: the rule is counted
 * in cells, which only the terminal draws one to a character, so on the desktop it ran past the edge and wrapped.
 */
function rule({ Box, Text }: RecsUi, columns: number, key: string, surface: RenderSurface): RenderElement {
  if (surface !== 'terminal') return <Box key={key} marginTop={1} />
  return (
    <Text key={key} dimColor>
      {'─'.repeat(Math.max(8, columns - 1 - PANE_PADDING_RIGHT))}
    </Text>
  )
}

/** The pane's tabs, the open one filled in the brand color, with a rule under them. */
export function tabBar(t: RecsUi, $: EngineInterface, settings: Settings, current: PaneTab, columns: number, surface: RenderSurface): RenderElement {
  const { Box, Text, Button } = t
  const tabs = [
    { id: 'summary', label: 'Summary' },
    { id: 'recs', label: 'Recommendations' },
  ] as const
  const isTerminal = surface === 'terminal'
  return (
    <Box flexDirection="column">
      <Box flexDirection="row" gap="sm">
        {tabs.map(tab => {
          const isCurrent = tab.id === current
          const open = () => background($, `opening the ${tab.label} tab`, () => openTab($, settings, tab.id))
          // A desktop ignores padding and fill around a plain Button, so its tabs are native buttons, the open one's label in brand.
          const label = !isTerminal ? (
            <Text weight={isCurrent ? 'bold' : undefined} color={isCurrent ? TEXT_KEYS.brand : undefined} dimColor={!isCurrent}>
              {tab.label}
            </Text>
          ) : isCurrent ? (
            <Text backgroundColor={FILL.brand} color={ON_FILL}>
              {` ${tab.label} `}
            </Text>
          ) : (
            ` ${tab.label} `
          )
          return (
            <Button key={`tab/${tab.id}`} label={tab.label} plain={isTerminal ? true : undefined} dimColor={!isCurrent} onPress={open}>
              {label}
            </Button>
          )
        })}
      </Box>
      {rule(t, columns, 'tabs', surface)}
    </Box>
  )
}

/** Opens the Recommendations tab on one item, as a click on it in the Summary tab does, turning on the filter that lists it. */
async function openRec($: EngineInterface, settings: Settings, rec: Rec) {
  const filter = filterOf(rec)
  if (filter && !(await readListFilters($))[filter]) await toggleListFilter($, filter)
  await selectRec($, refOf(rec))
  await openTab($, settings, 'recs')
}

/** The Summary tab's top recommendations, each a title that opens it in the Recommendations tab and its savings, and a button to the tab. */
export function recsSection(t: RecsUi, $: EngineInterface, settings: Settings, state: RecsState | null, heading: (text: string) => RenderElement, surface: RenderSurface): RenderElement {
  const { Box, Text, Button } = t
  const list = state?.kind === 'saved' ? state.list : null
  const empty = emptyRecsText(state, 'dram recommendations refresh')
  return (
    <Box flexDirection="column">
      {heading('Recommendations')}
      {list &&
        topRecs(list).map(rec => (
          <Box key={refOf(rec)} flexDirection="row" justifyContent="space-between" alignItems="flex-start" gap="sm" marginBottom={surface === 'terminal' ? 0 : 'sm'}>
            <Box flexDirection="column" flexShrink={1}>
              <Button key={`top/${refOf(rec)}`} plain label={rec.name} onPress={() => background($, 'opening the recommendation', () => openRec($, settings, rec))}>
                <Text weight="bold">{rec.name}</Text>
              </Button>
              <Text dimColor>{savingsLine(rec)}</Text>
            </Box>
            {tag(t, rec, surface)}
          </Box>
        ))}
      {list && isEveryCallUnsuccessful(list) && <Text color="warning">{ALL_CALLS_FAILED}</Text>}
      {list &&
        isEveryCallUnsuccessful(list) &&
        callProblems(list).map(problem => (
          <Text key={problem.key} color="warning">
            {problem.text}
          </Text>
        ))}
      {(list?.notes ?? []).map((note, i) => (
        <Text key={`note/${i}`} dimColor>
          {note}
        </Text>
      ))}
      {empty && <Text dimColor>{empty}</Text>}
      <Box flexDirection="row" marginTop={1}>
        <Button key="open-recs" plain label="all recommendations" onPress={() => background($, 'opening the Recommendations tab', () => openTab($, settings, 'recs'))} />
      </Box>
    </Box>
  )
}

/**
 * A recommendation's kind, named as the CLI names it: in the terminal filled in its color; on a desktop,
 * which draws no fill behind text, the label in its role's theme key.
 */
function tag({ Box, Text }: RecsUi, rec: Rec, surface: RenderSurface): RenderElement | null {
  if (!rec.tag) return null
  const role = TAG_ROLES[rec.tag] ?? 'brand'
  return (
    <Box flexShrink={0}>
      {surface === 'terminal' ? (
        <Text backgroundColor={FILL[role]} color={ON_FILL}>
          {` ${rec.tag} `}
        </Text>
      ) : (
        <Text color={TEXT_KEYS[role]}>{rec.tag}</Text>
      )}
    </Box>
  )
}

/** A dim label with its text under it, dim too on a closed card. */
function section({ Box, Text }: RecsUi, label: string, text: string, isDim: boolean): RenderElement {
  return (
    <Box key={label} flexDirection="column" marginTop={1}>
      <Text dimColor>{label}</Text>
      <Text dimColor={isDim}>{text}</Text>
    </Box>
  )
}

/** How many lines of the change a card shows; `recommendations show` has all of it. */
const CHANGE_LINES = 4
/** The change's first lines, as the card shows them. */
function changeText(rec: Rec): string {
  const lines = (rec.text?.next_step ?? '').trim().split('\n')
  return lines.length > CHANGE_LINES ? `${lines.slice(0, CHANGE_LINES).join('\n')}\n…` : lines.join('\n')
}

/** A card's content: title and tag, a dim pack line, its headline and pack caution, problem, change and savings, then `actions`. A closed card is dim but its tag and caution. */
function cardBody(t: RecsUi, rec: Rec, isDim: boolean, surface: RenderSurface, actions: RenderElement | null): RenderElement {
  const { Box, Text } = t
  const { time, cost } = savingsRows(rec)
  const pack = packLabel(rec)
  return (
    <>
      <Box flexDirection="row" justifyContent="space-between" gap="sm">
        <Box flexShrink={1}>
          <Text weight="bold" dimColor={isDim}>
            {rec.name}
          </Text>
        </Box>
        {tag(t, rec, surface)}
      </Box>
      {pack ? (
        <Box flexDirection="column" marginTop={1} marginBottom={rec.text?.summary || rec.pack_note ? 1 : 0}>
          <Text dimColor>{pack}</Text>
        </Box>
      ) : null}
      {rec.text?.summary ? <Text dimColor>{rec.text?.summary}</Text> : null}
      {rec.pack_note ? <Text color="warning">{rec.pack_note}</Text> : null}
      <Box flexDirection="column" paddingLeft={3}>
        {section(t, 'problem', rec.text?.report ?? '', isDim)}
        {section(t, 'change', changeText(rec), isDim)}
        <Box flexDirection="column" marginTop={1}>
          <Text dimColor>estimated savings</Text>
          <Box flexDirection="row" gap="sm">
            <Text dimColor>time</Text>
            <Text weight="bold" dimColor={isDim}>
              {time}
            </Text>
          </Box>
          <Box flexDirection="row" gap="sm">
            <Text dimColor>cost</Text>
            <Text weight="bold" dimColor={isDim}>
              {cost}
            </Text>
          </Box>
        </Box>
        {actions}
      </Box>
    </>
  )
}

/** The border an open or in-progress card sits in: light gray, as a closed one sits in its status's color. */
const TODO_BORDER = { borderStyle: 'round', borderColor: 'subtle', paddingX: 1 } as const

/** One open recommendation: its content, then its buttons in the terminal's order, or whether to replace a draft. */
function card(t: RecsUi, $: EngineInterface, settings: Settings, rec: Rec, isReplacing: boolean, surface: RenderSurface): RenderElement {
  const { Box, Text, Button } = t
  const pressed = (what: string, work: () => Promise<unknown>) => () => background($, what, work)
  return (
    <Box key={refOf(rec)} flexDirection="column" marginTop={1} marginBottom={1} {...TODO_BORDER}>
      {cardBody(
        t,
        rec,
        false,
        surface,
        <Box flexDirection="column" marginTop={1}>
          {isReplacing ? (
            <>
              <Text color="warning">Your prompt box has a draft. Replace it?</Text>
              <Box flexDirection="row" gap="sm">
                <Button key={`replace/${refOf(rec)}`} variant="primary" label="replace" onPress={pressed('filling the prompt', () => fixRec($, settings, rec, true))} />
                <Button key={`cancel/${refOf(rec)}`} plain dimColor label="cancel" onPress={pressed('canceling the fix', () => cancelFix($))} />
              </Box>
            </>
          ) : (
            <Box flexDirection="row" gap="sm" flexWrap="wrap">
              <Button key={`fix/${refOf(rec)}`} variant={surface === 'terminal' ? 'primary' : undefined} label="fix" onPress={pressed('filling the prompt', () => fixRec($, settings, rec))} />
              <Button key={`snooze/${refOf(rec)}`} label="snooze" onPress={pressed('snoozing', () => snoozeRec($, settings, rec))} />
              <Button key={`dismiss/${refOf(rec)}`} label="dismiss" onPress={pressed('dismissing', () => dismissRec($, settings, rec))} />
              <Button key={`copy/${refOf(rec)}`} label="copy" onPress={press => background($, 'copying the prompt', () => copyPrompt($, rec, press.surface))} />
            </Box>
          )}
        </Box>,
      )}
    </Box>
  )
}

/** A closed item's status under its list mark, with when: "✓ fixed 2d ago", "◷ snoozed, back in 3d", "⊘ dismissed 1d ago"; a status the plugin doesn't know, as the CLI names it. */
function closedStatus({ Box, Text }: RecsUi, rec: Rec, now: Date): RenderElement {
  const mark = STATUS_MARKS[rec.status] ?? { glyph: '·' }
  const when = rec.at ? ` ${ago(rec.at, now)}` : ''
  const isFixed = rec.status === REC_STATUS.fixed
  const back = rec.snoozed_until ? backIn(rec.snoozed_until, now) : ''
  const words = rec.status === REC_STATUS.snoozed && back ? `snoozed, ${back}` : `${rec.status.replaceAll('_', ' ')}${when}`
  return (
    <Box flexDirection="row" gap="xs">
      <Text color={mark.color} dimColor={!mark.color}>
        {mark.glyph}
      </Text>
      {isFixed ? <Text color="success">{words}</Text> : <Text dimColor>{words}</Text>}
    </Box>
  )
}

/**
 * One snoozed, fixed or dismissed recommendation in full: its status and restore where the CLI can restore it,
 * then its content dimmed, in a border of its mark's color: fixed green, snoozed in the theme's warning, dismissed gray.
 */
function closedCard(t: RecsUi, $: EngineInterface, settings: Settings, rec: Rec, now: Date, surface: RenderSurface): RenderElement {
  const { Box, Button } = t
  const borderColor = STATUS_MARKS[rec.status]?.color ?? TODO_BORDER.borderColor
  return (
    <Box key={`card/${refOf(rec)}`} flexDirection="column" marginTop={1} marginBottom={1} {...TODO_BORDER} borderColor={borderColor}>
      {closedStatus(t, rec, now)}
      {cardBody(
        t,
        rec,
        true,
        surface,
        rec.restorable ? (
          <Box flexDirection="row" marginTop={1}>
            <Button key={`restore/${refOf(rec)}`} label="restore" onPress={() => background($, 'restoring', () => restoreRec($, settings, rec))} />
          </Box>
        ) : null,
      )}
    </Box>
  )
}

/** A fix in progress in full: its status and mark fixed to close it, then its content. */
function inProgressCard(t: RecsUi, $: EngineInterface, settings: Settings, rec: Rec, surface: RenderSurface): RenderElement {
  const { Box, Text, Button } = t
  return (
    <Box key={`card/${refOf(rec)}`} flexDirection="column" marginTop={1} marginBottom={1} {...TODO_BORDER}>
      <Text color="suggestion">◐ fixing</Text>
      {cardBody(
        t,
        rec,
        false,
        surface,
        <Box flexDirection="row" gap="sm" flexWrap="wrap" marginTop={1}>
          {rec.restorable && <Button key={`cancel-fix/${refOf(rec)}`} label="cancel" onPress={() => background($, 'canceling the fix', () => restoreRec($, settings, rec))} />}
          <Button key={`done/${refOf(rec)}`} label="mark fixed" onPress={() => background($, 'marking fixed', () => markRecFixed($, settings, rec))} />
        </Box>,
      )}
    </Box>
  )
}

/**
 * Each status's mark in the list and on its card: the terminal's `statusMark`, but snoozed and dismissed take
 * their filter buttons' ◷ and ⊘, so a row matches its filter. A mark with no color is dim, as dismissed is in the terminal.
 */
const STATUS_MARKS: Record<string, { glyph: string; color?: string }> = {
  [REC_STATUS.inProgress]: { glyph: '◐', color: 'suggestion' },
  [REC_STATUS.open]: { glyph: '·' },
  [REC_STATUS.snoozed]: { glyph: '◷', color: 'warning' },
  [REC_STATUS.fixed]: { glyph: '✓', color: 'success' },
  [REC_STATUS.dismissed]: { glyph: '⊘' },
}

/**
 * One list row: a ▸ on the selected one, the status mark, the name and the tag. A click or the focus ring
 * landing on it selects it, and the selected row is where the ring starts when the pane takes the keyboard.
 */
function row({ Box, Button, Text }: RecsUi, $: EngineInterface, rec: Rec, isSelected: boolean, view: RecsView): RenderElement {
  const mark = STATUS_MARKS[rec.status] ?? { glyph: '·' }
  const weight = isSelected ? 'bold' : undefined
  const isTerminal = view.surface === 'terminal'
  const markText = mark.color ? <Text color={mark.color}>{mark.glyph}</Text> : <Text dimColor>{mark.glyph}</Text>
  // A Button's Text has no width to truncate against, so the terminal cuts the name to the cells the marker, mark and tag
  // leave, by code point so a surrogate pair stays whole; a wide (CJK, emoji) character still counts as one cell.
  const room = Math.max(8, view.columns - 1 - PANE_PADDING_RIGHT - 5 - rec.tag.length)
  const chars = Array.from(rec.name)
  const name = isTerminal && chars.length > room ? `${chars.slice(0, room - 1).join('')}…` : rec.name
  const button = (
    <Button key={`${ROW_PREFIX}${refOf(rec)}`} plain autoFocus={isSelected || undefined} label={rec.name} onPress={press => background($, 'selecting a recommendation', () => clickRec($, refOf(rec), press.surface))}>
      {isTerminal && <Text weight={weight}>{isSelected ? '▸ ' : '  '}</Text>}
      {isTerminal && markText}
      <Text weight={weight}>{isTerminal ? ` ${name}` : name}</Text>
      {rec.tag && <Text dimColor>{` ${rec.tag}`}</Text>}
    </Button>
  )
  if (isTerminal) return button
  // A desktop's proportional font draws "▸ " wider than "  ", and "·" narrower than "✓", so the marker and the status mark each get a fixed column.
  return (
    <Box key={`row-box/${refOf(rec)}`} flexDirection="row">
      <Box width={2} flexShrink={0}>
        <Text color={TEXT_KEYS.brand}>{isSelected ? '▶' : ''}</Text>
      </Box>
      <Box width={2} flexShrink={0}>
        {markText}
      </Box>
      {button}
    </Box>
  )
}

/** The selected item's card: open with its actions, in progress with mark fixed, or closed with restore. */
function detail(t: RecsUi, $: EngineInterface, settings: Settings, rec: Rec, view: RecsView): RenderElement {
  if (rec.status === REC_STATUS.open) return card(t, $, settings, rec, view.replacing === refOf(rec), view.surface)
  if (rec.status === REC_STATUS.inProgress) return inProgressCard(t, $, settings, rec, view.surface)
  return closedCard(t, $, settings, rec, view.now, view.surface)
}

/**
 * The filter buttons' icons: ☐ for todo, a green tick for fixed, a clock face (◷) in warning for snoozed, a dim
 * circled slash (⊘) for dismissed. Text glyphs most fonts carry: ⏲ and ⛔ have no text form in many, and drew blank.
 */
const LIST_FILTERS: { filter: ListFilter; icon: string; color?: string }[] = [
  { filter: 'todo', icon: '☐', color: 'text' },
  ...(['fixed', 'snoozed', 'dismissed'] as const).map(filter => ({ filter, icon: STATUS_MARKS[filter]!.glyph, color: STATUS_MARKS[filter]!.color })),
]

/** The filter a row falls under: todo for open and in progress, else its status. */
function filterOf(rec: Rec): ListFilter | null {
  if (rec.status === REC_STATUS.open || rec.status === REC_STATUS.inProgress) return 'todo'
  return LIST_FILTERS.find(entry => entry.filter === rec.status)?.filter ?? null
}

/**
 * Above the list, a button per filter with its count, 0 included: an on filter is a primary button with a bold
 * label (on a desktop, whose primary is a white pill, a brand label as the open tab's), an off one dim. A toggle
 * first keeps the item whose card is drawn selected, so the card doesn't jump back to one hidden earlier, and drops a pending replace.
 */
function filterBar({ Box, Button, Text }: RecsUi, $: EngineInterface, list: RecList, view: RecsView, selected: Rec | undefined): RenderElement {
  return (
    <Box flexDirection="row" gap="lg" marginTop={1} flexWrap="wrap">
      {LIST_FILTERS.map(({ filter, icon, color }) => {
        const count = list.items.filter(rec => filterOf(rec) === filter).length
        const isOn = view.listFilters[filter]
        const isPrimary = isOn && view.surface === 'terminal'
        const toggle = () =>
          background($, `toggling the ${filter} rows`, async () => {
            if (selected) await writeSelectedRec($, refOf(selected))
            await writeReplacing($, null)
            await toggleListFilter($, filter)
            $.ui.invalidate('ui.render')
          })
        // The icon sits outside the button: the hover highlight would draw over its color.
        return (
          <Box key={filter} flexDirection="row" gap="xs">
            <Text color={color} dimColor={!color}>
              {icon}
            </Text>
            <Button key={`filter/${filter}`} variant={isPrimary ? 'primary' : undefined} dimColor={!isOn} label={`${filter} ${count}`} onPress={toggle}>
              <Text weight={isOn ? 'bold' : undefined} color={isOn && !isPrimary ? TEXT_KEYS.brand : undefined} dimColor={!isOn}>
                {`${filter} ${count}`}
              </Text>
            </Button>
          </Box>
        )
      })}
    </Box>
  )
}

/** The rows the list draws: those whose filter is on, and any with a status no filter names. */
function visibleRecs(list: RecList, view: RecsView): Rec[] {
  return list.items.filter(rec => {
    const filter = filterOf(rec)
    return filter === null || view.listFilters[filter]
  })
}

/**
 * The item whose card is drawn: the selected one while it is listed; once hidden (just snoozed, say), the
 * next listed after it, else the one before; the first when none was selected.
 */
function selectedOf(list: RecList, visible: Rec[], selected: string | null): Rec | undefined {
  const at = list.items.findIndex(rec => refOf(rec) === selected)
  if (at < 0) return visible[0]
  const after = list.items.slice(at).find(rec => visible.includes(rec))
  return after ?? list.items.slice(0, at).findLast(rec => visible.includes(rec))
}

/** The refresh line at the right: how long ago the list was refreshed and ↻, or that it is refreshing. */
function refreshLine({ Box, Text, Button }: RecsUi, $: EngineInterface, settings: Settings, list: RecList, view: RecsView): RenderElement {
  const when = list.refreshed_at ? `updated ${ago(list.refreshed_at, view.now)}` : 'not refreshed yet'
  return (
    <Box flexDirection="row" justifyContent="flex-end" gap="sm">
      <Text dimColor>{view.isRefreshing ? 'refreshing, which can take several minutes…' : when}</Text>
      {!view.isRefreshing && <Button key="refresh" plain label="↻" onPress={() => background($, 'refreshing the recommendations', () => refreshRecs($, settings))} />}
    </Box>
  )
}

/** The Recommendations tab: the refresh line, failed calls, the todo, fixed, snoozed and dismissed filters, the listed items as rows, then the selected one's card. */
export function recsTab(t: RecsUi, $: EngineInterface, settings: Settings, state: RecsState | null, view: RecsView): RenderElement {
  const { Box, Text } = t
  const empty = emptyRecsText(state, 'Refresh')
  if (state?.kind !== 'saved') return <Text dimColor>{empty}</Text>
  const { list } = state
  const visible = visibleRecs(list, view)
  const selected = selectedOf(list, visible, view.selected)
  return (
    <Box flexDirection="column">
      {refreshLine(t, $, settings, list, view)}
      {callProblems(list).map(problem => (
        <Text key={problem.key} color="warning">
          {problem.text}
        </Text>
      ))}
      {(list.notes ?? []).map((note, i) => (
        <Text key={`note/${i}`} dimColor>
          {note}
        </Text>
      ))}
      {empty && (
        <Box marginTop={1}>
          <Text dimColor>{empty}</Text>
        </Box>
      )}
      {list.items.length > 0 && filterBar(t, $, list, view, selected)}
      {list.items.length > 0 && (
        <Box flexDirection="column" marginTop={1} gap={view.surface === 'terminal' ? 0 : 'xs'}>
          {visible.length > 0 ? visible.map(rec => row(t, $, rec, rec === selected, view)) : !empty && <Text dimColor>Nothing listed under the filters that are on.</Text>}
        </Box>
      )}
      {selected && rule(t, view.columns, 'rule/detail', view.surface)}
      {selected && detail(t, $, settings, selected, view)}
    </Box>
  )
}
