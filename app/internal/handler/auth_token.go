package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"notebook/internal/auth"
)

// POST /api/auth/token — выдача тестового JWT по user id (для демонстрации lab4).
func (h *Handler) issueToken(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Sub string `json:"sub"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	id, err := uuid.Parse(input.Sub)
	if err != nil {
		writeError(w, http.StatusBadRequest, "sub must be a valid uuid")
		return
	}
	if _, err := h.repo.GetUser(r.Context(), id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "user not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to get user")
		return
	}
	token, err := auth.CreateToken(id, 24*time.Hour)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create token")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"access_token": token,
		"token_type":   "Bearer",
	})
}
