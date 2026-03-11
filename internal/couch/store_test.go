package couch

import (
	"context"
	"encoding/base64"
	"testing"
)

func TestDecodeLiveSyncContentInline(t *testing.T) {
	raw := map[string]any{
		"data": base64.StdEncoding.EncodeToString([]byte("hello")),
	}

	got, err := decodeLiveSyncContent(context.Background(), raw, nil)
	if err != nil {
		t.Fatalf("decodeLiveSyncContent() error = %v", err)
	}
	if got != "hello" {
		t.Fatalf("expected hello, got %q", got)
	}
}

func TestDecodeLiveSyncContentChunked(t *testing.T) {
	raw := map[string]any{
		"children": []any{"h:1", "h:2"},
	}
	chunks := map[string]map[string]any{
		"h:1": {"data": base64.StdEncoding.EncodeToString([]byte("hello "))},
		"h:2": {"data": base64.StdEncoding.EncodeToString([]byte("world"))},
	}

	got, err := decodeLiveSyncContent(context.Background(), raw, func(_ context.Context, id string) (map[string]any, error) {
		return chunks[id], nil
	})
	if err != nil {
		t.Fatalf("decodeLiveSyncContent() error = %v", err)
	}
	if got != "hello world" {
		t.Fatalf("expected hello world, got %q", got)
	}
}

func TestDecodeLiveSyncContentChunkedPlainText(t *testing.T) {
	raw := map[string]any{
		"children": []any{"h:1", "h:2"},
	}
	chunks := map[string]map[string]any{
		"h:1": {"data": "hello "},
		"h:2": {"data": "world"},
	}

	got, err := decodeLiveSyncContent(context.Background(), raw, func(_ context.Context, id string) (map[string]any, error) {
		return chunks[id], nil
	})
	if err != nil {
		t.Fatalf("decodeLiveSyncContent() error = %v", err)
	}
	if got != "hello world" {
		t.Fatalf("expected hello world, got %q", got)
	}
}

func TestDecodeLiveSyncContentEmptyChildren(t *testing.T) {
	raw := map[string]any{
		"children": []any{},
		"size":     0,
	}

	got, err := decodeLiveSyncContent(context.Background(), raw, nil)
	if err != nil {
		t.Fatalf("decodeLiveSyncContent() error = %v", err)
	}
	if got != "" {
		t.Fatalf("expected empty content, got %q", got)
	}
}
