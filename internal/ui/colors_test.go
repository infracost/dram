package ui

import (
	"os"
	"testing"

	"github.com/charmbracelet/lipgloss"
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
// code, so they must track the background the palette was built for.
func TestHexAccessorsTrackBackground(t *testing.T) {
	saved := darkBackground
	t.Cleanup(func() { darkBackground = saved; applyPalette() })

	darkBackground = true
	assert.Equal(t, hexBrandDark, BrandHex())
	assert.Equal(t, hexInfoDark, CodeHex())
	assert.Equal(t, hexMutedDark, MutedHex())
	assert.Equal(t, hexTextDark, TextHex())

	darkBackground = false
	assert.Equal(t, hexBrandLight, BrandHex())
	assert.Equal(t, hexInfoLight, CodeHex())
	assert.Equal(t, hexMutedLight, MutedHex())
	assert.Equal(t, hexTextLight, TextHex())
}
