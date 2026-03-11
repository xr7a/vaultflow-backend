package vault

import (
	"regexp"
	"strings"

	"vaultflow-backend/internal/domain"
)

var (
	wikiLinkPattern     = regexp.MustCompile(`!?\[\[([^]]+)\]\]`)
	markdownLinkPattern = regexp.MustCompile(`!?\[([^]]+)\]\(([^)]+)\)`)
)

func ExtractLinks(body string) []domain.NoteLink {
	links := make([]domain.NoteLink, 0)

	for _, match := range wikiLinkPattern.FindAllStringSubmatch(body, -1) {
		raw := match[0]
		inner := strings.TrimSpace(match[1])
		if inner == "" {
			continue
		}

		target := inner
		display := inner
		if targetPart, displayPart, ok := strings.Cut(inner, "|"); ok {
			target = strings.TrimSpace(targetPart)
			display = strings.TrimSpace(displayPart)
		}
		if display == "" {
			display = target
		}

		links = append(links, domain.NoteLink{
			Kind:    "wikilink",
			Raw:     raw,
			Target:  target,
			Display: display,
		})
	}

	for _, match := range markdownLinkPattern.FindAllStringSubmatch(body, -1) {
		display := strings.TrimSpace(match[1])
		target := strings.TrimSpace(match[2])
		if target == "" {
			continue
		}

		links = append(links, domain.NoteLink{
			Kind:     "markdown",
			Raw:      match[0],
			Target:   target,
			Display:  display,
			External: hasURLScheme(target),
		})
	}

	if len(links) == 0 {
		return nil
	}
	return links
}

func hasURLScheme(target string) bool {
	return strings.HasPrefix(target, "http://") ||
		strings.HasPrefix(target, "https://") ||
		strings.HasPrefix(target, "obsidian://")
}
