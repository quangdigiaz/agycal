package handler

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"time"

	"github.com/calnode/calnode/internal/uid"
)

// resourceJSON is one shared resource (migration 00076) — a room, chair, or
// machine an event type can consume for the booking's duration.
type resourceJSON struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Capacity    int    `json:"capacity"`
	OwnerID     string `json:"owner_id,omitempty"`
	CreatedAt   string `json:"created_at"`
}

// ListResources handles GET /v1/resources: the caller's own resources, or every
// resource on the instance for an admin passing ?scope=all — same visibility
// rule as event types and bookings.
func (h *Handler) ListResources(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	q := `
		SELECT r.id, r.name, COALESCE(r.description,''), r.capacity, r.user_id, r.created_at
		FROM resources r WHERE r.user_id = ?`
	args := []any{user.ID}
	if r.URL.Query().Get("scope") == "all" && user.IsAdmin {
		q = `
		SELECT r.id, r.name, COALESCE(r.description,''), r.capacity, r.user_id, r.created_at
		FROM resources r`
		args = args[:0]
	}
	q += ` ORDER BY r.name`
	rows, err := h.db.QueryContext(r.Context(), q, args...)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "list resources", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	defer rows.Close()
	out := []resourceJSON{}
	for rows.Next() {
		var j resourceJSON
		if err := rows.Scan(&j.ID, &j.Name, &j.Description, &j.Capacity, &j.OwnerID, &j.CreatedAt); err != nil {
			h.logger.ErrorContext(r.Context(), "scan resource", "error", err)
			h.writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		out = append(out, j)
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"resources": out})
}

// CreateResource handles POST /v1/resources.
func (h *Handler) CreateResource(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Capacity    int    `json:"capacity"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Name == "" {
		h.writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	capacity := req.Capacity
	if capacity == 0 {
		capacity = 1
	}
	if capacity < 0 {
		h.writeError(w, http.StatusBadRequest, "capacity cannot be negative")
		return
	}
	id := uid.New()
	if _, err := h.db.ExecContext(r.Context(), `
		INSERT INTO resources (id, user_id, name, description, capacity, created_at)
		VALUES (?, ?, ?, NULLIF(?, ''), ?, ?)`,
		id, user.ID, req.Name, req.Description, capacity,
		time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		h.logger.ErrorContext(r.Context(), "create resource", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	h.writeJSON(w, http.StatusCreated, resourceJSON{
		ID: id, Name: req.Name, Description: req.Description,
		Capacity: capacity, OwnerID: user.ID,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	})
}

// resourceOwnerID resolves a resource and enforces the ownership rule: the
// caller must own it or be an admin — the same scope booking.Cancel uses.
func (h *Handler) resourceOwnerID(w http.ResponseWriter, r *http.Request, id string) (string, bool) {
	user, _ := userFromContext(r.Context())
	var ownerID string
	err := h.db.QueryRowContext(r.Context(), `SELECT user_id FROM resources WHERE id = ?`, id).Scan(&ownerID)
	if err == sql.ErrNoRows {
		h.writeError(w, http.StatusNotFound, "resource not found")
		return "", false
	}
	if err != nil {
		h.logger.ErrorContext(r.Context(), "load resource", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return "", false
	}
	if ownerID != user.ID && !user.IsAdmin {
		h.writeError(w, http.StatusNotFound, "resource not found")
		return "", false
	}
	return ownerID, true
}

// PatchResource handles PATCH /v1/resources/{id}.
func (h *Handler) PatchResource(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := h.resourceOwnerID(w, r, id); !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var req struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
		Capacity    *int    `json:"capacity"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	var sets []string
	var args []any
	if req.Name != nil {
		sets = append(sets, "name = ?")
		args = append(args, *req.Name)
	}
	if req.Description != nil {
		sets = append(sets, "description = NULLIF(?, '')")
		args = append(args, *req.Description)
	}
	if req.Capacity != nil {
		if *req.Capacity < 1 {
			h.writeError(w, http.StatusBadRequest, "capacity must be positive")
			return
		}
		sets = append(sets, "capacity = ?")
		args = append(args, *req.Capacity)
	}
	if len(sets) == 0 {
		h.writeError(w, http.StatusBadRequest, "nothing to update")
		return
	}
	q := "UPDATE resources SET " + sets[0]
	for _, s := range sets[1:] {
		q += ", " + s
	}
	q += " WHERE id = ?"
	args = append(args, id)
	if _, err := h.db.ExecContext(r.Context(), q, args...); err != nil {
		h.logger.ErrorContext(r.Context(), "patch resource", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	var j resourceJSON
	_ = h.db.QueryRowContext(r.Context(), `
		SELECT id, name, COALESCE(description,''), capacity, user_id, created_at
		FROM resources WHERE id = ?`, id).
		Scan(&j.ID, &j.Name, &j.Description, &j.Capacity, &j.OwnerID, &j.CreatedAt)
	h.writeJSON(w, http.StatusOK, j)
}

// DeleteResource handles DELETE /v1/resources/{id}: removes the resource and
// (via FK cascade) its event-type links and released booking holds. Rows in
// booking_resources for past bookings go too — the booking record itself is
// untouched, so history stays in bookings.
func (h *Handler) DeleteResource(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := h.resourceOwnerID(w, r, id); !ok {
		return
	}
	if _, err := h.db.ExecContext(r.Context(), `DELETE FROM resources WHERE id = ?`, id); err != nil {
		h.logger.ErrorContext(r.Context(), "delete resource", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
