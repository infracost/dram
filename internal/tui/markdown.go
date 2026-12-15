package tui

import (
	"strings"
	"sync"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/ansi"
	"github.com/charmbracelet/glamour/styles"
	x "github.com/charmbracelet/x/ansi"

	"github.com/infracost/dram/internal/ui"
)

// segment is one run of lines from a body, either a fenced block or the prose
// between fences.
type segment struct {
	body   string
	fenced bool
}

// bar is drawn down the left of a fenced block, so a literal block reads as
// deliberate rather than as text that failed to render.
const bar = "│ "

// renderer is built once: it compiles a style and a syntax theme, which is
// too much to redo every time the cursor moves.
var renderer = sync.OnceValue(func() *glamour.TermRenderer {
	// Wrapping is the pane's job, since its width changes with the window.
	r, err := glamour.NewTermRenderer(glamour.WithStyles(style()), glamour.WithWordWrap(0))
	if err != nil {
		return nil
	}
	return r
})

// Markdown renders body for a pane width columns wide. A body that will not
// render is shown as it was written, since unrendered text still reads.
func Markdown(body string, width int) string {
	body = strings.TrimRight(body, "\n")
	if body == "" {
		return ""
	}
	r := renderer()
	if r == nil {
		return wrapped(body, width)
	}
	parts := []string{}
	for _, seg := range segments(body) {
		source, room := prose(seg.body), width
		if seg.fenced {
			source, room = seg.body, width-len(bar)
		}
		out, err := r.Render(source)
		if err != nil {
			return wrapped(body, width)
		}
		out = wrapped(strings.Trim(out, "\n"), room)
		if seg.fenced {
			out = barred(out)
		}
		parts = append(parts, out)
	}
	return strings.Join(parts, "\n")
}

// style keeps glamour's layout but repaints every role from the app's
// palette. Text sits flush with its label, and fenced blocks stay flush so
// the bar can take the margin.
func style() ansi.StyleConfig {
	flush := uint(0)
	if !ui.ColorEnabled() {
		s := styles.NoTTYStyleConfig
		s.Document.Margin = &flush
		return s
	}
	s := styles.LightStyleConfig
	if ui.DarkBackground() {
		s = styles.DarkStyleConfig
	}
	brand, code, muted, text := ui.BrandHex(), ui.CodeHex(), ui.MutedHex(), ui.TextHex()
	on := true
	s.Document.Margin = &flush

	s.Document.Color = &text
	s.Paragraph.Color = &text
	s.Emph.Color = &text
	s.Strong.Color = &text

	// Headings carry the brand. H6 sets its own color and clears bold, so
	// every level is set rather than left to inherit from Heading.
	s.Heading.Color, s.Heading.Bold = &brand, &on
	for _, h := range []*ansi.StyleBlock{&s.H1, &s.H2, &s.H3, &s.H4, &s.H5, &s.H6} {
		h.Color, h.Bold, h.BackgroundColor = &brand, &on, nil
	}
	// H1's " " prefix and suffix pad a background fill that is now gone;
	// without this it loses its marker and sits a space out from H2-H6.
	s.H1.Prefix, s.H1.Suffix = "# ", ""

	s.Link.Color, s.LinkText.Color = &code, &code
	s.Item.Color, s.Enumeration.Color = &muted, &muted
	s.BlockQuote.Color, s.HorizontalRule.Color = &muted, &muted

	s.Code.Color = &code
	s.Code.BackgroundColor = nil
	s.Code.Bold = &on
	s.CodeBlock.Margin = &flush
	return s
}

// segments splits body at its fences, keeping the fence lines with the block
// they open. A fence left open at the end is closed, so it still renders.
func segments(body string) []segment {
	out := []segment{}
	cur, fenced := []string{}, false
	flush := func() {
		if len(cur) > 0 {
			out = append(out, segment{body: strings.Join(cur, "\n"), fenced: fenced})
			cur = nil
		}
	}
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "```") {
			cur = append(cur, line)
			continue
		}
		if fenced {
			cur = append(cur, line)
			flush()
			fenced = false
			continue
		}
		flush()
		fenced = true
		cur = append(cur, line)
	}
	if fenced {
		cur = append(cur, "```")
	}
	flush()
	return out
}

// barred draws the bar down the left of every line of a rendered block,
// less the blank lines a margin leaves at either end.
func barred(block string) string {
	lines := strings.Split(block, "\n")
	for len(lines) > 0 && strings.TrimSpace(x.Strip(lines[0])) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(x.Strip(lines[len(lines)-1])) == "" {
		lines = lines[:len(lines)-1]
	}
	for i, line := range lines {
		lines[i] = ui.Muted(bar) + line
	}
	return strings.Join(lines, "\n")
}

// prose caps a line's indent below the four spaces that make a code block:
// a pack indents to set a passage apart, not to quote code.
func prose(body string) string {
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		if rest := strings.TrimLeft(line, " "); len(line)-len(rest) >= 4 {
			lines[i] = "  " + rest
		}
	}
	return strings.Join(lines, "\n")
}

// wrapped folds text to the pane, counting what is seen rather than the
// escape codes in it.
func wrapped(body string, width int) string {
	return x.Wrap(body, max(20, width), "")
}
