package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestClassifyLimitRecognisesAgentMessages(t *testing.T) {
	reset := time.Now().Add(3 * time.Hour).Unix()
	cases := []struct {
		stdout, stderr string
		hasReset       bool
	}{
		{`{"type":"result","is_error":true,"result":"Claude AI usage limit reached|` + fmt.Sprint(reset) + `"}`, "", true},
		{"", "ERROR: You've hit your usage limit. Try again in 45 minutes.", true},
		{`{"type":"error","message":"429 Too Many Requests"}`, "", false},
		{"", "Error: You have no premium requests remaining this month", false},
		{`[1]` + "\n" + `{"type":"turn.failed","is_error":"yes","error":{"message":"rate_limit exceeded"}}`, "", false},
	}
	for _, c := range cases {
		limit := ClassifyLimit("claude", []byte(c.stdout), c.stderr, true)
		if limit == nil || limit.ResetsAt.IsZero() == c.hasReset {
			t.Fatal(c, limit)
		}
	}
	// Ordinary assistant output can quote evidence that mentions limits.
	if ClassifyLimit("claude", []byte(`{"type":"result","result":"the user hit a rate limit"}`), "invalid schema", true) != nil {
		t.Fatal("non-error output classified as agent limit")
	}
	answer := `{"type":"result","is_error":true,"result":"{\"cases\":[{\"summary\":\"the user hit a rate limit and waited\"}]}"}`
	if ClassifyLimit("claude", []byte(answer), "", true) != nil {
		t.Fatal("an answer quoting a rate limit classified as agent limit")
	}
	// A short free-form answer from an agent that exited cleanly is not its limit.
	short := `{"type":"result","is_error":true,"result":"They hit a rate limit; retry in 30 days."}`
	if ClassifyLimit("claude", []byte(short), "", false) != nil {
		t.Fatal("a cleanly exiting agent's answer classified as agent limit")
	}
}

func writeCodexSession(t *testing.T, home string, used float64, resets time.Time) {
	t.Helper()
	dir := filepath.Join(home, "sessions", "2026", "10", "09")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf(`{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":%v,"window_minutes":10080,"resets_at":%d},"secondary":null,"rate_limit_reached_type":null}}}`, used, resets.Unix())
	if err := os.WriteFile(filepath.Join(dir, "rollout-a.jsonl"), []byte(`{"type":"session_meta"}`+"\n"+line+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCodexHeadroomUsesLatestSessionSnapshot(t *testing.T) {
	home := t.TempDir()
	writeCodexSession(t, home, 85, time.Now().Add(48*time.Hour))
	a := Config{ConfigDir: home}
	if limit := CodexHeadroom(a, 80); limit == nil || limit.UsedPercent != 85 {
		t.Fatal(limit)
	}
	if CodexHeadroom(a, 90) != nil || CodexHeadroom(a, 100) != nil {
		t.Fatal("headroom below threshold or disabled must not pause")
	}
	writeCodexSession(t, home, 99, time.Now().Add(-time.Hour))
	if CodexHeadroom(a, 80) != nil {
		t.Fatal("an elapsed window must not pause analysis")
	}
}
