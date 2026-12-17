# Terminal design

How the CLI's output is styled, and why it differs from
`@infracost/design-system` where it does. That package is the source for
color; this file records what the terminal changes about applying it.

Everything here lives in `internal/ui`, which draws with
[cliux](https://github.com/infracost/cliux), the terminal UI Infracost's CLIs
share. cliux holds the palette, the marks, the hairline and the keycaps;
`internal/ui` sets Dram's accent and keeps the logo. Nothing outside
`internal/ui` should hold a hex, a glyph or an indent literal, except the
plugin's copy of the fills (see [The plugin](#the-plugin)).

## What the terminal changes

The design system styles a browser. Four of its assumptions do not hold here.

- **No control of the background.** A web surface is `bg.panel`. A terminal
  background is whatever the user set, from `#000000` to `#ffffff`, and the
  CLI cannot read it reliably — detection fails in tmux, screen and over SSH.
- **Text, not fills.** The design system's `solid` stops are fill colors
  behind white text. The CLI almost never fills; it paints colored text on
  the user's background, which is a different contrast problem.
- **No shadows, no subpixel spacing.** The surface model's three archetypes
  (flat, raised, recessed) collapse to one: a box-drawing border. Luminosity
  cannot carry semantic weight when the background is unknown.
- **Width changes under the program.** Layout is columns, resolved per
  writer, not a responsive grid.

## Color

### How a stop is chosen

A role takes its hue's **foreground stop** — `.400` in dark, `.700` in light —
unless the hue's **pinned stop** already clears WCAG AA (4.5:1) on both
reference backgrounds, in which case the pinned brand value wins.

Reference backgrounds are the lightest a terminal realistically gets in each
mode, since a lighter background is the harder case for these foregrounds:
`#282c34` for dark (One Dark, the lightest default among mainstream dark
themes) and `#ffffff` for light (brighter than the design system's own
`#f4f2f0` canvas).

The light `solid` stops are the reason this rule exists rather than "use the
token". Measured as text on white, `amber.500` is 3.73:1 and `red.500` is
3.76:1 — both fail AA. They are correct as button fills and wrong as text.

`TestPaletteMeetsAA` in cliux's `theme/theme_test.go` recomputes every entry
against both references, so the hexes cannot drift below AA unnoticed. It is
the record; the table below is a reading aid.

### The palette

Ratios are against the reference background for that mode.

| Role | Dark | Token | Ratio | Light | Token | Ratio |
| --- | --- | --- | --- | --- | --- | --- |
| brand | `#FC5B9B` | pink.400 | 4.74 | `#4F46E5` | iris.600 | 6.29 |
| info | `#60A5FA` | blue.400 | 5.51 | `#1357A1` | blue.700 | 7.23 |
| success | `#10D9A0` | green.300 | 7.64 | `#06684D` | green.700 | 6.79 |
| warn | `#FFBA08` | amber.200 | 8.19 | `#774F04` | amber.700 | 7.23 |
| fail | `#F66C69` | red.400 | 4.84 | `#A01F1E` | red.700 | 7.75 |
| muted | `#8896B4` | fg.subtle | 4.71 | `#4A4845` | fg.muted | 9.11 |
| text | `#DCDCDC` | fg | 10.21 | `#171512` | fg | 18.22 |

Three entries are the pinned marketing bases, kept because they clear AA:
`green.300`, `amber.200` and `iris.600`. Two stepped one stop lighter in dark
because the pinned value does not: on `#282c34`, `pink.500` measures 3.71 and
`red.500` measures 3.72.

Brand, fail and muted carry under 5% margin in dark. Soft-contrast theme
variants sit lighter still than any default — on Gruvbox soft `#32302f`, brand
is 4.44 and muted 4.42, marginally under AA. Stepping those two one stop
lighter again would fix it and would wash the brand hue out, so they hold.

The brand hue follows `interaction.solid`: pink in dark, iris in light. The
CLI previously shipped a blue-violet in both modes and never showed the brand
hue at all.

### Policy versus stream

Two different questions, kept apart:

- **Policy** — `NO_COLOR` or `--no-color` forbid color everywhere. Only this
  sets the `NO_COLOR` environment variable, which also reaches subprocesses.
- **Stream** — a redirected stdout turns the escape-code helpers off. It must
  not set `NO_COLOR`, because the spinner and prompts draw on stderr, which
  may still be a terminal.

`applyPalette` pushes the resolved background into lipgloss. Without that call
`lipgloss.AdaptiveColor` re-probes the terminal and ignores
`INFRACOST_TERMINAL_BACKGROUND`, so half the output obeys the override and
half does not.

### The plugin

The Claude Code plugin can't tell a light theme from a dark one, and each
mode's hexes fail AA as text in the other (1.5 to 3.0). So it uses the
palette only where a fixed label sits on it: tags and the open tab are filled
with the dark column under `#171512` (light `fg`), 6.1:1 or better on every
fill in any theme. Colored text and unlabeled bars use the Claude Code theme
key for the same role: warn `warning`, fail `error`, info `suggestion`,
success `success`, muted `subtle`, brand `autoAccept`. Tags take `tagStyle`'s
roles. The desktop app draws no fill behind text, so there tags, the open tab
and an on filter are text in their role's theme key, never a palette hex.

The copy is `plugin/hooks/views/palette.ts`.
`TestThePluginFillsMatchThePaletteAndMeetAA` fails if it drifts from cliux's
palette or a fill drops below AA under its label.

## Dram's marks

Five entries come from Dram's site and not the design system. They are in
cliux too: the accent is `theme.Amber`, which `internal/ui` sets, and the
others are shared by every app that uses cliux.

| Entry | Dark | Light | Draws |
| --- | --- | --- | --- |
| accent | `#FFB433` | `#C47710` | the logo's fill, the spinner, bullets, the focus marker, the end of a hairline |
| on accent | `#14150D` | `#14150D` | the label on the Enter key, which is filled with the dark accent on either background |
| band | `#33323B` | `#DCDFE8` | the fill behind a key and behind the focused row |
| rule | `#A9A8A4` | `#67687A` | where a hairline starts |
| rule mid | `#4C4C53` | `#C6C5CA` | a hairline's quiet middle |

The accent and the rules draw marks and lines, never text, so
`TestPaletteMeetsAA` does not cover them. The light accent is 3.5:1 on white.

## Glyphs

One mark per state, with its color bound to it. cliux's `view.Mark` binds them;
`internal/ui/glyphs.go` names each one for Dram: each `Mark` function says
what it means. A bare glyph literal anywhere else is a bug.

Why each glyph, which the code does not say:

`✓` over `✔` because it matches `✗`'s stroke weight. `○` over `⊘` for skipped
because `⊘` reads as forbidden. `MarkDismissed` shares `MarkFail`'s glyph but
is muted: declining something is a choice, not an error.

## Open

- The foreground ladder is two levels (`Muted`, `Dim`) where the design system
  has four (`fg`, `fg.muted`, `fg.subtle`, `fg.faint`). Cards have no internal
  hierarchy as a result.
- `Code` and `Info` resolve to the same color, so inline code, hints and the
  in-progress mark are indistinguishable.
- Color is decided from a single global flag derived from stdout, but
  `internal/ui`'s own printers write to stderr. Closing this means per-writer
  painting at the call sites in `internal/cmds` that still paint stdout-bound
  strings directly.
- Indentation and width arithmetic are still literals at the call sites.
