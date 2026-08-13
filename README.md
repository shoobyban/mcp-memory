# Memory MCP Server with Open Knowledge Format (OKF)

A small Go service for storing project-scoped memories in DuckDB and exposing them over HTTP and JSON-RPC. It is designed for agent-style memory: each record has a `project_root`, optional `namespace`, a unique `key`, and searchable metadata such as tags, title, description, and JSON content.

## Why OKF?

OKF here stands for Open Knowledge Format. It is a compact, human-readable representation of a memory record designed to be easy to inspect in logs, copy into notes, or pass into downstream knowledge workflows without losing structure.

This project emits an `okf_payload` alongside the normal structured response because the same memory can be useful in two ways:

- as machine-readable JSON for code and APIs
- as a readable knowledge document for humans, prompts, or other tools

The implementation serializes each memory into a YAML-like block with fields such as `type`, `title`, `key`, `namespace`, `tags`, `description`, and the content body itself. That makes the memory server more portable across agent tooling, while still keeping the underlying DuckDB record searchable and queryable.

## What it does

- Stores structured memory records in DuckDB
- Supports lookup by `project_root`, `namespace`, and `key`
- Searches by free text and tag match
- Keeps a per-project checkpoint for the latest memory state
- Exposes APIs over:
  - JSON-RPC at `/mcp`
  - REST at `/api/memories`
  - SSE at `/sse`
  - basic health endpoints at `/health` and `/api/health`

## Project layout

- `cmd/mcp-memory/main.go` — binary entrypoint and defaults
- `internal/mcp/server.go` — HTTP and JSON-RPC server
- `internal/service/service.go` — request validation and business logic
- `internal/store/store.go` — DuckDB schema and storage logic
- `internal/store/store_test.go` — round-trip and tag-search tests

## Requirements

- Go 1.26+
- A local filesystem write path for the DuckDB database

## Quick start

```bash
go mod tidy
go run ./cmd/mcp-memory
```

This starts the server on:

- `http://localhost:8080/`
- `http://localhost:8080/mcp`
- `http://localhost:8080/sse`

### Default database location

If no DB path is configured, the server writes to:

```bash
$HOME/.mcp-memory/memory.duckdb
```

### Environment variables

```bash
export MCP_MEMORY_ADDR=:8080
export MCP_MEMORY_DB="$HOME/.mcp-memory/memory.duckdb"
go run ./cmd/mcp-memory
```

You can also pass flags:

```bash
go run ./cmd/mcp-memory --addr=:8080 --db=/tmp/my-memory.duckdb
```

## Runtime behavior

### Health and stats

```bash
curl http://localhost:8080/health
curl http://localhost:8080/api/health
curl http://localhost:8080/api/stats
```

Example response:

```json
{"status":"ok","time":"2026-08-13T12:00:00Z"}
```

### Memory search via REST

```bash
curl "http://localhost:8080/api/memories?project_root=/tmp/demo&q=system/last_memory&limit=10"
```

Common query parameters:

- `project_root` — required
- `q` — free-text search
- `namespace` — optional namespace, defaults to `default`
- `limit` — optional positive integer, default `25`

### JSON-RPC endpoint

The server accepts JSON-RPC 2.0 POST requests on `/mcp`.

#### `memory_store`

```bash
curl -X POST http://localhost:8080/mcp \
  -H 'Content-Type: application/json' \
  -d '{
    "jsonrpc":"2.0",
    "id":1,
    "method":"memory_store",
    "params":{
      "project_root":"/tmp/demo",
      "namespace":"default",
      "key":"project/architecture",
      "title":"Database choice",
      "description":"The project selected DuckDB as the canonical store.",
      "content":{"database":"duckdb","reason":"fast local analytics"},
      "tags":["architecture","database"],
      "concept_type":"Agent Memory",
      "status":"stable"
    }
  }'
```

#### `memory_retrieve`

```bash
curl -X POST http://localhost:8080/mcp \
  -H 'Content-Type: application/json' \
  -d '{
    "jsonrpc":"2.0",
    "id":2,
    "method":"memory_retrieve",
    "params":{
      "project_root":"/tmp/demo",
      "namespace":"default",
      "key":"project/architecture"
    }
  }'
```

#### `memory_search`

```bash
curl -X POST http://localhost:8080/mcp \
  -H 'Content-Type: application/json' \
  -d '{
    "jsonrpc":"2.0",
    "id":3,
    "method":"memory_search",
    "params":{
      "project_root":"/tmp/demo",
      "query":"DuckDB",
      "namespace":"default",
      "limit":10
    }
  }'
```

#### `memory_get_last`

```bash
curl -X POST http://localhost:8080/mcp \
  -H 'Content-Type: application/json' \
  -d '{
    "jsonrpc":"2.0",
    "id":4,
    "method":"memory_get_last",
    "params":{
      "project_root":"/tmp/demo",
      "namespace":"system"
    }
  }'
```

#### `memory_update_last`

```bash
curl -X POST http://localhost:8080/mcp \
  -H 'Content-Type: application/json' \
  -d '{
    "jsonrpc":"2.0",
    "id":5,
    "method":"memory_update_last",
    "params":{
      "project_root":"/tmp/demo",
      "namespace":"system",
      "summary":"Latest memory checkpoint",
      "content":{"last_memory":"project/architecture"}
    }
  }'
```

#### `memory_delete`

```bash
curl -X POST http://localhost:8080/mcp \
  -H 'Content-Type: application/json' \
  -d '{
    "jsonrpc":"2.0",
    "id":6,
    "method":"memory_delete",
    "params":{
      "project_root":"/tmp/demo",
      "namespace":"default",
      "key":"project/architecture"
    }
  }'
```

## Data model

Each memory record is stored with these fields:

- `project_root` — root directory associated with the record
- `namespace` — logical bucket such as `default`, `system`, or a custom namespace
- `key` — unique memory identifier within a project + namespace
- `concept_type` — default: `Agent Memory`
- `title` — short human-readable label
- `description` — optional summary
- `content` — any JSON value or string payload
- `tags` — array of strings used for filtering
- `resource`, `status`, `stale_after`, `generated_by` — optional metadata
- `sources`, `verified` — optional JSON metadata
- `created_at`, `updated_at` — timestamps

## Checkpoints

The store also keeps a single checkpoint per `(project_root, namespace)`. This is meant to persist the latest state of a project memory namespace, such as `system/last_memory`.

The checkpoint schema includes:

- `project_root`
- `namespace`
- `content`
- `summary`
- `updated_at`

## Search semantics

The search layer does two things:

1. Applies a case-insensitive text match across the memory key, title, description, content, and tags.
2. Applies an AND filter for any requested tags.

This means:

```go
SearchOptions{ProjectRoot: "/tmp/demo", Query: "duckdb", Tags: []string{"database"}}
```

matches records that contain both the text "duckdb" and the tag `database`.

## SSE endpoint

The `/sse` endpoint emits a `connected` event immediately and then a `ping` event every 15 seconds.

```bash
curl -N http://localhost:8080/sse
```

## Database schema

The service initializes these tables in DuckDB:

- `memories`
- `checkpoints`

`memories` is keyed by `(project_root, namespace, key)`.
`checkpoints` is keyed by `(project_root, namespace)`.

## Development

Run the test suite:

```bash
go test ./...
```

Run the server locally:

```bash
go run ./cmd/mcp-memory
```

## Notes

- All memory operations require `project_root`.
- `namespace` defaults to `default` when omitted.
- `key` is required for store/retrieve/delete calls.
- The default HTTP bind address is `:8080`.
- `memory_search` treats `limit <= 0` as a default of `10`.

## Example use case

This server is useful for agent memory that needs to persist project state across sessions, such as:

- latest architecture notes
- code review summaries
- recovered context for multi-step tasks
- searchable tags for project knowledge

If you want a local-first memory layer for an agent or CLI workflow, this project is a simple place to start.
