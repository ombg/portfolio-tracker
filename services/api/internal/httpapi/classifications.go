package httpapi

import (
	"bytes"
	"errors"
	"net/http"
	"strings"

	"github.com/ombg/portfolio-tracker/services/api/internal/classify"
	"github.com/ombg/portfolio-tracker/services/api/internal/holdings"
)

// Bulk classification by hand (D-43, Q-25): every security of the user's ledger with its classification, as JSON
// for the editor and as CSV for a spreadsheet; an edited file is read back as changes to review. Nothing here
// writes: the changes are saved through POST /api/overrides/classification/batch.

const maxCSV = 64 << 10 // the request body is at most 128 KB (decodeBody); 50 securities take about 8 KB

func (h *holdingHandlers) classifications(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	list, err := h.store.Classifications(r.Context(), userID)
	if err != nil {
		writeHoldingsError(w, "classifications", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"securities": list})
}

func (h *holdingHandlers) classificationsCSV(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	list, err := h.store.Classifications(r.Context(), userID)
	if err != nil {
		writeHoldingsError(w, "classifications csv", err)
		return
	}
	var buf bytes.Buffer
	if err := classify.WriteCSV(&buf, holdings.ClassificationRows(list)); err != nil {
		internalError(w, "classifications csv", err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="classifications.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(buf.Bytes())
}

// readClassificationsCSV is POST /api/classifications/csv {csv}: what the edited file would change. JSON, like every
// write (D-33), although it saves nothing.
func (h *holdingHandlers) readClassificationsCSV(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	var in struct {
		CSV string `json:"csv"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	if len(in.CSV) > maxCSV {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "validation_failed", "field": "csv",
			"message": "the file is larger than 64 KB"})
		return
	}
	list, err := h.store.Classifications(r.Context(), userID)
	if err != nil {
		writeHoldingsError(w, "classifications", err)
		return
	}
	out, err := classify.ReadCSV(strings.NewReader(in.CSV), holdings.ClassificationRows(list))
	if errors.Is(err, classify.ErrBadCSV) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "validation_failed", "field": "csv",
			"message": strings.TrimPrefix(err.Error(), "bad csv: ")})
		return
	} else if err != nil {
		internalError(w, "read classifications csv", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
