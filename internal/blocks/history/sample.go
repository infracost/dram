package history

import (
	"cmp"
	"encoding/binary"
	"hash/fnv"
	"slices"
	"strings"
	"time"
)

// LastTurn is when the session's last turn ended.
func (s *Session) LastTurn() time.Time {
	var out time.Time
	for _, t := range s.Turns {
		if t.Parsed.Ended.After(out) {
			out = t.Parsed.Ended
		}
	}
	return out
}

// NewSince are the sessions whose last turn ended after since, every session
// when since is zero.
func (d *Digest) NewSince(since time.Time) []*Session {
	out := []*Session{}
	for _, s := range d.Sessions {
		if s.LastTurn().After(since) {
			out = append(out, s)
		}
	}
	return out
}

// Sample picks whole sessions whose text adds up to at most share of every
// session's, or returns nil when that is all of them. Sessions new since
// since go first, newest first, and older ones fill what is left at random.
// The same seed picks the same sessions.
func (d *Digest) Sample(since time.Time, share float64, seed uint64) map[*Session]bool {
	r := d.renderer()
	size := map[*Session]int{}
	total := 0
	for _, s := range d.Sessions {
		var b strings.Builder
		r.renderSession(&b, s, s.Episodes, style{prompt: digestPrompt, reply: digestReply})
		size[s] = b.Len()
		total += b.Len()
	}
	maxBytes := int(share * float64(total))
	if total <= maxBytes {
		return nil
	}
	fresh, old, newBytes := []*Session{}, []*Session{}, 0
	for _, s := range d.Sessions {
		if s.LastTurn().After(since) {
			fresh, newBytes = append(fresh, s), newBytes+size[s]
		} else {
			old = append(old, s)
		}
	}
	slices.SortStableFunc(fresh, func(a, b *Session) int { return b.LastTurn().Compare(a.LastTurn()) })
	slices.SortFunc(old, func(a, b *Session) int { return cmp.Compare(shuffled(seed, a), shuffled(seed, b)) })
	keep, left := map[*Session]bool{}, maxBytes
	take := func(pool []*Session) {
		for _, s := range pool {
			if size[s] <= left {
				keep[s], left = true, left-size[s]
			}
		}
	}
	take(fresh)
	if newBytes <= maxBytes {
		take(old)
	}
	return keep
}

// shuffled is the session's place in a random order that seed fixes.
func shuffled(seed uint64, s *Session) uint64 {
	h := fnv.New64a()
	_, _ = h.Write(binary.LittleEndian.AppendUint64(nil, seed))
	_, _ = h.Write([]byte(s.SessionID))
	return h.Sum64()
}
