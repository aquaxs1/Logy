<p align="center"><img src="assets/logy.png" width="96" alt="Logy"></p>

# Logy

**Logy** ist ein zentrales Log-Tool: Es erkennt automatisch, welche Apps gerade geöffnet sind (z.B. Firefox, Roblox, Minecraft), findet deren Log-Dateien und zeigt sie zusammen mit den Logs des Betriebssystems (Windows-Ereignisanzeige bzw. Linux-journald/syslog) live und durchsuchbar an. KI-Agenten können über **MCP** angeschlossen werden und alle Funktionen selbst nutzen.

Logy ist eine Desktop-App mit eigenem Fenster, ohne Konsole und ohne Browser. Unter Windows ist es eine einzelne `logy.exe`.

## Funktionen

- **Automatische App-Erkennung**: Jede geöffnete App bekommt einen eigenen Reiter mit ihrem Logo (aus der `.exe` bzw. dem Icon-Theme). Ein grüner Punkt zeigt, dass sie läuft. Ganz links steht „Alle“ (alles zusammen, zeitlich sortiert), daneben das System.
- **Frische Logs bei jedem Start**: Die Live-Ansicht zeigt nur, was seit dem Öffnen von Logy passiert ist. Die vorherige Sitzung wandert beim Start ins **Archiv** und wird dort 30 Tage aufbewahrt (einstellbar). Ältere Zeilen, die beim Start schon in den Log-Dateien standen, landen dort als „Vor dem Start“. Archivierte Sitzungen lassen sich genauso durchsuchen, filtern, kopieren und herunterladen.
- **Live**: Neue Zeilen erscheinen sofort, die Ansicht lässt sich pausieren.
- **Suchen**: Volltext, optional als regulärer Ausdruck (`.*`) und mit Groß-/Kleinschreibung (`Aa`). Treffer werden hervorgehoben.
- **Filtern**: nach Level (Fatal, Fehler, Warnung, Info, Debug, Trace; Doppelklick zeigt nur ein Level) und nach Zeitraum.
- **Kopieren**: Auswahl (Klick, Strg+Klick, Umschalt+Klick, Strg+A) oder alle sichtbaren Einträge, auch mit Strg+C.
- **Download**: der aktuelle Filter als `.txt`, `.csv` oder `.json`.
- **Details & Kontext**: Ein Klick zeigt den kompletten Eintrag (z.B. einen Java-Stacktrace). Ein Doppelklick zeigt die Zeilen davor und danach.
- **KI-Agenten**: MCP-Server über HTTP und stdio, mehr dazu unten.

## Installation

Die fertigen Dateien liegen unter **Releases**. Jeder Build steht außerdem unter **Actions → Build → Artifacts**.

### Windows 10/11

`logy-windows-x64.zip` entpacken und `logy.exe` starten. Das Fenster nutzt die *Microsoft Edge WebView2 Runtime*, die in Windows 10/11 bereits enthalten ist. Falls sie fehlt, weist Logy beim Start darauf hin ([Download](https://go.microsoft.com/fwlink/p/?LinkId=2124703)).

### Linux (x64)

Benötigt GTK 3 und WebKitGTK 4.1. Auf Desktops mit GNOME ist das meist schon installiert:

```bash
sudo apt install libwebkit2gtk-4.1-0        # Debian/Ubuntu 22.04+
sudo dnf install webkit2gtk4.1              # Fedora
sudo pacman -S webkit2gtk-4.1               # Arch

tar -xzf logy-linux-x64.tar.gz
./logy
# optional ins Anwendungsmenü aufnehmen:
install -Dm755 logy ~/.local/bin/logy
install -Dm644 logy.png ~/.local/share/icons/hicolor/256x256/apps/logy.png
install -Dm644 logy.desktop ~/.local/share/applications/logy.desktop
```

### Befehle

```
logy                 App mit Fenster starten (Standard)
logy --browser       Oberfläche stattdessen im Browser öffnen
logy serve           nur Hintergrunddienst (API + MCP), kein Fenster
logy mcp             MCP über stdio für KI-Agenten
logy version
Optionen: --port 7878  --config pfad
```

Wird das Fenster geschlossen, beendet sich Logy. Ein zweiter Start öffnet ein weiteres Fenster zur laufenden Instanz. Logys eigene Meldungen landen in `logy.log` im Konfigurationsordner.

## Apps und Quellen

Logy prüft alle paar Sekunden, welche Apps ein Fenster geöffnet haben, und sucht deren Logs:

1. **Bekannte Apps** mit festen Log-Orten: Minecraft, Roblox, Firefox, Steam, Discord, Epic Games Launcher, OBS Studio und Visual Studio Code.
2. **Geöffnete Log-Dateien** des Prozesses (Linux).
3. **Typische Orte**: `%LOCALAPPDATA%`, `%APPDATA%`, `AppData\LocalLow` (Unity-Spiele), `%PROGRAMDATA%`, `Dokumente` und der Programmordner bzw. `~/.config`, `~/.local/share`, `~/.cache` und Flatpak-Ordner. Gesucht wird nach `*.log` sowie `*.txt` in Log-Ordnern, die in den letzten 30 Tagen geändert wurden.

Hat die Erkennung nichts oder das Falsche gefunden, öffne den Reiter und klicke auf **Ordner wählen** oder **Dateien wählen**. Alternativ geht das unter **Einstellungen → Apps & Quellen → Pfade**. Dort kannst du außerdem

- eine **installierte App aus der Liste** hinzufügen (Windows: alle Programme aus „Apps & Features“; Linux: alle Programme aus dem Anwendungsmenü). Logy sucht dann deren Logs.
- einen **Ordner** hinzufügen (alle Log-Dateien darin und in Unterordnern) oder einzelne **Dateien**. Beides wählst du im eingebauten Dateibrowser aus.

Pfade dürfen Platzhalter enthalten:

| Platzhalter | Bedeutung |
|---|---|
| `*` | beliebige Zeichen (Glob), z.B. `logs\*.log` |
| `<ordner>\**` | alle Log-Dateien im Ordner und seinen Unterordnern |
| `~` | Benutzerordner |
| `%APPDATA%`, `%LOCALAPPDATA%`, … | Windows-Umgebungsvariablen |
| `$HOME`, `$XDG_…` | Linux-Umgebungsvariablen |
| `{LOGY}` | Logy-Konfigurationsordner |

> **Firefox** schreibt standardmäßig keine Log-Dateien. Öffne `about:logging`, wähle „In Datei protokollieren“ und gib als Pfad den Ordner `firefox` im Logy-Konfigurationsordner an. Unter Windows ist das `%APPDATA%\Logy\firefox`, unter Linux `~/.config/Logy/firefox`.

Logy speichert im Ordner `%APPDATA%\Logy` (Windows) bzw. `~/.config/Logy` (Linux):

| Datei/Ordner | Inhalt |
|---|---|
| `config.json` | Einstellungen und manuell hinzugefügte Quellen |
| `archive/` | Archivierte Sitzungen (gzip-komprimiertes JSON Lines) |
| `icons/` | Zwischengespeicherte App-Logos |
| `logy.log` | Logys eigene Meldungen |

Pro Quelle werden die 5 neuesten passenden Dateien verfolgt.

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
| `list_sources` | Alle Reiter: System, erkannte laufende Apps, manuelle Quellen (Status, Pfade, Dateien, Zähler) |
| `list_archives` | Archivierte Sitzungen; deren ID funktioniert als `archive` bei Abfrage, Zusammenfassung und Export |
| `query_logs` | Suchen und filtern (Quelle, Level, Mindest-Level, Text/Regex, Zeitraum, Limit/Offset) |
| `get_log_context` | Zeilen vor und nach einem Eintrag |
| `summarize_problems` | Warnungen und Fehler gruppiert mit Häufigkeit, guter Einstieg für eine Analyse |
| `get_stats` | Zähler pro Quelle und Level |
| `export_logs` | Export als txt/csv/json, als Antwort oder in eine Datei |
| `find_log_files` | Pfadmuster testen |
| `list_installed_apps` / `add_installed_app` | Installierte Apps auflisten und als Reiter hinzufügen |
| `add_source` / `update_source` / `remove_source` | Reiter verwalten (auch Pfade erkannter Apps korrigieren) |

## REST-API

| Methode & Pfad | Beschreibung |
|---|---|
| `GET /api/logs?sources=&levels=&minLevel=&q=&regex=1&case=1&since=&until=&limit=&offset=` | Einträge abfragen |
| `GET /api/export?format=txt\|csv\|json&…` | Download |
| `GET /api/stream` | Server-Sent Events mit neuen Einträgen |
| `GET /api/stats` | Zähler |
| `GET/POST /api/sources`, `PUT/DELETE /api/sources/{id}` | Quellen verwalten |
| `GET /api/logs/{id}/context?n=25` | Kontext |
| `GET /api/archive`, `DELETE /api/archive/{id}` | Archiv; alle Abfragen akzeptieren `&archive=<id>` |
| `GET /api/installed`, `POST /api/installed/{id}` | Installierte Apps |
| `GET /api/icons/{id}` | App-Logo |
| `GET/PUT /api/settings` | Aufbewahrung, App-Erkennung, Systemlogs |
| `POST /mcp` | MCP (JSON-RPC 2.0) |

`since`/`until` akzeptieren RFC3339, `2006-01-02 15:04`, Unix-Millisekunden oder relative Angaben wie `15m`, `2h`, `1d`.

## Sicherheit

Logy lauscht ausschließlich auf `127.0.0.1`. Anfragen mit fremdem `Host`- oder `Origin`-Header werden abgelehnt (Schutz vor DNS-Rebinding). Die Log-Dateien werden nur gelesen, nie verändert.

## Entwickeln

```bash
go test ./...
go run . --port 7979
# Windows-Build von Linux aus (ohne Konsole):
GOOS=windows GOARCH=amd64 go build -ldflags "-H windowsgui" -o logy.exe .
```

Das Logo liegt als Vektorgrafik in `assets/logo.svg`, die Icons der Oberfläche stammen aus [Lucide](https://lucide.dev) (ISC-Lizenz). Logy ist in Go geschrieben. Die Oberfläche (`internal/server/web`) ist in die Binärdatei eingebettet. Das Fenster öffnet `internal/gui`: unter Windows mit WebView2 (reines Go, kein cgo), unter Linux mit GTK3/WebKitGTK (cgo, `libgtk-3-dev libwebkit2gtk-4.1-dev`). Icon, Manifest und Versionsinfo der `.exe` kommen aus `winres/` (erzeugt mit `go-winres make --in winres/winres.json --arch amd64 --out rsrc`).
