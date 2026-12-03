// Package agent exposes Logy's functionality to AI agents via the Model
// Context Protocol (MCP), using JSON-RPC 2.0 over HTTP or stdio.
package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/aquaxs1/logy/internal/archive"
	"github.com/aquaxs1/logy/internal/collect"
	"github.com/aquaxs1/logy/internal/config"
	"github.com/aquaxs1/logy/internal/logs"
	"github.com/aquaxs1/logy/internal/mclive"
	"github.com/aquaxs1/logy/internal/modbuilder"
	"github.com/aquaxs1/logy/internal/netmon"
)

// ProtocolVersions supported by this server, newest first.
var ProtocolVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

// Server handles MCP requests.
type Server struct {
	Store   *logs.Store
	Manager *collect.Manager
	Archive *archive.Archive
	Net     *netmon.Monitor
	MC      *mclive.Hub
	Version string
}

// Request is a JSON-RPC 2.0 request or notification.
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// Response is a JSON-RPC 2.0 response.
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCError is a JSON-RPC error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// HandleMessage processes one raw JSON-RPC message (single or batch) and
// returns the encoded response, or nil for notifications.
func (s *Server) HandleMessage(raw []byte) []byte {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil
	}
	if raw[0] == '[' {
		var batch []json.RawMessage
		if err := json.Unmarshal(raw, &batch); err != nil {
			return mustJSON(Response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &RPCError{-32700, "Parse error"}})
		}
		var out []json.RawMessage
		for _, m := range batch {
			if r := s.HandleMessage(m); r != nil {
				out = append(out, r)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return mustJSON(out)
	}
	var req Request
	if err := json.Unmarshal(raw, &req); err != nil {
		return mustJSON(Response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &RPCError{-32700, "Parse error"}})
	}
	if len(req.ID) == 0 { // notification
		return nil
	}
	result, rpcErr := s.dispatch(req)
	return mustJSON(Response{JSONRPC: "2.0", ID: req.ID, Result: result, Error: rpcErr})
}

func (s *Server) dispatch(req Request) (any, *RPCError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		ver := ProtocolVersions[0]
		for _, v := range ProtocolVersions {
			if v == p.ProtocolVersion {
				ver = v
			}
		}
		return map[string]any{
			"protocolVersion": ver,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "logy", "title": "Logy", "version": s.Version},
			"instructions": "Logy sammelt automatisch die Logs aller geöffneten Anwendungen (z.B. Firefox, Roblox, Minecraft) und des Betriebssystems. " +
				"Die Live-Ansicht enthält nur die aktuelle Sitzung; frühere Sitzungen liegen im Archiv (list_archives, Parameter archive). " +
				"Starte mit list_sources oder summarize_problems, suche dann mit query_logs und nutze get_log_context für Details.",
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": toolDefs()}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &RPCError{-32602, "Invalid params"}
		}
		if len(p.Arguments) == 0 || string(p.Arguments) == "null" {
			p.Arguments = json.RawMessage("{}")
		}
		text, err := s.CallTool(p.Name, p.Arguments)
		if err != nil {
			return map[string]any{"content": []any{map[string]any{"type": "text", "text": "Fehler: " + err.Error()}}, "isError": true}, nil
		}
		return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}, nil
	default:
		return nil, &RPCError{-32601, "Method not found: " + req.Method}
	}
}

// ---- tool definitions ----------------------------------------------------

func obj(props map[string]any, required ...string) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func num(desc string) map[string]any { return map[string]any{"type": "integer", "description": desc} }
func boolean(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}
func strList(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}

func filterProps() map[string]any {
	return map[string]any{
		"sources":        strList("Quellen-IDs (siehe list_sources), z.B. [\"minecraft\", \"system\"]. Leer = alle."),
		"levels":         strList("Exakte Level: trace, debug, info, warn, error, fatal."),
		"min_level":      str("Mindest-Level, z.B. \"warn\" liefert warn, error und fatal."),
		"search":         str("Suchtext (Teilstring) oder regulärer Ausdruck, wenn regex=true."),
		"regex":          boolean("search als regulären Ausdruck (Go/RE2-Syntax) behandeln."),
		"case_sensitive": boolean("Groß-/Kleinschreibung beachten."),
		"since":          str("Startzeit: RFC3339, \"2006-01-02 15:04\" oder relativ wie \"15m\", \"2h\", \"1d\"."),
		"until":          str("Endzeit, gleiche Formate wie since."),
		"archive":        str("Optional: ID einer archivierten Sitzung (siehe list_archives). Ohne Angabe: aktuelle Sitzung."),
	}
}

type toolDef struct {
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
}

func readOnly() map[string]any { return map[string]any{"readOnlyHint": true} }

func toolDefs() []toolDef {
	q := filterProps()
	q["limit"] = num("Maximale Anzahl Einträge (Standard 100, max. 2000). Es werden die neuesten Treffer geliefert.")
	q["offset"] = num("Überspringt die neuesten N Treffer (zum Zurückblättern).")
	q["format"] = str("\"text\" (Standard, kompakt) oder \"json\".")
	ex := filterProps()
	ex["format"] = str("txt, json oder csv (Standard txt).")
	ex["path"] = str("Optional: Datei, in die exportiert wird. Ohne Pfad wird der Inhalt zurückgegeben.")
	ex["limit"] = num("Maximale Anzahl Einträge (Standard: alle).")
	sum := map[string]any{
		"archive": str("Optional: ID einer archivierten Sitzung."),
		"sources": strList("Quellen-IDs, leer = alle."),
		"since":   str("Zeitraum, z.B. \"1h\" (Standard \"24h\")."),
		"top":     num("Anzahl Problem-Gruppen (Standard 20)."),
	}
	return []toolDef{
		{Name: "list_sources", Title: "Quellen auflisten", Annotations: readOnly(),
			Description: "Listet alle Log-Quellen (Reiter): System, automatisch erkannte laufende Apps (kind=auto) und manuell hinzugefügte (kind=manual), mit Status, Pfaden, gefundenen Dateien und Anzahl Einträgen.",
			InputSchema: obj(map[string]any{})},
		{Name: "list_archives", Title: "Archiv auflisten", Annotations: readOnly(),
			Description: "Listet archivierte Sitzungen (kind=session: was während eines Logy-Laufs gesammelt wurde; kind=before: ältere Zeilen, die beim Start schon in den Dateien standen). Die ID kann bei query_logs, summarize_problems, export_logs als archive übergeben werden.",
			InputSchema: obj(map[string]any{})},
		{Name: "list_connections", Title: "Netzwerkverbindungen", Annotations: readOnly(),
			Description: "Aktuelle Netzwerkverbindungen pro App (Gegenstelle, Hostname, Port, Dienst, Dauer) sowie Download/Upload pro Sekunde. Nur Metadaten, keine Inhalte. Verbindungs-Ereignisse stehen außerdem in der Quelle 'network'.",
			InputSchema: obj(map[string]any{"app": str("Optional: nur Verbindungen von Apps, deren Name dies enthält.")})},
		{Name: "list_minecraft_sessions", Title: "Minecraft-Sitzungen", Annotations: readOnly(),
			Description: "Live verbundene Minecraft-Clients und -Server (über die Logy-Mod): Spieler/Servername, Version, Loader, Mods, verbundener Server, Anzahl Logzeilen/Pakete/Fehler. Die Logs stehen in der Quelle 'minecraft'; Kanal '<Label> · Spiel' bzw. '<Label> · Pakete'.",
			InputSchema: obj(map[string]any{})},
		{Name: "list_minecraft_targets", Title: "Minecraft-Installationen", Annotations: readOnly(),
			Description: "Findet Minecraft-Installationen, Launcher-Instanzen und bekannte Server mit Version, Mod-Loader und ob der Logy-Paket-Logger installiert ist.",
			InputSchema: obj(map[string]any{})},
		{Name: "install_packet_logger", Title: "Minecraft-Paket-Logger installieren",
			Description: "Baut den Logy-Paket-Logger (Fabric-Mod) und installiert ihn in einen Minecraft-Ordner (Client, Instanz oder Server). Danach erscheinen alle Pakete zwischen Client und Server lesbar in Logy (Datei logs/logy-packets.log). Erfordert Fabric Loader. Nur auf Wunsch des Nutzers verwenden.",
			InputSchema: obj(map[string]any{"dir": str("Minecraft-Ordner (aus list_minecraft_targets oder ein Server-Ordner)."),
				"kind": str("client, instance oder server."), "variant": str("\"1.21\" (1.20.5–1.21.x) oder \"26\" (26.x). Ohne Angabe automatisch."),
				"content": boolean("Paketinhalte mitloggen (Standard true)."), "all_packets": boolean("Auch sehr häufige Pakete (Bewegung, Chunks) loggen (Standard false).")}, "dir")},
		{Name: "list_installed_apps", Title: "Installierte Apps", Annotations: readOnly(),
			Description: "Listet am Computer installierte Anwendungen (für add_installed_app).",
			InputSchema: obj(map[string]any{"search": str("Optionaler Suchtext im Namen.")})},
		{Name: "add_installed_app", Title: "Installierte App hinzufügen",
			Description: "Fügt eine installierte Anwendung als eigenen Reiter hinzu. Ohne paths sucht Logy die Log-Dateien selbst.",
			InputSchema: obj(map[string]any{"id": str("ID aus list_installed_apps."), "paths": strList("Optionale Pfadmuster.")}, "id")},
		{Name: "query_logs", Title: "Logs abfragen", Annotations: readOnly(),
			Description: "Durchsucht und filtert gesammelte Logs. Liefert die neuesten passenden Einträge (chronologisch sortiert) mit ID, Zeit, Level, Quelle und Nachricht.",
			InputSchema: obj(q)},
		{Name: "get_log_context", Title: "Kontext eines Eintrags", Annotations: readOnly(),
			Description: "Zeigt die Einträge derselben Quelle vor und nach einem Eintrag (z.B. um einen Fehler zu verstehen).",
			InputSchema: obj(map[string]any{"id": num("ID des Eintrags."), "before": num("Einträge davor (Standard 20)."), "after": num("Einträge danach (Standard 20)."), "archive": str("Optional: Archiv-ID, falls der Eintrag aus dem Archiv stammt.")}, "id")},
		{Name: "summarize_problems", Title: "Probleme zusammenfassen", Annotations: readOnly(),
			Description: "Gruppiert Warnungen und Fehler nach Quelle und ähnlicher Nachricht, mit Anzahl, erster/letzter Zeit und Beispiel-ID. Guter Einstieg für eine Fehleranalyse.",
			InputSchema: obj(sum)},
		{Name: "get_stats", Title: "Statistik", Annotations: readOnly(),
			Description: "Anzahl der Einträge pro Quelle und Level sowie Zeit des letzten Eintrags.",
			InputSchema: obj(map[string]any{})},
		{Name: "export_logs", Title: "Logs exportieren",
			Description: "Exportiert gefilterte Logs als txt, json oder csv – entweder als Text-Antwort oder in eine Datei.",
			InputSchema: obj(ex)},
		{Name: "find_log_files", Title: "Log-Dateien finden", Annotations: readOnly(),
			Description: "Prüft Pfadmuster (Globs wie C:\\\\Spiel\\\\logs\\\\*.log, ~/app/*.log, %APPDATA%\\\\x\\\\*.txt) und zeigt, welche Dateien gefunden werden. Nützlich vor add_source.",
			InputSchema: obj(map[string]any{"paths": strList("Pfadmuster.")}, "paths")},
		{Name: "add_source", Title: "Quelle hinzufügen",
			Description: "Fügt eine Quelle (Anwendung, Ordner oder Dateien) als eigenen Reiter hinzu. Ein ganzer Ordner inkl. Unterordnern wird mit \"<ordner>/**\" angegeben.",
			InputSchema: obj(map[string]any{"name": str("Anzeigename, z.B. \"Discord\"."), "paths": strList("Pfadmuster der Log-Dateien."), "color": str("Optionale Farbe, z.B. \"#5865f2\".")}, "name", "paths")},
		{Name: "update_source", Title: "Quelle ändern",
			Description: "Ändert Name, Pfade, Farbe oder Aktiv-Status einer Quelle. Bei automatisch erkannten Apps werden die Pfade fest übernommen (z.B. wenn die Erkennung falsche Dateien gefunden hat).",
			InputSchema: obj(map[string]any{"id": str("Quellen-ID."), "name": str("Neuer Name."), "paths": strList("Neue Pfadmuster."), "color": str("Neue Farbe."), "enabled": boolean("Aktiv sammeln.")}, "id")},
		{Name: "remove_source", Title: "Quelle entfernen", Annotations: map[string]any{"destructiveHint": true},
			Description: "Entfernt eine Anwendungs-Quelle samt gesammelter Einträge (die Log-Dateien selbst bleiben unberührt).",
			InputSchema: obj(map[string]any{"id": str("Quellen-ID.")}, "id")},
	}
}

// ---- tool implementations ------------------------------------------------

type filterArgs struct {
	Sources       []string `json:"sources"`
	Source        string   `json:"source"`
	Levels        []string `json:"levels"`
	MinLevel      string   `json:"min_level"`
	Search        string   `json:"search"`
	Regex         bool     `json:"regex"`
	CaseSensitive bool     `json:"case_sensitive"`
	Since         string   `json:"since"`
	Until         string   `json:"until"`
	Limit         int      `json:"limit"`
	Offset        int      `json:"offset"`
	Format        string   `json:"format"`
	Path          string   `json:"path"`
	Archive       string   `json:"archive"`
}

func (s *Server) storeFor(archiveID string) (*logs.Store, error) {
	if archiveID == "" {
		return s.Store, nil
	}
	if s.Archive == nil {
		return nil, fmt.Errorf("Archiv nicht verfügbar")
	}
	return s.Archive.Load(archiveID)
}

func (a filterArgs) filter() (logs.Filter, error) {
	f := logs.Filter{Sources: a.Sources, Levels: a.Levels, MinLevel: a.MinLevel, Search: a.Search,
		Regex: a.Regex, CaseSensitive: a.CaseSensitive, Limit: a.Limit, Offset: a.Offset}
	if a.Source != "" {
		f.Sources = append(f.Sources, a.Source)
	}
	var err error
	if f.Since, err = logs.ParseTimeArg(a.Since); err != nil {
		return f, err
	}
	if f.Until, err = logs.ParseTimeArg(a.Until); err != nil {
		return f, err
	}
	return f, nil
}

// CallTool runs a tool by name with JSON arguments and returns text output.
func (s *Server) CallTool(name string, args json.RawMessage) (string, error) {
	switch name {
	case "list_sources":
		return jsonText(s.Manager.Sources()), nil

	case "list_archives":
		if s.Archive == nil {
			return "[]", nil
		}
		return jsonText(s.Archive.List()), nil

	case "list_connections":
		if s.Net == nil {
			return "Netzwerkmonitor nicht verfügbar.", nil
		}
		var a struct {
			App string `json:"app"`
		}
		_ = json.Unmarshal(args, &a)
		snap := s.Net.Snapshot()
		var b strings.Builder
		if n := len(snap.Rates); n > 0 {
			r := snap.Rates[n-1]
			fmt.Fprintf(&b, "Aktuell: ↓ %s/s, ↑ %s/s. Seit Start: ↓ %s, ↑ %s.\n", bytesH(r.Rx), bytesH(r.Tx), bytesH(snap.TotalRx), bytesH(snap.TotalTx))
		}
		count := 0
		for _, c := range snap.Conns {
			if a.App != "" && !strings.Contains(strings.ToLower(c.AppName), strings.ToLower(a.App)) {
				continue
			}
			count++
			target := c.Remote
			if c.Host != "" {
				target = c.Host + " (" + c.Remote + ")"
			}
			if target == "" {
				target = "lokal " + c.Local
			}
			fmt.Fprintf(&b, "- %s [PID %d]: %s %s %s%s, seit %s\n", c.AppName, c.PID, c.Proto, target, c.State,
				map[bool]string{true: " · " + c.Service, false: ""}[c.Service != ""], c.Since.Local().Format("15:04:05"))
		}
		fmt.Fprintf(&b, "%d Verbindungen.\n", count)
		return b.String(), nil

	case "list_minecraft_sessions":
		if s.MC == nil {
			return "[]", nil
		}
		return jsonText(s.MC.Sessions()), nil

	case "list_minecraft_targets":
		return jsonText(map[string]any{"variants": modbuilder.Variants(), "targets": modbuilder.Targets(s.Manager.Config().ServerDirs)}), nil

	case "install_packet_logger":
		var a struct {
			Dir        string `json:"dir"`
			Kind       string `json:"kind"`
			Variant    string `json:"variant"`
			Content    *bool  `json:"content"`
			AllPackets bool   `json:"all_packets"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return "", err
		}
		opt := modbuilder.DefaultOptions()
		opt.LogyPort = s.Manager.Config().Port
		if a.Content != nil {
			opt.Content = *a.Content
		}
		if a.AllPackets {
			opt.Exclude = nil
		}
		if a.Variant == "" {
			for _, t := range modbuilder.Targets(append(s.Manager.Config().ServerDirs, a.Dir)) {
				if strings.EqualFold(t.Dir, a.Dir) {
					a.Variant = t.Variant
					if a.Kind == "" {
						a.Kind = t.Kind
					}
				}
			}
		}
		if a.Variant == "" {
			return "", fmt.Errorf("Minecraft-Version unbekannt – bitte variant angeben (\"1.21\" oder \"26\")")
		}
		jar, logPath, err := modbuilder.Install(a.Dir, a.Variant, opt)
		if err != nil {
			return "", err
		}
		if a.Kind == "server" {
			s.Manager.AddServerDir(a.Dir)
		}
		return fmt.Sprintf("Installiert: %s\nSobald Minecraft (mit Fabric Loader) startet, meldet sich die Mod live bei Logy (Reiter/Quelle 'minecraft', siehe list_minecraft_sessions). Zusätzlich schreibt sie die Pakete nach %s.", jar, logPath), nil

	case "list_installed_apps":
		var a struct {
			Search string `json:"search"`
		}
		_ = json.Unmarshal(args, &a)
		var out []map[string]string
		for _, x := range s.Manager.InstalledApps() {
			if a.Search == "" || strings.Contains(strings.ToLower(x.Name), strings.ToLower(a.Search)) {
				out = append(out, map[string]string{"id": x.ID, "name": x.Name, "publisher": x.Publisher})
			}
		}
		return jsonText(out), nil

	case "add_installed_app":
		var a struct {
			ID    string   `json:"id"`
			Paths []string `json:"paths"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return "", err
		}
		src, err := s.Manager.AddInstalled(a.ID, a.Paths)
		if err != nil {
			return "", err
		}
		return jsonText(map[string]any{"added": src, "files": collect.ResolvePaths(src.Paths, 50)}), nil

	case "query_logs":
		var a filterArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return "", err
		}
		f, err := a.filter()
		if err != nil {
			return "", err
		}
		if f.Limit <= 0 {
			f.Limit = 100
		}
		if f.Limit > 2000 {
			f.Limit = 2000
		}
		st, err := s.storeFor(a.Archive)
		if err != nil {
			return "", err
		}
		r, err := st.Query(f)
		if err != nil {
			return "", err
		}
		if a.Format == "json" {
			return jsonText(r), nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d Treffer insgesamt, zeige %d (neueste zuletzt)%s.\n", r.Total, len(r.Entries),
			map[bool]string{true: "; ältere vorhanden (offset erhöhen)", false: ""}[r.HasMore])
		for _, e := range r.Entries {
			fmt.Fprintf(&b, "#%d %s\n", e.ID, e.FormatLine())
		}
		return b.String(), nil

	case "get_log_context":
		var a struct {
			ID      int64  `json:"id"`
			Before  *int   `json:"before"`
			After   *int   `json:"after"`
			Archive string `json:"archive"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return "", err
		}
		before, after := 20, 20
		if a.Before != nil {
			before = *a.Before
		}
		if a.After != nil {
			after = *a.After
		}
		st, err := s.storeFor(a.Archive)
		if err != nil {
			return "", err
		}
		entries, ok := st.Context(a.ID, before, after)
		if !ok {
			return "", fmt.Errorf("Eintrag #%d nicht gefunden", a.ID)
		}
		var b strings.Builder
		for _, e := range entries {
			mark := "  "
			if e.ID == a.ID {
				mark = "> "
			}
			fmt.Fprintf(&b, "%s#%d %s\n", mark, e.ID, e.FormatLine())
		}
		return b.String(), nil

	case "summarize_problems":
		var a struct {
			Sources []string `json:"sources"`
			Since   string   `json:"since"`
			Top     int      `json:"top"`
			Archive string   `json:"archive"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return "", err
		}
		if a.Since == "" {
			a.Since = "24h"
			if a.Archive != "" {
				a.Since = "3650d"
			}
		}
		st, err := s.storeFor(a.Archive)
		if err != nil {
			return "", err
		}
		since, err := logs.ParseTimeArg(a.Since)
		if err != nil {
			return "", err
		}
		if a.Top <= 0 {
			a.Top = 20
		}
		r, err := st.Query(logs.Filter{Sources: a.Sources, MinLevel: logs.LevelWarn, Since: since})
		if err != nil {
			return "", err
		}
		return summarize(r.Entries, a.Top, a.Since), nil

	case "get_stats":
		return jsonText(map[string]any{"totalEntries": s.Store.Len(), "sources": s.Store.Stats()}), nil

	case "export_logs":
		var a filterArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return "", err
		}
		f, err := a.filter()
		if err != nil {
			return "", err
		}
		st, err := s.storeFor(a.Archive)
		if err != nil {
			return "", err
		}
		r, err := st.Query(f)
		if err != nil {
			return "", err
		}
		format := strings.ToLower(a.Format)
		if format == "" {
			format = "txt"
		}
		var buf bytes.Buffer
		if err := logs.Export(&buf, r.Entries, format); err != nil {
			return "", err
		}
		if a.Path != "" {
			p := config.ExpandPath(a.Path)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return "", err
			}
			if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
				return "", err
			}
			return fmt.Sprintf("%d Einträge als %s nach %s exportiert (%d Bytes).", len(r.Entries), format, p, buf.Len()), nil
		}
		const maxInline = 200 * 1024
		if buf.Len() > maxInline {
			return buf.String()[:maxInline] + fmt.Sprintf("\n… gekürzt (%d Bytes gesamt). Nutze path oder engere Filter.", buf.Len()), nil
		}
		return buf.String(), nil

	case "find_log_files":
		var a struct {
			Paths []string `json:"paths"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return "", err
		}
		res := map[string]any{}
		for _, p := range a.Paths {
			res[p] = map[string]any{"expanded": config.ExpandPath(p), "files": collect.ResolvePaths([]string{p}, 50)}
		}
		return jsonText(res), nil

	case "add_source":
		var a config.Source
		if err := json.Unmarshal(args, &a); err != nil {
			return "", err
		}
		src, err := s.Manager.AddSource(a)
		if err != nil {
			return "", err
		}
		return jsonText(map[string]any{"added": src, "files": collect.ResolvePaths(src.Paths, 50)}), nil

	case "update_source":
		var a struct {
			ID      string   `json:"id"`
			Name    string   `json:"name"`
			Paths   []string `json:"paths"`
			Color   string   `json:"color"`
			Enabled *bool    `json:"enabled"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return "", err
		}
		for _, si := range s.Manager.Sources() {
			if si.ID == a.ID && si.Kind == collect.KindAuto {
				if len(a.Paths) == 0 {
					return "", fmt.Errorf("für automatisch erkannte Apps bitte paths angeben")
				}
				src, err := s.Manager.ConvertAuto(a.ID, a.Paths)
				if err != nil {
					return "", err
				}
				return jsonText(map[string]any{"updated": src}), nil
			}
		}
		enabled := true
		for _, cs := range s.Manager.Config().Sources {
			if cs.ID == a.ID {
				enabled = cs.Enabled
			}
		}
		if a.Enabled != nil {
			enabled = *a.Enabled
		}
		src, err := s.Manager.UpdateSource(config.Source{ID: a.ID, Name: a.Name, Paths: a.Paths, Color: a.Color, Enabled: enabled})
		if err != nil {
			return "", err
		}
		return jsonText(map[string]any{"updated": src}), nil

	case "remove_source":
		var a struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return "", err
		}
		if err := s.Manager.RemoveSource(a.ID); err != nil {
			return "", err
		}
		return "Quelle " + a.ID + " entfernt.", nil
	}
	return "", fmt.Errorf("unbekanntes Tool %q", name)
}

var (
	normNumRe = regexp.MustCompile(`0x[0-9a-fA-F]+|\d+`)
	normTSRe  = regexp.MustCompile(`^\S*\d{2}:\d{2}:\d{2}\S*\s*`)
)

type group struct {
	Source, Level, Key, Example string
	Count                       int
	First, Last                 time.Time
	ExampleID                   int64
}

func summarize(entries []logs.Entry, top int, since string) string {
	groups := map[string]*group{}
	for _, e := range entries {
		msg := strings.SplitN(e.Message, "\n", 2)[0]
		key := normTSRe.ReplaceAllString(msg, "")
		key = normNumRe.ReplaceAllString(key, "#")
		if len(key) > 160 {
			key = key[:160]
		}
		k := e.Source + "|" + e.Level + "|" + key
		g := groups[k]
		if g == nil {
			g = &group{Source: e.SourceName, Level: e.Level, Key: key, First: e.Time}
			groups[k] = g
		}
		g.Count++
		g.Last = e.Time
		g.Example = msg
		g.ExampleID = e.ID
	}
	list := make([]*group, 0, len(groups))
	for _, g := range groups {
		list = append(list, g)
	}
	sort.Slice(list, func(i, j int) bool {
		ri, rj := logs.LevelRank(list[i].Level), logs.LevelRank(list[j].Level)
		if ri != rj {
			return ri > rj
		}
		return list[i].Count > list[j].Count
	})
	var b strings.Builder
	fmt.Fprintf(&b, "%d Warnungen/Fehler in den letzten %s, %d Gruppen.\n", len(entries), since, len(list))
	for i, g := range list {
		if i >= top {
			fmt.Fprintf(&b, "… %d weitere Gruppen.\n", len(list)-top)
			break
		}
		ex := g.Example
		if len(ex) > 300 {
			ex = ex[:300] + "…"
		}
		fmt.Fprintf(&b, "\n[%s] %s – %d× (zuerst %s, zuletzt %s), Beispiel #%d:\n  %s\n",
			strings.ToUpper(g.Level), g.Source, g.Count,
			g.First.Local().Format("02.01. 15:04:05"), g.Last.Local().Format("02.01. 15:04:05"), g.ExampleID, ex)
	}
	return b.String()
}

func bytesH(n uint64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func jsonText(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		b, _ = json.Marshal(Response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &RPCError{-32603, err.Error()}})
	}
	return b
}

// ToolNames returns the names of all tools, for display in the UI.
func ToolNames() []map[string]string {
	var out []map[string]string
	for _, t := range toolDefs() {
		out = append(out, map[string]string{"name": t.Name, "title": t.Title, "description": t.Description})
	}
	return out
}
