import type { Limit } from '../types'

export const capitalized = (text: string) => text.charAt(0).toUpperCase() + text.slice(1)

export const dollars = (usd: number) => (usd < 10 ? `$${usd.toFixed(2)}` : `$${Math.round(usd).toLocaleString('en-US')}`)
export const thousands = (tokens: number) => `${Math.round(tokens / 1000)}k`
export const percentText = (value: number) => `${Math.round(value)}%`
export const shortDate = (when: Date) => when.toLocaleDateString('en-US', { month: 'short', day: 'numeric' })
export const dayOf = (iso: string) => shortDate(new Date(iso))

/** A reset today shows its time, as a five-hour window's does; a later one its date. */
export const resetLabel = (when: Date, now: Date) =>
  when.toDateString() === now.toDateString() ? when.toLocaleTimeString('en-US', { hour: 'numeric', minute: '2-digit' }) : shortDate(when)

/** "1 session" or "3 sessions". */
export const units = (count: number, unit: string) => `${count} ${unit}${count === 1 ? '' : 's'}`

/** The next round step above a figure, so "Remind me at" names a number the developer expects. */
export const nextStep = (value: number, step: number) => (Math.floor(value / step) + 1) * step

/** "Weekly plan 5% used, resets Nov 2". */
export const limitText = (limit: Limit) => `${limit.label} ${Math.round(limit.percent)}% used${limit.resetsOn ? `, resets ${limit.resetsOn}` : ''}`
