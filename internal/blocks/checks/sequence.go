package checks

import (
	"fmt"
	"strings"
)

// Why a tool_call_sequence check fires.
const (
	// FiresEarlierMissing fires on a later call with no earlier call behind
	// it, which is the usual shape: a step that should have come first.
	FiresEarlierMissing = "earlier_missing"
	// FiresLaterPresent fires on the later call alone.
	FiresLaterPresent = "later_present"
	// FiresNever counts only a later call with an earlier call behind it, and
	// never fires: evidence the right path was taken.
	FiresNever = "never"
	// FiresLaterMissing counts a turn's last earlier call, and fires when no
	// later call follows it: a step that should have come after.
	FiresLaterMissing = "later_missing"
)

// DefaultWithinTurns is how far back a check looks when the pack sets no
// window.
const DefaultWithinTurns = 1

// sequence is a tool_call_sequence block's parameters.
type sequence struct {
	later, earlier matcher
	withinTurns    int
	firesWhen      string
}

func sequenceParams(params map[string]any) (sequence, error) {
	var s sequence
	var err error
	if s.later, err = subMatcher(params, "later"); err != nil {
		return s, err
	}
	if s.earlier, err = subMatcher(params, "earlier"); err != nil {
		return s, err
	}
	if s.later.empty() {
		return s, fmt.Errorf("tool_call_sequence: later names no tool and no command")
	}
	s.withinTurns = DefaultWithinTurns
	if n := whole(params["within_turns"]); n > 0 {
		s.withinTurns = n
	}
	s.firesWhen = FiresEarlierMissing
	if v, ok := params["fires_when"].(string); ok && v != "" {
		s.firesWhen = v
	}
	// ran_only leaves out a later call a rule, a hook or the person refused,
	// or that failed: it is not a miss. With earlier_missing, an earlier call
	// that failed does not clear the case either.
	s.later.ranOnly, _ = params["ran_only"].(bool)
	switch s.firesWhen {
	case FiresEarlierMissing, FiresLaterPresent, FiresNever, FiresLaterMissing:
	default:
		return s, fmt.Errorf("tool_call_sequence: fires_when %q is not one this CLI runs", s.firesWhen)
	}
	if s.firesWhen != FiresLaterPresent && s.earlier.empty() {
		return s, fmt.Errorf("tool_call_sequence: fires_when %s needs earlier", s.firesWhen)
	}
	return s, nil
}

func subMatcher(params map[string]any, key string) (matcher, error) {
	one, _ := params[key].(map[string]any)
	if one == nil {
		return matcher{}, nil
	}
	m, err := matcherOf(one)
	if err != nil {
		return m, fmt.Errorf("tool_call_sequence: %s: %w", key, err)
	}
	return m, nil
}

// toolCallSequence counts each call matching later as one case: met when an
// earlier call is behind it within the window, an occurrence when not.
func toolCallSequence(in *Input, gate Gate, s sequence) Result {
	if s.firesWhen == FiresLaterMissing {
		return s.laterMissing(in, gate)
	}
	var out Result
	for i, t := range in.Turns {
		for _, c := range t.Calls {
			if !s.later.matches(c) || gate != nil && !gate(t, c) {
				continue
			}
			// Evidence of the right path needs both calls to have run.
			if s.firesWhen == FiresNever {
				if c.ran() && s.earlierBehind(in.Turns, i, c, true) {
					out.Counted = append(out.Counted, occurrenceOf(t, c))
				}
				continue
			}
			out.Counted = append(out.Counted, occurrenceOf(t, c))
			if s.firesWhen == FiresEarlierMissing && s.earlierBehind(in.Turns, i, c, s.later.ranOnly) {
				continue
			}
			out.Occurrences = append(out.Occurrences, occurrenceOf(t, c))
		}
	}
	return out
}

// earlierBehind reports whether an earlier call ran before c, in the same
// session, within the check's window of turns, or ahead of c in its own
// command line. With mustRun, a call that failed or was refused does not
// count.
func (s sequence) earlierBehind(turns []Turn, at int, c Call, mustRun bool) bool {
	if s.earlierInCall(c) && (!mustRun || c.ran()) {
		return true
	}
	for i := at; i >= 0 && i > at-s.withinTurns; i-- {
		if turns[i].SessionID != turns[at].SessionID {
			break
		}
		for _, before := range turns[i].Calls {
			// An earlier turn ran earlier in full; in c's own turn only the
			// calls ahead of it did.
			if i == at && before.Index >= c.Index {
				continue
			}
			if s.earlier.matches(before) && (!mustRun || before.ran()) {
				return true
			}
		}
	}
	return false
}

// earlierInCall reports a command line that runs the earlier step ahead of
// c's own, joined by && so c's step runs only when the earlier one passed.
func (s sequence) earlierInCall(c Call) bool {
	if s.earlier.command == nil || s.later.command == nil || !s.earlier.matches(c) {
		return false
	}
	e, l := s.earlier.command.FindStringIndex(c.Command), s.later.command.FindStringIndex(c.Command)
	if e == nil || l == nil || e[1] > l[0] {
		return false
	}
	gap := c.Command[e[1]:l[0]]
	return strings.Contains(gap, "&&") && !strings.ContainsAny(gap, ";|\n")
}

// laterMissing counts one case per turn: its last earlier call that ran and
// that the gate passes. The case is met when a later call that was not
// refused follows it, in the same session, within the window of turns.
func (s sequence) laterMissing(in *Input, gate Gate) Result {
	var out Result
	for i, t := range in.Turns {
		last := -1
		for j, c := range t.Calls {
			if s.earlier.matches(c) && c.ran() && (gate == nil || gate(t, c)) {
				last = j
			}
		}
		if last < 0 {
			continue
		}
		c := t.Calls[last]
		out.Counted = append(out.Counted, occurrenceOf(t, c))
		if !s.laterAfter(in.Turns, i, c) {
			out.Occurrences = append(out.Occurrences, occurrenceOf(t, c))
		}
	}
	return out
}

// laterAfter reports a later call after c, in the same session, within the
// window of turns.
func (s sequence) laterAfter(turns []Turn, at int, c Call) bool {
	for i := at; i < len(turns) && i < at+s.withinTurns; i++ {
		if turns[i].SessionID != turns[at].SessionID {
			break
		}
		for _, after := range turns[i].Calls {
			if i == at && after.Index <= c.Index {
				continue
			}
			if s.later.matches(after) && after.Ended != EndedRefused {
				return true
			}
		}
	}
	return false
}

// toolCallMatches counts every call the matcher names as an occurrence. It
// is the gate's block, used on its own where a pattern only needs a count.
func toolCallMatches(in *Input, gate Gate, m matcher) Result {
	var out Result
	for _, t := range in.Turns {
		for _, c := range t.Calls {
			if !m.matches(c) || gate != nil && !gate(t, c) {
				continue
			}
			out.Counted = append(out.Counted, occurrenceOf(t, c))
			out.Occurrences = append(out.Occurrences, occurrenceOf(t, c))
		}
	}
	return out
}
