package domain

import "time"

type Project struct {
	ID             string     `json:"id"`
	UUID           string     `json:"uuid"`
	Title          string     `json:"title"`
	Body           string     `json:"body"`
	Status         string     `json:"status"`
	VFTags         []string   `json:"vf_tags"`
	VFAISummary    *string    `json:"vf_ai_summary"`
	VFCreatedAt    *time.Time `json:"vf_created_at"`
	OpenTaskCount  int        `json:"open_task_count"`
	TotalTaskCount int        `json:"total_task_count"`
	Mtime          int64      `json:"mtime"`
}

type ProjectCreateRequest struct {
	Title       string   `json:"title"`
	Body        string   `json:"body,omitempty"`
	Status      string   `json:"status,omitempty"`
	VFTags      []string `json:"vf_tags,omitempty"`
	VFAISummary string   `json:"vf_ai_summary,omitempty"`
}

type ProjectPatch struct {
	Title       *string   `json:"title,omitempty"`
	Body        *string   `json:"body,omitempty"`
	Status      *string   `json:"status,omitempty"`
	VFTags      *[]string `json:"vf_tags,omitempty"`
	VFAISummary *string   `json:"vf_ai_summary,omitempty"`
}

func (p ProjectPatch) HasChanges() bool {
	return p.Title != nil || p.Body != nil || p.Status != nil || p.VFTags != nil || p.VFAISummary != nil
}

type Task struct {
	ID            string     `json:"id"`
	UUID          string     `json:"uuid"`
	ProjectUUID   string     `json:"project_uuid"`
	Title         string     `json:"title"`
	Body          string     `json:"body"`
	Status        string     `json:"status"`
	VFTags        []string   `json:"vf_tags"`
	VFCreatedAt   *time.Time `json:"vf_created_at"`
	SourceInboxID *string    `json:"source_inbox_id"`
	Mtime         int64      `json:"mtime"`
}

type TaskCreateRequest struct {
	ProjectUUID   string   `json:"project_uuid"`
	Title         string   `json:"title"`
	Body          string   `json:"body,omitempty"`
	Status        string   `json:"status,omitempty"`
	VFTags        []string `json:"vf_tags,omitempty"`
	SourceInboxID string   `json:"source_inbox_id,omitempty"`
}

type TaskPatch struct {
	ProjectUUID *string   `json:"project_uuid,omitempty"`
	Title       *string   `json:"title,omitempty"`
	Body        *string   `json:"body,omitempty"`
	Status      *string   `json:"status,omitempty"`
	VFTags      *[]string `json:"vf_tags,omitempty"`
}

func (t TaskPatch) HasChanges() bool {
	return t.ProjectUUID != nil || t.Title != nil || t.Body != nil || t.Status != nil || t.VFTags != nil
}

type TaskListFilter struct {
	ProjectUUID string
	Status      string
}

type InboxNote struct {
	ID           string     `json:"id"`
	Title        string     `json:"title"`
	Body         string     `json:"body"`
	VFAISummary  *string    `json:"vf_ai_summary"`
	VFTags       []string   `json:"vf_tags"`
	VFEnrichedAt *time.Time `json:"vf_enriched_at"`
	Links        []NoteLink `json:"links"`
	Mtime        int64      `json:"mtime"`
}

type InboxCreateRequest struct {
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
}

type NoteLink struct {
	Kind     string `json:"kind"`
	Raw      string `json:"raw"`
	Target   string `json:"target"`
	Display  string `json:"display"`
	External bool   `json:"external"`
}

type Enrichment struct {
	AISummary string   `json:"ai_summary"`
	Tags      []string `json:"tags"`
}

type EnrichRequest struct {
	ID  string `json:"id,omitempty"`
	All bool   `json:"all,omitempty"`
}

type EnrichFailure struct {
	ID    string `json:"id"`
	Error string `json:"error"`
}

type EnrichBatchResult struct {
	Processed []InboxNote     `json:"processed"`
	Failed    []EnrichFailure `json:"failed"`
}

type StartDecision struct {
	ProjectUUID     string `json:"project_uuid"`
	Reasoning       string `json:"reasoning"`
	SuggestedAction string `json:"suggested_action"`
}

type StartSuggestion struct {
	Project         Project `json:"project"`
	Reasoning       string  `json:"reasoning"`
	SuggestedAction string  `json:"suggested_action"`
}
