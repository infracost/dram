package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestPlainMark(t *testing.T) {
	t.Setenv("TERM", "dumb")
	for version, want := range map[string]string{"dev": "Dram", "0.9.0": "Dram  v0.9.0", "v1.2.3": "Dram  v1.2.3"} {
		if got := ansi.Strip(Mark(version, 80)); got != want {
			t.Fatalf("%q: %q", version, got)
		}
	}
}

func TestLogoMark(t *testing.T) {
	const label = "  v1.2.3"
	if got := ansi.Strip(logoMark(36+len(label), label)); got != "Dram"+label {
		t.Fatalf("narrow mark = %q", got)
	}
	disabled, dark, octants := colorDisabled.Load(), darkBackground, drawsOctants
	t.Cleanup(func() { colorDisabled.Store(disabled); darkBackground = dark; drawsOctants = octants })
	for _, tc := range []struct {
		octants       bool
		whisky, walls string
	}{{false, "⣿⣿⣿⣿⣿", "⣾⣷"}, {true, "█████", "𜷥𜷤"}} {
		drawsOctants = func() bool { return tc.octants }
		colorDisabled.Store(true)
		plain := logoMark(37+len(label), label)
		rows := strings.Split(plain, "\n")
		if len(rows) != 4 || strings.Contains(plain, "\x1b") || !strings.HasSuffix(plain, label) {
			t.Fatalf("unexpected monochrome mark: %q", plain)
		}
		for i, row := range rows {
			if ansi.StringWidth(strings.TrimSuffix(row, label)) != []int{15, 37, 37, 37}[i] {
				t.Fatalf("octants=%v row %d width = %d", tc.octants, i, ansi.StringWidth(row))
			}
		}
		if !tc.octants {
			for _, r := range strings.TrimSuffix(plain, label) {
				if r != ' ' && r != '\n' && (r < 0x2800 || r > 0x28ff) {
					t.Fatalf("%q is not Braille", r)
				}
			}
		}
		walls := []rune(tc.walls)
		glass := string(walls[0]) + tc.whisky + string(walls[1])
		colorDisabled.Store(false)
		for dark, ink := range map[bool]string{true: "#ffb433", false: "#cf7100"} {
			darkBackground = dark
			want := strings.Replace(plain, glass, string(walls[0])+wrap(fg(ink), tc.whisky)+string(walls[1]), 1)
			if got := logoMark(80, label); got == plain || got != want {
				t.Fatalf("unexpected whisky color on octants=%v dark=%v: %q", tc.octants, dark, got)
			}
		}
	}
}

func TestDrawsOctants(t *testing.T) {
	for _, tc := range []struct {
		env  map[string]string
		want bool
	}{
		{map[string]string{"TERM": "xterm-ghostty"}, true},
		{map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "ghostty"}, true},
		{map[string]string{"TERM": "xterm-kitty"}, true},
		{map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "vscode"}, false},
		{map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "Apple_Terminal"}, false},
		{map[string]string{"TERM": "tmux-256color", "TERM_PROGRAM": "ghostty"}, false},
		{map[string]string{"TERM": "xterm-ghostty", "TMUX": "/tmp/tmux-1/default,1,0"}, false},
	} {
		for _, name := range []string{"TERM", "TERM_PROGRAM", "KITTY_WINDOW_ID", "TMUX", "STY"} {
			t.Setenv(name, tc.env[name])
		}
		if got := drawsOctants(); got != tc.want {
			t.Errorf("%v: got %v", tc.env, got)
		}
	}
}

func TestImageBanner(t *testing.T) {
	savedDark := darkBackground
	t.Cleanup(func() { darkBackground = savedDark })
	darkBackground = true
	lightInk := imageBanner()
	darkBackground = false
	darkInk := imageBanner()
	if lightInk == darkInk {
		t.Fatal("both backgrounds use the same image")
	}
	for _, s := range []string{darkInk, lightInk} {
		if !strings.HasPrefix(s, "\x1b_G") || !strings.Contains(s, "c=27,r=3") || !strings.HasSuffix(s, "\x1b\\") {
			t.Fatal("expected an inline 27 by 3 logo")
		}
	}
}
