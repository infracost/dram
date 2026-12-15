package tasks

import (
	"slices"
	"time"

	"github.com/infracost/dram/internal/catalog"
	"github.com/infracost/dram/internal/collected"
	"github.com/shopspring/decimal"
)

// SessionEvidence is a session in the report with its evidence in time
// order.
type SessionEvidence struct {
	Session collected.Session
	Events  []*collected.Evidence
}

// SessionEvents collects each session's work record evidence once and in
// time order. withSamples puts its context samples in too.
func SessionEvents(r *collected.Report, withSamples bool) []SessionEvidence {
	byID := EvidenceByID(r)
	sessions := r.Activity.Sessions
	out := make([]SessionEvidence, 0, len(sessions))
	for _, s := range sessions {
		var ids []string
		if withSamples {
			ids = slices.Clone(s.ContextSampleIDs)
		}
		for _, w := range s.WorkRecords {
			ids = append(ids, w.EvidenceIDs...)
		}
		rows := []*collected.Evidence{}
		seen := map[string]bool{}
		for _, id := range ids {
			if e := byID[id]; e != nil && !seen[id] {
				seen[id] = true
				rows = append(rows, e)
			}
		}
		slices.SortStableFunc(rows, func(a, b *collected.Evidence) int {
			return a.Timestamp.Compare(b.Timestamp)
		})
		out = append(out, SessionEvidence{Session: s, Events: rows})
	}
	return out
}

// EvidenceByID indexes a report's records by id.
func EvidenceByID(r *collected.Report) map[string]*collected.Evidence {
	out := make(map[string]*collected.Evidence, len(r.Evidence))
	for i := range r.Evidence {
		out[r.Evidence[i].ID] = &r.Evidence[i]
	}
	return out
}

// SessionCost is a session's priced cost range, the premium part of its high
// estimate, and how many usage records were unpriced.
type SessionCost struct {
	LowUSD, HighUSD, TopTierHighUSD decimal.Decimal
	Unpriced                        int
}

// PremiumModels reports whether a model is premium, by the cohort the report
// recorded or, without one, the active catalog's.
func PremiumModels(a *collected.Activity) func(string) bool {
	if a == nil || a.Catalog == nil || a.Catalog.PremiumModels == nil {
		return catalog.Active().Premium
	}
	models := a.Catalog.PremiumModels
	return func(model string) bool { return slices.Contains(models, model) }
}

// SessionCosts sums estimated API cost per session from the priced usage
// records, and the part of it on premium models.
func SessionCosts(r *collected.Report) map[string]SessionCost {
	sessionOf := map[string]string{}
	for _, u := range r.Usage {
		sessionOf[u.ID] = u.SessionID
	}
	out := map[string]SessionCost{}
	if r.Activity.APICost == nil {
		return out
	}
	isPremium := PremiumModels(r.Activity)
	for _, row := range r.Activity.APICost.Rows {
		sessionID := sessionOf[row.UsageID]
		if sessionID == "" {
			continue
		}
		c := out[sessionID]
		if row.Status == collected.CostEstimated {
			c.LowUSD = c.LowUSD.Add(*row.LowUSD)
			c.HighUSD = c.HighUSD.Add(*row.HighUSD)
			if isPremium(row.Model) {
				c.TopTierHighUSD = c.TopTierHighUSD.Add(*row.HighUSD)
			}
		} else {
			c.Unpriced++
		}
		out[sessionID] = c
	}
	return out
}

// Percent is n as a whole percentage of d, rounded down, or 0 when d is 0.
func Percent(n, d int) int {
	if d == 0 {
		return 0
	}
	return n * 100 / d
}

// Unique sorts and removes duplicates; an empty input is an empty, non-nil
// list.
func Unique(v []string) []string {
	out := slices.Clone(v)
	slices.Sort(out)
	out = slices.Compact(out)
	if out == nil {
		out = []string{}
	}
	return out
}

// Halves splits the report window at its midpoint.
type Halves struct{ middle time.Time }

// WindowHalves is the midpoint split of r's window.
func WindowHalves(r *collected.Report) Halves {
	start, end := r.Activity.Window.Start, r.Activity.Window.End
	return Halves{start.Add(end.Sub(start) / 2)}
}

// Of is 0 for a time in the first half of the window and 1 for the second.
func (h Halves) Of(t time.Time) int {
	if !h.middle.IsZero() && !t.Before(h.middle) {
		return 1
	}
	return 0
}
