// Omni panel. Talks to the same /api/v1 the agents use; nginx adds the panel
// key behind the panel password. Everything coming from devices is rendered
// as text (textContent), never as HTML.
"use strict";

const API = "/api/v1";
const REFRESH_MS = 10000;
const state = { devices: [], control: { paused_all: false, paused_devices: [] }, activity: [], oldest: null, open: new Set() };

// ---------- helpers ----------
function el(tag, attrs = {}, ...kids) {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v === null || v === undefined || v === false) continue;
    if (k === "class") n.className = v;
    else if (k.startsWith("on")) n.addEventListener(k.slice(2), v);
    else n.setAttribute(k, v === true ? "" : v);
  }
  for (const k of kids.flat()) if (k !== null && k !== undefined && k !== false) n.append(k instanceof Node ? k : String(k));
  return n;
}
const $ = (s) => document.querySelector(s);

async function api(path, opts = {}) {
  const res = await fetch(API + path, {
    ...opts,
    headers: { "X-Omni-Panel": "1", ...(opts.body ? { "Content-Type": "application/json" } : {}), ...(opts.headers || {}) },
  });
  if (!res.ok) {
    let msg = res.status + " " + res.statusText;
    try { msg = (await res.json()).error || msg; } catch (_) {}
    throw new Error(msg);
  }
  return res.headers.get("content-type")?.includes("json") ? res.json() : res;
}

function toast(msg, err = false) {
  const t = el("div", { class: "toast" + (err ? " err" : "") }, msg);
  document.body.append(t);
  setTimeout(() => t.remove(), err ? 7000 : 3500);
}

const fmtTime = new Intl.DateTimeFormat("es-CO", { dateStyle: "short", timeStyle: "medium" });
const fmtClock = new Intl.DateTimeFormat("es-CO", { hour: "2-digit", minute: "2-digit", second: "2-digit" });
function ago(iso) {
  if (!iso) return "—";
  const s = (Date.now() - new Date(iso).getTime()) / 1000;
  if (s < 60) return "hace segundos";
  if (s < 3600) return `hace ${Math.round(s / 60)} min`;
  if (s < 86400) return `hace ${Math.round(s / 3600)} h`;
  return `hace ${Math.round(s / 86400)} d`;
}
function bytes(n) {
  if (!n) return "—";
  const u = ["B", "KB", "MB", "GB", "TB"]; let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return `${n.toFixed(n < 10 && i > 0 ? 1 : 0)} ${u[i]}`;
}
function duration(c) {
  if (!c.completed_at) return "—";
  const ms = new Date(c.completed_at) - new Date(c.created_at);
  return ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(1)} s`;
}
const deviceName = (id) => state.devices.find((d) => d.id === id)?.name || id;

const ACTORS = { mcp: ["IA", "b-accent"], rest: ["API", "b-warn"], panel: ["Panel", "b-ok"] };
const STATUS = {
  completed: ["ok", "b-ok"], failed: ["falló", "b-bad"], timeout: ["sin respuesta", "b-bad"],
  blocked: ["bloqueado (pausa)", "b-warn"], pending: ["en curso", "b-accent"],
};
function badge(label, cls, plain = false) { return el("span", { class: `badge ${cls}${plain ? " plain" : ""}` }, label); }

function summarize(c) {
  const p = c.payload || {};
  const cut = (s, n = 90) => (s && s.length > n ? s.slice(0, n) + "…" : s || "");
  switch (c.type) {
    case "shell": return "$ " + cut(p.command, 140);
    case "gui_click": return `clic ${p.button && p.button !== 1 ? "(botón " + p.button + ") " : ""}en (${p.x ?? "?"}, ${p.y ?? "?"})`;
    case "gui_double_click": return `doble clic en (${p.x ?? "?"}, ${p.y ?? "?"})`;
    case "gui_move": return `mover ratón a (${p.x}, ${p.y})`;
    case "gui_scroll": return `scroll ${p.direction || "down"} ×${p.amount || 3}`;
    case "gui_type": return `escribir «${cut(p.text, 80)}»`;
    case "gui_key": return `tecla ${p.key}`;
    case "gui_screenshot": return "captura de pantalla" + (p.width ? ` (recorte ${p.width}×${p.height})` : "");
    case "gui_list_windows": return "listar ventanas";
    case "gui_focus_window": return `enfocar ventana ${p.window_id || ""}`;
    case "gui_close_window": return `cerrar ventana ${p.window_id || ""}`;
    case "gui_mouse_location": return "posición del ratón";
    case "collect_telemetry": return "telemetría en vivo";
    case "send_sms": return `enviar SMS a ${p.address}`;
    case "get_sms": return "leer SMS";
    case "get_notifications": return "leer notificaciones";
    case "notification_action": return "acción en notificación";
    default: return c.type;
  }
}

// ---------- data ----------
async function loadDevices() {
  const [devices, control] = await Promise.all([api("/devices"), api("/control")]);
  state.devices = devices || [];
  state.control = control;
  const tele = await Promise.all(state.devices.map((d) =>
    api(`/devices/${encodeURIComponent(d.id)}/telemetry?limit=1`).then((r) => (r && r[0]) || null).catch(() => null)));
  state.devices.forEach((d, i) => (d.telemetry = tele[i]));
  renderHeader();
  renderDevices();
  renderDeviceFilter();
}

async function loadActivity(more = false) {
  const q = new URLSearchParams({ limit: "60", preview: "4000" });
  const dev = $("#fDevice").value;
  if (dev) q.set("device_id", dev);
  if (more && state.oldest) q.set("before", state.oldest);
  const rows = await api("/commands?" + q);
  if (more) state.activity = state.activity.concat(rows);
  else state.activity = rows;
  state.oldest = state.activity.length ? state.activity[state.activity.length - 1].created_at : null;
  $("#more").hidden = rows.length < 60;
  renderActivity();
}

async function loadTokens() {
  renderTokens(await api("/device-tokens"));
}

// ---------- render ----------
function renderHeader() {
  const online = state.devices.filter((d) => d.status === "online").length;
  $("#summary").textContent = `${online} de ${state.devices.length} equipos en línea`;
  $("#refreshed").textContent = "Actualizado " + fmtClock.format(new Date());
  const paused = state.control.paused_all;
  const b = $("#pauseAll");
  b.textContent = paused ? "Reanudar control" : "Pausar todo";
  b.classList.toggle("paused", paused);
  b.title = paused ? "Los agentes de IA vuelven a poder controlar los equipos" : "Bloquea al instante cualquier comando de los agentes de IA en todos los equipos";
  $("#pauseBanner").hidden = !paused;
}

function stat(k, v, pct) {
  return el("div", { class: "stat" }, el("div", { class: "k" }, k), el("div", { class: "v" }, v),
    pct === undefined || pct === null ? null : el("div", { class: "meter" }, el("i", { class: pct > 85 ? "hot" : "", style: `width:${Math.min(100, pct).toFixed(0)}%` })));
}

function renderDevices() {
  const box = $("#devices");
  box.replaceChildren();
  if (!state.devices.length) {
    box.append(el("div", { class: "empty" }, "Aún no hay equipos registrados. Crea una llave en la pestaña Llaves e instala el agente."));
    return;
  }
  for (const d of state.devices) {
    const t = d.telemetry || {};
    const s = d.system_info || {};
    const online = d.status === "online";
    const devPaused = state.control.paused_devices.includes(d.id);
    const battery = t.battery_pct != null ? `${t.battery_pct.toFixed(0)}%${t.is_charging ? " ⚡" : ""}` : "—";
    box.append(el("article", { class: "card" },
      el("div", { class: "card-head" },
        el("div", {}, el("h3", {}, d.name), el("div", { class: "muted small" }, `${d.os} · ${s.os_version || d.platform}`)),
        el("div", { class: "badges" },
          online ? badge("en línea", "b-ok") : badge("desconectado", "b-off"),
          d.paused ? badge(state.control.paused_all && !devPaused ? "pausa general" : "en pausa", "b-bad") : null)),
      el("div", { class: "stats" },
        stat("CPU", t.cpu_usage_pct != null ? `${t.cpu_usage_pct.toFixed(0)}%` : "—", t.cpu_usage_pct),
        stat("RAM", t.ram_usage_pct != null ? `${t.ram_usage_pct.toFixed(0)}%` : "—", t.ram_usage_pct),
        stat("Batería", battery, null)),
      el("dl", { class: "kv" },
        el("dt", {}, "Visto"), el("dd", { title: d.last_seen_at }, ago(d.last_seen_at)),
        el("dt", {}, "Red"), el("dd", {}, t.network_name || s.network_name || "—"),
        el("dt", {}, "IP pública"), el("dd", { class: "mono" }, t.public_ip || s.public_ip || "—"),
        el("dt", {}, "Equipo"), el("dd", {}, `${s.cpu_cores || "?"} núcleos · ${bytes(s.ram_total_bytes)} RAM · agente ${s.agent_version || "?"}`),
        el("dt", {}, "Telemetría"), el("dd", {}, t.recorded_at ? ago(t.recorded_at) : "—")),
      el("div", { class: "card-actions" },
        el("button", { class: "btn btn-sm", type: "button", disabled: !online, onclick: () => showScreenshot(d) }, "Ver pantalla"),
        el("button", { class: "btn btn-sm", type: "button", disabled: !online, onclick: () => liveTelemetry(d) }, "Telemetría en vivo"),
        el("button", { class: "btn btn-sm", type: "button", onclick: () => showEvents(d) }, "Eventos"),
        el("button", { class: "btn btn-sm " + (devPaused ? "" : "btn-danger"), type: "button", onclick: () => setPaused(!devPaused, d.id) },
          devPaused ? "Reanudar este equipo" : "Pausar este equipo"))));
  }
}

function renderDeviceFilter() {
  const sel = $("#fDevice");
  const cur = sel.value;
  sel.replaceChildren(el("option", { value: "" }, "Todos los equipos"),
    ...state.devices.map((d) => el("option", { value: d.id, selected: d.id === cur }, d.name)));
}

function renderActivity() {
  const body = $("#activity");
  const actor = $("#fActor").value;
  const text = $("#fText").value.trim().toLowerCase();
  const rows = state.activity.filter((c) => (!actor || c.actor === actor) &&
    (!text || (summarize(c) + " " + (c.output || "") + " " + (c.error || "") + " " + JSON.stringify(c.payload || {})).toLowerCase().includes(text)));
  body.replaceChildren();
  if (!rows.length) {
    body.append(el("tr", {}, el("td", { colspan: "6", class: "empty" }, "Sin actividad con estos filtros.")));
    return;
  }
  for (const c of rows) {
    const [aLabel, aCls] = ACTORS[c.actor] || [c.actor || "—", "b-off"];
    const [sLabel, sCls] = STATUS[c.status] || [c.status, "b-off"];
    const ok = c.status === "completed" && c.exit_code !== 0 ? ["salida " + c.exit_code, "b-warn"] : [sLabel, sCls];
    const tr = el("tr", { class: "row", onclick: () => { state.open.has(c.id) ? state.open.delete(c.id) : state.open.add(c.id); renderActivity(); } },
      el("td", { class: "time", title: c.created_at }, fmtTime.format(new Date(c.created_at))),
      el("td", {}, deviceName(c.device_id)),
      el("td", {}, badge(aLabel, aCls, true)),
      el("td", { class: "action mono", title: summarize(c) }, summarize(c)),
      el("td", {}, badge(ok[0], ok[1])),
      el("td", { class: "time" }, duration(c)));
    body.append(tr);
    if (state.open.has(c.id)) {
      body.append(el("tr", { class: "detail" }, el("td", { colspan: "6" },
        el("h4", {}, "Parámetros"), el("pre", {}, JSON.stringify(c.payload || {}, null, 2)),
        c.output ? [el("h4", {}, "Salida"), el("pre", {}, c.output)] : null,
        c.error ? [el("h4", {}, "Error"), el("pre", {}, c.error)] : null,
        el("div", { class: "muted small" }, `ID ${c.id}`))));
    }
  }
}

function renderTokens(tokens) {
  const body = $("#tokens");
  body.replaceChildren();
  if (!tokens.length) {
    body.append(el("tr", {}, el("td", { colspan: "6", class: "empty" }, "No hay llaves.")));
    return;
  }
  for (const t of tokens) {
    const revoked = !!t.revoked_at;
    body.append(el("tr", {},
      el("td", {}, t.name),
      el("td", {}, t.device_id ? deviceName(t.device_id) : el("span", { class: "muted" }, "sin usar")),
      el("td", { title: t.created_at }, fmtTime.format(new Date(t.created_at))),
      el("td", {}, t.last_used_at ? ago(t.last_used_at) : "—"),
      el("td", {}, revoked ? badge("revocada", "b-off") : badge("activa", "b-ok")),
      el("td", {}, revoked ? null : el("button", { class: "btn btn-sm btn-danger", type: "button", onclick: () => revokeToken(t) }, "Revocar"))));
  }
}

// ---------- actions ----------
function openModal(title, ...content) {
  $("#modalTitle").textContent = title;
  $("#modalBody").replaceChildren(...content);
  const m = $("#modal");
  if (!m.open) m.showModal();
}

async function showScreenshot(d) {
  openModal(`Pantalla de ${d.name}`, el("p", { class: "muted" }, "Capturando…"));
  try {
    const res = await api(`/devices/${encodeURIComponent(d.id)}/screenshot?max_width=2400`);
    const url = URL.createObjectURL(await res.blob());
    const img = el("img", { src: url, alt: `Pantalla de ${d.name}` });
    img.addEventListener("load", () => setTimeout(() => URL.revokeObjectURL(url), 60000));
    openModal(`Pantalla de ${d.name} · ${fmtClock.format(new Date())}`,
      el("p", { class: "muted small" }, "Captura hecha desde el panel (no cuenta como acción de una IA)."), img,
      el("div", { class: "card-actions", style: "margin-top:12px" },
        el("button", { class: "btn btn-sm", type: "button", onclick: () => showScreenshot(d) }, "Actualizar")));
  } catch (e) {
    openModal(`Pantalla de ${d.name}`, el("p", { class: "b-bad" }, "No se pudo capturar: " + e.message));
  }
}

async function liveTelemetry(d) {
  try {
    d.telemetry = await api(`/devices/${encodeURIComponent(d.id)}/telemetry/live`);
    renderDevices();
    toast(`Telemetría de ${d.name} actualizada`);
  } catch (e) { toast("Telemetría en vivo: " + e.message, true); }
}

async function showEvents(d) {
  openModal(`Eventos de ${d.name}`, el("p", { class: "muted" }, "Cargando…"));
  try {
    const evs = await api(`/devices/${encodeURIComponent(d.id)}/events?limit=100`);
    const sev = { info: "b-accent", warning: "b-warn", error: "b-bad" };
    openModal(`Eventos de ${d.name}`, evs.length ? el("div", { class: "table-wrap" }, el("table", {},
      el("thead", {}, el("tr", {}, el("th", {}, "Hora"), el("th", {}, "Evento"), el("th", {}, "Mensaje"))),
      el("tbody", {}, evs.map((e) => el("tr", {},
        el("td", { class: "time" }, fmtTime.format(new Date(e.created_at))),
        el("td", {}, badge(e.event_type, sev[e.severity] || "b-off")),
        el("td", {}, e.message)))))) : el("p", { class: "muted" }, "Sin eventos."));
  } catch (e) { openModal(`Eventos de ${d.name}`, el("p", { class: "b-bad" }, e.message)); }
}

async function setPaused(paused, deviceId = "") {
  try {
    state.control = await api("/control", { method: "POST", body: JSON.stringify({ paused, device_id: deviceId }) });
    toast(paused ? (deviceId ? `Control de ${deviceName(deviceId)} en pausa` : "Todo el control en pausa") : "Control reanudado");
    await loadDevices();
  } catch (e) { toast("No se pudo cambiar la pausa: " + e.message, true); }
}

async function revokeToken(t) {
  if (!confirm(`¿Revocar la llave «${t.name}»? El equipo se desconecta y necesitará una llave nueva.`)) return;
  try {
    await api(`/device-tokens/${encodeURIComponent(t.id)}`, { method: "DELETE" });
    toast(`Llave «${t.name}» revocada`);
    await Promise.all([loadTokens(), loadDevices()]);
  } catch (e) { toast(e.message, true); }
}

$("#newToken").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const name = $("#tokenName").value.trim();
  if (!name) return;
  try {
    const t = await api("/device-tokens", { method: "POST", body: JSON.stringify({ name }) });
    $("#tokenName").value = "";
    const code = el("code", {}, t.token);
    openModal(`Llave para «${t.name}»`,
      el("p", {}, "Cópiala ahora: no se vuelve a mostrar."),
      el("div", { class: "token-box" }, code,
        el("button", { class: "btn btn-primary", type: "button", onclick: async () => {
          try { await navigator.clipboard.writeText(t.token); toast("Copiada"); } catch (_) { toast("Selecciónala y cópiala a mano", true); }
        } }, "Copiar")),
      el("p", { class: "muted small" }, "Linux: OMNI_TOKEN=<llave> ./client-linux/install.sh · Windows: .\\install.ps1 -Token <llave> · Android: pégala en la app con la URL https://orc.jeisson.top"));
    await loadTokens();
  } catch (e) { toast(e.message, true); }
});

$("#pauseAll").addEventListener("click", () => setPaused(!state.control.paused_all));
$("#modal").addEventListener("click", (e) => { if (e.target.matches("[data-close]") || e.target === $("#modal")) $("#modal").close(); });
$("#more").addEventListener("click", () => loadActivity(true).catch((e) => toast(e.message, true)));
$("#fDevice").addEventListener("change", () => loadActivity().catch((e) => toast(e.message, true)));
$("#fActor").addEventListener("change", renderActivity);
$("#fText").addEventListener("input", renderActivity);

let currentTab = "devices";
function selectTab(name) {
  const b = document.querySelector(`.tab[data-tab="${name}"]`);
  if (!b) return;
  currentTab = name;
  document.querySelectorAll(".tab").forEach((x) => x.classList.toggle("active", x === b));
  document.querySelectorAll(".tab-panel").forEach((p) => (p.hidden = p.id !== "tab-" + currentTab));
}
document.querySelectorAll(".tab").forEach((b) => b.addEventListener("click", () => {
  selectTab(b.dataset.tab);
  history.replaceState(null, "", "#" + b.dataset.tab);
  refresh(true);
}));
selectTab(location.hash.slice(1) || "devices");

// ---------- refresh loop ----------
let busy = false;
async function refresh(force = false) {
  if (busy || (!force && document.hidden)) return;
  busy = true;
  try {
    await loadDevices();
    // Only re-pull activity while the user is on its first page.
    if (currentTab === "activity" && (force || state.activity.length <= 60)) await loadActivity();
    if (currentTab === "tokens") await loadTokens();
  } catch (e) {
    $("#summary").textContent = "Error: " + e.message;
  } finally { busy = false; }
}
refresh(true);
setInterval(refresh, REFRESH_MS);
document.addEventListener("visibilitychange", () => { if (!document.hidden) refresh(true); });
