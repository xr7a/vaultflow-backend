package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"vaultflow-backend/internal/config"
	"vaultflow-backend/internal/domain"
	"vaultflow-backend/internal/service"
)

type stubService struct {
	readyErr error
}

func (s stubService) Ready(context.Context) error { return s.readyErr }
func (s stubService) ListProjects(context.Context, string) ([]domain.Project, error) {
	return nil, nil
}
func (s stubService) CreateProject(context.Context, domain.ProjectCreateRequest) (domain.Project, error) {
	return domain.Project{}, nil
}
func (s stubService) UpdateProject(context.Context, string, domain.ProjectPatch) (domain.Project, error) {
	return domain.Project{}, nil
}
func (s stubService) ListTasks(context.Context, domain.TaskListFilter) ([]domain.Task, error) {
	return nil, nil
}
func (s stubService) CreateTask(context.Context, domain.TaskCreateRequest) (domain.Task, error) {
	return domain.Task{}, nil
}
func (s stubService) UpdateTask(context.Context, string, domain.TaskPatch) (domain.Task, error) {
	return domain.Task{}, nil
}
func (s stubService) ListInboxNotes(context.Context) ([]domain.InboxNote, error) {
	return nil, nil
}
func (s stubService) CreateInboxNote(context.Context, domain.InboxCreateRequest) (domain.InboxNote, error) {
	return domain.InboxNote{}, nil
}
func (s stubService) EnrichInbox(context.Context, domain.EnrichRequest) (domain.EnrichBatchResult, error) {
	return domain.EnrichBatchResult{}, nil
}
func (s stubService) SuggestStart(context.Context, int, int) (domain.StartSuggestion, error) {
	return domain.StartSuggestion{}, nil
}

func TestHealthzAndReadyz(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := NewRouter(stubService{}, logger, config.ServerConfig{})

	healthReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	healthRec := httptest.NewRecorder()
	router.ServeHTTP(healthRec, healthReq)
	if healthRec.Code != http.StatusOK {
		t.Fatalf("healthz status = %d", healthRec.Code)
	}

	readyReq := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	readyRec := httptest.NewRecorder()
	router.ServeHTTP(readyRec, readyReq)
	if readyRec.Code != http.StatusOK {
		t.Fatalf("readyz status = %d", readyRec.Code)
	}
}

func TestReadyzUnavailable(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := NewRouter(stubService{readyErr: service.ErrUnavailable}, logger, config.ServerConfig{})

	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz status = %d", rec.Code)
	}
}

func TestPatchProjectRejectsUnknownField(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := NewRouter(stubService{}, logger, config.ServerConfig{})

	body, _ := json.Marshal(map[string]any{"unknown": true})
	req := httptest.NewRequest(http.MethodPatch, "/api/projects/p1", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("patch status = %d", rec.Code)
	}

	var envelope errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if envelope.Code != "invalid_request" {
		t.Fatalf("unexpected error code %q", envelope.Code)
	}
}

func TestPatchTaskRejectsUnknownField(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := NewRouter(stubService{}, logger, config.ServerConfig{})

	body, _ := json.Marshal(map[string]any{"unknown": true})
	req := httptest.NewRequest(http.MethodPatch, "/api/tasks/t1", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("patch status = %d", rec.Code)
	}
}

func TestCreateTaskRejectsUnknownField(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := NewRouter(stubService{}, logger, config.ServerConfig{})

	body, _ := json.Marshal(map[string]any{"project_uuid": "p1", "title": "Task", "unknown": true})
	req := httptest.NewRequest(http.MethodPost, "/api/tasks", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("create task status = %d", rec.Code)
	}
}

func TestWriteErrorMapsInternalError(t *testing.T) {
	rec := httptest.NewRecorder()
	writeError(rec, errors.New("boom"))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
}
