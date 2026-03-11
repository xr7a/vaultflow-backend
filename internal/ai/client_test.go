package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"vaultflow-backend/internal/config"
	"vaultflow-backend/internal/domain"
)

func TestEnrichInboxNote(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-API-KEY"); got != "token" {
			t.Fatalf("expected X-API-KEY header, got %q", got)
		}
		writeChatResponse(w, `{"ai_summary":"Summary","tags":["Market Analysis","AI Assistant"]}`)
	}))
	defer server.Close()

	client := mustClient(t, server.URL)
	got, err := client.EnrichInboxNote(context.Background(), "note body")
	if err != nil {
		t.Fatalf("EnrichInboxNote() error = %v", err)
	}
	if got.AISummary != "Summary" {
		t.Fatalf("unexpected summary %q", got.AISummary)
	}
	if len(got.Tags) != 2 {
		t.Fatalf("unexpected tags %#v", got.Tags)
	}
	if got.Tags[0] != "market-analysis" || got.Tags[1] != "ai-assistant" {
		t.Fatalf("unexpected normalized tags %#v", got.Tags)
	}
}

func TestEnrichInboxNoteRepairsMalformedJSON(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			writeChatResponse(w, "```json\n{\"ai_summary\":\"Broken\",\"tags\":[\"dev\"]\n```")
			return
		}
		writeChatResponse(w, `{"ai_summary":"Fixed","tags":["dev","go"]}`)
	}))
	defer server.Close()

	client := mustClient(t, server.URL)
	got, err := client.EnrichInboxNote(context.Background(), "note body")
	if err != nil {
		t.Fatalf("EnrichInboxNote() error = %v", err)
	}
	if got.AISummary != "Fixed" {
		t.Fatalf("unexpected summary %q", got.AISummary)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected repair flow to issue 2 requests, got %d", calls.Load())
	}
}

func TestSuggestStartUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream down", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client := mustClient(t, server.URL)
	_, err := client.SuggestStart(context.Background(), 25, 2, []domain.Project{{UUID: "p1"}})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}
}

func mustClient(t *testing.T, url string) *Client {
	t.Helper()

	client, err := NewClient(config.LLMConfig{
		URL:            url,
		Model:          "test-model",
		APIKey:         "token",
		RequestTimeout: time.Second,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	return client
}

func writeChatResponse(w http.ResponseWriter, content string) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []map[string]any{{
			"message": map[string]any{"content": content},
		}},
	})
}
