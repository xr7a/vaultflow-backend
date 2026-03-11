package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"vaultflow-backend/internal/ai"
	"vaultflow-backend/internal/domain"
	"vaultflow-backend/internal/vault"

	"golang.org/x/sync/errgroup"
)

var (
	ErrInvalidInput   = errors.New("invalid input")
	ErrNotFound       = errors.New("not found")
	ErrUnavailable    = errors.New("unavailable")
	errSkipManagedDoc = errors.New("skip managed document")
)

var validStatuses = map[string]struct{}{
	"seed":      {},
	"active":    {},
	"waiting":   {},
	"done":      {},
	"cancelled": {},
}

type NoteStore interface {
	Ping(ctx context.Context) error
	ListNotes(ctx context.Context, prefix string) ([]vault.StoredNote, error)
	GetNote(ctx context.Context, id string) (vault.StoredNote, error)
	SaveNote(ctx context.Context, note vault.StoredNote) (vault.StoredNote, error)
	DeleteNote(ctx context.Context, id, rev string) error
}

type AIClient interface {
	EnrichInboxNote(ctx context.Context, body string) (domain.Enrichment, error)
	SuggestStart(ctx context.Context, timeMinutes, energy int, projects []domain.Project) (domain.StartDecision, error)
}

type Service struct {
	store             NoteStore
	ai                AIClient
	logger            *slog.Logger
	enrichConcurrency int
}

func New(store NoteStore, aiClient AIClient, logger *slog.Logger, enrichConcurrency int) *Service {
	if enrichConcurrency <= 0 {
		enrichConcurrency = 5
	}
	return &Service{
		store:             store,
		ai:                aiClient,
		logger:            logger,
		enrichConcurrency: enrichConcurrency,
	}
}

func (s *Service) Ready(ctx context.Context) error {
	if err := s.store.Ping(ctx); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return nil
}

func (s *Service) ListProjects(ctx context.Context, status string) ([]domain.Project, error) {
	if status != "" && !isValidStatus(status) {
		return nil, fmt.Errorf("%w: invalid status %q", ErrInvalidInput, status)
	}

	projects, tasks, err := s.loadManagedProjectsAndTasks(ctx)
	if err != nil {
		return nil, err
	}

	counts := make(map[string]struct {
		open  int
		total int
	}, len(projects))
	for _, task := range tasks {
		entry := counts[task.ProjectUUID]
		entry.total++
		if !isClosedStatus(task.Status) {
			entry.open++
		}
		counts[task.ProjectUUID] = entry
	}

	filtered := make([]domain.Project, 0, len(projects))
	for _, project := range projects {
		if status != "" && project.Status != status {
			continue
		}
		if entry, ok := counts[project.UUID]; ok {
			project.OpenTaskCount = entry.open
			project.TotalTaskCount = entry.total
		}
		filtered = append(filtered, project)
	}

	sort.Slice(filtered, func(i, j int) bool {
		leftDate := mustParseTime(filtered[i].VFCreatedAt)
		rightDate := mustParseTime(filtered[j].VFCreatedAt)
		if !leftDate.Equal(rightDate) {
			return leftDate.After(rightDate)
		}
		return strings.ToLower(filtered[i].Title) < strings.ToLower(filtered[j].Title)
	})

	return filtered, nil
}

func (s *Service) CreateProject(ctx context.Context, req domain.ProjectCreateRequest) (domain.Project, error) {
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return domain.Project{}, fmt.Errorf("%w: title is required", ErrInvalidInput)
	}

	status := normalizeStatusOrDefault(req.Status)
	if !isValidStatus(status) {
		return domain.Project{}, fmt.Errorf("%w: invalid status %q", ErrInvalidInput, status)
	}

	now := time.Now().UTC()
	projectUUID := domain.NewManagedUUID()
	doc := vault.Document{
		Metadata: map[string]any{
			domain.ManagedFlagKey:          true,
			domain.ManagedTypeKey:          domain.ManagedTypeProject,
			domain.ManagedTitleKey:         title,
			domain.ManagedProjectUUIDKey:   projectUUID,
			domain.ManagedProjectStatusKey: status,
			domain.ManagedTagsKey:          domain.NormalizeTags(req.VFTags),
			domain.ManagedCreatedAtKey:     now.Format(time.RFC3339),
		},
		Body:           req.Body,
		HasFrontmatter: true,
	}
	if summary := strings.TrimSpace(req.VFAISummary); summary != "" {
		doc.Metadata[domain.ManagedAISummaryKey] = summary
	}

	rendered, err := doc.Render()
	if err != nil {
		return domain.Project{}, err
	}

	id := domain.ManagedProjectNoteID(projectUUID)
	saved, err := s.store.SaveNote(ctx, newManagedStoredNote(id, rendered, nil))
	if err != nil {
		return domain.Project{}, err
	}

	return parseManagedProject(saved)
}

func (s *Service) UpdateProject(ctx context.Context, uuid string, patch domain.ProjectPatch) (domain.Project, error) {
	projectUUID := normalizeUUID(uuid)
	if projectUUID == "" {
		return domain.Project{}, fmt.Errorf("%w: project uuid is required", ErrInvalidInput)
	}
	if err := validateProjectPatch(patch); err != nil {
		return domain.Project{}, err
	}

	id := domain.ManagedProjectNoteID(projectUUID)
	updated, err := s.updateNoteWithRetry(ctx, id, func(doc *vault.Document) error {
		ensureManagedMetadata(doc, domain.ManagedTypeProject)
		doc.Metadata[domain.ManagedProjectUUIDKey] = projectUUID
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
		if patch.VFAISummary != nil {
			value := strings.TrimSpace(*patch.VFAISummary)
			if value == "" {
				delete(doc.Metadata, domain.ManagedAISummaryKey)
			} else {
				doc.Metadata[domain.ManagedAISummaryKey] = value
			}
		}
		return nil
	})
	if err != nil {
		return domain.Project{}, err
	}

	project, err := parseManagedProject(updated)
	if err != nil {
		return domain.Project{}, err
	}
	tasks, err := s.ListTasks(ctx, domain.TaskListFilter{ProjectUUID: project.UUID})
	if err != nil {
		return domain.Project{}, err
	}
	project.TotalTaskCount = len(tasks)
	for _, task := range tasks {
		if !isClosedStatus(task.Status) {
			project.OpenTaskCount++
		}
	}
	return project, nil
}

func (s *Service) ListTasks(ctx context.Context, filter domain.TaskListFilter) ([]domain.Task, error) {
	if filter.Status != "" && !isValidStatus(filter.Status) {
		return nil, fmt.Errorf("%w: invalid status %q", ErrInvalidInput, filter.Status)
	}
	if filter.ProjectUUID != "" {
		filter.ProjectUUID = normalizeUUID(filter.ProjectUUID)
		if filter.ProjectUUID == "" {
			return nil, fmt.Errorf("%w: project_uuid is invalid", ErrInvalidInput)
		}
	}

	_, tasks, err := s.loadManagedProjectsAndTasks(ctx)
	if err != nil {
		return nil, err
	}

	filtered := make([]domain.Task, 0, len(tasks))
	for _, task := range tasks {
		if filter.ProjectUUID != "" && task.ProjectUUID != filter.ProjectUUID {
			continue
		}
		if filter.Status != "" && task.Status != filter.Status {
			continue
		}
		filtered = append(filtered, task)
	}

	sort.Slice(filtered, func(i, j int) bool {
		leftDate := mustParseTime(filtered[i].VFCreatedAt)
		rightDate := mustParseTime(filtered[j].VFCreatedAt)
		if !leftDate.Equal(rightDate) {
			return leftDate.After(rightDate)
		}
		return strings.ToLower(filtered[i].Title) < strings.ToLower(filtered[j].Title)
	})
	return filtered, nil
}

func (s *Service) CreateTask(ctx context.Context, req domain.TaskCreateRequest) (domain.Task, error) {
	projectUUID := normalizeUUID(req.ProjectUUID)
	if projectUUID == "" {
		return domain.Task{}, fmt.Errorf("%w: project_uuid is required", ErrInvalidInput)
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return domain.Task{}, fmt.Errorf("%w: title is required", ErrInvalidInput)
	}

	status := normalizeStatusOrDefault(req.Status)
	if !isValidStatus(status) {
		return domain.Task{}, fmt.Errorf("%w: invalid status %q", ErrInvalidInput, status)
	}
	if _, err := s.getManagedProjectByUUID(ctx, projectUUID); err != nil {
		return domain.Task{}, err
	}
	if req.SourceInboxID != "" && !isManagedInboxIdentifier(req.SourceInboxID) {
		return domain.Task{}, fmt.Errorf("%w: source_inbox_id must be under %s", ErrInvalidInput, domain.ManagedInboxPrefix)
	}

	now := time.Now().UTC()
	taskUUID := domain.NewManagedUUID()
	doc := vault.Document{
		Metadata: map[string]any{
			domain.ManagedFlagKey:          true,
			domain.ManagedTypeKey:          domain.ManagedTypeTask,
			domain.ManagedTitleKey:         title,
			domain.ManagedProjectUUIDKey:   taskUUID,
			domain.ManagedTaskProjectKey:   projectUUID,
			domain.ManagedProjectStatusKey: status,
			domain.ManagedTagsKey:          domain.NormalizeTags(req.VFTags),
			domain.ManagedCreatedAtKey:     now.Format(time.RFC3339),
		},
		Body:           req.Body,
		HasFrontmatter: true,
	}
	if source := strings.TrimSpace(req.SourceInboxID); source != "" {
		doc.Metadata[domain.ManagedSourceKey] = source
	}

	rendered, err := doc.Render()
	if err != nil {
		return domain.Task{}, err
	}

	id := domain.ManagedTaskNoteID(projectUUID, taskUUID)
	saved, err := s.store.SaveNote(ctx, newManagedStoredNote(id, rendered, nil))
	if err != nil {
		return domain.Task{}, err
	}

	return parseManagedTask(saved)
}

func (s *Service) UpdateTask(ctx context.Context, uuid string, patch domain.TaskPatch) (domain.Task, error) {
	taskUUID := normalizeUUID(uuid)
	if taskUUID == "" {
		return domain.Task{}, fmt.Errorf("%w: task uuid is required", ErrInvalidInput)
	}
	if err := validateTaskPatch(patch); err != nil {
		return domain.Task{}, err
	}

	currentNote, currentTask, err := s.findManagedTaskByUUID(ctx, taskUUID)
	if err != nil {
		return domain.Task{}, err
	}

	targetProjectUUID := currentTask.ProjectUUID
	if patch.ProjectUUID != nil {
		targetProjectUUID = normalizeUUID(*patch.ProjectUUID)
		if targetProjectUUID == "" {
			return domain.Task{}, fmt.Errorf("%w: project_uuid is invalid", ErrInvalidInput)
		}
		if _, err := s.getManagedProjectByUUID(ctx, targetProjectUUID); err != nil {
			return domain.Task{}, err
		}
	}

	if targetProjectUUID == currentTask.ProjectUUID {
		updated, err := s.updateNoteWithRetry(ctx, currentNote.ID, func(doc *vault.Document) error {
			applyTaskPatch(doc, currentTask.UUID, targetProjectUUID, patch)
			return nil
		})
		if err != nil {
			return domain.Task{}, err
		}
		return parseManagedTask(updated)
	}

	return s.moveTask(ctx, currentNote, currentTask, patch, targetProjectUUID)
}

func (s *Service) ListInboxNotes(ctx context.Context) ([]domain.InboxNote, error) {
	notes, err := s.store.ListNotes(ctx, domain.ManagedInboxPrefix)
	if err != nil {
		return nil, err
	}

	inbox := make([]domain.InboxNote, 0, len(notes))
	for _, note := range notes {
		item, err := parseManagedInbox(note)
		if err != nil {
			if errors.Is(err, errSkipManagedDoc) {
				continue
			}
			return nil, err
		}
		inbox = append(inbox, item)
	}

	sort.Slice(inbox, func(i, j int) bool {
		if inbox[i].Mtime != inbox[j].Mtime {
			return inbox[i].Mtime > inbox[j].Mtime
		}
		return inbox[i].ID < inbox[j].ID
	})

	return inbox, nil
}

func (s *Service) CreateInboxNote(ctx context.Context, req domain.InboxCreateRequest) (domain.InboxNote, error) {
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return domain.InboxNote{}, fmt.Errorf("%w: title is required", ErrInvalidInput)
	}

	slug := domain.SlugifyTitle(title)
	if slug == "" {
		slug = domain.NewManagedUUID()
	}

	id, err := s.ensureUniqueInboxID(ctx, slug)
	if err != nil {
		return domain.InboxNote{}, err
	}

	doc := vault.Document{
		Metadata: map[string]any{
			domain.ManagedFlagKey:  true,
			domain.ManagedTypeKey:  domain.ManagedTypeInbox,
			domain.ManagedTitleKey: title,
		},
		Body:           req.Body,
		HasFrontmatter: true,
	}

	rendered, err := doc.Render()
	if err != nil {
		return domain.InboxNote{}, err
	}

	saved, err := s.store.SaveNote(ctx, newManagedStoredNote(id, rendered, nil))
	if err != nil {
		return domain.InboxNote{}, err
	}
	return parseManagedInbox(saved)
}

func (s *Service) EnrichInbox(ctx context.Context, req domain.EnrichRequest) (domain.EnrichBatchResult, error) {
	if strings.TrimSpace(req.ID) == "" && !req.All {
		return domain.EnrichBatchResult{}, fmt.Errorf("%w: either id or all=true is required", ErrInvalidInput)
	}
	if strings.TrimSpace(req.ID) != "" && req.All {
		return domain.EnrichBatchResult{}, fmt.Errorf("%w: id and all=true are mutually exclusive", ErrInvalidInput)
	}

	targets, initialFailures, err := s.resolveEnrichmentTargets(ctx, req)
	if err != nil {
		return domain.EnrichBatchResult{}, err
	}

	result := domain.EnrichBatchResult{
		Processed: make([]domain.InboxNote, 0, len(targets)),
		Failed:    initialFailures,
	}
	if len(targets) == 0 {
		sort.Slice(result.Failed, func(i, j int) bool { return result.Failed[i].ID < result.Failed[j].ID })
		return result, nil
	}

	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(s.enrichConcurrency)

	var mu sync.Mutex
	for _, note := range targets {
		note := note
		group.Go(func() error {
			parsed, err := parseManagedInbox(note)
			if err != nil {
				mu.Lock()
				result.Failed = append(result.Failed, domain.EnrichFailure{ID: note.ID, Error: err.Error()})
				mu.Unlock()
				return nil
			}

			enrichment, err := s.ai.EnrichInboxNote(groupCtx, parsed.Body)
			if err != nil {
				s.logger.ErrorContext(groupCtx, "enrich inbox note failed", "id", note.ID, "error", err)
				mu.Lock()
				result.Failed = append(result.Failed, domain.EnrichFailure{ID: note.ID, Error: err.Error()})
				mu.Unlock()
				return nil
			}

			updated, err := s.updateNoteWithRetry(groupCtx, note.ID, func(doc *vault.Document) error {
				ensureManagedMetadata(doc, domain.ManagedTypeInbox)
				doc.Metadata[domain.ManagedAISummaryKey] = enrichment.AISummary
				doc.Metadata[domain.ManagedTagsKey] = domain.NormalizeTags(enrichment.Tags)
				doc.Metadata[domain.ManagedEnrichedAtKey] = time.Now().UTC().Format(time.RFC3339)
				return nil
			})
			if err != nil {
				s.logger.ErrorContext(groupCtx, "save enriched note failed", "id", note.ID, "error", err)
				mu.Lock()
				result.Failed = append(result.Failed, domain.EnrichFailure{ID: note.ID, Error: err.Error()})
				mu.Unlock()
				return nil
			}

			item, err := parseManagedInbox(updated)
			if err != nil {
				mu.Lock()
				result.Failed = append(result.Failed, domain.EnrichFailure{ID: note.ID, Error: err.Error()})
				mu.Unlock()
				return nil
			}

			mu.Lock()
			result.Processed = append(result.Processed, item)
			mu.Unlock()
			return nil
		})
	}

	if err := group.Wait(); err != nil {
		return domain.EnrichBatchResult{}, err
	}

	sort.Slice(result.Processed, func(i, j int) bool { return result.Processed[i].ID < result.Processed[j].ID })
	sort.Slice(result.Failed, func(i, j int) bool { return result.Failed[i].ID < result.Failed[j].ID })

	return result, nil
}

func (s *Service) SuggestStart(ctx context.Context, timeMinutes, energy int) (domain.StartSuggestion, error) {
	if timeMinutes <= 0 {
		return domain.StartSuggestion{}, fmt.Errorf("%w: time must be positive", ErrInvalidInput)
	}
	if energy < 1 || energy > 3 {
		return domain.StartSuggestion{}, fmt.Errorf("%w: energy must be between 1 and 3", ErrInvalidInput)
	}

	projects, err := s.ListProjects(ctx, "")
	if err != nil {
		return domain.StartSuggestion{}, err
	}

	candidates := make([]domain.Project, 0, len(projects))
	for _, project := range projects {
		if isClosedStatus(project.Status) {
			continue
		}
		candidates = append(candidates, project)
	}
	if len(candidates) == 0 {
		return domain.StartSuggestion{}, fmt.Errorf("%w: no active projects available", ErrNotFound)
	}

	decision, err := s.ai.SuggestStart(ctx, timeMinutes, energy, candidates)
	if err != nil {
		if errors.Is(err, ai.ErrUnavailable) {
			return domain.StartSuggestion{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		return domain.StartSuggestion{}, err
	}

	for _, project := range candidates {
		if project.UUID == decision.ProjectUUID {
			return domain.StartSuggestion{
				Project:         project,
				Reasoning:       decision.Reasoning,
				SuggestedAction: decision.SuggestedAction,
			}, nil
		}
	}

	return domain.StartSuggestion{}, fmt.Errorf("llm returned unknown project uuid %q", decision.ProjectUUID)
}
