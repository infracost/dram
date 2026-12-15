package sessions

import (
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
)

func TestMeasureContextUsesEachMessagesModel(t *testing.T) {
	sample := func(id string) collected.Evidence {
		return collected.Evidence{ID: "claude:context:" + id, ContextSignal: &collected.ContextSignal{Basis: "request_prompt_tokens", InputTokens: ptr(int64(1000))}}
	}
	r := Record{
		Events: []collected.Evidence{sample("a"), {ID: "claude:a:assistant"}, sample("b")},
		Usage:  []collected.Usage{{ID: "claude:a", Model: "small"}, {ID: "claude:b", Model: "unknown"}},
	}
	r.MeasureContext(func(model string) int64 { return map[string]int64{"small": 4000}[model] })
	if len(r.Events) != 2 || r.Events[1].ID != "claude:a:assistant" {
		t.Fatalf("a sample of an unknown model must be dropped: %+v", r.Events)
	}
	s := r.Events[0].ContextSignal
	if *s.ContextLimit != 4000 || *s.Fraction != 0.25 || r.Events[0].Text != `Recorded context telemetry: {"basis":"request_prompt_tokens","context_limit":4000,"fraction":0.25,"input_tokens":1000,"kind":""}` {
		t.Fatalf("sample = %+v, text %q", s, r.Events[0].Text)
	}
}

func TestLogTimeAcceptsTheLayoutsSourcesWrite(t *testing.T) {
	for raw, want := range map[string]string{
		`"2026-09-25T10:00:00Z"`:        "2026-09-25T10:00:00Z",
		`"2026-09-25T12:00:00.5+02:00"`: "2026-09-25T10:00:00.5Z",
		`"2026-09-25 10:00:00"`:         "2026-09-25T10:00:00Z",
		`"2026-09-25"`:                  "2026-09-25T00:00:00Z",
		`1790330400`:                    "2026-09-25T10:00:00Z",
		`1790330400000`:                 "2026-09-25T10:00:00Z",
		`"yesterday"`:                   "0001-01-01T00:00:00Z",
		`null`:                          "0001-01-01T00:00:00Z",
		`{"at":"2026-09-25T10:00:00Z"}`: "0001-01-01T00:00:00Z",
	} {
		var at logTime
		if err := at.UnmarshalJSON([]byte(raw)); err != nil || time.Time(at).Format(time.RFC3339Nano) != want {
			t.Errorf("%s: got %v, %v; want %q", raw, time.Time(at), err, want)
		}
	}
}
