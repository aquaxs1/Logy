"use strict";

const LEVELS = ["fatal", "error", "warn", "info", "debug", "trace"];
const LEVEL_LABEL = { fatal: "Fatal", error: "Fehler", warn: "Warnung", info: "Info", debug: "Debug", trace: "Trace" };
const LEVEL_VAR = { fatal: "--fatal", error: "--error", warn: "--warn", info: "--info", debug: "--debug", trace: "--trace" };
const MAX_ROWS = 5000;
const PAGE = 2000;

const $ = (id) => document.getElementById(id);
const icon = (name, cls = "") => `<svg class="i ${cls}"><use href="#i-${name}"/></svg>`;
const store = {
  get(k, d) { try { const v = localStorage.getItem("logy." + k); return v === null ? d : JSON.parse(v); } catch { return d; } },
  set(k, v) { try { localStorage.setItem("logy." + k, JSON.stringify(v)); } catch { /* ignore */ } },
};

const state = {
  info: null,
  sources: [],          // live sources from the server
  stats: {},
  archive: null,        // archive info object while viewing an archived session
  archiveSources: [],
  active: store.get("active", "all"),
  levels: new Set(store.get("levels", LEVELS)),
  search: "",
  regex: store.get("regex", false),
  caseSensitive: store.get("case", false),
  range: "",
  live: true,
  wrap: store.get("wrap", false),
  entries: [],
  hasMore: false,
  total: 0,
  selected: new Set(),
  anchor: null,
  pending: 0,
  clearedAt: {},
  matcher: () => true,
  mcSession: "",        // Minecraft tab: label of the selected session ("" = all)
  mcStream: "",         // "", "Spiel", "Pakete", "Sitzung"
  mcSessions: [],
  queryToken: 0,
};

// ---------- helpers ----------
function esc(s) { return String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c])); }
const p2 = (n, l = 2) => String(n).padStart(l, "0");
function fmtTime(iso) {
  const d = new Date(iso);
  return `${p2(d.getDate())}.${p2(d.getMonth() + 1)}.${d.getFullYear()} ${p2(d.getHours())}:${p2(d.getMinutes())}:${p2(d.getSeconds())}.${p2(d.getMilliseconds(), 3)}`;
}
function fmtShort(iso) {
  const d = new Date(iso);
  return `${p2(d.getDate())}.${p2(d.getMonth() + 1)}.${d.getFullYear()}, ${p2(d.getHours())}:${p2(d.getMinutes())}`;
}
function fmtClock(iso) { const d = new Date(iso); return `${p2(d.getHours())}:${p2(d.getMinutes())}`; }
function fmtSize(n) { return n > 1 << 20 ? (n / (1 << 20)).toFixed(1) + " MB" : Math.max(1, Math.round(n / 1024)) + " KB"; }
const num = (n) => (n || 0).toLocaleString("de-DE");
function lineOf(e) { return `${fmtTime(e.time)} [${e.level.toUpperCase()}] ${e.sourceName}${e.channel ? " (" + e.channel + ")" : ""}: ${e.message}`; }
function toast(msg, ic = "check") {
  const t = $("toast"); t.innerHTML = icon(ic) + esc(msg); t.hidden = false;
  clearTimeout(toast.t); toast.t = setTimeout(() => (t.hidden = true), 2600);
}
async function api(path, opts = {}) {
  const r = await fetch(path, { headers: { "Content-Type": "application/json" }, ...opts });
  if (!r.ok) { let m = r.statusText; try { m = (await r.json()).error || m; } catch { /* */ } throw new Error(m); }
  return r.status === 204 ? null : r.json();
}
async function copyText(text) {
  try { await navigator.clipboard.writeText(text); }
  catch {
    const ta = document.createElement("textarea"); ta.value = text; document.body.appendChild(ta); ta.select();
    document.execCommand("copy"); ta.remove();
  }
}
function allSources() { return state.archive ? state.archiveSources : state.sources; }
function sourceById(id) { return allSources().find((s) => s.id === id) || state.sources.find((s) => s.id === id); }
function archiveParam(p) { if (state.archive) p.set("archive", state.archive.id); return p; }

// App icon: cached app logo, or a fitting fallback icon.
function srcIconHTML(s, cls = "") {
  const fallback = s.kind === "system" ? (state.info && state.info.platform === "windows" ? "monitor" : "terminal")
    : s.kind === "manual" && !s.exe ? "folder" : "app-window";
  if (s.kind === "network") return icon("activity", cls);
  if (s.kind === "minecraft") return icon("pickaxe", cls);
  if (s.kind === "system" || s.hasIcon === false) return icon(fallback, cls);
  return `<img class="${cls}" src="/api/icons/${encodeURIComponent(s.id)}" alt="" loading="lazy" onerror="this.outerHTML='${icon(fallback, cls).replace(/"/g, "&quot;")}'">`;
}

function rangeSince() {
  const parts = [];
  if (state.range) {
    const m = state.range.match(/^(\d+)([mhd])$/);
    parts.push(Date.now() - +m[1] * { m: 60e3, h: 3600e3, d: 86400e3 }[m[2]]);
  }
  const c = !state.archive && state.clearedAt[state.active];
  if (c) parts.push(c);
  return parts.length ? Math.max(...parts) : 0;
}

function filterParams(extra = {}) {
  const p = new URLSearchParams();
  if (state.active !== "all") p.set("sources", state.active);
  if (state.levels.size !== LEVELS.length) p.set("levels", [...state.levels].join(",") || "none");
  if (state.search) p.set("q", state.search);
  if (state.regex) p.set("regex", "1");
  if (state.caseSensitive) p.set("case", "1");
  const since = rangeSince();
  if (since) p.set("since", String(since));
  const ch = mcChannel();
  if (ch) p.set("channel", ch);
  for (const [k, v] of Object.entries(extra)) p.set(k, v);
  return archiveParam(p);
}

function buildMatcher() {
  let text = null;
  $("search").parentElement.classList.remove("invalid");
  if (state.search) {
    if (state.regex) {
      try { const re = new RegExp(state.search, state.caseSensitive ? "" : "i"); text = (s) => re.test(s); }
      catch { $("search").parentElement.classList.add("invalid"); text = () => false; }
    } else if (state.caseSensitive) { const n = state.search; text = (s) => s.includes(n); }
    else { const n = state.search.toLowerCase(); text = (s) => s.toLowerCase().includes(n); }
  }
  const ch = mcChannel();
  state.matcher = (e) => {
    if (state.active !== "all" && e.source !== state.active) return false;
    if (ch && !(ch.startsWith("*") ? (e.channel || "").endsWith(ch.slice(1)) : (e.channel || "").startsWith(ch))) return false;
    if (!state.levels.has(e.level)) return false;
    const since = rangeSince();
    if (since && new Date(e.time).getTime() < since) return false;
    if (text && !text(e.message) && !text(e.channel || "")) return false;
    return true;
  };
}

function highlighter() {
  if (!state.search) return esc;
  let re;
  try {
    const src = state.regex ? state.search : state.search.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
    re = new RegExp(src, state.caseSensitive ? "g" : "gi");
  } catch { return esc; }
  return (s) => {
    let out = "", last = 0, m, guard = 0;
    re.lastIndex = 0;
    while ((m = re.exec(s)) && guard++ < 200) {
      if (m[0] === "") { re.lastIndex++; continue; }
      out += esc(s.slice(last, m.index)) + "<mark>" + esc(m[0]) + "</mark>";
      last = m.index + m[0].length;
    }
    return out + esc(s.slice(last));
  };
}

// ---------- tabs ----------
function sumStats() {
  const out = { total: 0, byLevel: {} };
  for (const st of Object.values(state.stats)) {
    out.total += st.total;
    for (const [k, v] of Object.entries(st.byLevel)) out.byLevel[k] = (out.byLevel[k] || 0) + v;
  }
  return out;
}

function renderTabs() {
  const tabs = $("tabs");
  const scroll = tabs.scrollLeft;
  tabs.innerHTML = "";
  const mk = (s) => {
    const b = document.createElement("button");
    const id = s ? s.id : "all";
    const st = id === "all" ? sumStats() : state.stats[id];
    const errs = st ? (st.byLevel.error || 0) + (st.byLevel.fatal || 0) : 0;
    const dim = s && !state.archive && s.kind !== "system" && s.kind !== "network" && (!s.running || !s.available) && !(st && st.total);
    b.className = "tab" + (state.active === id ? " active" : "") + (dim ? " dim" : "");
    b.setAttribute("role", "tab");
    const ico = s ? `<span class="ico">${srcIconHTML(s)}${!state.archive && s.running && s.kind !== "system" ? '<span class="run" title="läuft"></span>' : ""}</span>`
      : `<span class="ico">${icon("layers")}</span>`;
    b.innerHTML = ico + `<span class="name">${esc(s ? s.name : "Alle")}</span>` +
      (st && st.total ? `<span class="cnt">${num(st.total)}</span>` : "") +
      (errs ? `<span class="err" title="Fehler">${errs > 999 ? "999+" : errs}</span>` : "");
    if (s) {
      b.title = s.kind === "system" ? "Systemprotokolle" : s.kind === "network" ? "Netzwerkverbindungen (geöffnet/getrennt)"
        : s.kind === "minecraft" ? (s.running ? "Minecraft live verbunden (Logy-Mod)" : "Minecraft (Logy-Mod) – keine aktive Sitzung")
        : state.archive ? s.name
        : (s.available ? (s.running ? "läuft · " : "beendet · ") + s.resolvedFiles.join("\n") : "Keine Log-Dateien gefunden – in den Einstellungen anpassen");
    }
    b.onclick = () => selectTab(id);
    tabs.appendChild(b);
  };
  mk(null);
  for (const s of allSources()) if (s.enabled !== false) mk(s);
  if (!state.archive) {
    const add = document.createElement("button");
    add.className = "tab add"; add.innerHTML = icon("plus"); add.title = "App, Ordner oder Dateien hinzufügen";
    add.onclick = () => openSettings();
    tabs.appendChild(add);
  }
  tabs.scrollLeft = scroll;
}

function selectTab(id) {
  if (!$("trafficView").hidden) closeTraffic();
  if (id !== state.active) { state.mcSession = ""; state.mcStream = ""; }
  if (id !== "all" && !allSources().some((s) => s.id === id)) id = "all";
  state.active = id;
  if (!state.archive) store.set("active", id);
  renderTabs();
  renderLevelChips();
  updateMcPanel();
  reload();
}

function renderLevelChips() {
  const el = $("levels");
  el.innerHTML = "";
  const st = state.active === "all" ? sumStats() : state.stats[state.active] || { byLevel: {} };
  for (const l of LEVELS) {
    const b = document.createElement("button");
    b.className = "chip" + (state.levels.has(l) ? " on" : "");
    b.style.setProperty("--lv", `var(${LEVEL_VAR[l]})`);
    const n = st.byLevel[l] || 0;
    b.innerHTML = `<i></i>${LEVEL_LABEL[l]}<span class="n">${n ? num(n) : ""}</span>`;
    b.title = "Klick: umschalten · Doppelklick: nur dieses Level";
    b.onclick = (ev) => {
      if (ev.detail > 1) return;
      state.levels.has(l) ? state.levels.delete(l) : state.levels.add(l);
      onFilterChange();
    };
    b.ondblclick = () => { state.levels = new Set([l]); onFilterChange(); };
    el.appendChild(b);
  }
}

// ---------- rendering ----------
const iconCache = {};
function rowSrcIcon(e) {
  if (!(e.source in iconCache)) {
    const s = sourceById(e.source) || { id: e.source, kind: e.source === "system" ? "system" : "auto" };
    iconCache[e.source] = srcIconHTML(s);
  }
  return iconCache[e.source];
}

function rowHTML(e, hl) {
  return `<div class="row lv-${e.level}${state.selected.has(e.id) ? " sel" : ""}" data-id="${e.id}">` +
    `<span class="c-time">${fmtTime(e.time)}</span>` +
    `<span class="c-level">${e.level}</span>` +
    `<span class="c-src" title="${esc(e.sourceName)}">${rowSrcIcon(e)}${esc(e.sourceName)}</span>` +
    `<span class="c-msg">${e.channel ? `<span class="ch">${hl(e.channel)}</span>` : ""}${hl(e.message)}</span></div>`;
}

function emptyState() {
  const src = sourceById(state.active);
  const filtered = state.search || state.levels.size !== LEVELS.length || state.range;
  if (filtered) return { ic: "search", title: "Keine Treffer", text: "Für die aktuelle Suche bzw. die Filter gibt es keine Einträge." };
  if (state.archive) return { ic: "archive", title: "Keine Einträge", text: "Diese archivierte Sitzung enthält für die Auswahl keine Einträge." };
  if (src && src.kind === "minecraft") return { ic: "pickaxe", title: "Noch keine Minecraft-Daten", text: state.mcSessions.length ? "Für diese Auswahl gibt es keine Einträge." : "Sobald Minecraft mit der Logy-Mod startet, erscheinen hier Sitzung, Spiel-Logs und Pakete.", actions: state.mcSessions.length ? null : [["blocks", "Mod-Builder öffnen", openModBuilder]] };
  if (src && src.kind === "network") return { ic: "activity", title: "Noch keine Verbindungsereignisse", text: "Hier erscheint, wann eine App eine Verbindung öffnet oder trennt.", actions: [["activity", "Datenverkehr anzeigen", openTraffic]] };
  if (src && src.kind !== "system" && !src.available) {
    return {
      ic: "folder-search", title: `Keine Log-Dateien für „${src.name}“ gefunden`,
      text: (src.hint ? src.hint + "\n\n" : "") + "Wähle den Ordner oder die Dateien aus, in die diese App ihre Logs schreibt.",
      actions: [["folder-open", "Ordner wählen", () => assignPaths(src, "folder")], ["file-text", "Dateien wählen", () => assignPaths(src, "files")]],
    };
  }
  return {
    ic: "radio", title: "Noch keine neuen Einträge",
    text: "Die Ansicht zeigt nur, was seit dem Start von Logy passiert ist.\nÄltere Logs und frühere Sitzungen findest du im Archiv.",
    actions: [["archive", "Archiv öffnen", openArchive]],
  };
}

function renderAll(keepScroll = false) {
  const log = $("log");
  log.classList.toggle("no-src", state.active !== "all");
  log.classList.toggle("wrap", state.wrap);
  const hl = highlighter();
  $("rows").innerHTML = state.entries.map((e) => rowHTML(e, hl)).join("");
  $("loadMore").hidden = !state.hasMore;
  const empty = $("empty");
  empty.hidden = state.entries.length > 0;
  if (!state.entries.length) {
    const es = emptyState();
    empty.innerHTML = `${icon(es.ic, "lg")}<h3>${esc(es.title)}</h3><p>${esc(es.text)}</p>` +
      (es.actions ? `<div class="row-actions">${es.actions.map((a, i) => `<button class="btn${i === 0 ? " primary" : ""}" data-i="${i}">${icon(a[0])}${esc(a[1])}</button>`).join("")}</div>` : "");
    (es.actions || []).forEach((a, i) => { empty.querySelector(`[data-i="${i}"]`).onclick = a[2]; });
  }
  if (!keepScroll) log.scrollTop = log.scrollHeight;
  updateStatus();
}

function appendEntries(list) {
  const log = $("log");
  const atBottom = log.scrollHeight - log.scrollTop - log.clientHeight < 40;
  const hl = highlighter();
  state.entries.push(...list);
  $("rows").insertAdjacentHTML("beforeend", list.map((e) => rowHTML(e, hl)).join(""));
  $("empty").hidden = true;
  state.total += list.length;
  const over = state.entries.length - MAX_ROWS;
  if (over > 0) {
    const removed = state.entries.splice(0, over);
    const rows = $("rows");
    for (let i = 0; i < over && rows.firstChild; i++) rows.firstChild.remove();
    removed.forEach((e) => state.selected.delete(e.id));
    state.hasMore = true;
    $("loadMore").hidden = false;
  }
  if (atBottom) log.scrollTop = log.scrollHeight;
  else { state.pending += list.length; showJump(); }
  updateStatus();
}

function showJump() {
  $("jump").hidden = state.pending === 0;
  $("jumpCount").textContent = num(state.pending);
}

function updateStatus() {
  $("statusCount").textContent = `${num(state.entries.length)} angezeigt · ${num(state.total)} Treffer`;
  $("statusSel").textContent = state.selected.size ? `${state.selected.size} ausgewählt` : "";
}

// ---------- data ----------
async function reload() {
  buildMatcher();
  const token = ++state.queryToken;
  state.selected.clear(); state.anchor = null; state.pending = 0; showJump(); hideDetail();
  try {
    const r = await api("/api/logs?" + filterParams({ limit: PAGE }));
    if (token !== state.queryToken) return;
    state.entries = r.entries; state.total = r.total; state.hasMore = r.hasMore;
    renderAll();
  } catch (e) {
    if (token !== state.queryToken) return;
    state.entries = []; state.total = 0; renderAll();
    $("empty").innerHTML = `${icon("circle-alert", "lg")}<h3>Fehler</h3><p>${esc(e.message)}</p>`;
  }
}

async function loadOlder() {
  const log = $("log");
  const before = log.scrollHeight;
  const r = await api("/api/logs?" + filterParams({ limit: PAGE, offset: state.entries.length }));
  const known = new Set(state.entries.map((e) => e.id));
  state.entries = r.entries.filter((e) => !known.has(e.id)).concat(state.entries);
  state.hasMore = r.hasMore;
  renderAll(true);
  log.scrollTop = log.scrollHeight - before;
}

function connectStream() {
  const es = new EventSource("/api/stream");
  es.addEventListener("entries", (ev) => {
    if (state.archive) return;
    const list = JSON.parse(ev.data).filter(state.matcher);
    if (!list.length) return;
    if (!state.live) { state.pending += list.length; showJump(); return; }
    appendEntries(list);
  });
  es.onopen = () => { $("statusConn").textContent = "verbunden"; $("statusConn").className = "conn ok"; };
  es.onerror = () => { $("statusConn").textContent = "Verbindung getrennt – versuche erneut…"; $("statusConn").className = "conn bad"; };
}

async function refreshSources() {
  try {
    const list = await api("/api/sources");
    const sig = JSON.stringify(list.map((s) => [s.id, s.name, s.running, s.available, s.hasIcon, s.enabled]));
    state.sources = list;
    if (sig !== refreshSources.sig) {
      refreshSources.sig = sig;
      for (const k in iconCache) delete iconCache[k];
      if (!state.archive) renderTabs();
      if ($("dlgSettings").open) renderSourceList();
    }
  } catch { /* offline */ }
}

async function refreshStats() {
  if (state.archive) return;
  try {
    const r = await api("/api/stats");
    state.stats = r.sources || {};
    renderTabs();
    renderLevelChips();
  } catch { /* offline */ }
}

// ---------- selection & detail ----------
function onRowClick(ev) {
  const row = ev.target.closest(".row");
  if (!row || window.getSelection().toString()) return;
  const id = +row.dataset.id;
  const idx = state.entries.findIndex((e) => e.id === id);
  if (ev.shiftKey && state.anchor !== null) {
    const a = state.entries.findIndex((e) => e.id === state.anchor);
    const [lo, hi] = a < idx ? [a, idx] : [idx, a];
    if (!(ev.ctrlKey || ev.metaKey)) state.selected.clear();
    for (let i = lo; i <= hi; i++) state.selected.add(state.entries[i].id);
  } else if (ev.ctrlKey || ev.metaKey) {
    state.selected.has(id) ? state.selected.delete(id) : state.selected.add(id);
    state.anchor = id;
  } else {
    if (state.selected.size === 1 && state.selected.has(id)) { state.selected.clear(); hideDetail(); }
    else { state.selected.clear(); state.selected.add(id); }
    state.anchor = id;
  }
  document.querySelectorAll("#rows .row.sel").forEach((r) => r.classList.remove("sel"));
  for (const sid of state.selected) {
    const r = document.querySelector(`#rows .row[data-id="${sid}"]`);
    if (r) r.classList.add("sel");
  }
  if (state.selected.size === 1) showDetail(state.entries.find((e) => state.selected.has(e.id)));
  else hideDetail();
  updateStatus();
}

let detailEntry = null;
function showDetail(e) {
  if (!e) return;
  detailEntry = e;
  $("detail").hidden = false;
  $("detailTitle").textContent = `#${e.id} · ${fmtTime(e.time)} · ${e.level.toUpperCase()} · ${e.sourceName}${e.channel ? " · " + e.channel : ""}`;
  $("detailBody").textContent = e.message;
}
function hideDetail() { $("detail").hidden = true; detailEntry = null; }

async function showContext(e) {
  const list = await api(`/api/logs/${e.id}/context?` + archiveParam(new URLSearchParams({ n: 30 })));
  $("contextTitle").innerHTML = `${icon("layers")}Kontext von #${e.id} <span class="muted">(${esc(e.sourceName)})</span>`;
  $("contextBody").innerHTML = list.map((x) => `<div class="${x.id === e.id ? "target" : ""} lv-${x.level}">${esc(lineOf(x))}</div>`).join("");
  $("dlgContext").showModal();
  const t = $("contextBody").querySelector(".target");
  if (t) t.scrollIntoView({ block: "center" });
}

function selectedOrVisible() {
  return state.selected.size ? state.entries.filter((e) => state.selected.has(e.id)) : state.entries;
}

// ---------- download menu (kept inside the window) ----------
function toggleDownloadMenu(ev) {
  ev.stopPropagation();
  const menu = $("downloadMenu");
  if (menu.classList.contains("open")) { menu.classList.remove("open"); return; }
  menu.classList.add("open");
  const r = $("btnDownload").getBoundingClientRect();
  const mw = menu.offsetWidth, mh = menu.offsetHeight, pad = 8;
  let left = r.right - mw;
  left = Math.max(pad, Math.min(left, window.innerWidth - mw - pad));
  let top = r.bottom + 4;
  if (top + mh > window.innerHeight - pad) top = Math.max(pad, r.top - mh - 4);
  menu.style.left = left + "px";
  menu.style.top = top + "px";
}

// ---------- archive ----------
async function openArchive() {
  const list = await api("/api/archive");
  const days = state.info ? state.info.archiveDays : 30;
  $("archiveNote").textContent = `Bei jedem Start von Logy wird die vorherige Sitzung hierher verschoben und ${days} Tage aufbewahrt.` +
    " „Vor dem Start“ enthält ältere Zeilen, die beim Öffnen bereits in den Log-Dateien standen.";
  const el = $("archiveList");
  if (!list.length) {
    el.innerHTML = `<div class="empty">${icon("archive", "lg")}<h3>Das Archiv ist leer</h3><p>Nach dem nächsten Neustart von Logy erscheint die aktuelle Sitzung hier.</p></div>`;
  } else {
    el.innerHTML = list.map((a) => {
      const names = Object.entries(a.names || {}).sort((x, y) => (a.sources[y[0]] || 0) - (a.sources[x[0]] || 0)).map((x) => x[1]);
      const title = a.kind === "before" ? "Vor dem Start" : "Sitzung";
      const range = a.kind === "before" ? `${fmtShort(a.start)} – ${fmtShort(a.end)}` :
        (new Date(a.start).toDateString() === new Date(a.end).toDateString() ? `${fmtShort(a.start)} – ${fmtClock(a.end)}` : `${fmtShort(a.start)} – ${fmtShort(a.end)}`);
      return `<div class="arc ${a.kind}"><div class="kind">${icon(a.kind === "before" ? "clock" : "history")}</div>
        <div class="title"><b>${title} · ${esc(range)}</b><small>${num(a.entries)} Einträge · ${fmtSize(a.size)}${names.length ? " · " + esc(names.slice(0, 6).join(", ")) : ""}</small></div>
        <button class="btn small primary" data-open="${esc(a.id)}">${icon("external-link")}Öffnen</button>
        <button class="btn small ghost icon danger" data-del="${esc(a.id)}" title="Löschen">${icon("trash-2")}</button></div>`;
    }).join("");
    el.querySelectorAll("[data-open]").forEach((b) => { b.onclick = () => { $("dlgArchive").close(); enterArchive(list.find((x) => x.id === b.dataset.open)); }; });
    el.querySelectorAll("[data-del]").forEach((b) => {
      b.onclick = async () => {
        if (!confirm("Diese archivierte Sitzung endgültig löschen?")) return;
        await api("/api/archive/" + encodeURIComponent(b.dataset.del), { method: "DELETE" });
        if (state.archive && state.archive.id === b.dataset.del) leaveArchive();
        openArchive();
      };
    });
  }
  if (!$("dlgArchive").open) $("dlgArchive").showModal();
}

async function enterArchive(a) {
  state.archive = a;
  state.archiveSources = Object.keys(a.sources || {}).map((id) => {
    const live = state.sources.find((s) => s.id === id);
    return { id, name: (a.names || {})[id] || id, kind: id === "system" ? "system" : (live ? live.kind : "auto"), exe: live && live.exe, enabled: true };
  }).sort((x, y) => (x.kind === "system" ? -1 : y.kind === "system" ? 1 : x.name.localeCompare(y.name)));
  for (const k in iconCache) delete iconCache[k];
  const title = a.kind === "before" ? "Vor dem Start" : "Sitzung";
  $("archiveTitle").innerHTML = `<b>Archiv</b> · ${title} vom ${esc(fmtShort(a.start))} bis ${esc(fmtShort(a.end))} · ${num(a.entries)} Einträge`;
  $("archiveBar").hidden = false;
  $("btnLive").disabled = true; $("btnClear").disabled = true;
  const r = await api("/api/stats?archive=" + encodeURIComponent(a.id));
  state.stats = r.sources || {};
  state.active = "all";
  renderTabs(); renderLevelChips(); updateMcPanel(); reload();
}

function leaveArchive() {
  state.archive = null;
  $("archiveBar").hidden = true;
  $("btnLive").disabled = false; $("btnClear").disabled = false;
  for (const k in iconCache) delete iconCache[k];
  state.active = store.get("active", "all");
  refreshStats().then(() => selectTab(state.active));
}

// ---------- file / folder picker ----------
let picker = null;
function pickPaths(mode, title) {
  return new Promise((resolve) => {
    picker = { mode, resolve, selected: new Set(), path: "" };
    $("pickerTitle").innerHTML = icon(mode === "folder" ? "folder-open" : "file-text") + esc(title || (mode === "folder" ? "Ordner auswählen" : "Dateien auswählen"));
    $("pickerOk").textContent = mode === "folder" ? "Diesen Ordner wählen" : "Auswählen";
    $("dlgPicker").showModal();
    $("dlgPicker").onclose = () => { if (picker && picker.resolve) { picker.resolve(null); picker = null; } };
    pickerLoad("");
  });
}

async function pickerLoad(path) {
  let r;
  try { r = await api("/api/fs?path=" + encodeURIComponent(path)); }
  catch (e) { $("pickerInfo").textContent = e.message; return; }
  picker.path = r.path; picker.parent = r.parent; picker.sep = r.sep;
  $("pickerPath").value = r.path;
  $("pickerRoots").innerHTML = r.roots.map((x, i) => `<button class="side-item" data-i="${i}">${icon(i === 0 && x.name === "Benutzerordner" ? "house" : "hard-drive")}${esc(x.name)}</button>`).join("");
  $("pickerRoots").querySelectorAll("button").forEach((b) => { b.onclick = () => pickerLoad(r.roots[+b.dataset.i].path); });
  const list = $("pickerList");
  list.innerHTML = r.entries.map((e, i) => {
    const logLike = !e.dir && /\.(log|txt|out|err|jsonl)$|\.log\./i.test(e.name);
    return `<div class="pk${picker.selected.has(e.path) ? " sel" : ""}${logLike ? " logfile" : ""}" data-i="${i}">${icon(e.dir ? "folder" : "file-text", e.dir ? "folder" : "")}<span class="name">${esc(e.name)}</span>` +
      `<span class="meta">${e.dir ? "" : fmtSize(e.size) + " · " + fmtShort(e.mtime)}</span></div>`;
  }).join("") || `<div class="empty small"><p>Leerer Ordner</p></div>`;
  list.querySelectorAll(".pk").forEach((row) => {
    const e = r.entries[+row.dataset.i];
    row.onclick = () => {
      if (e.dir) { pickerLoad(e.path); return; }
      if (picker.mode !== "files") return;
      picker.selected.has(e.path) ? picker.selected.delete(e.path) : picker.selected.add(e.path);
      row.classList.toggle("sel");
      pickerInfo();
    };
  });
  pickerInfo();
}

function pickerInfo() {
  $("pickerInfo").textContent = picker.mode === "files" ? `${picker.selected.size} Datei(en) ausgewählt` : "Alle Log-Dateien in diesem Ordner und seinen Unterordnern";
  $("pickerOk").disabled = picker.mode === "files" && picker.selected.size === 0;
}

function pickerConfirm() {
  if (!picker) return;
  const p = picker;
  const res = p.mode === "folder" ? [p.path.replace(/[\\/]$/, "") + p.sep + "**"] : [...p.selected];
  picker = null;
  $("dlgPicker").close();
  p.resolve(res);
}

function folderName(paths) {
  const p = paths[0].replace(/[\\/]\*\*$/, "");
  const parts = p.split(/[\\/]/).filter(Boolean);
  const last = parts[parts.length - 1] || p;
  return /^(logs?|Logs?)$/.test(last) && parts.length > 1 ? parts[parts.length - 2] : last.replace(/\.[^.]+$/, "");
}

// Give an app (auto or manual) new paths.
async function assignPaths(src, mode) {
  const paths = await pickPaths(mode, `Logs für „${src.name}“`);
  if (!paths) return;
  try {
    if (src.kind === "auto") await api(`/api/sources/${encodeURIComponent(src.id)}/paths`, { method: "POST", body: JSON.stringify({ paths }) });
    else await api("/api/sources/" + encodeURIComponent(src.id), { method: "PUT", body: JSON.stringify({ paths, enabled: true }) });
    toast(`Pfade für „${src.name}“ gespeichert`);
    await refreshSources();
    setTimeout(reload, 1500);
  } catch (e) { toast("Fehler: " + e.message, "circle-alert"); }
}

async function addPathsSource(mode) {
  const paths = await pickPaths(mode);
  if (!paths) return;
  const name = prompt("Name für den neuen Reiter:", folderName(paths));
  if (!name) return;
  try {
    const s = await api("/api/sources", { method: "POST", body: JSON.stringify({ name, paths }) });
    toast(`„${s.name}“ hinzugefügt`);
    await refreshSources(); renderSourceList();
    setTimeout(() => selectTab(s.id), 1200);
  } catch (e) { toast("Fehler: " + e.message, "circle-alert"); }
}

// ---------- settings ----------
function openSettings(pane = "apps") {
  showPane(pane);
  renderSourceList();
  loadSettings();
  if (!$("dlgSettings").open) $("dlgSettings").showModal();
}

function showPane(name) {
  document.querySelectorAll("#dlgSettings .side-item").forEach((b) => b.classList.toggle("active", b.dataset.pane === name));
  $("paneApps").hidden = name !== "apps";
  $("paneGeneral").hidden = name !== "general";
}

function renderSourceList() {
  const el = $("sourceList");
  const open = new Set([...el.querySelectorAll(".src.open")].map((x) => x.dataset.id));
  el.innerHTML = "";
  for (const s of state.sources) {
    if (s.kind === "system" || s.kind === "network" || s.kind === "minecraft") continue;
    const div = document.createElement("div");
    div.className = "src" + (open.has(s.id) ? " open" : "");
    div.dataset.id = s.id;
    const status = s.kind === "manual" && !s.exe ? `<span class="badge">Ordner/Dateien</span>`
      : s.running ? `<span class="badge ok">läuft</span>` : `<span class="badge">beendet</span>`;
    const files = s.available ? `${s.resolvedFiles.length} Datei(en): ${s.resolvedFiles.map((f) => f.split(/[\\/]/).pop()).join(", ")}` : "keine Log-Dateien gefunden";
    div.innerHTML = `<div class="src-head"><span class="appico">${srcIconHTML(s)}</span>
        <span class="title"><b>${esc(s.name)}</b><small>${esc(files)}</small></span>
        ${s.kind === "manual" ? '<span class="badge">manuell</span>' : '<span class="badge">automatisch</span>'}${status}
        ${s.available ? "" : '<span class="badge warn">keine Logs</span>'}
        <button class="btn small" data-act="edit">${icon("folder-search")}Pfade</button>
        ${s.kind === "manual" ? `<button class="btn small ghost icon danger" data-act="del" title="Entfernen">${icon("trash-2")}</button>` : ""}</div>
      <div class="src-edit" ${open.has(s.id) ? "" : "hidden"}>
        <textarea rows="${Math.max(2, (s.paths || []).length)}" spellcheck="false">${esc((s.paths || []).join("\n"))}</textarea>
        ${s.hint ? `<div class="hint">${esc(s.hint)}</div>` : ""}
        <div class="row-actions">
          <button class="btn small" data-act="folder">${icon("folder-open")}Ordner wählen</button>
          <button class="btn small" data-act="files">${icon("file-text")}Dateien wählen</button>
          <button class="btn small primary" data-act="save">${icon("check")}Speichern</button>
          <span class="test-result"></span>
        </div>
      </div>`;
    const edit = div.querySelector(".src-edit"), ta = div.querySelector("textarea"), res = div.querySelector(".test-result");
    const paths = () => ta.value.split("\n").map((x) => x.trim()).filter(Boolean);
    div.querySelector('[data-act="edit"]').onclick = () => { edit.hidden = !edit.hidden; div.classList.toggle("open", !edit.hidden); };
    const pick = async (mode) => {
      const p = await pickPaths(mode, `Logs für „${s.name}“`);
      if (p) ta.value = (mode === "files" ? p : p).join("\n");
    };
    div.querySelector('[data-act="folder"]').onclick = () => pick("folder");
    div.querySelector('[data-act="files"]').onclick = () => pick("files");
    div.querySelector('[data-act="save"]').onclick = async () => {
      try {
        if (s.kind === "auto") await api(`/api/sources/${encodeURIComponent(s.id)}/paths`, { method: "POST", body: JSON.stringify({ paths: paths() }) });
        else await api("/api/sources/" + encodeURIComponent(s.id), { method: "PUT", body: JSON.stringify({ name: s.name, paths: paths(), enabled: true }) });
        toast("Gespeichert"); await refreshSources(); renderSourceList(); setTimeout(reload, 1500);
      } catch (e) { res.textContent = "Fehler: " + e.message; }
    };
    const del = div.querySelector('[data-act="del"]');
    if (del) del.onclick = async () => {
      if (!confirm(`„${s.name}“ entfernen? Die Log-Dateien selbst bleiben erhalten.`)) return;
      await api("/api/sources/" + encodeURIComponent(s.id), { method: "DELETE" });
      toast("Entfernt"); await refreshSources(); renderSourceList();
      if (state.active === s.id) selectTab("all");
    };
    el.appendChild(div);
  }
  if (!el.children.length) el.innerHTML = `<div class="empty">${icon("app-window", "lg")}<h3>Noch keine Apps</h3><p>Sobald du eine App öffnest, erscheint sie hier automatisch.</p></div>`;
}

async function loadSettings() {
  const s = await api("/api/settings");
  $("setArchiveDays").value = s.archiveDays;
  $("setAutoDetect").checked = s.autoDetect;
  $("setSystemLogs").checked = s.systemLogs;
  $("setNetwork").checked = s.networkMonitor;
  $("setSystemLabel").textContent = state.info.platform === "windows" ? "Windows-Ereignisprotokolle sammeln" : "Systemprotokolle (journald/syslog) sammeln";
  $("cfgPath").textContent = state.info.configPath;
  $("settingsMsg").textContent = "";
}

async function saveSettings() {
  try {
    const s = await api("/api/settings", { method: "PUT", body: JSON.stringify({
      archiveDays: +$("setArchiveDays").value, autoDetect: $("setAutoDetect").checked, systemLogs: $("setSystemLogs").checked,
      networkMonitor: $("setNetwork").checked }) });
    state.info.archiveDays = s.archiveDays;
    $("settingsMsg").textContent = "Gespeichert.";
    refreshSources();
  } catch (e) { $("settingsMsg").textContent = "Fehler: " + e.message; }
}

// ---------- installed apps ----------
let installed = [];
async function openInstalled() {
  $("instDetail").hidden = true;
  $("instList").innerHTML = `<div class="empty small">${icon("loader-circle", "spin")}<p>Installierte Apps werden geladen…</p></div>`;
  $("dlgInstalled").showModal();
  $("instSearch").value = "";
  $("instSearch").focus();
  installed = await api("/api/installed");
  renderInstalled();
}

function renderInstalled() {
  const q = $("instSearch").value.toLowerCase();
  const list = installed.filter((a) => !q || a.name.toLowerCase().includes(q) || (a.publisher || "").toLowerCase().includes(q)).slice(0, 300);
  $("instList").innerHTML = list.map((a) => `<button class="inst-item" data-id="${esc(a.id)}">` +
    `<img src="/api/installed/${encodeURIComponent(a.id)}/icon" alt="" loading="lazy" onerror="this.outerHTML='<span class=&quot;ph&quot;>${icon("app-window").replace(/"/g, "&quot;")}</span>'">` +
    `<span>${esc(a.name)}</span><small>${esc(a.publisher || "")}</small></button>`).join("") ||
    `<div class="empty small"><p>Keine App gefunden.</p></div>`;
  $("instList").querySelectorAll(".inst-item").forEach((b) => { b.onclick = () => pickInstalled(installed.find((a) => a.id === b.dataset.id)); });
}

async function pickInstalled(a) {
  const d = $("instDetail");
  d.hidden = false;
  d.innerHTML = `<p>${icon("loader-circle", "spin")} Suche Log-Dateien von <b>${esc(a.name)}</b>…</p>`;
  const r = await api(`/api/installed/${encodeURIComponent(a.id)}/discover`);
  const add = async (paths) => {
    try {
      const s = await api(`/api/installed/${encodeURIComponent(a.id)}`, { method: "POST", body: JSON.stringify({ paths }) });
      $("dlgInstalled").close();
      toast(`„${s.name}“ hinzugefügt`);
      await refreshSources(); renderSourceList();
      setTimeout(() => selectTab(s.id), 1200);
    } catch (e) { toast("Fehler: " + e.message, "circle-alert"); }
  };
  if (r.files && r.files.length) {
    d.innerHTML = `<p>${icon("check")} <b>${r.files.length} Log-Datei(en)</b> von ${esc(a.name)} gefunden:</p>
      <pre class="test-result">${esc(r.files.slice(0, 8).join("\n"))}${r.files.length > 8 ? "\n…" : ""}</pre>
      <div class="row-actions"><button class="btn primary" data-a="add">${icon("plus")}Hinzufügen</button>
      <button class="btn" data-a="folder">${icon("folder-open")}Anderen Ordner wählen</button></div>`;
    d.querySelector('[data-a="add"]').onclick = () => add(r.paths);
  } else {
    d.innerHTML = `<p>${icon("triangle-alert")} Für <b>${esc(a.name)}</b> wurden keine Log-Dateien gefunden. Wähle den Ordner oder die Dateien, in die die App ihre Logs schreibt.</p>
      <div class="row-actions"><button class="btn primary" data-a="folder">${icon("folder-open")}Ordner wählen</button>
      <button class="btn" data-a="files">${icon("file-text")}Dateien wählen</button></div>`;
    d.querySelector('[data-a="files"]').onclick = async () => { const p = await pickPaths("files", `Logs für „${a.name}“`); if (p) add(p); };
  }
  d.querySelector('[data-a="folder"]').onclick = async () => { const p = await pickPaths("folder", `Logs für „${a.name}“`); if (p) add(p); };
}


// ---------- traffic ("Datenverkehr") ----------
let trafficTimer = null;
const closedGroups = new Set();
function fmtRate(n) {
  if (n >= 1 << 20) return (n / (1 << 20)).toFixed(1) + " MB/s";
  if (n >= 1 << 10) return (n / (1 << 10)).toFixed(n >= 100 << 10 ? 0 : 1) + " KB/s";
  return n + " B/s";
}
function fmtBytes(n) {
  if (n >= 1 << 30) return (n / (1 << 30)).toFixed(2) + " GB";
  if (n >= 1 << 20) return (n / (1 << 20)).toFixed(1) + " MB";
  return Math.round(n / 1024) + " KB";
}
function fmtAge(iso) {
  const s = Math.max(0, Math.round((Date.now() - new Date(iso).getTime()) / 1000));
  if (s < 60) return s + " s";
  if (s < 3600) return Math.floor(s / 60) + " min";
  return Math.floor(s / 3600) + " h " + Math.floor((s % 3600) / 60) + " min";
}

function openTraffic() {
  if (state.archive) leaveArchive();
  $("trafficView").hidden = false;
  document.querySelector(".toolbar").hidden = true;
  document.querySelector(".content").hidden = true;
  $("btnTraffic").classList.add("on");
  refreshTraffic();
  clearInterval(trafficTimer);
  trafficTimer = setInterval(refreshTraffic, 2000);
}
function closeTraffic() {
  clearInterval(trafficTimer); trafficTimer = null;
  $("trafficView").hidden = true;
  document.querySelector(".toolbar").hidden = false;
  document.querySelector(".content").hidden = false;
  $("btnTraffic").classList.remove("on");
}

async function refreshTraffic() {
  let t;
  try { t = await api("/api/traffic"); } catch { return; }
  if (!t.enabled) {
    $("tList").innerHTML = `<div class="empty">${icon("activity", "lg")}<h3>Netzwerküberwachung ist aus</h3><p>Du kannst sie unter Einstellungen → Allgemein einschalten.</p></div>`;
    return;
  }
  const last = t.rates && t.rates.length ? t.rates[t.rates.length - 1] : { rx: 0, tx: 0 };
  $("tRx").textContent = fmtRate(last.rx);
  $("tTx").textContent = fmtRate(last.tx);
  $("tRxTotal").textContent = "seit Start " + fmtBytes(t.totalRx);
  $("tTxTotal").textContent = "seit Start " + fmtBytes(t.totalTx);
  drawChart(t.rates || []);
  const q = $("tFilter").value.toLowerCase();
  const only = $("tOnlyApps").checked;
  const conns = (t.conns || []).filter((c) => (!only || c.appId) &&
    (!q || [c.appName, c.host, c.remote, c.local, c.service, String(c.remotePort)].join(" ").toLowerCase().includes(q)));
  const groups = new Map();
  for (const c of conns) {
    const k = c.appId || c.appName;
    if (!groups.has(k)) groups.set(k, { id: c.appId, name: c.appName, list: [] });
    groups.get(k).list.push(c);
  }
  $("tConns").textContent = num(conns.length);
  $("tApps").textContent = `${groups.size} App${groups.size === 1 ? "" : "s"}`;
  const sorted = [...groups.values()].sort((a, b) => (b.id ? 1 : 0) - (a.id ? 1 : 0) || b.list.length - a.list.length || a.name.localeCompare(b.name));
  const el = $("tList");
  const scroll = el.scrollTop;
  el.innerHTML = sorted.map((g) => {
    const k = g.id || g.name;
    const ico = g.id ? srcIconHTML(sourceById(g.id) || { id: g.id, kind: "auto" }) : icon("app-window");
    return `<div class="tgroup${closedGroups.has(k) ? " closed" : ""}" data-k="${esc(k)}">
      <div class="tgroup-head">${ico}<b>${esc(g.name)}</b><span class="muted">${g.list.length} Verbindung${g.list.length === 1 ? "" : "en"}</span>${icon("chevron-down", "chev")}</div>
      ${g.list.map((c) => `<div class="trow">
        <span class="host">${c.remote ? esc(c.host || c.remoteIp) + (c.host ? `<small>${esc(c.remoteIp)}</small>` : "") : `<span class="muted">lokal ${esc(c.local)}</span>`}</span>
        <span>${c.remote ? `<span class="mono">:${c.remotePort}</span> ` : ""}<span class="svc">${esc(c.service || "")}</span></span>
        <span class="pill ${c.proto.toLowerCase()}">${esc(c.proto)}</span>
        <span class="muted">${esc(c.state === "ESTABLISHED" ? "verbunden" : c.state === "OFFEN" ? "offen" : c.state)}</span>
        <span class="muted">${fmtAge(c.since)}</span></div>`).join("")}
    </div>`;
  }).join("") || `<div class="empty">${icon("plug", "lg")}<h3>Keine Verbindungen</h3><p>${q || only ? "Keine Verbindung passt zum Filter." : "Gerade sind keine Verbindungen offen."}</p></div>`;
  el.scrollTop = scroll;
  el.querySelectorAll(".tgroup-head").forEach((h) => {
    h.onclick = () => {
      const g = h.parentElement; g.classList.toggle("closed");
      g.classList.contains("closed") ? closedGroups.add(g.dataset.k) : closedGroups.delete(g.dataset.k);
    };
  });
}

function drawChart(rates) {
  const cv = $("tChart");
  const dpr = window.devicePixelRatio || 1;
  const w = cv.clientWidth, h = cv.clientHeight;
  if (!w) return;
  cv.width = w * dpr; cv.height = h * dpr;
  const g = cv.getContext("2d");
  g.scale(dpr, dpr);
  g.clearRect(0, 0, w, h);
  const css = getComputedStyle(document.documentElement);
  const pts = rates.slice(-120);
  const max = Math.max(1024, ...pts.map((r) => Math.max(r.rx, r.tx)));
  g.strokeStyle = css.getPropertyValue("--line"); g.lineWidth = 1;
  g.fillStyle = css.getPropertyValue("--muted"); g.font = "10px system-ui, sans-serif";
  for (let i = 0; i <= 2; i++) {
    const y = 6 + (h - 12) * i / 2;
    g.beginPath(); g.moveTo(0, y); g.lineTo(w, y); g.stroke();
  }
  g.fillText(fmtRate(Math.round(max)), 4, 14);
  const line = (key, color) => {
    if (pts.length < 2) return;
    g.strokeStyle = color; g.lineWidth = 1.8; g.beginPath();
    pts.forEach((r, i) => {
      const x = w - (pts.length - 1 - i) * (w / 119);
      const y = h - 6 - (h - 12) * (r[key] / max);
      i ? g.lineTo(x, y) : g.moveTo(x, y);
    });
    g.stroke();
  };
  line("rx", css.getPropertyValue("--info").trim());
  line("tx", css.getPropertyValue("--warn").trim());
}

// ---------- mod builder ----------
const mod = { data: null, target: null, variant: null };
async function openModBuilder() {
  $("modResult").hidden = true;
  if (!$("dlgMod").open) $("dlgMod").showModal();
  $("modTargets").innerHTML = `<p class="muted">${icon("loader-circle", "spin")} Suche Minecraft-Installationen…</p>`;
  mod.data = await api("/api/modbuilder");
  const d = mod.data.defaults;
  $("modIn").checked = d.inbound; $("modOut").checked = d.outbound; $("modContent").checked = d.content;
  $("modSummary").value = d.summarySeconds; $("modMax").value = d.maxFileMB;
  $("modThrottle").checked = d.throttleMovement !== false; $("modActions").checked = d.actions !== false;
  if (!mod.target || !mod.data.targets.some((t) => t.id === mod.target.id)) mod.target = mod.data.targets.find((t) => t.fabric) || mod.data.targets[0] || null;
  else mod.target = mod.data.targets.find((t) => t.id === mod.target.id);
  mod.variant = (mod.target && mod.target.variant) || (mod.data.variants[0] && mod.data.variants[0].id);
  renderModBuilder();
}

function renderModBuilder() {
  const ts = mod.data.targets;
  $("modTargets").innerHTML = ts.map((t) => {
    const loader = t.fabric ? `<span class="badge ok">${esc(t.loader || "Fabric")}</span>`
      : t.loader ? `<span class="badge warn">${esc(t.loader)} – nicht unterstützt</span>` : `<span class="badge warn">kein Fabric</span>`;
    return `<button class="mtarget${mod.target && mod.target.id === t.id ? " sel" : ""}" data-id="${esc(t.id)}">
      <span class="kind">${icon(t.kind === "server" ? "server" : "gamepad-2")}</span>
      <span class="t" title="${esc(t.dir)}"><b>${esc(t.name)}</b><small>${esc([t.kind === "server" ? "Server" : t.launcher, t.version ? "Minecraft " + t.version : "Version unbekannt"].filter(Boolean).join(" · "))}</small><small class="path">${esc(t.dir)}</small></span>
      <span class="badges">${loader}${t.installed ? '<span class="badge ok">Logy-Mod installiert</span>' : ""}</span></button>`;
  }).join("") || `<p class="muted">Keine Minecraft-Installation gefunden. Wähle einen Ordner oder Server-Ordner.</p>`;
  $("modTargets").querySelectorAll(".mtarget").forEach((b) => {
    b.onclick = () => {
      mod.target = ts.find((t) => t.id === b.dataset.id);
      if (mod.target.variant) mod.variant = mod.target.variant;
      renderModBuilder();
    };
  });
  $("modVariants").innerHTML = mod.data.variants.map((v) => `<label class="mvar${mod.variant === v.id ? " sel" : ""}">
    <input type="radio" name="modvar" value="${esc(v.id)}" ${mod.variant === v.id ? "checked" : ""} ${v.available ? "" : "disabled"}>
    <b>${esc(v.label)}</b><small>${v.available ? esc(v.range) : "in diesem Build nicht enthalten"}</small></label>`).join("");
  $("modVariants").querySelectorAll("input").forEach((i) => { i.onchange = () => { mod.variant = i.value; renderModBuilder(); }; });
  const t = mod.target;
  let info = "";
  if (t && t.version && !t.variant) info = `Minecraft ${t.version} wird nicht unterstützt (ab 1.20.5).`;
  else if (t && !t.fabric) info = "Hinweis: Für diesen Ordner wurde kein Fabric Loader erkannt – installiere ihn zuerst (fabricmc.net/use).";
  else if (t && t.variant && mod.variant !== t.variant) info = `Achtung: Diese Installation nutzt Minecraft ${t.version}.`;
  $("modInfo").textContent = info;
  $("modInstall").disabled = !t || !mod.variant;
  $("modUninstall").hidden = !(t && t.installed);
}

function modOptions() {
  return {
    inbound: $("modIn").checked, outbound: $("modOut").checked, content: $("modContent").checked,
    maxContentLength: 400, summarySeconds: +$("modSummary").value || 0, maxFileMB: +$("modMax").value || 200,
    include: [], exclude: $("modFilter").checked ? mod.data.defaults.exclude : [],
    excludeSent: mod.data.defaults.excludeSent || [], throttleMovement: $("modThrottle").checked, actions: $("modActions").checked,
    liveLink: true, logyPort: mod.data.defaults.logyPort || 7878,
  };
}

function modResult(ok, html) {
  const r = $("modResult");
  r.hidden = false; r.className = "mod-result " + (ok ? "ok" : "err");
  r.innerHTML = html;
}

async function modInstall() {
  const t = mod.target;
  $("modInstall").disabled = true;
  try {
    const r = await api("/api/modbuilder/install", { method: "POST", body: JSON.stringify({ dir: t.dir, name: t.name, kind: t.kind, variant: mod.variant, options: modOptions() }) });
    modResult(true, `<p>${icon("circle-check")} <b>Mod gebaut und installiert.</b></p>
      <p class="muted small">Datei: <code>${esc(r.jar)}</code></p>
      <p>Starte ${t.kind === "server" ? "den Server" : "Minecraft mit dem Fabric-Profil"}. Die Mod meldet sich dann automatisch bei Logy: Im Reiter <b>Minecraft</b> erscheinen Sitzung, Spiel-Logs und Pakete live.</p>`);
    await refreshSources();
    mod.data = await api("/api/modbuilder");
    mod.target = mod.data.targets.find((x) => x.id === t.id) || t;
    renderModBuilder();
  } catch (e) {
    modResult(false, `<p>${icon("circle-alert")} ${esc(e.message)}</p>`);
  } finally { $("modInstall").disabled = false; }
}

async function modUninstall() {
  const t = mod.target;
  if (!confirm(`Logy-Mod aus „${t.name}“ entfernen?`)) return;
  try {
    await api("/api/modbuilder/uninstall", { method: "POST", body: JSON.stringify({ dir: t.dir }) });
    modResult(true, `<p>${icon("check")} Mod entfernt.</p>`);
    openModBuilder();
  } catch (e) { modResult(false, `<p>${icon("circle-alert")} ${esc(e.message)}</p>`); }
}

async function modAddDir(kind) {
  const p = await pickPaths("folder", kind === "server" ? "Minecraft-Server-Ordner wählen" : "Minecraft-Ordner wählen (mit mods/-Ordner)");
  if (!p) return;
  const dir = p[0].replace(/[\\/]\*\*$/, "");
  try {
    const targets = await api("/api/modbuilder/target", { method: "POST", body: JSON.stringify({ dir }) });
    mod.data.targets = targets;
    mod.target = targets.find((t) => t.dir === dir) || mod.target;
    if (mod.target && mod.target.variant) mod.variant = mod.target.variant;
    renderModBuilder();
  } catch (e) { toast("Fehler: " + e.message, "circle-alert"); }
}


// ---------- Minecraft tab (live data from the Logy mod) ----------
let mcTimer = null;
function mcChannel() {
  if (state.active !== "minecraft") return "";
  if (state.mcSession && state.mcStream) return state.mcSession + " · " + state.mcStream;
  if (state.mcSession) return state.mcSession + " ";
  if (state.mcStream) return "* · " + state.mcStream;
  return "";
}

function isMcTab() {
  const s = sourceById(state.active);
  return !!s && s.kind === "minecraft";
}

function updateMcPanel() {
  const show = isMcTab() && !state.archive;
  $("mcPanel").hidden = !isMcTab();
  $("mcSessions").hidden = !show;
  clearInterval(mcTimer); mcTimer = null;
  document.querySelectorAll("#mcStream button").forEach((b) => b.classList.toggle("on", b.dataset.s === state.mcStream));
  if (show) { refreshMc(); mcTimer = setInterval(refreshMc, 3000); }
}

function fmtDur(ms) {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return s + " s";
  if (s < 3600) return Math.floor(s / 60) + " min";
  return Math.floor(s / 3600) + " h " + Math.floor((s % 3600) / 60) + " min";
}

async function refreshMc() {
  let r;
  try { r = await api("/api/minecraft"); } catch { return; }
  state.mcSessions = r.sessions || [];
  const el = $("mcSessions");
  if (!state.mcSessions.length) {
    el.innerHTML = `<div class="mc-empty">${icon("pickaxe")}<div><b>Noch keine Minecraft-Sitzung verbunden.</b><br>Installiere die Logy-Mod über den <a href="#" id="mcOpenBuilder">Mod-Builder</a> und starte Minecraft (oder deinen Server) mit Fabric. Die Mod meldet sich dann automatisch hier.</div></div>`;
    const a = $("mcOpenBuilder"); if (a) a.onclick = (e) => { e.preventDefault(); openModBuilder(); };
    return;
  }
  el.innerHTML = state.mcSessions.map((x) => {
    const client = x.side === "client";
    const dur = fmtDur((x.active ? Date.now() : new Date(x.ended || x.lastSeen).getTime()) - new Date(x.started).getTime());
    const where = client ? (x.remote ? (/127\.0\.0\.1|localhost|local/.test(x.remote) ? "Einzelspieler / LAN (" + x.remote + ")" : x.remote) : "Hauptmenü")
      : `${x.connections} Verbindung${x.connections === 1 ? "" : "en"} · Port ${x.port || "25565"}`;
    const facts = [
      ["Version", `Minecraft ${x.version}`],
      ["Loader", `${x.loader} ${x.loaderVersion} · ${x.mods} Mods`],
      [client ? "Verbunden" : "Spieler", where],
      ...(client ? [] : [["Welt", x.world || "–"]]),
      ["Gestartet", `${fmtClock(x.started)} · ${dur}`],
    ];
    return `<button class="mcs${x.active ? "" : " ended"}${state.mcSession === x.label ? " sel" : ""}" data-label="${esc(x.label)}" title="${esc(x.gameDir)}">
      <div class="mcs-head"><span class="kind">${icon(client ? "gamepad-2" : "server")}</span>
        <span class="t"><small>${client ? "Client" : "Server"}${x.player && !client ? "" : ""}</small><b>${esc(client ? (x.player || "Unbekannter Spieler") : x.label.replace(/^Server /, ""))}</b></span>
        <span class="live${x.active ? "" : " off"}">${x.active ? "live" : "beendet"}</span></div>
      <div class="mcs-facts">${facts.map(([k, v]) => `<span>${esc(k)}</span><span>${esc(v)}</span>`).join("")}</div>
      <div class="mcs-count"><span class="badge">${num(x.lines)} Logzeilen</span><span class="badge">${num(x.actions || 0)} Aktionen</span><span class="badge">${num(x.packets)} Pakete</span>${x.errors ? `<span class="badge err">${num(x.errors)} Fehler</span>` : ""}</div>
    </button>`;
  }).join("");
  el.querySelectorAll(".mcs").forEach((b) => {
    b.onclick = () => {
      state.mcSession = state.mcSession === b.dataset.label ? "" : b.dataset.label;
      el.querySelectorAll(".mcs").forEach((x) => x.classList.toggle("sel", x.dataset.label === state.mcSession));
      mcFilterInfo(); reload();
    };
  });
  mcFilterInfo();
}

function mcFilterInfo() {
  const parts = [];
  if (state.mcSession) parts.push(state.mcSession);
  if (state.mcStream) parts.push({ Spiel: "nur Spiel-Log", Aktionen: "nur Aktionen", "C→S": "nur Pakete an den Server", "S→C": "nur Pakete vom Server", Sitzung: "nur Sitzungsereignisse" }[state.mcStream]);
  $("mcFilterInfo").textContent = parts.length ? "Filter: " + parts.join(" · ") + " – Karte erneut klicken zum Aufheben" : "Karte anklicken, um nur diese Sitzung zu zeigen";
}

// ---------- agent dialog ----------
function openAgent() {
  const i = state.info;
  $("mcpUrl").textContent = i.mcpUrl;
  $("cfgClaudeCode").textContent = `claude mcp add --transport http logy ${i.mcpUrl}`;
  const port = new URL(i.mcpUrl).port;
  const args = port && port !== "7878" ? ["mcp", "--port", port] : ["mcp"];
  $("cfgStdio").textContent = JSON.stringify({ mcpServers: { logy: { command: i.executable, args } } }, null, 2);
  $("toolList").innerHTML = i.tools.map((t) => `<li><b>${esc(t.name)}</b> – ${esc(t.description)}</li>`).join("");
  $("dlgAgent").showModal();
}

// ---------- events ----------
let searchTimer;
function onFilterChange() {
  store.set("levels", [...state.levels]);
  store.set("regex", state.regex);
  store.set("case", state.caseSensitive);
  renderLevelChips();
  reload();
}

function setTheme(t) {
  document.documentElement.dataset.theme = t;
  if (sky.redraw) sky.redraw();
  $("btnTheme").innerHTML = icon(t === "light" ? "moon" : "sun");
}

function setupEvents() {
  $("search").addEventListener("input", (e) => {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => { state.search = e.target.value; reload(); }, 220);
  });
  const tog = (id, key) => {
    const b = $(id);
    b.classList.toggle("on", state[key]);
    b.onclick = () => { state[key] = !state[key]; b.classList.toggle("on", state[key]); onFilterChange(); };
  };
  tog("optRegex", "regex");
  tog("optCase", "caseSensitive");
  $("range").onchange = (e) => { state.range = e.target.value; reload(); };

  $("btnLive").onclick = () => {
    state.live = !state.live;
    $("btnLive").classList.toggle("paused", !state.live);
    $("btnLive").querySelector(".lbl").textContent = state.live ? "Live" : "Pausiert";
    if (state.live && state.pending) reload();
  };
  $("btnWrap").classList.toggle("on", state.wrap);
  $("btnWrap").onclick = () => {
    state.wrap = !state.wrap; store.set("wrap", state.wrap);
    $("btnWrap").classList.toggle("on", state.wrap);
    $("log").classList.toggle("wrap", state.wrap);
  };
  $("btnCopy").onclick = async () => {
    const list = selectedOrVisible();
    if (!list.length) return toast("Nichts zu kopieren", "info");
    await copyText(list.map(lineOf).join("\n"));
    toast(`${num(list.length)} Einträge kopiert`);
  };
  $("btnDownload").onclick = toggleDownloadMenu;
  document.addEventListener("click", () => $("downloadMenu").classList.remove("open"));
  window.addEventListener("resize", () => $("downloadMenu").classList.remove("open"));
  $("downloadMenu").querySelectorAll("button").forEach((b) => {
    b.onclick = () => {
      const base = state.archive ? "logy-archiv" : "logy";
      const name = state.active === "all" ? base + "-alle" : base + "-" + state.active;
      const a = document.createElement("a");
      a.href = "/api/export?" + filterParams({ format: b.dataset.format, name });
      a.download = "";
      document.body.appendChild(a); a.click(); a.remove();
      toast("Download gestartet", "download");
    };
  });
  $("btnClear").onclick = () => {
    state.clearedAt[state.active] = Date.now();
    reload();
    toast("Ansicht geleert – nur neue Einträge werden angezeigt", "eraser");
  };
  $("btnMore").onclick = loadOlder;
  $("jump").onclick = () => {
    if (!state.live) { $("btnLive").click(); return; }
    state.pending = 0; showJump();
    $("log").scrollTop = $("log").scrollHeight;
  };
  $("log").addEventListener("scroll", () => {
    const log = $("log");
    if (state.pending && state.live && log.scrollHeight - log.scrollTop - log.clientHeight < 40) { state.pending = 0; showJump(); }
  });
  $("rows").addEventListener("click", onRowClick);
  $("rows").addEventListener("dblclick", (ev) => {
    const row = ev.target.closest(".row");
    const e = row && state.entries.find((x) => x.id === +row.dataset.id);
    if (e) showContext(e);
  });
  $("detailClose").onclick = () => { state.selected.clear(); document.querySelectorAll("#rows .row.sel").forEach((r) => r.classList.remove("sel")); hideDetail(); updateStatus(); };
  $("detailCopy").onclick = async () => { if (detailEntry) { await copyText(lineOf(detailEntry)); toast("Kopiert"); } };
  $("detailContext").onclick = () => detailEntry && showContext(detailEntry);

  $("btnSettings").onclick = () => openSettings();
  $("btnAgent").onclick = openAgent;
  $("btnArchive").onclick = openArchive;
  $("btnTraffic").onclick = () => ($("trafficView").hidden ? openTraffic() : closeTraffic());
  $("tBack").onclick = closeTraffic;
  $("tHistory").onclick = () => { closeTraffic(); selectTab("network"); };
  $("tModLink").onclick = (e) => { e.preventDefault(); openModBuilder(); };
  $("tFilter").addEventListener("input", refreshTraffic);
  $("tOnlyApps").onchange = refreshTraffic;
  $("btnModBuilder").onclick = openModBuilder;
  document.querySelectorAll("#mcStream button").forEach((b) => {
    b.onclick = () => { state.mcStream = b.dataset.s; updateMcPanel(); mcFilterInfo(); reload(); };
  });
  $("modInstall").onclick = modInstall;
  $("modUninstall").onclick = modUninstall;
  $("modAddServer").onclick = () => modAddDir("server");
  $("modAddFolder").onclick = () => modAddDir("client");
  $("modDownload").onclick = () => {
    const a = document.createElement("a");
    a.href = "/api/modbuilder/download?" + new URLSearchParams({ variant: mod.variant, options: JSON.stringify(modOptions()) });
    a.download = ""; document.body.appendChild(a); a.click(); a.remove();
    toast("Download gestartet", "download");
  };
  $("btnArchiveList").onclick = openArchive;
  $("btnBackLive").onclick = leaveArchive;
  $("btnTheme").onclick = () => {
    const t = document.documentElement.dataset.theme === "light" ? "dark" : "light";
    setTheme(t); store.set("theme", t);
  };
  document.querySelectorAll("#dlgSettings .side-item").forEach((b) => { b.onclick = () => showPane(b.dataset.pane); });
  $("btnSaveSettings").onclick = saveSettings;
  $("btnAddInstalled").onclick = openInstalled;
  $("btnAddFolder").onclick = () => addPathsSource("folder");
  $("btnAddFiles").onclick = () => addPathsSource("files");
  $("instSearch").addEventListener("input", renderInstalled);
  $("pickerOk").onclick = pickerConfirm;
  $("pickerUp").onclick = () => picker && picker.parent && pickerLoad(picker.parent);
  $("pickerPath").addEventListener("keydown", (e) => { if (e.key === "Enter") pickerLoad($("pickerPath").value); });
  document.querySelectorAll("[data-close]").forEach((b) => { b.onclick = () => b.closest("dialog").close(); });
  document.querySelectorAll("[data-copy]").forEach((b) => {
    b.onclick = async () => { await copyText($(b.dataset.copy).textContent); toast("Kopiert"); };
  });
  document.addEventListener("keydown", async (e) => {
    const mod = e.ctrlKey || e.metaKey;
    const typing = /INPUT|TEXTAREA|SELECT/.test(document.activeElement.tagName);
    if (mod && e.key.toLowerCase() === "f") { e.preventDefault(); $("search").focus(); $("search").select(); }
    else if (e.key === "Escape" && document.activeElement === $("search") && $("search").value) {
      $("search").value = ""; state.search = ""; reload();
    } else if (mod && e.key.toLowerCase() === "c" && state.selected.size && !window.getSelection().toString() && !typing) {
      e.preventDefault(); await copyText(selectedOrVisible().map(lineOf).join("\n")); toast(`${state.selected.size} Einträge kopiert`);
    } else if (mod && e.key.toLowerCase() === "a" && document.activeElement === $("log")) {
      e.preventDefault(); state.entries.forEach((x) => state.selected.add(x.id));
      document.querySelectorAll("#rows .row").forEach((r) => r.classList.add("sel")); updateStatus();
    }
  });
}


// ---------- AQX effects: sky, magnetic buttons, tilting glass cards ----------
const reducedMotion = matchMedia("(prefers-reduced-motion: reduce)").matches;
const finePointer = matchMedia("(hover: hover) and (pointer: fine)").matches;

// Slow white dots on black; near dots follow the pointer a little.
function sky() {
  const canvas = document.querySelector(".aqx-sky");
  const ctx = canvas && canvas.getContext("2d");
  if (!ctx) return;
  let dots = [], frame = 0, width = 0, height = 0, px = 0, py = 0, tx = 0, ty = 0, last = 0;
  const resize = () => {
    const ratio = Math.min(window.devicePixelRatio || 1, 2);
    width = innerWidth; height = innerHeight;
    canvas.width = Math.round(width * ratio); canvas.height = Math.round(height * ratio);
    ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
    const count = Math.min(110, Math.floor(width / 12));
    dots = Array.from({ length: count }, () => ({
      x: Math.random() * width, y: Math.random() * height, r: Math.random() * 1.25 + 0.25,
      vx: (Math.random() - 0.5) * 0.12, vy: (Math.random() - 0.5) * 0.12,
      a: Math.random() * 0.45 + 0.12, z: Math.random() * 0.9 + 0.1,
    }));
    draw();
  };
  const draw = () => {
    ctx.clearRect(0, 0, width, height);
    if (document.documentElement.dataset.theme === "light") return;
    ctx.fillStyle = "#fff";
    px += (tx - px) * 0.04; py += (ty - py) * 0.04;
    for (const d of dots) {
      if (!reducedMotion) {
        d.x += d.vx; d.y += d.vy;
        if (d.x < 0) d.x = width; if (d.x > width) d.x = 0;
        if (d.y < 0) d.y = height; if (d.y > height) d.y = 0;
      }
      ctx.globalAlpha = d.a;
      ctx.beginPath();
      ctx.arc(d.x + px * d.z * 26, d.y + py * d.z * 18, d.r, 0, Math.PI * 2);
      ctx.fill();
    }
  };
  // ~30 fps is plenty for slow dots and keeps the CPU quiet while reading logs.
  const loop = (t) => {
    if (t - last > 33) { draw(); last = t; }
    frame = requestAnimationFrame(loop);
  };
  addEventListener("resize", resize);
  if (finePointer && !reducedMotion) {
    addEventListener("pointermove", (e) => { tx = e.clientX / width - 0.5; ty = e.clientY / height - 0.5; }, { passive: true });
  }
  document.addEventListener("visibilitychange", () => {
    cancelAnimationFrame(frame);
    if (!document.hidden && !reducedMotion) frame = requestAnimationFrame(loop);
  });
  sky.redraw = draw;
  resize();
  if (!reducedMotion) frame = requestAnimationFrame(loop);
}

// Primary buttons drift a little towards the pointer (works for buttons added later).
function magnet() {
  if (!finePointer || reducedMotion) return;
  let current = null;
  const reset = (b) => { b.style.removeProperty("--tx"); b.style.removeProperty("--ty"); };
  document.addEventListener("pointermove", (e) => {
    const b = e.target.closest && e.target.closest(".btn.primary:not(:disabled), .jump");
    if (current && current !== b) { reset(current); current = null; }
    if (!b) return;
    current = b;
    const r = b.getBoundingClientRect();
    b.style.setProperty("--tx", `${((e.clientX - r.left - r.width / 2) * 0.18).toFixed(1)}px`);
    b.style.setProperty("--ty", `${((e.clientY - r.top - r.height / 2) * 0.28).toFixed(1)}px`);
  }, { passive: true });
  document.addEventListener("pointerleave", () => current && reset(current));
}

// Glass cards: the highlight follows the pointer, bigger cards lean towards it.
function tilt() {
  if (!finePointer || reducedMotion) return;
  const GLOW = ".src, .arc, .mtarget, .tcard, .mvar, .mcs";
  const TILT = ".arc, .mtarget, .tcard, .mcs";
  let current = null;
  const clear = (c) => { for (const n of ["--rx", "--ry", "--gx", "--gy"]) c.style.removeProperty(n); };
  document.addEventListener("pointermove", (e) => {
    const c = e.target.closest && e.target.closest(GLOW);
    if (current && current !== c) { clear(current); current = null; }
    if (!c || e.pointerType !== "mouse") return;
    current = c;
    const r = c.getBoundingClientRect();
    const x = (e.clientX - r.left) / r.width - 0.5, y = (e.clientY - r.top) / r.height - 0.5;
    c.style.setProperty("--gx", `${((x + 0.5) * 100).toFixed(1)}%`);
    c.style.setProperty("--gy", `${((y + 0.5) * 100).toFixed(1)}%`);
    if (c.matches(TILT)) {
      const max = Math.min(4, 700 / Math.max(r.width, r.height));
      c.style.setProperty("--ry", `${(x * max * 2).toFixed(2)}deg`);
      c.style.setProperty("--rx", `${(-y * max * 2).toFixed(2)}deg`);
    }
  }, { passive: true });
}

// ---------- init ----------
async function init() {
  setTheme(store.get("theme", "dark"));
  setupEvents();
  sky(); magnet(); tilt();
  state.info = await api("/api/info");
  const st = await api("/api/settings");
  state.info.archiveDays = st.archiveDays;
  $("statusMcp").textContent = "MCP: " + state.info.mcpUrl;
  await refreshSources();
  await refreshStats();
  if (state.active !== "all" && !sourceById(state.active)) state.active = "all";
  renderTabs();
  renderLevelChips();
  updateMcPanel();
  await reload();
  connectStream();
  setInterval(refreshStats, 4000);
  setInterval(refreshSources, 4000);
}

init().catch((e) => { document.body.innerHTML = `<p style="padding:30px">Logy konnte nicht geladen werden: ${esc(e.message)}</p>`; });
