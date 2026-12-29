package sessions

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
)

// usageVersion keys saved UsageLogs, with ParserVersion. Raise it whenever
// ReadUsage would read the same file differently.
const usageVersion = "1"

const (
	// usageTail is how many bytes before Offset are checked for a rewrite. An
	// earlier edit that moves no bytes is missed, as agents only append.
	usageTail = 4096
	// maxUsageLine bounds the buffer kept between lines, not a line's length.
	maxUsageLine = 1 << 20
)

// usageCheckpoint is how many bytes are read between saves.
var usageCheckpoint int64 = 256 << 20

// UsageLog is the usage read from one Claude or Codex transcript so far, and
// what is needed to read on from there. It holds no conversation text.
type UsageLog struct {
	Version string `json:"version"`
	// Offset and Line are the end of the last whole line read, and Tail the
	// hash of the bytes before it.
	Offset          int64             `json:"offset"`
	Line            int64             `json:"line"`
	Tail            string            `json:"tail"`
	Mtime           int64             `json:"mtime"`
	SourceSessionID string            `json:"source_session_id"`
	Model           string            `json:"model"`
	Turn            string            `json:"turn,omitempty"`
	Forked          bool              `json:"forked,omitempty"`
	Described       bool              `json:"described,omitempty"`
	SelfCall        bool              `json:"self_call,omitempty"`
	Usage           []collected.Usage `json:"usage"`
	Snapshots       []collected.Usage `json:"snapshots,omitempty"`
}

// ReadUsage gives the usage and session ids Parse would for a Claude or Codex
// transcript, and whether a prompt in it starts with marker. The rest of the
// record is left out or partial. It reads on from saved when the file has only
// grown since, and calls save as it goes, so a read that is stopped partway is
// not lost.
func ReadUsage(ctx context.Context, file SourceFile, marker string, saved *UsageLog, save func(*UsageLog)) (Record, bool, error) {
	version := ParserVersion + "." + usageVersion + ":" + marker
	if saved != nil && (saved.Version != version || saved.Offset > file.Size) {
		saved = nil
	}
	if saved != nil && saved.Offset == file.Size {
		if saved.Mtime == file.Mtime {
			return saved.transcript(file).finishRecord(), saved.SelfCall, nil
		}
		// Written to without growing, so not only appended to.
		saved = nil
	}
	f, err := os.Open(file.Path)
	if err != nil {
		return Record{}, false, err
	}
	defer func() { _ = f.Close() }()
	if saved != nil {
		if tail, err := hashTail(f, saved.Offset); err != nil || tail != saved.Tail {
			saved = nil
		}
	}
	if saved == nil {
		saved = &UsageLog{Version: version}
	}
	t := saved.transcript(file)
	offset, line, selfCall := saved.Offset, saved.Line, saved.SelfCall
	// Saving is best effort: without it the next read only has more to do.
	checkpoint := func() {
		tail, err := hashTail(f, offset)
		if err != nil {
			return
		}
		save(&UsageLog{Version: version, Offset: offset, Line: line, Tail: tail, Mtime: file.Mtime, SourceSessionID: t.rec.Meta.SourceSessionID, Model: t.model, Turn: t.turn, Forked: t.forked, Described: t.described, SelfCall: selfCall, Usage: t.rec.Usage, Snapshots: t.snapshots})
	}
	br := bufio.NewReaderSize(io.NewSectionReader(f, offset, file.Size-offset), 256<<10)
	var buf []byte
	for next := offset + usageCheckpoint; ; {
		if err := ctx.Err(); err != nil {
			return Record{}, false, err
		}
		raw, err := readLine(br, buf)
		if err != nil && err != io.EOF {
			return Record{}, false, err
		}
		if err == io.EOF {
			// A last line without a newline may still be being written, so it
			// counts now but is read again next time.
			checkpoint()
			if len(raw) > 0 {
				selfCall = t.usageLine(raw, line+1, marker) || selfCall
			}
			return t.finishRecord(), selfCall, nil
		}
		line++
		offset += int64(len(raw))
		selfCall = t.usageLine(raw, line, marker) || selfCall
		if buf = raw; cap(buf) > maxUsageLine {
			buf = nil
		}
		if offset >= next {
			next = offset + usageCheckpoint
			checkpoint()
		}
	}
}

// transcript is where reading the file continues from.
func (u *UsageLog) transcript(file SourceFile) *transcript {
	t := newTranscript(file.Path, file.Source)
	if u.Offset == 0 {
		return t
	}
	t.rec.Meta.SourceSessionID = u.SourceSessionID
	t.model, t.turn, t.forked, t.described = u.Model, u.Turn, u.Forked, u.Described
	t.rec.Usage, t.snapshots = append(t.rec.Usage, u.Usage...), u.Snapshots
	if file.Source == config.Claude {
		for i, one := range t.rec.Usage {
			t.usage[strings.TrimPrefix(one.ID, "claude:")] = i
		}
	}
	return t
}

// finishRecord finishes a Claude or Codex transcript.
func (t *transcript) finishRecord() Record {
	if t.source == config.Codex {
		t.codexUsage()
	}
	return t.finish()
}

var codexUsageTypes = [][]byte{[]byte(`"session_meta"`), []byte(`"turn_context"`), []byte(`"token_usage_record"`), []byte(`"token_count"`)}

// usageLine reads a line if it can affect usage, and reports whether it is a
// prompt that starts with marker. Most of a transcript is conversation, which
// is skipped without decoding it: a quote inside a JSON string is escaped, so
// text that mentions a key never matches one.
func (t *transcript) usageLine(raw []byte, n int64, marker string) bool {
	marked := bytes.Contains(raw, []byte(marker))
	if !marked && !t.affectsUsage(raw) {
		return false
	}
	var l logLine
	if decodeLenient(raw, &l) != nil {
		return false
	}
	m := message{at: time.Time(l.Timestamp), ref: &collected.Ref{Path: t.path, Line: n}}
	if t.source == config.Codex {
		t.codexLine(l, &m)
	} else {
		t.claudeLine(l, &m)
	}
	if marked {
		t.message(m)
	}
	selfCall := false
	for _, e := range t.rec.Events {
		selfCall = selfCall || StartsWithMarker(e, marker)
	}
	t.rec.Events, t.rec.Facts, t.rec.Observations, t.rec.Issues = nil, nil, nil, nil
	t.models, t.skills, t.commands, t.unmarked, t.reads = nil, nil, nil, nil, nil
	clear(t.seen)
	clear(t.calls)
	clear(t.tools)
	return selfCall
}

func (t *transcript) affectsUsage(raw []byte) bool {
	if t.source == config.Codex {
		for _, kind := range codexUsageTypes {
			if bytes.Contains(raw, kind) {
				return true
			}
		}
		return false
	}
	if bytes.Contains(raw, []byte(`"usage"`)) || bytes.Contains(raw, []byte(`"model"`)) {
		return true
	}
	// The last session id a transcript names is its own.
	return bytes.Contains(raw, []byte(`"sessionId"`)) && !bytes.Contains(raw, []byte(`"sessionId":"`+t.rec.Meta.SourceSessionID+`"`))
}

// StartsWithMarker reports whether e is a prompt Dram itself sent an agent.
func StartsWithMarker(e collected.Evidence, marker string) bool {
	return e.Role == "user" && strings.HasPrefix(strings.TrimSpace(e.Text), marker)
}

// readLine reads a line with its newline into buf, growing it as needed.
func readLine(br *bufio.Reader, buf []byte) ([]byte, error) {
	buf = buf[:0]
	for {
		part, err := br.ReadSlice('\n')
		buf = append(buf, part...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return buf, err
		}
	}
}

// hashTail is tailHash. Tests replace it.
var hashTail = tailHash

func tailHash(f *os.File, offset int64) (string, error) {
	b := make([]byte, min(offset, usageTail))
	if _, err := f.ReadAt(b, offset-int64(len(b))); err != nil && err != io.EOF {
		return "", err
	}
	return collected.Hash(b), nil
}
