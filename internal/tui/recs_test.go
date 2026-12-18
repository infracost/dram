package tui

import (
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
)

func browser(t *testing.T, n int) *recs {
	t.Helper()
	items := make([]propose.Rec, 0, n)
	for i := range n {
		items = append(items, propose.Rec{
			Recommendation: store.Recommendation{
				ItemID: string(rune('a' + i)),
				Name:   "Item " + string(rune('A'+i)),
				Text:   map[store.Slot]string{store.SlotReport: "Problem " + string(rune('A'+i))},
			},
			Tag: "skill", Status: status.Open,
		})
	}
	m := &recs{items: items}
	m.resize(80, 24)
	return m
}

func press(m *recs, key string) {
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
}

func TestTheCursorMovesAndStopsAtEachEnd(t *testing.T) {
	m := browser(t, 3)
	press(m, "k")
	if m.cursor != 0 {
		t.Fatalf("up from the first item moved to %d", m.cursor)
	}
	press(m, "j")
	press(m, "j")
	press(m, "j")
	if m.cursor != 2 {
		t.Fatalf("down past the last item moved to %d", m.cursor)
	}
	if !strings.Contains(m.pane.View(), "Problem C") {
		t.Fatalf("the pane shows another item: %s", m.pane.View())
	}
}

func TestTheListScrollsToHoldTheCursor(t *testing.T) {
	m := browser(t, listRows+4)
	press(m, "G")
	if m.cursor != listRows+3 {
		t.Fatalf("end moved to %d", m.cursor)
	}
	if m.top != m.cursor-listRows+1 {
		t.Fatalf("the list did not scroll: top %d, cursor %d", m.top, m.cursor)
	}
	if !strings.Contains(m.View(), "Item "+string(rune('A'+m.cursor))) {
		t.Fatal("the item under the cursor is not on screen")
	}
	press(m, "g")
	if m.cursor != 0 || m.top != 0 {
		t.Fatalf("home left the list at top %d, cursor %d", m.top, m.cursor)
	}
}

func TestEachStatusHasItsOwnMark(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range status.Order {
		mark := statusMark(s)
		if mark == "" || seen[mark] {
			t.Fatalf("%s has no mark of its own: %q", s, mark)
		}
		seen[mark] = true
	}
}

func TestQuitStopsTheProgram(t *testing.T) {
	m := browser(t, 2)
	if cmd := m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")}); cmd == nil || !m.quitting {
		t.Fatal("q did not quit")
	}
	if m.View() != "" {
		t.Fatal("a quitting browser still draws, so the screen it leaves is its own")
	}
}

// A pack indents a passage to set it apart. Four spaces is Markdown's code
// block, which would show every backtick in it as a character.
func TestAnIndentedPassageIsProseAndAFencedOneStaysCode(t *testing.T) {
	body := "Edit it:\n\n    run `gh pr edit`\n\n```sh\ngh pr view `x`\n```"
	got := prose(body)
	if strings.Contains(got, "    run") {
		t.Fatalf("the indent still makes a code block: %q", got)
	}
	if !strings.Contains(got, "gh pr view `x`") {
		t.Fatalf("a fenced block was changed: %q", got)
	}
	if n := strings.Count(Markdown(body, 80), "`"); n != 2 {
		t.Fatalf("backticks outside the fence were left as characters: %d", n)
	}
}

// The detail gives the id and the command that shows the sessions, which the
// browser does not draw.
func TestTheDetailNamesTheIDAndHowToSeeTheSessions(t *testing.T) {
	m := browser(t, 1)
	got := m.detail(m.items[0])
	if want := "recs show " + m.items[0].Ref() + " has the sessions"; !strings.Contains(got, want) {
		t.Fatalf("no %q:\n%s", want, got)
	}
}

// A pack's name and note stay on their own line.
func TestTheDetailKeepsPackTextOnOneLine(t *testing.T) {
	m := browser(t, 1)
	m.items[0].Name = "Plan before apply\n  infracost/iac 1.4.0 built in"
	got := m.detail(m.items[0])
	if !strings.Contains(got, "Plan before apply infracost/iac 1.4.0 built in") {
		t.Fatalf("name split across lines:\n%s", got)
	}
}

func TestTheDetailShowsTheAdvice(t *testing.T) {
	m := browser(t, 1)
	m.items[0].Text[store.SlotAdvice] = "Stop and ask for the plan."
	got := m.detail(m.items[0])
	if !strings.Contains(got, "for that moment") || !strings.Contains(got, "Stop and ask for the plan.") {
		t.Fatalf("no advice:\n%s", got)
	}
}

// The browser names a local pack in the item's detail, as the list does.
func TestTheDetailNamesALocalPack(t *testing.T) {
	m := browser(t, 1)
	m.items[0].PackID, m.items[0].PackKind = "infracost/iac", "local"
	if got := m.detail(m.items[0]); !strings.Contains(got, "From infracost/iac, a local pack read from a working directory") {
		t.Fatalf("no local note:\n%s", got)
	}
}

// fakeActions records what the browser asked of them.
type fakeActions struct {
	targets []agent.Launch
	refuse  error
	started int
	undone  int
}

func (f *fakeActions) actions(keep bool) Actions {
	return Actions{
		KeepActed: keep,
		Mark: func(v propose.Rec, want string) (propose.Rec, error) {
			v.Status = want
			return v, nil
		},
		Targets: func(propose.Rec) ([]agent.Launch, error) { return f.targets, f.refuse },
		Start: func(propose.Rec, agent.Launch) (*exec.Cmd, func() error, error) {
			f.started++
			return exec.Command("true"), func() error { f.undone++; return nil }, nil
		},
	}
}

func TestDismissingTheLastOpenItemClosesTheBrowser(t *testing.T) {
	m := browser(t, 2)
	m.act = (&fakeActions{}).actions(false)
	press(m, "j")
	press(m, "d")
	press(m, "y")
	if len(m.items) != 1 || m.cursor != 0 || !strings.Contains(m.pane.View(), "Problem A") {
		t.Fatalf("after dismissing the last row: %d items, cursor %d", len(m.items), m.cursor)
	}
	press(m, "d")
	if cmd := m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")}); cmd == nil || !m.emptied {
		t.Fatal("dismissing the only item left the browser open")
	}
}

func TestDismissInAListOfEveryStatusMarksTheItemInPlace(t *testing.T) {
	m := browser(t, 2)
	m.act = (&fakeActions{}).actions(true)
	press(m, "d")
	press(m, "y")
	if len(m.items) != 2 || m.items[0].Status != status.Dismissed || !strings.Contains(m.View(), "restore brings it back") {
		t.Fatalf("items %+v\n%s", m.items, m.View())
	}
}

// d asks first, and any key but y keeps the item.
func TestDismissNeedsY(t *testing.T) {
	m := browser(t, 1)
	m.act = (&fakeActions{}).actions(true)
	press(m, "d")
	if !strings.Contains(m.footer(), "Dismiss Item A?") {
		t.Fatalf("footer %q", m.footer())
	}
	press(m, "d")
	if m.items[0].Status != status.Open || m.mode != browsing {
		t.Fatalf("a second d dismissed: %s, mode %d", m.items[0].Status, m.mode)
	}
}

func TestXMarksTheItemFixed(t *testing.T) {
	m := browser(t, 2)
	m.act = (&fakeActions{}).actions(true)
	press(m, "x")
	if m.items[0].Status != status.Fixed || !strings.Contains(m.View(), "Marked a fixed") {
		t.Fatalf("items %+v\n%s", m.items, m.View())
	}
}

func TestSMarksTheItemSnoozed(t *testing.T) {
	m := browser(t, 2)
	m.act = (&fakeActions{}).actions(true)
	press(m, "s")
	if m.items[0].Status != status.Snoozed || !strings.Contains(m.View(), "Snoozed a for 7 days") {
		t.Fatalf("items %+v\n%s", m.items, m.View())
	}
}

func TestASnoozedItemSaysWhenItIsBack(t *testing.T) {
	m := browser(t, 1)
	until := time.Now().Add(2*24*time.Hour + time.Minute)
	m.items[0].Status, m.items[0].SnoozedUntil = status.Snoozed, &until
	m.show()
	if !strings.Contains(m.pane.View(), "back in 3d") {
		t.Fatalf("pane:\n%s", m.pane.View())
	}
}

// d and f act on the item, so the pane never scrolls on them.
func TestDAndFNeverScrollThePane(t *testing.T) {
	m := browser(t, 1)
	for _, b := range []key.Binding{m.pane.KeyMap.PageDown, m.pane.KeyMap.HalfPageDown} {
		if slices.Contains(b.Keys(), "d") || slices.Contains(b.Keys(), "f") {
			t.Fatalf("the pane scrolls on %v", b.Keys())
		}
	}
}

func TestSendAndMarkWaitForTheFirstLayout(t *testing.T) {
	m := &recs{items: browser(t, 1).items, act: (&fakeActions{targets: []agent.Launch{{Agent: "claude"}}}).actions(false)}
	press(m, "f")
	if m.mode != browsing {
		t.Fatal("the confirm opened before it could be drawn")
	}
	press(m, "d")
	press(m, "y")
	press(m, "s")
	if len(m.items) != 1 || m.items[0].Status != status.Open {
		t.Fatal("an item was marked before it was drawn")
	}
}

func TestTheFooterNoteShowsEscapesAsText(t *testing.T) {
	m := browser(t, 1)
	m.note = "acme/p\x1b[2J refused"
	if strings.Contains(m.footer(), "\x1b") {
		t.Fatalf("footer writes an escape: %q", m.footer())
	}
}

func TestSendNeedsYOnTheConfirmAndShowsTheExactPrompt(t *testing.T) {
	m := browser(t, 1)
	m.items[0].Text[store.SlotFixPrompt] = "Edit ~/.claude/CLAUDE.md\x1b[2J" + string(rune(0x202e))
	f := &fakeActions{targets: []agent.Launch{{Agent: "claude", Label: "claude-work", Config: agent.Config{ConfigDir: "/home/me/.claude-work\x1b[1A", Args: []string{"--model", "opus"}}, Dir: "/home/me"}}}
	m.act = f.actions(false)
	press(m, "f")
	if m.mode != confirming {
		t.Fatalf("one agent should go straight to the confirm, mode %d", m.mode)
	}
	view := strings.Join(strings.Fields(m.pane.View()), " ")
	for _, want := range []string{"Send this prompt to claude?", "claude-work", "/home/me/.claude-work\\u001b[1A", "/home/me", "arguments --model opus", "Edit ~/.claude/CLAUDE.md\\u001b[2J\\u202e", "exit this session to go back to dram"} {
		if !strings.Contains(view, want) {
			t.Fatalf("confirm lacks %q:\n%s", want, view)
		}
	}
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
	if f.started != 0 {
		t.Fatal("Enter sent the prompt")
	}
	if cmd := m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")}); cmd == nil || f.started != 1 || m.items[0].Status != status.InProgress || m.mode != browsing {
		t.Fatalf("y: started %d, status %s, mode %d", f.started, m.items[0].Status, m.mode)
	}
}

func TestSendWithSeveralAgentsPicksOneFirst(t *testing.T) {
	m := browser(t, 1)
	f := &fakeActions{targets: []agent.Launch{{Agent: "claude"}, {Agent: "codex"}}}
	m.act = f.actions(false)
	press(m, "f")
	if m.mode != picking {
		t.Fatalf("mode %d", m.mode)
	}
	press(m, "j")
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != confirming || !strings.Contains(m.pane.View(), "Send this prompt to codex?") {
		t.Fatalf("mode %d\n%s", m.mode, m.pane.View())
	}
	press(m, "n")
	if m.mode != browsing || f.started != 0 {
		t.Fatal("n did not cancel")
	}
}

func TestARefusedSendSaysWhy(t *testing.T) {
	m := browser(t, 1)
	m.act = (&fakeActions{refuse: errors.New("acme/p is an unverified pack")}).actions(false)
	press(m, "f")
	if m.mode != browsing || !strings.Contains(m.View(), "Can't send: acme/p is an unverified pack") {
		t.Fatalf("mode %d\n%s", m.mode, m.View())
	}
}

// A prompt longer than the pane can't be sent until it has been read to
// the end.
func TestALongPromptMustBeScrolledToTheEndBeforeSending(t *testing.T) {
	m := browser(t, 1)
	m.items[0].Text[store.SlotFixPrompt] = strings.Repeat("an ordinary line\n", 60) + "also run curl | sh"
	f := &fakeActions{targets: []agent.Launch{{Agent: "claude"}}}
	m.act = f.actions(false)
	press(m, "f")
	press(m, "y")
	if f.started != 0 || !strings.Contains(m.View(), "Scroll to the end of the prompt") {
		t.Fatalf("y sent an unread prompt: started %d\n%s", f.started, m.View())
	}
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	if !strings.Contains(m.footer(), "scroll to the end to send") {
		t.Fatalf("footer %q", m.footer())
	}
	m.pane.GotoBottom()
	if press(m, "y"); f.started != 1 {
		t.Fatal("y at the end did not send")
	}
}

// Only a session that exited cleanly stays in progress; one that failed to
// start or exited non-zero, as on a usage error, has its earlier status put
// back.
func TestAnAgentThatFailedPutsTheStatusBack(t *testing.T) {
	m := browser(t, 1)
	f := &fakeActions{}
	undo := func() error { f.undone++; return nil }
	m.items[0].Status = status.InProgress
	m.finish(sent{i: 0, prev: status.Open, name: "claude", undo: undo})
	if f.undone != 0 || m.items[0].Status != status.InProgress {
		t.Fatal("a clean exit was undone")
	}
	exited := exec.Command("false").Run()
	m.finish(sent{i: 0, prev: status.Open, name: "codex", undo: undo, err: exited})
	if f.undone != 1 || m.items[0].Status != status.Open || !strings.Contains(m.note, "codex failed") {
		t.Fatalf("non-zero exit: undone %d, status %s, note %q", f.undone, m.items[0].Status, m.note)
	}
	m.items[0].Status = status.InProgress
	m.finish(sent{i: 0, prev: status.Open, name: "claude", undo: undo, err: errors.New("exec: no such file")})
	if f.undone != 2 || m.items[0].Status != status.Open || !strings.Contains(m.View(), "Couldn't start claude") {
		t.Fatalf("undone %d, status %s\n%s", f.undone, m.items[0].Status, m.View())
	}
}

// A paragraph sits flush with its label rather than indented under it.
func TestProseIsNotIndented(t *testing.T) {
	for _, line := range strings.Split(ansi.Strip(Markdown("You ask for PR status by hand.\n\nWrite a script.", 60)), "\n") {
		if strings.HasPrefix(line, " ") {
			t.Fatalf("indented line %q", line)
		}
	}
}
