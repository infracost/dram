import type { EngineInterface } from 'claude-code'

import type { Snapshot } from '../types'
import type { Settings } from './state'
import { writeHeld } from './store'

/** The request to send the budget's owner when no exception link is set. The prompt isn't in it. */
export const exceptionRequest = (latest: Snapshot) =>
  `My AI budget is used up${latest.budget?.resetsOn ? `, and it resets ${latest.budget.resetsOn}` : ''}. Could I have an exception so I can keep working?`

/**
 * Whether the session runs on the fallback model: its alias as a whole part of the model's id ("sonnet" in
 * "claude-sonnet-4-5"), or a full id the model's id extends with a date or context size.
 */
export async function isOnFallback($: EngineInterface, settings: Settings) {
  const fallback = settings.fallbackModel?.toLowerCase()
  if (!fallback) return false
  const model = (await $.session.model()).toLowerCase()
  return model.split('-').includes(fallback) || (model.startsWith(fallback) && /^([-[]|$)/.test(model.slice(fallback.length)))
}

/**
 * Switches the session to the fallback model, then sends the draft as it now reads. The plugin's own
 * submit skips its enforcement hook, so the prompt is sent only once the switch is confirmed; a failed
 * switch leaves it as a draft.
 */
export async function sendOnFallback($: EngineInterface, settings: Settings, heldText: string) {
  if (!settings.fallbackModel) return
  const text = (await $.prompt.read()).text || heldText
  try {
    await $.command.run({ command: 'model', args: settings.fallbackModel })
    if (!(await isOnFallback($, settings))) throw new Error(`the model is still ${await $.session.model()}`)
    await writeHeld($, null)
    await $.prompt.fill({ text: '' })
    await $.prompt.submit({ text, asUser: true })
  } catch (error) {
    $.ui.log(`could not send on ${settings.fallbackModel}: ${String(error)}`)
    await $.prompt.fill({ text })
    $.ui.toast(`Couldn't switch to ${settings.fallbackModel}; your prompt is still a draft.`)
  }
}
