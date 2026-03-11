package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	apimw "vaultflow-backend/internal/api/middleware"
	"vaultflow-backend/internal/config"
	"vaultflow-backend/internal/couch"
	"vaultflow-backend/internal/domain"
	"vaultflow-backend/internal/service"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
)

type Service interface {
	Ready(ctx context.Context) error
	ListProjects(ctx context.Context, status string) ([]domain.Project, error)
	CreateProject(ctx context.Context, req domain.ProjectCreateRequest) (domain.Project, error)
	UpdateProject(ctx context.Context, uuid string, patch domain.ProjectPatch) (domain.Project, error)
	ListTasks(ctx context.Context, filter domain.TaskListFilter) ([]domain.Task, error)
	CreateTask(ctx context.Context, req domain.TaskCreateRequest) (domain.Task, error)
	UpdateTask(ctx context.Context, uuid string, patch domain.TaskPatch) (domain.Task, error)
	ListInboxNotes(ctx context.Context) ([]domain.InboxNote, error)
	CreateInboxNote(ctx context.Context, req domain.InboxCreateRequest) (domain.InboxNote, error)
	EnrichInbox(ctx context.Context, req domain.EnrichRequest) (domain.EnrichBatchResult, error)
	SuggestStart(ctx context.Context, timeMinutes, energy int) (domain.StartSuggestion, error)
}

type Handler struct {
	service Service
	logger  *slog.Logger
}

type errorEnvelope struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

func NewRouter(svc Service, logger *slog.Logger, serverCfg config.ServerConfig) http.Handler {
	handler := &Handler{service: svc, logger: logger}

	r := chi.NewRouter()
	r.Use(chimw.RequestID)
	r.Use(chimw.Recoverer)
	r.Use(apimw.CORS(serverCfg.AllowedOrigins))
	r.Use(apimw.RequestLogger(logger))

	r.Get("/healthz", handler.healthz)
	r.Get("/readyz", handler.readyz)

	r.Route("/api", func(r chi.Router) {
		handler.mountAPIRoutes(r)
	})

	return r
}

func (h *Handler) mountAPIRoutes(r chi.Router) {
	r.Get("/projects", h.listProjects)
	r.Post("/projects", h.createProject)
	r.Patch("/projects/{uuid}", h.patchProject)
	r.Get("/tasks", h.listTasks)
	r.Post("/tasks", h.createTask)
	r.Patch("/tasks/{uuid}", h.patchTask)
	r.Get("/inbox", h.listInbox)
	r.Post("/inbox", h.createInbox)
	r.Post("/inbox/enrich", h.enrichInbox)
	r.Get("/start", h.start)
}

func (h *Handler) healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *Handler) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	if err := h.service.Ready(ctx); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (h *Handler) listProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := h.service.ListProjects(r.Context(), r.URL.Query().Get("status"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, projects)
}

func (h *Handler) createProject(w http.ResponseWriter, r *http.Request) {
	var req domain.ProjectCreateRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAppError(w, http.StatusBadRequest, "invalid_request", "invalid JSON payload", err.Error())
		return
	}

	project, err := h.service.CreateProject(r.Context(), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, project)
}

func (h *Handler) patchProject(w http.ResponseWriter, r *http.Request) {
	var req domain.ProjectPatch
	if err := decodeJSON(r, &req); err != nil {
		writeAppError(w, http.StatusBadRequest, "invalid_request", "invalid JSON payload", err.Error())
		return
	}

	project, err := h.service.UpdateProject(r.Context(), chi.URLParam(r, "uuid"), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, project)
}

func (h *Handler) listTasks(w http.ResponseWriter, r *http.Request) {
	tasks, err := h.service.ListTasks(r.Context(), domain.TaskListFilter{
		ProjectUUID: r.URL.Query().Get("project_uuid"),
		Status:      r.URL.Query().Get("status"),
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tasks)
}

func (h *Handler) createTask(w http.ResponseWriter, r *http.Request) {
	var req domain.TaskCreateRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAppError(w, http.StatusBadRequest, "invalid_request", "invalid JSON payload", err.Error())
		return
	}

	task, err := h.service.CreateTask(r.Context(), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, task)
}

func (h *Handler) patchTask(w http.ResponseWriter, r *http.Request) {
	var req domain.TaskPatch
	if err := decodeJSON(r, &req); err != nil {
		writeAppError(w, http.StatusBadRequest, "invalid_request", "invalid JSON payload", err.Error())
		return
	}

	task, err := h.service.UpdateTask(r.Context(), chi.URLParam(r, "uuid"), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (h *Handler) listInbox(w http.ResponseWriter, r *http.Request) {
	notes, err := h.service.ListInboxNotes(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, notes)
}

func (h *Handler) createInbox(w http.ResponseWriter, r *http.Request) {
	var req domain.InboxCreateRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAppError(w, http.StatusBadRequest, "invalid_request", "invalid JSON payload", err.Error())
		return
	}

	note, err := h.service.CreateInboxNote(r.Context(), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, note)
}

func (h *Handler) enrichInbox(w http.ResponseWriter, r *http.Request) {
	var req domain.EnrichRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAppError(w, http.StatusBadRequest, "invalid_request", "invalid JSON payload", err.Error())
		return
	}

	result, err := h.service.EnrichInbox(r.Context(), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) start(w http.ResponseWriter, r *http.Request) {
	timeMinutes, err := strconv.Atoi(r.URL.Query().Get("time"))
	if err != nil {
		writeAppError(w, http.StatusBadRequest, "invalid_request", "time must be a positive integer", nil)
		return
	}
	energy, err := strconv.Atoi(r.URL.Query().Get("energy"))
	if err != nil {
		writeAppError(w, http.StatusBadRequest, "invalid_request", "energy must be an integer between 1 and 3", nil)
		return
	}

	suggestion, err := h.service.SuggestStart(r.Context(), timeMinutes, energy)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, suggestion)
}

func decodeJSON(r *http.Request, target any) error {
	defer func() {
		_ = r.Body.Close()
	}()

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if decoder.More() {
		return errors.New("multiple JSON values are not allowed")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidInput):
		writeAppError(w, http.StatusBadRequest, "invalid_request", err.Error(), nil)
	case errors.Is(err, service.ErrNotFound):
		writeAppError(w, http.StatusNotFound, "not_found", err.Error(), nil)
	case errors.Is(err, service.ErrUnavailable):
		writeAppError(w, http.StatusServiceUnavailable, "unavailable", err.Error(), nil)
	case errors.Is(err, couch.ErrConflict):
		writeAppError(w, http.StatusConflict, "conflict", err.Error(), nil)
	default:
		writeAppError(w, http.StatusInternalServerError, "internal_error", "internal server error", err.Error())
	}
}

func writeAppError(w http.ResponseWriter, status int, code, message string, details any) {
	writeJSON(w, status, errorEnvelope{
		Code:    code,
		Message: message,
		Details: details,
	})
}
