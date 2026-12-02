package classify

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// CSV export and reading back (D-43). Synthetic securities only (D-20).

func csvRows() []Row {
	tsx, nyse := "TSX", "NYSE"
	stock, etf, gic := "stock", "etf", "gic"
	return []Row{
		{SecurityID: "41000000-0000-0000-0000-000000000001", Symbol: "QZST", Exchange: "TSX", Name: "SYNTHETIC STOCK CORP",
			C: Of(Input{Type: &stock, Exchange: &tsx})},
		{SecurityID: "41000000-0000-0000-0000-000000000002", Symbol: "QZFD", Exchange: "TSX", Name: "=SYNTHETIC FUND",
			C: Of(Input{Type: &etf, Exchange: &tsx, Overrides: map[string]Override{Region: {ID: "o1", Value: Global}}})},
		{SecurityID: "41000000-0000-0000-0000-000000000003", Symbol: "QZDU", Exchange: "TSX", Name: "SYNTHETIC DUAL A",
			C: Of(Input{Type: &stock, Exchange: &tsx})},
		{SecurityID: "41000000-0000-0000-0000-000000000004", Symbol: "QZDU", Exchange: "NYSE", Name: "SYNTHETIC DUAL B",
			C: Of(Input{Type: &stock, Exchange: &nyse})},
		{SecurityID: "41000000-0000-0000-0000-000000000005", Name: "SYNTHETIC BANK GIC", C: Of(Input{Type: &gic})},
	}
}

func TestWriteCSV(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteCSV(&buf, csvRows()[:2]); err != nil {
		t.Fatal(err)
	}
	want := "security_id,symbol,exchange,name,type,sector,industry,asset_class,country,region,market_cap_group\n" +
		"41000000-0000-0000-0000-000000000001,QZST,TSX,SYNTHETIC STOCK CORP,stock,,,Equity,CA,Canada,\n" +
		"41000000-0000-0000-0000-000000000002,QZFD,TSX,'=SYNTHETIC FUND,etf,Multi-sector fund,Fund,Equity,CA,Global,Fund\n"
	if buf.String() != want {
		t.Errorf("got\n%s\nwant\n%s", buf.String(), want)
	}
}

// An unedited export changes nothing.
func TestReadCSVRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteCSV(&buf, csvRows()); err != nil {
		t.Fatal(err)
	}
	res, err := ReadCSV(&buf, csvRows())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changes) != 0 || len(res.Errors) != 0 || res.Rows != 5 {
		t.Errorf("round trip: %+v", res)
	}
}

func TestReadCSVChanges(t *testing.T) {
	in := "\ufeffSymbol,Sector,industry,region,market_cap_group,notes\n" +
		"qzst,information technology,Software,Canada,Large,my note\n" + // region equals the default: no change
		"QZFD,,,,,\n" + // the region override is removed; empty default-only cells change nothing
		"\n" +
		"QZDU,Energy,,,,\n" + // two listings: ambiguous
		"QZXX,Energy,,,,\n" +
		"41000000-0000-0000-0000-000000000005,,,,,\n" // a symbol column holding an id is not an id
	res, err := ReadCSV(strings.NewReader(in), csvRows())
	if err != nil {
		t.Fatal(err)
	}
	type c struct {
		line               int
		field, from, value string
	}
	var got []c
	for _, ch := range res.Changes {
		got = append(got, c{ch.Line, ch.Field, str(ch.From), str(ch.Value)})
	}
	want := []c{
		{2, Sector, "", "Information Technology"},
		{2, Industry, "", "Software"},
		{2, MarketCapGroup, "", "Large"},
		{3, Region, Global, ""},
	}
	if len(got) != len(want) {
		t.Fatalf("changes %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("change %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if res.Changes[3].Value != nil {
		t.Error("an empty cell must remove the override (value null)")
	}
	if len(res.IgnoredColumns) != 1 || res.IgnoredColumns[0] != "notes" || res.Rows != 5 {
		t.Errorf("ignored %v rows %d", res.IgnoredColumns, res.Rows)
	}
	if len(res.Errors) != 3 || res.Errors[0].Line != 5 || !strings.Contains(res.Errors[0].Message, "more than one exchange") ||
		res.Errors[1].Line != 6 || res.Errors[2].Line != 7 {
		t.Errorf("errors %+v", res.Errors)
	}
}

func TestReadCSVLineErrors(t *testing.T) {
	in := "security_id,sector,industry,type\n" +
		"41000000-0000-0000-0000-000000000001,Technology,CA,\n" + // a provider name is not a GICS sector: whole line skipped
		"41000000-0000-0000-0000-000000000005,,,stock\n" + // a GIC stays a GIC
		"41000000-0000-0000-0000-000000000003,Energy,'=Oil,\n" + // a protected cell is read without its quote
		"41000000-0000-0000-0000-000000000003,Utilities,,\n" + // the same security twice
		"41000000-0000-0000-0000-0000000000ff,Energy,,\n"
	res, err := ReadCSV(strings.NewReader(in), csvRows())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changes) != 2 || str(res.Changes[0].Value) != "Energy" || str(res.Changes[1].Value) != "=Oil" {
		t.Errorf("changes %+v", res.Changes)
	}
	cols := []string{}
	for _, e := range res.Errors {
		cols = append(cols, e.Column)
	}
	if strings.Join(cols, ",") != "sector,type,,security_id" {
		t.Errorf("errors %+v", res.Errors)
	}
}

func TestReadCSVBadFile(t *testing.T) {
	for _, in := range []string{"", "name,sector\nX,Energy\n", "symbol,symbol\n"} {
		if _, err := ReadCSV(strings.NewReader(in), csvRows()); !errors.Is(err, ErrBadCSV) {
			t.Errorf("%q: %v, want ErrBadCSV", in, err)
		}
	}
	res, err := ReadCSV(strings.NewReader("symbol,sector\nQZST,Energy\n\"QZFD,Energy\n"), csvRows())
	if err != nil || len(res.Changes) != 0 || len(res.Errors) != 1 {
		t.Errorf("a quoting error saves nothing: %+v, %v", res, err)
	}
}
