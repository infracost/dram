import type { ElementTable, RenderElement, RenderNode } from 'claude-code'

import type { TurnNote } from '../status'

export type Ui = Pick<ElementTable, 'Box' | 'Text'>

/** The mark on a figure past its threshold. */
export const WARNING_MARK = '⚠️'

/** The mark on something still in progress. */
export const IN_PROGRESS_MARK = '⏳'

/** What the status says while the first review runs. */
export const REVIEWING = `${IN_PROGRESS_MARK} Dram is reviewing your sessions`

/**
 * A status's Show button: what is new to show, or null for a quiet button, and what a press does. While the
 * first review runs there is nothing to show yet, and the line opens by saying so.
 */
export type Show = { news: string | null; isReviewing?: boolean; onPress: () => void }

/** The pane's right padding in cells, one more than its left so it sits off the edge. */
export const PANE_PADDING_RIGHT = 2

/** The pane's width, in columns, past which tables keep their figures in columns. */
export const WIDE_COLUMNS = 64

/**
 * A turn's status: in the terminal indented under the closing line, on the desktop flush under the last message.
 * Its parts are dim and separated by dots; a part past its threshold alone takes the warning color and mark.
 * Every status ends with a Show button, keyed by `id`. It is dim, and takes the line's one accent color only while
 * there is something new to show, which the line then opens by saying. While the first review runs the line
 * opens with that instead, dim like the rest.
 */
export function statusRow({ Box, Text, Button }: Ui & Pick<ElementTable, 'Button'>, note: TurnNote, indent: number, id: string, show: Show): RenderElement {
  const hasNews = show.news !== null
  let lead: RenderNode = null
  if (hasNews) lead = <Text color="suggestion">{`● ${show.news}`}</Text>
  else if (show.isReviewing) lead = REVIEWING
  return (
    <Box paddingLeft={indent} flexDirection="row" gap="sm">
      <Text size="caption" color="subtle">
        {lead}
        {note.parts.flatMap((part, index) => [
          index > 0 || lead !== null ? ' · ' : '',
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
