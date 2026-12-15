// Package catalog loads the cost.dev model price catalog, from the live API or
// its copy cached in the state directory.
package catalog

import (
	"cmp"
	"encoding/json"
	"errors"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/infracost/dram/internal/collected"
)

type Prices struct {
	Input        string `json:"input,omitempty"`
	Output       string `json:"output,omitempty"`
	CachedInput  string `json:"cached_input,omitempty"`
	CacheWrite5m string `json:"cache_write_5m,omitempty"`
	CacheWrite1h string `json:"cache_write_1h,omitempty"`
}

type Tier struct {
	AboveInputTokens int64  `json:"above_input_tokens"`
	Prices           Prices `json:"prices"`
}

type Offering struct {
	Channel     string `json:"channel"`
	ServiceMode string `json:"service_mode"`
	Region      string `json:"region"`
	Currency    string `json:"currency"`
	PriceBookID string `json:"price_book_id,omitempty"`
	VerifiedAt  string `json:"verified_at,omitempty"`
	SourceID    string `json:"source_id,omitempty"`
	Tiered      bool   `json:"has_usage_based_tiers,omitempty"`
}

type Model struct {
	ID            string    `json:"id"`
	Aliases       []string  `json:"aliases,omitempty"`
	ContextWindow int64     `json:"context_window,omitempty"`
	Prices        Prices    `json:"prices"`
	Tiers         []Tier    `json:"input_tiers,omitempty"`
	TiersUnknown  bool      `json:"input_tiers_unknown,omitempty"`
	LineupTier    string    `json:"lineup_tier,omitempty"`
	Offering      *Offering `json:"selected_offering,omitempty"`
}

func (m Model) Provider() string {
	p, _, _ := strings.Cut(m.ID, ":")
	return p
}

func (m Model) Name() string {
	_, n, ok := strings.Cut(m.ID, ":")
	if !ok {
		return m.ID
	}
	return n
}

type Catalog struct {
	TakenAt     time.Time         `json:"taken_at"`
	Source      string            `json:"source"`
	DataVersion map[string]string `json:"data_version,omitempty"`
	Models      []Model           `json:"models"`

	origin string
	index  map[string]int
	dated  map[int]bool
}

const (
	originNetwork     = "network"
	OriginCache       = "cache"
	OriginUnavailable = "unavailable"
)

func (c *Catalog) Origin() string { return c.origin }

// Date is the day the catalog was taken, or "" for an unavailable one.
func (c *Catalog) Date() string {
	if c.TakenAt.IsZero() {
		return ""
	}
	return c.TakenAt.Format(time.DateOnly)
}

func (c *Catalog) Hash() string {
	b, _ := json.Marshal(struct {
		DataVersion map[string]string `json:"data_version"`
		Models      []Model           `json:"models"`
	}{c.DataVersion, c.Models})
	return collected.Hash(b)
}

const premiumMinInputUSDPerMillion = "2"

func (m Model) Premium() bool {
	if m.LineupTier != "premium" && m.LineupTier != "top" {
		return false
	}
	in, ok := new(big.Rat).SetString(m.Prices.Input)
	floor, _ := new(big.Rat).SetString(premiumMinInputUSDPerMillion)
	return ok && in.Cmp(floor) >= 0
}

func (c *Catalog) premiumIDs() []string {
	ids := []string{}
	for _, m := range c.Models {
		if m.Premium() {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

func (c *Catalog) PremiumDigest() string {
	return collected.Hash([]byte(strings.Join(c.premiumIDs(), "\n")))[:12]
}

func (c *Catalog) releaseBound() string {
	if g := c.DataVersion["generated_at"]; len(g) >= 10 {
		return g[:10]
	}
	return c.Date()
}

func (c *Catalog) build() *Catalog {
	slices.SortFunc(c.Models, func(a, b Model) int { return cmp.Compare(a.ID, b.ID) })
	c.index = make(map[string]int, 3*len(c.Models))
	c.dated = map[int]bool{}
	for i := range c.Models {
		_ = sanitize(&c.Models[i]) // Fetch already warned about it
	}
	add := func(key string, i int) {
		if key = fold(key); key == "" {
			return
		}
		if _, taken := c.index[key]; !taken {
			c.index[key] = i
		}
	}
	for i, m := range c.Models {
		add(m.ID, i)
		add(m.Name(), i)
	}
	for i, m := range c.Models {
		for _, a := range m.Aliases {
			add(a, i)
			if datedSuffix.MatchString(strings.ToLower(a)) {
				c.dated[i] = true
			}
		}
	}
	return c
}

func (c *Catalog) Lookup(name string) (Model, bool) {
	keys, base, date := candidates(name)
	for _, key := range keys {
		if i, ok := c.index[key]; ok {
			return c.Models[i], true
		}
	}
	if base == "" {
		return Model{}, false
	}
	if i, ok := c.index[fold(base+"-"+strings.NewReplacer("-", "", "@", "").Replace(date))]; ok {
		return c.Models[i], true
	}
	i, ok := c.index[fold(base)]
	if !ok || c.dated[i] || !plausibleRelease(date, c.releaseBound()) {
		return Model{}, false
	}
	return c.Models[i], true
}

func plausibleRelease(date, bound string) bool {
	d, err := time.Parse("20060102", strings.NewReplacer("-", "", "@", "").Replace(date))
	if err != nil || d.Year() < 2020 {
		return false
	}
	b, err := time.Parse("2006-01-02", bound)
	return err == nil && !d.After(b)
}

func (c *Catalog) Premium(name string) bool {
	m, ok := c.Lookup(name)
	return ok && m.Premium()
}

const extendedContext = 1000000

func (c *Catalog) ContextWindow(name string) int64 {
	m, ok := c.Lookup(name)
	if !ok {
		return 0
	}
	if strings.HasSuffix(strings.ToLower(strings.TrimSpace(name)), "[1m]") && m.ContextWindow < extendedContext {
		return extendedContext
	}
	return m.ContextWindow
}

var (
	variantTag   = regexp.MustCompile(`\[[^\]]*\]$`)
	bedrockID    = regexp.MustCompile(`^(?:(?:us|eu|apac|au|jp|ca|global)\.)?(?:anthropic|openai|meta|mistral|amazon|cohere|ai21|deepseek|qwen|xai)\.`)
	bedrockVer   = regexp.MustCompile(`-v\d+(?::\d+)?$`)
	providerTag  = regexp.MustCompile(`^[a-z]+:`)
	datedSuffix  = regexp.MustCompile(`(?:-\d{8}|-\d{4}-\d{2}-\d{2}|@\d{8})$`)
	compactAlias = regexp.MustCompile(`^(opus|sonnet|haiku|fable|mythos)(\d+)$`)
	claudeDots   = regexp.MustCompile(`(\d)\.(\d)`)
)

func fold(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = strings.Join(strings.Fields(s), "-")
	if strings.HasPrefix(s, "claude-") {
		s = claudeDots.ReplaceAllString(s, "$1-$2")
	}
	return s
}

func candidates(name string) (keys []string, base, date string) {
	s := strings.ToLower(strings.TrimSpace(name))
	keys = []string{fold(s)}
	push := func(v string) {
		if v = fold(v); v != "" && !slices.Contains(keys, v) {
			keys = append(keys, v)
		}
	}
	s = variantTag.ReplaceAllString(s, "")
	push(s)
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		s = s[i+1:]
		push(s)
	}
	if bedrockID.MatchString(s) {
		s = bedrockVer.ReplaceAllString(bedrockID.ReplaceAllString(s, ""), "")
		push(s)
	}
	s = providerTag.ReplaceAllString(s, "")
	push(s)
	if m := compactAlias.FindStringSubmatch(s); m != nil {
		s = "claude-" + m[1] + "-" + strings.Join(strings.Split(m[2], ""), "-")
		push(s)
	}
	if loc := datedSuffix.FindStringIndex(s); loc != nil {
		return keys, s[:loc[0]], s[loc[0]+1:]
	}
	return keys, "", ""
}

func sanitize(m *Model) error {
	if !validPrices(m.Prices) {
		m.Prices, m.Tiers, m.TiersUnknown = Prices{}, nil, false
		return errors.New("invalid price")
	}
	for _, t := range m.Tiers {
		if t.AboveInputTokens <= 0 || !validPrices(t.Prices) {
			m.Tiers, m.TiersUnknown = nil, true
			return errors.New("invalid input tier")
		}
	}
	return nil
}

func validPrices(p Prices) bool {
	for _, v := range []string{p.Input, p.Output, p.CachedInput, p.CacheWrite5m, p.CacheWrite1h} {
		if v == "" {
			continue
		}
		r, ok := new(big.Rat).SetString(v)
		if !ok || r.Sign() < 0 {
			return false
		}
	}
	return true
}
