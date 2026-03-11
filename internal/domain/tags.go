package domain

import (
	"strings"
	"unicode"
)

func NormalizeTags(tags []string) []string {
	seen := make(map[string]struct{}, len(tags))
	normalized := make([]string, 0, len(tags))

	for _, tag := range tags {
		tag = NormalizeTag(tag)
		if tag == "" {
			continue
		}
		if _, ok := seen[tag]; ok {
			continue
		}
		seen[tag] = struct{}{}
		normalized = append(normalized, tag)
	}

	if len(normalized) == 0 {
		return nil
	}
	return normalized
}

func NormalizeTag(tag string) string {
	tag = strings.TrimSpace(strings.ToLower(tag))
	if tag == "" {
		return ""
	}

	var builder strings.Builder
	lastSeparator := false
	lastSlash := false

	for _, r := range tag {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			builder.WriteRune(r)
			lastSeparator = false
			lastSlash = false
		case r == '/':
			current := builder.String()
			if current == "" || strings.HasSuffix(current, "/") {
				continue
			}
			current = strings.TrimRight(current, "-_")
			builder.Reset()
			builder.WriteString(current)
			builder.WriteRune('/')
			lastSeparator = false
			lastSlash = true
		case r == '-' || r == '_' || unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r):
			current := builder.String()
			if current == "" || lastSeparator || lastSlash {
				continue
			}
			builder.WriteRune('-')
			lastSeparator = true
		default:
			current := builder.String()
			if current == "" || lastSeparator || lastSlash {
				continue
			}
			builder.WriteRune('-')
			lastSeparator = true
		}
	}

	result := builder.String()
	result = strings.Trim(result, "-_/")
	result = strings.ReplaceAll(result, "/-", "/")
	result = strings.ReplaceAll(result, "-/", "/")
	result = strings.ReplaceAll(result, "//", "/")
	return result
}
