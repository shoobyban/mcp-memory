package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shoobyban/mcp-memory/internal/store"
)

type Service struct {
	Repo *store.DuckDBStore
}

type StoreRequest struct {
	Key         string          `json:"key"`
	Content     json.RawMessage `json:"content"`
	ProjectRoot string          `json:"project_root"`
	Tags        []string        `json:"tags"`
	Namespace   string          `json:"namespace"`
	ConceptType string          `json:"concept_type"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Resource    string          `json:"resource"`
	Status      string          `json:"status"`
	StaleAfter  string          `json:"stale_after"`
	Sources     any             `json:"sources"`
	Verified    any             `json:"verified"`
	GeneratedBy string          `json:"generated_by"`
}

type RetrieveRequest struct {
	Key         string `json:"key"`
	ProjectRoot string `json:"project_root"`
	Namespace   string `json:"namespace"`
}

type SearchRequest struct {
	ProjectRoot string   `json:"project_root"`
	Query       string   `json:"query"`
	Tags        []string `json:"tags"`
	Namespace   string   `json:"namespace"`
	Limit       int      `json:"limit"`
}

type UpdateLastRequest struct {
	Content     json.RawMessage `json:"content"`
	ProjectRoot string          `json:"project_root"`
	Namespace   string          `json:"namespace"`
	Summary     string          `json:"summary"`
}

type DeleteRequest struct {
	Key         string `json:"key"`
	ProjectRoot string `json:"project_root"`
	Namespace   string `json:"namespace"`
}

func NewService(db *store.DuckDBStore) *Service {
	return &Service{Repo: db}
}

func (s *Service) Store(ctx context.Context, req StoreRequest) (map[string]any, error) {
	if strings.TrimSpace(req.ProjectRoot) == "" {
		return nil, errors.New("'project_root' is required")
	}
	if strings.TrimSpace(req.Key) == "" {
		return nil, errors.New("'key' is required")
	}
	content, err := parseRawContent(req.Content)
	if err != nil {
		return nil, fmt.Errorf("decode content: %w", err)
	}
	mem := store.Memory{
		ProjectRoot: req.ProjectRoot,
		Namespace:   req.Namespace,
		Key:         req.Key,
		ConceptType: req.ConceptType,
		Title:       req.Title,
		Description: req.Description,
		Content:     content,
		Tags:        req.Tags,
		Resource:    req.Resource,
		Status:      req.Status,
		StaleAfter:  req.StaleAfter,
		GeneratedBy: req.GeneratedBy,
		Sources:     req.Sources,
		Verified:    req.Verified,
		CreatedAt:   time.Now().UTC(),
		UpdatedAt:   time.Now().UTC(),
	}
	if err := s.Repo.Upsert(ctx, mem); err != nil {
		return nil, err
	}
	stored, err := s.Repo.Get(ctx, req.ProjectRoot, mem.Namespace, req.Key)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"key":          stored.Key,
		"namespace":    stored.Namespace,
		"project_root": stored.ProjectRoot,
		"tags":         stored.Tags,
		"updated_at":   stored.UpdatedAt.Format(time.RFC3339),
		"okf_payload":  stored.ToOKF(),
	}, nil
}

func (s *Service) Retrieve(ctx context.Context, req RetrieveRequest) (map[string]any, error) {
	if strings.TrimSpace(req.ProjectRoot) == "" {
		return nil, errors.New("'project_root' is required")
	}
	if strings.TrimSpace(req.Key) == "" {
		return nil, errors.New("'key' is required")
	}
	mem, err := s.Repo.Get(ctx, req.ProjectRoot, req.Namespace, req.Key)
	if err != nil {
		return nil, err
	}
	if mem == nil {
		return map[string]any{"found": false}, nil
	}
	return map[string]any{
		"key":          mem.Key,
		"namespace":    mem.Namespace,
		"project_root": mem.ProjectRoot,
		"tags":         mem.Tags,
		"updated_at":   mem.UpdatedAt.Format(time.RFC3339),
		"okf_payload":  mem.ToOKF(),
		"body":         mem.Content,
		"found":        true,
	}, nil
}

func (s *Service) Search(ctx context.Context, req SearchRequest) (map[string]any, error) {
	if strings.TrimSpace(req.ProjectRoot) == "" {
		return nil, errors.New("'project_root' is required")
	}
	if req.Limit <= 0 {
		req.Limit = 10
	}
	items, err := s.Repo.Search(ctx, store.SearchOptions{ProjectRoot: req.ProjectRoot, Namespace: req.Namespace, Query: req.Query, Tags: req.Tags, Limit: req.Limit})
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(items))
	for _, mem := range items {
		out = append(out, map[string]any{
			"key":          mem.Key,
			"namespace":    mem.Namespace,
			"project_root": mem.ProjectRoot,
			"tags":         mem.Tags,
			"updated_at":   mem.UpdatedAt.Format(time.RFC3339),
			"okf_payload":  mem.ToOKF(),
		})
	}
	return map[string]any{"count": len(out), "items": out}, nil
}

func (s *Service) GetLast(ctx context.Context, projectRoot, namespace string) (map[string]any, error) {
	if strings.TrimSpace(projectRoot) == "" {
		return nil, errors.New("'project_root' is required")
	}
	cp, err := s.Repo.GetCheckpoint(ctx, projectRoot, namespace)
	if err != nil {
		return nil, err
	}
	if cp == nil {
		return map[string]any{"found": false, "message": "No previous 'system/last_memory' checkpoint found for this project."}, nil
	}
	return map[string]any{"found": true, "project_root": cp.ProjectRoot, "namespace": cp.Namespace, "content": cp.Content, "summary": cp.Summary, "updated_at": cp.UpdatedAt.Format(time.RFC3339)}, nil
}

func (s *Service) UpdateLast(ctx context.Context, req UpdateLastRequest) (map[string]any, error) {
	if strings.TrimSpace(req.ProjectRoot) == "" {
		return nil, errors.New("'project_root' is required")
	}
	content, err := parseRawContent(req.Content)
	if err != nil {
		return nil, fmt.Errorf("decode checkpoint content: %w", err)
	}
	checkpoint := store.Checkpoint{
		ProjectRoot: req.ProjectRoot,
		Namespace:   req.Namespace,
		Content:     content,
		Summary:     req.Summary,
		UpdatedAt:   time.Now().UTC(),
	}
	if err := s.Repo.UpsertCheckpoint(ctx, checkpoint); err != nil {
		return nil, err
	}
	return map[string]any{"status": "updated", "project_root": req.ProjectRoot, "namespace": req.Namespace, "summary": req.Summary, "content": content, "updated_at": checkpoint.UpdatedAt.Format(time.RFC3339)}, nil
}

func (s *Service) Delete(ctx context.Context, req DeleteRequest) (map[string]any, error) {
	if strings.TrimSpace(req.ProjectRoot) == "" {
		return nil, errors.New("'project_root' is required")
	}
	if strings.TrimSpace(req.Key) == "" {
		return nil, errors.New("'key' is required")
	}
	if err := s.Repo.Delete(ctx, req.ProjectRoot, req.Namespace, req.Key); err != nil {
		return nil, err
	}
	return map[string]any{"deleted": true, "key": req.Key, "namespace": req.Namespace}, nil
}

func parseRawContent(raw json.RawMessage) (any, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return string(raw), nil
	}
	return out, nil
}
