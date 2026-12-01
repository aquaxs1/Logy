# Logy

**Logy** ist ein zentrales Log-Tool: Es sammelt die Logs deiner Anwendungen (z.B. Firefox, Roblox, Minecraft) und des Betriebssystems (Windows-Ereignisanzeige bzw. Linux-journald/syslog) an einem Ort, live und durchsuchbar. KI-Agenten können über **MCP** angeschlossen werden und alle Funktionen selbst nutzen.

Logy ist eine einzelne ausführbare Datei ohne Abhängigkeiten. Beim Start öffnet sich die Oberfläche im Browser unter <http://127.0.0.1:7878>.

## Funktionen

- **Reiter**: Ganz links „Alle“ (alle Anwendungen und Systemlogs zusammen, zeitlich sortiert), danach je ein Reiter pro Anwendung und einer für das System. Über **+** kommen neue Anwendungen hinzu.
- **Live**: Neue Zeilen erscheinen sofort, die Ansicht lässt sich pausieren.
- **Suchen**: Volltext, optional als regulärer Ausdruck (`.*`) und mit Groß-/Kleinschreibung (`Aa`). Treffer werden hervorgehoben.
- **Filtern**: nach Level (Fatal, Fehler, Warnung, Info, Debug, Trace; Doppelklick zeigt nur ein Level) und nach Zeitraum.
- **Kopieren**: Auswahl (Klick, Strg+Klick, Umschalt+Klick, Strg+A) oder alle sichtbaren Einträge, auch mit Strg+C.
- **Download**: der aktuelle Filter als `.txt`, `.csv` oder `.json`.
- **Details & Kontext**: Ein Klick zeigt den kompletten Eintrag (z.B. einen Java-Stacktrace). Ein Doppelklick zeigt die Zeilen davor und danach.
- **KI-Agenten**: MCP-Server über HTTP und stdio, mehr dazu unten.

## Installation

Fertige Builds liegen unter **Actions → Build → Artifacts**. Ab einem Tag `v*` landen sie außerdem unter **Releases**.

| Datei | System |
|---|---|
| `logy.exe` (windows-x64) | Windows 10/11 |
| `logy` (linux-x64 / linux-arm64) | Linux |

```bash
# Linux
chmod +x logy && ./logy
```

Unter Windows startest du `logy.exe` per Doppelklick. Das Konsolenfenster zeigt die Adresse an und beendet Logy beim Schließen.

### Optionen

```
logy [--port 7878] [--config pfad] [--no-browser]
logy mcp            # MCP über stdio für KI-Agenten
logy version
```

## Quellen konfigurieren

Unter ⚙ (oder **+**) legst du Anwendungen mit ihren Log-Pfaden an. Erlaubt sind Platzhalter:

| Platzhalter | Bedeutung |
|---|---|
| `*` | beliebige Zeichen (Glob), z.B. `logs\*.log` |
| `~` | Benutzerordner |
| `%APPDATA%`, `%LOCALAPPDATA%`, … | Windows-Umgebungsvariablen |
| `$HOME`, `$XDG_…` | Linux-Umgebungsvariablen |
| `{LOGY}` | Logy-Konfigurationsordner |

Voreingestellt sind:

| Anwendung | Windows | Linux |
|---|---|---|
| Minecraft | `%APPDATA%\.minecraft\logs\latest.log` | `~/.minecraft/logs/latest.log` |
| Roblox | `%LOCALAPPDATA%\Roblox\logs\*.log` | Sober (Flatpak) / Vinegar |
| Firefox | `{LOGY}\firefox\*` | `{LOGY}/firefox/*` |

> **Firefox** schreibt standardmäßig keine Log-Dateien. Öffne `about:logging`, wähle „In Datei protokollieren“ und gib als Pfad den Ordner `firefox` im Logy-Konfigurationsordner an. Unter Windows ist das `%APPDATA%\Logy\firefox`, unter Linux `~/.config/Logy/firefox`.

Gespeichert wird die Konfiguration in `%APPDATA%\Logy\config.json` (Windows) bzw. `~/.config/Logy/config.json` (Linux). Pro Quelle werden die 5 neuesten passenden Dateien verfolgt. Von bereits vorhandenen Dateien liest Logy die letzten 256 KB ein.

**Systemlogs:** Unter Windows liest Logy die Protokolle *System*, *Application* und *Setup*. *Security* kommt nur dazu, wenn Logy als Administrator läuft. Unter Linux kommen die Systemlogs aus `journalctl`, ersatzweise aus `/var/log/syslog` bzw. `/var/log/messages`.

## KI-Agenten (MCP)

Logy ist ein [Model Context Protocol](https://modelcontextprotocol.io) Server. Der Dialog „🤖 KI-Agenten“ in der Oberfläche zeigt die fertigen Konfigurationen an.

**HTTP** (Logy muss laufen): `http://127.0.0.1:7878/mcp`

```bash
claude mcp add --transport http logy http://127.0.0.1:7878/mcp
```

**stdio**, z.B. für Claude Desktop oder Cursor:

```json
{
  "mcpServers": {
    "logy": { "command": "C:\\Tools\\logy.exe", "args": ["mcp"] }
  }
}
```

Läuft Logy bereits, leitet `logy mcp` alle Anfragen an diese Instanz weiter, sodass Agent und Oberfläche dieselben Daten sehen. Läuft Logy noch nicht, startet `logy mcp` es selbst im Hintergrund.

### Tools

| Tool | Zweck |
|---|---|
| `list_sources` | Alle Reiter/Quellen mit Pfaden, gefundenen Dateien und Zählern |
| `query_logs` | Suchen und filtern (Quelle, Level, Mindest-Level, Text/Regex, Zeitraum, Limit/Offset) |
| `get_log_context` | Zeilen vor und nach einem Eintrag |
| `summarize_problems` | Warnungen und Fehler gruppiert mit Häufigkeit, guter Einstieg für eine Analyse |
| `get_stats` | Zähler pro Quelle und Level |
| `export_logs` | Export als txt/csv/json, als Antwort oder in eine Datei |
| `find_log_files` | Pfadmuster testen |
| `add_source` / `update_source` / `remove_source` | Reiter verwalten |

## REST-API

| Methode & Pfad | Beschreibung |
|---|---|
| `GET /api/logs?sources=&levels=&minLevel=&q=&regex=1&case=1&since=&until=&limit=&offset=` | Einträge abfragen |
| `GET /api/export?format=txt\|csv\|json&…` | Download |
| `GET /api/stream` | Server-Sent Events mit neuen Einträgen |
| `GET /api/stats` | Zähler |
| `GET/POST /api/sources`, `PUT/DELETE /api/sources/{id}` | Quellen verwalten |
| `GET /api/logs/{id}/context?n=25` | Kontext |
| `POST /mcp` | MCP (JSON-RPC 2.0) |

`since`/`until` akzeptieren RFC3339, `2006-01-02 15:04`, Unix-Millisekunden oder relative Angaben wie `15m`, `2h`, `1d`.

## Sicherheit

Logy lauscht ausschließlich auf `127.0.0.1`. Anfragen mit fremdem `Host`- oder `Origin`-Header werden abgelehnt (Schutz vor DNS-Rebinding). Die Log-Dateien werden nur gelesen, nie verändert.

## Entwickeln

```bash
go test ./...
go run . --port 7979
# Windows-Build von Linux aus:
GOOS=windows GOARCH=amd64 go build -o logy.exe .
```

Logy ist in Go geschrieben und kommt ohne externe Abhängigkeiten aus. Die Oberfläche (`internal/server/web`) wird in die Binärdatei eingebettet.
