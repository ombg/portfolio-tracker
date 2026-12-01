package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/ombg/portfolio-tracker/services/api/internal/holdings"
	"github.com/ombg/portfolio-tracker/services/api/internal/performance"
)

// Performance (FR-9, AC-6, AC-7, D-40): values and returns per scope; ?scope= picks the chart's scope.
type performanceHandlers struct{ store *performance.Store }

func (h *performanceHandlers) routes(r chi.Router) {
	r.Get("/api/performance", h.report)
}

func (h *performanceHandlers) report(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	scope, err := holdings.ParseScope(r.URL.Query().Get("scope"))
	if err != nil {
		writeHoldingsError(w, "parse scope", err)
		return
	}
	out, err := h.store.Report(r.Context(), userID, scope)
	if err != nil {
		writeHoldingsError(w, "performance", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
