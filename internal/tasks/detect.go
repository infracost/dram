package tasks

import (
	"context"
	"slices"

	"github.com/infracost/dram/internal/catalog"
	"github.com/infracost/dram/internal/collected"
)

// DetectionRules holds the thresholds workflow and git detection use. They
// are policy choices, not measured constants, and are not configurable.
type DetectionRules struct {
	CorrectionRatePercent, SurvivalDays, SurvivalPercent, WorkflowMinDays int
	GitFetch                                                              bool
}

// DefaultDetectionRules is what every run detects with; only GitFetch comes
// from the run's settings.
func DefaultDetectionRules() DetectionRules {
	return DetectionRules{WorkflowMinDays: 3, CorrectionRatePercent: 50, SurvivalDays: 14, SurvivalPercent: 60}
}

// CatalogRecord records the price catalog a run read, and which of the models
// it saw are premium.
func CatalogRecord(c *catalog.Catalog, recorded []string) *collected.CatalogRecord {
	premium := []string{}
	for _, name := range recorded {
		if c.Premium(name) && !slices.Contains(premium, name) {
			premium = append(premium, name)
		}
	}
	slices.Sort(premium)
	return &collected.CatalogRecord{Origin: c.Origin(), TakenAt: c.TakenAt, Source: c.Source, SHA256: c.Hash(), PremiumCohort: c.PremiumDigest(), PremiumModels: premium}
}

// AttachDeterministicEvidence records recurring workflows and local git
// acceptance. Git observations join the evidence list but no work record.
func AttachDeterministicEvidence(ctx context.Context, r *collected.Report, rules DetectionRules) {
	git, evidence := GitAcceptance(ctx, r, rules.git())
	activity := collected.Activity{}
	if r.Activity != nil {
		activity = *r.Activity
	}
	activity.Workflows = DetectWorkflows(r, rules.workflows())
	activity.GitAcceptance = git
	r.Activity = &activity
	seen := map[string]bool{}
	events := []collected.Evidence{}
	for _, e := range r.Evidence {
		if e.Role != "git_observation" {
			events = append(events, e)
			seen[e.ID] = true
		}
	}
	for _, e := range evidence {
		if !seen[e.ID] {
			events = append(events, e)
		}
	}
	r.Evidence = events
}

func (r DetectionRules) git() GitRules {
	return GitRules{SurvivalDays: r.SurvivalDays, SurvivalPercent: r.SurvivalPercent, Fetch: r.GitFetch}
}

func (r DetectionRules) workflows() WorkflowRules {
	return WorkflowRules{MinDays: r.WorkflowMinDays, CorrectionRatePercent: r.CorrectionRatePercent}
}
