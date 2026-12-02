// Package classify derives a security's classification for one user (FR-5, FR-11, D-9, D-10, D-19, D-42): its type,
// sector, industry, asset class, country, region and market-cap group, each with the basis it rests on. No metadata
// provider fills sector, industry, country or market cap yet (D-42), so the values come from the user's overrides,
// the provider's type and defaults by type and listing. A field without a value is unclassified (nil), never
// dropped.
package classify

import (
	"fmt"
	"slices"
	"strings"
)

// Fields, in the order they are derived: later defaults depend on earlier effective values.
const (
	Type           = "type"
	Sector         = "sector"
	Industry       = "industry"
	AssetClass     = "asset_class"
	Country        = "country"
	Region         = "region"
	MarketCapGroup = "market_cap_group"
)

var Fields = []string{Type, Sector, Industry, AssetClass, Country, Region, MarketCapGroup}

// Bases of a value.
const (
	BasisOverride = "override"
	BasisProvider = "provider"
	BasisDefault  = "default"
	BasisNone     = "none" // unclassified
)

// Sector buckets: the 11 GICS sectors, then the fund and cash buckets outside GICS (D-9).
const (
	MultiSector = "Multi-sector fund"
	FixedIncome = "Fixed income"
	Commodity   = "Commodity"
	Cash        = "Cash"
)

var Sectors = []string{"Communication Services", "Consumer Discretionary", "Consumer Staples", "Energy",
	"Financials", "Health Care", "Industrials", "Information Technology", "Materials", "Real Estate", "Utilities",
	MultiSector, FixedIncome, Commodity, Cash}

const (
	Equity     = "Equity"
	RealEstate = "Real estate"
	MultiAsset = "Multi-asset"
)

var AssetClasses = []string{Equity, FixedIncome, Cash, Commodity, RealEstate, MultiAsset}

const (
	Canada        = "Canada"
	UnitedStates  = "United States"
	IntlDeveloped = "International developed"
	Emerging      = "Emerging markets"
	Global        = "Global"
)

var Regions = []string{Canada, UnitedStates, IntlDeveloped, Emerging, Global}

var MarketCapGroups = []string{"Mega", "Large", "Mid", "Small", "Micro"}

// Types a user may give a security; a GIC is only ever created by the import (D-26).
var Types = []string{"stock", "etf", "fund", "reit", "cash_equivalent"}

// developed markets other than Canada and the United States (D-42).
var developed = []string{"AT", "AU", "BE", "CH", "DE", "DK", "ES", "FI", "FR", "GB", "HK", "IE", "IL", "IT", "JP",
	"NL", "NO", "NZ", "PT", "SE", "SG"}

// canadian exchanges, as stored in security_symbols; any other exchange is a US listing (D-15).
var canadian = []string{"TSX", "TSXV", "NEO", "CSE"}

// Value is one field: the value that applies, its basis, and the value without the user's override (the provider's
// or the default), so the original is never hidden.
type Value struct {
	Value           *string `json:"value"`
	Basis           string  `json:"basis"`
	WithoutOverride *string `json:"without_override"`
	OverrideID      *string `json:"override_id"`
}

// Override is the user's active override of one field.
type Override struct {
	ID    string
	Value string
}

type Input struct {
	Type      *string // core.securities.security_type: set by the import or market data; nil = not classified yet
	Exchange  *string // the current listing's exchange; nil for an unlisted security (a GIC)
	Overrides map[string]Override
}

// Classification is every field of one security.
type Classification struct {
	Type           Value `json:"type"`
	Sector         Value `json:"sector"`
	Industry       Value `json:"industry"`
	AssetClass     Value `json:"asset_class"`
	Country        Value `json:"country"`
	Region         Value `json:"region"`
	MarketCapGroup Value `json:"market_cap_group"`
}

// Get returns a field's value by name.
func (c Classification) Get(field string) Value {
	switch field {
	case Type:
		return c.Type
	case Sector:
		return c.Sector
	case Industry:
		return c.Industry
	case AssetClass:
		return c.AssetClass
	case Country:
		return c.Country
	case Region:
		return c.Region
	case MarketCapGroup:
		return c.MarketCapGroup
	}
	panic("classify: unknown field " + field)
}

// Missing lists the unclassified fields (data-quality flag missing_metadata).
func (c Classification) Missing() []string {
	var out []string
	for _, f := range Fields {
		if c.Get(f).Value == nil {
			out = append(out, f)
		}
	}
	return out
}

// Of classifies one security.
func Of(in Input) Classification {
	apply := func(field string, base *string, basis string) Value {
		v := Value{Value: base, Basis: basis, WithoutOverride: base}
		if base == nil {
			v.Basis = BasisNone
		}
		if o, ok := in.Overrides[field]; ok {
			val, id := o.Value, o.ID
			v.Value, v.Basis, v.OverrideID = &val, BasisOverride, &id
		}
		return v
	}
	var c Classification
	c.Type = apply(Type, in.Type, BasisProvider)
	typ := str(c.Type.Value)
	def := func(field string, v *string) Value { return apply(field, v, BasisDefault) }

	var sector, industry, asset, group *string
	switch typ {
	case "stock":
		asset = ptr(Equity)
	case "reit":
		sector, industry, asset = ptr("Real Estate"), ptr("REIT"), ptr(RealEstate)
	case "etf", "fund":
		sector, industry, group = ptr(MultiSector), ptr("Fund"), ptr("Fund")
	case "cash_equivalent":
		sector, industry, asset, group = ptr(Cash), ptr(Cash), ptr(Cash), ptr(Cash)
	case "gic":
		sector, industry, asset, group = ptr(FixedIncome), ptr("GIC"), ptr(FixedIncome), ptr("GIC")
	}
	c.Sector = def(Sector, sector)
	c.Industry = def(Industry, industry)
	if typ == "etf" || typ == "fund" { // a fund's asset class follows its sector bucket
		switch str(c.Sector.Value) {
		case FixedIncome, Commodity, Cash:
			asset = c.Sector.Value
		default:
			asset = ptr(Equity)
		}
	}
	c.AssetClass = def(AssetClass, asset)
	c.Country = def(Country, listingCountry(typ, in.Exchange))
	c.Region = def(Region, RegionOf(c.Country.Value))
	c.MarketCapGroup = def(MarketCapGroup, group)
	return c
}

func listingCountry(typ string, exchange *string) *string {
	switch {
	case exchange != nil && slices.Contains(canadian, *exchange):
		return ptr("CA")
	case exchange != nil:
		return ptr("US")
	case typ == "gic":
		return ptr("CA")
	}
	return nil
}

// RegionOf maps a country code to its region (D-42); nil stays unclassified.
func RegionOf(country *string) *string {
	switch {
	case country == nil:
		return nil
	case *country == "CA":
		return ptr(Canada)
	case *country == "US":
		return ptr(UnitedStates)
	case slices.Contains(developed, *country):
		return ptr(IntlDeveloped)
	}
	return ptr(Emerging)
}

// ValidationError names what is wrong with an override.
type ValidationError struct{ Field, Message string }

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

// Normalize checks an override's value for its field and returns it in canonical form.
func Normalize(field, value string) (string, error) {
	v := strings.TrimSpace(value)
	oneOf := func(list []string) (string, error) {
		for _, x := range list {
			if strings.EqualFold(x, v) {
				return x, nil
			}
		}
		return "", &ValidationError{"value", fmt.Sprintf("must be one of: %s", strings.Join(list, ", "))}
	}
	switch field {
	case Type:
		return oneOf(Types)
	case Sector:
		return oneOf(Sectors)
	case AssetClass:
		return oneOf(AssetClasses)
	case Region:
		return oneOf(Regions)
	case MarketCapGroup:
		return oneOf(MarketCapGroups)
	case Country:
		u := strings.ToUpper(v)
		if len(u) != 2 || u[0] < 'A' || u[0] > 'Z' || u[1] < 'A' || u[1] > 'Z' {
			return "", &ValidationError{"value", "must be a two-letter country code (ISO 3166), e.g. CA"}
		}
		return u, nil
	case Industry:
		if v == "" || len([]rune(v)) > 100 {
			return "", &ValidationError{"value", "must be 1 to 100 characters"}
		}
		return v, nil
	}
	return "", &ValidationError{"field", "must be one of: " + strings.Join(Fields, ", ")}
}

func ptr(s string) *string { return &s }

func str(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
