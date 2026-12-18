package cmds

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/registry"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/tui"
)

// lookPath finds an agent's executable; tests replace it.
var lookPath = exec.LookPath

// recsActions are what the browser can do to an item. keepActed keeps a
// dismissed or fixed item listed, for a list that shows every status.
func recsActions(g *globals, keepActed bool) tui.Actions {
	return tui.Actions{
		KeepActed: keepActed,
		Mark:      func(v propose.Rec, want string) (propose.Rec, error) { return markRec(g, v, want) },
		Targets:   func(v propose.Rec) ([]agent.Launch, error) { return sendTargets(g, v) },
		Start:     func(v propose.Rec, l agent.Launch) (*exec.Cmd, func() error, error) { return startSend(g, v, l) },
	}
}

// markRec dismisses or fixes an open or in-progress item the latest run
// still has, so restore can bring it back. A fixed or dismissed one keeps
// its mark and note.
func markRec(g *globals, v propose.Rec, want string) (propose.Rec, error) {
	if v.Status != status.Open && v.Status != status.InProgress {
		return v, fmt.Errorf("%s is %s already", v.Ref(), v.Status)
	}
	run, err := store.LoadLatest(g.stateDir().Path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return v, err
	}
	if run == nil || !slices.ContainsFunc(run.Opportunities(), func(r store.Recommendation) bool { return status.Key(r) == status.Key(v.Recommendation) }) {
		return v, fmt.Errorf("%s is no longer in your history's recommendations, so it couldn't be restored", v.Ref())
	}
	return setRec(g, qualified(v.Recommendation), want, nil, recVia{view: analytics.DramRecommendationActionedView_Browser})
}

// sendTargets are the sessions v's fix can be sent to: the item's own
// account first, then each set-up agent's default account.
func sendTargets(g *globals, v propose.Rec) ([]agent.Launch, error) {
	pol, err := registry.Policy(g.stateDir().Path)
	if err != nil {
		return nil, err
	}
	if err := sendable(v, pol); err != nil {
		return nil, err
	}
	s, err := config.LoadSettings(g.stateDir().Path)
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("find the home directory to start the agent in: %w", err)
	}
	out := launchTargets(s, v.AccountKey, home)
	if len(out) == 0 {
		return nil, fmt.Errorf("no agents set up; run %s setup", config.CommandName)
	}
	return out, nil
}

// sendable refuses an item whose fix must not go to an agent with tools:
// one already fixed or dismissed, one with no fix prompt, or one from a
// pack that isn't built in or allowed, then and under pol now.
func sendable(v propose.Rec, pol pack.Policy) error {
	if v.Status != status.Open && v.Status != status.InProgress {
		return fmt.Errorf("%s is %s already", v.Ref(), v.Status)
	}
	if strings.TrimSpace(v.Text[store.SlotFixPrompt]) == "" {
		return errors.New("this item has no fix prompt")
	}
	byHand := fmt.Sprintf("copy its prompt with %s recs fix %s instead", config.CommandName, v.Ref())
	if v.PackKind == "local" && v.PackRepo == "" {
		return fmt.Errorf("%s is a local pack read from a working directory; %s", v.PackID, byHand)
	}
	switch pack.Trust(v.PackTrust) {
	case pack.TrustBuiltin:
		return nil
	case pack.TrustAllowed:
		if pol.BlockAdded || pol.TrustOf(pack.Source{Repo: v.PackRepo, Kind: pack.Kind(v.PackKind)}) != pack.TrustAllowed {
			return fmt.Errorf("%s is no longer an allowed pack; %s", v.PackID, byHand)
		}
		return nil
	case "":
		return fmt.Errorf("this item doesn't record whether its pack is trusted; %s", byHand)
	}
	return fmt.Errorf("%s is an unverified pack; %s", v.PackID, byHand)
}

// launchTargets are the set-up agents' sessions, starting in home: the
// account whose key is accountKey first, then each agent's default
// account. An agent is set up when sources include it and its executable
// is found.
func launchTargets(s *config.Settings, accountKey, home string) []agent.Launch {
	opts := reviewOptions(s)
	ready := func(name string) bool {
		if len(s.Sources) > 0 && !slices.Contains(s.Sources, name) {
			return false
		}
		_, err := lookPath(opts.Agents[name].Binary)
		return err == nil
	}
	out := []agent.Launch{}
	for _, r := range config.HistoryRoots(s.RunConfig().Locations) {
		a := history.AccountOf(collected.SessionMeta{Source: r.Source, Root: r.Root})
		if accountKey != "" && a.Key == accountKey && ready(r.Source) {
			out = append(out, agent.Launch{Agent: r.Source, Label: a.Label, Config: opts.AgentForLocation(r.Source, r.Root), Dir: home})
			break
		}
	}
	for _, name := range config.Agents {
		if !ready(name) {
			continue
		}
		c := opts.Agents[name]
		// With no account_dir it is the agent's standard account, as the
		// confirm says, not one an inherited CLAUDE_CONFIG_DIR names.
		c.StandardConfig = c.ConfigDir == ""
		dir := c.ConfigDir
		if dir == "" {
			dir = filepath.Join(home, "."+name)
		}
		// The item's account may name the standard directory outright.
		if slices.ContainsFunc(out, func(l agent.Launch) bool {
			return l.Agent == name && (l.Config.ConfigDir == c.ConfigDir || l.Config.ConfigDir != "" && fsutil.Absolute(l.Config.ConfigDir) == fsutil.Absolute(dir))
		}) {
			continue
		}
		out = append(out, agent.Launch{Agent: name, Label: name, Config: c, Dir: home})
	}
	return out
}

// startSend builds the agent's process, then marks v in progress. The
// returned undo puts the earlier status back, for an agent that didn't
// start. The prompt sent is v's, as the person confirmed it.
func startSend(g *globals, v propose.Rec, l agent.Launch) (*exec.Cmd, func() error, error) {
	pol, err := registry.Policy(g.stateDir().Path)
	if err != nil {
		return nil, nil, err
	}
	if err := sendable(v, pol); err != nil {
		return nil, nil, err
	}
	if _, err := lookPath(l.Config.Binary); err != nil {
		return nil, nil, fmt.Errorf("find %s: %w", l.Agent, err)
	}
	cmd, err := l.Interactive(v.Text[store.SlotFixPrompt])
	if err != nil {
		return nil, nil, err
	}
	started, err := setRec(g, qualified(v.Recommendation), status.InProgress, nil, recVia{view: analytics.DramRecommendationActionedView_Browser, send: true})
	if err != nil {
		return nil, nil, err
	}
	// Undo clears only the mark this send wrote: a fix already in progress
	// keeps it, and a status set while the agent ran is left alone.
	undo := func() error {
		if v.Status != status.Open {
			return nil
		}
		now, err := findRec(g, qualified(v.Recommendation))
		if err != nil || now.Status != status.InProgress || now.At == nil || started.At == nil || !now.At.Equal(*started.At) {
			return err
		}
		return status.Set(g.stateDir().Path, v.Recommendation, status.Open, "", time.Now())
	}
	return cmd, undo, nil
}
