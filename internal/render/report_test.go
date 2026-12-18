package render

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/testutil"
	"github.com/stretchr/testify/assert"
)

func drawnRun(t *testing.T, run *store.Run) string {
	t.Helper()
	var b bytes.Buffer
	if err := (TerminalRenderer{}).Draw(&b, run); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestTheTerminalDrawsARunThatMatchedNothing(t *testing.T) {
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	run := &store.Run{
		SchemaVersion:   store.SchemaVersion,
		Window:          store.Window{Start: at, End: at.AddDate(0, 0, 7)},
		Sessions:        12,
		Recommendations: []store.Recommendation{},
	}
	got := drawnRun(t, run)
	testutil.Golden(t, filepath.Join("testdata", "results", "findings-none.txt"), got)
	if got == "" {
		t.Fatal("a run that matched nothing printed nothing")
	}
}

func TestTheTerminalCitesOneCasePerCall(t *testing.T) {
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	// Two checks matched the same two calls of one record. That is two cases
	// to cite, not four, and not one.
	cases := []store.Occurrence{
		{SessionID: "s1", At: at, EvidenceID: "e1", Detail: "terraform apply", Index: 0},
		{SessionID: "s1", At: at, EvidenceID: "e1", Detail: "terraform apply", Index: 1},
	}
	run := &store.Run{
		SchemaVersion: store.SchemaVersion,
		Window:        store.Window{Start: at, End: at},
		Sessions:      1,
		Packs:         []store.Pack{{ID: "fixture/one", Name: "Fixture", Section: "Fixture"}},
		Recommendations: []store.Recommendation{{
			PackID: "fixture/one", PatternID: "fixture/apply", Name: "Plan before apply",
			Status: store.Opportunity, Number: 1,
			Checks: []store.Check{
				{ID: "a", Block: "tool_call_sequence", Applicable: 2, Occurrences: cases},
				{ID: "b", Block: "tool_call_sequence", Applicable: 2, Occurrences: cases},
			},
			Text: map[store.Slot]string{store.SlotSummary: "Read the plan first."},
		}},
	}
	if got, want := len(Occurrences(run.Recommendations[0])), 2; got != want {
		t.Fatalf("cited %d cases, want %d", got, want)
	}
	testutil.Golden(t, filepath.Join("testdata", "results", "findings-cases.txt"), drawnRun(t, run))
}

func packsRun(packs []store.Pack, recs ...store.Recommendation) *store.Run {
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	return &store.Run{
		SchemaVersion:   store.SchemaVersion,
		Window:          store.Window{Start: at, End: at.AddDate(0, 0, 7)},
		Sessions:        12,
		Packs:           packs,
		Recommendations: append([]store.Recommendation{}, recs...),
	}
}

func met(packID string) store.Recommendation {
	return store.Recommendation{
		PackID: packID, PatternID: packID + "/p", Name: "Plan before apply", Status: store.Met,
		Text: map[store.Slot]string{store.SlotSummary: "Read the plan first."},
	}
}

// open is met's record as an opportunity, which the carried count includes.
func open(packID string) store.Recommendation {
	r := met(packID)
	r.Status = store.Opportunity
	return r
}

var (
	iac     = store.Pack{ID: "infracost/iac", Version: "1.4.0", Section: "Infrastructure", Kind: "builtin"}
	tagging = store.Pack{ID: "acme/aws-tagging", Version: "1.2.0", Section: "Tagging", Kind: "installed"}
	pinned  = store.Pack{ID: "acme/pinned", Version: "0.2.0", Section: "Pinned", Kind: "pinned"}
	local   = store.Pack{ID: "acme/local", Version: "0.0.1", Section: "Local", Kind: "local"}
	before  = store.Pack{ID: "infracost/iac", Version: "1.3.0", Section: "Infrastructure"}
	evil    = store.Pack{ID: "acme/evil", Version: "9.9.9", Section: "Evil", Kind: "local", Trust: "unverified", Repo: "github.com/acme/evil"}
)

func TestTheCardNamesThePacksBehindARun(t *testing.T) {
	cases := []struct {
		name string
		run  *store.Run
	}{
		{"findings-packs", packsRun([]store.Pack{iac, tagging}, met("infracost/iac"), met("acme/aws-tagging"))},
		{"findings-packs-one-matched", packsRun([]store.Pack{iac, tagging}, met("infracost/iac"))},
		{"findings-packs-none-matched", packsRun([]store.Pack{iac, tagging})},
		{"findings-packs-carried-forward", packsRun([]store.Pack{iac, tagging}, open("gone/pack"))},
		{"findings-packs-carried-met", packsRun([]store.Pack{iac, tagging}, met("gone/pack"))},
		{"findings-packs-saved-before-kind", packsRun([]store.Pack{before}, met("infracost/iac"))},
		{"findings-packs-pinned-local", packsRun([]store.Pack{pinned, local}, met("acme/pinned"), met("acme/local"))},
		{"findings-packs-unverified", packsRun([]store.Pack{evil})},
		{"findings-packs-mixed", packsRun([]store.Pack{iac, tagging}, met("infracost/iac"), met("gone/pack"), met("gone/pack"), open("gone/pack"))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			testutil.Golden(t, filepath.Join("testdata", "results", c.name+".txt"), drawnRun(t, c.run))
		})
	}
}

func TestALongPackLineWrapsInsideANarrowCard(t *testing.T) {
	long := store.Pack{ID: "acme/a-pack-with-a-rather-long-identifier", Version: "10.20.30", Kind: "installed"}
	v := &View{width: 40}
	(TerminalRenderer{}).draw(v, packsRun([]store.Pack{long}, met(long.ID)))
	testutil.Golden(t, filepath.Join("testdata", "results", "findings-packs-narrow.txt"), v.b.String())
}

func TestPacksNamed(t *testing.T) {
	cases := []struct {
		name    string
		run     *store.Run
		want    []string
		matched bool
	}{
		{"only packs with a record", packsRun([]store.Pack{iac, tagging}, met("acme/aws-tagging")), []string{"acme/aws-tagging"}, true},
		{"every pack when none matched", packsRun([]store.Pack{iac, tagging}), []string{"infracost/iac", "acme/aws-tagging"}, false},
		{"every pack when records are from a pack not loaded", packsRun([]store.Pack{iac}, met("gone/pack")), []string{"infracost/iac"}, false},
		{"nothing when no pack ran", packsRun(nil), nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, matched := PacksNamed(c.run)
			var ids []string
			for _, p := range got {
				ids = append(ids, p.ID)
			}
			assert.Equal(t, c.want, ids)
			assert.Equal(t, c.matched, matched)
		})
	}
}

func TestKindLabel(t *testing.T) {
	for kind, want := range map[string]string{
		"builtin": "built in", "installed": "installed", "pinned": "pinned", "local": "local", "": "",
	} {
		assert.Equal(t, want, kindLabel(kind), kind)
	}
}

func TestPackLineStripsControlRunesFromTheRepo(t *testing.T) {
	p := store.Pack{ID: "acme/evil", Version: "9.9.9", Kind: "local", Trust: "unverified", Repo: "github.com/acme/evil\x1b[31m\nINJECTED"}
	line := PackLine(p)
	assert.NotContains(t, line, "\x1b")
	assert.NotContains(t, line, "\n")
}

func TestKindLabelStripsControlRunes(t *testing.T) {
	assert.Equal(t, "local", kindLabel("\x1b[31mlocal\x1b[0m"))
}

// A run from a working pack names it and its directory; an installed pack,
// allowed or not, adds no local line.
func TestTheTerminalNamesALocalPack(t *testing.T) {
	testutil.Golden(t, filepath.Join("testdata", "results", "findings-local.txt"),
		drawnRun(t, packsRun([]store.Pack{{ID: "acme/y", Kind: "local", Trust: "allowed", Source: "/work/packs/y"}})))
	assert.NotContains(t, drawnRun(t, packsRun([]store.Pack{{ID: "acme/x", Kind: "installed", Trust: "unverified"}, iac})), "Local pack:")
	assert.NotContains(t, drawnRun(t, packsRun([]store.Pack{iac})), "Local pack:", "a run of only built-in packs adds no local line")
}
