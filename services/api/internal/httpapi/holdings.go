package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/ombg/portfolio-tracker/services/api/internal/holdings"
)

// Holdings and security detail (FR-7, D-38).
type holdingHandlers struct{ store *holdings.Store }

func (h *holdingHandlers) routes(r chi.Router) {
	r.Get("/api/holdings", h.holdings)
	r.Get("/api/securities/{id}", h.security)
	r.Get("/api/income", h.income)
	r.Get("/api/allocation", h.allocation)
	r.Get("/api/targets", h.targets)
	r.Put("/api/targets/{dimension}", h.setTargets)
	r.Get("/api/classifications", h.classifications)
	r.Get("/api/classifications/csv", h.classificationsCSV)
	r.Post("/api/classifications/csv", h.readClassificationsCSV)
}

// targets are the user's allocation targets (FR-11, D-42).
func (h *holdingHandlers) targets(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	out, err := h.store.Targets(r.Context(), userID)
	if err != nil {
		writeHoldingsError(w, "targets", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"targets": out})
}

// setTargets replaces one dimension's targets; an empty list clears them.
func (h *holdingHandlers) setTargets(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	var in struct {
		Targets []holdings.TargetInput `json:"targets"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	dim := chi.URLParam(r, "dimension")
	out, err := h.store.SetTargets(r.Context(), userID, dim, in.Targets)
	if err != nil {
		writeHoldingsError(w, "set targets", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dimension": dim, "targets": out})
}

// allocation is diversification by current market value for one scope (FR-11, AC-10, AC-11, D-42).
func (h *holdingHandlers) allocation(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	scope, err := holdings.ParseScope(r.URL.Query().Get("scope"))
	if err != nil {
		writeHoldingsError(w, "parse scope", err)
		return
	}
	out, err := h.store.Allocation(r.Context(), userID, scope)
	if err != nil {
		writeHoldingsError(w, "allocation", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// income is paid income and the estimates for one scope (FR-10, AC-9, D-41).
func (h *holdingHandlers) income(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	scope, err := holdings.ParseScope(r.URL.Query().Get("scope"))
	if err != nil {
		writeHoldingsError(w, "parse scope", err)
		return
	}
	out, err := h.store.Income(r.Context(), userID, scope)
	if err != nil {
		writeHoldingsError(w, "income", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *holdingHandlers) holdings(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	scope, err := holdings.ParseScope(r.URL.Query().Get("scope"))
	if err != nil {
		writeHoldingsError(w, "parse scope", err)
		return
	}
	out, err := h.store.Holdings(r.Context(), userID, scope)
	if err != nil {
		writeHoldingsError(w, "holdings", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *holdingHandlers) security(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "security not found")
		return
	}
	out, err := h.store.Security(r.Context(), userID, id)
	if err != nil {
		writeHoldingsError(w, "security", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func writeHoldingsError(w http.ResponseWriter, op string, err error) {
	if e, ok := holdings.IsError(err); ok {
		writeError(w, e.Status, e.Code, e.Message)
		return
	}
	internalError(w, op, err)
}
