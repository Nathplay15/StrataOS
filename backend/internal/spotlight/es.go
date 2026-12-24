package spotlight

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Index is the name Samba is told to query ("elasticsearch:index").
const Index = "strataos"

// Addr is where the endpoint listens: the loopback interface only, on a
// port no Elasticsearch of an app container would take by default.
const Addr = "127.0.0.1:9230"

// MaxResults bounds the paths one query returns.
const MaxResults = 1000

// Search returns the paths below scope (a shared folder or a folder in it)
// matching the query, best first, at most max.
type Search func(ctx context.Context, scope string, q Node, max int) ([]string, error)

// Request is the part of an Elasticsearch _search body Samba sends.
type Request struct {
	From  int
	Size  int
	Scope string // prefix of path.real, without its trailing "/"
	Query string // query_string.query
}

// ParseRequest reads the JSON body of a _search request.
func ParseRequest(body []byte) (Request, error) {
	var raw struct {
		From  int             `json:"from"`
		Size  *int            `json:"size"`
		Query json.RawMessage `json:"query"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return Request{}, err
	}
	req := Request{From: raw.From, Size: 10}
	if raw.Size != nil {
		req.Size = *raw.Size
	}
	if req.From < 0 || req.Size < 0 || req.Size > 10000 {
		return Request{}, errors.New("invalid from or size")
	}
	var q any
	if err := json.Unmarshal(raw.Query, &q); err != nil {
		return Request{}, err
	}
	walk(q, &req, 0)
	if req.Query == "" {
		return Request{}, errors.New("no query_string")
	}
	return req, nil
}

// walk finds the query_string and the path.real prefix filter anywhere in
// the query (Samba nests them in a bool query).
func walk(v any, req *Request, depth int) {
	if depth > 16 {
		return
	}
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			switch k {
			case "query_string":
				if m, ok := x.(map[string]any); ok {
					if s, ok := m["query"].(string); ok && req.Query == "" {
						req.Query = s
					}
				}
			case "prefix":
				if m, ok := x.(map[string]any); ok {
					switch p := m["path.real"].(type) {
					case string:
						req.Scope = p
					case map[string]any: // {"path.real": {"value": "…"}}
						if s, ok := p["value"].(string); ok {
							req.Scope = s
						}
					}
				}
			default:
				walk(x, req, depth+1)
			}
		}
	case []any:
		for _, x := range v {
			walk(x, req, depth+1)
		}
	}
	req.Scope = strings.TrimSuffix(req.Scope, "/")
}

// Response is the answer to a _search, in the Elasticsearch 7 format Samba
// reads (hits.total.value and hits.hits[]._source.path.real).
func Response(paths []string, total int) []byte {
	type source struct {
		Path struct {
			Real string `json:"real"`
		} `json:"path"`
	}
	type hit struct {
		Index  string  `json:"_index"`
		ID     string  `json:"_id"`
		Score  float64 `json:"_score"`
		Source source  `json:"_source"`
	}
	hits := make([]hit, 0, len(paths))
	for i, p := range paths {
		h := hit{Index: Index, ID: strconv.Itoa(i), Score: 1}
		h.Source.Path.Real = p
		hits = append(hits, h)
	}
	out := map[string]any{
		"took": 1, "timed_out": false,
		"_shards": map[string]int{"total": 1, "successful": 1, "skipped": 0, "failed": 0},
		"hits": map[string]any{
			"total":     map[string]any{"value": total, "relation": "eq"},
			"max_score": 1.0,
			"hits":      hits,
		},
	}
	b, _ := json.Marshal(out)
	return b
}

// Server is the Elasticsearch-compatible endpoint.
type Server struct {
	Search Search
	// Allowed tells whether the client of a connection (remote address of
	// the TCP connection) may query: only the Samba daemon, running as root.
	Allowed func(remote string) bool
	// Enabled is false while Spotlight is turned off in the settings.
	Enabled func() bool

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	paths []string
	at    time.Time
}

// cacheFor keeps a result while Samba fetches it page after page (and the
// Finder repeats the query as the user types).
const cacheFor = 90 * time.Second

func (s *Server) results(ctx context.Context, req Request) ([]string, error) {
	key := req.Scope + "\x00" + req.Query
	now := time.Now()
	s.mu.Lock()
	if c, ok := s.cache[key]; ok && now.Sub(c.at) < cacheFor {
		s.mu.Unlock()
		return c.paths, nil
	}
	s.mu.Unlock()
	n, err := Parse(req.Query)
	if err != nil {
		return nil, err
	}
	paths, err := s.Search(ctx, req.Scope, n, MaxResults)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.cache == nil || len(s.cache) > 64 {
		s.cache = map[string]cached{}
	}
	s.cache[key] = cached{paths, now}
	s.mu.Unlock()
	return paths, nil
}

func writeJSON(w http.ResponseWriter, status int, b []byte) {
	w.Header().Set("Content-Type", "application/json; charset=UTF-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func errorBody(kind, reason string) []byte {
	b, _ := json.Marshal(map[string]any{"error": map[string]any{"type": kind, "reason": reason}, "status": 400})
	return b
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.Allowed != nil && !s.Allowed(r.RemoteAddr) {
		writeJSON(w, http.StatusForbidden, errorBody("security_exception", "forbidden"))
		return
	}
	if s.Enabled != nil && !s.Enabled() {
		writeJSON(w, http.StatusServiceUnavailable, errorBody("unavailable", "Spotlight search is turned off"))
		return
	}
	path := strings.Trim(r.URL.Path, "/")
	if path == "" && r.Method == http.MethodGet {
		b, _ := json.Marshal(map[string]any{"name": "strataos", "tagline": "You Know, for Search", "version": map[string]string{"number": "7.10.2", "distribution": "strataos"}})
		writeJSON(w, http.StatusOK, b)
		return
	}
	index, op, ok := strings.Cut(path, "/")
	if !ok || op != "_search" || (index != Index && index != "_all") || (r.Method != http.MethodPost && r.Method != http.MethodGet) {
		writeJSON(w, http.StatusNotFound, errorBody("index_not_found_exception", "no such index or operation"))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody("parse_exception", "unreadable body"))
		return
	}
	req, err := ParseRequest(body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody("parse_exception", err.Error()))
		return
	}
	if req.Scope == "" || !strings.HasPrefix(req.Scope, "/") {
		writeJSON(w, http.StatusBadRequest, errorBody("parse_exception", "a path.real prefix is required"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	paths, err := s.results(ctx, req)
	if err != nil {
		slog.Debug("spotlight query", "query", req.Query, "err", err)
		writeJSON(w, http.StatusBadRequest, errorBody("query_shard_exception", err.Error()))
		return
	}
	total := len(paths)
	from := min(req.From, total)
	end := min(from+req.Size, total)
	writeJSON(w, http.StatusOK, Response(paths[from:end], total))
}

// Serve listens on addr and answers until ctx ends.
func (s *Server) Serve(ctx context.Context, addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 10 * time.Minute}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
