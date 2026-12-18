package checks

import "fmt"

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
	switch s.firesWhen {
	case FiresEarlierMissing, FiresLaterPresent, FiresNever:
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
			if s.firesWhen == FiresEarlierMissing && s.earlierBehind(in.Turns, i, c, false) {
				continue
			}
			out.Occurrences = append(out.Occurrences, occurrenceOf(t, c))
		}
	}
	return out
}

// earlierBehind reports whether an earlier call ran before c, in the same
// session, within the check's window of turns. With mustRun, a call that
// failed or was refused does not count.
func (s sequence) earlierBehind(turns []Turn, at int, c Call, mustRun bool) bool {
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
