package ui

import (
	"bytes"
	"image"
	"image/color"
	"math"

	"github.com/BourgeoisBear/rasterm"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

const (
	// bannerRows is the banner's display height in terminal cells.
	bannerRows = 4
	// bannerPxHeight is the source PNG height before the terminal scales it.
	bannerPxHeight = 64
	// bannerPxPerCol approximates a cell's pixel width.
	bannerPxPerCol = 8
	// logoPxHeight is the logo height inside the banner.
	logoPxHeight = 42
	// bannerLeftMarginPx is the logo's left inset.
	bannerLeftMarginPx = 24
	// bannerVersionRightPx and bannerVersionBottomPx inset the version label
	// from the bottom-right corner.
	bannerVersionRightPx  = 12
	bannerVersionBottomPx = 8
)

// clampByte clamps v to [0, 255]. It exists so gosec does not flag a bare
// uint8 conversion.
func clampByte(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

// imageBanner returns the banner as an inline Kitty image, or "" when it
// cannot be drawn.
func imageBanner(version string) string {
	w := min(terminalWidth(), MaxBoxWidth)
	canvas := bannerCanvas(w, version)
	if canvas == nil {
		return ""
	}

	var out bytes.Buffer
	if detectIconProtocol() != iconKitty {
		return ""
	}
	if err := rasterm.KittyWriteImage(&out, canvas, rasterm.KittyImgOpts{
		DstCols: uint32(w), // #nosec G115 -- w is a terminal width capped at MaxBoxWidth
		DstRows: uint32(bannerRows),
	}); err != nil {
		return ""
	}

	out.WriteString("\n")
	return out.String()
}

var (
	bannerNavy   = [3]float64{9, 15, 28}
	bannerIndigo = [3]float64{79, 70, 229}
	bannerPink   = [3]float64{247, 37, 133}
)

// bannerCanvas draws the banner for a box w cells wide: the site's dark navy
// with an indigo glow on the left and a pink glow on the right, the white
// wordmark and the version.
func bannerCanvas(w int, version string) *image.RGBA {
	bannerPxWidth := max(w*bannerPxPerCol, 320)
	logoData, err := iconsFS.ReadFile("icons/banner-light.png")
	if err != nil {
		return nil
	}
	src, _, err := image.Decode(bytes.NewReader(logoData))
	if err != nil {
		return nil
	}
	srcB := src.Bounds()
	logoW := logoPxHeight * srcB.Dx() / srcB.Dy()
	logo := image.NewRGBA(image.Rect(0, 0, logoW, logoPxHeight))
	xdraw.CatmullRom.Scale(logo, logo.Bounds(), src, srcB, xdraw.Over, nil)

	canvas := image.NewRGBA(image.Rect(0, 0, bannerPxWidth, bannerPxHeight))
	for x := range bannerPxWidth {
		for y := range bannerPxHeight {
			c := bannerColor(float64(x)/float64(bannerPxWidth), float64(y)/float64(bannerPxHeight))
			canvas.SetRGBA(x, y, color.RGBA{R: clampByte(int(c[0] + 0.5)), G: clampByte(int(c[1] + 0.5)), B: clampByte(int(c[2] + 0.5)), A: 0xff})
		}
	}
	logoY := (bannerPxHeight - logoPxHeight) / 2
	xdraw.Draw(canvas, image.Rect(bannerLeftMarginPx, logoY, bannerLeftMarginPx+logoW, logoY+logoPxHeight), logo, image.Point{}, xdraw.Over)

	label := versionLabel(version)
	if label != "" {
		labelDrawer := &font.Drawer{Dst: canvas, Src: image.NewUniform(color.RGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xff}), Face: basicfont.Face7x13}
		labelW := labelDrawer.MeasureString(label).Round()
		baseX := bannerPxWidth - labelW - bannerVersionRightPx
		baseY := bannerPxHeight - bannerVersionBottomPx
		labelDrawer.Dot = fixed.P(baseX, baseY)
		labelDrawer.DrawString(label)
		labelDrawer.Dot = fixed.P(baseX+1, baseY)
		labelDrawer.DrawString(label)
	}
	return canvas
}

func strength(c [3]float64) float64 {
	if c == bannerPink {
		return 0.18
	}
	return 0.6
}

// bannerColor is the banner background at a point given as fractions of its
// width and height: navy, with an indigo glow on the left and a fainter pink
// one on the right.
func bannerColor(x, y float64) [3]float64 {
	glows := []struct {
		color  [3]float64
		cx, rx float64
	}{
		{bannerIndigo, 0.3, 0.6},
		{bannerPink, 0.97, 0.22},
	}
	c := bannerNavy
	for _, g := range glows {
		dx, dy := (x-g.cx)/g.rx, (y-0.5)/1.6
		d := math.Sqrt(dx*dx + dy*dy)
		if d >= 1 {
			continue
		}
		k := (1 - d) * (1 - d) * strength(g.color)
		for i := range c {
			c[i] += (g.color[i] - c[i]) * k
		}
	}
	return c
}
