package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
)

const (
	DefaultBaseURL = "https://api.cost.dev"
	listQuery      = "/v1/models?lifecycle=all"
	maxBody        = 32 << 20
	detailWorkers  = 8
	requestTimeout = 5 * time.Second
)

type rawItem struct {
	ID            string            `json:"id"`
	Aliases       []string          `json:"aliases"`
	ContextWindow int64             `json:"context_window"`
	Prices        map[string]string `json:"prices"`
	LineupTier    string            `json:"lineup_tier"`
	Offering      *Offering         `json:"selected_offering"`
}

type rawDetail struct {
	PriceBooks []struct {
		ID         string `json:"id"`
		Components []struct {
			Dimension string `json:"dimension"`
			Price     string `json:"price"`
			Tiers     *struct {
				Basis  string `json:"basis_dimension"`
				Ranges []struct {
					Lte   *int64 `json:"lte"`
					Gt    *int64 `json:"gt"`
					Price string `json:"price"`
				} `json:"ranges"`
			} `json:"tiers"`
		} `json:"components"`
	} `json:"all_price_books"`
}

type Result struct {
	Catalog  *Catalog
	Warnings []string
}

// Fetch reads the catalog from cost.dev. A model whose tier detail fails to
// load takes its tiers from fallback when that has the model with the same
// price book and base prices, else its tiers are unknown. fallback may be nil.
func Fetch(ctx context.Context, client *http.Client, base string, now time.Time, fallback *Catalog) (Result, error) {
	base = strings.TrimRight(base, "/")
	var list struct {
		DataVersion map[string]string `json:"data_version"`
		Items       []rawItem         `json:"items"`
	}
	if err := getJSON(ctx, client, base+listQuery, &list); err != nil {
		return Result{}, err
	}
	if len(list.Items) == 0 {
		return Result{}, fmt.Errorf("cost.dev returned no models")
	}
	models := make([]Model, len(list.Items))
	for i, it := range list.Items {
		models[i] = it.model()
	}
	warnings := addTiers(ctx, client, base, models, fallback)
	for i := range models {
		if err := sanitize(&models[i]); err != nil {
			warnings = append(warnings, models[i].ID+": "+err.Error())
		}
	}
	c := &Catalog{TakenAt: now.UTC().Truncate(time.Second), Source: base + listQuery, DataVersion: list.DataVersion, Models: models, origin: originNetwork}
	return Result{Catalog: c.build(), Warnings: warnings}, nil
}

func (it rawItem) model() Model {
	m := Model{ID: it.ID, Aliases: it.Aliases, ContextWindow: it.ContextWindow, LineupTier: it.LineupTier}
	if it.Offering == nil || !it.Offering.standard() {
		return m
	}
	m.Offering = it.Offering
	m.Prices = Prices{
		Input:        it.Prices["input_tokens_per_1000000"],
		Output:       it.Prices["output_tokens_per_1000000"],
		CachedInput:  it.Prices["cached_input_tokens_per_1000000"],
		CacheWrite5m: it.Prices["cache_write_5m_tokens_per_1000000"],
		CacheWrite1h: it.Prices["cache_write_1h_tokens_per_1000000"],
	}
	return m
}

func (o Offering) standard() bool {
	return o.Channel == "direct" && o.ServiceMode == "realtime" && o.Region == "global" && o.Currency == "USD"
}

func addTiers(ctx context.Context, client *http.Client, base string, models []Model, fallback *Catalog) []string {
	var mu sync.Mutex
	var warnings []string
	var g errgroup.Group
	g.SetLimit(detailWorkers)
	for i := range models {
		m := &models[i]
		if m.Offering == nil || !m.Offering.Tiered {
			continue
		}
		g.Go(func() error {
			var d rawDetail
			err := getJSON(ctx, client, base+"/v1/models/"+url.PathEscape(m.ID), &d)
			if err == nil {
				var tiers []Tier
				if tiers, err = d.tiers(m.Offering.PriceBookID, m.Prices); err == nil {
					m.Tiers = tiers
					return nil
				}
			}
			if tiers, ok := previousTiers(*m, fallback); ok {
				m.Tiers = tiers
			} else {
				m.TiersUnknown = true
			}
			mu.Lock()
			warnings = append(warnings, m.ID+": "+err.Error())
			mu.Unlock()
			return nil
		})
	}
	_ = g.Wait() // failures become warnings
	slices.Sort(warnings)
	return warnings
}

func previousTiers(m Model, fallback *Catalog) ([]Tier, bool) {
	if fallback == nil {
		return nil, false
	}
	for _, p := range fallback.Models {
		if p.ID == m.ID && !p.TiersUnknown && p.Offering != nil && p.Offering.Tiered && p.Offering.PriceBookID == m.Offering.PriceBookID && p.Prices == m.Prices {
			return p.Tiers, true
		}
	}
	return nil, false
}

func (d rawDetail) tiers(book string, base Prices) ([]Tier, error) {
	for _, b := range d.PriceBooks {
		if b.ID != book {
			continue
		}
		thresholds := []int64{}
		for _, c := range b.Components {
			if c.Tiers == nil {
				continue
			}
			if c.Tiers.Basis != "input_tokens" {
				return nil, fmt.Errorf("tier basis %s on %s", c.Tiers.Basis, c.Dimension)
			}
			if !(&Prices{}).set(c.Dimension, "") {
				return nil, fmt.Errorf("tiered dimension %s", c.Dimension)
			}
			for _, r := range c.Tiers.Ranges {
				if r.Gt != nil && !slices.Contains(thresholds, *r.Gt) {
					thresholds = append(thresholds, *r.Gt)
				}
			}
		}
		slices.Sort(thresholds)
		tiers := make([]Tier, 0, len(thresholds))
		for _, t := range thresholds {
			p := base
			for _, c := range b.Components {
				if c.Tiers == nil {
					continue
				}
				found := false
				for _, r := range c.Tiers.Ranges {
					if (r.Gt == nil || *r.Gt <= t) && (r.Lte == nil || t < *r.Lte) {
						p.set(c.Dimension, r.Price)
						found = true
						break
					}
				}
				if !found {
					return nil, fmt.Errorf("no range above %d on %s", t, c.Dimension)
				}
			}
			tiers = append(tiers, Tier{AboveInputTokens: t, Prices: p})
		}
		return tiers, nil
	}
	return nil, fmt.Errorf("selected price book %s not in model detail", book)
}

func (p *Prices) set(dimension, price string) bool {
	switch dimension {
	case "input_tokens":
		p.Input = price
	case "output_tokens":
		p.Output = price
	case "cached_input_tokens":
		p.CachedInput = price
	case "cache_write_5m_tokens":
		p.CacheWrite5m = price
	case "cache_write_1h_tokens":
		p.CacheWrite1h = price
	default:
		return false
	}
	return true
}

func getJSON(ctx context.Context, client *http.Client, u string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("cost.dev %s returned %s", u, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
