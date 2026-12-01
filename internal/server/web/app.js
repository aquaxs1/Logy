"use strict";

const LEVELS = ["fatal", "error", "warn", "info", "debug", "trace"];
const LEVEL_LABEL = { fatal: "Fatal", error: "Fehler", warn: "Warnung", info: "Info", debug: "Debug", trace: "Trace" };
const LEVEL_VAR = { fatal: "--fatal", error: "--error", warn: "--warn", info: "--info", debug: "--debug", trace: "--trace" };
const MAX_ROWS = 5000;
const PAGE = 2000;

const $ = (id) => document.getElementById(id);
const store = {
  get(k, d) { try { const v = localStorage.getItem("logy." + k); return v === null ? d : JSON.parse(v); } catch { return d; } },
  set(k, v) { try { localStorage.setItem("logy." + k, JSON.stringify(v)); } catch { /* ignore */ } },
};

const state = {
  info: null,
  sources: [],
  stats: {},
  active: store.get("active", "all"),
  levels: new Set(store.get("levels", LEVELS)),
  search: "",
  regex: store.get("regex", false),
  caseSensitive: store.get("case", false),
  range: "",
  live: true,
  wrap: store.get("wrap", false),
  entries: [],      // currently displayed, oldest first
  hasMore: false,
  total: 0,
  selected: new Set(),
  anchor: null,
  pending: 0,       // new entries while scrolled up / paused
  clearedAt: {},    // tab -> ISO time of "Leeren"
  matcher: () => true,
  queryToken: 0,
};

// ---------- helpers ----------
function esc(s) { return s.replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c])); }
function fmtTime(iso) {
  const d = new Date(iso);
  const p = (n, l = 2) => String(n).padStart(l, "0");
  return `${p(d.getDate())}.${p(d.getMonth() + 1)}.${d.getFullYear()} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}`;
}
function lineOf(e) { return `${fmtTime(e.time)} [${e.level.toUpperCase()}] ${e.sourceName}${e.channel ? " (" + e.channel + ")" : ""}: ${e.message}`; }
function toast(msg) {
  const t = $("toast"); t.textContent = msg; t.hidden = false;
  clearTimeout(toast.t); toast.t = setTimeout(() => (t.hidden = true), 2200);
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
function sourceById(id) { return state.sources.find((s) => s.id === id); }

function rangeSince() {
  const parts = [];
  if (state.range) {
    const m = state.range.match(/^(\d+)([mhd])$/);
    const ms = +m[1] * { m: 60e3, h: 3600e3, d: 86400e3 }[m[2]];
    parts.push(Date.now() - ms);
  }
  const c = state.clearedAt[state.active];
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
  for (const [k, v] of Object.entries(extra)) p.set(k, v);
  return p;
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
  state.matcher = (e) => {
    if (state.active !== "all" && e.source !== state.active) return false;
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
function renderTabs() {
  const tabs = $("tabs");
  tabs.innerHTML = "";
  const mk = (id, name, color, extraClass = "") => {
    const b = document.createElement("button");
    b.className = "tab" + (state.active === id ? " active" : "") + extraClass;
    b.setAttribute("role", "tab");
    b.dataset.id = id;
    const st = id === "all" ? sumStats() : state.stats[id];
    const errs = st ? (st.byLevel.error || 0) + (st.byLevel.fatal || 0) : 0;
    b.innerHTML = (color ? `<span class="swatch" style="background:${esc(color)}"></span>` : "") +
      `<span class="name">${esc(name)}</span>` +
      (st ? `<span class="cnt">${st.total.toLocaleString("de-DE")}</span>` : "") +
      (errs ? `<span class="err" title="Fehler">${errs > 999 ? "999+" : errs}</span>` : "");
    b.onclick = () => selectTab(id);
    tabs.appendChild(b);
    return b;
  };
  mk("all", "Alle", null);
  for (const s of state.sources) {
    if (!s.enabled) continue;
    const b = mk(s.id, s.name, s.color, s.available ? "" : " unavailable");
    b.title = s.system ? "Systemprotokolle" : (s.available ? s.resolvedFiles.join("\n") : "Keine Log-Dateien gefunden – Pfade unter ⚙ prüfen");
  }
  const add = document.createElement("button");
  add.className = "tab add"; add.textContent = "+"; add.title = "Anwendung hinzufügen";
  add.onclick = () => openSettings(true);
  tabs.appendChild(add);
}

function sumStats() {
  const out = { total: 0, byLevel: {} };
  for (const st of Object.values(state.stats)) {
    out.total += st.total;
    for (const [k, v] of Object.entries(st.byLevel)) out.byLevel[k] = (out.byLevel[k] || 0) + v;
  }
  return out;
}

function selectTab(id) {
  if (id !== "all" && !sourceById(id)) id = "all";
  state.active = id;
  store.set("active", id);
  renderTabs();
  renderLevelChips();
  reload();
}

// ---------- level chips ----------
function renderLevelChips() {
  const el = $("levels");
  el.innerHTML = "";
  const st = state.active === "all" ? sumStats() : state.stats[state.active] || { byLevel: {} };
  for (const l of LEVELS) {
    const b = document.createElement("button");
    b.className = "chip" + (state.levels.has(l) ? " on" : "");
    b.style.setProperty("--lv", `var(${LEVEL_VAR[l]})`);
    const n = st.byLevel[l] || 0;
    b.innerHTML = `<i></i>${LEVEL_LABEL[l]}<span class="n">${n ? n.toLocaleString("de-DE") : ""}</span>`;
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
function rowHTML(e, hl) {
  const src = sourceById(e.source);
  const color = src ? src.color : "#888";
  return `<div class="row lv-${e.level}${state.selected.has(e.id) ? " sel" : ""}" data-id="${e.id}">` +
    `<span class="c-time">${fmtTime(e.time)}</span>` +
    `<span class="c-level">${e.level}</span>` +
    `<span class="c-src" title="${esc(e.sourceName)}"><i style="background:${esc(color)}"></i>${esc(e.sourceName)}</span>` +
    `<span class="c-msg">${e.channel ? `<span class="ch">${hl(e.channel)}</span>` : ""}${hl(e.message)}</span></div>`;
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
    const src = sourceById(state.active);
    let msg = "Keine Einträge für die aktuelle Auswahl.";
    if (src && !src.system && !src.available) msg = `Für „${src.name}“ wurden noch keine Log-Dateien gefunden.\nPfade: ${src.paths.join(", ")}` + (src.hint ? `\n\n${src.hint}` : "");
    empty.textContent = msg;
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
  $("jumpCount").textContent = state.pending.toLocaleString("de-DE");
}

function updateStatus() {
  const shown = state.entries.length;
  $("statusCount").textContent = `${shown.toLocaleString("de-DE")} angezeigt · ${state.total.toLocaleString("de-DE")} Treffer`;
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
    $("empty").textContent = "Fehler: " + e.message;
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

let stream;
function connectStream() {
  stream = new EventSource("/api/stream");
  stream.addEventListener("entries", (ev) => {
    const list = JSON.parse(ev.data).filter(state.matcher);
    if (!list.length) return;
    if (!state.live) { state.pending += list.length; showJump(); return; }
    appendEntries(list);
  });
  stream.onopen = () => { $("statusConn").textContent = "verbunden"; $("statusConn").className = "conn ok"; };
  stream.onerror = () => { $("statusConn").textContent = "Verbindung getrennt – versuche erneut…"; $("statusConn").className = "conn bad"; };
}

async function refreshSources() {
  state.sources = await api("/api/sources");
  renderTabs();
}

async function refreshStats() {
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
  if (!row) return;
  if (window.getSelection().toString()) return; // user is selecting text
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
  const list = await api(`/api/logs/${e.id}/context?n=30`);
  $("contextTitle").textContent = `Kontext von #${e.id} (${e.sourceName})`;
  $("contextBody").innerHTML = list.map((x) => `<div class="${x.id === e.id ? "target" : ""} lv-${x.level}">${esc(lineOf(x))}</div>`).join("");
  $("dlgContext").showModal();
  const t = $("contextBody").querySelector(".target");
  if (t) t.scrollIntoView({ block: "center" });
}

function selectedOrVisible() {
  return state.selected.size ? state.entries.filter((e) => state.selected.has(e.id)) : state.entries;
}

// ---------- settings ----------
function sourceEditor(s) {
  const div = document.createElement("div");
  div.className = "source-edit";
  if (s.system) {
    div.innerHTML = `<div class="title"><span class="swatch" style="width:10px;height:10px;border-radius:50%;background:${esc(s.color)}"></span>${esc(s.name)}<span class="files">Systemprotokolle – automatisch</span></div>`;
    return div;
  }
  div.innerHTML = `
    <div class="title"><input type="checkbox" data-f="enabled" ${s.enabled ? "checked" : ""} title="Aktiv">
      <span>${esc(s.name)}</span><span class="files">${s.available ? s.resolvedFiles.length + " Datei(en) gefunden" : "keine Dateien gefunden"}</span></div>
    <label>Name <input data-f="name" value="${esc(s.name)}"></label>
    <label>Log-Pfade (einer pro Zeile)<textarea data-f="paths" rows="${Math.max(2, s.paths.length)}">${esc(s.paths.join("\n"))}</textarea></label>
    ${s.hint ? `<div class="hint">${esc(s.hint)}</div>` : ""}
    <div class="row-actions">
      <input type="color" data-f="color" value="${esc(s.color || "#888888")}" title="Farbe">
      <button type="button" class="btn" data-act="test">Pfade testen</button>
      <button type="button" class="btn primary" data-act="save">Speichern</button>
      <button type="button" class="btn danger" data-act="del">Entfernen</button>
      <span class="test-result"></span>
    </div>`;
  const val = (f) => div.querySelector(`[data-f="${f}"]`);
  const paths = () => val("paths").value.split("\n").map((x) => x.trim()).filter(Boolean);
  const res = div.querySelector(".test-result");
  div.querySelector('[data-act="test"]').onclick = () => testPaths(paths(), res);
  div.querySelector('[data-act="save"]').onclick = async () => {
    try {
      await api("/api/sources/" + encodeURIComponent(s.id), { method: "PUT", body: JSON.stringify({ name: val("name").value, paths: paths(), color: val("color").value, enabled: val("enabled").checked }) });
      toast("Gespeichert"); await refreshSources(); renderSettings(); setTimeout(reload, 1500);
    } catch (e) { res.textContent = "Fehler: " + e.message; }
  };
  div.querySelector('[data-act="del"]').onclick = async () => {
    if (!confirm(`„${s.name}“ entfernen? Die Log-Dateien selbst bleiben erhalten.`)) return;
    await api("/api/sources/" + encodeURIComponent(s.id), { method: "DELETE" });
    toast("Entfernt"); await refreshSources(); renderSettings();
    if (state.active === s.id) selectTab("all"); else reload();
  };
  return div;
}

async function testPaths(paths, el) {
  el.textContent = "prüfe…";
  try {
    const r = await api("/api/find-files", { method: "POST", body: JSON.stringify({ paths }) });
    el.textContent = r.files.length ? `${r.files.length} Datei(en):\n` + r.files.slice(0, 8).join("\n") + (r.files.length > 8 ? "\n…" : "") : "Keine Dateien gefunden.";
  } catch (e) { el.textContent = "Fehler: " + e.message; }
}

function renderSettings() {
  const list = $("sourceList");
  list.innerHTML = "";
  state.sources.forEach((s) => list.appendChild(sourceEditor(s)));
}

function openSettings(focusNew) {
  renderSettings();
  $("dlgSettings").showModal();
  if (focusNew) setTimeout(() => { const n = $("newSource").querySelector('[name="name"]'); n.scrollIntoView(); n.focus(); }, 50);
}

function setupNewSource() {
  const box = $("newSource");
  const f = (n) => box.querySelector(`[name="${n}"]`);
  const paths = () => f("paths").value.split("\n").map((x) => x.trim()).filter(Boolean);
  const res = box.querySelector(".test-result");
  box.querySelector('[data-act="test"]').onclick = () => testPaths(paths(), res);
  box.querySelector('[data-act="add"]').onclick = async () => {
    try {
      const s = await api("/api/sources", { method: "POST", body: JSON.stringify({ name: f("name").value, paths: paths(), color: f("color").value }) });
      f("name").value = ""; f("paths").value = ""; res.textContent = "";
      toast(`„${s.name}“ hinzugefügt`);
      await refreshSources(); renderSettings();
      $("dlgSettings").close();
      selectTab(s.id);
      setTimeout(reload, 1500);
    } catch (e) { res.textContent = "Fehler: " + e.message; }
  };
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
    if (!list.length) return toast("Nichts zu kopieren");
    await copyText(list.map(lineOf).join("\n"));
    toast(`${list.length} Einträge kopiert`);
  };
  $("btnDownload").onclick = (e) => { e.stopPropagation(); $("downloadMenu").classList.toggle("open"); };
  document.addEventListener("click", () => $("downloadMenu").classList.remove("open"));
  $("downloadMenu").querySelectorAll("button").forEach((b) => {
    b.onclick = () => {
      const name = state.active === "all" ? "logy-alle" : "logy-" + state.active;
      const a = document.createElement("a");
      a.href = "/api/export?" + filterParams({ format: b.dataset.format, name });
      a.download = "";
      document.body.appendChild(a); a.click(); a.remove();
    };
  });
  $("btnClear").onclick = () => {
    state.clearedAt[state.active] = Date.now();
    reload();
    toast("Ansicht geleert – nur neue Einträge werden angezeigt");
  };
  $("btnMore").onclick = loadOlder;
  $("jump").onclick = () => {
    if (!state.live) { $("btnLive").click(); return; }
    state.pending = 0; showJump();
    $("log").scrollTop = $("log").scrollHeight;
  };
  $("log").addEventListener("scroll", () => {
    const log = $("log");
    if (state.pending && log.scrollHeight - log.scrollTop - log.clientHeight < 40 && state.live) { state.pending = 0; showJump(); }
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
  $("btnSettings").onclick = () => openSettings(false);
  $("btnAgent").onclick = openAgent;
  document.querySelectorAll("[data-copy]").forEach((b) => {
    b.onclick = async () => { await copyText($(b.dataset.copy).textContent); toast("Kopiert"); };
  });
  $("btnTheme").onclick = () => {
    const t = document.documentElement.dataset.theme === "light" ? "dark" : "light";
    document.documentElement.dataset.theme = t; store.set("theme", t);
  };
  document.addEventListener("keydown", async (e) => {
    const mod = e.ctrlKey || e.metaKey;
    if (mod && e.key.toLowerCase() === "f") { e.preventDefault(); $("search").focus(); $("search").select(); }
    else if (e.key === "Escape" && document.activeElement === $("search") && $("search").value) {
      $("search").value = ""; state.search = ""; reload();
    } else if (mod && e.key.toLowerCase() === "c" && state.selected.size && !window.getSelection().toString() && !/INPUT|TEXTAREA/.test(document.activeElement.tagName)) {
      e.preventDefault(); await copyText(selectedOrVisible().map(lineOf).join("\n")); toast(`${state.selected.size} Einträge kopiert`);
    } else if (mod && e.key.toLowerCase() === "a" && document.activeElement === $("log")) {
      e.preventDefault(); state.entries.forEach((x) => state.selected.add(x.id));
      document.querySelectorAll("#rows .row").forEach((r) => r.classList.add("sel")); updateStatus();
    }
  });
}

// ---------- init ----------
async function init() {
  const theme = store.get("theme", null) || (matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark");
  document.documentElement.dataset.theme = theme;
  setupEvents();
  setupNewSource();
  state.info = await api("/api/info");
  $("statusMcp").textContent = "MCP: " + state.info.mcpUrl;
  document.title = "Logy " + (state.info.version || "");
  await refreshSources();
  await refreshStats();
  if (state.active !== "all" && !sourceById(state.active)) state.active = "all";
  renderTabs();
  renderLevelChips();
  await reload();
  connectStream();
  setInterval(refreshStats, 4000);
  setInterval(refreshSources, 30000);
}

init().catch((e) => { document.body.innerHTML = `<p style="padding:30px">Logy konnte nicht geladen werden: ${esc(e.message)}</p>`; });
