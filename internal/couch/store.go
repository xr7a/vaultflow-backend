package couch

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"vaultflow-backend/internal/config"
	"vaultflow-backend/internal/vault"

	"github.com/go-kivik/kivik/v4"
	_ "github.com/go-kivik/kivik/v4/couchdb"
)

var (
	ErrNotFound = errors.New("couch document not found")
	ErrConflict = errors.New("couch document conflict")
)

type Store struct {
	client         *kivik.Client
	db             *kivik.DB
	logger         *slog.Logger
	requestTimeout time.Duration
}

func NewStore(cfg config.CouchDBConfig, logger *slog.Logger) (*Store, error) {
	dsn, err := buildDSN(cfg)
	if err != nil {
		return nil, fmt.Errorf("build couchdb dsn: %w", err)
	}

	client, err := kivik.New("couch", dsn)
	if err != nil {
		return nil, fmt.Errorf("create couchdb client: %w", err)
	}

	return &Store{
		client:         client,
		db:             client.DB(cfg.DB),
		logger:         logger,
		requestTimeout: cfg.RequestTimeout,
	}, nil
}

func (s *Store) Ping(ctx context.Context) error {
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()

	ok, err := s.client.Ping(ctx)
	if err != nil {
		return s.translateError(err)
	}
	if !ok {
		return fmt.Errorf("%w: ping returned false", ErrNotFound)
	}
	return nil
}

func (s *Store) ListNotes(ctx context.Context, prefix string) ([]vault.StoredNote, error) {
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()

	rows := s.db.AllDocs(ctx,
		kivik.Param("startkey", prefix),
		kivik.Param("endkey", prefix+"\ufff0"),
		kivik.Param("include_docs", true),
	)
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			s.logger.Warn("close couch rows", "error", closeErr)
		}
	}()

	notes := make([]vault.StoredNote, 0)
	for rows.Next() {
		raw := map[string]any{}
		if err := rows.ScanDoc(&raw); err != nil {
			return nil, s.translateError(err)
		}
		if isDeleted(raw) {
			continue
		}
		note, err := s.decodeRawDoc(ctx, raw)
		if err != nil {
			return nil, err
		}
		notes = append(notes, note)
	}
	if err := rows.Err(); err != nil {
		return nil, s.translateError(err)
	}

	return notes, nil
}

func (s *Store) GetNote(ctx context.Context, id string) (vault.StoredNote, error) {
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()

	raw := map[string]any{}
	if err := s.db.Get(ctx, id).ScanDoc(&raw); err != nil {
		return vault.StoredNote{}, s.translateError(err)
	}

	return s.decodeRawDoc(ctx, raw)
}

func (s *Store) SaveNote(ctx context.Context, note vault.StoredNote) (vault.StoredNote, error) {
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()

	raw := cloneMap(note.Raw)
	if raw == nil {
		raw = map[string]any{}
	}

	now := time.Now().UTC().UnixMilli()
	raw["_id"] = note.ID
	if note.Rev != "" {
		raw["_rev"] = note.Rev
	}
	raw["mtime"] = now
	delete(raw, "deleted")

	if shouldUseLeafChunks(raw) {
		if err := s.saveChunkedContent(ctx, raw, note.Content); err != nil {
			return vault.StoredNote{}, err
		}
		raw["size"] = len(note.Content)
		raw["type"] = "plain"
		delete(raw, "data")
	} else {
		raw["data"] = base64.StdEncoding.EncodeToString([]byte(note.Content))
		delete(raw, "children")
		if _, ok := raw["type"]; !ok {
			if note.Type != "" {
				raw["type"] = note.Type
			} else {
				raw["type"] = "notes"
			}
		}
	}

	rev, err := s.db.Put(ctx, note.ID, raw)
	if err != nil {
		return vault.StoredNote{}, s.translateError(err)
	}

	raw["_rev"] = rev
	note.Rev = rev
	note.Mtime = now
	note.Raw = raw

	return note, nil
}

func (s *Store) DeleteNote(ctx context.Context, id, rev string) error {
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()

	if strings.TrimSpace(id) == "" || strings.TrimSpace(rev) == "" {
		return fmt.Errorf("%w: delete requires id and rev", ErrConflict)
	}

	if _, err := s.db.Delete(ctx, id, rev); err != nil {
		return s.translateError(err)
	}
	return nil
}

func decodeLiveSyncContent(ctx context.Context, raw map[string]any, fetchChunk func(context.Context, string) (map[string]any, error)) (string, error) {
	children, hasChildren := raw["children"]
	if hasChildren {
		childIDs := vault.StringSlice(children)
		if len(childIDs) == 0 {
			if data, ok := raw["data"]; ok && strings.TrimSpace(vault.StringValue(data)) != "" {
				return decodeDataField(raw)
			}
			return "", nil
		}

		var builder strings.Builder
		for _, childID := range childIDs {
			childRaw, err := fetchChunk(ctx, childID)
			if err != nil {
				return "", err
			}

			fragment, err := decodeDataField(childRaw)
			if err != nil {
				return "", fmt.Errorf("decode chunk %s: %w", childID, err)
			}
			builder.WriteString(fragment)
		}
		return builder.String(), nil
	}

	return decodeDataField(raw)
}

func decodeDataField(raw map[string]any) (string, error) {
	data, ok := raw["data"].(string)
	if !ok || strings.TrimSpace(data) == "" {
		return "", errors.New("missing data field")
	}

	decoded, err := base64.StdEncoding.DecodeString(data)
	if err == nil && utf8.Valid(decoded) {
		return string(decoded), nil
	}
	return data, nil
}

func (s *Store) decodeRawDoc(ctx context.Context, raw map[string]any) (vault.StoredNote, error) {
	content, err := decodeLiveSyncContent(ctx, raw, func(ctx context.Context, id string) (map[string]any, error) {
		chunk := map[string]any{}
		if err := s.db.Get(ctx, id).ScanDoc(&chunk); err != nil {
			return nil, s.translateError(err)
		}
		return chunk, nil
	})
	if err != nil {
		return vault.StoredNote{}, err
	}

	return vault.StoredNote{
		ID:      vault.StringValue(raw["_id"]),
		Rev:     vault.StringValue(raw["_rev"]),
		Mtime:   int64Value(raw["mtime"]),
		Type:    vault.StringValue(raw["type"]),
		Content: content,
		Raw:     cloneMap(raw),
	}, nil
}

func (s *Store) translateError(err error) error {
	switch kivik.HTTPStatus(err) {
	case http.StatusNotFound:
		return fmt.Errorf("%w: %v", ErrNotFound, err)
	case http.StatusConflict:
		return fmt.Errorf("%w: %v", ErrConflict, err)
	default:
		return err
	}
}

func (s *Store) saveChunkedContent(ctx context.Context, raw map[string]any, content string) error {
	chunks := splitContent(content, 1024)
	childIDs := make([]string, 0, len(chunks))

	for _, chunk := range chunks {
		childID := newChunkID()

		childRaw := map[string]any{
			"_id":  childID,
			"data": chunk,
			"type": "leaf",
		}

		if _, err := s.db.Put(ctx, childID, childRaw); err != nil {
			return s.translateError(err)
		}
		childIDs = append(childIDs, childID)
	}

	raw["children"] = childIDs
	return nil
}

func (s *Store) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if s.requestTimeout <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, s.requestTimeout)
}

func buildDSN(cfg config.CouchDBConfig) (string, error) {
	parsed, err := url.Parse(cfg.URL)
	if err != nil {
		return "", err
	}
	if cfg.User != "" {
		parsed.User = url.UserPassword(cfg.User, cfg.Password)
	}
	return parsed.String(), nil
}

func cloneMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	dst := make(map[string]any, len(src))
	for key, value := range src {
		dst[key] = value
	}
	return dst
}

func int64Value(value any) int64 {
	switch typed := value.(type) {
	case int64:
		return typed
	case int:
		return int64(typed)
	case float64:
		return int64(typed)
	case float32:
		return int64(typed)
	default:
		return 0
	}
}

func shouldUseLeafChunks(raw map[string]any) bool {
	if len(vault.StringSlice(raw["children"])) > 0 {
		return true
	}
	if vault.StringValue(raw["path"]) != "" {
		return true
	}
	return vault.StringValue(raw["type"]) == "plain"
}

func splitContent(content string, chunkSize int) []string {
	if content == "" {
		return nil
	}

	runes := []rune(content)
	chunks := make([]string, 0, (len(runes)/chunkSize)+1)
	for start := 0; start < len(runes); start += chunkSize {
		end := start + chunkSize
		if end > len(runes) {
			end = len(runes)
		}
		chunks = append(chunks, string(runes[start:end]))
	}
	return chunks
}

func newChunkID() string {
	buffer := make([]byte, 8)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("h:%d", time.Now().UTC().UnixNano())
	}
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
	encoded := make([]byte, 0, len(buffer)*2)
	for _, b := range buffer {
		encoded = append(encoded, alphabet[b>>4], alphabet[b&0x0f])
	}
	return "h:" + string(encoded)
}

func isDeleted(raw map[string]any) bool {
	deleted, ok := raw["deleted"].(bool)
	return ok && deleted
}
