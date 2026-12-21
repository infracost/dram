import type { ElementTable, EngineInterface, RenderElement } from 'claude-code'

import type { Rec } from '../../types'
import { exceptionRequest, sendOnFallback } from '../exception'
import { snoozeRec } from '../reader/recs'
import { background, type Settings } from '../state'
import { readBudgetRemindAt, readHeld, readHint, readIsBudgetDismissed, readSnapshot, writeBudgetRemindAt, writeHeld, writeHint, writeIsBudgetDismissed } from '../store'
import { capitalized, limitText, nextStep, units } from '../text'
import { bandFrame, meter } from './kit'
import { FILL, ON_FILL, TEXT_KEYS } from './palette'


type Kit = Pick<ElementTable, 'Box' | 'Text' | 'Button' | 'Link'>
type Action = { key: string; label: string; onPress: () => unknown }

/** A warning band whose first action is primary, with a dismiss button at the end. */
function nudgeBand(t: Kit, headline: string, percent: number, advice: string, actions: Action[], dismiss: () => unknown): RenderElement {
  const { Box, Text, Button } = t
  return bandFrame(t, 'warning', headline, [
    meter(t, percent, '60%', 'warning'),
    <Text>{advice}</Text>,
    <Box flexDirection="row" gap="sm">
      {actions.map((action, index) => (
        <Button key={action.key} hotkey={String(index + 1)} variant={index === 0 ? 'primary' : undefined} label={`${index + 1} ${action.label}`} onPress={action.onPress} />
      ))}
      <Button key="dismiss" role="dismiss" label="Dismiss" onPress={dismiss} />
    </Box>,
  ])
}

/**
 * What the hint band tells its caller: its recommendation drawn, shown with Show, or hidden with Hide.
 * Show and Snooze clear the band too, which is not hiding it.
 */
export type HintCalls = { drawn: (rec: Rec) => void; show: (rec: Rec) => void; hidden: (rec: Rec) => void }

/** One line naming the recommendation a prompt looks related to: it describes the prompt, never the person. */
function hintBand(t: Kit, $: EngineInterface, settings: Settings, rec: Rec, calls: HintCalls): RenderElement {
  const { Box, Text, Button } = t
  const hide = () => writeHint($, null)
  return (
    <Box flexDirection="column" borderStyle="round" borderColor={FILL.brand} paddingX={1}>
      <Box flexDirection="row" justifyContent="space-between">
        <Text>
          <Text weight="bold" color={ON_FILL} backgroundColor={FILL.brand}>{' Recommendation: '}</Text>
          <Text weight="bold" color={TEXT_KEYS.brand}>{` ${rec.name}`}</Text>
          <Text color="text-muted">{' · related to this prompt'}</Text>
        </Text>
        <Text dimColor>Infracost</Text>
      </Box>
      <Box flexDirection="row" gap="sm">
        <Button key="show" hotkey="1" variant="primary" label="1 Show" onPress={() => (calls.show(rec), hide())} />
        <Button key="snooze" hotkey="2" label="2 Snooze" onPress={() => background($, 'snoozing', async () => (await snoozeRec($, settings, rec, true)) && (await hide()))} />
        <Button key="hide" role="dismiss" label="Hide" onPress={() => (calls.hidden(rec), hide())} />
      </Box>
    </Box>
  )
}

/**
 * The band above the prompt, or null for none: a prompt held by an enforced budget, else the budget past
 * its warning, else a recommendation the latest prompt looks related to; `hint` is told what becomes of that one.
 */
export async function aboveBand($: EngineInterface, t: Kit, settings: Settings, openSummary: () => void, hint: HintCalls): Promise<RenderElement | null> {
  const { Box, Text, Button, Link } = t
  const hinted = await readHint($)
  const hintedBand = () => {
    if (!hinted || settings.hintLevel !== 'suggest') return null
    hint.drawn(hinted)
    return hintBand(t, $, settings, hinted, hint)
  }
  const latest = await readSnapshot($)
  if (!latest) return hintedBand()
  const budget = latest.budget

  const heldText = await readHeld($)
  if (heldText !== null) {
    const resets = budget?.resetsOn ? ` until it resets ${budget.resetsOn}` : ''
    const fallback = settings.fallbackModel
    const ask = `Ask ${settings.budgetOwner} for an exception`
    const actions: Action[] = [
      ...(fallback ? [{ key: 'fallback', label: `Send on ${capitalized(fallback)}`, onPress: () => background($, 'sending on the fallback model', () => sendOnFallback($, settings, heldText)) }] : []),
      ...(settings.exceptionUrl ? [] : [{ key: 'exception', label: ask, onPress: () => $.ui.toast(`Ask ${settings.budgetOwner}: "${exceptionRequest(latest)}"`) }]),
      { key: 'summary', label: 'Show summary', onPress: openSummary },
    ]
    const unless = fallback ? `, except on ${capitalized(fallback)}` : ''
    return bandFrame(t, 'error', '✗ Budget used up. Your prompt is kept as a draft.', [
      meter(t, 100, '60%', 'error'),
      <Text>{`Your team holds new prompts at 100% of the budget${resets}${unless}. ${capitalized(settings.budgetOwner)} grants exceptions.`}</Text>,
      ...(settings.exceptionUrl ? [<Text><Link href={settings.exceptionUrl}>{ask}</Link></Text>] : []),
      <Box flexDirection="row" gap="sm">
        {actions.map((action, index) => (
          <Button key={action.key} hotkey={String(index + 1)} variant={index === 0 ? 'primary' : undefined} label={`${index + 1} ${action.label}`} onPress={action.onPress} />
        ))}
        <Button key="keep" role="dismiss" label="Keep editing" onPress={() => writeHeld($, null)} />
      </Box>,
    ])
  }

  const budgetAt = (await readBudgetRemindAt($)) ?? settings.budgetWarnPercent
  if (budget && settings.budgetLevel !== 'monitor' && budget.percent >= budgetAt && !(await readIsBudgetDismissed($))) {
    const remindAt = Math.min(100, nextStep(budget.percent, 10))
    const unpriced = budget.kind === 'monthly' && latest.unpricedRecords ? ` ${units(latest.unpricedRecords, 'usage record')} ${latest.unpricedRecords === 1 ? 'has' : 'have'} no price and ${latest.unpricedRecords === 1 ? "isn't" : "aren't"} counted.` : ''
    return nudgeBand(
      t,
      `▲ ${limitText(budget)}`,
      budget.percent,
      `Shorter sessions and a smaller model for routine work stretch what's left.${unpriced}`,
      [
        { key: 'summary', label: 'Show summary', onPress: openSummary },
        ...(remindAt < 100 ? [{ key: 'remind', label: `Remind me at ${remindAt}%`, onPress: () => writeBudgetRemindAt($, remindAt) }] : []),
      ],
      () => writeIsBudgetDismissed($, true),
    )
  }

  return hintedBand()
}
