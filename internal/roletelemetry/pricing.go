package roletelemetry

import "strings"

// Price is a model's list price in USD per million tokens. Cache writes cost
// 1.25x input (5-minute TTL) or 2x input (1-hour TTL); CacheRead is the read
// price when the model has its own, otherwise 0.1x input.
type Price struct {
	Input     float64
	Output    float64
	CacheRead float64
}

// prices are Anthropic first-party API list prices (cached 2026-11-03). Costs
// computed from them are estimates of what a run would cost at API rates; a
// subscription bills differently.
var prices = map[string]Price{
	"claude-fable-5-2":  {Input: 8, Output: 40, CacheRead: 0.20},
	"claude-mythos-5-2": {Input: 8, Output: 40, CacheRead: 0.20},
	"claude-fable-5-1":  {Input: 10, Output: 50},
	"claude-mythos-5-1": {Input: 10, Output: 50},
	"claude-fable-5":    {Input: 10, Output: 50},
	"claude-opus-5-5":   {Input: 4, Output: 20, CacheRead: 0.20},
	"claude-opus-5":     {Input: 5, Output: 25},
	"claude-opus-4-8":   {Input: 5, Output: 25},
	"claude-opus-4-7":   {Input: 5, Output: 25},
	"claude-opus-4-6":   {Input: 5, Output: 25},
	"claude-sonnet-5-5": {Input: 2, Output: 10, CacheRead: 0.10},
	"claude-sonnet-5":   {Input: 2, Output: 10},
	"claude-sonnet-4-6": {Input: 3, Output: 15},
	"claude-haiku-5-5":  {Input: 0.10, Output: 0.50},
	"claude-haiku-4-5":  {Input: 1, Output: 5},
}

// LookupPrice finds the price of a model id, tolerating platform prefixes
// ("us.anthropic.claude-…", "anthropic.claude-…") and date suffixes.
func LookupPrice(model string) (Price, bool) {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.Index(m, "claude-"); i > 0 {
		m = m[i:]
	}
	m = strings.SplitN(m, "@", 2)[0]
	best := ""
	for id := range prices {
		if (m == id || strings.HasPrefix(m, id+"-") || strings.HasPrefix(m, id+"[")) && len(id) > len(best) {
			best = id
		}
	}
	if best == "" {
		return Price{}, false
	}
	return prices[best], true
}

// Usage is the token usage of a run, split by price class.
type Usage struct {
	Model          string `json:"model,omitempty"`
	Input          int64  `json:"input_tokens"`
	Output         int64  `json:"output_tokens"`
	CacheRead      int64  `json:"cache_read_tokens"`
	CacheWrite5m   int64  `json:"cache_write_5m_tokens"`
	CacheWrite1h   int64  `json:"cache_write_1h_tokens"`
	Messages       int    `json:"messages"`
	UnpricedModels int    `json:"unpriced_models,omitempty"`
}

// CacheWrite is every cache-write token regardless of TTL.
func (u Usage) CacheWrite() int64 { return u.CacheWrite5m + u.CacheWrite1h }

// Cost estimates the USD cost of usage at model's list price; ok is false when
// the model is unknown.
func Cost(model string, u Usage) (float64, bool) {
	p, ok := LookupPrice(model)
	if !ok {
		return 0, false
	}
	read := p.CacheRead
	if read == 0 {
		read = p.Input * 0.1
	}
	usd := float64(u.Input)*p.Input + float64(u.Output)*p.Output + float64(u.CacheRead)*read +
		float64(u.CacheWrite5m)*p.Input*1.25 + float64(u.CacheWrite1h)*p.Input*2
	return usd / 1e6, true
}
