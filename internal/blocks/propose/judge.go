package propose

import (
	"errors"
	"fmt"
	"sort"

	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
)

// Judge reads a recorded model answer against the history in r under cfg,
// and returns the records that survive verification, in id order. It is the proposal
// path's parse and verify stages without the call: no model is reached, no
// budget is charged and no price catalog is needed, so an evaluation case
// is judged on the rules alone.
func Judge(r *collected.Report, answer []byte, cfg Config) ([]store.Recommendation, error) {
	if r == nil || r.Activity == nil {
		return nil, errors.New("judge: the history has no activity")
	}
	proposals, err := cfg.parse(answer)
	if err != nil {
		return nil, fmt.Errorf("judge: %w", err)
	}
	x := history.IndexReport(r)
	since := r.Activity.Window.End.AddDate(0, 0, -cfg.WindowDays)
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	for _, a := range accounts(r) {
		d := history.NewDigest(x, a.account, since)
		c.replace(proposals, d, status.Statuses{}, cfg)
		c.verify(d, setupOf(a.root, d), cfg)
	}
	ids := make([]string, 0, len(c.Items))
	for id, one := range c.Items {
		if one.Verified {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	out := make([]store.Recommendation, 0, len(ids))
	for _, id := range ids {
		out = append(out, c.Items[id].Item)
	}
	return out, nil
}
