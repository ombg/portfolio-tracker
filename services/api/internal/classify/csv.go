package classify

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Classification by hand in a spreadsheet (D-43, Q-25): the user's securities export as one row each with the value
// that applies to every field, and an edited file is read back as a list of changes to review before they are
// saved as overrides. Reading never writes anything.

// Row is one security of the user's ledger with its classification.
type Row struct {
	SecurityID string
	Symbol     string // current listing; empty for an unlisted security (a GIC)
	Exchange   string
	Name       string
	C          Classification
}

// Change is one cell that differs from what applies now. Value nil removes the user's override, so the provider's
// or the default value returns.
type Change struct {
	Line       int     `json:"line"`
	SecurityID string  `json:"security_id"`
	Field      string  `json:"field"`
	From       *string `json:"from"`
	Value      *string `json:"value"`
}

// LineError is a problem in one line (and column) of the file; such a line yields no change.
type LineError struct {
	Line    int    `json:"line"`
	Column  string `json:"column,omitempty"`
	Message string `json:"message"`
}

// CSVResult is what a file would change.
type CSVResult struct {
	Changes        []Change    `json:"changes"`
	Errors         []LineError `json:"errors"`
	IgnoredColumns []string    `json:"ignored_columns"`
	Rows           int         `json:"rows"`
}

// ErrBadCSV is a file that cannot be read at all (not CSV, no header, no security column).
var ErrBadCSV = errors.New("bad csv")

var idColumns = []string{"security_id", "symbol", "exchange", "name"}

// CSVHeader is the export's header: the identifying columns, then every field.
func CSVHeader() []string { return append(slices.Clone(idColumns), Fields...) }

// WriteCSV writes one row per security with the value that applies to each field; an unclassified field is empty.
func WriteCSV(w io.Writer, rows []Row) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(CSVHeader()); err != nil {
		return err
	}
	for _, r := range rows {
		rec := []string{r.SecurityID, safeCell(r.Symbol), safeCell(r.Exchange), safeCell(r.Name)}
		for _, f := range Fields {
			rec = append(rec, safeCell(str(r.C.Get(f).Value)))
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// safeCell keeps a spreadsheet from reading a cell as a formula (CSV injection): such a cell gets a leading quote,
// which ReadCSV removes again.
func safeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func unsafeCell(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 1 && s[0] == '\'' && strings.ContainsRune("=+-@\t\r", rune(s[1])) {
		return s[1:]
	}
	return s
}

// ReadCSV compares an edited file with the user's securities. A row is found by security_id, else by its symbol
// when that is unique among the user's securities. For each field column: a value equal to the one that applies is
// no change, another value becomes the user's override, and an empty cell removes the user's override (none: no
// change). Columns that are not fields (symbol, exchange, name and any extra) are never written.
func ReadCSV(r io.Reader, rows []Row) (*CSVResult, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	header, err := cr.Read()
	if errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: the file is empty", ErrBadCSV)
	} else if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadCSV, err)
	}
	col := map[string]int{}
	out := &CSVResult{Changes: []Change{}, Errors: []LineError{}, IgnoredColumns: []string{}}
	for i, h := range header {
		name := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))
		if _, dup := col[name]; dup {
			return nil, fmt.Errorf("%w: column %q appears twice", ErrBadCSV, name)
		}
		col[name] = i
		if !slices.Contains(idColumns, name) && !slices.Contains(Fields, name) {
			out.IgnoredColumns = append(out.IgnoredColumns, strings.TrimSpace(h))
		}
	}
	_, hasID := col["security_id"]
	_, hasSymbol := col["symbol"]
	if !hasID && !hasSymbol {
		return nil, fmt.Errorf("%w: a security_id or symbol column is required", ErrBadCSV)
	}

	byID := map[string]*Row{}
	bySymbol := map[string][]*Row{}
	for i := range rows {
		byID[strings.ToLower(rows[i].SecurityID)] = &rows[i]
		if rows[i].Symbol != "" {
			k := strings.ToUpper(rows[i].Symbol)
			bySymbol[k] = append(bySymbol[k], &rows[i])
		}
	}
	cell := func(rec []string, name string) (string, bool) {
		i, ok := col[name]
		if !ok || i >= len(rec) {
			return "", ok
		}
		return unsafeCell(rec[i]), true
	}
	seen := map[string]int{}
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil { // a quoting error: the reader cannot go on, and nothing from this file is saved
			var pe *csv.ParseError
			line := 0
			if errors.As(err, &pe) {
				line = pe.Line
			}
			out.Errors = append(out.Errors, LineError{Line: line, Message: "not valid CSV: " + err.Error()})
			out.Changes = []Change{}
			return out, nil
		}
		line, _ := cr.FieldPos(0)
		if blank(rec) {
			continue
		}
		out.Rows++
		row, lerr := find(rec, cell, byID, bySymbol)
		if lerr != nil {
			lerr.Line = line
			out.Errors = append(out.Errors, *lerr)
			continue
		}
		if prev, ok := seen[row.SecurityID]; ok {
			out.Errors = append(out.Errors, LineError{Line: line,
				Message: fmt.Sprintf("the same security as line %d", prev)})
			continue
		}
		seen[row.SecurityID] = line
		var changes []Change
		var errs []LineError
		for _, f := range Fields {
			v, ok := cell(rec, f)
			if !ok {
				continue // column not in the file: nothing to change
			}
			cur := row.C.Get(f)
			if v == "" {
				if cur.Basis == BasisOverride {
					changes = append(changes, Change{Line: line, SecurityID: row.SecurityID, Field: f, From: cur.Value})
				}
				continue
			}
			if cur.Value != nil && strings.EqualFold(*cur.Value, v) {
				continue // also a default no override may take, such as market-cap group Fund or type gic
			}
			norm, err := Normalize(f, v)
			if err != nil {
				var ve *ValidationError
				msg := err.Error()
				if errors.As(err, &ve) {
					msg = ve.Message
				}
				errs = append(errs, LineError{Line: line, Column: f, Message: msg})
				continue
			}
			if cur.Value != nil && *cur.Value == norm {
				continue
			}
			if f == Type && str(row.C.Type.WithoutOverride) == "gic" {
				errs = append(errs, LineError{Line: line, Column: f, Message: "a GIC's type cannot be changed (D-26)"})
				continue
			}
			changes = append(changes, Change{Line: line, SecurityID: row.SecurityID, Field: f, From: cur.Value,
				Value: ptr(norm)})
		}
		out.Errors = append(out.Errors, errs...)
		if len(errs) == 0 { // a line with an error changes nothing, so a half-read line is never saved
			out.Changes = append(out.Changes, changes...)
		}
	}
	return out, nil
}

func find(rec []string, cell func([]string, string) (string, bool), byID map[string]*Row,
	bySymbol map[string][]*Row) (*Row, *LineError) {
	if id, _ := cell(rec, "security_id"); id != "" {
		if row, ok := byID[strings.ToLower(id)]; ok {
			return row, nil
		}
		return nil, &LineError{Column: "security_id", Message: "not a security in your ledger"}
	}
	sym, _ := cell(rec, "symbol")
	if sym == "" {
		return nil, &LineError{Message: "no security_id or symbol"}
	}
	switch m := bySymbol[strings.ToUpper(sym)]; len(m) {
	case 1:
		return m[0], nil
	case 0:
		return nil, &LineError{Column: "symbol", Message: fmt.Sprintf("%s is not a symbol in your ledger", sym)}
	default:
		return nil, &LineError{Column: "symbol", Message: fmt.Sprintf("%s is listed on more than one exchange: add the security_id", sym)}
	}
}

func blank(rec []string) bool {
	for _, v := range rec {
		if strings.TrimSpace(v) != "" {
			return false
		}
	}
	return true
}
