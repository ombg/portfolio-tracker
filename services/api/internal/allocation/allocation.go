// Package allocation computes diversification (FR-11, AC-10, AC-11, D-9, D-10, D-14, D-19, D-42): the scope's
// current market value in CAD per bucket of each dimension, as a share of the total, and concentration. A line
// without a value is left out and listed with the reason, never counted as 0 (NFR-4); an unclassified line is the
// bucket "Unclassified", never dropped.
package allocation

import (
	"sort"

	"github.com/shopspring/decimal"
)

// Dimensions, in the order the page shows them.
const (
	Sector         = "sector"
	Industry       = "industry"
	AssetClass     = "asset_class"
	MarketCapGroup = "market_cap_group"
	Country        = "country"
	Region         = "region"
	Currency       = "currency"
	Broker         = "broker"
	AccountType    = "account_type"
	Security       = "security"
)

var Dimensions = []string{Sector, Industry, AssetClass, MarketCapGroup, Country, Region, Currency, Broker,
	AccountType, Security}

// Line kinds.
const (
	KindPosition = "position"
	KindCash     = "cash"
	KindManaged  = "managed" // a managed account as one line (D-14)
)

// Reasons a line is left out.
const (
	NoPrice      = "no_price"
	NoFXRate     = "fx_missing"
	NegativeCash = "negative_cash"
)

// Bucket names outside the classification.
const (
	Unclassified = "Unclassified"
	CashKey      = "cash" // the security dimension's cash bucket
)

const SharePlaces = 6

var hundred = decimal.NewFromInt(100)

// Account is one account of the scope.
type Account struct {
	ID      string
	Name    string
	Type    string // TFSA, RRSP, NON_REGISTERED, ...
	Broker  string // its name
	Managed bool   // reported as one line (D-14)
}

// Position is one account's open position. Classification holds the classify fields (nil = unclassified).
type Position struct {
	AccountID       string
	SecurityID      string
	Label           string
	TradingCurrency string
	Classification  map[string]*string // sector, industry, asset_class, market_cap_group, country, region
	Value           *decimal.Decimal   // CAD now; nil = no price (left out)
}

// Cash is one account's balance in one currency, with the currency's current rate to CAD (nil = unknown).
type Cash struct {
	AccountID string
	Currency  string
	Amount    decimal.Decimal
	Rate      *decimal.Decimal
}

type Input struct {
	Accounts  []Account
	Positions []Position
	Cash      []Cash
	Targets   map[string][]Target // dimension -> the user's targets (FR-11)
}

// Target is the user's target for one bucket, in percent (25 = 25%).
type Target struct {
	Bucket string
	Pct    decimal.Decimal
}

// Dimensions that take targets (D-42).
var TargetDimensions = []string{Sector, AssetClass, Region, Currency}

// FlagTargetsNot100: a dimension's targets do not sum to 100%; shown as they are, never rescaled.
const FlagTargetsNot100 = "targets_not_100"

// cashPlace is the country and region of a cash balance by its currency (D-42).
var cashPlace = map[string][2]string{"CAD": {"CA", "Canada"}, "USD": {"US", "United States"},
	"EUR": {"EU", "International developed"}}

const (
	ManagedPortfolio = "Managed portfolio" // a managed account's look-through dimensions (D-14)
	MultiSector      = "Multi-sector fund"
	CashBucket       = "Cash"
)

// line is one thing that holds value: a position, a cash balance or a managed account.
type line struct {
	Kind       string
	AccountID  string
	SecurityID string
	Key        string // the security dimension's key: the security id, "account:<id>" or "cash"
	Label      string
	Buckets    map[string]string // dimension -> bucket; "" = Unclassified
	Value      *decimal.Decimal
	Reason     string
	Currency   string
	Amount     *decimal.Decimal
}

func lines(in Input) []line {
	accts := map[string]Account{}
	for _, a := range in.Accounts {
		accts[a.ID] = a
	}
	var out []line
	managed := map[string]*line{}
	managedLine := func(a Account) *line {
		if l := managed[a.ID]; l != nil {
			return l
		}
		zero := decimal.Zero
		l := &line{Kind: KindManaged, AccountID: a.ID, Key: "account:" + a.ID, Label: a.Name + " portfolio",
			Value: &zero, Buckets: map[string]string{Sector: MultiSector, Industry: ManagedPortfolio,
				AssetClass: ManagedPortfolio, MarketCapGroup: ManagedPortfolio, Country: ManagedPortfolio,
				Region: ManagedPortfolio, Currency: ManagedPortfolio, Broker: a.Broker, AccountType: a.Type}}
		managed[a.ID] = l
		return l
	}
	for _, p := range in.Positions {
		a, ok := accts[p.AccountID]
		if !ok {
			continue
		}
		if a.Managed {
			if p.Value == nil {
				out = append(out, line{Kind: KindPosition, AccountID: a.ID, SecurityID: p.SecurityID,
					Label: p.Label + " (" + a.Name + ")", Reason: NoPrice})
				continue
			}
			l := managedLine(a)
			v := l.Value.Add(*p.Value)
			l.Value = &v
			continue
		}
		l := line{Kind: KindPosition, AccountID: a.ID, SecurityID: p.SecurityID, Key: p.SecurityID, Label: p.Label,
			Value: p.Value, Buckets: map[string]string{Currency: p.TradingCurrency, Broker: a.Broker,
				AccountType: a.Type}}
		for _, d := range []string{Sector, Industry, AssetClass, MarketCapGroup, Country, Region} {
			if v := p.Classification[d]; v != nil {
				l.Buckets[d] = *v
			}
		}
		if p.Value == nil {
			l.Reason = NoPrice
		}
		out = append(out, l)
	}
	for _, c := range in.Cash {
		a, ok := accts[c.AccountID]
		if !ok || c.Amount.IsZero() {
			continue
		}
		amount := c.Amount
		l := line{Kind: KindCash, AccountID: a.ID, Key: CashKey, Label: "Cash " + c.Currency + " (" + a.Name + ")",
			Currency: c.Currency, Amount: &amount}
		switch {
		case c.Amount.IsNegative():
			l.Reason = NegativeCash // margin is a loan, not an allocation (D-42)
		case c.Currency == "CAD":
			v := c.Amount
			l.Value = &v
		case c.Rate == nil:
			l.Reason = NoFXRate
		default:
			v := c.Amount.Mul(*c.Rate).Round(2)
			l.Value = &v
		}
		if l.Value != nil && a.Managed {
			m := managedLine(a)
			v := m.Value.Add(*l.Value)
			m.Value = &v
			continue
		}
		place := cashPlace[c.Currency]
		l.Buckets = map[string]string{Sector: CashBucket, Industry: CashBucket, AssetClass: CashBucket,
			MarketCapGroup: CashBucket, Country: place[0], Region: place[1], Currency: c.Currency, Broker: a.Broker,
			AccountType: a.Type}
		out = append(out, l)
	}
	for _, a := range in.Accounts {
		if l := managed[a.ID]; l != nil && !l.Value.IsZero() { // an empty managed account holds nothing
			out = append(out, *l)
		}
	}
	return out
}

type Bucket struct {
	Key          string          `json:"key"`
	Label        string          `json:"label"`
	Value        decimal.Decimal `json:"value"`
	Share        decimal.Decimal `json:"share"`
	Lines        int             `json:"lines"`
	Unclassified bool            `json:"unclassified"` // flag missing_metadata
	// With targets in the dimension (a bucket without one has target 0): target as a share, variance in shares
	// (actual - target; x 100 = percentage points) and in CAD (value - target x total).
	Target        *decimal.Decimal `json:"target"`
	VarianceShare *decimal.Decimal `json:"variance_share"`
	VarianceValue *decimal.Decimal `json:"variance_value"`
}

// Targets summarises a dimension's targets.
type Targets struct {
	SumPct decimal.Decimal `json:"sum_pct"`
	Flag   string          `json:"flag,omitempty"` // targets_not_100
}

type Dimension struct {
	Key     string   `json:"key"`
	Buckets []Bucket `json:"buckets"`
	Targets *Targets `json:"targets"` // nil: no targets for this dimension
}

// Excluded is a line left out of every dimension, with why.
type Excluded struct {
	Kind       string           `json:"kind"`
	AccountID  string           `json:"account_id"`
	SecurityID string           `json:"security_id,omitempty"`
	Label      string           `json:"label"`
	Reason     string           `json:"reason"`
	Currency   string           `json:"currency,omitempty"`
	Amount     *decimal.Decimal `json:"amount,omitempty"`
}

type Holding struct {
	Key   string          `json:"key"`
	Label string          `json:"label"`
	Value decimal.Decimal `json:"value"`
	Share decimal.Decimal `json:"share"`
}

// Concentration is over securities and managed accounts (cash is not a security).
type Concentration struct {
	Largest *Holding         `json:"largest"`
	Top10   *decimal.Decimal `json:"top10_share"`
	Top     []Holding        `json:"top"` // the ten largest
	Count   int              `json:"count"`
}

type Report struct {
	Total         *decimal.Decimal `json:"total"` // nil when nothing has a value
	Excluded      []Excluded       `json:"excluded"`
	Dimensions    []Dimension      `json:"dimensions"`
	Concentration Concentration    `json:"concentration"`
}

// Compute builds the report for the scope's accounts, positions and cash.
func Compute(in Input) Report {
	rep := Report{Excluded: []Excluded{}, Dimensions: []Dimension{}, Concentration: Concentration{Top: []Holding{}}}
	var valued []line
	total := decimal.Zero
	for _, l := range lines(in) {
		if l.Value == nil {
			rep.Excluded = append(rep.Excluded, Excluded{Kind: l.Kind, AccountID: l.AccountID, SecurityID: l.SecurityID,
				Label: l.Label, Reason: l.Reason, Currency: l.Currency, Amount: l.Amount})
			continue
		}
		valued = append(valued, l)
		total = total.Add(*l.Value)
	}
	if len(valued) > 0 {
		rep.Total = &total
	}
	share := func(v decimal.Decimal) decimal.Decimal {
		if !total.IsPositive() {
			return decimal.Zero
		}
		return v.DivRound(total, SharePlaces)
	}
	for _, dim := range Dimensions {
		byKey := map[string]*Bucket{}
		var order []string
		for _, l := range valued {
			key, label := l.Buckets[dim], l.Buckets[dim]
			if dim == Security {
				key, label = l.Key, l.Label
				if l.Kind == KindCash {
					label = CashBucket
				}
			}
			if key == "" {
				key, label = Unclassified, Unclassified
			}
			b := byKey[key]
			if b == nil {
				b = &Bucket{Key: key, Label: label, Unclassified: key == Unclassified}
				byKey[key] = b
				order = append(order, key)
			}
			b.Value = b.Value.Add(*l.Value)
			b.Lines++
		}
		d := Dimension{Key: dim, Buckets: []Bucket{}}
		targets := map[string]decimal.Decimal{}
		if ts := in.Targets[dim]; len(ts) > 0 {
			d.Targets = &Targets{}
			for _, t := range ts {
				targets[t.Bucket] = t.Pct.Div(hundred)
				d.Targets.SumPct = d.Targets.SumPct.Add(t.Pct)
				if byKey[t.Bucket] == nil && rep.Total != nil { // a target for a bucket nothing is in yet
					byKey[t.Bucket] = &Bucket{Key: t.Bucket, Label: t.Bucket}
					order = append(order, t.Bucket)
				}
			}
			if !d.Targets.SumPct.Equal(hundred) {
				d.Targets.Flag = FlagTargetsNot100
			}
		}
		for _, k := range order {
			b := *byKey[k]
			b.Share = share(b.Value)
			if d.Targets != nil {
				t := targets[k]
				vs := b.Share.Sub(t)
				vv := b.Value.Sub(t.Mul(total)).Round(2)
				b.Target, b.VarianceShare, b.VarianceValue = &t, &vs, &vv
			}
			d.Buckets = append(d.Buckets, b)
		}
		sortBuckets(d.Buckets)
		rep.Dimensions = append(rep.Dimensions, d)
		if dim == Security {
			rep.Concentration = concentration(d.Buckets, share)
		}
	}
	return rep
}

// sortBuckets: largest first, Unclassified last, then by label.
func sortBuckets(bs []Bucket) {
	sort.SliceStable(bs, func(i, j int) bool {
		if bs[i].Unclassified != bs[j].Unclassified {
			return bs[j].Unclassified
		}
		if c := bs[i].Value.Cmp(bs[j].Value); c != 0 {
			return c > 0
		}
		return bs[i].Label < bs[j].Label
	})
}

func concentration(bs []Bucket, share func(decimal.Decimal) decimal.Decimal) Concentration {
	c := Concentration{Top: []Holding{}}
	var top10 decimal.Decimal // the sum of values, so the share is not a sum of rounded shares
	for _, b := range bs {    // already largest first
		if b.Key == CashKey || b.Unclassified {
			continue
		}
		c.Count++
		if len(c.Top) < 10 {
			h := Holding{Key: b.Key, Label: b.Label, Value: b.Value, Share: b.Share}
			c.Top = append(c.Top, h)
			top10 = top10.Add(b.Value)
		}
	}
	if len(c.Top) > 0 {
		c.Largest = &c.Top[0]
		s := share(top10)
		c.Top10 = &s
	}
	return c
}
