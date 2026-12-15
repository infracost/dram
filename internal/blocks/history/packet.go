package history

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/infracost/dram/internal/text"
)

// Packet is redacted, size-bounded text about one session or the seam
// between two, for a judge to read. Refs resolves the packet's prompt labels
// to the prompts' evidence IDs.
type Packet struct {
	Text     string
	Refs     map[string]string
	Coverage PacketCoverage
}

// PacketCoverage is how much of a packet's sessions it holds: prompts
// rendered one by one, prompts rendered only in a summary line, and prompts
// left out. Shortened is set when prompts were cut shorter and replies left
// out to fit.
type PacketCoverage struct {
	Prompts    int  `json:"prompts"`
	Shown      int  `json:"shown"`
	Summarized int  `json:"summarized,omitempty"`
	Omitted    int  `json:"omitted,omitempty"`
	Shortened  bool `json:"shortened,omitempty"`
	Bytes      int  `json:"bytes"`
}

// Pair is a later session and the session it most likely continued.
type Pair struct {
	Earlier, Later *Session
}

// Caps on a session packet and on each side of a pair packet, framing
// included.
const (
	sessionPacketMaxBytes = 40_000
	pairSideMaxBytes      = 20_000
)

// handoffGap is the longest a later session can start after an earlier one
// ends and still be paired with it.
const handoffGap = 24 * time.Hour

// pairMaxFlags caps each turn's flags and background-task lines in a pair
// packet, so the turn at the seam always fits its side.
const pairMaxFlags = 20

// Pairs are the digest's later sessions, in session order, each with its
// predecessor: the session in the same working directory that ended most
// recently before it started, at most handoffGap before, with the lower
// session ID on a tie. Both must have started inside the window. A session
// that inherited another's context is never a later session, and one with
// records after the window, whose end is unknown, never an earlier one.
func (d *Digest) Pairs() []Pair {
	out := []Pair{}
	for _, later := range d.Sessions {
		if later.inherited || !d.pairable(later) {
			continue
		}
		var best *Session
		for _, earlier := range d.Sessions {
			if earlier == later || earlier.Dir != later.Dir || earlier.cutShort || !d.pairable(earlier) {
				continue
			}
			if gap := later.Start.Sub(earlier.ended); gap <= 0 || gap > handoffGap {
				continue
			}
			if best == nil || cmp.Or(earlier.ended.Compare(best.ended), cmp.Compare(best.SessionID, earlier.SessionID)) > 0 {
				best = earlier
			}
		}
		if best != nil {
			out = append(out, Pair{Earlier: best, Later: later})
		}
	}
	return out
}

// SessionPacket is one session in at most sessionPacketMaxBytes. It renders
// every prompt in full if that fits; else it keeps the session's notable
// prompts in full and collapses runs of ordinary ones; else it also
// shortens prompts and leaves out replies; else it shows only notable
// prompts, leaving out the cheapest until the rest fit.
func (d *Digest) SessionPacket(s *Session) Packet {
	r := &renderer{d: d, cleaned: map[cleanKey]string{}}
	notable := notable([]*Session{s})
	for _, st := range []style{
		{prompt: digestPrompt, reply: digestReply},
		{prompt: digestPrompt, reply: digestReply, notable: notable},
		{prompt: digestShortPrompt, notable: notable},
	} {
		if p := r.sessionPacket(s, nil, st); p.Coverage.Bytes <= sessionPacketMaxBytes {
			return p
		}
	}
	kept := slices.DeleteFunc(slices.Clone(s.Turns), func(t *Turn) bool { return !notable[t] })
	// Equal spends, as on an unpriced session, keep the latest prompts.
	slices.SortStableFunc(kept, func(a, b *Turn) int {
		return cmp.Or(b.Parsed.SpendHighUSD.Cmp(a.Parsed.SpendHighUSD), b.Parsed.At.Compare(a.Parsed.At))
	})
	for {
		shown := map[*Turn]bool{}
		for _, t := range kept {
			shown[t] = true
		}
		p := r.sessionPacket(s, shown, style{prompt: digestShortPrompt})
		if p.Coverage.Bytes <= sessionPacketMaxBytes || len(kept) == 0 {
			return p
		}
		kept = kept[:len(kept)*9/10]
	}
}

// PairPacket is the end of earlier and the start of later, each side in at
// most pairSideMaxBytes. Each side is filled outward from the seam, so the
// turns nearest the handoff are the last left out, and a prompt is shown or
// left out, never summarized. The packet's heading and the gap line count
// against the later side.
func (d *Digest) PairPacket(earlier, later *Session) Packet {
	r := &renderer{d: d, cleaned: map[cleanKey]string{}, maxFlags: pairMaxFlags}
	ended := earlier.ended
	frame := fmt.Sprintf("# Handoff | project %s | gap %s: earlier session ended %s, later session started %s\n",
		later.Project, duration(later.Start.Sub(ended)), ended.Format("2006-01-02 15:04"), later.Start.Format("2006-01-02 15:04"))
	p := Packet{Refs: map[string]string{}}
	before := r.pairSide(&p, earlier, "Earlier session", "E", 0, true)
	after := r.pairSide(&p, later, "Later session", "L", len(frame), false)
	p.Text = frame + before + after
	p.Coverage.Bytes = len(p.Text)
	return p
}

// pairable reports whether s can be either side of a pair: it started inside
// the window, its times are known, and it has a working directory.
func (d *Digest) pairable(s *Session) bool {
	return s.complete && s.Dir != "" && !s.Start.IsZero() && !s.ended.IsZero() && (d.Until.IsZero() || s.Start.Before(d.Until))
}

// sessionPacket renders the turns of s in shown, every turn when shown is
// nil, in session order as st says, with a line for those it leaves out.
func (r *renderer) sessionPacket(s *Session, shown map[*Turn]bool, st style) Packet {
	p := Packet{Refs: map[string]string{}, Coverage: PacketCoverage{Prompts: len(s.Turns), Shortened: st.prompt < digestPrompt || st.reply < digestReply}}
	var b strings.Builder
	renderSessionHeader(&b, "Session", s)
	for _, e := range s.Episodes {
		turns := slices.DeleteFunc(slices.Clone(e.Turns), func(t *Turn) bool { return shown != nil && !shown[t] })
		if len(turns) == 0 {
			continue
		}
		if e.N > 0 {
			renderEpisodeHeader(&b, "Session", e)
		}
		individual, summarized := r.renderTurns(&b, turns, st)
		p.Coverage.Shown, p.Coverage.Summarized = p.Coverage.Shown+individual, p.Coverage.Summarized+summarized
		// Only prompts on their own line can be cited: renderTurns collapses a
		// run of two or more ordinary prompts, so a lone one keeps its line.
		for i, t := range turns {
			alone := (i == 0 || st.notable[turns[i-1]]) && (i == len(turns)-1 || st.notable[turns[i+1]])
			if st.notable == nil || st.notable[t] || alone {
				p.Refs[promptLabel(t)] = t.Parsed.Prompt.ID
			}
		}
	}
	if p.Coverage.Omitted = len(s.Turns) - p.Coverage.Shown - p.Coverage.Summarized; p.Coverage.Omitted > 0 {
		fmt.Fprintf(&b, "\n(%s left out for size)\n", text.Plural(p.Coverage.Omitted, "prompt"))
	}
	p.Text = b.String()
	p.Coverage.Bytes = len(p.Text)
	return p
}

// pairSide renders one side of a pair packet in pairSideMaxBytes less
// reserved: s's header, then its turns taken one by one from its end when
// fromEnd is set, else from its start, until the next does not fit. It adds
// the side's prompts to p's refs and coverage.
func (r *renderer) pairSide(p *Packet, s *Session, title, prefix string, reserved int, fromEnd bool) string {
	var head strings.Builder
	renderSessionHeader(&head, title, s)
	n := len(s.Turns)
	lines, size := []string{}, reserved+head.Len()
	for k := range n {
		i := k
		if fromEnd {
			i = n - 1 - k
		}
		label := prefix + strconv.Itoa(i+1)
		var b strings.Builder
		r.renderTurn(&b, s.Turns[i], label, digestPrompt, digestReply)
		if size+b.Len()+len(omittedLine(prefix, k+1, n, fromEnd)) > pairSideMaxBytes {
			break
		}
		lines, size = append(lines, b.String()), size+b.Len()
		p.Refs[label] = s.Turns[i].Parsed.Prompt.ID
	}
	p.Coverage.Prompts += n
	p.Coverage.Shown += len(lines)
	p.Coverage.Omitted += n - len(lines)
	note := omittedLine(prefix, len(lines), n, fromEnd)
	if fromEnd {
		slices.Reverse(lines)
		return head.String() + note + strings.Join(lines, "")
	}
	return head.String() + strings.Join(lines, "") + note
}

// omittedLine says which of a side's n prompts are left out once taken have
// been taken from its end when fromEnd is set, else from its start, or is ""
// when none are.
func omittedLine(prefix string, taken, n int, fromEnd bool) string {
	if taken >= n {
		return ""
	}
	from, to := taken, n-1
	if fromEnd {
		from, to = 0, n-1-taken
	}
	if from == to {
		return fmt.Sprintf("(%s%d: 1 prompt left out for size)\n", prefix, from+1)
	}
	return fmt.Sprintf("(%s%d-%s%d: %s left out for size)\n", prefix, from+1, prefix, to+1, text.Plural(to-from+1, "prompt"))
}
