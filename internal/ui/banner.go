package ui

import (
	"os"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// versionLabel is "v1.2.3", or "" for a local build without a version.
func versionLabel(version string) string {
	v := strings.TrimPrefix(version, "v")
	if v == "" || v == "dev" {
		return ""
	}
	return "v" + v
}

// Mark is an unpadded wordmark for composing with the setup introduction.
// Inline images occupy terminal cells that text layout cannot measure, so
// only use them on explicit request, on a row of their own.
func Mark(version string, width int) string {
	label := ""
	if v := versionLabel(version); v != "" {
		label = "  " + Muted(v)
	}
	if !isTerminal(os.Stderr) || os.Getenv("TERM") == "dumb" {
		return Bold("Dram") + label
	}
	if width >= 27+ansi.StringWidth(label) && os.Getenv("INFRACOST_ICONS") == "on" && hasIcons() {
		if logo := imageBanner(); logo != "" {
			return logo + label + "\n"
		}
	}
	return logoMark(width, label)
}

// drawsOctants reports whether the terminal draws Unicode 16 octants itself.
// Most fonts lack them, so only terminals known to draw them count, and never
// through a multiplexer, which hides the terminal behind it. Tests replace it.
var drawsOctants = func() bool {
	term := os.Getenv("TERM")
	if os.Getenv("TMUX") != "" || os.Getenv("STY") != "" || strings.HasPrefix(term, "screen") || strings.HasPrefix(term, "tmux") {
		return false
	}
	return os.Getenv("TERM_PROGRAM") == "ghostty" || term == "xterm-ghostty" || term == "xterm-kitty" || os.Getenv("KITTY_WINDOW_ID") != ""
}

// logoMark is the logo on a grid of two dots by four per cell: solid octants
// where the terminal draws them, and Braille dots, which nearly every font
// carries, elsewhere. Both are the same drawing. A cell takes one color, so
// the whisky fills whole cells between the walls and above the base, and only
// it gets a foreground color.
func logoMark(width int, label string) string {
	const columns = 37
	if width < columns+ansi.StringWidth(label) {
		return Bold("Dram") + label
	}
	amber := fg("#cf7100")
	if DarkBackground() {
		amber = fg("#ffb433")
	}
	if drawsOctants() {
		return " 𜷓𜴆𜴆𜴆𜶿   █𜵰🮅🮅▆𜶻\n" +
			"▗𜵊   𜶘▖  █▌  𜺫█▌▐█𜵯𜴍𜷓𜷥🮅🮅𜷥█ █𜷤🮅🮅𜷤𜷡🮅🮅𜷤▖\n" +
			"𜷥" + wrap(amber, "█████") + "𜷤  █▌  𜺠█▌▐█  █▌  ▐█ █▌  █▌  █▌\n" +
			"𜴦🮅🮅🮅🮅🮅𜴗  █𜷤▆▆🮅𜴂 ▐█  𜴦𜶫▆▆𜶫█ █▌  █▌  █▌" + label
	}
	return " ⣰⠒⠒⠒⣆   ⣿⡿⠿⠿⣶⣄\n" +
		"⢠⡏   ⢹⡄  ⣿⡇  ⠈⣿⡇⢸⣿⡾⠇⣰⣾⠿⠿⣾⣿ ⣿⣷⠿⠿⣷⣴⠿⠿⣷⡄\n" +
		"⣾" + wrap(amber, "⣿⣿⣿⣿⣿") + "⣷  ⣿⡇  ⢀⣿⡇⢸⣿  ⣿⡇  ⢸⣿ ⣿⡇  ⣿⡇  ⣿⡇\n" +
		"⠻⠿⠿⠿⠿⠿⠟  ⣿⣷⣶⣶⠿⠋ ⢸⣿  ⠻⢿⣶⣶⢿⣿ ⣿⡇  ⣿⡇  ⣿⡇" + label
}
