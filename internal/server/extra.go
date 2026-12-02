package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/aquaxs1/logy/internal/collect"
)

func (s *Server) handleIcon(w http.ResponseWriter, r *http.Request) {
	p, ct, ok := s.Manager.IconPath(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "max-age=3600")
	if ct == "image/svg+xml" {
		// Icons from third-party themes: never allow scripts.
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	}
	http.ServeFile(w, r, p)
}

func decode(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v)
}

func (s *Server) handleConvertAuto(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths []string `json:"paths"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	src, err := s.Manager.ConvertAuto(r.PathValue("id"), req.Paths)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, src)
}

func (s *Server) handleInstalled(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Manager.InstalledApps())
}

func (s *Server) handleInstalledIcon(w http.ResponseWriter, r *http.Request) {
	data, ct, err := s.Manager.InstalledIcon(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "max-age=3600")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	_, _ = w.Write(data)
}

func (s *Server) handleInstalledDiscover(w http.ResponseWriter, r *http.Request) {
	a, paths, err := s.Manager.DiscoverInstalled(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"app": a, "paths": paths, "files": collect.ResolvePaths(paths, 20)})
}

func (s *Server) handleInstalledAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths []string `json:"paths"`
	}
	_ = decode(r, &req)
	src, err := s.Manager.AddInstalled(r.PathValue("id"), req.Paths)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, src)
}

type fsEntry struct {
	Name  string    `json:"name"`
	Path  string    `json:"path"`
	Dir   bool      `json:"dir"`
	Size  int64     `json:"size"`
	Mtime time.Time `json:"mtime"`
}

// handleFS lists a directory for the built-in file/folder picker.
func (s *Server) handleFS(w http.ResponseWriter, r *http.Request) {
	home, _ := os.UserHomeDir()
	var roots []fsEntry
	if runtime.GOOS == "windows" {
		for c := 'A'; c <= 'Z'; c++ {
			d := string(c) + `:\`
			if _, err := os.Stat(d); err == nil {
				roots = append(roots, fsEntry{Name: d, Path: d, Dir: true})
			}
		}
	} else {
		roots = append(roots, fsEntry{Name: "/", Path: "/", Dir: true})
	}
	if home != "" {
		roots = append([]fsEntry{{Name: "Benutzerordner", Path: home, Dir: true}}, roots...)
	}
	p := r.URL.Query().Get("path")
	if p == "" {
		p = home
	}
	p = filepath.Clean(p)
	list, err := os.ReadDir(p)
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("Ordner kann nicht gelesen werden: "+p))
		return
	}
	entries := make([]fsEntry, 0, len(list))
	for _, e := range list {
		info, err := e.Info()
		if err != nil {
			continue
		}
		isDir := e.IsDir()
		if info.Mode()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(p, e.Name())); err == nil {
				isDir = st.IsDir()
			}
		}
		entries = append(entries, fsEntry{Name: e.Name(), Path: filepath.Join(p, e.Name()), Dir: isDir, Size: info.Size(), Mtime: info.ModTime()})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Dir != entries[j].Dir {
			return entries[i].Dir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	parent := filepath.Dir(p)
	if parent == p {
		parent = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": p, "parent": parent, "entries": entries, "roots": roots, "sep": string(filepath.Separator)})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Manager.Settings())
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var st collect.Settings
	if err := decode(r, &st); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	out, err := s.Manager.SetSettings(st)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if s.Archive != nil {
		s.Archive.Retention = time.Duration(out.ArchiveDays) * 24 * time.Hour
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleArchiveList(w http.ResponseWriter, r *http.Request) {
	if s.Archive == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	writeJSON(w, http.StatusOK, s.Archive.List())
}

func (s *Server) handleArchiveDelete(w http.ResponseWriter, r *http.Request) {
	if s.Archive == nil {
		http.NotFound(w, r)
		return
	}
	if err := s.Archive.Delete(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
