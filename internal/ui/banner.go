package ui

import "strings"

// iconmark is the Infracost mark in quadrant block glyphs: three bars cut on
// a diagonal that rises into the arch.
var iconmark = []string{
	"▌▌▌ ▗██▙",
	"  ▗▟▀███",
	" ▖▌  ▐██",
	"▌▌▌  ▐██",
}

// Banner returns the setup banner: an image where the terminal can show one,
// otherwise the mark in the brand color with the name and version beside it.
func Banner(version string) string {
	if hasIcons() {
		if s := imageBanner(version); s != "" {
			return s
		}
	}
	var b strings.Builder
	b.WriteByte('\n')
	for i, row := range iconmark {
		b.WriteString("   " + Brand(row))
		if i == 1 {
			b.WriteString("   " + Bold("Dram"))
			if label := versionLabel(version); label != "" {
				b.WriteString(" " + Muted(label))
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// versionLabel is "v1.2.3", or "" for a local build without a version.
func versionLabel(version string) string {
	v := strings.TrimPrefix(version, "v")
	if v == "" || v == "dev" {
		return ""
	}
	return "v" + v
}
