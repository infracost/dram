package ui

import (
	"math"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/infracost/cliux/theme"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// aa is the WCAG AA ratio for body text. Every palette entry paints text
// somewhere, so each one is held to it.
const aa = 4.5

// onFill is cliux's light-background text color, the label on a plugin fill.
const onFill = "#171512"

// The plugin fills tags in the dark palette under the light text color, which
// can't tell a light theme from a dark one. Its copy must match this one, and
// the label must clear AA on every fill whatever the theme behind it.
func TestThePluginFillsMatchThePaletteAndMeetAA(t *testing.T) {
	src, err := os.ReadFile("../../plugin/hooks/views/palette.ts")
	require.NoError(t, err)
	require.True(t, DarkBackground(), "the fills are cliux's dark palette")
	c := theme.Colors()
	fills := map[string]string{
		"brand": string(c.Brand), "info": string(c.Info), "success": string(c.Success), "warn": string(c.Warn),
	}
	for role, hex := range fills {
		assert.Contains(t, string(src), role+": '"+hex+"'", "plugin FILL.%s", role)
		got := contrast(t, onFill, hex)
		assert.GreaterOrEqual(t, got, aa, "%s on %s is %.2f, below AA", onFill, hex, got)
	}
	assert.Contains(t, string(src), "ON_FILL = '"+onFill+"'")
}

// contrast is the WCAG 2.x ratio between two "#RRGGBB" colors.
func contrast(t *testing.T, a, b string) float64 {
	t.Helper()
	x, y := luminance(t, a), luminance(t, b)
	if x < y {
		x, y = y, x
	}
	return math.Round((x+0.05)/(y+0.05)*100) / 100
}

func luminance(t *testing.T, hex string) float64 {
	t.Helper()
	n, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	require.NoError(t, err)
	linear := func(v float64) float64 {
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	r, g, b := linear(float64(n>>16)/255), linear(float64(n>>8&0xff)/255), linear(float64(n&0xff)/255)
	return 0.2126*r + 0.7152*g + 0.0722*b
}
