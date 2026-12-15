package history

import (
	"slices"
	"strings"
	"time"
)

const (
	// episodeMinPrompts is how many prompts a session needs to be split
	// into episodes.
	episodeMinPrompts = 40
	// episodeGap is the idle time before a prompt that starts a new
	// episode: the prompt cache's lifetime, past which the context is sent
	// again in full.
	episodeGap = time.Hour
	// shortCorrectionWords is the most words a prompt that runs no command
	// can have to count as a correction worth reading.
	shortCorrectionWords = 6
	// repeatRunes is how much of a prompt's normalized text two prompts
	// must share to count as the same prompt.
	repeatRunes = 80
)

// Episode is a stretch of one session's turns that the digest renders
// together. A session with fewer than episodeMinPrompts prompts, or that
// never breaks, is one Episode numbered 0, rendered without a header.
type Episode struct {
	Session *Session
	// N numbers a split session's episodes from 1.
	N     int
	Turns []*Turn
}

// splitEpisodes sets the session's episodes. A session of at least
// episodeMinPrompts prompts breaks before a prompt that comes episodeGap or
// more after the previous answer ended, after a prompt that compacted the
// context, and before a /clear typed as a prompt. A /clear that started a
// new session file is that session's start, not a break in this one.
func (s *Session) splitEpisodes() {
	s.Episodes = []*Episode{{Session: s, Turns: s.Turns}}
	if len(s.Turns) < episodeMinPrompts {
		return
	}
	s.Episodes = nil
	start := 0
	for i := 1; i <= len(s.Turns); i++ {
		if i < len(s.Turns) && !breaksBefore(s.Turns[i-1], s.Turns[i]) {
			continue
		}
		s.Episodes = append(s.Episodes, &Episode{Session: s, N: len(s.Episodes) + 1, Turns: s.Turns[start:i]})
		start = i
	}
	if len(s.Episodes) == 1 {
		s.Episodes[0].N = 0
	}
}

// breaksBefore reports whether an episode ends between two consecutive
// turns.
func breaksBefore(prev, t *Turn) bool {
	return prev.Compacted || t.Parsed.Prompt.Invocation == "clear" || t.Parsed.At.Sub(prev.Parsed.Ended) >= episodeGap
}

// Episodes are every session's episodes, in session order.
func (d *Digest) Episodes() []*Episode {
	out := []*Episode{}
	for _, s := range d.Sessions {
		out = append(out, s.Episodes...)
	}
	return out
}

// notable are the prompts a summarized digest still shows one by one: any
// whose line carries a flag other than changes-files, or that a background
// task sat finished a minute or more before; short corrections and the
// prompt before each; prompts whose normalized text appears twice or more
// in the window; prompts whose answer ran a shell command one of the
// priorPrompts prompts before also ran; and the costliest tenth of the
// window's prompts. Repeats and the costliest tenth are counted among
// sessions alone.
func notable(sessions []*Session) map[*Turn]bool {
	out := map[*Turn]bool{}
	texts := map[string]int{}
	all := []*Turn{}
	for _, s := range sessions {
		for _, t := range s.Turns {
			texts[t.normalized()]++
			all = append(all, t)
		}
	}
	for _, s := range sessions {
		for i, t := range s.Turns {
			if t.flagged() || texts[t.normalized()] > 1 || t.reruns(s.Turns[max(0, i-PriorPrompts):i]) {
				out[t] = true
			}
			if t.Short(shortCorrectionWords) {
				out[t] = true
				if i > 0 {
					out[s.Turns[i-1]] = true
				}
			}
		}
	}
	slices.SortStableFunc(all, func(a, b *Turn) int { return b.Parsed.SpendHighUSD.Cmp(a.Parsed.SpendHighUSD) })
	for _, t := range all[:(len(all)+9)/10] {
		out[t] = true
	}
	return out
}

// flagged reports whether the turn's line shows a flag other than
// changes-files, or a background task that sat finished a minute or more
// before it.
func (t *Turn) flagged() bool {
	return t.Switched || t.Compacted || len(t.Invocations) > 0 || len(t.CacheRebuilds) > 0 || len(t.ErrorCalls) > 0 || len(t.DeclinedCalls) > 0 ||
		slices.ContainsFunc(t.Unseen, func(u time.Duration) bool { return u >= time.Minute })
}

// normalized is the prompt's text as repeats are matched: lower case,
// spaces collapsed, its first repeatRunes runes.
func (t *Turn) normalized() string {
	text := []rune(oneLine(strings.ToLower(t.Parsed.Prompt.Text)))
	return string(text[:min(len(text), repeatRunes)])
}

// reruns reports whether the turn's answer ran a shell command that one of
// before also ran, as the redo signal matches it.
func (t *Turn) reruns(before []*Turn) bool {
	return slices.ContainsFunc(t.Argv, func(a []string) bool {
		command := strings.Join(a, " ")
		return slices.ContainsFunc(before, func(p *Turn) bool { return p.Ran(command) })
	})
}
