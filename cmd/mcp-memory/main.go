package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/shoobyban/mcp-memory/internal/mcp"
	"github.com/shoobyban/mcp-memory/internal/service"
	"github.com/shoobyban/mcp-memory/internal/store"
)

func main() {
	var (
		addr   = flag.String("addr", defaultAddr(), "HTTP listen address")
		dbPath = flag.String("db", defaultDBPath(), "DuckDB database file")
	)
	flag.Parse()

	storeDB, err := store.NewDuckDBStore(*dbPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer storeDB.Close()

	svc := service.NewService(storeDB)
	server := mcp.NewServer(svc, *addr)
	if err := server.Start(); err != nil {
		log.Fatalf("server failed: %v", err)
	}
}

func defaultAddr() string {
	if v := os.Getenv("MCP_MEMORY_ADDR"); v != "" {
		return v
	}
	return ":8080"
}

func defaultDBPath() string {
	if v := os.Getenv("MCP_MEMORY_DB"); v != "" {
		return v
	}
	return fmt.Sprintf("%s/.mcp-memory/memory.duckdb", os.Getenv("HOME"))
}
