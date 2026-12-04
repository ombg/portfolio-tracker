package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/ombg/portfolio-tracker/services/api/internal/quality"
	"github.com/ombg/portfolio-tracker/services/api/internal/reconcile"
)

// Reconciliation (FR-4, AC-5, D-11, D-44): broker snapshots against the ledger, and accepted differences.
type reconcileHandlers struct {
	store   *reconcile.Store
	quality *quality.Store
	now     func() time.Time
}

func (h *reconcileHandlers) routes(r chi.Router) {
	r.Get("/api/reconciliation", h.list)
	r.Get("/api/reconciliation/snapshots/{id}", h.get)
	r.Post("/api/reconciliation/snapshots/{id}/accept", h.accept)
	r.Delete("/api/reconciliation/acceptances/{id}", h.removeAcceptance)
	r.Post("/api/snapshots", h.createManual)
	r.Get("/api/quality", h.issues)
}

// createManual saves a snapshot typed in from a statement (D-11, D-44).
func (h *reconcileHandlers) createManual(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	var in reconcile.ManualInput
	if !decodeBody(w, r, &in) {
		return
	}
	now := time.Now()
	if h.now != nil {
		now = h.now()
	}
	id, err := h.store.CreateManual(r.Context(), userID, in, now)
	if err != nil {
		writeReconcileError(w, "create snapshot", err)
		return
	}
	out, err := h.store.Get(r.Context(), userID, id)
	if err != nil {
		writeReconcileError(w, "get snapshot", err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

// issues are the history checks of the user's accounts (D-24): history_gap_start and negative_holding.
func (h *reconcileHandlers) issues(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	out, err := h.quality.Issues(r.Context(), userID)
	if err != nil {
		internalError(w, "quality issues", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"issues": out})
}

func (h *reconcileHandlers) list(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	out, err := h.store.List(r.Context(), userID)
	if err != nil {
		internalError(w, "list snapshots", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshots": out})
}

func pathID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "not found")
		return uuid.Nil, false
	}
	return id, true
}

func (h *reconcileHandlers) get(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	out, err := h.store.Get(r.Context(), userID, id)
	if err != nil {
		writeReconcileError(w, "get snapshot", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *reconcileHandlers) accept(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in reconcile.AcceptInput
	if !decodeBody(w, r, &in) {
		return
	}
	out, err := h.store.Accept(r.Context(), userID, id, in)
	if err != nil {
		writeReconcileError(w, "accept difference", err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (h *reconcileHandlers) removeAcceptance(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.store.RemoveAcceptance(r.Context(), userID, id); err != nil {
		writeReconcileError(w, "remove acceptance", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeReconcileError(w http.ResponseWriter, op string, err error) {
	var ve *reconcile.ValidationError
	switch {
	case errors.As(err, &ve):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "validation_failed", "field": ve.Field,
			"message": ve.Message})
	case errors.Is(err, reconcile.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "not found")
	default:
		internalError(w, op, err)
	}
}
