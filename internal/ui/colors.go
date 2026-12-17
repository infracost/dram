package ui

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/charmbracelet/lipgloss"
	"github.com/infracost/cliux/theme"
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

var (
	colorDisabled  atomic.Bool
	darkBackground = true // assume dark unless detection says otherwise
)

func init() {
	theme.Configure(theme.Config{Accent: theme.Amber})
	if !colorAllowed() {
		DisableColor()
		applyPalette()
		return
	}
	// Background detection is unreliable in tmux, screen and over SSH.
	switch strings.ToLower(strings.TrimSpace(os.Getenv(backgroundEnv))) {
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

// applyPalette makes lipgloss and cliux use the background found here, so
// neither probes again and both agree.
func applyPalette() {
	lipgloss.SetHasDarkBackground(darkBackground)
	if os.Getenv(backgroundEnv) == "" {
		bg := "light"
		if darkBackground {
			bg = "dark"
		}
		_ = os.Setenv(backgroundEnv, bg)
	}
}

// backgroundEnv overrides background detection, which is unreliable in tmux,
// screen and over SSH. cliux reads it too.
const backgroundEnv = "INFRACOST_TERMINAL_BACKGROUND"

// DisableColor turns off all color output, including lipgloss (via
// NO_COLOR). It is safe to call more than once.
func DisableColor() {
	colorDisabled.Store(true)
	theme.DisableColor()
	_ = os.Setenv("NO_COLOR", "1")
}

// ColorEnabled reports whether color helpers will emit escape codes.
func ColorEnabled() bool { return !colorDisabled.Load() }

// paint returns s in the cliux palette entry c.
func paint(c lipgloss.Color, s string) string { return wrap(fg(string(c)), s) }

func wrap(code, s string) string {
	if colorDisabled.Load() {
		return s
	}
	return code + s + reset
}

// Spirit returns text in Dram's amber, the color of the measure in its glass.
// It is a color and not a state: a warning has its own.
func Spirit(s string) string { return paint(theme.Colors().Accent, s) }

// Brand returns text in the brand color.
func Brand(s string) string { return paint(theme.Colors().Brand, s) }

// BoldBrand is how every heading is painted.
func BoldBrand(s string) string { return Bold(Brand(s)) }

// Info returns text in the info color.
func Info(s string) string { return paint(theme.Colors().Info, s) }

// Code returns text in the color for inline code.
func Code(s string) string { return paint(theme.Colors().Info, s) }

// Muted returns text in the muted color.
func Muted(s string) string { return paint(theme.Colors().Muted, s) }

// Danger returns text in the failure color.
func Danger(s string) string { return paint(theme.Colors().Fail, s) }

// Caution returns text in the warning color.
func Caution(s string) string { return paint(theme.Colors().Warn, s) }

// Positive returns text in the success color.
func Positive(s string) string { return paint(theme.Colors().Success, s) }

// Bold returns text in bold.
func Bold(s string) string { return wrap(boldOn, s) }

// Dim returns text dimmed.
func Dim(s string) string { return wrap(dimOn, s) }

// DarkBackground is the background the palette was built for, so anything
// else that styles output picks the same one rather than probing again.
func DarkBackground() bool { return darkBackground }

// CodeHex is the palette entry inline code is painted in, for renderers that
// take a color rather than an escape code.
func CodeHex() string { return string(theme.Colors().Info) }

// BrandHex is the brand entry, for renderers that take a color.
func BrandHex() string { return string(theme.Colors().Brand) }

// TextHex is the body-text entry, for renderers that take a color.
func TextHex() string { return string(theme.Colors().Text) }

// MutedHex is the muted entry, for renderers that take a color.
func MutedHex() string { return string(theme.Colors().Muted) }

// AccentHex is Dram's amber, for renderers that take a color.
func AccentHex() string { return string(theme.Colors().Accent) }

// BandHex is the tint behind a keycap and behind the focused row of a list.
func BandHex() string { return string(theme.Colors().Band) }
