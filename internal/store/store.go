package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "github.com/marcboeker/go-duckdb/v2"
)

const defaultMemoryDB = "./memory.duckdb"

type Memory struct {
	ProjectRoot string    `json:"project_root"`
	Namespace   string    `json:"namespace"`
	Key         string    `json:"key"`
	ConceptType string    `json:"concept_type,omitempty"`
	Title       string    `json:"title,omitempty"`
	Description string    `json:"description,omitempty"`
	Content     any       `json:"content"`
	Tags        []string  `json:"tags,omitempty"`
	Resource    string    `json:"resource,omitempty"`
	Status      string    `json:"status,omitempty"`
	StaleAfter  string    `json:"stale_after,omitempty"`
	GeneratedBy string    `json:"generated_by,omitempty"`
	Sources     any       `json:"sources,omitempty"`
	Verified    any       `json:"verified,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type SearchOptions struct {
	ProjectRoot string
	Namespace   string
	Query       string
	Tags        []string
	Limit       int
}

type Checkpoint struct {
	ProjectRoot string    `json:"project_root"`
	Namespace   string    `json:"namespace"`
	Content     any       `json:"content"`
	Summary     string    `json:"summary,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type DuckDBStore struct {
	db      *sql.DB
	writeMu sync.Mutex
}

func NewDuckDBStore(dbPath string) (*DuckDBStore, error) {
	if strings.TrimSpace(dbPath) == "" {
		dbPath = defaultMemoryDB
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("ensure db dir: %w", err)
	}
	if filepath.Dir(dbPath) == "." {
		if err := os.MkdirAll(".", 0o755); err != nil {
			return nil, fmt.Errorf("ensure cwd: %w", err)
		}
	}
	db, err := sql.Open("duckdb", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open duckdb: %w", err)
	}
	store := &DuckDBStore{db: db}
	if err := store.initSchema(); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

func (s *DuckDBStore) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *DuckDBStore) initSchema() error {
	queries := []string{
		`
			CREATE TABLE IF NOT EXISTS memories (
				project_root VARCHAR NOT NULL,
				namespace VARCHAR NOT NULL DEFAULT 'default',
				key VARCHAR NOT NULL,
				concept_type VARCHAR NOT NULL DEFAULT 'Agent Memory',
				title VARCHAR,
				description VARCHAR,
				content JSON NOT NULL,
				tags TEXT NOT NULL DEFAULT '[]',
				resource VARCHAR,
				status VARCHAR NOT NULL DEFAULT 'stable',
				stale_after VARCHAR,
				generated_by VARCHAR,
				sources JSON,
				verified JSON,
				created_at TIMESTAMPTZ NOT NULL,
				updated_at TIMESTAMPTZ NOT NULL,
				PRIMARY KEY (project_root, namespace, key)
			);
		`,
		`
			CREATE TABLE IF NOT EXISTS checkpoints (
				project_root VARCHAR NOT NULL,
				namespace VARCHAR NOT NULL DEFAULT 'default',
				content JSON NOT NULL,
				summary VARCHAR,
				updated_at TIMESTAMPTZ NOT NULL,
				PRIMARY KEY (project_root, namespace)
			);
		`,
	}
	for _, q := range queries {
		if _, err := s.db.Exec(q); err != nil {
			return fmt.Errorf("init schema %q: %w", q, err)
		}
	}
	return nil
}

func (s *DuckDBStore) Upsert(ctx context.Context, memory Memory) error {
	if memory.ProjectRoot == "" {
		return errors.New("project_root is required")
	}
	if memory.Key == "" {
		return errors.New("key is required")
	}
	memory.Namespace = normalizeNamespace(memory.Namespace)
	memory.ConceptType = normalizeConceptType(memory.ConceptType)
	memory.Status = normalizeStatus(memory.Status)
	if memory.CreatedAt.IsZero() {
		memory.CreatedAt = time.Now().UTC()
	}
	if memory.UpdatedAt.IsZero() {
		memory.UpdatedAt = time.Now().UTC()
	}
	if memory.GeneratedBy == "" {
		memory.GeneratedBy = "mcp-memory/go"
	}
	if memory.Title == "" {
		memory.Title = memory.Key
	}
	contentJSON, err := marshalJSON(memory.Content)
	if err != nil {
		return fmt.Errorf("marshal content: %w", err)
	}
	tagsJSON, err := marshalJSON(memory.Tags)
	if err != nil {
		return fmt.Errorf("marshal tags: %w", err)
	}
	sourcesJSON, err := marshalJSON(memory.Sources)
	if err != nil {
		return fmt.Errorf("marshal sources: %w", err)
	}
	verifiedJSON, err := marshalJSON(memory.Verified)
	if err != nil {
		return fmt.Errorf("marshal verified: %w", err)
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	query := `
		INSERT INTO memories (
			project_root, namespace, key, concept_type, title, description,
			content, tags, resource, status, stale_after, generated_by,
			sources, verified, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, CAST(? AS JSON), ?, ?, ?, ?, ?, CAST(? AS JSON), CAST(? AS JSON), ?, ?)
		ON CONFLICT (project_root, namespace, key) DO UPDATE SET
			concept_type = excluded.concept_type,
			title = excluded.title,
			description = excluded.description,
			content = excluded.content,
			tags = excluded.tags,
			resource = excluded.resource,
			status = excluded.status,
			stale_after = excluded.stale_after,
			generated_by = excluded.generated_by,
			sources = excluded.sources,
			verified = excluded.verified,
			updated_at = excluded.updated_at
	`
	_, err = s.db.ExecContext(ctx, query,
		memory.ProjectRoot,
		memory.Namespace,
		memory.Key,
		memory.ConceptType,
		memory.Title,
		memory.Description,
		string(contentJSON),
		string(tagsJSON),
		memory.Resource,
		memory.Status,
		memory.StaleAfter,
		memory.GeneratedBy,
		string(sourcesJSON),
		string(verifiedJSON),
		memory.CreatedAt.UTC().Format(time.RFC3339),
		memory.UpdatedAt.UTC().Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("insert memory: %w", err)
	}
	return nil
}

func (s *DuckDBStore) Get(ctx context.Context, projectRoot, namespace, key string) (*Memory, error) {
	if projectRoot == "" || key == "" {
		return nil, errors.New("project_root and key are required")
	}
	namespace = normalizeNamespace(namespace)
	query := `SELECT project_root, namespace, key, concept_type, title, description, content, tags, resource, status, stale_after, generated_by, sources, verified, created_at, updated_at FROM memories WHERE project_root = ? AND namespace = ? AND key = ?`
	row := s.db.QueryRowContext(ctx, query, projectRoot, namespace, key)
	return scanMemory(row)
}

func (s *DuckDBStore) Search(ctx context.Context, opts SearchOptions) ([]Memory, error) {
	if opts.ProjectRoot == "" {
		return nil, errors.New("project_root is required")
	}
	if opts.Limit <= 0 {
		opts.Limit = 10
	}
	query := `SELECT project_root, namespace, key, concept_type, title, description, content, tags, resource, status, stale_after, generated_by, sources, verified, created_at, updated_at FROM memories WHERE project_root = ?`
	args := []any{opts.ProjectRoot}
	if opts.Namespace != "" {
		query += " AND namespace = ?"
		args = append(args, normalizeNamespace(opts.Namespace))
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("search query: %w", err)
	}
	defer rows.Close()

	var result []Memory
	for rows.Next() {
		mem, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		if !matchesSearch(*mem, opts) {
			continue
		}
		result = append(result, *mem)
		if len(result) >= opts.Limit {
			break
		}
	}
	return result, rows.Err()
}

func (s *DuckDBStore) Delete(ctx context.Context, projectRoot, namespace, key string) error {
	if projectRoot == "" || key == "" {
		return errors.New("project_root and key are required")
	}
	namespace = normalizeNamespace(namespace)
	_, err := s.db.ExecContext(ctx, `DELETE FROM memories WHERE project_root = ? AND namespace = ? AND key = ?`, projectRoot, namespace, key)
	if err != nil {
		return fmt.Errorf("delete memory: %w", err)
	}
	return nil
}

func (s *DuckDBStore) GetCheckpoint(ctx context.Context, projectRoot, namespace string) (*Checkpoint, error) {
	if projectRoot == "" {
		return nil, errors.New("project_root is required")
	}
	namespace = normalizeNamespace(namespace)
	query := `SELECT project_root, namespace, content, summary, updated_at FROM checkpoints WHERE project_root = ? AND namespace = ?`
	row := s.db.QueryRowContext(ctx, query, projectRoot, namespace)
	var cp Checkpoint
	var contentRaw []byte
	var updated string
	if err := row.Scan(&cp.ProjectRoot, &cp.Namespace, &contentRaw, &cp.Summary, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("fetch checkpoint: %w", err)
	}
	if len(contentRaw) > 0 {
		if err := json.Unmarshal(contentRaw, &cp.Content); err != nil {
			cp.Content = string(contentRaw)
		}
	}
	if parsed, err := time.Parse(time.RFC3339, updated); err == nil {
		cp.UpdatedAt = parsed
	}
	return &cp, nil
}

func (s *DuckDBStore) UpsertCheckpoint(ctx context.Context, cp Checkpoint) error {
	if cp.ProjectRoot == "" {
		return errors.New("project_root is required")
	}
	cp.Namespace = normalizeNamespace(cp.Namespace)
	cp.UpdatedAt = cp.UpdatedAt.UTC()
	if cp.UpdatedAt.IsZero() {
		cp.UpdatedAt = time.Now().UTC()
	}
	contentJSON, err := marshalJSON(cp.Content)
	if err != nil {
		return fmt.Errorf("marshal checkpoint content: %w", err)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err = s.db.ExecContext(ctx,
		`
			INSERT INTO checkpoints (project_root, namespace, content, summary, updated_at)
			VALUES (?, ?, CAST(? AS JSON), ?, ?)
			ON CONFLICT (project_root, namespace) DO UPDATE SET
				content = excluded.content,
				summary = excluded.summary,
				updated_at = excluded.updated_at
		`,
		cp.ProjectRoot,
		cp.Namespace,
		string(contentJSON),
		cp.Summary,
		cp.UpdatedAt.Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("upsert checkpoint: %w", err)
	}
	return nil
}

func scanMemory(row scanner) (*Memory, error) {
	var (
		projectRoot, namespace, key, conceptType, title, description, resource, status, staleAfter, generatedBy string
		contentRaw, tagsRaw, sourcesRaw, verifiedRaw                                                            []byte
		createdAt, updatedAt                                                                                    string
	)
	if err := row.Scan(&projectRoot, &namespace, &key, &conceptType, &title, &description, &contentRaw, &tagsRaw, &resource, &status, &staleAfter, &generatedBy, &sourcesRaw, &verifiedRaw, &createdAt, &updatedAt); err != nil {
		return nil, err
	}
	mem := &Memory{
		ProjectRoot: projectRoot,
		Namespace:   namespace,
		Key:         key,
		ConceptType: conceptType,
		Title:       title,
		Description: description,
		Resource:    resource,
		Status:      status,
		StaleAfter:  staleAfter,
		GeneratedBy: generatedBy,
	}
	if len(contentRaw) > 0 {
		if err := json.Unmarshal([]byte(contentRaw), &mem.Content); err != nil {
			mem.Content = string(contentRaw)
		}
	}
	if len(tagsRaw) > 0 {
		if err := json.Unmarshal(tagsRaw, &mem.Tags); err != nil {
			mem.Tags = splitTags(string(tagsRaw))
		}
	}
	if len(sourcesRaw) > 0 {
		if err := json.Unmarshal([]byte(sourcesRaw), &mem.Sources); err != nil {
			mem.Sources = string(sourcesRaw)
		}
	}
	if len(verifiedRaw) > 0 {
		if err := json.Unmarshal([]byte(verifiedRaw), &mem.Verified); err != nil {
			mem.Verified = string(verifiedRaw)
		}
	}
	if parsed, err := time.Parse(time.RFC3339, createdAt); err == nil {
		mem.CreatedAt = parsed
	}
	if parsed, err := time.Parse(time.RFC3339, updatedAt); err == nil {
		mem.UpdatedAt = parsed
	}
	return mem, nil
}

type scanner interface {
	Scan(dest ...any) error
}

func matchesSearch(mem Memory, opts SearchOptions) bool {
	if opts.Query != "" {
		query := strings.ToLower(opts.Query)
		combo := strings.ToLower(strings.Join(append([]string{mem.Key, mem.Title, mem.Description, fmt.Sprintf("%v", mem.Content), strings.Join(mem.Tags, " ")}, ""), " "))
		if !strings.Contains(combo, query) {
			return false
		}
	}
	if len(opts.Tags) > 0 {
		wanted := map[string]struct{}{}
		for _, tag := range opts.Tags {
			wanted[strings.ToLower(strings.TrimSpace(tag))] = struct{}{}
		}
		for tag := range wanted {
			if tag == "" {
				continue
			}
			matched := false
			for _, memTag := range mem.Tags {
				if strings.EqualFold(strings.TrimSpace(memTag), tag) {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		}
	}
	return true
}

func marshalJSON(v any) ([]byte, error) {
	if v == nil {
		return []byte("null"), nil
	}
	if b, ok := v.([]byte); ok {
		return b, nil
	}
	return json.Marshal(v)
}

func splitTags(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	trimmed := strings.Trim(raw, "[]")
	if trimmed == "" {
		return nil
	}
	parts := strings.Split(trimmed, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		item := strings.Trim(strings.TrimSpace(p), `"`)
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

func normalizeNamespace(ns string) string {
	if strings.TrimSpace(ns) == "" {
		return "default"
	}
	return strings.TrimSpace(ns)
}

func normalizeConceptType(s string) string {
	if strings.TrimSpace(s) == "" {
		return "Agent Memory"
	}
	return strings.TrimSpace(s)
}

func normalizeStatus(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "stable"
	}
	return s
}

func (m Memory) ToOKF() string {
	conceptType := m.ConceptType
	if conceptType == "" {
		conceptType = "Agent Memory"
	}
	title := m.Title
	if title == "" {
		title = m.Key
	}
	generatedAt := m.UpdatedAt.UTC().Format(time.RFC3339)
	if m.UpdatedAt.IsZero() {
		generatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	body := ""
	switch v := m.Content.(type) {
	case string:
		body = v
	default:
		if m.Content == nil {
			body = ""
		} else if b, err := json.MarshalIndent(m.Content, "", "  "); err == nil {
			body = "```json\n" + string(b) + "\n```"
		} else {
			body = fmt.Sprintf("%v", m.Content)
		}
	}

	lines := []string{
		"---",
		"type: " + yamlQuote(conceptType),
		"title: " + yamlQuote(title),
		"key: " + yamlQuote(m.Key),
		"namespace: " + yamlQuote(m.Namespace),
	}
	if len(m.Tags) > 0 {
		lines = append(lines, "tags:")
		for _, tag := range m.Tags {
			lines = append(lines, "  - "+yamlQuote(tag))
		}
	}
	if m.Description != "" {
		lines = append(lines, "description: "+yamlQuote(m.Description))
	}
	if m.Resource != "" {
		lines = append(lines, "resource: "+yamlQuote(m.Resource))
	}
	if m.Status != "" {
		lines = append(lines, "status: "+yamlQuote(m.Status))
	}
	if m.StaleAfter != "" {
		lines = append(lines, "stale_after: "+yamlQuote(m.StaleAfter))
	}
	if m.GeneratedBy != "" || !m.UpdatedAt.IsZero() {
		lines = append(lines, "generated:")
		lines = append(lines, "  by: "+yamlQuote(m.GeneratedBy))
		lines = append(lines, "  at: "+yamlQuote(generatedAt))
	}
	if m.Sources != nil {
		if src, err := json.MarshalIndent(m.Sources, "", "  "); err == nil {
			lines = append(lines, "sources: "+string(src))
		}
	}
	if m.Verified != nil {
		if out, err := json.MarshalIndent(m.Verified, "", "  "); err == nil {
			lines = append(lines, "verified: "+string(out))
		}
	}
	lines = append(lines, "created_at: "+yamlQuote(m.CreatedAt.UTC().Format(time.RFC3339)), "updated_at: "+yamlQuote(generatedAt), "---", "", body)
	return strings.Join(lines, "\n") + "\n"
}

func yamlQuote(s string) string {
	return strconvQuote(s)
}

func strconvQuote(s string) string {
	return fmt.Sprintf("%q", s)
}
