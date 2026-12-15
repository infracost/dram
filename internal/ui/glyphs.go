package ui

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
func MarkPass() string { return Positive(GlyphPass) }

// MarkFail is a check that failed or a step that could not run.
func MarkFail() string { return Danger(GlyphFail) }

// MarkWarn is a check that needs attention but did not fail.
func MarkWarn() string { return Caution(GlyphWarn) }

// MarkSkip is a check that was not run, by choice or because it did not apply.
func MarkSkip() string { return Muted(GlyphSkip) }

// MarkDismissed is a thing the person turned down. It shares GlyphFail but is
// muted, because it is a choice rather than an error.
func MarkDismissed() string { return Muted(GlyphFail) }

// MarkProgress is work that started and has not finished.
func MarkProgress() string { return Info(GlyphProgress) }

// MarkHint points at what to do next.
func MarkHint() string { return Info(GlyphHint) }

// MarkPending is an item in no particular state yet.
func MarkPending() string { return Muted(GlyphPending) }
