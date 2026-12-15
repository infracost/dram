package agent

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/text"
)

// LimitError means the agent refused work because the account's
// plan or rate limit is exhausted (or would be by our headroom policy). It is
// a deferral, not a failed review.
type LimitError struct {
	Agent       string
	Basis       string
	ResetsAt    time.Time
	UsedPercent float64
	Detail      string
}

func (e *LimitError) Error() string {
	s := e.Agent + " usage limit"
	if e.UsedPercent > 0 {
		s += fmt.Sprintf(" (%.0f%% used)", e.UsedPercent)
	}
	if !e.ResetsAt.IsZero() {
		s += "; paused until " + text.Time(e.ResetsAt)
	}
	if e.Detail != "" {
		s += ": " + e.Detail
	}
	return s
}

func (e *LimitError) Row() collected.AgentPause {
	r := collected.AgentPause{Agent: e.Agent, Basis: e.Basis, Detail: e.Detail}
	if !e.ResetsAt.IsZero() {
		r.ResetsAt = e.ResetsAt.UTC()
	}
	if e.UsedPercent > 0 {
		used := e.UsedPercent
		r.UsedPercent = &used
	}
	return r
}

var limitPattern = regexp.MustCompile(`(?i)usage limit|rate[ _-]?limit|too many requests|quota (?:exceeded|exhausted)|hit your (?:usage )?limit|out of (?:credits|requests)|insufficient_quota|no (?:more |remaining )?premium requests`)
var limitResetUnix = regexp.MustCompile(`(?:\||resets?_?at"?\s*[:=]\s*)(\d{10})\b`)
var limitRetryIn = regexp.MustCompile(`(?i)(?:try again|retry|resets?) in (\d+)\s*(second|sec|minute|min|hour|hr|day)s?`)

// ClassifyLimit reports an agent limit from a failed call's stderr and
// agent error events, or nil. It ignores ordinary output. A failed event's
// result text is read only when the agent's process failed (exited), since
// an answer that exits cleanly can quote evidence that mentions limits.
func ClassifyLimit(agent string, stdout []byte, stderr string, exited bool) *LimitError {
	text := stderr + "\n" + errorEventText(stdout, exited)
	if !limitPattern.MatchString(text) {
		return nil
	}
	e := &LimitError{Agent: agent, Basis: "runner_error", Detail: sessions.Clip(strings.TrimSpace(text), 300)}
	if m := limitResetUnix.FindStringSubmatch(text); m != nil {
		n, _ := strconv.ParseInt(m[1], 10, 64)
		e.ResetsAt = time.Unix(n, 0).UTC()
	} else if m := limitRetryIn.FindStringSubmatch(text); m != nil {
		n, _ := strconv.Atoi(m[1])
		unit := map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}[strings.ToLower(m[2][:1])]
		e.ResetsAt = time.Now().Add(time.Duration(n) * unit).UTC()
	}
	return e
}

func errorEventText(stdout []byte, withResult bool) string {
	parts := []string{}
	events, _ := readEvents(stdout)
	for _, e := range events {
		if !e.failed() {
			continue
		}
		for _, f := range []messageField{e.Message, e.Error} {
			if s := cmp.Or(f.Text, f.Message); s != "" {
				parts = append(parts, s)
			}
		}
		// Claude reports its usage limit as the result text; an answer that
		// failed its schema is there too, as long JSON.
		if r := strings.TrimSpace(cmp.Or(e.Result.Text, e.Result.Message)); withResult && r != "" && len(r) <= 300 && !strings.ContainsAny(r, "\n{[") {
			parts = append(parts, r)
		}
	}
	return strings.Join(parts, "\n")
}

// CodexHeadroom reads Codex's newest rate-limit snapshot from its session
// files. It is advisory.
func CodexHeadroom(a Config, percent int) *LimitError {
	if percent >= 100 {
		return nil
	}
	home, err := codexHome(a.ConfigDir)
	if err != nil {
		return nil
	}
	type window struct {
		UsedPercent float64 `json:"used_percent"`
		ResetsAt    int64   `json:"resets_at"`
	}
	var snapshot struct {
		Primary, Secondary *window
		ReachedType        json.RawMessage `json:"rate_limit_reached_type"`
	}
	if raw := latestCodexRateLimits(filepath.Join(home, "sessions")); raw != nil {
		if err := json.Unmarshal(raw, &snapshot); err != nil {
			slog.Debug("codex rate limits unreadable; headroom not checked", "err", err)
			return nil
		}
	}
	var worst *LimitError
	for i, w := range []*window{snapshot.Primary, snapshot.Secondary} {
		if w == nil || !time.Unix(w.ResetsAt, 0).After(time.Now()) {
			continue
		}
		resets := time.Unix(w.ResetsAt, 0).UTC()
		if w.UsedPercent >= float64(percent) || set(snapshot.ReachedType) {
			if worst == nil || resets.After(worst.ResetsAt) {
				worst = &LimitError{Agent: config.Codex, Basis: "codex_rate_limits", ResetsAt: resets, UsedPercent: w.UsedPercent, Detail: fmt.Sprintf("%s window at or above the %d%% headroom threshold", []string{"primary", "secondary"}[i], percent)}
			}
		}
	}
	return worst
}

// Session files live under sessions/YYYY/MM/DD with sortable names, so the
// newest files are found without walking every historical day.
func latestCodexRateLimits(root string) json.RawMessage {
	dirs := []string{root}
	for depth := 0; depth < 3; depth++ {
		next := []string{}
		for _, dir := range dirs {
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				if e.IsDir() {
					next = append(next, filepath.Join(dir, e.Name()))
				}
			}
		}
		slices.Sort(next)
		if len(next) > 3 {
			next = next[len(next)-3:]
		}
		dirs = next
	}
	type file struct {
		path     string
		modified time.Time
	}
	files := []file{}
	for _, dir := range dirs {
		matches, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
		for _, path := range matches {
			if st, err := os.Stat(path); err == nil {
				files = append(files, file{path, st.ModTime()})
			}
		}
	}
	slices.SortFunc(files, func(a, b file) int { return b.modified.Compare(a.modified) })
	for _, f := range files[:min(5, len(files))] {
		if snapshot := lastRateLimits(f.path); snapshot != nil {
			return snapshot
		}
	}
	return nil
}

func lastRateLimits(path string) json.RawMessage {
	f, err := os.Open(path) // #nosec G304 -- a rollout log under the agent's own history
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	const tail = 512 << 10
	if st, e := f.Stat(); e == nil && st.Size() > tail {
		if _, e := f.Seek(st.Size()-tail, io.SeekStart); e != nil {
			return nil
		}
	}
	b, _ := io.ReadAll(f)
	lines := bytes.Split(b, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		var event struct {
			Payload struct {
				RateLimits map[string]json.RawMessage `json:"rate_limits"`
			}
		}
		if bytes.Contains(lines[i], []byte(`"rate_limits"`)) && json.Unmarshal(lines[i], &event) == nil && len(event.Payload.RateLimits) > 0 {
			r, _ := json.Marshal(event.Payload.RateLimits)
			return r
		}
	}
	return nil
}
