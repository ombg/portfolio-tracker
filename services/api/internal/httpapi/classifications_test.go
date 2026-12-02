package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ombg/portfolio-tracker/services/api/internal/classify"
	"github.com/ombg/portfolio-tracker/services/api/internal/holdings"
	"github.com/ombg/portfolio-tracker/services/api/internal/overrides"
)

// Bulk classification by hand (D-43, Q-25): the editor's list, a batch saved all or nothing, and a CSV file read
// back as changes without saving anything. Synthetic securities only (D-20).

type classificationList struct {
	Securities []holdings.SecurityClassification `json:"securities"`
}

func batchBody(t *testing.T, reason string, changes []overrides.ClassificationChange) string {
	t.Helper()
	b, err := json.Marshal(overrides.ClassificationBatch{Reason: reason, Changes: changes})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func sp(s string) *string { return &s }

func TestClassificationBulk(t *testing.T) {
	h := newOverridesHarness(t)
	h.seedPortfolio() // S1 (QZGR, TSX, type NULL) and the GIC

	l := decodeJSON[classificationList](t, h.do(http.MethodGet, "/api/classifications", "", h.a))
	if len(l.Securities) != 2 || l.Securities[0].Security.ID != secS1 || l.Securities[1].Security.ID != secG {
		t.Fatalf("list %+v (want S1, then the unlisted GIC)", l.Securities)
	}
	wantValue(t, "country", l.Securities[0].Classification.Country, "CA", classify.BasisDefault, "CA")

	// One batch: set type, sector, region; nothing is saved while one change is invalid.
	bad := batchBody(t, "fund facts", []overrides.ClassificationChange{
		{SecurityID: secS1, Field: "type", Value: sp("etf")},
		{SecurityID: secS1, Field: "sector", Value: sp("Technology")}, // not a GICS sector
		{SecurityID: secG, Field: "type", Value: sp("stock")},         // a GIC stays a GIC
		{SecurityID: secB, Field: "region", Value: sp("Canada")},      // not in A's ledger
	})
	rec := h.do(http.MethodPost, "/api/overrides/classification/batch", bad, h.a)
	wantStatus(t, rec, http.StatusUnprocessableEntity, "") // the body carries items, not only strings
	var be struct {
		Error string                `json:"error"`
		Items []overrides.ItemError `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &be); err != nil || be.Error != "validation_failed" || len(be.Items) != 3 || be.Items[0].Index != 1 ||
		be.Items[1].Index != 2 || be.Items[2].Index != 3 || be.Items[2].Field != "security_id" {
		t.Fatalf("items %+v, %v", be.Items, err)
	}
	if n := len(decodeJSON[overrideList[overrides.Classification]](t,
		h.do(http.MethodGet, "/api/overrides/classification", "", h.a)).Overrides); n != 0 {
		t.Fatalf("%d overrides saved by a rejected batch", n)
	}

	good := []overrides.ClassificationChange{
		{SecurityID: secS1, Field: "type", Value: sp("ETF")},
		{SecurityID: secS1, Field: "region", Value: sp("global")},
		{SecurityID: secG, Field: "industry", Value: sp("Bank deposit")},
	}
	rec = h.do(http.MethodPost, "/api/overrides/classification/batch", batchBody(t, "fund facts", good), h.a)
	wantStatus(t, rec, http.StatusOK, "")
	if r := decodeJSON[overrides.BatchResult](t, rec); r != (overrides.BatchResult{Created: 3}) {
		t.Errorf("result %+v", r)
	}
	c := h.classification(secS1, h.a)
	wantValue(t, "type", c.Type, "etf", classify.BasisOverride, "")
	wantValue(t, "region", c.Region, "Global", classify.BasisOverride, "Canada")

	// Again: the same value is unchanged; a null value removes the override (the row stays, NFR-3).
	again := []overrides.ClassificationChange{
		{SecurityID: secS1, Field: "type", Value: sp("etf")},
		{SecurityID: secS1, Field: "region", Value: nil},
		{SecurityID: secS1, Field: "sector", Value: nil},
	}
	rec = h.do(http.MethodPost, "/api/overrides/classification/batch", batchBody(t, "tidy", again), h.a)
	wantStatus(t, rec, http.StatusOK, "")
	if r := decodeJSON[overrides.BatchResult](t, rec); r != (overrides.BatchResult{Removed: 1, Unchanged: 2}) {
		t.Errorf("result %+v", r)
	}
	wantValue(t, "region", h.classification(secS1, h.a).Region, "Canada", classify.BasisDefault, "Canada")
	if n := len(decodeJSON[overrideList[overrides.Classification]](t,
		h.do(http.MethodGet, "/api/overrides/classification", "", h.a)).Overrides); n != 3 {
		t.Errorf("%d override rows, want 3", n)
	}

	for _, body := range []string{
		batchBody(t, " ", good),
		batchBody(t, "r", nil),
		batchBody(t, "r", []overrides.ClassificationChange{{SecurityID: secS1, Field: "name", Value: nil}}),
		batchBody(t, "r", []overrides.ClassificationChange{{SecurityID: secS1, Field: "sector", Value: sp("Energy")},
			{SecurityID: secS1, Field: "sector", Value: nil}}),
	} {
		wantStatus(t, h.do(http.MethodPost, "/api/overrides/classification/batch", body, h.a),
			http.StatusUnprocessableEntity, "")
	}

	// Another user sees only their own overrides and cannot touch A's securities.
	b := h.secondUser()
	if l := decodeJSON[classificationList](t, h.do(http.MethodGet, "/api/classifications", "", b)); len(l.Securities) != 0 {
		t.Errorf("leaks to user B: %+v", l.Securities)
	}
	wantStatus(t, h.do(http.MethodPost, "/api/overrides/classification/batch", batchBody(t, "r", good[:1]), b),
		http.StatusUnprocessableEntity, "")
	wantStatus(t, h.do(http.MethodGet, "/api/classifications", "", nil), http.StatusUnauthorized, "")
}

func TestClassificationCSV(t *testing.T) {
	h := newOverridesHarness(t)
	h.seedPortfolio()

	rec := h.do(http.MethodGet, "/api/classifications/csv", "", h.a)
	wantStatus(t, rec, http.StatusOK, "")
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), "classifications.csv") {
		t.Errorf("headers %v", rec.Header())
	}
	export := rec.Body.String()
	lines := strings.Split(strings.TrimSpace(export), "\n")
	if len(lines) != 3 || lines[0] != strings.Join(classify.CSVHeader(), ",") ||
		lines[1] != secS1.String()+",QZGR,TSX,SYNTHETIC GROWTH ETF,,,,,CA,Canada," {
		t.Fatalf("export\n%s", export)
	}

	read := func(csv string) classify.CSVResult {
		t.Helper()
		b, _ := json.Marshal(map[string]string{"csv": csv})
		rec := h.do(http.MethodPost, "/api/classifications/csv", string(b), h.a)
		wantStatus(t, rec, http.StatusOK, "")
		return decodeJSON[classify.CSVResult](t, rec)
	}
	if r := read(export); len(r.Changes) != 0 || len(r.Errors) != 0 || r.Rows != 2 {
		t.Errorf("unedited export: %+v", r)
	}
	edited := strings.Replace(export, ",,,,,CA,Canada,", ",etf,,,,CA,Global,", 1)
	r := read(edited)
	if len(r.Changes) != 2 || r.Changes[0].Field != "type" || r.Changes[1].Field != "region" ||
		*r.Changes[1].Value != "Global" || r.Changes[0].SecurityID != secS1.String() {
		t.Fatalf("changes %+v", r.Changes)
	}
	// Reading saved nothing.
	if n := len(decodeJSON[overrideList[overrides.Classification]](t,
		h.do(http.MethodGet, "/api/overrides/classification", "", h.a)).Overrides); n != 0 {
		t.Errorf("%d overrides after reading a file", n)
	}
	// The changes save as a batch.
	changes := []overrides.ClassificationChange{}
	for _, c := range r.Changes {
		changes = append(changes, overrides.ClassificationChange{SecurityID: uuid.MustParse(c.SecurityID), Field: c.Field,
			Value: c.Value})
	}
	wantStatus(t, h.do(http.MethodPost, "/api/overrides/classification/batch", batchBody(t, "CSV", changes), h.a),
		http.StatusOK, "")
	wantValue(t, "region", h.classification(secS1, h.a).Region, "Global", classify.BasisOverride, "Canada")

	// Another user's file cannot name A's security.
	b := h.secondUser()
	body, _ := json.Marshal(map[string]string{"csv": edited})
	rec = h.do(http.MethodPost, "/api/classifications/csv", string(body), b)
	wantStatus(t, rec, http.StatusOK, "")
	if r := decodeJSON[classify.CSVResult](t, rec); len(r.Changes) != 0 || len(r.Errors) != 2 {
		t.Errorf("user B: %+v", r)
	}

	for _, csv := range []string{"", "name\nX\n", strings.Repeat("x", 65<<10)} {
		b, _ := json.Marshal(map[string]string{"csv": csv})
		wantStatus(t, h.do(http.MethodPost, "/api/classifications/csv", string(b), h.a),
			http.StatusUnprocessableEntity, "validation_failed")
	}
}
