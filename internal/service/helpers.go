package service

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"vaultflow-backend/internal/domain"
	"vaultflow-backend/internal/vault"
)

func validateProjectPatch(patch domain.ProjectPatch) error {
	if !patch.HasChanges() {
		return fmt.Errorf("%w: at least one field is required", ErrInvalidInput)
	}
	if patch.Title != nil && strings.TrimSpace(*patch.Title) == "" {
		return fmt.Errorf("%w: title cannot be empty", ErrInvalidInput)
	}
	if patch.Status != nil && !isValidStatus(strings.TrimSpace(*patch.Status)) {
		return fmt.Errorf("%w: invalid status %q", ErrInvalidInput, strings.TrimSpace(*patch.Status))
	}
	if patch.VFTags != nil {
		for _, tag := range *patch.VFTags {
			if strings.TrimSpace(tag) == "" {
				return fmt.Errorf("%w: tags cannot contain empty values", ErrInvalidInput)
			}
		}
	}
	return nil
}

func validateTaskPatch(patch domain.TaskPatch) error {
	if !patch.HasChanges() {
		return fmt.Errorf("%w: at least one field is required", ErrInvalidInput)
	}
	if patch.Title != nil && strings.TrimSpace(*patch.Title) == "" {
		return fmt.Errorf("%w: title cannot be empty", ErrInvalidInput)
	}
	if patch.Status != nil && !isValidStatus(strings.TrimSpace(*patch.Status)) {
		return fmt.Errorf("%w: invalid status %q", ErrInvalidInput, strings.TrimSpace(*patch.Status))
	}
	if patch.VFTags != nil {
		for _, tag := range *patch.VFTags {
			if strings.TrimSpace(tag) == "" {
				return fmt.Errorf("%w: tags cannot contain empty values", ErrInvalidInput)
			}
		}
	}
	return nil
}

func applyTaskPatch(doc *vault.Document, taskUUID, projectUUID string, patch domain.TaskPatch) {
	ensureManagedMetadata(doc, domain.ManagedTypeTask)
	doc.Metadata[domain.ManagedProjectUUIDKey] = taskUUID
	doc.Metadata[domain.ManagedTaskProjectKey] = projectUUID

	if patch.Title != nil {
		doc.Metadata[domain.ManagedTitleKey] = strings.TrimSpace(*patch.Title)
	}
	if patch.Body != nil {
		doc.Body = *patch.Body
	}
	if patch.Status != nil {
		doc.Metadata[domain.ManagedProjectStatusKey] = strings.TrimSpace(*patch.Status)
	}
	if patch.VFTags != nil {
		doc.Metadata[domain.ManagedTagsKey] = domain.NormalizeTags(*patch.VFTags)
	}
}

func newManagedStoredNote(id, content string, template map[string]any) vault.StoredNote {
	raw := cloneRawTemplate(template)
	now := time.Now().UTC().UnixMilli()
	raw["_id"] = id
	raw["path"] = domain.ObsidianPathForID(id)
	raw["ctime"] = firstNonZeroInt64(raw["ctime"], now)
	raw["mtime"] = now
	raw["type"] = "plain"

	return vault.StoredNote{
		ID:      id,
		Type:    "plain",
		Content: content,
		Raw:     raw,
	}
}

func cloneRawTemplate(src map[string]any) map[string]any {
	dst := map[string]any{}
	for key, value := range src {
		switch key {
		case "_id", "_rev", "children", "data", "size", "deleted", "mtime", "path":
			continue
		default:
			dst[key] = value
		}
	}
	return dst
}

func firstNonZeroInt64(value any, fallback int64) int64 {
	switch typed := value.(type) {
	case int64:
		if typed > 0 {
			return typed
		}
	case int:
		if typed > 0 {
			return int64(typed)
		}
	case float64:
		if typed > 0 {
			return int64(typed)
		}
	}
	return fallback
}

func mustParseTime(value *time.Time) time.Time {
	if value == nil {
		return time.Time{}
	}
	return value.UTC()
}

func hasEnrichment(metadata map[string]any) bool {
	if metadata == nil {
		return false
	}
	if strings.TrimSpace(vault.StringValue(firstMetadataValue(metadata, domain.ManagedAISummaryKey, "ai_summary"))) != "" {
		return true
	}
	if len(vault.StringSlice(firstMetadataValue(metadata, domain.ManagedTagsKey, "tags"))) > 0 {
		return true
	}
	return vault.TimeValue(firstMetadataValue(metadata, domain.ManagedEnrichedAtKey, "enriched_at")) != nil
}

func normalizeNoteIdentifier(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}

	if decoded, err := url.PathUnescape(value); err == nil {
		value = decoded
	}

	value = strings.ReplaceAll(value, "\\", "/")
	return strings.ToLower(value)
}

func isManagedInboxIdentifier(value string) bool {
	normalized := normalizeNoteIdentifier(value)
	return strings.HasPrefix(normalized, strings.ToLower(domain.ManagedInboxPrefix)) ||
		strings.HasPrefix(normalized, strings.ToLower(domain.ObsidianPathForID(domain.ManagedInboxPrefix)))
}

func normalizeUUID(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func normalizeStatusOrDefault(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "seed"
	}
	return value
}

func isClosedStatus(status string) bool {
	status = strings.TrimSpace(status)
	return status == "done" || status == "cancelled"
}

func isValidStatus(status string) bool {
	_, ok := validStatuses[strings.TrimSpace(status)]
	return ok
}

func isManagedOwned(id string, metadata map[string]any, entityType string) bool {
	if metadata == nil {
		return false
	}
	if !vault.BoolValue(metadata[domain.ManagedFlagKey]) {
		return false
	}
	if strings.TrimSpace(vault.StringValue(metadata[domain.ManagedTypeKey])) != entityType {
		return false
	}
	switch entityType {
	case domain.ManagedTypeInbox:
		return strings.HasPrefix(id, domain.ManagedInboxPrefix)
	case domain.ManagedTypeProject, domain.ManagedTypeTask:
		return strings.HasPrefix(id, domain.ManagedProjectsPrefix)
	default:
		return false
	}
}

func ensureManagedMetadata(doc *vault.Document, entityType string) {
	if doc.Metadata == nil {
		doc.Metadata = map[string]any{}
	}
	doc.Metadata[domain.ManagedFlagKey] = true
	doc.Metadata[domain.ManagedTypeKey] = entityType
}

func firstMetadataValue(metadata map[string]any, keys ...string) any {
	for _, key := range keys {
		if value, ok := metadata[key]; ok {
			return value
		}
	}
	return nil
}
