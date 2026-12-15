package collected

import "testing"

func TestReviewErrorSummary(t *testing.T) {
	for _, tc := range []struct {
		err  ReviewError
		want string
	}{
		{ReviewError{Agent: "codex", Error: "codex analysis failed (exit status 1): 2026-09-20T10:00:00.1Z  WARN codex_core::config: noise\n2026-09-20T10:00:01.1Z ERROR codex_rmcp_client::oauth: error=failed to refresh OAuth tokens\nReading prompt from stdin...\n"}, "analysis failed (exit status 1): failed to refresh OAuth tokens"},
		{ReviewError{Agent: "claude", Error: "claude analysis failed (exit status 2): Error: not logged in"}, "analysis failed (exit status 2): Error: not logged in"},
		{ReviewError{Agent: "copilot", Error: "copilot analysis failed (exit status 1): first\nlast line\n"}, "analysis failed (exit status 1): last line"},
		{ReviewError{Error: "review failed: timeout"}, "review failed: timeout"},
	} {
		if got := tc.err.Summary(); got != tc.want {
			t.Errorf("Summary() = %q, want %q", got, tc.want)
		}
	}
}
