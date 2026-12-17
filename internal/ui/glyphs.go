package ui

import "github.com/infracost/cliux/view"

// Glyphs are the marks every command draws state with. One mark per state,
// with its color bound to it, so the same state reads the same everywhere.
const (
	GlyphPass      = "✓"
	GlyphFail      = "✗"
	GlyphWarn      = "!"
	GlyphSkip      = "○"
	GlyphProgress  = "◐"
	GlyphHint      = "→"
	GlyphPending   = "·"
	GlyphBullet    = "•"
	GlyphSeparator = "·"
	// GlyphFocus marks the start of the row the keys act on.
	GlyphFocus = "▌"
	// GlyphChecked and GlyphUnchecked are a setting that is on or off.
	GlyphChecked   = "[" + GlyphPass + "]"
	GlyphUnchecked = "[ ]"
	// GlyphUpDown and GlyphLeftRight name the arrow keys in a line of help.
	GlyphUpDown    = "↑↓"
	GlyphLeftRight = "← →"
)

// MarkPass is a check that passed or a step that finished.
func MarkPass() string { return mark(view.Done) }

// MarkFail is a check that failed or a step that could not run.
func MarkFail() string { return mark(view.Failed) }

// MarkWarn is a check that needs attention but did not fail.
func MarkWarn() string { return mark(view.Warned) }

// MarkSkip is a check that was not run, by choice or because it did not apply.
func MarkSkip() string { return mark(view.Skipped) }

// MarkDismissed is a thing the person turned down. It shares GlyphFail but is
// muted, because it is a choice rather than an error.
func MarkDismissed() string { return mark(view.Dismissed) }

// MarkProgress is work that started and has not finished.
func MarkProgress() string { return mark(view.Running) }

// MarkHint points at what to do next.
func MarkHint() string { return gate(view.Arrow()) }

// MarkPending is an item in no particular state yet.
func MarkPending() string { return mark(view.Pending) }

func mark(s view.State) string { return gate(view.Mark(s)) }
