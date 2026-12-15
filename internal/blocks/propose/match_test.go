package propose

import (
	"testing"

	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
)

func TestMatchPrompt(t *testing.T) {
	item := func(id, account, st string, s *store.Signal) Rec {
		return Rec{Recommendation: store.Recommendation{ItemID: id, PackID: "p", PatternID: "recommend", AccountKey: account, Signal: s}, Status: st}
	}
	sig := func(typ, value, project string) *store.Signal {
		return &store.Signal{Type: typ, Value: value, Project: project}
	}
	withExisting := func(v Rec, existing string) Rec {
		v.Existing = existing
		return v
	}
	keyOf := func(id string) string {
		return status.Key(store.Recommendation{ItemID: id, PackID: "p", PatternID: "recommend"})
	}
	tests := []struct {
		name   string
		items  []Rec
		kw     map[string][]string
		prompt Prompt
		want   string
		by     string
	}{
		{"skill by name", []Rec{item("a", "acc", status.Open, sig("skill", "review", ""))}, nil, Prompt{Skill: "review"}, "a", MatchBySignal},
		{"skill given with a slash", []Rec{item("a", "acc", status.Open, sig("skill", "/review", ""))}, nil, Prompt{Skill: "review"}, "a", MatchBySignal},
		{"plugin skill", []Rec{item("a", "acc", status.Open, sig("skill", "review", ""))}, nil, Prompt{Skill: "tools:review"}, "a", MatchBySignal},
		{"running the skill it changes", []Rec{withExisting(item("a", "acc", status.Open, sig("cache-rebuild", "model_switch", "")), "pr-create")}, nil, Prompt{Skill: "pr-create"}, "a", MatchBySignal},
		{"running the plugin skill it changes", []Rec{withExisting(item("a", "acc", status.Open, nil), "pr-create")}, nil, Prompt{Skill: "tools:pr-create"}, "a", MatchBySignal},
		{"another skill than the one it changes", []Rec{withExisting(item("a", "acc", status.Open, nil), "pr-create")}, nil, Prompt{Skill: "review"}, "", ""},
		{"an instruction file it changes is no skill", []Rec{withExisting(item("a", "acc", status.Open, nil), "~/.claude/CLAUDE.md")}, nil, Prompt{Skill: "claude"}, "", ""},
		{"skill typed as text is no hit", []Rec{item("a", "acc", status.Open, sig("skill", "review", ""))}, nil, Prompt{Text: "review this"}, "", ""},
		{"shell phrase", []Rec{item("a", "acc", status.Open, sig("shell", "gh pr view", ""))}, nil, Prompt{Text: "Run `gh pr view` for me."}, "a", MatchBySignal},
		{"shell at a sentence end", []Rec{item("a", "acc", status.Open, sig("shell", "gh pr view", ""))}, nil, Prompt{Text: "please gh pr view."}, "a", MatchBySignal},
		{"shell needs the whole phrase", []Rec{item("a", "acc", status.Open, sig("shell", "gh pr view", ""))}, nil, Prompt{Text: "gh pr list"}, "", ""},
		{"shell word inside another is no hit", []Rec{item("a", "acc", status.Open, sig("shell", "git", ""))}, nil, Prompt{Text: "the github digest"}, "", ""},
		{"one-word shell is no hit", []Rec{item("a", "acc", status.Open, sig("shell", "git", ""))}, nil, Prompt{Text: "git status"}, "", ""},
		{"mcp tool", []Rec{item("a", "acc", status.Open, sig("tool", "mcp__linear__get_issue", ""))}, nil, Prompt{Text: "use mcp__linear__get_issue"}, "a", MatchBySignal},
		{"built-in tool is no hit", []Rec{item("a", "acc", status.Open, sig("tool", "Read", ""))}, nil, Prompt{Text: "Read the README"}, "", ""},
		{"other signals never hit", []Rec{item("a", "acc", status.Open, sig("model", "claude-opus-5-5", ""))}, nil, Prompt{Text: "claude-opus-5-5"}, "", ""},
		{"two keywords", []Rec{item("a", "acc", status.Open, nil)}, map[string][]string{keyOf("a"): {"terraform plan", "drift"}}, Prompt{Text: "check drift in the Terraform plan"}, "a", MatchByKeywords},
		{"a keyword typed as a slash command", []Rec{item("a", "acc", status.Open, nil)}, map[string][]string{keyOf("a"): {"pr-create", "haiku"}}, Prompt{Text: "why does /pr-create switch to haiku"}, "a", MatchByKeywords},
		{"a slash command's name counts as a keyword", []Rec{item("a", "acc", status.Open, nil)}, map[string][]string{keyOf("a"): {"pr-create", "haiku"}}, Prompt{Skill: "pr-create", Text: "use haiku"}, "a", MatchByKeywords},
		{"a plugin slash command's name counts as a keyword", []Rec{item("a", "acc", status.Open, nil)}, map[string][]string{keyOf("a"): {"pr-create", "haiku"}}, Prompt{Skill: "infracost:pr-create", Text: "use haiku"}, "a", MatchByKeywords},
		{"a keyword inside another is the same mention", []Rec{item("a", "acc", status.Open, nil)}, map[string][]string{keyOf("a"): {"terraform plan", "terraform"}}, Prompt{Text: "show the terraform plan"}, "", ""},
		{"a keyword inside another also mentioned on its own counts", []Rec{item("a", "acc", status.Open, nil)}, map[string][]string{keyOf("a"): {"plan", "terraform plan"}}, Prompt{Text: "run terraform plan then review the rollout plan"}, "a", MatchByKeywords},
		{"one keyword is not enough", []Rec{item("a", "acc", status.Open, nil)}, map[string][]string{keyOf("a"): {"terraform plan", "drift"}}, Prompt{Text: "show the terraform plan"}, "", ""},
		{"a keyword counts once", []Rec{item("a", "acc", status.Open, nil)}, map[string][]string{keyOf("a"): {"drift", "other"}}, Prompt{Text: "drift drift drift"}, "", ""},
		{"a phrase keyword needs its words together", []Rec{item("a", "acc", status.Open, nil)}, map[string][]string{keyOf("a"): {"release notes", "changelog"}}, Prompt{Text: "notes on the release and the changelog"}, "", ""},
		{"project filter matches", []Rec{item("a", "acc", status.Open, sig("shell", "make lint", "dram"))}, nil, Prompt{Text: "make lint", Project: "dram"}, "a", MatchBySignal},
		{"project filter excludes", []Rec{item("a", "acc", status.Open, sig("shell", "make lint", "dram"))}, nil, Prompt{Text: "make lint", Project: "other"}, "", ""},
		{"project signal alone is no hit", []Rec{item("a", "acc", status.Open, sig("project", "dram", ""))}, nil, Prompt{Text: "anything", Project: "dram"}, "", ""},
		{"project signal filters keywords", []Rec{item("a", "acc", status.Open, sig("project", "dram", ""))}, map[string][]string{keyOf("a"): {"drift", "plan"}}, Prompt{Text: "drift plan", Project: "other"}, "", ""},
		{"in progress is not eligible", []Rec{item("a", "acc", status.InProgress, sig("skill", "review", ""))}, nil, Prompt{Skill: "review"}, "", ""},
		{"snoozed is not eligible", []Rec{item("a", "acc", status.Snoozed, sig("skill", "review", ""))}, nil, Prompt{Skill: "review"}, "", ""},
		{"another account's is not eligible", []Rec{item("a", "other", status.Open, sig("skill", "review", ""))}, nil, Prompt{Skill: "review"}, "", ""},
		{"a code pattern's record never hints", []Rec{item("", "", status.Open, nil)}, nil, Prompt{Text: "x"}, "", ""},
		{"first in list order wins", []Rec{item("a", "acc", status.Open, sig("skill", "review", "")), item("b", "acc", status.Open, sig("skill", "review", ""))}, nil, Prompt{Skill: "review"}, "a", MatchBySignal},
		{"nothing", []Rec{item("a", "acc", status.Open, sig("skill", "review", ""))}, nil, Prompt{Text: "hello"}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MatchPrompt(List{Items: tt.items}, tt.kw, "acc", tt.prompt)
			id := ""
			if got.Item != nil {
				id = got.Item.ItemID
			}
			if id != tt.want || got.By != tt.by {
				t.Fatalf("got %q by %q, want %q by %q", id, got.By, tt.want, tt.by)
			}
		})
	}
}

func TestMatchPromptNeedsAnAccount(t *testing.T) {
	l := List{Items: []Rec{{Recommendation: store.Recommendation{ItemID: "a", Signal: &store.Signal{Type: "skill", Value: "review"}}, Status: status.Open}}}
	if got := MatchPrompt(l, nil, "", Prompt{Skill: "review"}); got.Item != nil {
		t.Fatalf("matched %+v with no account", got.Item)
	}
}
