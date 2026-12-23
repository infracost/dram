package cmds

import (
	"fmt"
	"io"
	"os"

	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/spf13/cobra"
)

// maxMatchPrompt is how much of a prompt match reads: enough for what was
// asked, not a pasted log.
const maxMatchPrompt = 64 << 10

func recsMatchCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "match",
		Short: "Find the open recommendation a prompt is about, if any",
		Long: "Read a prompt on stdin and print the first open recommendation for the Claude account that it points at: by the skill it runs, a shell command or MCP tool it names, or two of the item's keywords.\n" +
			"Reads saved files only, runs no agent, and never saves or prints the prompt.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			text, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), maxMatchPrompt))
			if err != nil {
				return fmt.Errorf("could not read the prompt: %w", err)
			}
			cwd, _ := cmd.Flags().GetString("cwd")
			skill, _ := cmd.Flags().GetString("skill")
			l, err := recsList(g)
			if err != nil {
				return err
			}
			c, err := propose.LoadCandidates(g.stateDir().Path)
			if err != nil {
				return err
			}
			s, err := config.LoadSettings(g.stateDir().Path)
			if err != nil {
				return err
			}
			dir := claudeConfigDir()
			account := claudeAccount(config.HistoryRoots(s.RunConfig().Locations), dir)
			if account == "" {
				return fmt.Errorf("%s is not the folder of a profile Dram reviews, so no recommendation can match", dir)
			}
			m := propose.MatchPrompt(l, c.Keywords(), account, propose.Prompt{Text: string(text), Skill: skill, Project: history.Project(cwd)})
			return emitResult(cmd, m, renderMatch)
		},
	}
	c.Flags().String("cwd", "", "The directory the prompt was sent in")
	c.Flags().String("skill", "", "The slash command the prompt runs, without its slash")
	return c
}

// claudeConfigDir is the config directory Claude Code itself would use.
func claudeConfigDir() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir
	}
	return "~/.claude"
}

// claudeAccount is the key of the Claude history root that is dir, computed
// from the root as collected so a symlinked or ~ path finds the same account.
// A directory no root covers has no recommendations, so no key.
func claudeAccount(roots []config.HistoryRoot, dir string) string {
	want := fsutil.Absolute(dir)
	for _, r := range roots {
		if r.Source == config.Claude && fsutil.Absolute(r.Root) == want {
			return history.AccountOf(collected.SessionMeta{Source: r.Source, Root: r.Root}).Key
		}
	}
	return ""
}

func renderMatch(w io.Writer, m propose.Match) error {
	if m.Item == nil {
		_, err := fmt.Fprintln(w, "No open recommendation matches.")
		return err
	}
	_, err := fmt.Fprintf(w, "%s %s (by %s)\n", m.Item.Ref(), m.Item.Name, m.By)
	return err
}
