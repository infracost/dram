import type { ElementTable, RenderElement } from 'claude-code'

import type { TurnNote } from '../status'

export type Ui = Pick<ElementTable, 'Box' | 'Text'>

/** The pane's right padding in cells, one more than its left so it sits off the edge. */
export const PANE_PADDING_RIGHT = 2

/** The pane's width, in columns, past which tables keep their figures in columns. */
export const WIDE_COLUMNS = 64

/** A turn's status: in the terminal indented under the closing line, on the desktop flush under the last message. */
export function statusRow({ Box, Text }: Ui, note: TurnNote, indent: number): RenderElement {
  return (
    <Box paddingLeft={indent}>
      <Text size="caption" color={note.isWarning ? 'warning' : 'subtle'}>
        {note.isWarning ? '◐ ' : ''}
        {note.status}
      </Text>
    </Box>
  )
}

/** A bar filled to `percent`, drawn as boxes with background colors so it is one solid shape on every surface. */
export function meter({ Box, Text }: Ui, percent: number, width: number | string, color: 'warning' | 'error' | 'subtle'): RenderElement {
  const filled = Math.round(Math.max(0, Math.min(100, percent)))
  return (
    <Box flexDirection="row" width={width} flexShrink={1} backgroundColor="promptBorder">
      {filled > 0 && (
        <Box width={`${filled}%`} backgroundColor={color}>
          <Text> </Text>
        </Box>
      )}
      <Box flexGrow={1}>
        <Text> </Text>
      </Box>
    </Box>
  )
}

/** A bordered band with a headline and Infracost's name at the right. */
export function bandFrame({ Box, Text }: Ui, tone: 'warning' | 'error', headline: string, children: RenderElement[]): RenderElement {
  return (
    <Box flexDirection="column" gap="sm" borderStyle={tone === 'error' ? 'double' : 'round'} borderColor={tone} paddingX={1}>
      <Box flexDirection="row" justifyContent="space-between">
        <Text color={tone} weight="bold">{headline}</Text>
        <Text dimColor>Infracost</Text>
      </Box>
      {children}
    </Box>
  )
}
