package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"notebook/internal/auth"
	"notebook/internal/domain"
	"notebook/internal/metrics"
	"notebook/internal/repository"
)

type Handler struct {
	repo *repository.Repository
}

func New(repo *repository.Repository) *Handler {
	return &Handler{repo: repo}
}

func (h *Handler) Register(mux *http.ServeMux) {
	h.registerRoutes(mux, nil)
}

func (h *Handler) RegisterWithMetrics(mux *http.ServeMux, reg *metrics.Registry) {
	h.registerRoutes(mux, reg)
}

func (h *Handler) registerRoutes(mux *http.ServeMux, reg *metrics.Registry) {
	public := []struct {
		pattern string
		prefix  string
		fn      http.HandlerFunc
	}{
		{"GET /health", "health_get", h.health},
		{"POST /api/auth/token", "auth_token", h.issueToken},
		{"GET /api/users", "user_list", h.listUsers},
		{"POST /api/users", "user_create", h.createUser},
		{"GET /api/users/{id}", "user_get", h.getUser},
		{"PUT /api/users/{id}", "user_update", h.updateUser},
		{"DELETE /api/users/{id}", "user_delete", h.deleteUser},
	}

	protected := []struct {
		pattern string
		prefix  string
		fn      http.HandlerFunc
	}{
		{"GET /api/profiles", "profile_list", h.listProfiles},
		{"POST /api/profiles", "profile_create", h.createProfile},
		{"GET /api/profiles/{id}", "profile_get", h.getProfile},
		{"PUT /api/profiles/{id}", "profile_update", h.updateProfile},
		{"DELETE /api/profiles/{id}", "profile_delete", h.deleteProfile},
	}

	register := func(routes []struct {
		pattern string
		prefix  string
		fn      http.HandlerFunc
	}, withJWT bool) {
		for _, rt := range routes {
			handler := http.Handler(rt.fn)
			if withJWT {
				handler = auth.Middleware(handler)
			}
			if reg != nil {
				handler = metrics.Instrument(reg, rt.prefix, handler)
			}
			mux.Handle(rt.pattern, handler)
		}
	}

	register(public, false)
	register(protected, true)
}

func (h *Handler) subjectFromRequest(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	sub, ok := auth.SubjectFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return uuid.Nil, false
	}
	return sub, true
}

func (h *Handler) ensureProfileOwner(w http.ResponseWriter, r *http.Request, profileID uuid.UUID) bool {
	sub, ok := h.subjectFromRequest(w, r)
	if !ok {
		return false
	}
	if sub != profileID {
		writeError(w, http.StatusForbidden, "access denied")
		return false
	}
	return true
}

func (h *Handler) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *Handler) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := h.repo.ListUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list users")
		return
	}
	if users == nil {
		users = []domain.User{}
	}
	writeJSON(w, http.StatusOK, users)
}

func (h *Handler) createUser(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Username string `json:"username"`
		Email    string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if input.Username == "" || input.Email == "" {
		writeError(w, http.StatusBadRequest, "username and email are required")
		return
	}

	u := domain.User{
		ID:       uuid.New(),
		Username: input.Username,
		Email:    input.Email,
	}
	if err := h.repo.CreateUser(r.Context(), u); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create user")
		return
	}
	writeJSON(w, http.StatusCreated, u)
}

func (h *Handler) getUser(w http.ResponseWriter, r *http.Request) {
	id, err := parseUUID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid user id")
		return
	}
	u, err := h.repo.GetUser(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "user not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to get user")
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (h *Handler) updateUser(w http.ResponseWriter, r *http.Request) {
	id, err := parseUUID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid user id")
		return
	}
	var input struct {
		Username string `json:"username"`
		Email    string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if input.Username == "" || input.Email == "" {
		writeError(w, http.StatusBadRequest, "username and email are required")
		return
	}

	u := domain.User{ID: id, Username: input.Username, Email: input.Email}
	if err := h.repo.UpdateUser(r.Context(), u); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			writeError(w, http.StatusNotFound, "user not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to update user")
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (h *Handler) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, err := parseUUID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid user id")
		return
	}
	if err := h.repo.DeleteUser(r.Context(), id); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			writeError(w, http.StatusNotFound, "user not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to delete user")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listProfiles(w http.ResponseWriter, r *http.Request) {
	sub, ok := h.subjectFromRequest(w, r)
	if !ok {
		return
	}
	p, err := h.repo.GetProfile(r.Context(), sub)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusOK, []domain.Profile{})
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to get profile")
		return
	}
	writeJSON(w, http.StatusOK, []domain.Profile{p})
}

func (h *Handler) createProfile(w http.ResponseWriter, r *http.Request) {
	sub, ok := h.subjectFromRequest(w, r)
	if !ok {
		return
	}
	var input struct {
		Name  string `json:"name"`
		Lname string `json:"lname"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if input.Name == "" || input.Lname == "" {
		writeError(w, http.StatusBadRequest, "name and lname are required")
		return
	}

	p := domain.Profile{
		ID:    sub,
		Name:  input.Name,
		Lname: input.Lname,
	}
	if err := h.repo.CreateProfile(r.Context(), p); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create profile")
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (h *Handler) getProfile(w http.ResponseWriter, r *http.Request) {
	id, err := parseUUID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid profile id")
		return
	}
	if !h.ensureProfileOwner(w, r, id) {
		return
	}
	p, err := h.repo.GetProfile(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "profile not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to get profile")
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (h *Handler) updateProfile(w http.ResponseWriter, r *http.Request) {
	id, err := parseUUID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid profile id")
		return
	}
	if !h.ensureProfileOwner(w, r, id) {
		return
	}
	var input struct {
		Name  string `json:"name"`
		Lname string `json:"lname"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if input.Name == "" || input.Lname == "" {
		writeError(w, http.StatusBadRequest, "name and lname are required")
		return
	}

	p := domain.Profile{ID: id, Name: input.Name, Lname: input.Lname}
	if err := h.repo.UpdateProfile(r.Context(), p); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			writeError(w, http.StatusNotFound, "profile not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to update profile")
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (h *Handler) deleteProfile(w http.ResponseWriter, r *http.Request) {
	id, err := parseUUID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid profile id")
		return
	}
	if !h.ensureProfileOwner(w, r, id) {
		return
	}
	if err := h.repo.DeleteProfile(r.Context(), id); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			writeError(w, http.StatusNotFound, "profile not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to delete profile")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func parseUUID(s string) (uuid.UUID, error) {
	return uuid.Parse(strings.TrimSpace(s))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
