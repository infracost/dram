package ui

import (
	"bytes"
	"strings"
	"sync"
	"testing"
)

// resetIconDetection forces detectIconProtocol to run again on its next
// call and drops any cached encoded icons.
func resetIconDetection(t *testing.T) {
	t.Helper()
	detectIconProtocol = sync.OnceValue(probeIconProtocol)
	iconCacheMu.Lock()
	iconCache = make(map[string]string)
	iconCacheMu.Unlock()
}

func TestDetectIconProtocol(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want iconProtocol
	}{
		{
			name: "no terminal hints → none",
			env:  map[string]string{},
			want: iconNone,
		},
		{
			name: "iTerm2 is intentionally not capable (LC_TERMINAL)",
			env:  map[string]string{"LC_TERMINAL": "iterm2"},
			want: iconNone,
		},
		{
			name: "Kitty via KITTY_WINDOW_ID",
			env:  map[string]string{"KITTY_WINDOW_ID": "1"},
			want: iconKitty,
		},
		{
			name: "tmux blocks even when Kitty capable",
			env:  map[string]string{"KITTY_WINDOW_ID": "1", "TMUX": "/tmp/tmux"},
			want: iconNone,
		},
		{
			name: "INFRACOST_ICONS=on overrides tmux block",
			env:  map[string]string{"KITTY_WINDOW_ID": "1", "TMUX": "/tmp/tmux", "INFRACOST_ICONS": "on"},
			want: iconKitty,
		},
		{
			name: "INFRACOST_ICONS=off forces none",
			env:  map[string]string{"KITTY_WINDOW_ID": "1", "INFRACOST_ICONS": "off"},
			want: iconNone,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, k := range []string{"LC_TERMINAL", "KITTY_WINDOW_ID", "TMUX", "STY", "TERM", "TERM_PROGRAM", "INFRACOST_ICONS"} {
				t.Setenv(k, "")
			}
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			resetIconDetection(t)
			if got := detectIconProtocol(); got != tc.want {
				t.Fatalf("detectIconProtocol() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestRenderIconUnknownSlug(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "1")
	resetIconDetection(t)
	var buf bytes.Buffer
	if err := renderIcon(&buf, "definitely-not-a-real-slug"); err != nil {
		t.Fatalf("renderIcon returned error for missing slug: %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("expected no output for missing slug, got %d bytes", buf.Len())
	}
}

func TestRenderIconKittyEmitsHeader(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "1")
	t.Setenv("INFRACOST_ICONS", "")
	t.Setenv("TMUX", "")
	t.Setenv("STY", "")
	t.Setenv("LC_TERMINAL", "")
	resetIconDetection(t)
	var buf bytes.Buffer
	if err := renderIcon(&buf, "claude"); err != nil {
		t.Fatalf("renderIcon: %v", err)
	}
	if !strings.HasPrefix(buf.String(), "\x1b_G") {
		t.Fatalf("expected Kitty image header prefix, got %q", buf.String()[:min(40, buf.Len())])
	}
}

func TestBrandedUsesTheBrandColor(t *testing.T) {
	was := colorDisabled.Load()
	colorDisabled.Store(false)
	t.Cleanup(func() { colorDisabled.Store(was) })
	if got, want := Branded("claude", "Claude Code"), "\x1b[38;2;201;100;66mClaude Code"+reset; got != want {
		t.Fatalf("Branded = %q, want %q", got, want)
	}
}
