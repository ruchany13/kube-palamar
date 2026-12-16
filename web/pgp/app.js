"use strict";

const $ = (id) => document.getElementById(id);
const S = {
  inv: null, invError: null, env: null, view: "status",
  status: null, stLoading: false, onlyMissing: false, stSel: new Set(), db: null,
  form: { scope: "service", services: new Set(), cells: new Set(), rotate: "", adminUser: "", pwMode: "manual",
          adminSecret: "", q: "", remember: false },
  saved: null, // GET /api/saved: where saved admin passwords are and their names (never the passwords)
  plan: { key: null, code: null, running: false },
  jobs: [], jobId: null, job: null, lines: [], next: 0, jobPoll: null, listPoll: null, creds: null,
  set: null,
};

// ---- helpers ---------------------------------------------------------------
function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === null || v === undefined || v === false) continue;
    if (k === "class") el.className = v;
    else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "checked" || k === "disabled" || k === "value") el[k] = v;
    else el.setAttribute(k, v === true ? "" : v);
  }
  for (const kid of kids.flat()) {
    if (kid === null || kid === undefined || kid === false) continue;
    el.append(kid instanceof Node ? kid : document.createTextNode(String(kid)));
  }
  return el;
}

// replaceChildren with the null / false entries of conditional children left out.
const fill = (el, ...kids) => el.replaceChildren(...kids.flat().filter((k) => k !== null && k !== undefined && k !== false));

async function api(path, opts = {}) {
  const headers = { "X-PGP": "1" };
  if (opts.body !== undefined) headers["Content-Type"] = "application/json";
  if (opts.confirm) headers["X-PGP-Confirm"] = opts.confirm;
  const res = await fetch(path.replace(/^\//, ""), { method: opts.method || (opts.body !== undefined ? "POST" : "GET"), headers,
    body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const d = data.detail;
    throw new Error(typeof d === "string" ? d : d ? JSON.stringify(d) : `HTTP ${res.status}`);
  }
  return data;
}

function toast(msg, err = false) {
  const t = h("div", { class: "toast" + (err ? " err" : "") }, msg);
  $("toasts").append(t);
  setTimeout(() => t.remove(), err ? 9000 : 4000);
}

function modal(build, cls = "") {
  return new Promise((resolve) => {
    $("modal").className = "modal" + (cls ? " " + cls : "");
    const onKey = (e) => { if (e.key === "Escape") close(null); };
    const close = (v) => { $("modal-bg").hidden = true; $("modal").replaceChildren(); document.removeEventListener("keydown", onKey); resolve(v); };
    $("modal").replaceChildren(...build(close).filter(Boolean));
    $("modal-bg").hidden = false;
    document.addEventListener("keydown", onKey);
  });
}

const fmtTime = (t) => t ? new Date(t * 1000).toLocaleString(undefined, { dateStyle: "short", timeStyle: "medium" }) : "";
const envObj = () => S.inv.envs.find((e) => e.name === S.env);
const svc = (role) => S.inv.services.find((s) => s.role === role);
const cellDb = (role, cell) => `${role}_${cell.replaceAll("-", "")}`;
const splitList = (v) => v.split(/[\s,]+/).map((x) => x.trim()).filter(Boolean);
const clone = (v) => JSON.parse(JSON.stringify(v));

// ---- views -------------------------------------------------------------------
async function setView(v) {
  if (S.view === "settings" && v !== "settings" && !(await leaveSettings())) return;
  S.view = v;
  for (const b of document.querySelectorAll("#views .tab")) b.classList.toggle("active", b.dataset.view === v);
  for (const name of ["status", "provision", "jobs", "settings"]) $("view-" + name).hidden = name !== v;
  $("btn-settings").classList.toggle("primary", v === "settings");
  if (v === "settings") { openSettings(); loadSaved(); return; }
  if (!S.inv) { showSetupNeeded(); return; }
  if (v === "status" && !S.status) loadStatus();
  if (v === "jobs") loadJobs();
}

function showSetupNeeded() {
  const msg = S.invError || "pgp is not set up yet.";
  for (const id of ["view-status", "view-provision"]) {
    if ($(id).hidden) continue;
    $(id).replaceChildren(h("div", { class: "placeholder" },
      h("p", {}, msg), h("button", { class: "btn primary", onclick: () => setView("settings") }, "Open Settings")));
  }
}

function renderEnvs() {
  $("envs").replaceChildren(...(S.inv?.envs || []).map((e) => h("button", {
    class: "chip" + (e.name === S.env ? " active" : "") + (e.prod ? " prod" : ""),
    title: `${e.vault || "no vault"} · ${e.admin_host}`,
    onclick: () => { if (e.name === S.env) return; S.env = e.name; S.status = null; S.db = null; S.stSel.clear();
      renderEnvs(); applyEnvDefaults(); renderForm(); if (S.view === "status") loadStatus(); },
  }, e.name)));
  $("kv-mode").textContent = S.inv ? (S.inv.key_vault ? "Key Vault on" : "Key Vault off") : "";
}

// ---- Status ------------------------------------------------------------------
async function loadStatus(refresh = false) {
  if (S.stLoading || !S.env) return;
  S.stLoading = true;
  $("st-refresh").disabled = true;
  const e = envObj();
  $("st-title").textContent = S.inv.key_vault ? `${S.env} · ${e.vault}` : S.env;
  $("st-meta").textContent = S.inv.key_vault ? "Reading Key Vault…" : "";
  try {
    S.status = await api(`/api/status?env=${encodeURIComponent(S.env)}&refresh=${refresh ? 1 : 0}`);
  } catch (err) {
    $("st-meta").textContent = "";
    $("st-rows").replaceChildren(h("tr", {}, h("td", { class: "placeholder" }, "Could not read: " + err.message)));
    toast(err.message, true);
  } finally {
    S.stLoading = false;
    $("st-refresh").disabled = false;
  }
  renderStatus();
}

function statusGroups() {
  const groups = new Map();
  for (const r of S.status.rows) {
    if (!groups.has(r.service)) groups.set(r.service, { role: r.service, rows: [] });
    groups.get(r.service).rows.push(r);
  }
  return [...groups.values()];
}

function chip(r) {
  const sym = { present: "✓", disabled: "⊘", missing: "✗", unknown: "·" }[r.state];
  const label = r.kind.startsWith("Cells (") ? "+" + r.kind.slice(7, -1) : r.kind === "CellMigrations" ? "Migrations" : r.kind;
  return h("span", { class: "k " + r.state, title: `${r.name}\n${r.state}` }, `${sym} ${label}`);
}

function dbMark(role) {
  const d = S.db?.env === S.env ? S.db.roles[role] : null;
  if (!d) return null;
  const ok = d.role && (role === "otel_reader" || d.database);
  return h("span", { class: "db " + (ok ? "yes" : "no"), title: `role ${d.role ? "exists" : "missing"}` +
    (role === "otel_reader" ? "" : `, database ${d.database ? "exists" : "missing"}`) }, ok ? "● db" : "○ db");
}

function rowMissing(rows) {
  if (S.status.key_vault) return rows.filter((r) => r.state !== "present").length;
  if (S.db?.env !== S.env) return 0;
  return [...new Set(rows.map((r) => r.db))].filter((db) => { const d = S.db.roles[db]; return !d || !d.role; }).length;
}

function renderStatus() {
  if (!S.status || S.status.env !== S.env) return;
  const st = S.status;
  $("st-meta").textContent = st.key_vault ? `read: ${fmtTime(st.fetched)}` : (S.db?.env === S.env ? "database checked" : "");
  const adm = st.admin_secret;
  $("st-admin").hidden = !adm || adm.exists;
  $("st-admin").textContent = adm && !adm.exists ? `The admin password secret is not in this vault: ${adm.name}. Enter the right name on the Provision form or type the password.` : "";
  $("st-refresh").hidden = !st.key_vault;
  $("st-help").textContent = st.key_vault
    ? "Only Key Vault secret names are read (never values); the database is not touched. ✓ present · ⊘ disabled · ✗ missing. Cell services expect Cells, CellMigrations and extra-scope copies per cell. ● db: role and database exist (Check database)."
    : "Key Vault is off, so pgp cannot tell which connection strings exist. Check database connects as the admin and shows which roles and databases exist (● db / ○ db); it changes nothing.";
  const cells = S.inv.cells;
  $("st-head").replaceChildren(h("tr", {}, h("th", { class: "cb" }), h("th", {}, "Service"),
    ...cells.map((c) => h("th", {}, c)), h("th", {}, "Single DB / platform")));
  const rows = [];
  for (const g of statusGroups()) {
    const missing = rowMissing(g.rows);
    if (S.onlyMissing && !missing) continue;
    const s = svc(g.role);
    const isCell = s && s.cells;
    const cbox = h("input", { type: "checkbox", checked: S.stSel.has(g.role),
      onchange: (e) => { e.target.checked ? S.stSel.add(g.role) : S.stSel.delete(g.role); $("to-form").disabled = !S.stSel.size; } });
    const tds = cells.map((c) => h("td", {}, isCell
      ? h("div", { class: "kinds", title: cellDb(g.role, c) }, g.rows.filter((r) => r.cell === c).map(chip), dbMark(cellDb(g.role, c)))
      : h("span", { class: "muted" }, "—")));
    rows.push(h("tr", {},
      h("td", { class: "cb" }, cbox),
      h("td", {}, h("span", { class: "name" }, g.role), " ",
        isCell ? h("span", { class: "badge cell" }, "cells") : null, " ",
        s && s.kv_scope !== g.role.replaceAll("_", "-") ? h("span", { class: "muted small mono" }, s.kv_scope) : null,
        missing ? h("span", { class: "badge err" }, ` ${missing} missing`) : null),
      ...tds,
      h("td", {}, isCell ? h("span", { class: "muted" }, "—") : h("div", { class: "kinds" }, g.rows.map(chip), dbMark(g.role)))));
  }
  $("st-rows").replaceChildren(...(rows.length ? rows : [h("tr", {}, h("td", { class: "placeholder", colspan: cells.length + 3 }, "Nothing missing."))]));
  $("to-form").disabled = !S.stSel.size;
}

function statusToForm() {
  const roles = [...S.stSel];
  const services = roles.filter((r) => r !== "otel_reader");
  const cells = new Set();
  for (const r of S.status.rows) {
    if (!services.includes(r.service) || !r.cell) continue;
    const missingKV = S.status.key_vault && r.state !== "present";
    const missingDB = S.db?.env === S.env && !S.db.roles[r.db]?.role;
    if (missingKV || missingDB) cells.add(r.cell);
  }
  const allCells = cells.size === 0 || cells.size === S.inv.cells.length;
  fillForm({ scope: services.length ? "service" : "infra", services, cells: allCells ? [] : [...cells], rotate: [] });
  if (roles.includes("otel_reader") && services.length) toast("Run the infra scope separately for otel_reader.");
}

async function checkDatabase() {
  const e = envObj();
  const p = params();
  let password = "";
  if (p.admin_mode === "manual") {
    const r = await askPassword(`Admin password for ${p.admin_user || e.admin_user}@${e.admin_host}`);
    if (r === null) return;
    password = r.password;
    p.remember = r.remember;
  }
  if (!(await ensureUnlocked(p))) return;
  $("st-db").disabled = true;
  try {
    S.db = await api("/api/db-status", { body: { ...p, password } });
    toast("Database checked.");
    for (const n of S.db.notes || []) toast(n, n.startsWith("WARNING"));
  } catch (err) { toast(err.message, true); }
  finally { $("st-db").disabled = false; }
  if (p.remember) await loadSaved();
  renderStatus();
}

function askPassword(title) {
  return modal((close) => {
    const input = h("input", { type: "password", autocomplete: "off", placeholder: "password" });
    const remember = S.saved ? h("input", { type: "checkbox", checked: S.form.remember }) : null;
    const done = () => input.value && close({ password: input.value, remember: !!remember?.checked });
    input.addEventListener("keydown", (ev) => { if (ev.key === "Enter") done(); });
    setTimeout(() => input.focus(), 0);
    return [h("h3", {}, title), h("div", { class: "muted small" }, "Used for this check only, unless you tick Remember."), input,
      remember ? h("label", { class: "check" }, remember, "Remember on this computer (saved once it logs in)") : null,
      h("div", { class: "row" }, h("div", { class: "spacer" }), h("button", { class: "btn", onclick: () => close(null) }, "Cancel"),
        h("button", { class: "btn primary", onclick: done }, "Check"))];
  });
}

// ---- saved admin passwords ----------------------------------------------------------
async function loadSaved() {
  try { S.saved = await api("/api/saved"); } catch { S.saved = null; }
  renderForm();
  if (S.view === "settings") renderSaved();
}

const savedKey = (p) => {
  const e = envObj();
  return `${e.name}/${p.admin_user || e.admin_user}@${e.admin_host}:${e.admin_port}`;
};
const savedEntry = (p) => S.saved?.entries.find((x) => x.key === savedKey(p));
const storeName = () => S.saved?.store === "file" ? "the encrypted file" : "the OS keychain";

// ensureUnlocked asks for the master password when the encrypted file is locked and p needs it.
async function ensureUnlocked(p) {
  if (!S.saved || S.saved.store !== "file" || !(p.admin_mode === "saved" || p.remember)) return true;
  await loadSaved();
  if (!S.saved?.locked) return true;
  return unlockSaved();
}

async function unlockSaved() {
  const create = !S.saved.file_exists;
  const master = await modal((close) => {
    const a = h("input", { type: "password", autocomplete: "off", placeholder: "master password" });
    const b = create ? h("input", { type: "password", autocomplete: "off", placeholder: "the same again" }) : null;
    const msg = h("div", { class: "muted small" });
    const done = () => {
      if (!a.value) return;
      if (create && a.value.length < 8) { msg.textContent = "At least 8 characters."; return; }
      if (create && a.value !== b.value) { msg.textContent = "The two do not match."; return; }
      close(a.value);
    };
    for (const i of [a, b].filter(Boolean)) i.addEventListener("keydown", (ev) => { if (ev.key === "Enter") done(); });
    setTimeout(() => a.focus(), 0);
    return [h("h3", {}, create ? "Choose a master password" : "Unlock saved passwords"),
      h("div", { class: "muted small" }, create
        ? "Saved admin passwords go to a file encrypted with this master password (no OS keychain is used). pgp keeps the key in memory only and forgets it after "
          + `${S.saved.idle_minutes} minutes without use. It cannot be recovered; if you forget it, delete all saved passwords and save them again.`
        : `The saved admin passwords are in ${S.saved.file}, encrypted with your master password. It stays unlocked until ${S.saved.idle_minutes} minutes without use.`),
      a, b, msg,
      h("div", { class: "row" }, h("div", { class: "spacer" }), h("button", { class: "btn", onclick: () => close(null) }, "Cancel"),
        h("button", { class: "btn primary", onclick: done }, create ? "Create" : "Unlock"))];
  });
  if (master === null) return false;
  try {
    S.saved = await api("/api/saved/unlock", { body: { master } });
    toast("Saved passwords unlocked.");
    renderForm();
    if (S.view === "settings") renderSaved();
    return true;
  } catch (err) { toast(err.message, true); return false; }
}

function renderSaved() {
  const box = $("saved-section");
  if (!box) return;
  const st = S.saved;
  const head = h("h3", {}, "Saved admin passwords");
  if (!st) { fill(box, head, h("p", { class: "muted" }, "Saved passwords are not available.")); return; }
  const del = async (q, what) => {
    const ok = await modal((close) => [h("h3", {}, `Delete ${what}?`),
      h("div", {}, st.store === "file" && q === "all=1" ? `The encrypted file ${st.file} is deleted, with every password in it.` : `It is removed from ${storeName()}.`),
      h("div", { class: "row" }, h("div", { class: "spacer" }), h("button", { class: "btn", onclick: () => close(false) }, "Cancel"),
        h("button", { class: "btn danger", onclick: () => close(true) }, "Delete"))]);
    if (!ok) return;
    if (st.store === "file" && st.locked && q !== "all=1" && !(await unlockSaved())) return;
    try { S.saved = await api("/api/saved?" + q, { method: "DELETE" }); toast(`Deleted ${what}.`); }
    catch (err) { toast(err.message, true); }
    renderSaved(); renderForm();
  };
  const where = st.store === "file"
    ? ["An encrypted file, opened with your master password: ", h("code", {}, st.file), st.file_exists ? (st.locked ? " · locked" : " · unlocked") : " · not created yet"]
    : ["The OS keychain (macOS Keychain, or GNOME Keyring / KWallet on Linux), service ", h("code", {}, "palamar-pgp"), "."];
  fill(box, head,
    h("p", { class: "muted" }, "Tick Remember when you type an admin password and it is saved here once it logs in; then pick Saved as the admin password source. ",
      "pgp reads it on the server side only: it never comes back to this page. Key Vault stays the recommended source."),
    st.note ? h("div", { class: "note" }, st.note) : null,
    st.error ? h("div", { class: "note err" }, st.error) : null,
    h("div", { class: "muted small" }, ...where),
    st.entries.length
      ? h("table", { class: "svc-table" }, h("thead", {}, h("tr", {}, h("th", {}, "environment"), h("th", {}, "admin"), h("th", {}, "server"), h("th", {}, "saved"), h("th"))),
          h("tbody", {}, st.entries.map((x) => h("tr", {}, h("td", {}, x.env), h("td", { class: "mono" }, x.user), h("td", { class: "mono" }, `${x.host}:${x.port}`),
            h("td", { class: "muted small" }, new Date(x.saved).toLocaleString()),
            h("td", {}, h("button", { class: "btn ghost sm", onclick: () => del("key=" + encodeURIComponent(x.key), `the password of ${x.key}`) }, "Delete"))))))
      : h("p", { class: "muted small" }, "Nothing saved."),
    h("div", { class: "row" },
      st.store === "file" && st.file_exists ? (st.locked
        ? h("button", { class: "btn sm", onclick: unlockSaved }, "Unlock")
        : h("button", { class: "btn sm", onclick: async () => { S.saved = await api("/api/saved/lock", { body: {} }); renderSaved(); renderForm(); } }, "Lock now")) : null,
      st.entries.length || st.file_exists ? h("button", { class: "btn sm danger", onclick: () => del("all=1", "all saved passwords") }, "Delete all") : null));
}

// ---- Provision form -----------------------------------------------------------
function applyEnvDefaults() {
  const e = envObj();
  if (!e) return;
  $("f-admin-user").placeholder = `default: ${e.admin_user}`;
  S.form.adminSecret = e.admin_secret;
  $("f-admin-secret").value = e.admin_secret;
  if (!S.inv.key_vault && S.form.pwMode === "vault") S.form.pwMode = "manual";
  $("f-local-help").textContent = e.admin_password_env
    ? `Local: the password comes from $${e.admin_password_env} in the environment pgp runs in.`
    : "Local: PGPASSWORD in the environment pgp runs in, or ~/.pgpass.";
}

function anyCellService() {
  if (S.form.scope === "all") return S.inv.services.some((s) => s.cells);
  if (S.form.scope === "infra") return false;
  return [...S.form.services].some((r) => svc(r)?.cells);
}

function params() {
  const f = S.form;
  return {
    env: S.env, scope: f.scope,
    services: f.scope === "service" ? S.inv.services.map((s) => s.role).filter((r) => f.services.has(r)) : [],
    cells: anyCellService() ? S.inv.cells.filter((c) => f.cells.has(c)) : [],
    rotate: splitList(f.rotate), admin_user: f.adminUser.trim(), admin_mode: f.pwMode,
    admin_secret: f.pwMode === "vault" ? f.adminSecret.trim() : "",
    remember: f.pwMode === "manual" && f.remember && !!S.saved,
  };
}

function renderForm() {
  if (!S.inv) return;
  const f = S.form;
  for (const b of $("f-scope").children) b.classList.toggle("active", b.dataset.v === f.scope);
  for (const b of $("f-pw-mode").children) {
    b.classList.toggle("active", b.dataset.v === f.pwMode);
    b.hidden = (b.dataset.v === "vault" && !S.inv.key_vault) || (b.dataset.v === "saved" && !S.saved);
  }
  $("f-scope-help").textContent = {
    service: "Only the picked services. The otel_reader role must already exist on the server.",
    infra: "Only otel_reader (the OpenTelemetry metrics reader).",
    all: "otel_reader first, then every service in the list.",
  }[f.scope];
  $("f-services-wrap").hidden = f.scope !== "service";
  const q = f.q.toLowerCase();
  $("f-services").replaceChildren(...S.inv.services
    .filter((s) => !q || s.role.includes(q) || s.kv_scope.includes(q))
    .map((s) => h("label", {},
      h("input", { type: "checkbox", checked: f.services.has(s.role),
        onchange: (e) => { e.target.checked ? f.services.add(s.role) : f.services.delete(s.role); renderForm(); } }),
      h("span", { class: "name" }, s.role),
      s.kv_scope !== s.role.replaceAll("_", "-") ? h("span", { class: "scope" }, s.kv_scope) : null,
      s.cells ? h("span", { class: "badge cell" }, `cells · ${S.inv.cells.length}`) : null,
      s.cell_extra_scopes.length ? h("span", { class: "scope" }, "+" + s.cell_extra_scopes.join(", ")) : null)));
  if (!S.inv.services.length) $("f-services").replaceChildren(h("div", { class: "muted small" }, "No services yet: add them in Settings."));
  $("f-svc-count").textContent = f.services.size ? `${f.services.size} picked` : "";
  $("f-cells-wrap").hidden = !anyCellService();
  $("f-cells").replaceChildren(...S.inv.cells.map((c) => h("label", { class: "check" },
    h("input", { type: "checkbox", checked: f.cells.has(c),
      onchange: (e) => { e.target.checked ? f.cells.add(c) : f.cells.delete(c); renderForm(); } }), c)));
  $("f-rotate").value = f.rotate;
  $("f-admin-user").value = f.adminUser;
  $("f-admin-secret").hidden = f.pwMode !== "vault";
  $("f-password").hidden = f.pwMode !== "manual";
  $("f-local-help").hidden = f.pwMode !== "local";
  $("f-remember-wrap").hidden = f.pwMode !== "manual" || !S.saved;
  $("f-remember").checked = f.remember;
  const help = $("f-saved-help");
  help.hidden = f.pwMode !== "saved" || !S.saved;
  if (!help.hidden && envObj()) {
    const p = params(), x = savedEntry(p);
    help.textContent = x
      ? `Saved in ${storeName()} as ${x.key} (${new Date(x.saved).toLocaleDateString()}).${S.saved.store === "file" && S.saved.locked ? " Locked: you are asked for the master password." : ""}`
      : `Nothing is saved for ${savedKey(p)}. Type it once with Remember ticked.`;
  }
  updateRunButton();
}

function updateRunButton() {
  const e = envObj();
  const ok = S.plan.code === 0 && S.plan.key === JSON.stringify(params());
  $("f-run").disabled = !ok || S.plan.running;
  $("f-run").classList.toggle("danger", ok && !!e?.prod);
  $("f-run").classList.toggle("primary", !(ok && e?.prod));
  $("f-hint").textContent = S.plan.key && !ok && S.plan.code === 0 ? "The selection changed; get a new plan." : "";
}

function fillForm(p) {
  S.form.scope = p.scope;
  S.form.services = new Set(p.services || []);
  S.form.cells = new Set(p.cells || []);
  S.form.rotate = (p.rotate || []).join(",");
  if (p.admin_user !== undefined) S.form.adminUser = p.admin_user;
  if (p.admin_mode) S.form.pwMode = p.admin_mode;
  if (p.admin_secret) { S.form.adminSecret = p.admin_secret; $("f-admin-secret").value = p.admin_secret; }
  S.plan = { key: null, code: null, running: false };
  $("plan-out").textContent = "The form was filled in. Press Plan.";
  $("plan-cmd").textContent = "";
  renderForm();
  setView("provision");
}

async function runPlan() {
  const p = params();
  S.plan.running = true;
  $("f-plan").disabled = true;
  updateRunButton();
  $("plan-out").textContent = "Planning…";
  try {
    const res = await api("/api/plan", { body: p });
    S.plan = { key: JSON.stringify(p), code: res.code, running: false };
    $("plan-cmd").textContent = res.command;
    $("plan-out").replaceChildren(...colorize((res.output || "").split("\n")));
  } catch (e) {
    S.plan = { key: null, code: null, running: false };
    $("plan-out").textContent = e.message;
    toast(e.message, true);
  } finally {
    $("f-plan").disabled = false;
    updateRunButton();
  }
}

async function runJob() {
  const p = params();
  const e = envObj();
  const password = $("f-password").value;
  if (p.admin_mode === "manual" && !password) { toast("Type the admin password.", true); return; }
  if (p.admin_mode === "saved" && S.saved && !savedEntry(p)) { toast(`Nothing is saved for ${savedKey(p)}.`, true); return; }
  if (!(await ensureUnlocked(p))) return;
  const confirm = await modal((close) => {
    const input = e.prod ? h("input", { type: "text", placeholder: e.name, autocomplete: "off" }) : null;
    const go = h("button", { class: "btn " + (e.prod ? "danger" : "primary"), disabled: e.prod,
      onclick: () => close(e.prod ? input.value : "yes") }, "Run");
    if (input) {
      input.addEventListener("input", () => { go.disabled = input.value !== e.name; });
      input.addEventListener("keydown", (ev) => { if (ev.key === "Enter" && !go.disabled) go.click(); });
    }
    setTimeout(() => (input || go).focus(), 0);
    return [
      h("h3", {}, "Run the provisioning?"),
      e.prod ? h("div", { class: "prod-banner" }, "PRODUCTION") : null,
      h("div", {}, `Environment: ${e.name}${S.inv.key_vault ? ` · vault ${e.vault}` : ""} · ${e.admin_host}`),
      h("div", { class: "muted small" }, "Roles, databases and ", S.inv.key_vault ? "Key Vault secrets" : "connection strings (shown once afterwards)",
        " are created or updated as the plan says. ", p.rotate.length ? `New passwords for: ${p.rotate.join(", ")}.` : "Existing passwords are kept."),
      input ? h("div", {}, `Type the environment name to confirm (${e.name}):`) : null, input,
      h("div", { class: "row" }, h("div", { class: "spacer" }), h("button", { class: "btn", onclick: () => close(null) }, "Cancel"), go),
    ];
  }, e.prod ? "prod" : "");
  if (confirm === null) return;
  try {
    const job = await api("/api/jobs", { body: { ...p, password }, confirm });
    $("f-password").value = "";
    if (p.remember) setTimeout(loadSaved, 3000);
    S.plan = { key: null, code: null, running: false };
    updateRunButton();
    S.status = null;
    toast("The run started.");
    openJob(job.id);
    setView("jobs");
  } catch (err) {
    toast(err.message, true);
  }
}

// ---- Runs -------------------------------------------------------------------------
function colorize(lines) {
  return lines.map((l) => {
    const cls = l.startsWith("✔") ? "ok" : l.startsWith("✗") || l.startsWith("ERROR") ? "err"
      : l.startsWith("▸") ? "run" : l.startsWith("■") ? "stop" : null;
    return h("span", { class: cls }, l + "\n");
  });
}

async function loadJobs() {
  try { S.jobs = await api("/api/jobs"); } catch (e) { toast(e.message, true); return; }
  const running = S.jobs.filter((j) => j.status === "running").length;
  $("job-badge").textContent = running ? String(running) : "";
  renderJobList();
  clearTimeout(S.listPoll);
  if (running || S.view === "jobs") S.listPoll = setTimeout(loadJobs, running ? 2000 : 6000);
}

const STATUS_TEXT = { running: "running", ok: "done", failed: "failed", stopped: "stopped" };
const STATUS_CLS = { running: "", ok: "ok", failed: "err", stopped: "warn" };

function renderJobList() {
  if (!S.jobs.length) { $("job-list").replaceChildren(h("div", { class: "placeholder" }, "No runs yet.")); return; }
  $("job-list").replaceChildren(...S.jobs.map((j) => h("div", {
    class: "job-item" + (j.id === S.jobId ? " active" : "") + (j.prod ? " prod" : ""), onclick: () => openJob(j.id) },
    h("div", {}, h("strong", {}, j.env), " ", h("span", { class: "badge " + STATUS_CLS[j.status] }, STATUS_TEXT[j.status] || j.status),
      j.credentials ? h("span", { class: "badge warn" }, ` 🔑 ${j.credentials}`) : null),
    h("div", { class: "small" }, j.scope === "service" ? j.services.join(", ") : j.scope,
      j.cells.length ? ` · ${j.cells.join(",")}` : ""),
    h("div", { class: "t" }, fmtTime(j.started), j.counts.ok ? ` · ✔${j.counts.ok}` : "", j.counts.error ? ` · ✗${j.counts.error}` : ""))));
}

function openJob(id) {
  if (S.jobId !== id) { S.lines = []; S.next = 0; S.job = null; S.creds = null; delete $("job-detail").dataset.job; }
  S.jobId = id;
  renderJobList();
  pollJob();
}

async function pollJob() {
  clearTimeout(S.jobPoll);
  const id = S.jobId;
  if (!id) return;
  let job;
  try { job = await api(`/api/jobs/${id}?since=${S.next}`); } catch (e) { toast(e.message, true); return; }
  if (id !== S.jobId) return;
  const wasRunning = S.job && S.job.status === "running";
  S.lines.push(...job.lines);
  S.next = job.next;
  S.job = job;
  renderJob(job.lines);
  if (job.status === "running") S.jobPoll = setTimeout(pollJob, 1000);
  else if (wasRunning) { loadJobs(); toast(`The run ended: ${STATUS_TEXT[job.status]}`, job.status !== "ok"); }
}

function stepTarget(name) {
  if (name === "otel_reader") return { scope: "infra", services: [], cells: [] };
  const [role, cell] = name.split("@");
  return { scope: "service", services: [role], cells: cell ? [cell] : [] };
}

function credentialsBox(j) {
  if (!j.credentials && !j.credentials_cleared) return null;
  if (j.credentials_cleared && !j.credentials) return h("div", { class: "note info" }, "The generated credentials of this run were cleared.");
  const box = h("div", { class: "creds" });
  const show = async () => {
    try { S.creds = (await api(`/api/jobs/${j.id}/credentials`)).credentials; } catch (e) { toast(e.message, true); return; }
    renderCreds();
  };
  const clear = async () => {
    try { await api(`/api/jobs/${j.id}/credentials`, { method: "DELETE" }); S.creds = null; toast("Credentials cleared."); pollJob(); }
    catch (e) { toast(e.message, true); }
  };
  const renderCreds = () => {
    fill(box,
      h("div", { class: "row" }, h("strong", {}, `🔑 ${j.credentials} generated value${j.credentials === 1 ? "" : "s"}`),
        h("span", { class: "muted small" }, "Not stored anywhere: copy them where they belong (e.g. your secret store). They are cleared 15 minutes after the run, or now:"),
        h("div", { class: "spacer" }),
        S.creds ? h("button", { class: "btn sm", onclick: () => { S.creds = null; renderCreds(); } }, "Hide") : h("button", { class: "btn sm", onclick: show }, "Show"),
        h("button", { class: "btn sm danger", onclick: clear }, "Clear")),
      ...(S.creds || []).map((c) => h("div", { class: "cred" },
        h("span", { class: "name", title: c.role }, c.name),
        h("span", { class: "v" }, c.value),
        h("button", { class: "btn sm", onclick: () => navigator.clipboard.writeText(c.value).then(() => toast("Copied."), () => toast("Copy failed.", true)) }, "Copy"))));
  };
  renderCreds();
  return box;
}

function renderJob(newLines) {
  const j = S.job;
  const det = $("job-detail");
  if (!det.dataset.job || det.dataset.job !== j.id) {
    det.dataset.job = j.id;
    det.replaceChildren(
      h("div", { class: "row", id: "jd-head" }),
      h("div", { class: "muted small mono" }, j.command),
      h("div", { id: "jd-creds" }),
      h("div", { class: "steps", id: "jd-steps" }),
      h("div", { class: "errors", id: "jd-errors" }),
      h("pre", { class: "log", id: "jd-log" }));
    $("jd-log").replaceChildren(...colorize(S.lines));
  } else if (newLines.length) {
    const log = $("jd-log");
    const atBottom = log.scrollTop + log.clientHeight >= log.scrollHeight - 30;
    log.append(...colorize(newLines));
    if (atBottom) log.scrollTop = log.scrollHeight;
  }
  const remaining = j.steps.filter((s) => s.status !== "ok");
  fill($("jd-head"), 
    h("strong", {}, `${j.env} · ${j.scope === "service" ? j.services.join(", ") : j.scope}`),
    j.prod ? h("span", { class: "prod-banner" }, "PROD") : null,
    h("span", { class: "badge " + STATUS_CLS[j.status] }, STATUS_TEXT[j.status] || j.status),
    h("span", { class: "muted small" }, fmtTime(j.started), j.ended ? ` → ${fmtTime(j.ended)}` : "",
      j.exit_code !== null ? ` · exit ${j.exit_code}` : ""),
    h("div", { class: "spacer" }),
    j.status === "running" ? h("button", { class: "btn danger", disabled: j.stop_requested,
      title: "The running step finishes; the rest do not start", onclick: stopJob }, j.stop_requested ? "Stopping…" : "Stop") : null,
    j.status !== "running" && remaining.length ? h("button", { class: "btn", onclick: () => rerun(remaining) },
      `Fill the form with the ${remaining.length} unfinished step${remaining.length === 1 ? "" : "s"}`) : null,
    j.status !== "running" ? h("button", { class: "btn", onclick: () => fillForm(j.params) }, "Fill the form with this selection") : null);
  if (j.status !== "running" || !$("jd-creds").childElementCount) $("jd-creds").replaceChildren(credentialsBox(j) || "");
  $("jd-steps").replaceChildren(...j.steps.map((s) => h("span", { class: "step " + s.status, title: s.error || s.status }, s.name)));
  $("jd-errors").replaceChildren(...j.steps.filter((s) => s.status === "error").map((s) => {
    const t = stepTarget(s.name);
    return h("div", { class: "error-row" },
      h("span", { class: "name" }, s.name), h("span", { class: "msg" }, s.error),
      s.rotate && j.status !== "running" ? h("button", { class: "btn sm", title: `Rotate ${s.rotate}: a new password is set in the database and stored; clients using the old one must be restarted`,
        onclick: () => fillForm({ ...j.params, scope: t.scope, services: t.services, cells: t.cells, rotate: [s.rotate] }) },
        "Fill the form, rotating the password") : null);
  }));
}

function rerun(steps) {
  const j = S.job;
  const names = steps.map((s) => s.name);
  const services = [...new Set(names.filter((n) => n !== "otel_reader").map((n) => n.split("@")[0]))];
  const cells = new Set(names.filter((n) => n.includes("@")).map((n) => n.split("@")[1]));
  const allCells = cells.size === 0 || cells.size === S.inv.cells.length;
  if (!services.length) { fillForm({ ...j.params, scope: "infra", services: [], cells: [], rotate: [] }); return; }
  // Roles rotated in this run keep rotating only if their step did not finish.
  const rotate = j.params.rotate.filter((r) => services.includes(r) || names.some((n) => n.includes("@") && cellDb(...n.split("@")) === r));
  fillForm({ ...j.params, scope: "service", services, cells: allCells ? [] : [...cells], rotate });
  if (names.includes("otel_reader")) toast("Run the infra scope separately for otel_reader.");
  if (!allCells) toast("The cell filter applies to every picked cell service; finished cells are only checked again (nothing changes).");
}

async function stopJob() {
  try { await api(`/api/jobs/${S.jobId}/stop`, { method: "POST" }); toast("It stops when the running step is done."); pollJob(); }
  catch (e) { toast(e.message, true); }
}

// ---- Settings -----------------------------------------------------------------------
const settingsDirty = () => !!S.set && JSON.stringify(S.set.draft) !== JSON.stringify(S.set.saved);
const PG_FIELDS = [
  ["admin_host", "Admin host (direct, not a pooler)", "pg-shop-test.example.internal", "wide"],
  ["admin_port", "Admin port", "5432", "short"],
  ["admin_user", "Admin user", "pgadmin", ""],
  ["admin_secret", "Admin password secret (Key Vault name)", "platform--postgresql--test--admin--Password", "wide"],
  ["admin_password_env", "…or local env var", "SHOP_TEST_PGPASSWORD", ""],
  ["app_host", "App host (in connection strings)", "shop-test-pooler.db.svc.cluster.local", "wide"],
  ["app_port", "App port", "6432", "short"],
  ["migration_host", "Migration host (cells; default admin host)", "", "wide"],
  ["migration_port", "Migration port", "", "short"],
  ["otel_name", "OTel name (default env)", "", "short"],
  ["server", "Server (informational)", "", ""],
];
const PORTS = new Set(["admin_port", "app_port", "migration_port"]);

function normalizeDraft(c) {
  c.services = c.services || []; c.cells = c.cells || []; c.environments = c.environments || [];
  for (const s of c.services) s.cell_extra_scopes = s.cell_extra_scopes || [];
  for (const e of c.environments) e.postgres = e.postgres || {};
  return c;
}

async function leaveSettings() {
  if (!settingsDirty()) { S.set = null; return true; }
  const ok = await modal((close) => [h("h3", {}, "Discard changes?"), h("div", {}, "Your changes to the settings are not saved yet."),
    h("div", { class: "row" }, h("div", { class: "spacer" }), h("button", { class: "btn", onclick: () => close(false) }, "Keep editing"),
      h("button", { class: "btn danger", onclick: () => close(true) }, "Discard"))]);
  if (ok) S.set = null;
  return ok;
}

async function openSettings() {
  const view = $("view-settings");
  if (S.set) { renderSettings(); return; }
  view.replaceChildren(h("div", { class: "placeholder" }, "Loading settings…"));
  try {
    const st = await api("/api/settings");
    const cfg = normalizeDraft(st.config);
    S.set = { ...st, saved: clone(cfg), draft: clone(cfg) };
  } catch (e) { view.replaceChildren(h("div", { class: "note err" }, e.message)); return; }
  renderSettings();
}

function renderSettings() {
  const st = S.set, d = st.draft;
  const view = $("view-settings");
  const rerender = () => renderSettings();
  const save = h("button", { class: "btn primary", onclick: saveSettings }, "Save");
  const discard = h("button", { class: "btn", onclick: () => { st.draft = clone(st.saved); rerender(); } }, "Discard changes");
  const changed = () => { save.disabled = !settingsDirty(); discard.disabled = !settingsDirty(); };
  const text = (obj, key, placeholder, cls = "", num = false) => h("input", { type: "text", class: cls, value: num && !obj[key] ? "" : (obj[key] ?? ""), placeholder,
    oninput: (e) => { const v = e.target.value.trim(); if (num) obj[key] = v === "" ? 0 : Number(v) || v; else obj[key] = v; changed(); } });

  const legacy = st.legacy?.found ? h("div", { class: "note" },
    h("p", {}, "Settings from the earlier tools (ops-portal / opskit) were found. Importing replaces what is on this page; nothing is written until you save."),
    h("div", { class: "muted small mono" }, st.legacy.path),
    h("button", { class: "btn" + (st.exists ? "" : " primary"), onclick: importLegacy }, "Import earlier settings")) : null;

  const envCard = (env, i) => h("div", { class: "set-card" },
    h("div", { class: "set-row" },
      h("label", {}, "Environment", text(env, "name", "test")),
      h("label", {}, "Key Vault", text(env, "vault", "kv-shop-test-01", "wide")),
      h("label", { class: "check" }, h("input", { type: "checkbox", checked: env.prod, onchange: (e) => { env.prod = e.target.checked; changed(); } }), "production"),
      h("div", { class: "spacer" }),
      h("button", { class: "btn ghost sm", disabled: i === 0, title: "Move up",
        onclick: () => { [d.environments[i - 1], d.environments[i]] = [d.environments[i], d.environments[i - 1]]; rerender(); } }, "↑"),
      h("button", { class: "btn ghost sm", onclick: () => { d.environments.splice(i, 1); rerender(); } }, "Remove")),
    h("div", { class: "set-row" }, PG_FIELDS.map(([k, label, ph, cls]) => h("label", {}, label, text(env.postgres, k, ph, cls, PORTS.has(k))))));

  const svcRow = (s, i) => h("tr", {},
    h("td", {}, text(s, "role", "orders")),
    h("td", {}, text(s, "kv_scope", s.role ? s.role.replaceAll("_", "-") : "")),
    h("td", {}, h("input", { type: "checkbox", checked: s.cells, onchange: (e) => { s.cells = e.target.checked; changed(); } })),
    h("td", {}, h("input", { type: "text", value: s.cell_extra_scopes.join(", "), placeholder: "other-scope",
      oninput: (e) => { s.cell_extra_scopes = splitList(e.target.value); changed(); } })),
    h("td", {}, h("button", { class: "btn ghost sm", onclick: () => { d.services.splice(i, 1); rerender(); } }, "✕")));

  fill(view,
    h("div", { class: "set-head" },
      h("div", {}, h("h2", {}, "Settings"), h("div", { class: "muted small mono" }, st.file,
        st.shared ? " · shared with kvm and palamar" : "")),
      h("div", { class: "spacer" }), discard, save),
    legacy,
    h("section", { class: "set-section" },
      h("h3", {}, "Product and Key Vault"),
      h("p", { class: "muted" }, "The product is the ", h("code", {}, "<app>"), " of ", h("code", {}, "<app>-<env>--<scope>--<key>"),
        " secret names: lowercase letters and digits. With Key Vault on, pgp uses your ", h("code", {}, "az login"),
        " session to read the admin password and to store the generated connection strings. With it off, nothing touches Azure: you type the admin password (or use a local one) and new connection strings are shown once after a run."),
      h("div", { class: "set-row" },
        h("label", {}, "Product", text(d, "product", "shop")),
        h("label", { class: "check" }, h("input", { type: "checkbox", checked: d.key_vault, onchange: (e) => { d.key_vault = e.target.checked; changed(); } }), "use Key Vault"),
        h("label", {}, "sslmode", h("select", { onchange: (e) => { d.sslmode = e.target.value === "require" ? "" : e.target.value; changed(); } },
          ["require", "verify-full", "verify-ca", "prefer", "allow", "disable"].map((m) => h("option", { value: m, selected: (d.sslmode || "require") === m ? "" : null }, m)))),
        h("label", {}, "Cell pool size", text(d, "cell_pool_size", "20", "short", true)))),
    h("section", { class: "set-section" },
      h("h3", {}, "Environments"),
      h("p", { class: "muted" }, "How pgp reaches each environment's server. Secret names hold only names: admin_secret is the Key Vault secret NAME of the admin password, admin_password_env the NAME of a local environment variable."),
      d.environments.map(envCard),
      h("button", { class: "btn", onclick: () => { d.environments.push({ name: "", vault: "", prod: false, postgres: {} }); rerender(); } }, "+ Environment")),
    h("section", { class: "set-section" },
      h("h3", {}, "Services and cells"),
      h("p", { class: "muted" }, "Each service gets a role and a database of the same name. A cell service gets one per cell instead (",
        h("code", {}, "<role>_<cell>"), "). Or read both from files kept elsewhere (a services.yaml and a JSON with ", h("code", {}, '{"cells": [kv_scope, …]}'), ")."),
      h("div", { class: "set-row" },
        h("label", {}, "services_file", text(d, "services_file", "~/src/infra/postgresql/services.yaml", "wide")),
        h("label", {}, "cells_file", text(d, "cells_file", "~/src/infra/migration-overrides/shop.json", "wide"))),
      d.services_file ? h("p", { class: "muted small" }, "Services come from services_file; clear it to edit them here.") : h("div", {},
        h("table", { class: "svc-table" }, h("thead", {}, h("tr", {}, h("th", {}, "role"), h("th", {}, "kv_scope"), h("th", {}, "cells"), h("th", {}, "cell_extra_scopes"), h("th"))),
          h("tbody", {}, d.services.map(svcRow))),
        h("button", { class: "btn sm", onclick: () => { d.services.push({ role: "", kv_scope: "", cells: false, cell_extra_scopes: [] }); rerender(); } }, "+ Service"),
        h("div", { class: "set-row" }, h("label", {}, "Cells (one per line)", h("textarea", { rows: 4, spellcheck: "false",
          oninput: (e) => { d.cells = splitList(e.target.value); changed(); } }, d.cells.join("\n")))))),
    h("section", { class: "set-section", id: "saved-section" }),
  );
  renderSaved();
  changed();
}

async function importLegacy() {
  try {
    const r = await api("/api/settings/legacy");
    S.set.draft = normalizeDraft({ ...S.set.draft, ...r.config });
    renderSettings();
    toast("Earlier settings imported. Review them and press Save.");
  } catch (e) { toast(e.message, true); }
}

function cleanDraft(d) {
  const c = clone(d);
  c.environments = c.environments.filter((e) => e.name || e.vault || Object.values(e.postgres).some(Boolean));
  for (const e of c.environments) {
    for (const k of Object.keys(e.postgres)) if (e.postgres[k] === "" || e.postgres[k] === 0) delete e.postgres[k];
  }
  c.services = c.services.filter((s) => s.role);
  for (const s of c.services) if (s.kv_scope === s.role.replaceAll("_", "-")) s.kv_scope = "";
  return c;
}

async function saveSettings() {
  try {
    const st = await api("/api/settings", { method: "PUT", body: { sha: S.set.sha, config: cleanDraft(S.set.draft) } });
    const cfg = normalizeDraft(st.config);
    S.set = { ...st, saved: clone(cfg), draft: clone(cfg) };
    renderSettings();
    toast("Settings saved.");
    await loadInventory();
  } catch (e) { toast(e.message, true); }
}

// ---- init -------------------------------------------------------------------------
async function loadInventory() {
  try {
    S.inv = await api("/api/inventory");
    S.invError = null;
  } catch (e) {
    S.inv = null; S.invError = e.message;
  }
  if (S.inv && !S.inv.envs.length) { S.invError = "No environments yet: add one in Settings."; S.inv = null; }
  if (S.inv) {
    if (!S.inv.envs.some((e) => e.name === S.env)) S.env = (S.inv.envs.find((e) => !e.prod) || S.inv.envs[0]).name;
    S.form.pwMode = S.inv.key_vault ? "vault" : (S.form.pwMode === "vault" ? "manual" : S.form.pwMode);
    if (S.form.pwMode === "manual" && S.saved && savedEntry({ admin_user: S.form.adminUser.trim() })) S.form.pwMode = "saved";
    S.status = null; S.db = null;
    restoreViews();
    applyEnvDefaults();
    renderForm();
  }
  renderEnvs();
}

// The status and provision views are replaced by a hint while pgp is not set up; put them back.
const VIEW_HTML = {};
function restoreViews() {
  for (const id of ["view-status", "view-provision"]) if (VIEW_HTML[id] && !$(id).querySelector("#st-rows, #form")) { $(id).innerHTML = VIEW_HTML[id]; bindViews(); }
}

function bindViews() {
  $("st-refresh").addEventListener("click", () => loadStatus(true));
  $("st-db").addEventListener("click", checkDatabase);
  $("only-missing").addEventListener("change", (e) => { S.onlyMissing = e.target.checked; renderStatus(); });
  $("to-form").addEventListener("click", statusToForm);
  for (const b of $("f-scope").children) b.addEventListener("click", () => { S.form.scope = b.dataset.v; renderForm(); });
  for (const b of $("f-pw-mode").children) b.addEventListener("click", () => { S.form.pwMode = b.dataset.v; renderForm(); });
  $("f-svc-q").addEventListener("input", (e) => { S.form.q = e.target.value; renderForm(); });
  $("f-svc-cells").addEventListener("click", () => { S.inv.services.filter((s) => s.cells).forEach((s) => S.form.services.add(s.role)); renderForm(); });
  $("f-svc-none").addEventListener("click", () => { S.form.services.clear(); renderForm(); });
  $("f-rotate").addEventListener("input", (e) => { S.form.rotate = e.target.value; updateRunButton(); });
  $("f-admin-user").addEventListener("input", (e) => { S.form.adminUser = e.target.value; updateRunButton(); });
  $("f-admin-secret").addEventListener("input", (e) => { S.form.adminSecret = e.target.value; updateRunButton(); });
  $("f-remember").addEventListener("change", (e) => { S.form.remember = e.target.checked; updateRunButton(); });
  $("f-plan").addEventListener("click", runPlan);
  $("f-run").addEventListener("click", runJob);
}

async function init() {
  for (const id of ["view-status", "view-provision"]) VIEW_HTML[id] = $(id).innerHTML;
  for (const b of document.querySelectorAll("#views .tab")) b.addEventListener("click", () => setView(b.dataset.view));
  $("btn-settings").addEventListener("click", () => setView(S.view === "settings" ? "status" : "settings"));
  bindViews();
  try { S.saved = await api("/api/saved"); } catch { S.saved = null; }
  await loadInventory();
  setView(S.inv ? "status" : "settings");
  loadJobs();
}

init();
