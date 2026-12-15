import type { ElementTable, RenderElement } from 'claude-code'

import type { TurnNote } from '../status'
import { units } from '../text'

export type Ui = Pick<ElementTable, 'Box' | 'Text'>

/** The mark on a figure past its threshold. */
export const WARNING_MARK = '⚠️'

/** A status's Show button: how many recommendations the person hasn't looked at yet, none for a quiet button, and what a press does. */
export type Show = { unseenRecs: number; onPress: () => void }

/** The pane's right padding in cells, one more than its left so it sits off the edge. */
export const PANE_PADDING_RIGHT = 2

/** The pane's width, in columns, past which tables keep their figures in columns. */
export const WIDE_COLUMNS = 64

/**
 * A turn's status: in the terminal indented under the closing line, on the desktop flush under the last message.
 * Its parts are dim and separated by dots; a part past its threshold alone takes the warning color and mark.
 * Every status ends with a Show button, keyed by `id`. It is dim, and takes the line's one accent color only while
 * there are recommendations the person hasn't looked at, which the line then opens by saying.
 */
export function statusRow({ Box, Text, Button }: Ui & Pick<ElementTable, 'Button'>, note: TurnNote, indent: number, id: string, show: Show): RenderElement {
  const hasNews = show.unseenRecs > 0
  return (
    <Box paddingLeft={indent} flexDirection="row" gap="sm">
      <Text size="caption" color="subtle">
        {hasNews && <Text color="suggestion">{`● ${units(show.unseenRecs, 'recommendation')} ready`}</Text>}
        {note.parts.flatMap((part, index) => [
          index > 0 || hasNews ? ' · ' : '',
          part.isWarning ? <Text color="warning">{`${WARNING_MARK} ${part.text}`}</Text> : part.text,
        ])}
      </Text>
      <Button key={`show/${id}`} plain onPress={show.onPress}>
        <Text size="caption" color={hasNews ? 'suggestion' : 'subtle'}>Show</Text>
      </Button>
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
