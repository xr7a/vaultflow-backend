package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"vaultflow-backend/internal/couch"
	"vaultflow-backend/internal/domain"
	"vaultflow-backend/internal/vault"
)

func (s *Service) loadManagedProjectsAndTasks(ctx context.Context) ([]domain.Project, []domain.Task, error) {
	notes, err := s.store.ListNotes(ctx, domain.ManagedProjectsPrefix)
	if err != nil {
		return nil, nil, err
	}

	projects := make([]domain.Project, 0)
	tasks := make([]domain.Task, 0)
	for _, note := range notes {
		project, projectErr := parseManagedProject(note)
		switch {
		case projectErr == nil:
			projects = append(projects, project)
			continue
		case errors.Is(projectErr, errSkipManagedDoc):
		default:
			return nil, nil, projectErr
		}

		task, taskErr := parseManagedTask(note)
		switch {
		case taskErr == nil:
			tasks = append(tasks, task)
		case errors.Is(taskErr, errSkipManagedDoc):
		default:
			return nil, nil, taskErr
		}
	}
	return projects, tasks, nil
}

func (s *Service) getManagedProjectByUUID(ctx context.Context, projectUUID string) (domain.Project, error) {
	note, err := s.store.GetNote(ctx, domain.ManagedProjectNoteID(projectUUID))
	if err != nil {
		if errors.Is(err, couch.ErrNotFound) {
			return domain.Project{}, fmt.Errorf("%w: project %s", ErrNotFound, projectUUID)
		}
		return domain.Project{}, err
	}
	project, err := parseManagedProject(note)
	if err != nil {
		if errors.Is(err, errSkipManagedDoc) {
			return domain.Project{}, fmt.Errorf("%w: project %s", ErrNotFound, projectUUID)
		}
		return domain.Project{}, err
	}
	return project, nil
}

func (s *Service) findManagedTaskByUUID(ctx context.Context, taskUUID string) (vault.StoredNote, domain.Task, error) {
	_, tasks, err := s.loadManagedProjectsAndTasks(ctx)
	if err != nil {
		return vault.StoredNote{}, domain.Task{}, err
	}

	noteID := ""
	for _, task := range tasks {
		if task.UUID == taskUUID {
			noteID = task.ID
			break
		}
	}
	if noteID == "" {
		return vault.StoredNote{}, domain.Task{}, fmt.Errorf("%w: task %s", ErrNotFound, taskUUID)
	}

	note, err := s.store.GetNote(ctx, noteID)
	if err != nil {
		if errors.Is(err, couch.ErrNotFound) {
			return vault.StoredNote{}, domain.Task{}, fmt.Errorf("%w: task %s", ErrNotFound, taskUUID)
		}
		return vault.StoredNote{}, domain.Task{}, err
	}
	task, err := parseManagedTask(note)
	if err != nil {
		return vault.StoredNote{}, domain.Task{}, err
	}
	return note, task, nil
}

func (s *Service) moveTask(ctx context.Context, currentNote vault.StoredNote, currentTask domain.Task, patch domain.TaskPatch, targetProjectUUID string) (domain.Task, error) {
	taskUUID := currentTask.UUID
	targetID := domain.ManagedTaskNoteID(targetProjectUUID, taskUUID)

	note, err := s.store.GetNote(ctx, currentNote.ID)
	if err != nil {
		if errors.Is(err, couch.ErrNotFound) {
			return domain.Task{}, fmt.Errorf("%w: task %s", ErrNotFound, taskUUID)
		}
		return domain.Task{}, err
	}

	doc, err := vault.ParseMarkdown(note.Content)
	if err != nil {
		return domain.Task{}, err
	}
	applyTaskPatch(&doc, taskUUID, targetProjectUUID, patch)

	rendered, err := doc.Render()
	if err != nil {
		return domain.Task{}, err
	}

	saved, err := s.store.SaveNote(ctx, newManagedStoredNote(targetID, rendered, note.Raw))
	if err != nil {
		return domain.Task{}, err
	}
	if err := s.store.DeleteNote(ctx, currentNote.ID, note.Rev); err != nil {
		return domain.Task{}, err
	}

	return parseManagedTask(saved)
}

func (s *Service) resolveEnrichmentTargets(ctx context.Context, req domain.EnrichRequest) ([]vault.StoredNote, []domain.EnrichFailure, error) {
	if req.ID != "" {
		note, err := s.findManagedInboxNote(ctx, req.ID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil, []domain.EnrichFailure{{ID: req.ID, Error: "note not found"}}, nil
			}
			return nil, nil, err
		}
		return []vault.StoredNote{note}, nil, nil
	}

	notes, err := s.store.ListNotes(ctx, domain.ManagedInboxPrefix)
	if err != nil {
		return nil, nil, err
	}

	targets := make([]vault.StoredNote, 0, len(notes))
	for _, note := range notes {
		doc, err := vault.ParseMarkdown(note.Content)
		if err != nil {
			return nil, nil, err
		}
		if !isManagedOwned(note.ID, doc.Metadata, domain.ManagedTypeInbox) {
			continue
		}
		if hasEnrichment(doc.Metadata) {
			continue
		}
		targets = append(targets, note)
	}
	return targets, nil, nil
}

func (s *Service) findManagedInboxNote(ctx context.Context, identifier string) (vault.StoredNote, error) {
	notes, err := s.store.ListNotes(ctx, domain.ManagedInboxPrefix)
	if err != nil {
		return vault.StoredNote{}, err
	}

	normalized := normalizeNoteIdentifier(identifier)
	for _, note := range notes {
		doc, err := vault.ParseMarkdown(note.Content)
		if err != nil {
			return vault.StoredNote{}, err
		}
		if !isManagedOwned(note.ID, doc.Metadata, domain.ManagedTypeInbox) {
			continue
		}
		if normalizeNoteIdentifier(note.ID) == normalized {
			return note, nil
		}
		if normalizeNoteIdentifier(vault.StringValue(note.Raw["path"])) == normalized {
			return note, nil
		}
	}

	return vault.StoredNote{}, fmt.Errorf("%w: inbox note %s", ErrNotFound, identifier)
}

func (s *Service) ensureUniqueInboxID(ctx context.Context, slug string) (string, error) {
	base := slug
	for attempt := 0; attempt < 100; attempt++ {
		candidate := base
		if attempt > 0 {
			candidate = fmt.Sprintf("%s_%d", base, attempt+1)
		}
		id := domain.ManagedInboxNoteID(candidate)
		_, err := s.store.GetNote(ctx, id)
		switch {
		case errors.Is(err, couch.ErrNotFound):
			return id, nil
		case err == nil:
			continue
		default:
			return "", err
		}
	}
	return "", fmt.Errorf("unable to allocate unique inbox note id for slug %q", slug)
}

func (s *Service) updateNoteWithRetry(ctx context.Context, id string, mutate func(*vault.Document) error) (vault.StoredNote, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		note, err := s.store.GetNote(ctx, id)
		if err != nil {
			if errors.Is(err, couch.ErrNotFound) {
				return vault.StoredNote{}, fmt.Errorf("%w: note %s", ErrNotFound, id)
			}
			return vault.StoredNote{}, err
		}

		doc, err := vault.ParseMarkdown(note.Content)
		if err != nil {
			return vault.StoredNote{}, err
		}
		if err := mutate(&doc); err != nil {
			return vault.StoredNote{}, err
		}

		rendered, err := doc.Render()
		if err != nil {
			return vault.StoredNote{}, err
		}
		note.Content = rendered

		saved, err := s.store.SaveNote(ctx, note)
		if err == nil {
			return saved, nil
		}
		if !errors.Is(err, couch.ErrConflict) {
			return vault.StoredNote{}, err
		}
		lastErr = err
	}

	return vault.StoredNote{}, fmt.Errorf("%w: %v", couch.ErrConflict, lastErr)
}

func parseManagedProject(note vault.StoredNote) (domain.Project, error) {
	doc, err := vault.ParseMarkdown(note.Content)
	if err != nil {
		return domain.Project{}, err
	}
	if !isManagedOwned(note.ID, doc.Metadata, domain.ManagedTypeProject) {
		return domain.Project{}, errSkipManagedDoc
	}

	projectUUID := normalizeUUID(vault.StringValue(doc.Metadata[domain.ManagedProjectUUIDKey]))
	if projectUUID == "" {
		return domain.Project{}, fmt.Errorf("managed project %s is missing vf_uuid", note.ID)
	}
	if note.ID != domain.ManagedProjectNoteID(projectUUID) {
		return domain.Project{}, errSkipManagedDoc
	}

	title := strings.TrimSpace(vault.StringValue(doc.Metadata[domain.ManagedTitleKey]))
	if title == "" {
		title = projectUUID
	}
	status := normalizeStatusOrDefault(vault.StringValue(doc.Metadata[domain.ManagedProjectStatusKey]))
	if !isValidStatus(status) {
		return domain.Project{}, fmt.Errorf("managed project %s has invalid vf_status %q", note.ID, status)
	}

	var summary *string
	if value := strings.TrimSpace(vault.StringValue(doc.Metadata[domain.ManagedAISummaryKey])); value != "" {
		summary = &value
	}

	return domain.Project{
		ID:          note.ID,
		UUID:        projectUUID,
		Title:       title,
		Body:        doc.Body,
		Status:      status,
		VFTags:      domain.NormalizeTags(vault.StringSlice(doc.Metadata[domain.ManagedTagsKey])),
		VFAISummary: summary,
		VFCreatedAt: vault.TimeValue(doc.Metadata[domain.ManagedCreatedAtKey]),
		Mtime:       note.Mtime,
	}, nil
}

func parseManagedTask(note vault.StoredNote) (domain.Task, error) {
	doc, err := vault.ParseMarkdown(note.Content)
	if err != nil {
		return domain.Task{}, err
	}
	if !isManagedOwned(note.ID, doc.Metadata, domain.ManagedTypeTask) {
		return domain.Task{}, errSkipManagedDoc
	}

	taskUUID := normalizeUUID(vault.StringValue(doc.Metadata[domain.ManagedProjectUUIDKey]))
	projectUUID := normalizeUUID(vault.StringValue(doc.Metadata[domain.ManagedTaskProjectKey]))
	if taskUUID == "" || projectUUID == "" {
		return domain.Task{}, fmt.Errorf("managed task %s is missing vf_uuid or vf_project_uuid", note.ID)
	}
	if note.ID != domain.ManagedTaskNoteID(projectUUID, taskUUID) {
		return domain.Task{}, errSkipManagedDoc
	}

	title := strings.TrimSpace(vault.StringValue(doc.Metadata[domain.ManagedTitleKey]))
	if title == "" {
		title = taskUUID
	}
	status := normalizeStatusOrDefault(vault.StringValue(doc.Metadata[domain.ManagedProjectStatusKey]))
	if !isValidStatus(status) {
		return domain.Task{}, fmt.Errorf("managed task %s has invalid vf_status %q", note.ID, status)
	}

	var source *string
	if value := strings.TrimSpace(vault.StringValue(doc.Metadata[domain.ManagedSourceKey])); value != "" {
		source = &value
	}

	return domain.Task{
		ID:            note.ID,
		UUID:          taskUUID,
		ProjectUUID:   projectUUID,
		Title:         title,
		Body:          doc.Body,
		Status:        status,
		VFTags:        domain.NormalizeTags(vault.StringSlice(doc.Metadata[domain.ManagedTagsKey])),
		VFCreatedAt:   vault.TimeValue(doc.Metadata[domain.ManagedCreatedAtKey]),
		SourceInboxID: source,
		Mtime:         note.Mtime,
	}, nil
}

func parseManagedInbox(note vault.StoredNote) (domain.InboxNote, error) {
	doc, err := vault.ParseMarkdown(note.Content)
	if err != nil {
		return domain.InboxNote{}, err
	}
	if !isManagedOwned(note.ID, doc.Metadata, domain.ManagedTypeInbox) {
		return domain.InboxNote{}, errSkipManagedDoc
	}

	title := strings.TrimSpace(vault.StringValue(doc.Metadata[domain.ManagedTitleKey]))
	if title == "" {
		title = vault.TitleFromPath(note.ID)
	}

	var aiSummary *string
	if value := strings.TrimSpace(vault.StringValue(firstMetadataValue(doc.Metadata, domain.ManagedAISummaryKey, "ai_summary"))); value != "" {
		aiSummary = &value
	}

	var enrichedAt *time.Time
	if value := vault.TimeValue(firstMetadataValue(doc.Metadata, domain.ManagedEnrichedAtKey, "enriched_at")); value != nil {
		enrichedAt = value
	}

	return domain.InboxNote{
		ID:           note.ID,
		Title:        title,
		Body:         doc.Body,
		VFAISummary:  aiSummary,
		VFTags:       domain.NormalizeTags(vault.StringSlice(firstMetadataValue(doc.Metadata, domain.ManagedTagsKey, "tags"))),
		VFEnrichedAt: enrichedAt,
		Links:        vault.ExtractLinks(doc.Body),
		Mtime:        note.Mtime,
	}, nil
}
