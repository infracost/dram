package collected

import (
	"time"

	"github.com/shopspring/decimal"
)

// Stats are the figures read straight from the histories, with no model run:
// the usage recorded in a window, repriced at published API rates like
// APICost (a counterfactual estimate, not an invoice).
type Stats struct {
	Window          Window                `json:"window"`
	Sessions        int                   `json:"sessions"`
	LowUSD          decimal.Decimal       `json:"low_usd"`
	HighUSD         decimal.Decimal       `json:"high_usd"`
	UnpricedRecords int64                 `json:"unpriced_records"`
	BySource        map[string]SpendGroup `json:"by_source"`
	UnreadableFiles int                   `json:"unreadable_files"`

	// CatalogUnavailable is set when no price catalog has been fetched or
	// cached yet, so every record is unpriced.
	CatalogUnavailable bool `json:"catalog_unavailable,omitempty"`

	// Catalog says when the prices were taken. It is absent with no catalog.
	Catalog *StatsCatalog `json:"catalog,omitempty"`

	// UnverifiedPacks are the ids of loaded packs whose prompt text came
	// from a source that is neither built in nor allowed.
	UnverifiedPacks []string `json:"unverified_packs,omitempty"`
}

// StatsCatalog is the age of the prices Stats used. Stale is never set when
// DRAM_CATALOG turns off fetching, because no fetch could refresh them.
type StatsCatalog struct {
	TakenAt *time.Time `json:"taken_at"`
	Stale   bool       `json:"stale"`
}

// SpendGroup totals one source's sessions in Stats. A session's subagents
// are part of it.
type SpendGroup struct {
	Sessions        int             `json:"sessions"`
	LowUSD          decimal.Decimal `json:"low_usd"`
	HighUSD         decimal.Decimal `json:"high_usd"`
	UnpricedRecords int64           `json:"unpriced_records"`
}
