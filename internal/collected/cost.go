package collected

import (
	"math/big"
	"time"

	"github.com/shopspring/decimal"
)

// APICost is the recorded usage repriced at published API rates. It is a
// counterfactual estimate, not an invoice.
type APICost struct {
	Assumptions                       []string             `json:"assumptions"`
	CatalogDataVersion                map[string]string    `json:"catalog_data_version"`
	CatalogResponseSHA256             string               `json:"catalog_response_sha256"`
	CatalogSource                     string               `json:"catalog_source"`
	Category                          string               `json:"category"`
	Currency                          string               `json:"currency"`
	Models                            map[string]ModelCost `json:"models"`
	PricedSubtotalHighUSD             decimal.Decimal      `json:"priced_subtotal_high_usd"`
	PricedSubtotalLowUSD              decimal.Decimal      `json:"priced_subtotal_low_usd"`
	RateDate                          string               `json:"rate_date"`
	Rows                              []CostRow            `json:"rows"`
	Scenario                          string               `json:"scenario"`
	SyntheticZeroUsageRecordsExcluded int                  `json:"synthetic_zero_usage_records_excluded"`
	UnpricedRecords                   int64                `json:"unpriced_records"`
}

// QuotientPlaces rounds a USD quotient that does not terminate.
const QuotientPlaces = 28

// CostEstimated is the CostRow status of a priced usage record.
const CostEstimated = "estimated"

// CostRow prices one usage record, or says why it could not be priced.
type CostRow struct {
	FreshInputTokens *int64           `json:"fresh_input_tokens,omitempty"`
	HighUSD          *decimal.Decimal `json:"high_usd,omitempty"`
	Issues           []string         `json:"issues,omitzero"`
	LongContext      *bool            `json:"long_context,omitempty"`
	LowUSD           *decimal.Decimal `json:"low_usd,omitempty"`
	Model            string           `json:"model"`
	Reason           string           `json:"reason,omitempty"`
	Ref              *Ref             `json:"ref"`
	Status           string           `json:"status"`
	UsageID          string           `json:"usage_id"`
}

// ModelCost totals one source and model.
type ModelCost struct {
	HighUSD          decimal.Decimal `json:"high_usd"`
	LowUSD           decimal.Decimal `json:"low_usd"`
	Model            string          `json:"model"`
	PricedRecords    int64           `json:"priced_records"`
	Rate             *Rate           `json:"rate"`
	Records          int64           `json:"records"`
	Source           string          `json:"source"`
	Tokens           Tokens          `json:"tokens"`
	UncertainRecords int64           `json:"uncertain_records"`
	UnpricedRecords  int64           `json:"unpriced_records"`
}

// Rate is a model's published price and where it came from.
type Rate struct {
	CatalogModelID    string      `json:"catalog_model_id,omitempty"`
	InputTiers        []RateTier  `json:"input_tiers,omitzero"`
	InputTiersUnknown bool        `json:"input_tiers_unknown,omitempty"`
	SourceURL         string      `json:"source_url,omitempty"`
	USDPerMillion     TokenPrices `json:"usd_per_million"`
}

// RateTier is the price above an input size, replacing the base rate for a
// request whose input exceeds it.
type RateTier struct {
	AboveInputTokens int64       `json:"above_input_tokens"`
	USDPerMillion    TokenPrices `json:"usd_per_million"`
}

// TokenPrices are USD per million tokens of each class. A class without a
// price is unpriced, not free. Anthropic prices cache writes by TTL; other
// providers have one CacheWrite price.
type TokenPrices struct {
	CacheRead    *decimal.Decimal `json:"cache_read,omitempty"`
	CacheWrite   *decimal.Decimal `json:"cache_write,omitempty"`
	CacheWrite1h *decimal.Decimal `json:"cache_write_1h,omitempty"`
	CacheWrite5m *decimal.Decimal `json:"cache_write_5m,omitempty"`
	Input        *decimal.Decimal `json:"input,omitempty"`
	Output       *decimal.Decimal `json:"output,omitempty"`
}

// CatalogRecord is the model catalog a report was priced with, and the
// recorded models it put in the premium cohort.
type CatalogRecord struct {
	Origin        string    `json:"origin"`
	PremiumCohort string    `json:"premium_cohort"`
	PremiumModels []string  `json:"premium_models"`
	SHA256        string    `json:"sha256"`
	Source        string    `json:"source"`
	TakenAt       time.Time `json:"taken_at"`
}

// PercentOf is the float64 nearest the exact percent, or nil for no whole.
func PercentOf(part, whole decimal.Decimal) *float64 {
	if whole.IsZero() {
		return nil
	}
	p, _ := new(big.Rat).Quo(part.Shift(2).Rat(), whole.Rat()).Float64()
	return &p
}
