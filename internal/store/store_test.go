package store

import (
	"context"
	"testing"
	"time"
)

func TestStoreRoundTripAndSearch(t *testing.T) {
	db, err := NewDuckDBStore("testdata/test_roundtrip.duckdb")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	mem := Memory{
		Key:         "project/architecture",
		Namespace:   "default",
		ProjectRoot: "/tmp/example",
		Content:     "DuckDB is the canonical storage layer.",
		Tags:        []string{"architecture", "database"},
		Title:       "Database choice",
		ConceptType: "Agent Memory",
		Status:      "stable",
		CreatedAt:   time.Now().UTC(),
		UpdatedAt:   time.Now().UTC(),
	}

	if err := db.Upsert(ctx, mem); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	got, err := db.Get(ctx, mem.ProjectRoot, mem.Namespace, mem.Key)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Key != mem.Key {
		t.Fatalf("expected key %q, got %q", mem.Key, got.Key)
	}

	results, err := db.Search(ctx, SearchOptions{ProjectRoot: mem.ProjectRoot, Namespace: mem.Namespace, Query: "DuckDB"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
}

func TestSearchRequiresAllRequestedTags(t *testing.T) {
	db, err := NewDuckDBStore("testdata/test_tags.duckdb")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	mem := Memory{
		Key:         "project/tags",
		Namespace:   "default",
		ProjectRoot: "/tmp/tag-search",
		Content:     "Must include both tags.",
		Tags:        []string{"architecture", "database"},
		Title:       "Search filter test",
		ConceptType: "Agent Memory",
		Status:      "stable",
		CreatedAt:   time.Now().UTC(),
		UpdatedAt:   time.Now().UTC(),
	}

	if err := db.Upsert(ctx, mem); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	results, err := db.Search(ctx, SearchOptions{ProjectRoot: mem.ProjectRoot, Tags: []string{"architecture", "database", "search"}, Limit: 10})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("expected 0 results when one tag is missing, got %d", len(results))
	}

	results, err = db.Search(ctx, SearchOptions{ProjectRoot: mem.ProjectRoot, Tags: []string{"architecture", "database"}, Limit: 10})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result for complete tag match, got %d", len(results))
	}
}
