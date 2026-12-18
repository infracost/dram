package ui

import (
	"os"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/infracost/cliux/theme"
	"github.com/stretchr/testify/assert"
)

// applyPalette must push the resolved background into lipgloss, or
// AdaptiveColor re-probes and ignores INFRACOST_TERMINAL_BACKGROUND.
func TestApplyPaletteSyncsLipgloss(t *testing.T) {
	saved := darkBackground
	t.Cleanup(func() { darkBackground = saved; applyPalette() })

	for _, dark := range []bool{false, true} {
		darkBackground = dark
		applyPalette()
		assert.Equal(t, dark, lipgloss.HasDarkBackground())
	}
}

// colorAllowed answers policy only. Under go test stdout is not a terminal,
// so a true result proves the stream check is no longer folded into it.
func TestColorAllowedIgnoresStdout(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	assert.False(t, isTerminal(os.Stdout))
	assert.True(t, colorAllowed())
}

func TestColorAllowedHonorsNoColor(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	assert.False(t, colorAllowed())
}

// The hex accessors feed renderers that take a color rather than an escape
// code, so they must be cliux's palette for the background in use.
func TestHexAccessorsAreThePalette(t *testing.T) {
	c := theme.Colors()
	assert.Equal(t, string(c.Brand), BrandHex())
	assert.Equal(t, string(c.Info), CodeHex())
	assert.Equal(t, string(c.Muted), MutedHex())
	assert.Equal(t, string(c.Text), TextHex())
	assert.Equal(t, string(c.Band), BandHex())
	assert.Equal(t, string(theme.Amber.Dark), AccentHex(), "tests run on the default dark background")
}

// cliux must use the background found here, so lipgloss and cliux agree.
func TestTheBackgroundReachesCliux(t *testing.T) {
	want := "light"
	if DarkBackground() {
		want = "dark"
	}
	assert.Equal(t, want, os.Getenv(backgroundEnv))
}
