package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/ombg/portfolio-tracker/services/api/internal/holdings"
	"github.com/ombg/portfolio-tracker/services/api/internal/performance"
)

// Performance (FR-9, AC-6, AC-7, D-40): values and returns per scope; ?scope= picks the chart's scope.
type performanceHandlers struct{ store *performance.Store }

func (h *performanceHandlers) routes(r chi.Router) {
	r.Get("/api/performance", h.report)
	r.Get("/api/securities/{id}/performance", h.security)
}

// security is one security's returns per account and combined (FR-9, D-4, D-40).
func (h *performanceHandlers) security(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "security not found")
		return
	}
	out, err := h.store.SecurityReport(r.Context(), userID, id)
	if err != nil {
		writeHoldingsError(w, "security performance", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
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
