package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/aquaxs1/logy/internal/modbuilder"
)

func (s *Server) handleTraffic(w http.ResponseWriter, r *http.Request) {
	if s.Net == nil {
		writeJSON(w, http.StatusOK, map[string]any{"supported": false})
		return
	}
	writeJSON(w, http.StatusOK, s.Net.Snapshot())
}

func (s *Server) handleModBuilder(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"variants": modbuilder.Variants(),
		"targets":  modbuilder.Targets(s.Manager.Config().ServerDirs),
		"defaults": modbuilder.DefaultOptions(),
	})
}

type installReq struct {
	Dir     string             `json:"dir"`
	Name    string             `json:"name"`
	Kind    string             `json:"kind"`
	Variant string             `json:"variant"`
	Options modbuilder.Options `json:"options"`
}

// handleModInstall builds the mod with the chosen options, installs it and
// makes sure Logy shows the packet log (and the server log for servers).
func (s *Server) handleModInstall(w http.ResponseWriter, r *http.Request) {
	var req installReq
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Dir == "" {
		writeErr(w, http.StatusBadRequest, errors.New("kein Zielordner angegeben"))
		return
	}
	if st, err := os.Stat(req.Dir); err != nil || !st.IsDir() {
		writeErr(w, http.StatusBadRequest, errors.New("Zielordner existiert nicht: "+req.Dir))
		return
	}
	jar, logPath, err := modbuilder.Install(req.Dir, req.Variant, req.Options)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	res := map[string]any{"jar": jar, "log": logPath}
	if req.Kind == "server" {
		s.Manager.AddServerDir(req.Dir)
		name := "Minecraft-Server"
		if req.Name != "" {
			name = "Server " + req.Name
		}
		src, added, err := s.Manager.EnsureSource(name, []string{
			filepath.Join(req.Dir, "logs", "latest.log"), logPath})
		if err == nil {
			res["source"], res["sourceAdded"] = src, added
		}
	} else if !isDefaultMinecraft(req.Dir) {
		// Launcher-Instanzen: eigener Reiter (der Standardordner gehört zum Minecraft-Reiter).
		name := "Minecraft"
		if req.Name != "" {
			name = "Minecraft · " + req.Name
		}
		src, added, err := s.Manager.EnsureSource(name, []string{
			filepath.Join(req.Dir, "logs", "latest.log"), logPath})
		if err == nil {
			res["source"], res["sourceAdded"] = src, added
		}
	}
	writeJSON(w, http.StatusOK, res)
}

func isDefaultMinecraft(dir string) bool {
	return strings.EqualFold(filepath.Base(filepath.Clean(dir)), ".minecraft")
}

func (s *Server) handleModUninstall(w http.ResponseWriter, r *http.Request) {
	var req installReq
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := modbuilder.Uninstall(req.Dir); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleModTarget(w http.ResponseWriter, r *http.Request) {
	var req installReq
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if st, err := os.Stat(req.Dir); err != nil || !st.IsDir() {
		writeErr(w, http.StatusBadRequest, errors.New("Ordner existiert nicht"))
		return
	}
	s.Manager.AddServerDir(req.Dir)
	writeJSON(w, http.StatusOK, modbuilder.Targets(s.Manager.Config().ServerDirs))
}

func (s *Server) handleModDownload(w http.ResponseWriter, r *http.Request) {
	opt := modbuilder.DefaultOptions()
	if o := r.URL.Query().Get("options"); o != "" {
		if err := json.Unmarshal([]byte(o), &opt); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	data, name, err := modbuilder.Build(r.URL.Query().Get("variant"), opt)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Content-Type", "application/java-archive")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	_, _ = w.Write(data)
}
