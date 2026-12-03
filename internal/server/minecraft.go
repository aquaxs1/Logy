package server

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/aquaxs1/logy/internal/mclive"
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
	if _, port, err := net.SplitHostPort(s.Addr); err == nil {
		req.Options.LogyPort, _ = strconv.Atoi(port)
	}
	req.Options.LiveLink = true
	jar, logPath, err := modbuilder.Install(req.Dir, req.Variant, req.Options)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Kind == "server" {
		s.Manager.AddServerDir(req.Dir)
	}
	// Die Mod meldet sich beim Start selbst bei Logy (Reiter "Minecraft").
	writeJSON(w, http.StatusOK, map[string]any{"jar": jar, "log": logPath, "tab": mclive.SourceName})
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
