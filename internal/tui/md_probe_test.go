package tui

import (
	"strings"
	"testing"

	"github.com/infracost/dram/internal/ui"
)

func TestProbe(t *testing.T) {
	body := "In `~/.claude/skills/pr-create/SKILL.md`, add at the end of step 4 (before step 6):\n\n" +
		"    After `gh pr create` succeeds, if the body has a risk-score line or a `### Risk` block, fill it in during this same run: score it from the full diff using the bands above, then `gh pr edit <n> --body-file <file>`.\n"
	out := Markdown(body, 110)
	t.Logf("colorEnabled=%v dark=%v backticks_left=%d", ui.ColorEnabled(), ui.DarkBackground(), strings.Count(out, "`"))
}
