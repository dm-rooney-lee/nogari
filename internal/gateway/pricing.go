package gateway

// ModelPrice is the price of one model in US dollars per million tokens.
type ModelPrice struct {
	InputPerMillionUSD      float64
	OutputPerMillionUSD     float64
	CacheReadPerMillionUSD  float64
	CacheWritePerMillionUSD float64 // 5-minute cache entries
}

// PriceTable maps a model ID to its price.
type PriceTable map[string]ModelPrice

// DefaultPrices holds Anthropic first-party API prices.
// Cache writes with the default 5-minute lifetime cost 1.25x the input price.
var DefaultPrices = PriceTable{
	"claude-opus-5-5": {
		InputPerMillionUSD:      4.00,
		OutputPerMillionUSD:     20.00,
		CacheReadPerMillionUSD:  0.20,
		CacheWritePerMillionUSD: 5.00,
	},
	"claude-sonnet-5-5": {
		InputPerMillionUSD:      2.00,
		OutputPerMillionUSD:     10.00,
		CacheReadPerMillionUSD:  0.10,
		CacheWritePerMillionUSD: 2.50,
	},
}

const tokensPerMillion = 1_000_000

// Cost returns the dollar cost of usage on model, and whether the model's
// price is known. This is for metrics, not billing.
func (priceTable PriceTable) Cost(model string, usage Usage) (costUSD float64, known bool) {
	price, known := priceTable[model]
	if !known {
		return 0, false
	}
	costUSD = float64(usage.InputTokens)*price.InputPerMillionUSD +
		float64(usage.OutputTokens)*price.OutputPerMillionUSD +
		float64(usage.CacheReadInputTokens)*price.CacheReadPerMillionUSD +
		float64(usage.CacheCreationInputTokens)*price.CacheWritePerMillionUSD
	return costUSD / tokensPerMillion, true
}
