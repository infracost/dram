package history

import (
	"strings"
	"testing"

	"github.com/infracost/dram/internal/blocks/history/historytest"
	"github.com/infracost/dram/internal/collected"
)

// The digest is the history a model reads, so session facts stay out of it.
func TestSessionFactsStayOutOfTheDigest(t *testing.T) {
	plain := NewDigest(IndexReport(historytest.DigestHistory().R), account, since)
	r := historytest.DigestHistory().R
	for i := range r.Activity.Sessions {
		r.Activity.Sessions[i].SessionFacts = &collected.SessionFacts{Worktree: "yes", InstructionFiles: []collected.InstructionFile{{Path: "/w/sentinel-dir/CLAUDE.md", Load: true, Read: true}}}
	}
	withFacts := NewDigest(IndexReport(r), account, since)
	fitted, _ := withFacts.Fitted()
	want, _ := plain.Fitted()
	if fitted != want || withFacts.Text() != plain.Text() {
		t.Fatal("session facts changed the digest")
	}
	if strings.Contains(fitted, "sentinel-dir") {
		t.Fatal("the digest names an instruction file")
	}
}
