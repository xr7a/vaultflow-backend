package vault

import (
	"strings"
	"testing"
)

func TestParseMarkdownWithoutFrontmatter(t *testing.T) {
	doc, err := ParseMarkdown("hello world")
	if err != nil {
		t.Fatalf("ParseMarkdown() error = %v", err)
	}
	if doc.HasFrontmatter {
		t.Fatalf("expected no frontmatter")
	}
	if doc.Body != "hello world" {
		t.Fatalf("unexpected body: %q", doc.Body)
	}
	if len(doc.Metadata) != 0 {
		t.Fatalf("expected empty metadata, got %#v", doc.Metadata)
	}
}

func TestRenderPreservesUnknownFieldsAndBody(t *testing.T) {
	content := "---\nuuid: 123\ncustom: keep\ntags:\n  - dev\n---\nBody line 1\nBody line 2\n"

	doc, err := ParseMarkdown(content)
	if err != nil {
		t.Fatalf("ParseMarkdown() error = %v", err)
	}

	doc.Metadata["status"] = "active"
	rendered, err := doc.Render()
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}

	reparsed, err := ParseMarkdown(rendered)
	if err != nil {
		t.Fatalf("ParseMarkdown(rendered) error = %v", err)
	}

	if got := StringValue(reparsed.Metadata["custom"]); got != "keep" {
		t.Fatalf("expected custom field to survive, got %q", got)
	}
	if got := StringValue(reparsed.Metadata["status"]); got != "active" {
		t.Fatalf("expected updated status, got %q", got)
	}
	if !strings.Contains(reparsed.Body, "Body line 1") || !strings.Contains(reparsed.Body, "Body line 2") {
		t.Fatalf("expected body to be preserved, got %q", reparsed.Body)
	}
}
