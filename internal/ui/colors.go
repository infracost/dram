package ui

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/charmbracelet/lipgloss"
)

// Brand palette, one set for dark terminals and one for light. Every entry is
// a design-system token; see docs/terminal-design.md for how each was chosen.
const (
	hexBrandDark   = "#FC5B9B" // pink.400
	hexInfoDark    = "#60A5FA" // blue.400
	hexSuccessDark = "#10D9A0" // green.300
	hexWarnDark    = "#FFBA08" // amber.200
	hexFailDark    = "#F66C69" // red.400
	hexMutedDark   = "#8896B4" // fg.subtle
	hexTextDark    = "#DCDCDC" // fg

	hexBrandLight   = "#4F46E5" // iris.600
	hexInfoLight    = "#1357A1" // blue.700
	hexSuccessLight = "#06684D" // green.700
	hexWarnLight    = "#774F04" // amber.700
	hexFailLight    = "#A01F1E" // red.700
	hexMutedLight   = "#4A4845" // fg.muted
	hexTextLight    = "#171512" // fg

	// Dram's own marks, from its site and not the design system: the amber,
	// the ink set on it, the tint behind a key or the focused row, and the two
	// grays a hairline runs through. The amber and the grays draw marks and
	// rules, never text, so they are not held to the text contrast the
	// entries above meet.
	hexAccentDark   = "#FFB433"
	hexAccentLight  = "#C47710"
	hexOnAccent     = "#14150D"
	hexBandDark     = "#33323B"
	hexBandLight    = "#DCDFE8"
	hexRuleDark     = "#A9A8A4"
	hexRuleLight    = "#67687A"
	hexRuleMidDark  = "#4C4C53"
	hexRuleMidLight = "#C6C5CA"
)

const (
	reset  = "\x1b[0m"
	boldOn = "\x1b[1m"
	dimOn  = "\x1b[2m"
)

// fg is the truecolor foreground escape for a "#RRGGBB" palette entry.
func fg(hex string) string {
	n, _ := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", n>>16, n>>8&0xff, n&0xff)
}

// Escape codes for the active palette, set once the background is known.
var (
	failCode    string
	warnCode    string
	successCode string
	brandCode   string
	infoCode    string
	mutedCode   string
	accentCode  string
)

var (
	colorDisabled  atomic.Bool
	darkBackground = true // assume dark unless detection says otherwise
)

func init() {
	if !colorAllowed() {
		DisableColor()
		applyPalette()
		return
	}
	// Background detection is unreliable in tmux, screen and over SSH.
	switch strings.ToLower(strings.TrimSpace(os.Getenv("INFRACOST_TERMINAL_BACKGROUND"))) {
	case "light":
		darkBackground = false
	case "dark":
		darkBackground = true
	default:
		darkBackground = lipgloss.HasDarkBackground()
	}
	// A redirected stdout turns these helpers off but must not set NO_COLOR:
	// the spinner and prompts draw on stderr, which may still be a terminal.
	if !isTerminal(os.Stdout) {
		colorDisabled.Store(true)
	}
	applyPalette()
}

// colorAllowed is false under NO_COLOR or --no-color, which forbid color
// everywhere rather than on one stream.
func colorAllowed() bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	// Read --no-color here because cobra parses flags after the help template
	// has already rendered.
	for _, arg := range os.Args[1:] {
		if arg == "--no-color" {
			return false
		}
		if v, ok := strings.CutPrefix(arg, "--no-color="); ok && v != "false" && v != "0" {
			return false
		}
	}
	return true
}

func applyPalette() {
	fail, warn, success, brand, info, muted := hexFailLight, hexWarnLight, hexSuccessLight, hexBrandLight, hexInfoLight, hexMutedLight
	if darkBackground {
		fail, warn, success, brand, info, muted = hexFailDark, hexWarnDark, hexSuccessDark, hexBrandDark, hexInfoDark, hexMutedDark
	}
	failCode, warnCode, successCode = fg(fail), fg(warn), fg(success)
	brandCode, infoCode, mutedCode = fg(brand), fg(info), fg(muted)
	accentCode = fg(AccentHex())
	// Without this lipgloss re-probes, so AdaptiveColor ignores the override
	// INFRACOST_TERMINAL_BACKGROUND was set to apply.
	lipgloss.SetHasDarkBackground(darkBackground)
}

// DisableColor turns off all color output, including lipgloss (via
// NO_COLOR). It is safe to call more than once.
func DisableColor() {
	colorDisabled.Store(true)
	_ = os.Setenv("NO_COLOR", "1")
}

// ColorEnabled reports whether color helpers will emit escape codes.
func ColorEnabled() bool { return !colorDisabled.Load() }

func wrap(code, s string) string {
	if colorDisabled.Load() {
		return s
	}
	return code + s + reset
}

// Spirit returns text in Dram's amber, the color of the measure in its glass.
// It is a color and not a state: a warning has its own.
func Spirit(s string) string { return wrap(accentCode, s) }

// Brand returns text in the brand color.
func Brand(s string) string { return wrap(brandCode, s) }

// BoldBrand is how every heading is painted.
func BoldBrand(s string) string { return Bold(Brand(s)) }

// Info returns text in the info color.
func Info(s string) string { return wrap(infoCode, s) }

// Code returns text in the color for inline code.
func Code(s string) string { return wrap(infoCode, s) }

// Muted returns text in the muted color.
func Muted(s string) string { return wrap(mutedCode, s) }

// Danger returns text in the failure color.
func Danger(s string) string { return wrap(failCode, s) }

// Caution returns text in the warning color.
func Caution(s string) string { return wrap(warnCode, s) }

// Positive returns text in the success color.
func Positive(s string) string { return wrap(successCode, s) }

// Bold returns text in bold.
func Bold(s string) string { return wrap(boldOn, s) }

// Dim returns text dimmed.
func Dim(s string) string { return wrap(dimOn, s) }

// DarkBackground is the background the palette was built for, so anything
// else that styles output picks the same one rather than probing again.
func DarkBackground() bool { return darkBackground }

// CodeHex is the palette entry inline code is painted in, for renderers that
// take a color rather than an escape code.
func CodeHex() string { return hexFor(hexInfoDark, hexInfoLight) }

// BrandHex is the brand entry, for renderers that take a color.
func BrandHex() string { return hexFor(hexBrandDark, hexBrandLight) }

// TextHex is the body-text entry, for renderers that take a color.
func TextHex() string { return hexFor(hexTextDark, hexTextLight) }

// MutedHex is the muted entry, for renderers that take a color.
func MutedHex() string { return hexFor(hexMutedDark, hexMutedLight) }

// AccentHex is Dram's amber, for renderers that take a color.
func AccentHex() string { return hexFor(hexAccentDark, hexAccentLight) }

// BandHex is the tint behind a keycap and behind the focused row of a list.
func BandHex() string { return hexFor(hexBandDark, hexBandLight) }

// hexFor picks the entry for the background the palette was built for.
func hexFor(dark, light string) string {
	if darkBackground {
		return dark
	}
	return light
}
