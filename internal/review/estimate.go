package review

import (
	"github.com/infracost/dram/internal/catalog"
	"github.com/infracost/dram/internal/collected"
	"github.com/shopspring/decimal"
)

// Estimate inputs: prompt bytes per token and the agent's own overhead,
// priced at the full input rate with no cache discount.
const (
	bytesPerToken  = 3
	overheadTokens = 2000
)

// Estimate prices a call of promptBytes answering in output tokens, and
// says whether the catalog has a price for model.
func Estimate(name, model string, promptBytes, output int) (decimal.Decimal, bool) {
	rate, priced := catalog.Active().RateFor(model, providersOf[name]...)
	in := int64((promptBytes+bytesPerToken-1)/bytesPerToken + overheadTokens)
	return rate.Cost(collected.CallTokens{Input: in, Output: int64(output)}), priced
}
