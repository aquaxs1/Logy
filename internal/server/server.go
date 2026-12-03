// Package server provides the web UI, the REST API and the MCP HTTP endpoint.
package server

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/aquaxs1/logy/internal/agent"
	"github.com/aquaxs1/logy/internal/archive"
	"github.com/aquaxs1/logy/internal/collect"
	"github.com/aquaxs1/logy/internal/config"
	"github.com/aquaxs1/logy/internal/logs"
	"github.com/aquaxs1/logy/internal/mclive"
	"github.com/aquaxs1/logy/internal/netmon"
)

//go:embed web
var webFS embed.FS

func init() {
	// Schriften der Oberfläche (nicht in Gos eingebauter MIME-Tabelle).
	_ = mime.AddExtensionType(".woff2", "font/woff2")
}

// Server bundles everything the HTTP layer needs.
type Server struct {
	Store   *logs.Store
	Manager *collect.Manager
	MCP     *agent.Server
	Archive *archive.Archive
	Net     *netmon.Monitor
	MC      *mclive.Hub
	Version string
	Addr    string // e.g. 127.0.0.1:7878
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(webFS, "web")
	mux.Handle("GET /", http.FileServer(http.FS(static)))
	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.HandleFunc("GET /index.html", s.handleIndex)

	mux.HandleFunc("GET /api/info", s.handleInfo)
	mux.HandleFunc("GET /api/sources", s.handleSources)
	mux.HandleFunc("POST /api/sources", s.handleAddSource)
	mux.HandleFunc("PUT /api/sources/{id}", s.handleUpdateSource)
	mux.HandleFunc("DELETE /api/sources/{id}", s.handleRemoveSource)
	mux.HandleFunc("POST /api/find-files", s.handleFindFiles)
	mux.HandleFunc("GET /api/logs", s.handleLogs)
	mux.HandleFunc("GET /api/logs/{id}/context", s.handleContext)
	mux.HandleFunc("GET /api/export", s.handleExport)
	mux.HandleFunc("GET /api/stats", s.handleStats)
	mux.HandleFunc("GET /api/stream", s.handleStream)
	mux.HandleFunc("GET /api/icons/{id}", s.handleIcon)
	mux.HandleFunc("POST /api/sources/{id}/paths", s.handleConvertAuto)
	mux.HandleFunc("GET /api/installed", s.handleInstalled)
	mux.HandleFunc("GET /api/installed/{id}/icon", s.handleInstalledIcon)
	mux.HandleFunc("GET /api/installed/{id}/discover", s.handleInstalledDiscover)
	mux.HandleFunc("POST /api/installed/{id}", s.handleInstalledAdd)
	mux.HandleFunc("GET /api/fs", s.handleFS)
	mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
	mux.HandleFunc("GET /api/traffic", s.handleTraffic)
	mux.HandleFunc("POST /api/minecraft/events", s.MC.HandleEvents)
	mux.HandleFunc("GET /api/minecraft", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"sessions": s.MC.Sessions()})
	})
	mux.HandleFunc("GET /api/modbuilder", s.handleModBuilder)
	mux.HandleFunc("POST /api/modbuilder/install", s.handleModInstall)
	mux.HandleFunc("POST /api/modbuilder/uninstall", s.handleModUninstall)
	mux.HandleFunc("POST /api/modbuilder/target", s.handleModTarget)
	mux.HandleFunc("GET /api/modbuilder/download", s.handleModDownload)
	mux.HandleFunc("GET /api/archive", s.handleArchiveList)
	mux.HandleFunc("DELETE /api/archive/{id}", s.handleArchiveDelete)

	mux.HandleFunc("POST /mcp", s.handleMCP)
	mux.HandleFunc("GET /mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", "POST")
		http.Error(w, "SSE-Stream wird nicht unterstützt; bitte POST verwenden.", http.StatusMethodNotAllowed)
	})
	mux.HandleFunc("DELETE /mcp", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	return localOnly(mux)
}

// handleIndex serves the page with the icon sprite inlined, so icons are
// available immediately.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	page, _ := webFS.ReadFile("web/index.html")
	sprite, _ := webFS.ReadFile("web/icons.svg")
	page = bytes.Replace(page, []byte(`<div id="sprite"></div>`), sprite, 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(page)
}

// localOnly rejects requests whose Host or Origin is not local, protecting
// against DNS rebinding attacks from websites in the user's browser.
func localOnly(next http.Handler) http.Handler {
	isLocal := func(host string) bool {
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.Trim(host, "[]")
		return host == "localhost" || host == "127.0.0.1" || host == "::1"
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLocal(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "null" {
			u := strings.TrimPrefix(strings.TrimPrefix(o, "http://"), "https://")
			if !isLocal(u) {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	exe, _ := os.Executable()
	cfg := s.Manager.Config()
	writeJSON(w, http.StatusOK, map[string]any{
		"version":    s.Version,
		"mcpUrl":     "http://" + s.Addr + "/mcp",
		"executable": exe,
		"configPath": config.DefaultPath(),
		"configDir":  config.Dir(),
		"tools":      agent.ToolNames(),
		"maxEntries": cfg.MaxEntries,
		"platform":   runtime.GOOS,
		"started":    s.Archive.Started,
	})
}

func (s *Server) handleSources(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Manager.Sources())
}

func (s *Server) handleAddSource(w http.ResponseWriter, r *http.Request) {
	var src config.Source
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&src); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	out, err := s.Manager.AddSource(src)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleUpdateSource(w http.ResponseWriter, r *http.Request) {
	var src config.Source
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&src); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	src.ID = r.PathValue("id")
	out, err := s.Manager.UpdateSource(src)
	if errors.Is(err, collect.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	} else if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRemoveSource(w http.ResponseWriter, r *http.Request) {
	if err := s.Manager.RemoveSource(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleFindFiles(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths []string `json:"paths"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": collect.ResolvePaths(req.Paths, 50)})
}

// filterFromQuery builds a filter from URL parameters:
// sources, levels (comma separated), minLevel, q, regex, case, since, until, limit, offset.
func filterFromQuery(r *http.Request) (logs.Filter, error) {
	q := r.URL.Query()
	split := func(k string) []string {
		v := q.Get(k)
		if v == "" {
			return nil
		}
		return strings.Split(v, ",")
	}
	f := logs.Filter{
		Sources:       split("sources"),
		Levels:        split("levels"),
		MinLevel:      q.Get("minLevel"),
		Channel:       q.Get("channel"),
		Search:        q.Get("q"),
		Regex:         q.Get("regex") == "1" || q.Get("regex") == "true",
		CaseSensitive: q.Get("case") == "1" || q.Get("case") == "true",
	}
	var err error
	if f.Since, err = logs.ParseTimeArg(q.Get("since")); err != nil {
		return f, err
	}
	if f.Until, err = logs.ParseTimeArg(q.Get("until")); err != nil {
		return f, err
	}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	f.Offset, _ = strconv.Atoi(q.Get("offset"))
	return f, nil
}

// storeFor returns the live store or, with ?archive=<id>, an archived session.
func (s *Server) storeFor(r *http.Request) (*logs.Store, error) {
	if id := r.URL.Query().Get("archive"); id != "" {
		if s.Archive == nil {
			return nil, errors.New("Archiv nicht verfügbar")
		}
		return s.Archive.Load(id)
	}
	return s.Store, nil
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	store, err := s.storeFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	f, err := filterFromQuery(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if f.Limit <= 0 || f.Limit > 20000 {
		f.Limit = 2000
	}
	res, err := store.Query(f)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if res.Entries == nil {
		res.Entries = []logs.Entry{}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleContext(w http.ResponseWriter, r *http.Request) {
	store, err := s.storeFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	n, _ := strconv.Atoi(r.URL.Query().Get("n"))
	if n <= 0 {
		n = 25
	}
	entries, ok := store.Context(id, n, n)
	if !ok {
		writeErr(w, http.StatusNotFound, fmt.Errorf("Eintrag #%d nicht gefunden", id))
		return
	}
	writeJSON(w, http.StatusOK, entries)
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	store, err := s.storeFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	f, err := filterFromQuery(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "txt"
	}
	res, err := store.Query(f)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	name := r.URL.Query().Get("name")
	if name == "" {
		name = "logy"
	}
	name = strings.Map(func(r rune) rune {
		if r == '"' || r == '/' || r == '\\' || r < 32 {
			return '_'
		}
		return r
	}, name)
	w.Header().Set("Content-Type", logs.ContentType(format))
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.%s"`, name, time.Now().Format("2006-01-02_15-04-05"), format))
	if err := logs.Export(w, res.Entries, format); err != nil {
		writeErr(w, http.StatusBadRequest, err)
	}
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	store, err := s.storeFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": store.Len(), "sources": store.Stats()})
}

// handleStream pushes new entries to the browser via Server-Sent Events.
func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	ch, cancel := s.Store.Subscribe()
	defer cancel()
	fmt.Fprint(w, ": connected\n\n")
	fl.Flush()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	var pending []logs.Entry
	for {
		select {
		case <-r.Context().Done():
			return
		case batch := <-ch:
			pending = append(pending, batch...)
			if len(pending) > 5000 {
				pending = pending[len(pending)-5000:]
			}
		case <-tick.C:
			if len(pending) == 0 {
				continue
			}
			b, _ := json.Marshal(pending)
			pending = pending[:0]
			fmt.Fprintf(w, "event: entries\ndata: %s\n\n", b)
			fl.Flush()
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	resp := s.MCP.HandleMessage(body)
	if resp == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(resp)
}
