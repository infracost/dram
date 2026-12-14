package ui

import (
	"bytes"

	"github.com/BourgeoisBear/rasterm"
)

// Transparent, 96px-high exports of the site's logo, dram.svg and
// dram-on-light.svg. File names refer to the ink, not the background.
func imageBanner() string {
	file := "icons/banner-light.png"
	if !DarkBackground() {
		file = "icons/banner-dark.png"
	}
	png, err := iconsFS.ReadFile(file)
	if err != nil {
		return ""
	}
	// The site lockup is 4.62:1. Cells are roughly twice as tall as wide.
	var out bytes.Buffer
	opts := rasterm.KittyImgOpts{DstCols: 27, DstRows: 3}
	if err := rasterm.KittyCopyPNGInline(&out, bytes.NewReader(png), opts); err != nil {
		return ""
	}
	return out.String()
}
