"use strict";

const $ = (id) => document.getElementById(id);
const S = {
  inv: null, invError: null, product: null, env: null, server: "default", view: "databases",
  status: null, stLoading: false, onlyMissing: false, stSel: new Set(), db: null,
  form: { scope: "service", services: new Set(), instances: new Set(), serverRoles: new Set(), rotate: "", adminUser: "", pwMode: "manual",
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
    throw new Error(typeof d === "string" ? M(d) : d ? JSON.stringify(d) : `HTTP ${res.status}`);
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

const fmtTime = (t) => t ? new Date(t * 1000).toLocaleString(DATES, { dateStyle: "short", timeStyle: "medium" }) : "";
const prodObj = () => S.inv?.products.find((p) => p.name === S.product);
const envObj = () => prodObj()?.envs.find((e) => e.name === S.env);
const serverName = (logical = S.server) => envObj()?.servers[logical || "default"];
const srvObj = (logical = S.server) => S.inv.servers.find((s) => s.name === serverName(logical));
const svc = (role) => prodObj()?.services.find((s) => s.role === role);
const layoutOf = (s) => S.inv.layouts.find((l) => l.name === s.layout) || S.inv.layouts[0];
const srvServices = () => prodObj().services.filter((s) => s.server === S.server);
const instancesOf = (services) => [...new Set(services.flatMap((s) => layoutOf(s).instances || []))];
// expand fills {name} and {name:nodash} placeholders, as the server does.
const expand = (tmpl, vars) => tmpl.replace(/\{([a-z]+)(:nodash)?\}/g, (m, k, nd) => k in vars ? (nd ? vars[k].replaceAll("-", "") : vars[k]) : m);
const dbName = (s, instance) => expand(layoutOf(s).db, { role: s.role, instance: instance || "" });
const sameKey = (a, b) => a && b && a.product === b.product && a.env === b.env && (a.server || "default") === (b.server || "default");
const splitList = (v) => v.split(/[\s,]+/).map((x) => x.trim()).filter(Boolean);
const clone = (v) => JSON.parse(JSON.stringify(v));

// ---- views -------------------------------------------------------------------
const listOn = () => !!D.state?.service_list;
const home = () => listOn() ? "status" : "databases";

// The tabs of the service list are there only when it is on.
function renderNav() {
  $("views").hidden = !listOn();
  if (!listOn() && ["status", "provision", "jobs"].includes(S.view)) setView("databases");
}

async function setView(v) {
  if (S.view === "settings" && v !== "settings" && !(await leaveSettings())) return;
  S.view = v;
  for (const b of document.querySelectorAll("#views .tab")) b.classList.toggle("active", b.dataset.view === v);
  for (const name of ["databases", "status", "provision", "jobs", "settings"]) $("view-" + name).hidden = name !== v;
  $("envs").hidden = $("kv-mode").hidden = v === "databases" || !listOn();
  $("btn-settings").classList.toggle("primary", v === "settings");
  if (v === "settings") { openSettings(); loadSaved(); return; }
  if (v === "databases") { openDatabases(); return; }
  if (!S.inv) { showSetupNeeded(); return; }
  if (v === "status" && !S.status) loadStatus();
  if (v === "jobs") loadJobs();
}

function showSetupNeeded() {
  const msg = S.invError || T("pgp is not set up yet.");
  for (const id of ["view-status", "view-provision"]) {
    if ($(id).hidden) continue;
    $(id).replaceChildren(h("div", { class: "placeholder" },
      h("p", {}, msg), h("button", { class: "btn primary", onclick: () => setView("settings") }, T("Open Settings"))));
  }
}

function pickContext(product, env, server = "default") {
  const changed = product !== S.product || env !== S.env || server !== S.server;
  S.product = product; S.env = env; S.server = server;
  if (!changed) return;
  S.status = null; S.db = null; S.stSel.clear();
  S.form.services.clear(); S.form.instances.clear(); S.form.serverRoles.clear();
  S.plan = { key: null, code: null, running: false };
  renderEnvs(); applyEnvDefaults(); renderForm();
  if (S.view === "status") loadStatus();
}

function renderEnvs() {
  const kids = [];
  const products = S.inv?.products || [];
  if (products.length > 1) {
    kids.push(h("select", { class: "product-pick", title: T("Product"), onchange: (e) => {
      const p = products.find((x) => x.name === e.target.value);
      const env = p.envs.find((x) => x.name === S.env) || p.envs.find((x) => !x.prod) || p.envs[0];
      pickContext(p.name, env?.name || null);
    } }, products.map((p) => h("option", { value: p.name, selected: p.name === S.product ? "" : null }, p.name))));
  } else if (products.length === 1) {
    kids.push(h("strong", { class: "product-name" }, products[0].name));
  }
  for (const e of prodObj()?.envs || []) {
    const srv = S.inv.servers.find((x) => x.name === e.servers.default);
    kids.push(h("button", {
      class: "chip" + (e.name === S.env ? " active" : "") + (e.prod ? " prod" : ""),
      title: `${e.vault || T("no vault")} · ${srv ? srv.admin_host : ""}`,
      onclick: () => pickContext(S.product, e.name),
    }, e.name));
  }
  const env = envObj();
  if (env && Object.keys(env.servers).length > 1) {
    kids.push(h("span", { class: "muted small" }, "server"));
    for (const logical of Object.keys(env.servers).sort((a, b) => (a === "default" ? -1 : b === "default" ? 1 : a.localeCompare(b)))) {
      kids.push(h("button", { class: "chip small" + (logical === S.server ? " active" : ""), title: env.servers[logical],
        onclick: () => pickContext(S.product, S.env, logical) }, logical === "default" ? env.servers[logical] : `${logical} · ${env.servers[logical]}`));
    }
  }
  $("envs").replaceChildren(...kids);
  $("kv-mode").textContent = S.inv ? (S.inv.key_vault ? T("Key Vault on") : T("Key Vault off")) : "";
}

// ---- Status ------------------------------------------------------------------
async function loadStatus(refresh = false) {
  if (S.stLoading || !S.env) return;
  S.stLoading = true;
  $("st-refresh").disabled = true;
  const e = envObj();
  $("st-title").textContent = `${S.product} / ${S.env}` + (S.inv.key_vault ? ` · ${e.vault}` : "");
  $("st-meta").textContent = S.inv.key_vault ? T("Reading Key Vault…") : "";
  try {
    S.status = await api(`/api/status?product=${encodeURIComponent(S.product)}&env=${encodeURIComponent(S.env)}&refresh=${refresh ? 1 : 0}`);
  } catch (err) {
    $("st-meta").textContent = "";
    $("st-rows").replaceChildren(h("tr", {}, h("td", { class: "placeholder" }, T("Could not read: ") + err.message)));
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
  const m = r.kind.match(/^(.*) \((.*)\)$/);
  const label = r.server_role ? T("password") : m ? "+" + m[2] : r.kind.replace(/^CellMigrations$/, "Migrations");
  return h("span", { class: "k " + r.state, title: `${r.name}\n${r.vault || ""}\n${M(r.state)}` }, `${sym} ${label}`);
}

// dbOf returns what Check database found for a role on the row's server.
const dbOf = (r) => S.db && sameKey(S.db, { product: S.product, env: S.env, server: S.db.server }) && S.db.server_name === r.server ? S.db.roles[r.db] : null;

function dbMark(r) {
  const d = dbOf(r);
  if (!d) return null;
  const ok = d.role && (r.server_role || d.database);
  return h("span", { class: "db " + (ok ? "yes" : "no"), title: T`role ${d.role ? T("exists") : T("missing")}` +
    (r.server_role ? "" : T`, database ${d.database ? T("exists") : T("missing")}`) }, ok ? "● db" : "○ db");
}

function rowMissing(rows) {
  if (S.status.key_vault) return rows.filter((r) => r.state !== "present").length;
  const checked = rows.filter((r) => S.db && S.db.product === S.product && S.db.env === S.env && S.db.server_name === r.server);
  return [...new Set(checked.map((r) => r.db))]
    .filter((db) => { const d = S.db.roles[db]; return !d || !d.role; }).length;
}

function renderStatus() {
  if (!S.status || S.status.env !== S.env || S.status.product !== S.product) return;
  const st = S.status;
  $("st-meta").textContent = st.key_vault ? T`read: ${fmtTime(st.fetched)}` : (S.db ? T`database ${S.db.server_name} checked` : "");
  const missingAdmin = (st.admin_secrets || []).filter((a) => !a.exists);
  $("st-admin").hidden = !missingAdmin.length;
  $("st-admin").textContent = missingAdmin.map((a) => T`The admin password secret of ${a.server} is not in ${a.vault}: ${a.name}.`).join(" ")
    + (missingAdmin.length ? T(" Enter the right name on the Provision form or type the password.") : "");
  $("st-refresh").hidden = !st.key_vault;
  $("st-help").textContent = st.key_vault
    ? T("Only Key Vault secret names are read (never values); the database is not touched. ✓ present · ⊘ disabled · ✗ missing. Server roles (monitoring, CDC, …) keep their password in the server's vault. ● db: role and database exist (Check database, for the server picked above).")
    : T("Key Vault is off, so pgp cannot tell which connection strings exist. Check database connects as the admin of the server picked above and shows which roles and databases exist (● db / ○ db); it changes nothing.");
  const instances = instancesOf(prodObj().services);
  $("st-head").replaceChildren(h("tr", {}, h("th", { class: "cb" }), h("th", {}, T("Service")),
    ...instances.map((c) => h("th", {}, c)), h("th", {}, T("Single DB / server role"))));
  const groups = new Map();
  for (const r of st.rows) {
    const key = (r.server_role ? "@" : "") + r.service + "|" + r.server;
    if (!groups.has(key)) groups.set(key, { key, role: r.service, server: r.server, isRole: r.server_role, rows: [] });
    groups.get(key).rows.push(r);
  }
  const multi = Object.keys(envObj().servers).length > 1;
  const rows = [];
  for (const g of groups.values()) {
    const missing = rowMissing(g.rows);
    if (S.onlyMissing && !missing) continue;
    const s = g.isRole ? null : svc(g.role);
    const inst = s ? (layoutOf(s).instances || []) : [];
    const cbox = h("input", { type: "checkbox", checked: S.stSel.has(g.key),
      onchange: (e) => { e.target.checked ? S.stSel.add(g.key) : S.stSel.delete(g.key); $("to-form").disabled = !S.stSel.size; } });
    const tds = instances.map((c) => h("td", {}, inst.includes(c)
      ? h("div", { class: "kinds", title: dbName(s, c) }, g.rows.filter((r) => r.instance === c).map(chip), dbMark(g.rows.find((r) => r.instance === c) || {}))
      : h("span", { class: "muted" }, "—")));
    rows.push(h("tr", {},
      h("td", { class: "cb" }, cbox),
      h("td", {}, h("span", { class: "name" }, g.role), " ",
        g.isRole ? h("span", { class: "badge" }, T`server role · ${g.rows[0].db}`) : null,
        s && s.layout !== "single" ? h("span", { class: "badge cell" }, s.layout) : null, " ",
        s && s.kv_scope !== s.role.replaceAll("_", "-") ? h("span", { class: "muted small mono" }, s.kv_scope) : null,
        multi || g.isRole ? h("span", { class: "muted small mono" }, ` ${g.server}`) : null,
        missing ? h("span", { class: "badge err" }, T` ${missing} missing`) : null),
      ...tds,
      h("td", {}, inst.length ? h("span", { class: "muted" }, "—") : h("div", { class: "kinds" }, g.rows.map(chip), dbMark(g.rows[0])))));
  }
  $("st-rows").replaceChildren(...(rows.length ? rows : [h("tr", {}, h("td", { class: "placeholder", colspan: instances.length + 3 }, T("Nothing missing.")))]));
  $("to-form").disabled = !S.stSel.size;
}

function statusToForm() {
  const groups = [...S.stSel].map((k) => ({ isRole: k.startsWith("@"), role: k.replace(/^@/, "").split("|")[0], server: k.split("|")[1] }));
  const env = envObj();
  const logicalOf = (server) => Object.keys(env.servers).find((l) => env.servers[l] === server) || "default";
  const roles = groups.filter((g) => g.isRole), services = groups.filter((g) => !g.isRole);
  const first = services[0] || roles[0];
  const logical = first.isRole ? logicalOf(first.server) : (svc(first.role)?.server || "default");
  const onServer = services.filter((g) => (svc(g.role)?.server || "default") === logical).map((g) => g.role);
  if (onServer.length < services.length) toast(T("Only services on one server go into one run: the others are left out."));
  const instances = new Set();
  for (const r of S.status.rows) {
    if (!onServer.includes(r.service) || !r.instance || r.server_role) continue;
    const missingKV = S.status.key_vault && r.state !== "present";
    const d = dbOf(r);
    if (missingKV || (d && !d.role)) instances.add(r.instance);
  }
  const all = instancesOf(onServer.map(svc));
  const allInst = instances.size === 0 || instances.size === all.length;
  if (logical !== S.server) { S.server = logical; renderEnvs(); applyEnvDefaults(); }
  const srv = srvObj();
  const serverRoles = roles.filter((g) => g.server === srv.name).map((g) => g.role);
  fillForm({ scope: onServer.length ? "service" : "infra", services: onServer, instances: allInst ? [] : [...instances],
    server_roles: onServer.length ? [] : serverRoles, rotate: [] });
  if (roles.length && onServer.length) toast(T("Run the infra scope separately for the server roles."));
}

async function checkDatabase() {
  const srv = srvObj();
  const p = params();
  let password = "";
  if (p.admin_mode === "manual") {
    const r = await askPassword(T`Admin password for ${p.admin_user || srv.admin_user}@${srv.admin_host}`);
    if (r === null) return;
    password = r.password;
    p.remember = r.remember;
  }
  if (!(await ensureUnlocked(p))) return;
  $("st-db").disabled = true;
  try {
    S.db = await api("/api/db-status", { body: { ...p, password } });
    S.db.server_name = srv.name;
    toast(T`Database ${srv.name} checked.`);
    for (const n of S.db.notes || []) toast(M(n), n.startsWith("WARNING"));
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
    return [h("h3", {}, title), h("div", { class: "muted small" }, T("Used for this check only, unless you tick Remember.")), input,
      remember ? h("label", { class: "check" }, remember, T("Remember on this computer (saved once it logs in)")) : null,
      h("div", { class: "row" }, h("div", { class: "spacer" }), h("button", { class: "btn", onclick: () => close(null) }, T("Cancel")),
        h("button", { class: "btn primary", onclick: done }, T("Check")))];
  });
}

// ---- saved admin passwords ----------------------------------------------------------
async function loadSaved() {
  try { S.saved = await api("/api/saved"); } catch { S.saved = null; }
  renderForm();
  if (S.view === "settings") renderSaved();
}

const savedKey = (p) => {
  const srv = srvObj();
  return `${S.env}/${p.admin_user || srv.admin_user}@${srv.admin_host}:${srv.admin_port}`;
};
const savedEntry = (p) => S.saved?.entries.find((x) => x.key === savedKey(p));
const storeName = () => S.saved?.store === "file" ? T("the encrypted file") : T("the OS keychain");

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
    const a = h("input", { type: "password", autocomplete: "off", placeholder: T("master password") });
    const b = create ? h("input", { type: "password", autocomplete: "off", placeholder: T("the same again") }) : null;
    const msg = h("div", { class: "muted small" });
    const done = () => {
      if (!a.value) return;
      if (create && a.value.length < 8) { msg.textContent = T("At least 8 characters."); return; }
      if (create && a.value !== b.value) { msg.textContent = T("The two do not match."); return; }
      close(a.value);
    };
    for (const i of [a, b].filter(Boolean)) i.addEventListener("keydown", (ev) => { if (ev.key === "Enter") done(); });
    setTimeout(() => a.focus(), 0);
    return [h("h3", {}, create ? T("Choose a master password") : T("Unlock saved passwords")),
      h("div", { class: "muted small" }, create
        ? T("Saved admin passwords go to a file encrypted with this master password (no OS keychain is used). pgp keeps the key in memory only and forgets it after ")
          + T`${S.saved.idle_minutes} minutes without use. It cannot be recovered; if you forget it, delete all saved passwords and save them again.`
        : T`The saved admin passwords are in ${S.saved.file}, encrypted with your master password. It stays unlocked until ${S.saved.idle_minutes} minutes without use.`),
      a, b, msg,
      h("div", { class: "row" }, h("div", { class: "spacer" }), h("button", { class: "btn", onclick: () => close(null) }, T("Cancel")),
        h("button", { class: "btn primary", onclick: done }, create ? T("Create") : T("Unlock")))];
  });
  if (master === null) return false;
  try {
    S.saved = await api("/api/saved/unlock", { body: { master } });
    toast(T("Saved passwords unlocked."));
    renderForm();
    if (S.view === "settings") renderSaved();
    return true;
  } catch (err) { toast(err.message, true); return false; }
}

function renderSaved() {
  const box = $("saved-section");
  if (!box) return;
  const st = S.saved;
  const head = h("h3", {}, T("Saved admin passwords"));
  if (!st) { fill(box, head, h("p", { class: "muted" }, T("Saved passwords are not available."))); return; }
  const del = async (q, what) => {
    const ok = await modal((close) => [h("h3", {}, T`Delete ${what}?`),
      h("div", {}, st.store === "file" && q === "all=1" ? T`The encrypted file ${st.file} is deleted, with every password in it.` : T`It is removed from ${storeName()}.`),
      h("div", { class: "row" }, h("div", { class: "spacer" }), h("button", { class: "btn", onclick: () => close(false) }, T("Cancel")),
        h("button", { class: "btn danger", onclick: () => close(true) }, T("Delete")))]);
    if (!ok) return;
    if (st.store === "file" && st.locked && q !== "all=1" && !(await unlockSaved())) return;
    try { S.saved = await api("/api/saved?" + q, { method: "DELETE" }); toast(T`Deleted ${what}.`); }
    catch (err) { toast(err.message, true); }
    renderSaved(); renderForm();
  };
  const where = st.store === "file"
    ? [T("An encrypted file, opened with your master password: "), h("code", {}, st.file), st.file_exists ? (st.locked ? T(" · locked") : T(" · unlocked")) : T(" · not created yet")]
    : [T("The OS keychain (macOS Keychain, or GNOME Keyring / KWallet on Linux), service "), h("code", {}, "palamar-pgp"), "."];
  fill(box, head,
    h("p", { class: "muted" }, T("Tick Remember when you type an admin password and it is saved here once it logs in; then pick Saved as the admin password source. "),
      T("pgp reads it on the server side only: it never comes back to this page. Key Vault stays the recommended source.")),
    st.note ? h("div", { class: "note" }, M(st.note)) : null,
    st.error ? h("div", { class: "note err" }, M(st.error)) : null,
    h("div", { class: "muted small" }, ...where),
    st.entries.length
      ? h("table", { class: "svc-table" }, h("thead", {}, h("tr", {}, h("th", {}, T("environment")), h("th", {}, "admin"), h("th", {}, T("server")), h("th", {}, T("saved")), h("th"))),
          h("tbody", {}, st.entries.map((x) => h("tr", {}, h("td", {}, x.env), h("td", { class: "mono" }, x.user), h("td", { class: "mono" }, `${x.host}:${x.port}`),
            h("td", { class: "muted small" }, new Date(x.saved).toLocaleString(DATES)),
            h("td", {}, h("button", { class: "btn ghost sm", onclick: () => del("key=" + encodeURIComponent(x.key), T`the password of ${x.key}`) }, T("Delete")))))))
      : h("p", { class: "muted small" }, T("Nothing saved.")),
    h("div", { class: "row" },
      st.store === "file" && st.file_exists ? (st.locked
        ? h("button", { class: "btn sm", onclick: unlockSaved }, T("Unlock"))
        : h("button", { class: "btn sm", onclick: async () => { S.saved = await api("/api/saved/lock", { body: {} }); renderSaved(); renderForm(); } }, T("Lock now"))) : null,
      st.entries.length || st.file_exists ? h("button", { class: "btn sm danger", onclick: () => del("all=1", T("all saved passwords")) }, T("Delete all")) : null));
}

// ---- Provision form -----------------------------------------------------------
function applyEnvDefaults() {
  const e = envObj();
  if (!e) return;
  const srv = srvObj();
  $("f-admin-user").placeholder = T`default: ${srv.admin_user}`;
  S.form.adminSecret = srv.admin_secret;
  $("f-admin-secret").value = srv.admin_secret;
  $("f-admin-secret").title = T`In ${srv.vault || e.vault}`;
  if (!S.inv.key_vault && S.form.pwMode === "vault") S.form.pwMode = "manual";
  $("f-local-help").textContent = srv.admin_password_env
    ? T`Local: the password comes from $${srv.admin_password_env} in the environment pgp runs in.`
    : T("Local: PGPASSWORD in the environment pgp runs in, or ~/.pgpass.");
}

function pickedServices() {
  if (S.form.scope === "all") return srvServices();
  if (S.form.scope === "infra") return [];
  return srvServices().filter((s) => S.form.services.has(s.role));
}

function params() {
  const f = S.form;
  const inst = instancesOf(pickedServices());
  const roles = S.inv && envObj() ? srvObj().roles.map((r) => r.name) : [];
  return {
    product: S.product, env: S.env, server: S.server, scope: f.scope,
    services: f.scope === "service" ? srvServices().map((s) => s.role).filter((r) => f.services.has(r)) : [],
    instances: inst.filter((c) => f.instances.has(c)),
    server_roles: f.scope === "service" ? [] : roles.filter((r) => f.serverRoles.has(r)),
    rotate: splitList(f.rotate), admin_user: f.adminUser.trim(), admin_mode: f.pwMode,
    admin_secret: f.pwMode === "vault" ? f.adminSecret.trim() : "",
    remember: f.pwMode === "manual" && f.remember && !!S.saved,
  };
}

function renderForm() {
  if (!S.inv || !envObj()) return;
  const f = S.form;
  const srv = srvObj();
  for (const b of $("f-scope").children) b.classList.toggle("active", b.dataset.v === f.scope);
  for (const b of $("f-pw-mode").children) {
    b.classList.toggle("active", b.dataset.v === f.pwMode);
    b.hidden = (b.dataset.v === "vault" && !S.inv.key_vault) || (b.dataset.v === "saved" && !S.saved);
  }
  const roleNames = srv.roles.map((r) => `${r.name} (${r.role})`).join(", ") || T("none");
  $("f-scope-help").textContent = {
    service: T`Only the picked services, on ${srv.name}. The server roles that cover their databases must already exist there.`,
    infra: T`Only the server roles of ${srv.name}: ${roleNames}.`,
    all: T`The server roles of ${srv.name} first (${roleNames}), then every service of ${S.product} on it.`,
  }[f.scope];
  $("f-services-wrap").hidden = f.scope !== "service";
  const q = f.q.toLowerCase();
  const list = srvServices();
  $("f-services").replaceChildren(...list
    .filter((s) => !q || s.role.includes(q) || s.kv_scope.includes(q))
    .map((s) => h("label", {},
      h("input", { type: "checkbox", checked: f.services.has(s.role),
        onchange: (e) => { e.target.checked ? f.services.add(s.role) : f.services.delete(s.role); renderForm(); } }),
      h("span", { class: "name" }, s.role),
      s.kv_scope !== s.role.replaceAll("_", "-") ? h("span", { class: "scope" }, s.kv_scope) : null,
      s.layout !== "single" ? h("span", { class: "badge cell" }, `${s.layout} · ${(layoutOf(s).instances || []).length}`) : null,
      s.extra_scopes.length ? h("span", { class: "scope" }, "+" + s.extra_scopes.join(", ")) : null)));
  if (!list.length) $("f-services").replaceChildren(h("div", { class: "muted small" }, T`No services of ${S.product} on this server: add them in Settings.`));
  $("f-svc-count").textContent = f.services.size ? T`${f.services.size} picked` : "";
  const inst = instancesOf(pickedServices());
  $("f-cells-wrap").hidden = !inst.length;
  $("f-cells").replaceChildren(...inst.map((c) => h("label", { class: "check" },
    h("input", { type: "checkbox", checked: f.instances.has(c),
      onchange: (e) => { e.target.checked ? f.instances.add(c) : f.instances.delete(c); renderForm(); } }), c)));
  $("f-roles-wrap").hidden = f.scope === "service" || !srv.roles.length;
  $("f-roles").replaceChildren(...srv.roles.map((r) => h("label", { class: "check", title: r.secret_name },
    h("input", { type: "checkbox", checked: f.serverRoles.has(r.name),
      onchange: (e) => { e.target.checked ? f.serverRoles.add(r.name) : f.serverRoles.delete(r.name); renderForm(); } }),
    `${r.name} · ${r.role}`)));
  $("f-rotate").value = f.rotate;
  $("f-admin-user").value = f.adminUser;
  $("f-admin-secret").hidden = f.pwMode !== "vault";
  $("f-password").hidden = f.pwMode !== "manual";
  $("f-local-help").hidden = f.pwMode !== "local";
  $("f-remember-wrap").hidden = f.pwMode !== "manual" || !S.saved;
  $("f-remember").checked = f.remember;
  const help = $("f-saved-help");
  help.hidden = f.pwMode !== "saved" || !S.saved;
  if (!help.hidden) {
    const p = params(), x = savedEntry(p);
    help.textContent = x
      ? T`Saved in ${storeName()} as ${x.key} (${new Date(x.saved).toLocaleDateString(DATES)}).${S.saved.store === "file" && S.saved.locked ? T(" Locked: you are asked for the master password.") : ""}`
      : T`Nothing is saved for ${savedKey(p)}. Type it once with Remember ticked.`;
  }
  updateRunButton();
}

function updateRunButton() {
  const e = envObj();
  const ok = S.plan.code === 0 && S.plan.key === JSON.stringify(params());
  $("f-run").disabled = !ok || S.plan.running;
  $("f-run").classList.toggle("danger", ok && !!e?.prod);
  $("f-run").classList.toggle("primary", !(ok && e?.prod));
  $("f-hint").textContent = S.plan.key && !ok && S.plan.code === 0 ? T("The selection changed; get a new plan.") : "";
}

function fillForm(p) {
  if (p.product && p.env && (p.product !== S.product || p.env !== S.env || (p.server || "default") !== S.server)) {
    S.product = p.product; S.env = p.env; S.server = p.server || "default";
    S.status = null; S.db = null; S.stSel.clear();
    renderEnvs(); applyEnvDefaults();
  }
  S.form.scope = p.scope;
  S.form.services = new Set(p.services || []);
  S.form.instances = new Set(p.instances || []);
  S.form.serverRoles = new Set(p.server_roles || []);
  S.form.rotate = (p.rotate || []).join(",");
  if (p.admin_user !== undefined) S.form.adminUser = p.admin_user;
  if (p.admin_mode) S.form.pwMode = p.admin_mode;
  if (p.admin_secret) { S.form.adminSecret = p.admin_secret; $("f-admin-secret").value = p.admin_secret; }
  S.plan = { key: null, code: null, running: false };
  $("plan-out").textContent = T("The form was filled in. Press Plan.");
  $("plan-cmd").textContent = "";
  renderForm();
  setView("provision");
}

// The plan is "label:   value" lines; both sides are translated, the columns stay.
function planLines(text) {
  return text.split("\n").map((line) => {
    const m = line.match(/^(\S[^:]*):( +)(.*)$/);
    if (LANG === "en" || !m || (m[1] + ":" + m[2]).length < 23) return M(line);
    return `${M(m[1])}:`.padEnd(m[1].length + m[2].length) + " " + M(m[3]);
  });
}

async function runPlan() {
  const p = params();
  S.plan.running = true;
  $("f-plan").disabled = true;
  updateRunButton();
  $("plan-out").textContent = T("Planning…");
  try {
    const res = await api("/api/plan", { body: p });
    S.plan = { key: JSON.stringify(p), code: res.code, running: false };
    $("plan-cmd").textContent = res.command;
    $("plan-out").replaceChildren(...colorize(planLines(res.output || "")));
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
  const typed = !!D.state?.error || (e.prod && D.state?.protected !== false);
  const password = $("f-password").value;
  if (p.admin_mode === "manual" && !password) { toast(T("Type the admin password."), true); return; }
  if (p.admin_mode === "saved" && S.saved && !savedEntry(p)) { toast(T`Nothing is saved for ${savedKey(p)}.`, true); return; }
  if (!(await ensureUnlocked(p))) return;
  const confirm = await modal((close) => {
    const input = typed ? h("input", { type: "text", placeholder: e.name, autocomplete: "off" }) : null;
    const go = h("button", { class: "btn " + (e.prod ? "danger" : "primary"), disabled: typed,
      onclick: () => close(typed ? input.value : "yes") }, T("Run"));
    if (input) {
      input.addEventListener("input", () => { go.disabled = input.value !== e.name; });
      input.addEventListener("keydown", (ev) => { if (ev.key === "Enter" && !go.disabled) go.click(); });
    }
    setTimeout(() => (input || go).focus(), 0);
    return [
      h("h3", {}, T("Run the provisioning?")),
      e.prod ? h("div", { class: "prod-banner" }, "PRODUCTION") : null,
      h("div", {}, T`${S.product} / ${e.name}${S.inv.key_vault ? ` · vault ${e.vault}` : ""} · server ${srvObj().name} (${srvObj().admin_host})`),
      h("div", { class: "muted small" }, T("Roles, databases and "), S.inv.key_vault ? T("Key Vault secrets") : T("connection strings (shown once afterwards)"),
        T(" are created or updated as the plan says. "), p.rotate.length ? T`New passwords for: ${p.rotate.join(", ")}.` : T("Existing passwords are kept.")),
      input ? h("div", {}, T`Type the environment name to confirm (${e.name}):`) : null, input,
      h("div", { class: "row" }, h("div", { class: "spacer" }), h("button", { class: "btn", onclick: () => close(null) }, T("Cancel")), go),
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
    toast(T("The run started."));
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

const STATUS_TEXT = { running: T("running"), ok: T("done"), failed: T("failed"), stopped: T("stopped") };
const STATUS_CLS = { running: "", ok: "ok", failed: "err", stopped: "warn" };

function renderJobList() {
  if (!S.jobs.length) { $("job-list").replaceChildren(h("div", { class: "placeholder" }, T("No runs yet."))); return; }
  $("job-list").replaceChildren(...S.jobs.map((j) => h("div", {
    class: "job-item" + (j.id === S.jobId ? " active" : "") + (j.prod ? " prod" : ""), onclick: () => openJob(j.id) },
    h("div", {}, h("strong", {}, `${j.product}/${j.env}`), j.server && j.server !== "default" ? h("span", { class: "muted small" }, ` · ${j.server}`) : null,
      " ", h("span", { class: "badge " + STATUS_CLS[j.status] }, STATUS_TEXT[j.status] || j.status),
      j.credentials ? h("span", { class: "badge warn" }, ` 🔑 ${j.credentials}`) : null),
    h("div", { class: "small" }, j.scope === "service" ? j.services.join(", ") : j.scope + (j.server_roles.length ? ` (${j.server_roles.join(",")})` : ""),
      j.instances.length ? ` · ${j.instances.join(",")}` : ""),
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
  else if (wasRunning) { loadJobs(); toast(T`The run ended: ${STATUS_TEXT[job.status]}`, job.status !== "ok"); }
}

// serverRoleOf is the name of the server role whose PostgreSQL role a step made, on the run's server.
function serverRoleOf(j, role) {
  const p = S.inv.products.find((x) => x.name === j.product);
  const e = p?.envs.find((x) => x.name === j.env);
  const srv = e && S.inv.servers.find((x) => x.name === e.servers[j.server || "default"]);
  return srv?.roles.find((r) => r.role === role)?.name || role;
}

function stepTarget(j, st) {
  if (st.kind === "server_role") return { scope: "infra", services: [], instances: [], server_roles: [serverRoleOf(j, st.name)] };
  const [role, inst] = st.name.split("@");
  return { scope: "service", services: [role], instances: inst ? [inst] : [], server_roles: [] };
}

function credentialsBox(j) {
  if (!j.credentials && !j.credentials_cleared) return null;
  if (j.credentials_cleared && !j.credentials) return h("div", { class: "note info" }, T("The generated credentials of this run were cleared."));
  const box = h("div", { class: "creds" });
  const show = async () => {
    try { S.creds = (await api(`/api/jobs/${j.id}/credentials`)).credentials; } catch (e) { toast(e.message, true); return; }
    renderCreds();
  };
  const clear = async () => {
    try { await api(`/api/jobs/${j.id}/credentials`, { method: "DELETE" }); S.creds = null; toast(T("Credentials cleared.")); pollJob(); }
    catch (e) { toast(e.message, true); }
  };
  const renderCreds = () => {
    fill(box,
      h("div", { class: "row" }, h("strong", {}, T`🔑 ${j.credentials} generated value${j.credentials === 1 ? "" : "s"}`),
        h("span", { class: "muted small" }, T("Not stored anywhere: copy them where they belong (e.g. your secret store). They are cleared 15 minutes after the run, or now:")),
        h("div", { class: "spacer" }),
        S.creds ? h("button", { class: "btn sm", onclick: () => { S.creds = null; renderCreds(); } }, T("Hide")) : h("button", { class: "btn sm", onclick: show }, T("Show")),
        h("button", { class: "btn sm danger", onclick: clear }, T("Clear"))),
      ...(S.creds || []).map((c) => h("div", { class: "cred" },
        h("span", { class: "name", title: c.role }, c.name),
        h("span", { class: "v" }, c.value),
        h("button", { class: "btn sm", onclick: () => navigator.clipboard.writeText(c.value).then(() => toast(T("Copied.")), () => toast(T("Copy failed."), true)) }, T("Copy")))));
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
      j.exit_code !== null ? T` · exit ${j.exit_code}` : ""),
    h("div", { class: "spacer" }),
    j.status === "running" ? h("button", { class: "btn danger", disabled: j.stop_requested,
      title: T("The running step finishes; the rest do not start"), onclick: stopJob }, j.stop_requested ? T("Stopping…") : T("Stop")) : null,
    j.status !== "running" && remaining.length ? h("button", { class: "btn", onclick: () => rerun(remaining) },
      T`Fill the form with the ${remaining.length} unfinished step${remaining.length === 1 ? "" : "s"}`) : null,
    j.status !== "running" ? h("button", { class: "btn", onclick: () => fillForm(j.params) }, T("Fill the form with this selection")) : null);
  if (j.status !== "running" || !$("jd-creds").childElementCount) $("jd-creds").replaceChildren(credentialsBox(j) || "");
  $("jd-steps").replaceChildren(...j.steps.map((s) => h("span", { class: "step " + s.status, title: M(s.error) || STATUS_TEXT[s.status] || s.status }, s.name)));
  $("jd-errors").replaceChildren(...j.steps.filter((s) => s.status === "error").map((s) => {
    const t = stepTarget(j, s);
    return h("div", { class: "error-row" },
      h("span", { class: "name" }, s.name), h("span", { class: "msg" }, M(s.error)),
      s.rotate && j.status !== "running" ? h("button", { class: "btn sm", title: T`Rotate ${s.rotate}: a new password is set in the database and stored; clients using the old one must be restarted`,
        onclick: () => fillForm({ ...j.params, ...t, rotate: [s.rotate] }) },
        T("Fill the form, rotating the password")) : null);
  }));
}

function rerun(steps) {
  const j = S.job;
  const roleSteps = steps.filter((s) => s.kind === "server_role");
  const names = steps.filter((s) => s.kind !== "server_role").map((s) => s.name);
  const services = [...new Set(names.map((n) => n.split("@")[0]))];
  const instances = new Set(names.filter((n) => n.includes("@")).map((n) => n.split("@")[1]));
  if (!services.length) {
    fillForm({ ...j.params, scope: "infra", services: [], instances: [], server_roles: roleSteps.map((s) => serverRoleOf(j, s.name)), rotate: [] });
    return;
  }
  const all = j.params.instances.length ? j.params.instances : [...instances];
  const allInst = instances.size === 0 || instances.size === all.length && !j.params.instances.length;
  // Rotation carries over for the services run again (orders, or one instance's orders_pool01).
  const rotate = j.params.rotate.filter((r) => services.some((sv) => r === sv || r.startsWith(sv + "_")));
  fillForm({ ...j.params, scope: "service", services, instances: allInst ? [] : [...instances], server_roles: [], rotate });
  if (roleSteps.length) toast(T("Run the infra scope separately for the server roles."));
  if (!allInst) toast(T("The instance filter applies to every picked service; finished instances are only checked again (nothing changes)."));
}

async function stopJob() {
  try { await api(`/api/jobs/${S.jobId}/stop`, { method: "POST" }); toast(T("It stops when the running step is done.")); pollJob(); }
  catch (e) { toast(e.message, true); }
}

// ---- Settings -----------------------------------------------------------------------
const settingsDirty = () => !!S.set && JSON.stringify(S.set.draft) !== JSON.stringify(S.set.saved);
const SRV_FIELDS = [
  ["admin_host", T("Admin host (direct, not a pooler)"), "pg-shop-test.example.internal", "wide"],
  ["admin_port", T("Admin port"), "5432", "short"],
  ["admin_user", T("Admin user"), "pgadmin", ""],
  ["admin_secret", T("Admin password secret (Key Vault name)"), "platform--postgresql--<server>--admin--Password", "wide"],
  ["admin_password_env", T("…or local env var"), "SHOP_TEST_PGPASSWORD", ""],
  ["app_host", T("App host (in connection strings)"), "shop-test-pooler.db.svc.cluster.local", "wide"],
  ["app_port", T("App port"), "6432", "short"],
  ["migration_host", T("Migration host (default admin host)"), "", "wide"],
  ["migration_port", T("Migration port"), "", "short"],
];
const PORTS = new Set(["admin_port", "app_port", "migration_port"]);
const SERVER_GRANTS = ["pg_monitor", "pg_read_all_stats", "pg_read_all_settings", "pg_read_all_data", "pg_stat_scan_tables"];
const ROLE_ATTRS = ["replication"];
const DB_PRIVS = ["connect", "usage_schema", "select_tables", "select_sequences"];
const SECRET_HOSTS = ["app", "migration"];
const SECRET_FORMATS = ["npgsql", "npgsql-pool"];

function normalizeDraft(c) {
  c.servers = c.servers || []; c.server_roles = c.server_roles || []; c.layouts = c.layouts || []; c.products = c.products || [];
  for (const s of c.servers) {
    s.roles = s.roles || [];
    for (const r of s.roles) { r.secret = r.secret || ""; r.dbText = r.databases ? r.databases.join(", ") : ""; }
  }
  for (const r of c.server_roles) {
    r.server_grants = r.server_grants || []; r.attributes = r.attributes || []; r.databases = r.databases || [];
    r.db_privileges = r.db_privileges || []; r.settings = r.settings || {};
  }
  for (const l of c.layouts) { l.instances = l.instances || []; l.secrets = l.secrets || []; }
  for (const p of c.products) {
    p.environments = p.environments || [];
    for (const e of p.environments) e.postgres_servers = e.postgres_servers || {};
    p.pgp = p.pgp || { role_prefix: "", services: [] };
    p.pgp.services = p.pgp.services || [];
    for (const s of p.pgp.services) s.extra_scopes = s.extra_scopes || [];
  }
  return c;
}

// checks is a row of checkboxes over an allowlist, kept in arr.
function checks(arr, options, changed) {
  return h("div", { class: "row" }, options.map((o) => h("label", { class: "check" },
    h("input", { type: "checkbox", checked: arr.includes(o), onchange: (e) => {
      const i = arr.indexOf(o);
      if (e.target.checked && i < 0) arr.push(o); else if (!e.target.checked && i >= 0) arr.splice(i, 1);
      changed();
    } }), o)));
}

function select(value, options, onchange, empty) {
  return h("select", { onchange: (e) => onchange(e.target.value) },
    empty !== undefined ? h("option", { value: "", selected: value ? null : "" }, empty) : null,
    options.map((o) => h("option", { value: o, selected: o === value ? "" : null }, o)));
}

function renderSettings() {
  const st = S.set, d = st.draft;
  const view = $("view-settings");
  const list = d.service_list ?? listOn(); // what only the service list uses stays out of the way without it
  const rerender = () => renderSettings();
  const save = h("button", { class: "btn primary", onclick: saveSettings }, T("Save"));
  const discard = h("button", { class: "btn", onclick: () => { st.draft = clone(st.saved); rerender(); } }, T("Discard changes"));
  const changed = () => { save.disabled = !settingsDirty(); discard.disabled = !settingsDirty(); };
  const text = (obj, key, placeholder, cls = "", num = false) => h("input", { type: "text", class: cls, value: num && !obj[key] ? "" : (obj[key] ?? ""), placeholder,
    oninput: (e) => { const v = e.target.value.trim(); if (num) obj[key] = v === "" ? 0 : Number(v) || v; else obj[key] = v; changed(); } });
  const words = (obj, key, placeholder, cls = "wide") => h("input", { type: "text", class: cls, value: (obj[key] || []).join(", "), placeholder,
    oninput: (e) => { obj[key] = splitList(e.target.value); changed(); } });
  const remove = (arr, i) => h("button", { class: "btn ghost sm", onclick: () => { arr.splice(i, 1); rerender(); } }, T("Remove"));
  const serverNames = d.servers.map((s) => s.name).filter(Boolean);
  const roleNames = d.server_roles.map((r) => r.name).filter(Boolean);
  const layoutNames = ["single", ...d.layouts.map((l) => l.name).filter(Boolean)];

  const legacy = st.legacy?.found ? h("div", { class: "note" },
    h("p", {}, T("Settings from the earlier tools (ops-portal / opskit) were found. Importing replaces what is on this page; nothing is written until you save.")),
    h("div", { class: "muted small mono" }, st.legacy.path),
    h("button", { class: "btn" + (st.exists ? "" : " primary"), onclick: importLegacy }, T("Import earlier settings"))) : null;

  // ---- servers
  const roleRef = (srv, r, i) => h("div", { class: "set-row" },
    h("label", {}, T("Server role"), select(r.name, roleNames, (v) => { r.name = v; changed(); }, T("pick…"))),
    h("label", {}, T("Secret (default: the role's template)"), text(r, "secret", "", "wide")),
    h("label", {}, T("Databases (default: the role's)"), h("input", { type: "text", class: "wide", value: r.dbText, placeholder: T("*, or service roles"),
      oninput: (e) => { r.dbText = e.target.value; changed(); } })),
    remove(srv.roles, i));
  const serverCard = (srv, i) => h("div", { class: "set-card" },
    h("div", { class: "set-row" },
      h("label", {}, T("Server"), text(srv, "name", "shop-test")),
      h("label", {}, T("Vault (admin and server-role passwords; default: the env's)"), text(srv, "vault", "kv-platform-test-01", "wide")),
      h("div", { class: "spacer" }), remove(d.servers, i)),
    h("div", { class: "set-row" }, SRV_FIELDS.map(([k, label, ph, cls]) => h("label", {}, label, text(srv, k, ph, cls, PORTS.has(k))))),
    h("div", { class: "muted small" }, T("Server roles on this server")),
    srv.roles.map((r, j) => roleRef(srv, r, j)),
    h("button", { class: "btn sm", disabled: !roleNames.length, onclick: () => { srv.roles.push({ name: roleNames[0], secret: "", dbText: "" }); rerender(); } }, T("+ Server role")));

  // ---- server roles
  const settingsText = (r) => Object.entries(r.settings).map(([k, v]) => `${k}=${v}`).join("\n");
  const roleCard = (r, i) => h("div", { class: "set-card" },
    h("div", { class: "set-row" },
      h("label", {}, T("Name"), text(r, "name", "monitoring")),
      h("label", {}, T("PostgreSQL role"), text(r, "role", "otel_reader")),
      h("label", {}, "Secret ({server}, {role})", text(r, "secret", "platform--{role}--{server}--password", "wide")),
      h("div", { class: "spacer" }), remove(d.server_roles, i)),
    h("div", { class: "set-row" },
      h("label", {}, T("Server grants"), checks(r.server_grants, SERVER_GRANTS, changed)),
      h("label", {}, T("Attributes"), checks(r.attributes, ROLE_ATTRS, changed))),
    h("div", { class: "set-row" },
      h("label", {}, T("Databases (* = every database on the server)"), words(r, "databases", "*")),
      h("label", {}, T("Privileges in them"), checks(r.db_privileges, DB_PRIVS, changed))),
    h("div", { class: "set-row" }, h("label", {}, T("Settings (name=value per line)"), h("textarea", { rows: 2, spellcheck: "false",
      oninput: (e) => {
        r.settings = {};
        for (const line of e.target.value.split("\n")) { const m = line.match(/^\s*([^=\s]+)\s*=\s*(.*?)\s*$/); if (m) r.settings[m[1]] = m[2]; }
        changed();
      } }, settingsText(r)))));

  // ---- layouts
  const secretRow = (l, s, i) => h("tr", {},
    h("td", {}, text(s, "key", "Cells--{instance}", "wide")),
    h("td", {}, select(s.host || "app", SECRET_HOSTS, (v) => { s.host = v; changed(); })),
    h("td", {}, select(s.format || "npgsql", SECRET_FORMATS, (v) => { s.format = v; changed(); })),
    h("td", {}, h("input", { type: "radio", name: `primary-${l.name}-${d.layouts.indexOf(l)}`, checked: s.primary,
      onchange: () => { l.secrets.forEach((x) => { x.primary = x === s; }); changed(); } })),
    h("td", {}, h("button", { class: "btn ghost sm", onclick: () => { l.secrets.splice(i, 1); rerender(); } }, "✕")));
  const layoutCard = (l, i) => h("div", { class: "set-card" },
    h("div", { class: "set-row" },
      h("label", {}, "Layout", text(l, "name", "cells")),
      h("label", {}, T("Database ({role}, {instance}, {instance:nodash})"), text(l, "db", "{role}_{instance:nodash}", "wide")),
      h("div", { class: "spacer" }), remove(d.layouts, i)),
    h("div", { class: "set-row" }, h("label", {}, T("Instances (one per line)"), h("textarea", { rows: 3, spellcheck: "false",
      oninput: (e) => { l.instances = splitList(e.target.value); changed(); } }, l.instances.join("\n")))),
    h("table", { class: "svc-table" }, h("thead", {}, h("tr", {}, h("th", {}, T("secret key ({instance})")), h("th", {}, "host"), h("th", {}, "format"), h("th", {}, T("primary")), h("th"))),
      h("tbody", {}, l.secrets.map((s, j) => secretRow(l, s, j)))),
    h("button", { class: "btn sm", onclick: () => { l.secrets.push({ key: "", host: "app", format: "npgsql", primary: !l.secrets.length }); rerender(); } }, "+ Secret"));

  // ---- products
  const envRow = (p, e) => {
    const extra = Object.entries(e.postgres_servers).map(([k, v]) => `${k}=${v}`).join(", ");
    return h("tr", {},
      h("td", {}, h("strong", {}, e.name), e.prod ? h("span", { class: "badge err" }, " prod") : null),
      h("td", {}, text(e, "vault", "kv-shop-test-01")),
      h("td", {}, h("input", { type: "checkbox", checked: e.prod, onchange: (ev) => { e.prod = ev.target.checked; changed(); } })),
      h("td", {}, select(e.postgres, serverNames, (v) => { e.postgres = v; changed(); }, T("— none —"))),
      h("td", {}, h("input", { type: "text", value: extra, placeholder: "reports=shared-test",
        oninput: (ev) => {
          e.postgres_servers = {};
          for (const kv of splitList(ev.target.value)) { const [k, v] = kv.split("="); if (k && v) e.postgres_servers[k.trim()] = v.trim(); }
          changed();
        } })),
      h("td", {}, h("button", { class: "btn ghost sm", onclick: () => { p.environments.splice(p.environments.indexOf(e), 1); rerender(); } }, "✕")));
  };
  const svcRow = (p, s, i) => h("tr", {},
    h("td", {}, text(s, "role", "orders")),
    h("td", {}, text(s, "kv_scope", s.role ? s.role.replaceAll("_", "-") : "")),
    h("td", {}, select(s.layout || "single", layoutNames, (v) => { s.layout = v === "single" ? "" : v; changed(); })),
    h("td", {}, text(s, "server", "default", "short")),
    h("td", {}, words(s, "extra_scopes", "other-scope", "")),
    h("td", {}, h("button", { class: "btn ghost sm", onclick: () => { p.pgp.services.splice(i, 1); rerender(); } }, "✕")));
  const productCard = (p) => h("div", { class: "set-card" },
    h("div", { class: "set-row" },
      h("h4", {}, p.name || h("span", { class: "muted" }, T("new product"))),
      !p.name ? h("label", {}, T("Product"), text(p, "name", "shop")) : null,
      h("label", {}, T("Role prefix (optional)"), text(p.pgp, "role_prefix", "shop_", "short")),
      h("div", { class: "spacer" }),
      h("button", { class: "btn sm", onclick: () => importServices(p) }, T("Import services from files…"))),
    h("table", { class: "svc-table" }, h("thead", {}, h("tr", {}, h("th", {}, "env"), h("th", {}, "Key Vault"), h("th", {}, "prod"),
      h("th", {}, T("PostgreSQL server")), h("th", {}, T("more servers (logical=server)")), h("th"))),
      h("tbody", {}, p.environments.map((e) => envRow(p, e)))),
    h("div", { class: "row" },
      h("input", { type: "text", placeholder: T("new env name"), id: `new-env-${p.name}`, class: "short" }),
      h("button", { class: "btn sm", onclick: () => {
        const n = $(`new-env-${p.name}`).value.trim();
        if (!n || p.environments.some((e) => e.name === n)) return;
        p.environments.push({ name: n, vault: "", prod: false, postgres: "", postgres_servers: {} }); rerender();
      } }, T("+ Environment"))),
    h("table", { class: "svc-table" }, h("thead", {}, h("tr", {}, h("th", {}, "role"), h("th", {}, "kv_scope"), h("th", {}, "layout"),
      h("th", {}, T("server (logical)")), h("th", {}, "extra_scopes"), h("th"))),
      h("tbody", {}, p.pgp.services.map((s, i) => svcRow(p, s, i)))),
    h("button", { class: "btn sm", onclick: () => { p.pgp.services.push({ role: "", kv_scope: "", layout: "", server: "", extra_scopes: [] }); rerender(); } }, T("+ Service")));

  fill(view,
    h("div", { class: "set-head" },
      h("div", {}, h("h2", {}, T("Settings")), h("div", { class: "muted small mono" }, st.file,
        st.shared ? T(" · shared with kvm and palamar") : "")),
      h("div", { class: "spacer" }), discard, save),
    legacy,
    h("section", { class: "set-section" },
      h("h3", {}, T("Connection")),
      h("div", { class: "set-row" }, h("label", {}, T("Encryption of pgp's connections (sslmode)"), h("select", { onchange: (e) => { d.sslmode = e.target.value === "require" ? "" : e.target.value; changed(); } },
        ["require", "verify-full", "verify-ca", "prefer", "allow", "disable"].map((m) => h("option", { value: m, selected: (d.sslmode || "require") === m ? "" : null }, m))))),
      h("p", { class: "muted" }, T("require encrypts every connection. disable is only for a test server on your own computer. The Databases page writes the same value into connection strings."))),
    h("section", { class: "set-section" },
      h("h3", {}, T("Service list")),
      h("label", { class: "check" }, h("input", { type: "checkbox", checked: list, onchange: (e) => { d.service_list = e.target.checked; rerender(); } }), T("Show the service list (Status, Provision and Runs)")),
      h("p", { class: "muted" }, T("For many services that exist in several environments: you list products, environments and services once, and pgp sets up their databases, users and Key Vault secrets together. Hiding it keeps what you entered."))),
    !list ? null : [h("section", { class: "set-section" },
      h("h3", {}, T("Key Vault and connection strings")),
      h("p", { class: "muted" }, T("Secret names follow "), h("code", {}, "<product>-<env>--<scope>--<key>"),
        T(". With Key Vault on, pgp uses your "), h("code", {}, "az login"),
        T(" session to read admin passwords and to store the generated connection strings. With it off, nothing touches Azure: you type the admin password (or use a local one) and new connection strings are shown once after a run.")),
      h("div", { class: "set-row" },
        h("label", { class: "check" }, h("input", { type: "checkbox", checked: d.key_vault, onchange: (e) => { d.key_vault = e.target.checked; changed(); } }), T("use Key Vault")),
        h("label", {}, T("Pool size (npgsql-pool)"), text(d, "pool_size", "20", "short", true)))),
    h("section", { class: "set-section" },
      h("h3", {}, T("PostgreSQL servers")),
      h("p", { class: "muted" }, T("One entry per instance. Several products and environments may point at the same server. Only names are stored: admin_secret is a Key Vault secret NAME, admin_password_env the NAME of a local environment variable.")),
      d.servers.map(serverCard),
      h("button", { class: "btn", onclick: () => { d.servers.push({ name: "", roles: [] }); rerender(); } }, T("+ Server"))),
    h("section", { class: "set-section" },
      h("h3", {}, T("Server roles")),
      h("p", { class: "muted" }, T("Roles made once per server, apart from the services: monitoring (otel_reader), CDC, read-only reporting… Their password is kept in the server's vault.")),
      d.server_roles.map(roleCard),
      h("button", { class: "btn", onclick: () => { d.server_roles.push({ name: "", role: "", secret: "platform--{role}--{server}--password", server_grants: [], attributes: [], databases: ["*"], db_privileges: ["connect"], settings: {} }); rerender(); } }, T("+ Server role"))),
    h("section", { class: "set-section" },
      h("h3", {}, T("Layouts")),
      h("p", { class: "muted" }, T("How a service maps to databases and secrets. The built-in single layout makes one database named after the role and one "),
        h("code", {}, "ConnectionStrings--DefaultConnection"), T(" secret. A layout with instances (cells, tenants, shards) makes one database per instance.")),
      d.layouts.map(layoutCard),
      h("button", { class: "btn", onclick: () => { d.layouts.push({ name: "", db: "{role}_{instance:nodash}", instances: [], secrets: [] }); rerender(); } }, "+ Layout")),
    h("section", { class: "set-section" },
      h("h3", {}, T("Products")),
      h("p", { class: "muted" }, T("Environments come from the shared settings (palamar/kvm); here you pick each one's PostgreSQL server and the product's services.")),
      d.products.map(productCard),
      h("button", { class: "btn", onclick: () => { d.products.push({ name: "", environments: [], pgp: { role_prefix: "", services: [] } }); rerender(); } }, T("+ Product")))],
    h("section", { class: "set-section", id: "saved-section" }),
  );
  renderSaved();
  changed();
}

async function importServices(p) {
  const r = await modal((close) => {
    const sf = h("input", { type: "text", class: "wide", placeholder: "~/src/infra/postgresql/services.yaml" });
    const cf = h("input", { type: "text", class: "wide", placeholder: T("~/src/infra/migration-overrides/shop.json (optional)") });
    const lay = h("input", { type: "text", class: "short", value: "cells" });
    return [h("h3", {}, T`Import services into ${p.name || T("the product")}`),
      h("p", { class: "muted small" }, T("Reads a services.yaml (role, kv_scope, cells, cell_extra_scopes) and a JSON with {\"cells\": […]} once; the services are then kept here. Cell services get the layout below, which is made if it is missing.")),
      h("label", {}, T("services file"), sf), h("label", {}, T("cells file"), cf), h("label", {}, T("layout for cell services"), lay),
      h("div", { class: "row" }, h("div", { class: "spacer" }), h("button", { class: "btn", onclick: () => close(null) }, T("Cancel")),
        h("button", { class: "btn primary", onclick: () => close({ services_file: sf.value.trim(), cells_file: cf.value.trim(), layout: lay.value.trim() || "cells" }) }, T("Import")))];
  });
  if (!r) return;
  try {
    const out = await api("/api/settings/import-services", { body: r });
    p.pgp.services = (out.services || []).map((s) => ({ ...s, extra_scopes: s.extra_scopes || [] }));
    const d = S.set.draft;
    if (out.instances?.length) {
      let l = d.layouts.find((x) => x.name === r.layout);
      if (!l) {
        l = { name: r.layout, db: "{role}_{instance:nodash}", instances: [], secrets: [
          { key: "Cells--{instance}", host: "app", format: "npgsql-pool", primary: true },
          { key: "CellMigrations--{instance}", host: "migration", format: "npgsql-pool", primary: false }] };
        d.layouts.push(l);
      }
      l.instances = out.instances;
    }
    renderSettings();
    toast(`${p.pgp.services.length} services imported. Review them and press Save.`);
  } catch (e) { toast(e.message, true); }
}

async function leaveSettings() {
  if (!settingsDirty()) { S.set = null; return true; }
  const ok = await modal((close) => [h("h3", {}, T("Discard changes?")), h("div", {}, T("Your changes to the settings are not saved yet.")),
    h("div", { class: "row" }, h("div", { class: "spacer" }), h("button", { class: "btn", onclick: () => close(false) }, T("Keep editing")),
      h("button", { class: "btn danger", onclick: () => close(true) }, T("Discard")))]);
  if (ok) S.set = null;
  return ok;
}

async function openSettings() {
  const view = $("view-settings");
  if (S.set) { renderSettings(); return; }
  view.replaceChildren(h("div", { class: "placeholder" }, T("Loading settings…")));
  try {
    const st = await api("/api/settings");
    const cfg = normalizeDraft(st.config);
    S.set = { ...st, saved: clone(cfg), draft: clone(cfg) };
  } catch (e) { view.replaceChildren(h("div", { class: "note err" }, e.message)); return; }
  renderSettings();
}

async function importLegacy() {
  try {
    const r = await api("/api/settings/legacy");
    S.set.draft = normalizeDraft({ ...S.set.draft, ...r.config });
    renderSettings();
    toast(T("Earlier settings imported. Review them and press Save."));
  } catch (e) { toast(e.message, true); }
}

const dropEmpty = (o) => { for (const k of Object.keys(o)) if (o[k] === "" || o[k] === 0 || (Array.isArray(o[k]) && !o[k].length)) delete o[k]; return o; };

function cleanDraft(d) {
  const c = clone(d);
  c.servers = c.servers.filter((s) => s.name);
  for (const s of c.servers) {
    s.roles = s.roles.filter((r) => r.name).map((r) => {
      const out = { name: r.name };
      if (r.secret) out.secret = r.secret;
      if (r.dbText.trim()) out.databases = splitList(r.dbText);
      return out;
    });
    dropEmpty(s);
  }
  c.server_roles = c.server_roles.filter((r) => r.name || r.role);
  for (const r of c.server_roles) { if (!Object.keys(r.settings).length) delete r.settings; dropEmpty(r); }
  c.layouts = c.layouts.filter((l) => l.name);
  for (const l of c.layouts) for (const s of l.secrets) { if (s.host === "app") s.host = ""; if (s.format === "npgsql") s.format = ""; if (!s.primary) delete s.primary; dropEmpty(s); }
  c.products = c.products.filter((p) => p.name);
  for (const p of c.products) {
    for (const e of p.environments) if (!Object.keys(e.postgres_servers).length) delete e.postgres_servers;
    p.pgp.services = p.pgp.services.filter((s) => s.role);
    for (const s of p.pgp.services) {
      if (s.kv_scope === s.role.replaceAll("_", "-")) s.kv_scope = "";
      if (s.server === "default") s.server = "";
      dropEmpty(s);
    }
    if (!p.pgp.role_prefix && !p.pgp.services.length) p.pgp = null;
  }
  return c;
}

async function saveSettings() {
  try {
    const st = await api("/api/settings", { method: "PUT", body: { sha: S.set.sha, config: cleanDraft(S.set.draft) } });
    const cfg = normalizeDraft(st.config);
    S.set = { ...st, saved: clone(cfg), draft: clone(cfg) };
    renderSettings();
    toast(T("Settings saved."));
    await loadInventory();
    D.list = null;
    await loadEasy();
    renderNav();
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
  if (S.inv && !S.inv.products.some((p) => p.envs.length)) {
    S.invError = T("No environment has a PostgreSQL server yet: add servers and point environments at them in Settings."); S.inv = null;
  }
  if (S.inv) {
    if (!prodObj()?.envs.length) S.product = S.inv.products.find((p) => p.envs.length).name;
    const p = prodObj();
    if (!p.envs.some((e) => e.name === S.env)) S.env = (p.envs.find((e) => !e.prod) || p.envs[0]).name;
    if (!envObj().servers[S.server]) S.server = "default";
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
  $("f-svc-cells").addEventListener("click", () => { srvServices().filter((s) => s.layout !== "single").forEach((s) => S.form.services.add(s.role)); renderForm(); });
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
  $("btn-settings").addEventListener("click", () => setView(S.view === "settings" ? home() : "settings"));
  bindViews();
  try { S.saved = await api("/api/saved"); } catch { S.saved = null; }
  await loadInventory();
  try { await loadEasy(); } catch (e) { $("view-databases").replaceChildren(h("div", { class: "placeholder" }, e.message)); setView("databases"); return; }
  renderProtection(); renderNav();
  setView(listOn() ? (S.inv ? "status" : "settings") : "databases");
  if (listOn()) loadJobs();
}

init();
