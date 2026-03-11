package domain

import (
	"strings"

	"github.com/google/uuid"
)

const (
	InboxRootPrefix         = "00_inbox/"
	ProjectsRootPrefix      = "10_projects/"
	ManagedFolderName       = "vaultflow"
	ManagedFlagKey          = "vf_managed"
	ManagedTypeKey          = "vf_type"
	ManagedTitleKey         = "title"
	ManagedProjectUUIDKey   = "vf_uuid"
	ManagedProjectStatusKey = "vf_status"
	ManagedTaskProjectKey   = "vf_project_uuid"
	ManagedTagsKey          = "vf_tags"
	ManagedAISummaryKey     = "vf_ai_summary"
	ManagedCreatedAtKey     = "vf_created_at"
	ManagedEnrichedAtKey    = "vf_enriched_at"
	ManagedSourceKey        = "vf_source"
)

const (
	ManagedTypeInbox   = "inbox"
	ManagedTypeProject = "project"
	ManagedTypeTask    = "task"
)

const (
	ManagedInboxPrefix    = InboxRootPrefix + ManagedFolderName + "/"
	ManagedProjectsPrefix = ProjectsRootPrefix + ManagedFolderName + "/"
)

func NewManagedUUID() string {
	return uuid.NewString()
}

func ManagedInboxNoteID(slug string) string {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		slug = NewManagedUUID()
	}
	slug = strings.TrimSuffix(slug, ".md")
	return ManagedInboxPrefix + slug + ".md"
}

func ManagedProjectNoteID(projectUUID string) string {
	projectUUID = strings.TrimSpace(strings.ToLower(projectUUID))
	return ManagedProjectsPrefix + projectUUID + "/project.md"
}

func ManagedTaskNoteID(projectUUID, taskUUID string) string {
	projectUUID = strings.TrimSpace(strings.ToLower(projectUUID))
	taskUUID = strings.TrimSpace(strings.ToLower(taskUUID))
	return ManagedProjectsPrefix + projectUUID + "/tasks/" + taskUUID + ".md"
}

func ManagedProjectDir(projectUUID string) string {
	projectUUID = strings.TrimSpace(strings.ToLower(projectUUID))
	return ManagedProjectsPrefix + projectUUID + "/"
}

func ObsidianPathForID(id string) string {
	id = strings.ReplaceAll(id, "\\", "/")
	switch {
	case strings.HasPrefix(id, InboxRootPrefix):
		return "00_Inbox/" + strings.TrimPrefix(id, InboxRootPrefix)
	case strings.HasPrefix(id, ProjectsRootPrefix):
		return "10_Projects/" + strings.TrimPrefix(id, ProjectsRootPrefix)
	default:
		return id
	}
}

func SlugifyTitle(title string) string {
	title = strings.TrimSpace(strings.ToLower(title))
	if title == "" {
		return ""
	}

	var builder strings.Builder
	lastSeparator := false
	for _, r := range title {
		switch {
		case r == '/' || r == '\\':
			continue
		case r == ' ' || r == '-' || r == '_':
			if builder.Len() == 0 || lastSeparator {
				continue
			}
			builder.WriteRune('_')
			lastSeparator = true
		case isSlugRune(r):
			builder.WriteRune(r)
			lastSeparator = false
		default:
			if builder.Len() == 0 || lastSeparator {
				continue
			}
			builder.WriteRune('_')
			lastSeparator = true
		}
	}

	slug := strings.Trim(builder.String(), "_")
	slug = strings.ReplaceAll(slug, "__", "_")
	return slug
}

func isSlugRune(r rune) bool {
	return r >= '0' && r <= '9' ||
		r >= 'a' && r <= 'z' ||
		r >= 'а' && r <= 'я' ||
		r == 'ё'
}
