package vault

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/adrg/frontmatter"
	"gopkg.in/yaml.v3"
)

var yamlFormats = []*frontmatter.Format{
	frontmatter.NewFormat("---", "---", yaml.Unmarshal),
	frontmatter.NewFormat("---yaml", "---", yaml.Unmarshal),
}

type StoredNote struct {
	ID      string
	Rev     string
	Mtime   int64
	Type    string
	Content string
	Raw     map[string]any
}

type Document struct {
	Metadata       map[string]any
	Body           string
	HasFrontmatter bool
}

func ParseMarkdown(content string) (Document, error) {
	metadata := map[string]any{}
	body, err := frontmatter.Parse(strings.NewReader(content), &metadata, yamlFormats...)
	if err != nil {
		return Document{}, fmt.Errorf("parse frontmatter: %w", err)
	}

	return Document{
		Metadata:       metadata,
		Body:           string(body),
		HasFrontmatter: hasYAMLFrontmatter(content),
	}, nil
}

func (d Document) Render() (string, error) {
	if len(d.Metadata) == 0 && !d.HasFrontmatter {
		return d.Body, nil
	}

	encoded, err := yaml.Marshal(d.Metadata)
	if err != nil {
		return "", fmt.Errorf("marshal frontmatter: %w", err)
	}
	encoded = bytes.TrimRight(encoded, "\n")

	var builder strings.Builder
	builder.WriteString("---\n")
	if len(encoded) > 0 {
		builder.Write(encoded)
		builder.WriteString("\n")
	}
	builder.WriteString("---")
	if d.Body != "" {
		builder.WriteString("\n")
		builder.WriteString(d.Body)
	} else {
		builder.WriteString("\n")
	}

	return builder.String(), nil
}

func TitleFromPath(id string) string {
	base := filepath.Base(id)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func StringValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case time.Time:
		return typed.Format(time.RFC3339)
	case *time.Time:
		if typed == nil {
			return ""
		}
		return typed.Format(time.RFC3339)
	case fmt.Stringer:
		return typed.String()
	default:
		return fmt.Sprint(value)
	}
}

func StringSlice(value any) []string {
	switch typed := value.(type) {
	case nil:
		return nil
	case []string:
		return append([]string(nil), typed...)
	case []any:
		values := make([]string, 0, len(typed))
		for _, item := range typed {
			str := strings.TrimSpace(StringValue(item))
			if str == "" {
				continue
			}
			values = append(values, str)
		}
		if len(values) == 0 {
			return nil
		}
		return values
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return nil
		}
		return []string{trimmed}
	default:
		return nil
	}
}

func BoolValue(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return strings.EqualFold(strings.TrimSpace(typed), "true")
	default:
		return false
	}
}

func TimeValue(value any) *time.Time {
	switch typed := value.(type) {
	case nil:
		return nil
	case time.Time:
		t := typed.UTC()
		return &t
	case *time.Time:
		if typed == nil {
			return nil
		}
		t := typed.UTC()
		return &t
	case string:
		for _, layout := range []string{time.RFC3339, "2006-01-02"} {
			parsed, err := time.Parse(layout, typed)
			if err == nil {
				t := parsed.UTC()
				return &t
			}
		}
		return nil
	default:
		return nil
	}
}

func hasYAMLFrontmatter(content string) bool {
	content = strings.TrimPrefix(content, "\uFEFF")
	return strings.HasPrefix(content, "---\n") ||
		strings.HasPrefix(content, "---\r\n") ||
		strings.HasPrefix(content, "---yaml\n") ||
		strings.HasPrefix(content, "---yaml\r\n")
}
