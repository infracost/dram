package cmds

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
)

// stubAgents makes lookPath find only the named agents.
func stubAgents(t *testing.T, found ...string) {
	t.Helper()
	was := lookPath
	t.Cleanup(func() { lookPath = was })
	lookPath = func(name string) (string, error) {
		if slices.Contains(found, filepath.Base(name)) {
			return "/bin/" + filepath.Base(name), nil
		}
		return "", errors.New("not found")
	}
}

// isolateHome points HOME at a directory with a second Claude account and
// clears the agents' config variables.
func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, v := range agent.ConfigEnv {
		t.Setenv(v, "")
	}
	if err := os.Mkdir(filepath.Join(home, ".claude-work"), 0o700); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestOnlyItemsFromTrustedPacksWithAPromptCanBeSent(t *testing.T) {
	for _, tc := range []struct {
		name, trust, kind, repo, prompt, refusal string
	}{
		{name: "built in", trust: "builtin", prompt: "Fix it."},
		{name: "allowed", trust: "allowed", kind: "installed", repo: "github.com/acme/packs", prompt: "Fix it."},
		{name: "allowance withdrawn", trust: "allowed", kind: "installed", repo: "github.com/other/packs", prompt: "Fix it.", refusal: "no longer an allowed pack"},
		{name: "unverified", trust: "unverified", prompt: "Fix it.", refusal: "unverified pack"},
		{name: "trust not recorded", prompt: "Fix it.", refusal: "doesn't record whether its pack is trusted"},
		{name: "local working copy", trust: "builtin", kind: "local", prompt: "Fix it.", refusal: "local pack read from a working directory"},
		{name: "no fix prompt", trust: "builtin", prompt: " ", refusal: "no fix prompt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := propose.Rec{Status: status.Open, Recommendation: store.Recommendation{PackID: "acme/p", ItemID: "rec-a", PackTrust: tc.trust, PackKind: tc.kind, PackRepo: tc.repo, Text: map[store.Slot]string{store.SlotFixPrompt: tc.prompt}}}
			err := sendable(v, pack.Policy{Allow: []string{"github.com/acme/*"}})
			if tc.refusal == "" && err != nil {
				t.Fatalf("refused: %v", err)
			}
			if tc.refusal != "" && (err == nil || !strings.Contains(err.Error(), tc.refusal)) {
				t.Fatalf("got %v, want a refusal naming %q", err, tc.refusal)
			}
			if tc.refusal != "" && tc.refusal != "no fix prompt" && !strings.Contains(err.Error(), "recs fix rec-a") {
				t.Fatalf("the refusal doesn't say how to copy the prompt: %v", err)
			}
		})
	}
}

func TestSendTargetsPutTheItemsOwnAccountFirst(t *testing.T) {
	home := isolateHome(t)
	stubAgents(t, "claude", "codex")
	state := filepath.Join(t.TempDir(), "state")
	s, err := config.LoadSettings(state)
	if err != nil {
		t.Fatal(err)
	}
	work := history.AccountOf(collected.SessionMeta{Source: "claude", Root: filepath.Join(home, ".claude-work")})
	got := launchTargets(s, work.Key, home)
	names := []string{}
	for _, l := range got {
		names = append(names, l.Agent+":"+l.Label)
		if l.Dir != home {
			t.Fatalf("%s starts in %s, not home", l.Label, l.Dir)
		}
	}
	if !slices.Equal(names, []string{"claude:claude-work", "claude:claude", "codex:codex"}) {
		t.Fatalf("targets %v", names)
	}
	if got[0].Config.ConfigDir != fsutil.Absolute(filepath.Join(home, ".claude-work")) {
		t.Fatalf("the item's account runs with config %q", got[0].Config.ConfigDir)
	}
	// A default account is the standard one, whatever the shell exports.
	if !got[1].Config.StandardConfig || got[1].Config.ConfigDir != "" {
		t.Fatalf("the default claude account runs with %+v", got[1].Config)
	}
	// An item's account whose config dir names ~/.claude is the standard one, listed once.
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	std := history.AccountOf(collected.SessionMeta{Source: "claude", Root: filepath.Join(home, ".claude")})
	if got := launchTargets(s, std.Key, home); len(got) != 2 || got[0].Config.ConfigDir == "" || got[1].Agent != "codex" {
		t.Fatalf("the standard account is listed twice: %+v", got)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	// An account no root matches preselects nothing; sources limit the agents.
	s.Sources = []string{"codex"}
	if got := launchTargets(s, "claude-gone-12345678", home); len(got) != 1 || got[0].Agent != "codex" {
		t.Fatalf("targets with sources set %+v", got)
	}
}

func TestSendWithNoAgentsSaysToRunSetup(t *testing.T) {
	isolateHome(t)
	stubAgents(t)
	state := filepath.Join(t.TempDir(), "state")
	v := propose.Rec{Status: status.Open, Recommendation: store.Recommendation{PackTrust: "builtin", Text: map[store.Slot]string{store.SlotFixPrompt: "Fix it."}}}
	if _, err := sendTargets(&globals{state: state}, v); err == nil || !strings.Contains(err.Error(), "run "+config.CommandName+" setup") {
		t.Fatalf("no agents: %v", err)
	}
}

func TestStartingASendMarksItInProgressAndUndoPutsItBack(t *testing.T) {
	isolateHome(t)
	state := filepath.Join(t.TempDir(), "state")
	seedRecs(t, state)
	g := &globals{state: state}
	v, err := findRec(g, "rec-a")
	if err != nil {
		t.Fatal(err)
	}
	v.PackTrust = "builtin"
	l := agent.Launch{Agent: "claude", Config: agent.Config{Binary: "claude"}, Dir: t.TempDir()}

	stubAgents(t)
	if _, _, err := startSend(g, v, l); err == nil {
		t.Fatal("started an agent that isn't installed")
	}
	if now, _ := findRec(g, "rec-a"); now.Status != status.Open {
		t.Fatalf("a send that couldn't start left it %s", now.Status)
	}

	stubAgents(t, "claude")
	cmd, undo, err := startSend(g, v, l)
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Args[len(cmd.Args)-1] != agent.SentPrompt("Make this change.") || cmd.Dir != l.Dir {
		t.Fatalf("sent %q in %s", cmd.Args, cmd.Dir)
	}
	if now, _ := findRec(g, "rec-a"); now.Status != status.InProgress {
		t.Fatalf("after send it is %s", now.Status)
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	if now, _ := findRec(g, "rec-a"); now.Status != status.Open {
		t.Fatalf("after undo it is %s", now.Status)
	}

	// Undo leaves a status set while the agent ran.
	if _, undo, err = startSend(g, v, l); err != nil {
		t.Fatal(err)
	}
	mustExecute(t, state, "recs", "done", "rec-a")
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	if now, _ := findRec(g, "rec-a"); now.Status != status.Fixed {
		t.Fatalf("undo overwrote a fix marked during the session: %s", now.Status)
	}

	// A fixed or dismissed item can't be sent, so its mark is kept.
	fixed, _ := findRec(g, "rec-a")
	fixed.PackTrust = "builtin"
	if _, _, err := startSend(g, fixed, l); err == nil || !strings.Contains(err.Error(), "fixed already") {
		t.Fatalf("send of a fixed item: %v", err)
	}
}

func TestDismissFromTheBrowserIsRefusedWhenRestoreCouldNotUndoIt(t *testing.T) {
	isolateHome(t)
	state := filepath.Join(t.TempDir(), "state")
	seedRecs(t, state)
	g := &globals{state: state}
	act := recsActions(g, false)
	a, _ := findRec(g, "rec-a")
	got, err := act.Mark(a, status.Dismissed)
	if err != nil || got.Status != status.Dismissed || !got.Restorable {
		t.Fatalf("dismiss %+v %v", got, err)
	}
	mustExecute(t, state, "recs", "restore", "rec-a")

	// x marks it fixed, as recs done does; a fixed item then keeps its mark.
	a, _ = findRec(g, "rec-a")
	if got, err := act.Mark(a, status.Fixed); err != nil || got.Status != status.Fixed || !got.Restorable {
		t.Fatalf("fix %+v %v", got, err)
	}
	fixed, _ := findRec(g, "rec-a")
	if _, err := act.Mark(fixed, status.Dismissed); err == nil || !strings.Contains(err.Error(), "fixed already") {
		t.Fatalf("dismiss of a fixed item: %v", err)
	}

	b, _ := findRec(g, "rec-b")
	mustExecute(t, state, "recs", "fix", "rec-b")
	run, err := store.LoadLatest(state)
	if err != nil {
		t.Fatal(err)
	}
	run.Recommendations = slices.DeleteFunc(run.Recommendations, func(r store.Recommendation) bool { return r.ItemID == "rec-b" })
	if err := store.Save(state, run); err != nil {
		t.Fatal(err)
	}
	if _, err := act.Mark(b, status.Dismissed); err == nil || !strings.Contains(err.Error(), "couldn't be restored") {
		t.Fatalf("dismiss of an item the run dropped: %v", err)
	}
}
