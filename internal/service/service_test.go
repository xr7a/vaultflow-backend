package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"testing"

	"vaultflow-backend/internal/ai"
	"vaultflow-backend/internal/couch"
	"vaultflow-backend/internal/domain"
	"vaultflow-backend/internal/vault"
)

type fakeStore struct {
	mu       sync.Mutex
	pingErr  error
	notes    map[string]vault.StoredNote
	saveErrs map[string][]error
	rev      int
}

func (f *fakeStore) Ping(context.Context) error {
	return f.pingErr
}

func (f *fakeStore) ListNotes(_ context.Context, prefix string) ([]vault.StoredNote, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	ids := make([]string, 0)
	for id := range f.notes {
		if strings.HasPrefix(id, prefix) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)

	notes := make([]vault.StoredNote, 0, len(ids))
	for _, id := range ids {
		notes = append(notes, f.notes[id])
	}
	return notes, nil
}

func (f *fakeStore) GetNote(_ context.Context, id string) (vault.StoredNote, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	note, ok := f.notes[id]
	if !ok {
		return vault.StoredNote{}, couch.ErrNotFound
	}
	return note, nil
}

func (f *fakeStore) SaveNote(_ context.Context, note vault.StoredNote) (vault.StoredNote, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if seq := f.saveErrs[note.ID]; len(seq) > 0 {
		err := seq[0]
		f.saveErrs[note.ID] = seq[1:]
		if err != nil {
			return vault.StoredNote{}, err
		}
	}

	f.rev++
	if note.Raw == nil {
		note.Raw = map[string]any{}
	}
	note.Rev = fmt.Sprintf("%d-test", f.rev)
	note.Mtime = int64(f.rev)
	note.Raw["_id"] = note.ID
	note.Raw["_rev"] = note.Rev
	note.Raw["mtime"] = note.Mtime
	f.notes[note.ID] = note
	return note, nil
}

func (f *fakeStore) DeleteNote(_ context.Context, id, rev string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	note, ok := f.notes[id]
	if !ok {
		return couch.ErrNotFound
	}
	if note.Rev != rev {
		return couch.ErrConflict
	}
	delete(f.notes, id)
	return nil
}

type fakeAI struct {
	enrich func(ctx context.Context, body string) (domain.Enrichment, error)
	start  func(ctx context.Context, timeMinutes, energy int, projects []domain.Project) (domain.StartDecision, error)
}

func (f fakeAI) EnrichInboxNote(ctx context.Context, body string) (domain.Enrichment, error) {
	return f.enrich(ctx, body)
}

func (f fakeAI) SuggestStart(ctx context.Context, timeMinutes, energy int, projects []domain.Project) (domain.StartDecision, error) {
	return f.start(ctx, timeMinutes, energy, projects)
}

func TestListProjectsFiltersAndSortsManagedOnly(t *testing.T) {
	store := &fakeStore{notes: map[string]vault.StoredNote{
		domain.ManagedProjectNoteID("p2"):    managedNote(domain.ManagedProjectNoteID("p2"), "---\nvf_managed: true\nvf_type: project\ntitle: Beta\nvf_uuid: p2\nvf_status: active\nvf_created_at: 2026-03-08T00:00:00Z\n---\nSecond"),
		domain.ManagedProjectNoteID("p1"):    managedNote(domain.ManagedProjectNoteID("p1"), "---\nvf_managed: true\nvf_type: project\ntitle: Alpha\nvf_uuid: p1\nvf_status: active\nvf_created_at: 2026-03-09T00:00:00Z\n---\nFirst"),
		domain.ManagedProjectNoteID("p3"):    managedNote(domain.ManagedProjectNoteID("p3"), "---\nvf_managed: true\nvf_type: project\ntitle: Done\nvf_uuid: p3\nvf_status: done\nvf_created_at: 2026-03-07T00:00:00Z\n---\nThird"),
		domain.ManagedTaskNoteID("p1", "t1"): managedNote(domain.ManagedTaskNoteID("p1", "t1"), "---\nvf_managed: true\nvf_type: task\ntitle: T1\nvf_uuid: t1\nvf_project_uuid: p1\nvf_status: active\nvf_created_at: 2026-03-09T01:00:00Z\n---\nTask"),
		"10_projects/legacy.md":              managedNote("10_projects/legacy.md", "---\nuuid: legacy\nstatus: active\n---\nLegacy"),
	}}
	svc := newTestService(store, fakeAI{})

	projects, err := svc.ListProjects(context.Background(), "active")
	if err != nil {
		t.Fatalf("ListProjects() error = %v", err)
	}
	if len(projects) != 2 {
		t.Fatalf("expected 2 projects, got %d", len(projects))
	}
	if projects[0].UUID != "p1" || projects[1].UUID != "p2" {
		t.Fatalf("unexpected order: %#v", projects)
	}
	if projects[0].OpenTaskCount != 1 || projects[0].TotalTaskCount != 1 {
		t.Fatalf("expected task counts on p1, got %+v", projects[0])
	}
}

func TestCreateProjectCreatesManagedPathAndFields(t *testing.T) {
	store := &fakeStore{notes: map[string]vault.StoredNote{}}
	svc := newTestService(store, fakeAI{})

	project, err := svc.CreateProject(context.Background(), domain.ProjectCreateRequest{
		Title:  "Project One",
		Body:   "Body",
		Status: "active",
		VFTags: []string{"AI Assistant", "Roadmap"},
	})
	if err != nil {
		t.Fatalf("CreateProject() error = %v", err)
	}
	if !strings.HasPrefix(project.ID, domain.ManagedProjectsPrefix) || !strings.HasSuffix(project.ID, "/project.md") {
		t.Fatalf("unexpected project id %q", project.ID)
	}
	if project.Title != "Project One" || project.Status != "active" {
		t.Fatalf("unexpected project %+v", project)
	}
	if len(project.VFTags) != 2 || project.VFTags[0] != "ai-assistant" {
		t.Fatalf("unexpected tags %#v", project.VFTags)
	}
}

func TestUpdateProjectRetriesConflictAndPreservesUnknownFrontmatter(t *testing.T) {
	store := &fakeStore{
		notes: map[string]vault.StoredNote{
			domain.ManagedProjectNoteID("p1"): managedNote(domain.ManagedProjectNoteID("p1"), "---\nvf_managed: true\nvf_type: project\ntitle: Alpha\nvf_uuid: p1\nvf_status: seed\ncustom: keep\n---\nBody"),
		},
		saveErrs: map[string][]error{
			domain.ManagedProjectNoteID("p1"): {couch.ErrConflict},
		},
	}
	svc := newTestService(store, fakeAI{})

	status := "active"
	project, err := svc.UpdateProject(context.Background(), "p1", domain.ProjectPatch{Status: &status})
	if err != nil {
		t.Fatalf("UpdateProject() error = %v", err)
	}
	if project.Status != "active" {
		t.Fatalf("expected updated status, got %q", project.Status)
	}

	saved := store.notes[domain.ManagedProjectNoteID("p1")]
	doc, err := vault.ParseMarkdown(saved.Content)
	if err != nil {
		t.Fatalf("ParseMarkdown(saved) error = %v", err)
	}
	if got := vault.StringValue(doc.Metadata["custom"]); got != "keep" {
		t.Fatalf("expected custom field to survive, got %q", got)
	}
}

func TestListTasksFiltersByProjectAndStatus(t *testing.T) {
	store := &fakeStore{notes: map[string]vault.StoredNote{
		domain.ManagedProjectNoteID("p1"):    managedNote(domain.ManagedProjectNoteID("p1"), "---\nvf_managed: true\nvf_type: project\ntitle: P1\nvf_uuid: p1\nvf_status: active\nvf_created_at: 2026-03-09T00:00:00Z\n---\n"),
		domain.ManagedTaskNoteID("p1", "t1"): managedNote(domain.ManagedTaskNoteID("p1", "t1"), "---\nvf_managed: true\nvf_type: task\ntitle: One\nvf_uuid: t1\nvf_project_uuid: p1\nvf_status: active\nvf_created_at: 2026-03-09T01:00:00Z\n---\nTask"),
		domain.ManagedTaskNoteID("p1", "t2"): managedNote(domain.ManagedTaskNoteID("p1", "t2"), "---\nvf_managed: true\nvf_type: task\ntitle: Two\nvf_uuid: t2\nvf_project_uuid: p1\nvf_status: done\nvf_created_at: 2026-03-09T02:00:00Z\n---\nTask"),
	}}
	svc := newTestService(store, fakeAI{})

	tasks, err := svc.ListTasks(context.Background(), domain.TaskListFilter{ProjectUUID: "p1", Status: "active"})
	if err != nil {
		t.Fatalf("ListTasks() error = %v", err)
	}
	if len(tasks) != 1 || tasks[0].UUID != "t1" {
		t.Fatalf("unexpected tasks %#v", tasks)
	}
}

func TestCreateTaskCreatesManagedPathAndSource(t *testing.T) {
	store := &fakeStore{notes: map[string]vault.StoredNote{
		domain.ManagedProjectNoteID("p1"): managedNote(domain.ManagedProjectNoteID("p1"), "---\nvf_managed: true\nvf_type: project\ntitle: P1\nvf_uuid: p1\nvf_status: active\nvf_created_at: 2026-03-09T00:00:00Z\n---\n"),
	}}
	svc := newTestService(store, fakeAI{})

	task, err := svc.CreateTask(context.Background(), domain.TaskCreateRequest{
		ProjectUUID:   "p1",
		Title:         "Task One",
		Body:          "Body",
		SourceInboxID: "00_inbox/vaultflow/source.md",
	})
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}
	if !strings.HasPrefix(task.ID, domain.ManagedProjectDir("p1")+"tasks/") {
		t.Fatalf("unexpected task id %q", task.ID)
	}
	if task.SourceInboxID == nil || *task.SourceInboxID != "00_inbox/vaultflow/source.md" {
		t.Fatalf("unexpected source %#v", task.SourceInboxID)
	}
}

func TestUpdateTaskMovesBetweenProjects(t *testing.T) {
	store := &fakeStore{notes: map[string]vault.StoredNote{
		domain.ManagedProjectNoteID("p1"):    managedNote(domain.ManagedProjectNoteID("p1"), "---\nvf_managed: true\nvf_type: project\ntitle: P1\nvf_uuid: p1\nvf_status: active\nvf_created_at: 2026-03-09T00:00:00Z\n---\n"),
		domain.ManagedProjectNoteID("p2"):    managedNote(domain.ManagedProjectNoteID("p2"), "---\nvf_managed: true\nvf_type: project\ntitle: P2\nvf_uuid: p2\nvf_status: active\nvf_created_at: 2026-03-10T00:00:00Z\n---\n"),
		domain.ManagedTaskNoteID("p1", "t1"): managedNote(domain.ManagedTaskNoteID("p1", "t1"), "---\nvf_managed: true\nvf_type: task\ntitle: Task One\nvf_uuid: t1\nvf_project_uuid: p1\nvf_status: active\nvf_created_at: 2026-03-09T01:00:00Z\n---\nBody"),
	}}
	svc := newTestService(store, fakeAI{})

	projectUUID := "p2"
	task, err := svc.UpdateTask(context.Background(), "t1", domain.TaskPatch{ProjectUUID: &projectUUID})
	if err != nil {
		t.Fatalf("UpdateTask() error = %v", err)
	}
	if task.ProjectUUID != "p2" {
		t.Fatalf("unexpected task %+v", task)
	}
	if _, ok := store.notes[domain.ManagedTaskNoteID("p1", "t1")]; ok {
		t.Fatalf("expected old task note to be deleted")
	}
	if _, ok := store.notes[domain.ManagedTaskNoteID("p2", "t1")]; !ok {
		t.Fatalf("expected moved task note to exist")
	}
	moved := store.notes[domain.ManagedTaskNoteID("p2", "t1")]
	doc, err := vault.ParseMarkdown(moved.Content)
	if err != nil {
		t.Fatalf("ParseMarkdown(moved) error = %v", err)
	}
	if got := vault.StringValue(doc.Metadata[domain.ManagedProjectUUIDKey]); got != "t1" {
		t.Fatalf("expected vf_uuid to stay task uuid, got %q", got)
	}
	if got := vault.StringValue(doc.Metadata[domain.ManagedTaskProjectKey]); got != "p2" {
		t.Fatalf("expected vf_project_uuid to be updated, got %q", got)
	}
	if got := vault.StringValue(doc.Metadata[domain.ManagedProjectStatusKey]); got != "active" {
		t.Fatalf("expected vf_status to be preserved, got %q", got)
	}
}

func TestListInboxNotesUsesManagedFolderAndFlagAndExtractsLinks(t *testing.T) {
	store := &fakeStore{notes: map[string]vault.StoredNote{
		"00_inbox/vaultflow/tasks.md": managedNote("00_inbox/vaultflow/tasks.md", "---\nvf_managed: true\nvf_type: inbox\ntitle: Tasks\nvf_tags:\n  - market-analysis\nvf_ai_summary: Summary\nvf_enriched_at: 2026-03-10T10:00:00Z\n---\nDo [[Task One]] and [Spec](https://example.com/spec)."),
		"00_inbox/vaultflow/free.md":  managedNote("00_inbox/vaultflow/free.md", "Personal note"),
		"00_inbox/freeform.md":        managedNote("00_inbox/freeform.md", "---\nvf_managed: true\nvf_type: inbox\ntitle: Outside\n---\nIgnore"),
	}}
	svc := newTestService(store, fakeAI{})

	notes, err := svc.ListInboxNotes(context.Background())
	if err != nil {
		t.Fatalf("ListInboxNotes() error = %v", err)
	}
	if len(notes) != 1 {
		t.Fatalf("expected 1 managed inbox note, got %d", len(notes))
	}
	if len(notes[0].Links) != 2 {
		t.Fatalf("expected 2 links, got %#v", notes[0].Links)
	}
}

func TestCreateInboxNoteUsesUniqueSlug(t *testing.T) {
	store := &fakeStore{notes: map[string]vault.StoredNote{
		"00_inbox/vaultflow/idea.md": managedNote("00_inbox/vaultflow/idea.md", "---\nvf_managed: true\nvf_type: inbox\ntitle: Idea\n---\n"),
	}}
	svc := newTestService(store, fakeAI{})

	note, err := svc.CreateInboxNote(context.Background(), domain.InboxCreateRequest{Title: "Idea", Body: "Body"})
	if err != nil {
		t.Fatalf("CreateInboxNote() error = %v", err)
	}
	if note.ID != "00_inbox/vaultflow/idea_2.md" {
		t.Fatalf("unexpected note id %q", note.ID)
	}
}

func TestEnrichInboxAllPartialFailures(t *testing.T) {
	store := &fakeStore{notes: map[string]vault.StoredNote{
		"00_inbox/vaultflow/one.md":  managedNote("00_inbox/vaultflow/one.md", "---\nvf_managed: true\nvf_type: inbox\ntitle: One\n---\nFirst note"),
		"00_inbox/vaultflow/two.md":  managedNote("00_inbox/vaultflow/two.md", "---\nvf_managed: true\nvf_type: inbox\ntitle: Two\n---\nSecond note"),
		"00_inbox/vaultflow/skip.md": managedNote("00_inbox/vaultflow/skip.md", "---\nvf_managed: true\nvf_type: inbox\ntitle: Skip\nvf_ai_summary: done\n---\nSkip"),
		"00_inbox/user.md":           managedNote("00_inbox/user.md", "---\nvf_managed: true\nvf_type: inbox\ntitle: User\n---\nUser note"),
	}}
	svc := newTestService(store, fakeAI{
		enrich: func(_ context.Context, body string) (domain.Enrichment, error) {
			if strings.Contains(body, "Second") {
				return domain.Enrichment{}, fmt.Errorf("llm down")
			}
			return domain.Enrichment{AISummary: "Summary", Tags: []string{"dev", "go"}}, nil
		},
	})

	result, err := svc.EnrichInbox(context.Background(), domain.EnrichRequest{All: true})
	if err != nil {
		t.Fatalf("EnrichInbox() error = %v", err)
	}
	if len(result.Processed) != 1 {
		t.Fatalf("expected 1 processed note, got %d", len(result.Processed))
	}
	if len(result.Failed) != 1 {
		t.Fatalf("expected 1 failed note, got %d", len(result.Failed))
	}
	updated := store.notes["00_inbox/vaultflow/one.md"]
	if !strings.Contains(updated.Content, "vf_ai_summary: Summary") {
		t.Fatalf("expected enrichment to be written, got %q", updated.Content)
	}
	if strings.Contains(store.notes["00_inbox/user.md"].Content, "vf_ai_summary") {
		t.Fatalf("expected note outside managed inbox to stay untouched")
	}
}

func TestSuggestStartUsesManagedProjectsAndTaskCounts(t *testing.T) {
	store := &fakeStore{notes: map[string]vault.StoredNote{
		domain.ManagedProjectNoteID("p1"):    managedNote(domain.ManagedProjectNoteID("p1"), "---\nvf_managed: true\nvf_type: project\ntitle: P1\nvf_uuid: p1\nvf_status: active\nvf_created_at: 2026-03-09T00:00:00Z\nvf_ai_summary: Build backend\n---\nBody"),
		domain.ManagedProjectNoteID("p2"):    managedNote(domain.ManagedProjectNoteID("p2"), "---\nvf_managed: true\nvf_type: project\ntitle: P2\nvf_uuid: p2\nvf_status: done\nvf_created_at: 2026-03-08T00:00:00Z\n---\nBody"),
		domain.ManagedTaskNoteID("p1", "t1"): managedNote(domain.ManagedTaskNoteID("p1", "t1"), "---\nvf_managed: true\nvf_type: task\ntitle: T1\nvf_uuid: t1\nvf_project_uuid: p1\nvf_status: active\nvf_created_at: 2026-03-09T01:00:00Z\n---\nTask"),
		domain.ManagedTaskNoteID("p1", "t2"): managedNote(domain.ManagedTaskNoteID("p1", "t2"), "---\nvf_managed: true\nvf_type: task\ntitle: T2\nvf_uuid: t2\nvf_project_uuid: p1\nvf_status: done\nvf_created_at: 2026-03-09T02:00:00Z\n---\nTask"),
		"10_projects/legacy.md":              managedNote("10_projects/legacy.md", "---\nuuid: legacy\nstatus: active\n---\nLegacy"),
	}}
	svc := newTestService(store, fakeAI{
		start: func(_ context.Context, _ int, _ int, projects []domain.Project) (domain.StartDecision, error) {
			if len(projects) != 1 {
				t.Fatalf("expected 1 managed active project, got %#v", projects)
			}
			if projects[0].OpenTaskCount != 1 || projects[0].TotalTaskCount != 2 {
				t.Fatalf("unexpected task counts %+v", projects[0])
			}
			return domain.StartDecision{ProjectUUID: projects[0].UUID, Reasoning: "fit", SuggestedAction: "Write tests"}, nil
		},
	})

	suggestion, err := svc.SuggestStart(context.Background(), 25, 2)
	if err != nil {
		t.Fatalf("SuggestStart() error = %v", err)
	}
	if suggestion.Project.UUID != "p1" {
		t.Fatalf("unexpected project %+v", suggestion.Project)
	}
}

func TestSuggestStartMapsLLMUnavailable(t *testing.T) {
	store := &fakeStore{notes: map[string]vault.StoredNote{
		domain.ManagedProjectNoteID("p1"): managedNote(domain.ManagedProjectNoteID("p1"), "---\nvf_managed: true\nvf_type: project\ntitle: P1\nvf_uuid: p1\nvf_status: active\nvf_created_at: 2026-03-09T00:00:00Z\n---\nBody"),
	}}
	svc := newTestService(store, fakeAI{
		start: func(_ context.Context, _ int, _ int, _ []domain.Project) (domain.StartDecision, error) {
			return domain.StartDecision{}, ai.ErrUnavailable
		},
	})

	_, err := svc.SuggestStart(context.Background(), 25, 2)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}
}

func newTestService(store *fakeStore, aiClient fakeAI) *Service {
	if aiClient.enrich == nil {
		aiClient.enrich = func(context.Context, string) (domain.Enrichment, error) { return domain.Enrichment{}, nil }
	}
	if aiClient.start == nil {
		aiClient.start = func(context.Context, int, int, []domain.Project) (domain.StartDecision, error) {
			return domain.StartDecision{}, nil
		}
	}
	return New(store, aiClient, slog.New(slog.NewTextHandler(io.Discard, nil)), 2)
}

func managedNote(id, content string) vault.StoredNote {
	return vault.StoredNote{
		ID:      id,
		Rev:     "1-test",
		Mtime:   1,
		Type:    "plain",
		Content: content,
		Raw: map[string]any{
			"_id":   id,
			"_rev":  "1-test",
			"type":  "plain",
			"mtime": int64(1),
			"path":  domain.ObsidianPathForID(id),
		},
	}
}
