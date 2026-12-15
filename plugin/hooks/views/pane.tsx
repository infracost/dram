import type { ElementTable, EngineInterface, RenderElement, RenderSurface } from 'claude-code'

import { policySentence } from '../budget'
import { checked } from '../reader/report'
import { spendFailedText, stateText, summaryOf } from '../report/summary'
import type { Settings } from '../state'
import { readIsRecsRefreshing, readIsSpendFailed, readPaneTab, readRecs, readReplacing, readReport, readListFilters, readSelectedRec, readSnapshot } from '../store'
import { dollars, limitText } from '../text'
import { meter, PANE_PADDING_RIGHT, WIDE_COLUMNS } from './kit'
import { recsSection, recsTab, tabBar } from './recs'

type PaneProps = { bodyColumns: number }

type PaneUi = Pick<ElementTable, 'Box' | 'Text' | 'Link' | 'Button'>

/** The summary pane: a tab bar over the Summary tab or the Recommendations tab. */
export async function summaryPane($: EngineInterface, t: PaneUi, props: PaneProps, surface: RenderSurface, settings: Settings): Promise<RenderElement> {
  const { Box } = t
  const tab = await readPaneTab($)
  const now = await $.clock.now()
  const body =
    tab === 'recs'
      ? recsTab(t, $, settings, await readRecs($), {
          now: new Date(now),
          columns: props.bodyColumns,
          surface,
          isRefreshing: await readIsRecsRefreshing($, now),
          selected: await readSelectedRec($),
          listFilters: await readListFilters($),
          replacing: await readReplacing($),
        })
      : await summaryTab($, t, props, surface, settings)
  return (
    <Box flexDirection="column" paddingLeft={1} paddingRight={PANE_PADDING_RIGHT}>
      {tabBar(t, $, settings, tab, props.bodyColumns, surface)}
      <Box flexDirection="column">
        {body}
      </Box>
    </Box>
  )
}

/** The Summary tab: the last run's period and sessions, the budget, the top recommendations and Spend. */
async function summaryTab($: EngineInterface, t: PaneUi, props: PaneProps, surface: RenderSurface, settings: Settings): Promise<RenderElement> {
  const { Box, Text } = t
  const latest = await readSnapshot($)
  if (!latest) return <Text dimColor>No figures yet; send a prompt first.</Text>
  const state = checked(await readReport($))
  const spendFailed = spendFailedText(latest, await readIsSpendFailed($), settings)
  const isWide = props.bodyColumns >= WIDE_COLUMNS
  const metered = latest.budget ?? latest.plan
  const percent = latest.budget?.percent ?? 0
  const tone = percent >= 100 ? 'error' : percent >= settings.budgetWarnPercent ? 'warning' : 'subtle'
  // A desktop's lines are taller and its text lighter, so its sections get more air between them.
  const heading = (text: string) => (
    <Box marginTop={surface === 'terminal' ? 1 : 2} marginBottom={surface === 'terminal' ? 0 : 'xs'}>
      <Text weight="bold" size="heading">{text}</Text>
    </Box>
  )
  const header = !state ? 'Reading your report…' : state.kind === 'saved' ? summaryOf(state.report, new Date(await $.clock.now())).header : stateText(state.kind)

  return (
    <Box flexDirection="column">
      <Text dimColor>{header}</Text>
      {metered && (
        <Box flexDirection="column" marginTop={1}>
          <Box flexDirection="row" gap="sm">
            <Box flexShrink={0}>{meter(t, metered.percent, isWide ? 28 : 16, tone)}</Box>
            <Text tabular wrap="truncate-end">{` ${limitText(metered)}`}</Text>
          </Box>
          {latest.budget && <Text dimColor>{policySentence(settings, latest.budget.kind === 'monthly')}</Text>}
        </Box>
      )}
      {latest.budget && latest.plan && <Text dimColor>{limitText(latest.plan)}</Text>}

      {spendFailed && <Text color="warning">{spendFailed}</Text>}

      {recsSection(t, $, settings, await readRecs($), heading, surface)}

      {heading('Spend')}
      <Text>{latest.monthUsd !== undefined ? `${dollars(latest.monthUsd)} at API price this month, across your agents.` : `${dollars(latest.sessionUsd)} this session.`}</Text>
    </Box>
  )
}
