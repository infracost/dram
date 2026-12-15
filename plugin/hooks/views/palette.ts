import type { ThemeKey } from 'claude-code'

/**
 * The terminal's dark palette (`internal/ui/colors.go`), for labeled fills only. The plugin can't tell a
 * light theme from a dark one, and each hex fails AA as text in the other mode. As a fill under
 * `ON_FILL` it clears AA in any theme, so text and unlabeled bars keep the person's theme keys.
 */
export const FILL = { brand: '#FC5B9B', info: '#60A5FA', success: '#10D9A0', warn: '#FFBA08' } as const

/** The label on a fill: the terminal's light-mode fg, 6.1:1 or better on every `FILL`. */
export const ON_FILL = '#171512'

export type Role = keyof typeof FILL

/** Each role as text, where the desktop draws no fill: the theme's key, which reads in light and dark. */
export const TEXT_KEYS: Record<Role, ThemeKey> = { brand: 'autoAccept', info: 'suggestion', success: 'success', warn: 'warning' }

/** A recommendation's kind in the role the terminal's `tagStyle` gives it; any other kind is brand. */
export const TAG_ROLES: Record<string, Role> = { script: 'info', instructions: 'info', config: 'success', model: 'warn' }
