package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestBannerNamesDramWithItsVersion(t *testing.T) {
	t.Setenv("INFRACOST_ICONS", "0")
	if out := ansi.Strip(Banner("0.9.0")); !strings.Contains(out, "Dram v0.9.0") {
		t.Fatal(out)
	}
	if out := ansi.Strip(Banner("dev")); strings.Contains(out, "dev") {
		t.Fatal(out)
	}
}
