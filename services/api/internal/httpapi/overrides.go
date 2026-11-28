package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/ombg/portfolio-tracker/services/api/internal/overrides"
)

// Price and FX overrides (FR-5, AC-13, D-39).
type overrideHandlers struct{ store *overrides.Store }

func (h *overrideHandlers) routes(r chi.Router) {
	r.Get("/api/overrides/prices", h.listPrices)
	r.Post("/api/overrides/prices", h.createPrice)
	r.Delete("/api/overrides/prices/{id}", h.removePrice)
	r.Get("/api/overrides/fx", h.listFX)
	r.Post("/api/overrides/fx", h.createFX)
	r.Delete("/api/overrides/fx/{id}", h.removeFX)
}

func (h *overrideHandlers) listPrices(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	var sec *uuid.UUID
	if v := r.URL.Query().Get("security_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "security_id must be a uuid")
			return
		}
		sec = &id
	}
	out, err := h.store.ListPrices(r.Context(), userID, sec)
	if err != nil {
		internalError(w, "list price overrides", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"overrides": out})
}

func (h *overrideHandlers) createPrice(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	var in overrides.PriceInput
	if !decodeBody(w, r, &in) {
		return
	}
	o, err := h.store.CreatePrice(r.Context(), userID, in)
	if err != nil {
		writeOverrideError(w, "create price override", err)
		return
	}
	writeJSON(w, http.StatusCreated, o)
}

func (h *overrideHandlers) removePrice(w http.ResponseWriter, r *http.Request) {
	h.remove(w, r, "remove price override", h.store.RemovePrice)
}

func (h *overrideHandlers) listFX(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	out, err := h.store.ListFX(r.Context(), userID)
	if err != nil {
		internalError(w, "list fx overrides", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"overrides": out})
}

func (h *overrideHandlers) createFX(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	var in overrides.FXInput
	if !decodeBody(w, r, &in) {
		return
	}
	o, err := h.store.CreateFX(r.Context(), userID, in)
	if err != nil {
		writeOverrideError(w, "create fx override", err)
		return
	}
	writeJSON(w, http.StatusCreated, o)
}

func (h *overrideHandlers) removeFX(w http.ResponseWriter, r *http.Request) {
	h.remove(w, r, "remove fx override", h.store.RemoveFX)
}

// remove supersedes an active override (NFR-3: the row stays); 404 for a missing, removed or other user's one.
func (h *overrideHandlers) remove(w http.ResponseWriter, r *http.Request, op string,
	fn func(ctx context.Context, userID, id uuid.UUID) error) {
	userID, _ := UserID(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err == nil {
		err = fn(r.Context(), userID, id)
	} else {
		err = overrides.ErrNotFound
	}
	if err != nil {
		writeOverrideError(w, op, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeOverrideError(w http.ResponseWriter, op string, err error) {
	var ve *overrides.ValidationError
	switch {
	case errors.As(err, &ve):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "validation_failed", "field": ve.Field,
			"message": ve.Message})
	case errors.Is(err, overrides.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "override not found")
	default:
		internalError(w, op, err)
	}
}
