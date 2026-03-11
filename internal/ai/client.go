package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"vaultflow-backend/internal/config"
	"vaultflow-backend/internal/domain"
)

var ErrUnavailable = errors.New("llm unavailable")

type Client struct {
	endpoint   string
	model      string
	apiKey     string
	httpClient *http.Client
	logger     *slog.Logger
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model          string        `json:"model"`
	Messages       []chatMessage `json:"messages"`
	ResponseFormat *struct {
		Type string `json:"type"`
	} `json:"response_format,omitempty"`
	Temperature float64 `json:"temperature,omitempty"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func NewClient(cfg config.LLMConfig, logger *slog.Logger) (*Client, error) {
	endpoint, err := normalizeEndpoint(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("normalize llm endpoint: %w", err)
	}

	return &Client{
		endpoint: endpoint,
		model:    cfg.Model,
		apiKey:   cfg.APIKey,
		httpClient: &http.Client{
			Timeout: cfg.RequestTimeout,
		},
		logger: logger,
	}, nil
}

func (c *Client) EnrichInboxNote(ctx context.Context, body string) (domain.Enrichment, error) {
	schemaHint := `{"ai_summary":"string","tags":["string"]}`

	var result domain.Enrichment
	messages := []chatMessage{
		{
			Role:    "system",
			Content: "You enrich markdown inbox notes. Return valid JSON only with keys ai_summary and tags. Obsidian wikilinks like [[Task]] refer to related notes. Tags must be Obsidian-safe: lowercase, no spaces, use kebab-case or slash-separated paths.",
		},
		{
			Role: "user",
			Content: fmt.Sprintf("Summarize the note in 2-3 sentences and generate 3-5 concise tags. Output JSON %s.\n\nNOTE:\n%s",
				schemaHint,
				body,
			),
		},
	}

	if err := c.completeJSON(ctx, messages, schemaHint, &result); err != nil {
		return domain.Enrichment{}, err
	}

	result.AISummary = strings.TrimSpace(result.AISummary)
	result.Tags = domain.NormalizeTags(result.Tags)
	if result.AISummary == "" || len(result.Tags) == 0 {
		return domain.Enrichment{}, fmt.Errorf("llm returned incomplete enrichment")
	}

	return result, nil
}

func (c *Client) SuggestStart(ctx context.Context, timeMinutes, energy int, projects []domain.Project) (domain.StartDecision, error) {
	schemaHint := `{"project_uuid":"string","reasoning":"string","suggested_action":"string"}`

	projectPayload, err := json.Marshal(projects)
	if err != nil {
		return domain.StartDecision{}, fmt.Errorf("marshal projects: %w", err)
	}

	var result domain.StartDecision
	messages := []chatMessage{
		{
			Role:    "system",
			Content: "You select a single best project to start right now. Return valid JSON only.",
		},
		{
			Role: "user",
			Content: fmt.Sprintf("Available time: %d minutes. Energy: %d/3.\nProjects: %s\n\nChoose one project and return JSON %s.",
				timeMinutes,
				energy,
				string(projectPayload),
				schemaHint,
			),
		},
	}

	if err := c.completeJSON(ctx, messages, schemaHint, &result); err != nil {
		return domain.StartDecision{}, err
	}
	if strings.TrimSpace(result.ProjectUUID) == "" || strings.TrimSpace(result.SuggestedAction) == "" {
		return domain.StartDecision{}, fmt.Errorf("llm returned incomplete start suggestion")
	}
	result.ProjectUUID = strings.TrimSpace(result.ProjectUUID)
	result.Reasoning = strings.TrimSpace(result.Reasoning)
	result.SuggestedAction = strings.TrimSpace(result.SuggestedAction)
	return result, nil
}

func (c *Client) completeJSON(ctx context.Context, messages []chatMessage, schemaHint string, target any) error {
	raw, err := c.complete(ctx, messages)
	if err != nil {
		return err
	}
	if tryDecodeJSON(raw, target) == nil {
		return nil
	}

	repaired, err := c.complete(ctx, []chatMessage{
		{
			Role:    "system",
			Content: "Convert the input into valid JSON only. Do not add markdown fences.",
		},
		{
			Role: "user",
			Content: fmt.Sprintf("Repair this into valid JSON matching %s:\n%s",
				schemaHint,
				raw,
			),
		},
	})
	if err != nil {
		return err
	}
	if err := tryDecodeJSON(repaired, target); err != nil {
		return fmt.Errorf("decode llm json after repair: %w", err)
	}
	return nil
}

func (c *Client) complete(ctx context.Context, messages []chatMessage) (string, error) {
	reqBody := chatRequest{
		Model:    c.model,
		Messages: messages,
		ResponseFormat: &struct {
			Type string `json:"type"`
		}{Type: "json_object"},
		Temperature: 0.2,
	}

	payload, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("marshal llm request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", fmt.Errorf("create llm request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("X-API-KEY", c.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			c.logger.Warn("close llm response body", "error", closeErr)
		}
	}()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read llm response: %w", err)
	}

	if resp.StatusCode >= 500 {
		return "", fmt.Errorf("%w: status %d", ErrUnavailable, resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("llm request failed with status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var decoded chatResponse
	if err := json.Unmarshal(body, &decoded); err != nil {
		return "", fmt.Errorf("decode llm response: %w", err)
	}
	if decoded.Error != nil && decoded.Error.Message != "" {
		return "", fmt.Errorf("llm response error: %s", decoded.Error.Message)
	}
	if len(decoded.Choices) == 0 {
		return "", fmt.Errorf("llm response contained no choices")
	}

	content := strings.TrimSpace(decoded.Choices[0].Message.Content)
	if content == "" {
		return "", fmt.Errorf("llm response content is empty")
	}
	return content, nil
}

func tryDecodeJSON(raw string, target any) error {
	candidate := extractJSONObject(raw)
	if candidate == "" {
		return errors.New("no json object found")
	}
	return json.Unmarshal([]byte(candidate), target)
}

func extractJSONObject(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "```json")
	raw = strings.TrimPrefix(raw, "```")
	raw = strings.TrimSuffix(raw, "```")
	raw = strings.TrimSpace(raw)

	start := strings.IndexByte(raw, '{')
	end := strings.LastIndexByte(raw, '}')
	if start == -1 || end == -1 || end < start {
		return ""
	}
	return raw[start : end+1]
}

func normalizeEndpoint(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if strings.HasSuffix(parsed.Path, "/chat/completions") {
		return parsed.String(), nil
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/chat/completions"
	return parsed.String(), nil
}
