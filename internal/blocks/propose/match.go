package propose

import (
	"slices"
	"strings"
	"unicode"

	"github.com/infracost/dram/internal/status"
)

// Prompt is what a person just sent: its text, the slash command it ran
// (without the slash) and the project it was sent in, as history.Project
// names it.
type Prompt struct {
	Text, Skill, Project string
}

// Match is the open item a prompt points at, or none, and what matched it.
type Match struct {
	Item *Rec   `json:"item"`
	By   string `json:"by,omitempty"`
}

// What a match was made by.
const (
	MatchBySignal   = "signal"
	MatchByKeywords = "keywords"
)

// minKeywordHits is how many distinct keywords a prompt must mention to point
// at an item without its signal.
const minKeywordHits = 2

// Keywords are the model's keywords for each candidate, by status.Key.
func (c *Candidates) Keywords() map[string][]string {
	out := map[string][]string{}
	for key, x := range c.Items {
		if len(x.Proposal.Keywords) > 0 {
			out[key] = x.Proposal.Keywords
		}
	}
	return out
}

// MatchPrompt is the first open item for account, in list order, that p
// points at: by a signal it shows, or by minKeywordHits of its keywords. It
// reads p only to point at an item, never to judge it.
func MatchPrompt(l List, keywords map[string][]string, account string, p Prompt) Match {
	// A slash command's name, less any plugin prefix, is part of what was typed, so its keywords count.
	words := tokens(p.Skill[strings.LastIndex(p.Skill, ":")+1:] + " " + p.Text)
	if account == "" {
		return Match{}
	}
	for i := range l.Items {
		v := &l.Items[i]
		if v.Status != status.Open || v.AccountKey != account || !inProject(v, p.Project) {
			continue
		}
		if signalHit(v, p, words) {
			return Match{Item: v, By: MatchBySignal}
		}
		var hit [][]string
		for _, k := range keywords[status.Key(v.Recommendation)] {
			if t := tokens(k); hasPhrase(words, t) {
				hit = append(hit, t)
			}
		}
		// A keyword inside another that matched counts only where it stands outside that one.
		hits := 0
		for _, t := range hit {
			rest := words
			for _, o := range hit {
				if len(o) > len(t) && hasPhrase(o, t) {
					rest = cutPhrase(rest, o)
				}
			}
			if hasPhrase(rest, t) {
				hits++
			}
		}
		if hits >= minKeywordHits {
			return Match{Item: v, By: MatchByKeywords}
		}
	}
	return Match{}
}

// inProject reports whether an item may hint in project: a signal limited to
// a project, or counting one, only hints there.
func inProject(v *Rec, project string) bool {
	s := v.Signal
	if s == nil {
		return true
	}
	if s.Type == signalProject {
		return s.Value == project
	}
	return s.Project == "" || s.Project == project
}

// signalHit reports whether p runs the skill v changes, or shows v's signal:
// the skill it ran, the shell command it names, or the MCP tool it names.
// Built-in tool names and one-word shell commands are ordinary words, so they never match.
func signalHit(v *Rec, p Prompt, words []string) bool {
	if p.Skill != "" && v.Existing != "" && sameSkill(p.Skill, v.Existing) {
		return true
	}
	s := v.Signal
	if s == nil || strings.TrimSpace(s.Value) == "" {
		return false
	}
	switch s.Type {
	case signalSkill:
		return p.Skill != "" && (sameSkill(p.Skill, s.Value) || sameSkill(strings.TrimPrefix(s.Value, "/"), p.Skill))
	case signalShell:
		t := tokens(s.Value)
		return len(t) > 1 && hasPhrase(words, t)
	case SignalTool:
		return strings.Contains(s.Value, "__") && hasPhrase(words, tokens(s.Value))
	}
	return false
}

// tokens splits s, lowercased, into words: runs of letters, digits and the
// characters a command or path keeps together, less a slash command's leading
// slash and a sentence's closing dot or colon.
func tokens(s string) []string {
	out := []string{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("-_./:@+~", r)
	}) {
		if w = strings.TrimLeft(strings.TrimRight(w, ".:"), "/"); w != "" {
			out = append(out, w)
		}
	}
	return out
}

// hasPhrase reports whether phrase appears in words as consecutive words.
// cutPhrase is words with each mention of phrase replaced by an empty word,
// which tokens never makes, so no phrase matches across the gap.
func cutPhrase(words, phrase []string) []string {
	out := make([]string, 0, len(words))
	for i := 0; i < len(words); i++ {
		if i+len(phrase) <= len(words) && slices.Equal(words[i:i+len(phrase)], phrase) {
			out = append(out, "")
			i += len(phrase) - 1
			continue
		}
		out = append(out, words[i])
	}
	return out
}

func hasPhrase(words, phrase []string) bool {
	if len(phrase) == 0 {
		return false
	}
	for i := 0; i+len(phrase) <= len(words); i++ {
		if slices.Equal(words[i:i+len(phrase)], phrase) {
			return true
		}
	}
	return false
}
