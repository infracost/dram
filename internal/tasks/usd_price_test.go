package tasks

import "github.com/shopspring/decimal"

// usdPrice is a decimal price, for a rate's optional per-million prices.
func usdPrice(s string) *decimal.Decimal {
	d := decimal.RequireFromString(s)
	return &d
}
