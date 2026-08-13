package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/shoobyban/mcp-memory/internal/service"
)

type Server struct {
	Service *service.Service
	Addr    string
}

func NewServer(service *service.Service, addr string) *Server {
	if addr == "" {
		addr = ":8080"
	}
	return &Server{Service: service, Addr: addr}
}

func (s *Server) Start() error {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.healthHandler)
	mux.HandleFunc("/api/health", s.healthHandler)
	mux.HandleFunc("/api/stats", s.statsHandler)
	mux.HandleFunc("/api/memories", s.apiMemoryHandler)
	mux.HandleFunc("/mcp", s.mcpHandler)
	mux.HandleFunc("/sse", s.sseHandler)
	mux.HandleFunc("/", s.indexHandler)

	srv := &http.Server{
		Addr:              s.Addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       30 * time.Second,
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-stop
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	log.Printf("mcp-memory listening on %s", s.Addr)
	return srv.ListenAndServe()
}

func (s *Server) healthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "time": time.Now().UTC().Format(time.RFC3339)})
}

func (s *Server) statsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "transport": "streamable-http+sse"})
}

func (s *Server) apiMemoryHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	query := r.URL.Query()
	req := service.SearchRequest{
		ProjectRoot: query.Get("project_root"),
		Query:       query.Get("q"),
		Namespace:   query.Get("namespace"),
		Limit:       25,
	}
	if query.Get("limit") != "" {
		limit, err := strconv.Atoi(query.Get("limit"))
		if err != nil || limit <= 0 {
			http.Error(w, "limit must be a positive integer", http.StatusBadRequest)
			return
		}
		req.Limit = limit
	}
	res, err := s.Service.Search(r.Context(), req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(res)
}

func (s *Server) mcpHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      any             `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondJSONError(w, req.ID, -32600, "invalid json: "+err.Error())
		return
	}
	result, err := dispatch(s.Service, req.Method, req.Params)
	if err != nil {
		respondJSONError(w, req.ID, -32603, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
}

func (s *Server) sseHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	_, _ = fmt.Fprintf(w, "event: connected\ndata: %s\n\n", `{"status":"ok","transport":"sse"}`)
	flusher.Flush()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			_, _ = fmt.Fprintf(w, "event: ping\ndata: %s\n\n", fmt.Sprintf(`{"ts":"%s"}`, time.Now().UTC().Format(time.RFC3339)))
			flusher.Flush()
		}
	}
}

func (s *Server) indexHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	page := `<!doctype html><html><head><meta charset="utf-8"><title>MCP Memory</title><style>body{font-family:system-ui,sans-serif;max-width:900px;margin:2rem auto;padding:1rem;color:#111;background:#f7f7f7}h1{margin-bottom:0.5rem}pre{white-space:pre-wrap;background:#fff;padding:1rem;border-radius:8px;border:1px solid #ddd}.row{margin:1rem 0}.label{display:block;margin-bottom:0.5rem;font-size:0.8rem;font-weight:600}</style></head><body><h1>MCP Memory</h1><p>Go + DuckDB memory server with Streamable HTTP + SSE.</p><div class="row"><label class="label" for="q">Search memories</label><input id="q" style="width:100%;padding:.75rem" value="system/last_memory"></div><button id="searchBtn" style="padding:.75rem 1rem">Search</button><pre id="out">Loading...</pre><script>const qs=document.getElementById('q');const out=document.getElementById('out');document.getElementById('searchBtn').addEventListener('click',async()=>{const q=encodeURIComponent(qs.value);const res=await fetch('/api/memories?project_root='+encodeURIComponent('/tmp/demo')+'&q='+q+'&limit=10');const data=await res.json();out.textContent=JSON.stringify(data,null,2);});fetch('/api/health').then(r=>r.json()).then(d=>{out.textContent=JSON.stringify(d,null,2);});</script></body></html>`
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(page))
}

func dispatch(svc *service.Service, method string, raw json.RawMessage) (any, error) {
	if svc == nil {
		return nil, fmt.Errorf("service not initialized")
	}
	method = strings.TrimSpace(method)
	switch method {
	case "memory_store":
		var req service.StoreRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		return svc.Store(context.Background(), req)
	case "memory_retrieve":
		var req service.RetrieveRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		return svc.Retrieve(context.Background(), req)
	case "memory_search":
		var req service.SearchRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		return svc.Search(context.Background(), req)
	case "memory_get_last":
		var req struct {
			ProjectRoot string `json:"project_root"`
			Namespace   string `json:"namespace"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		return svc.GetLast(context.Background(), req.ProjectRoot, req.Namespace)
	case "memory_update_last":
		var req service.UpdateLastRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		return svc.UpdateLast(context.Background(), req)
	case "memory_delete":
		var req service.DeleteRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		return svc.Delete(context.Background(), req)
	default:
		return nil, fmt.Errorf("unsupported method: %s", method)
	}
}

func respondJSONError(w http.ResponseWriter, id any, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}})
}
