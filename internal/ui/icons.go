package ui

import (
	"bytes"
	"embed"
	"image"
	_ "image/png" // register PNG decoder for image.Decode
	"io"
	"os"
	"strings"
	"sync"

	"github.com/BourgeoisBear/rasterm"
)

//go:embed icons/*.png
var iconsFS embed.FS

type iconProtocol int

const (
	iconNone iconProtocol = iota
	iconKitty
)

// Icons take one row so a selection list stays one line per option.
const (
	iconCols = 2
	iconRows = 1
)

var (
	// iconCache holds each slug's encoded escape, since huh redraws on every
	// keystroke.
	iconCache   = make(map[string]string)
	iconCacheMu sync.Mutex
)

// detectIconProtocol picks the image protocol from the environment, once.
// Sixel is skipped because detecting it needs a terminal probe that can hang.
var detectIconProtocol = sync.OnceValue(probeIconProtocol)

func probeIconProtocol() iconProtocol {
	override := strings.ToLower(strings.TrimSpace(os.Getenv("INFRACOST_ICONS")))
	switch override {
	case "off", "0", "false", "no":
		return iconNone
	}

	// Multiplexers drop or mangle images, so icons are off inside them unless
	// INFRACOST_ICONS=on.
	insideMux := rasterm.IsTmuxScreen() ||
		os.Getenv("TMUX") != "" ||
		os.Getenv("STY") != ""
	if insideMux && override != "on" {
		return iconNone
	}

	switch {
	case rasterm.IsKittyCapable():
		return iconKitty
	// Not iTerm2: it asks permission for every inline image and prints the
	// base64 when refused.
	default:
		return iconNone
	}
}

// hasIcons reports whether icons can be drawn: color is on and the terminal
// supports an image protocol.
func hasIcons() bool {
	if !ColorEnabled() {
		return false
	}
	return detectIconProtocol() != iconNone
}

// renderIcon writes slug's icon to w, or nothing when icons are off or slug is
// unknown.
func renderIcon(w io.Writer, slug string) error {
	proto := detectIconProtocol()
	if proto == iconNone {
		return nil
	}
	data, err := iconsFS.ReadFile("icons/" + slug + ".png")
	if err != nil {
		return nil
	}
	if proto == iconKitty {
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil
		}
		return rasterm.KittyWriteImage(w, img, rasterm.KittyImgOpts{
			DstCols: iconCols,
			DstRows: iconRows,
		})
	}
	return nil
}

// brandColors maps an icon slug to its brand color.
var brandColors = map[string]string{
	"claude":  "201;100;66", // #C96442 Anthropic coral
	"copilot": "137;87;229", // #8957E5 GitHub purple
	"codex":   "16;163;127", // #10A37F OpenAI green
}

// Branded colors text in slug's brand color, or returns it unchanged
// when color is off or slug is unknown.
func Branded(slug, text string) string {
	if !ColorEnabled() {
		return text
	}
	rgb, ok := brandColors[slug]
	if !ok {
		return text
	}
	return fg(rgb) + text + reset
}

// IconPrefix returns slug's icon and a space, or "" when there is no icon.
func IconPrefix(slug string) string {
	if icon := icon(slug); icon != "" {
		return icon + " "
	}
	return ""
}

// icon returns slug's inline icon, or "" when the terminal cannot show it.
func icon(slug string) string {
	if !hasIcons() || slug == "" {
		return ""
	}
	iconCacheMu.Lock()
	defer iconCacheMu.Unlock()
	if s, ok := iconCache[slug]; ok {
		return s
	}
	var buf bytes.Buffer
	if err := renderIcon(&buf, slug); err != nil || buf.Len() == 0 {
		iconCache[slug] = ""
		return ""
	}
	s := buf.String()
	iconCache[slug] = s
	return s
}
