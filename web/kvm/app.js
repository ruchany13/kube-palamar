"use strict";

// Old bookmarks may still carry a "#t=…" token fragment; it is no longer used.
if (location.hash.startsWith("#t=")) history.replaceState(null, "", location.pathname);
const VALUE_HIDE_MS = 30000;

const S = {
  subs: [], sub: null, vaults: [], vault: null, data: null, deleted: null,
  preset: null, query: "", regex: false, status: "all", view: "secrets",
  selected: new Set(), sort: { key: "name", dir: 1 }, open: null,
  compare: false, cmpApps: [], cmp: null, cmpMode: "all", cmpScope: null, cmpOnlyMissing: true,
  settings: false, set: null,
  // /api/state: what the settings turn on (naming is the apps and environments view) and the PROD protection.
  state: { naming: false, external_secrets: false, show_filters: true, prod_confirmation: true },
  ask: false, markPick: null, // the "test or production?" panel, opened by hand, and what is ticked in it
};

// ---- helpers --------------------------------------------------------------
const $ = (sel) => document.querySelector(sel);
const add = (el, ...kids) => el.append(...present(kids));
const fmt = (iso) => (iso ? new Date(iso).toLocaleString(DATES, { dateStyle: "short", timeStyle: "short" }) : "—");
const enc = encodeURIComponent;

let busyCount = 0;
function busy(on) { busyCount += on ? 1 : -1; $("#busy").hidden = busyCount <= 0; }

async function api(method, path, body, opts = {}) {
  const headers = { "X-KVM": "1" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (opts.confirm) headers["X-KVM-Confirm"] = opts.confirm;
  busy(true);
  try {
    const r = await fetch(path.replace(/^\//, ""), { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
    const data = r.headers.get("content-type")?.includes("json") ? await r.json() : null;
    if (!r.ok) {
      const d = data?.detail;
      throw new Error(typeof d === "string" ? M(d) : (d ? JSON.stringify(d) : `HTTP ${r.status}`));
    }
    return data;
  } finally { busy(false); }
}
const vpath = (p = "") => `/api/vaults/${enc(S.vault.name)}${p}`;
const isProd = () => !!S.data?.prod;
// What the secret names mean (the naming settings with their defaults), as the server read them. Without the apps and
// environments view S.data.naming, every secret's eso and its relations are null, and the page shows none of it.
const isShared = (e, naming = S.data.naming) => e.kind === "app" && e.scope === naming.shared_scope;
// How the names of an app are built; an app may have its own way. The names may be without a service.
const layoutOf = (naming, app) => naming.apps?.[app] || naming.template;
const hasScope = (naming, app) => layoutOf(naming, app).includes("{scope}");
const presetKey = (p) => `${p.kind}:${p.id}`;
const ofApp = (app, env) => (x) => x.kind === "app" && x.app === app && x.env === env;

// ---- modal ----------------------------------------------------------------
function modal(build) {
  return new Promise((resolve) => {
    const root = $("#modal-root");
    const close = (v) => { bg.remove(); document.removeEventListener("keydown", onKey); resolve(v); };
    const onKey = (e) => { if (e.key === "Escape") close(null); };
    const box = h("div", { class: "modal" });
    const bg = h("div", { class: "modal-bg", onmousedown: (e) => { if (e.target === bg) close(null); } }, box);
    build(box, close);
    root.append(bg);
    document.addEventListener("keydown", onKey);
    box.querySelector("[autofocus]")?.focus();
  });
}

/** The vault a dialog is about, under its title. */
const target = (vault = S.vault.name, prod = isProd()) => h("div", { class: "row target" }, h("span", { class: "mono muted" }, vault), prod ? prodBadge() : null);

/** Confirmation dialog. On prod vaults the vault name must be typed, unless the protection is off; always: even then. */
function confirmDialog({ title, body, names = null, require = null, danger = false, okText = T("Confirm"), vaultName = null, prod = null, always = false, cancelText = T("Cancel") }) {
  const prodVault = (prod === null ? isProd() : prod) && (always || S.state.prod_confirmation);
  const need = prodVault ? (vaultName || S.vault.name) : require;
  return modal((box, close) => {
    const input = need ? h("input", { type: "text", autofocus: true, placeholder: need, autocomplete: "off" }) : null;
    const ok = h("button", { class: "btn " + (danger ? "danger" : "primary"), disabled: !!need,
      onclick: () => close({ confirm: prodVault ? need : undefined }) }, okText);
    if (input) {
      input.addEventListener("input", () => { ok.disabled = input.value !== need; });
      input.addEventListener("keydown", (e) => { if (e.key === "Enter" && !ok.disabled) ok.click(); });
    }
    add(box, 
      h("h3", {}, title),
      prod !== false ? target(vaultName || S.vault.name, prod ?? isProd()) : null,
      body ? h("div", {}, body) : null,
      names ? h("div", { class: "box" }, names.map((n) => h("div", {}, n))) : null,
      need ? h("label", { class: "f" }, T`Type to confirm: `, h("b", { class: "mono" }, need)) : null,
      input,
      h("div", { class: "actions" }, h("button", { class: "btn", onclick: () => close(null) }, cancelText), ok),
    );
    if (!need) setTimeout(() => ok.focus());
  });
}

// ---- subscriptions & vaults ----------------------------------------------
async function loadSubs() {
  try {
    S.subs = await api("GET", "/api/subscriptions");
  } catch (e) { toast(e.message, true); $("#sub-select").replaceChildren(h("option", {}, T("Error: az login?"))); return; }
  const last = localStorage.getItem("kvm-sub");
  const pick = S.subs.find((s) => s.id === last) || S.subs.find((s) => s.default) || S.subs[0];
  $("#sub-select").replaceChildren(...S.subs.map((s) =>
    h("option", { value: s.id }, s.name + (s.default ? T(" (default)") : ""))));
  if (pick) { $("#sub-select").value = pick.id; selectSub(pick.id); }
}

async function selectSub(id) {
  S.sub = id; localStorage.setItem("kvm-sub", id);
  S.vault = null; showVault();
  const list = $("#vault-list");
  list.replaceChildren(h("li", { class: "muted" }, T("Loading…")));
  try { S.vaults = await api("GET", `/api/subscriptions/${enc(id)}/vaults`); }
  catch (e) { list.replaceChildren(h("li", { class: "muted" }, T("Error"))); toast(e.message, true); return; }
  renderVaults();
  const lastVault = localStorage.getItem("kvm-vault-" + id);
  const v = S.vaults.find((x) => x.name === lastVault);
  if (v) selectVault(v);
}

function renderVaults() {
  const list = $("#vault-list");
  if (!S.vaults.length) { list.replaceChildren(h("li", { class: "muted" }, T("No vaults."))); return; }
  list.replaceChildren(...S.vaults.map((v) =>
    h("li", { class: S.vault?.name === v.name ? "active" : "", onclick: () => selectVault(v) },
      h("div", { class: "vn" }, v.name),
      h("div", { class: "vm" }, `${v.resource_group} · ${v.location}`))));
}

async function selectVault(v) {
  if (S.settings && !(await leaveSettings())) return;
  S.compare = false; S.settings = false;
  S.vault = v; localStorage.setItem("kvm-vault-" + S.sub, v.name);
  Object.assign(S, { data: null, deleted: null, preset: null, query: "", open: null, view: "secrets", ask: false, markPick: null });
  S.selected.clear();
  $("#search").value = "";
  renderVaults(); showVault(); closeDrawer();
  await loadSecrets(false);
}

async function loadSecrets(refresh) {
  const name = S.vault.name;
  try {
    const [data, state] = await Promise.all([api("GET", vpath(`/secrets${refresh ? "?refresh=true" : ""}`)), api("GET", "/api/state")]);
    if (S.vault?.name !== name) return;
    S.data = data; S.state = state;
    const names = new Set(data.secrets.map((s) => s.name));
    for (const n of [...S.selected]) if (!names.has(n)) S.selected.delete(n);
    if (S.preset !== "all" && !data.presets.some((p) => presetKey(p) === S.preset)) S.preset = null;
  } catch (e) { toast(e.message, true); }
  showVault();
}

function showVault() {
  const other = S.compare || S.settings;
  $("#btn-compare").hidden = !S.state.naming;
  $("#secret-table").classList.toggle("no-scope", !S.data?.secrets.some((s) => s.eso?.scope));
  renderProtection();
  $("#compare-view").hidden = !S.compare;
  $("#settings-view").hidden = !S.settings;
  $("#btn-compare").classList.toggle("primary", S.compare);
  $("#btn-settings").classList.toggle("primary", S.settings);
  $("#empty-vault").hidden = !!S.vault || other;
  $("#vault-view").hidden = !S.vault || other;
  if (other) return;
  if (!S.vault) return;
  $("#vault-title").textContent = S.vault.name;
  const v = S.vault;
  $("#vault-meta").textContent = [
    v.resource_group,
    v.rbac ? "RBAC" : "Access policy",
    v.purge_protection ? T("purge protection") : null,
    S.data ? T`${S.data.secrets.length} secret · ${new Date(S.data.fetched_at * 1000).toLocaleTimeString(DATES)}` : T("loading metadata…"),
  ].filter(Boolean).join(" · ");
  document.querySelectorAll(".tab[data-view]").forEach((t) => t.classList.toggle("active", t.dataset.view === S.view));
  renderMark();
  renderPresets();
  render();
}

// ---- test or production? --------------------------------------------------
const seg = (name, value, pick) => h("div", { class: "seg", role: "radiogroup", "aria-label": name },
  [["test", T("Test")], ["prod", T("Prod")]].map(([v, text]) => h("label", { class: v + (value === v ? " on" : "") },
    h("input", { type: "radio", name: `mark-${name}`, checked: value === v, onchange: () => pick(v) }), text)));
const prodNote = (env) => T`${env} is marked as production.`;

// pgp goes by the same mark in envs ("shop/prod, crm/prod"): returns what was typed, "" when there is nothing to
// ask, null after Cancel. The server checks it.
const askForPGP = async (vault, envs) => (!envs ? "" : (await confirmDialog({ title: T`Mark ${vault} as test?`, prod: false, require: vault, okText: T("Mark as test"),
  body: h("p", {}, T`pgp uses this mark too: ${envs}. It will also count as test there, so pgp changes its databases without asking for the environment's name. Choosing Prod again undoes this.`) })) && vault);

function renderMark() {
  const m = S.data?.mark, pill = $("#vault-mark"), box = $("#vault-ask");
  pill.hidden = !m;
  box.hidden = !m || !(m.state === "new" || S.ask);
  if (!m) return;
  pill.className = "badge mark " + (m.state === "test" ? "test" : "prod");
  pill.textContent = m.state === "test" ? T("Test") : T("Prod");
  if (box.hidden) { box.replaceChildren(); return; }
  const value = S.markPick ?? (m.state === "new" ? m.suggest : m.state);
  const error = S.state.error;
  box.replaceChildren();
  add(box,
    h("h3", {}, T("Is this vault for testing or production?")),
    h("p", { class: "muted" }, S.state.prod_confirmation
      ? T("In a production vault kvm asks you to type the vault's name before it changes anything.")
      : T("kvm shows production vaults in red. It does not ask before a change, because protection is off.")),
    error ? h("div", { class: "note err" }, T`kvm cannot read ${S.state.file}, so every vault counts as production. Fix the file, then press Refresh.`, h("pre", {}, error)) : null,
    h("div", { class: "row" }, seg(S.vault.name, value, (v) => { S.markPick = v; renderMark(); }),
      h("button", { class: "btn primary", disabled: !!error, onclick: () => saveMark(value) }, T("Save")),
      m.state !== "new" ? h("button", { class: "btn", onclick: () => { S.ask = false; S.markPick = null; renderMark(); } }, T("Close")) : null,
      h("span", { class: "muted small" }, m.env ? prodNote(m.env) : m.state === "new" ? T("Until you save, it counts as production.") : null)));
}

async function saveMark(value) {
  const vault = S.vault.name;
  const confirm = value === "test" ? await askForPGP(vault, S.data.mark.pgp) : "";
  if (confirm === null) return;
  try {
    S.state = await api("PUT", "/api/vault-marks", { vaults: { [vault]: value } }, { confirm });
    S.ask = false; S.markPick = null;
    await loadSecrets(false);
    toast(T("Saved. Click Test or Prod next to the vault's name to change it."));
  } catch (e) { toast(e.message, true); }
}

// ---- PROD protection ------------------------------------------------------
function renderProtection() {
  const box = $("#unprotected");
  box.hidden = S.state.prod_confirmation;
  box.replaceChildren();
  if (!box.hidden) add(box, h("span", {}, T("Production is not protected.")),
    h("button", { class: "btn sm", onclick: () => setProtection(true) }, T("Turn protection on")));
}

async function setProtection(on) {
  try {
    S.state = await api("PUT", "/api/prod-confirmation", { on }, on ? {} : { confirm: "OFF" });
    if (S.settings) await refreshSettingsFile();
    showVault();
    if (on) toast(T("Protection is on.")); // off: the bar says so
  } catch (e) { toast(e.message, true); }
}

async function turnProtectionOff() {
  const word = T("OFF");
  const ok = await modal((box, close) => {
    const input = h("input", { type: "text", autofocus: true, placeholder: word, autocomplete: "off" });
    const go = h("button", { class: "btn danger", disabled: true, onclick: () => close(true) }, T("Turn off"));
    input.addEventListener("input", () => { go.disabled = input.value !== word; });
    add(box, h("h3", {}, T("Stop asking before changes to production?")),
      h("p", {}, T("One click will then be enough to change or delete a secret in any production vault, until you turn this on again. Deleting for good (Purge) still asks.")),
      h("p", { class: "muted" }, T("Only kvm is affected. hfm and pgp keep asking.")),
      h("label", { class: "f" }, T`Type to confirm: `, h("b", { class: "mono" }, word)), input,
      h("div", { class: "actions" }, h("button", { class: "btn", onclick: () => close(false) }, T("Cancel")), go));
  });
  if (ok) setProtection(false);
}

// ---- filter buttons -------------------------------------------------------
async function changeFilters(body) {
  try {
    S.state = await api("PUT", "/api/filters", body);
    await loadSecrets(false);
    return true;
  } catch (e) { toast(e.message, true); return false; }
}

// "Starts with" is the plain text; the * that the server writes for it is not shown.
const plainMatch = (match) => match.replace(/^([^*]+)\*$/, "$1");

async function editFilter(p) {
  const r = await modal((box, close) => {
    const name = h("input", { type: "text", autofocus: true, value: p.named ? p.label : "", placeholder: p.label, maxlength: 40,
      onkeydown: (e) => { if (e.key === "Enter") close({ label: name.value.trim() }); } });
    add(box, h("h3", {}, T("Filter button")), h("div", { class: "mono" }, plainMatch(p.match)),
      h("label", { class: "f" }, T("Name of the button")), name,
      h("p", { class: "muted small" }, T("Only the button gets this name. The secrets in the vault keep theirs.")),
      h("div", { class: "actions" },
        h("button", { class: "btn danger", onclick: () => close({ gone: true }) }, p.found ? T("Hide this button") : T("Delete this button")),
        h("div", { class: "spacer" }),
        h("button", { class: "btn", onclick: () => close(null) }, T("Cancel")),
        h("button", { class: "btn primary", onclick: () => close({ label: name.value.trim() }) }, T("Save"))));
  });
  if (!r) return;
  const gone = p.found ? { filter: { match: p.match, hidden: true } } : { remove: p.match };
  const named = !r.label && p.found ? { remove: p.match } : { filter: { match: p.match, label: r.label } };
  if (await changeFilters(r.gone ? gone : named) && r.gone && p.found) toast(T("Hidden. You can show it again in Settings."));
}

async function showFilters(on) {
  S.preset = null;
  if (await changeFilters({ show: on }) && !on) toast(T("Filters are hidden. Your own filters are kept."));
}

function renderPresets() {
  const on = S.state.show_filters, p = (on && S.data?.presets) || [];
  $("#presets").parentElement.hidden = !p.length;
  $("#show-filters").hidden = on || !S.data?.presets.length;
  const chip = (id, label, count) => h("button", { class: "chip" + (S.preset === id ? " active" : ""),
    onclick: () => { S.preset = S.preset === id ? null : id; renderPresets(); render(); } }, label, h("span", { class: "n" }, count));
  $("#presets").replaceChildren(chip("all", T("All"), S.data?.secrets.length || 0),
    ...p.map((x) => {
      const button = chip(presetKey(x), x.kind === "other" ? M(x.label) : x.label, x.count);
      return x.match ? h("span", { class: "chip-box" }, button,
        h("button", { class: "chip-edit", title: T`Change the button ${x.label}`, "aria-label": T`Change the button ${x.label}`, onclick: () => editFilter(x) }, icon("pencil"))) : button;
    }));
}

// ---- filtering ------------------------------------------------------------
function matcher() {
  const q = S.query.trim();
  if (!q) return () => true;
  if (S.regex) {
    try { const re = new RegExp(q, "i"); return (n) => re.test(n); }
    catch { return () => false; }
  }
  // A term with * is a pattern for the whole name, as in the filters; any other is a part of it.
  const tests = q.toLowerCase().split(/\s+/).map((t) => {
    if (!t.includes("*")) return (l) => l.includes(t);
    const re = new RegExp(`^${t.split("*").map((x) => x.replace(/[.+?^${}()|[\]\\]/g, "\\$&")).join(".*")}$`);
    return (l) => re.test(l);
  });
  return (n) => { const l = n.toLowerCase(); return tests.every((t) => t(l)); };
}

/** The search as a filter of the settings, or null when it is not one pattern. */
function searchPattern() {
  const q = S.query.trim();
  if (S.regex || !/^[0-9A-Za-z*-]+$/.test(q) || !/[^*]/.test(q)) return null;
  return q.includes("*") ? q : `*${q}*`;
}

async function saveFilter() {
  const match = searchPattern();
  if (!match) return;
  const label = await modal((box, close) => {
    const name = h("input", { type: "text", autofocus: true, placeholder: S.query.trim(), maxlength: 40,
      onkeydown: (e) => { if (e.key === "Enter") close(name.value); } });
    add(box, h("h3", {}, T("Save as filter")),
      h("div", { class: "mono" }, S.query.trim()),
      h("label", { class: "f" }, T("Shown as (optional)")), name,
      h("div", { class: "note" }, T("This only names the filter here. The secrets in the vault keep their names.")),
      h("div", { class: "actions" }, h("button", { class: "btn", onclick: () => close(null) }, T("Cancel")),
        h("button", { class: "btn primary", onclick: () => close(name.value) }, T("Save"))));
  });
  if (label === null) return;
  S.query = ""; $("#search").value = ""; S.preset = `filter:${match}`;
  if (await changeFilters({ show: true, filter: { match, label: label.trim() } })) toast(T("Filter saved."));
}

function filtered() {
  // With apps and environments a vault starts from their buttons; otherwise everything is listed.
  if (!S.data || (S.state.naming && S.state.show_filters && !S.preset && !S.query.trim())) return null;
  const preset = S.data.presets.find((p) => presetKey(p) === S.preset);
  const re = preset?.regex ? new RegExp(preset.regex, preset.kind === "filter" ? "i" : "") : null;
  const m = matcher();
  const rows = S.data.secrets.filter((s) => {
    if (preset?.kind === "other" && s.eso.kind !== "other") return false;
    if (re ? !re.test(s.name) : preset?.kind === "app" && !ofApp(preset.app, preset.env)(s.eso)) return false;
    if (S.status === "enabled" && !s.enabled) return false;
    if (S.status === "disabled" && s.enabled) return false;
    return m(s.name);
  });
  const { key, dir } = S.sort;
  return rows.sort((a, b) => String(a[key] || "").localeCompare(String(b[key] || "")) * dir);
}

function nameCell(s) {
  if (!s.eso) return h("span", { class: "name" }, s.name);
  const start = `${s.eso.prefix}--`;
  const pfx = s.eso.kind !== "other" && s.name.startsWith(start) ? start : "";
  return h("span", { class: "name" }, h("span", { class: "pfx" }, pfx), s.name.slice(pfx.length));
}
function scopeBadge(e) {
  if (e.kind === "app" && !e.scope) return null;
  if (e.kind === "app") return h("span", { class: "badge " + (isShared(e) ? "k2" : "k1") }, e.scope);
  if (e.kind === "platform") return h("span", { class: "badge k3" }, e.scope);
  return h("span", { class: "badge warn", title: T("Does not follow the ESO naming convention") }, T("non-standard"));
}
const stateBadge = (on) => h("span", { class: "badge " + (on ? "on" : "off") }, on ? T("enabled") : T("disabled"));

function render() {
  if (S.view === "deleted") { $("#save-filter").hidden = true; return renderDeleted(); }
  $("#deleted-table").hidden = true;
  const rows = filtered();
  const tbody = $("#secret-table tbody");
  const pattern = searchPattern();
  $("#save-filter").hidden = !pattern || !!S.data?.presets.some((p) => p.kind === "filter" && p.id.toLowerCase() === pattern.toLowerCase());
  $("#list-hint").hidden = rows !== null && rows.length > 0;
  $("#list-hint").textContent = !S.data ? T("Loading metadata…") : rows === null ? T("Pick a filter or search.") : T("No matching secrets.");
  $("#secret-table").hidden = !rows || !rows.length;
  $("#count").textContent = rows ? T`${rows.length} results` : "";
  document.querySelectorAll("#secret-table th.sortable").forEach((th) => {
    th.classList.toggle("asc", S.sort.key === th.dataset.sort && S.sort.dir === 1);
    th.classList.toggle("desc", S.sort.key === th.dataset.sort && S.sort.dir === -1);
  });
  if (rows) {
    tbody.replaceChildren(...rows.map((s) => {
      const cb = h("input", { type: "checkbox", checked: S.selected.has(s.name),
        onclick: (e) => { e.stopPropagation(); e.target.checked ? S.selected.add(s.name) : S.selected.delete(s.name); render(); } });
      return h("tr", { class: (S.selected.has(s.name) ? "sel " : "") + (S.open === s.name ? "open" : ""),
        onclick: () => openSecret(s.name) },
        h("td", { class: "cb" }, cb), h("td", {}, nameCell(s)), h("td", { class: "scope" }, s.eso && scopeBadge(s.eso)),
        h("td", {}, stateBadge(s.enabled)), h("td", { class: "muted opt" }, fmt(s.updated_on)),
        h("td", { class: "muted opt" }, s.content_type || ""));
    }));
    const vis = rows.map((r) => r.name);
    const selVis = vis.filter((n) => S.selected.has(n)).length;
    $("#select-all").checked = vis.length > 0 && selVis === vis.length;
    $("#select-all").indeterminate = selVis > 0 && selVis < vis.length;
  }
  $("#bulk-bar").hidden = S.selected.size === 0;
  $("#bulk-count").textContent = T`${S.selected.size} selected`;
}

// ---- bulk -----------------------------------------------------------------
const eso = (text, without) => (S.state.external_secrets ? text : without);

async function bulk(action) {
  const names = [...S.selected].sort();
  const label = { delete: T("Delete"), disable: T("Disable"), enable: T("Enable") }[action];
  const r = await confirmDialog({
    title: T`${names.length} secret: ${label}`,
    body: action === "delete"
      ? eso(T("Secrets are soft-deleted (recoverable from the Deleted tab). ExternalSecrets reading them are affected on their next sync."),
        T("Secrets are soft-deleted and can be recovered from the Deleted tab."))
      : action === "disable" ? eso(T("Disabled secrets cannot be read by ESO; ExternalSecrets are affected on their next sync."),
        T("A disabled secret cannot be read until it is enabled again.")) : null,
    names, danger: action !== "enable", okText: label,
    require: action === "delete" ? String(names.length) : null,
  });
  if (!r) return;
  try {
    const res = await api("POST", vpath("/bulk"), { action, names }, r);
    res.failed ? toast(T`${res.ok} succeeded, ${res.failed} failed: ` + res.results.filter((x) => !x.ok).map((x) => `${x.name}: ${M(x.error)}`).join(" | "), true)
               : toast(T`${res.ok} secret(s): ${label} done.`);
    S.selected.clear();
    S.deleted = null;
    if (S.open && action === "delete") closeDrawer();
    await loadSecrets(false);
    if (S.open) openSecret(S.open);
  } catch (e) { toast(e.message, true); }
}

// ---- detail drawer --------------------------------------------------------
function closeDrawer() { S.open = null; $("#drawer").hidden = true; $("#drawer").replaceChildren(); render(); }

async function openSecret(name) {
  S.open = name; render();
  const d = $("#drawer");
  d.hidden = false;
  d.replaceChildren(h("div", { class: "muted" }, T("Loading…")));
  let det;
  try { det = await api("GET", vpath(`/secrets/${enc(name)}`)); }
  catch (e) { d.replaceChildren(h("div", { class: "note err" }, e.message)); return; }
  if (S.open !== name) return;
  renderDrawer(det);
}

function renderDrawer(det) {
  const { props: p, versions, eso: e, related } = det; // e and related are null without the name layout
  const d = $("#drawer");
  const valueBox = h("div", { class: "box value-box", hidden: true });
  let hideTimer = null;
  const showBtn = h("button", { class: "btn", onclick: async () => {
    if (!valueBox.hidden) { valueBox.hidden = true; valueBox.textContent = ""; fill(showBtn, icon("eye"), T("Show value")); return; }
    try {
      const { value } = await api("GET", vpath(`/secrets/${enc(p.name)}/value`));
      valueBox.textContent = value; valueBox.hidden = false; showBtn.textContent = T("Hide");
      clearTimeout(hideTimer);
      hideTimer = setTimeout(() => { valueBox.hidden = true; valueBox.textContent = ""; fill(showBtn, icon("eye"), T("Show value")); }, VALUE_HIDE_MS);
    } catch (err) { toast(err.message, true); }
  } }, icon("eye"), T("Show value"));
  const copyBtn = h("button", { class: "btn", onclick: () => copyValue(p.name) }, icon("copy"), T("Copy"));

  const esoBox = h("div", { id: "eso-box" });
  const esoSection = !S.state.external_secrets ? null : h("section", {},
    h("div", { class: "row" }, h("b", {}, "Kubernetes"), h("div", { class: "spacer" }),
      h("button", { class: "btn sm", onclick: () => loadEso(p.name, esoBox) }, T("Find in cluster"))),
    esoBox);

  d.replaceChildren();
  add(d,
    h("div", { class: "row" }, h("h3", {}, p.name), h("div", { class: "spacer" }),
      xButton(T("Close"), closeDrawer)),
    h("div", { class: "row" }, e && scopeBadge(e), stateBadge(p.enabled), p.managed ? h("span", { class: "badge" }, T("managed")) : null),
    h("section", {},
      h("dl", { class: "kv" },
        e?.kind === "app" ? [h("dt", {}, T("App-env")), h("dd", {}, e.prefix),
          h("dt", {}, ".NET key"), h("dd", { class: "mono" }, e.dotnet_key)] : null,
        e?.kind === "platform" ? [h("dt", {}, T("Component")), h("dd", {}, e.scope), h("dt", {}, T("Path")), h("dd", { class: "mono" }, e.path)] : null,
        h("dt", {}, "Content-Type"), h("dd", {}, p.content_type || "—"),
        h("dt", {}, T("Created")), h("dd", {}, fmt(p.created_on)),
        h("dt", {}, T("Updated")), h("dd", {}, fmt(p.updated_on)),
        p.expires_on ? [h("dt", {}, T("Expires")), h("dd", {}, fmt(p.expires_on))] : null,
        Object.keys(p.tags).length ? [h("dt", {}, T("Tags")), h("dd", { class: "mono" }, Object.entries(p.tags).map(([k, v]) => `${k}=${v}`).join(", "))] : null),
      related?.overrides ? h("div", { class: "note" }, T("This service-specific value overrides the common value: "), h("span", { class: "mono" }, related.overrides)) : null,
      related?.overridden_by.length ? h("div", { class: "note" }, T("This common value is overridden in these services: "),
        related.overridden_by.map((n) => h("div", { class: "mono" }, n))) : null,
      e?.kind === "other" ? h("div", { class: "note" }, T("The name does not follow the ESO naming convention; ExternalSecret regexes may not match it.")) : null),
    h("section", {}, h("div", { class: "row" }, showBtn, copyBtn), valueBox),
    h("section", {}, h("div", { class: "row" },
      h("button", { class: "btn primary", onclick: () => newVersion(p) }, icon("pencil"), T("New version")),
      h("button", { class: "btn", onclick: () => toggleEnabled(p) }, p.enabled ? T("Disable") : T("Enable")),
      h("div", { class: "spacer" }),
      h("button", { class: "btn danger", onclick: () => deleteOne(p.name) }, icon("trash"), T("Delete")))),
    esoSection,
    h("section", {}, h("b", {}, T`Versions (${versions.length})`),
      h("table", { class: "versions" }, versions.map((v, i) => h("tr", {},
        h("td", { class: "mono muted", title: v.version }, v.version.slice(0, 8)),
        h("td", {}, fmt(v.created_on), i === 0 ? h("span", { class: "badge on" }, T("current")) : null),
        h("td", {}, v.enabled ? "" : h("span", { class: "badge off" }, T("disabled"))),
        h("td", {}, h("button", { class: "btn sm", onclick: () => showVersion(p.name, v.version) }, T("Show")))))))
  );
}

async function copyValue(name, version) {
  try {
    const { value } = await api("GET", vpath(`/secrets/${enc(name)}/value${version ? `?version=${enc(version)}` : ""}`));
    await copyText(value);
    toast(T("Value copied to the clipboard."));
  } catch (e) { toast(e.message, true); }
}

// navigator.clipboard only exists in secure contexts (127.0.0.1/localhost); *.internal host names are
// plain http, so fall back to a hidden textarea + execCommand there.
async function copyText(text) {
  if (navigator.clipboard && window.isSecureContext) return navigator.clipboard.writeText(text);
  const ta = h("textarea", { style: "position:fixed;left:-9999px;top:0" });
  ta.value = text;
  document.body.append(ta);
  ta.select();
  const ok = document.execCommand("copy");
  ta.remove();
  if (!ok) throw new Error(T("Could not copy to the clipboard."));
}

async function showVersion(name, version) {
  let value;
  try { ({ value } = await api("GET", vpath(`/secrets/${enc(name)}/value?version=${enc(version)}`))); }
  catch (e) { toast(e.message, true); return; }
  modal((box, close) => {
    add(box, h("h3", {}, T("Version value")), h("div", { class: "mono muted" }, version),
      h("div", { class: "box value-box" }, value),
      h("div", { class: "actions" },
        h("button", { class: "btn", onclick: () => copyValue(name, version) }, icon("copy"), T("Copy")),
        h("button", { class: "btn primary", autofocus: true, onclick: () => close() }, T("Close"))));
    setTimeout(() => close(), VALUE_HIDE_MS);
  });
}

async function toggleEnabled(p) {
  const action = p.enabled ? T("Disable") : T("Enable");
  const r = await confirmDialog({ title: `${action}: ${p.name}`,
    body: p.enabled ? eso(T("A disabled secret cannot be read by ESO."), T("A disabled secret cannot be read until it is enabled again.")) : null, danger: p.enabled, okText: action });
  if (!r) return;
  try {
    await api("PATCH", vpath(`/secrets/${enc(p.name)}`), { enabled: !p.enabled }, r);
    toast(T`${p.name}: ${action} done.`);
    await loadSecrets(false); openSecret(p.name);
  } catch (e) { toast(e.message, true); }
}

async function deleteOne(name) {
  const r = await confirmDialog({ title: T`Delete: ${name}`, danger: true, okText: T("Delete"), require: isProd() ? null : name,
    body: eso(T("The secret is soft-deleted and can be recovered from the Deleted tab. ExternalSecrets are affected on their next sync."),
      T("Secrets are soft-deleted and can be recovered from the Deleted tab.")) });
  if (!r) return;
  try {
    await api("DELETE", vpath(`/secrets/${enc(name)}`), undefined, r);
    toast(T`${name} deleted.`);
    S.selected.delete(name); S.deleted = null;
    closeDrawer(); await loadSecrets(false);
  } catch (e) { toast(e.message, true); }
}

// ---- value editor (new version / new secret) -------------------------------
function valueEditor() {
  const ta = h("textarea", { class: "masked", spellcheck: "false", autocomplete: "off", placeholder: T("Value") });
  const warn = h("div", { class: "note", hidden: true });
  ta.addEventListener("input", () => {
    const v = ta.value;
    const msgs = [];
    if (v !== v.trim()) msgs.push(T("The value starts or ends with whitespace or a line break."));
    warn.hidden = !msgs.length; warn.textContent = msgs.join(" ");
  });
  const toggle = h("label", { class: "check" }, h("input", { type: "checkbox",
    onchange: (e) => ta.classList.toggle("masked", !e.target.checked) }), T("Show value"));
  return { el: [ta, h("div", { class: "row" }, toggle), warn], get value() { return ta.value; }, ta };
}

async function newVersion(p) {
  const ed = valueEditor();
  const res = await modal((box, close) => {
    const ct = h("input", { type: "text", value: p.content_type || "", placeholder: T("(empty)") });
    add(box, h("h3", {}, T("New version")), h("div", { class: "mono" }, p.name),
      target(),
      h("label", { class: "f" }, T("New value")), ...ed.el,
      h("label", { class: "f" }, "Content-Type"), ct,
      S.state.external_secrets ? h("div", { class: "note" }, T("Pods see the new value after the ESO sync and a rollout (deployments with the Reloader annotation restart automatically).")) : null,
      h("div", { class: "actions" }, h("button", { class: "btn", onclick: () => close(null) }, T("Cancel")),
        h("button", { class: "btn primary", onclick: () => {
          if (!ed.value) return toast(T("The value cannot be empty."), true);
          close({ value: ed.value, content_type: ct.value || null });
        } }, T("Save"))));
    setTimeout(() => ed.ta.focus());
  });
  if (!res) return;
  const c = await confirmDialog({ title: T`New version: ${p.name}`, okText: T("Save"),
    body: T("The current version stays in the history; the new value becomes the current version.") });
  if (!c) return;
  try {
    await api("PUT", vpath(`/secrets/${enc(p.name)}`), { value: res.value, content_type: res.content_type }, c);
    toast(T("New version created."));
    await loadSecrets(false);
    await openSecret(p.name);
    offerSync(p.name);
  } catch (e) { toast(e.message, true); }
}

// ---- new secret wizard ----------------------------------------------------
async function newSecret() {
  if (!S.data) return;
  if (!S.deleted) { try { S.deleted = await api("GET", vpath("/deleted")); } catch { S.deleted = []; } }
  const deletedNames = new Set(S.deleted.map((d) => d.name));
  const existing = new Set(S.data.secrets.map((s) => s.name));
  const naming = S.data.naming;
  const owners = S.data.presets.filter((p) => p.kind === "app" || p.kind === "platform"); // what a secret can belong to: an app's env or a group
  let compareApps = [];
  if (naming) { try { compareApps = await api("GET", "/api/compare/apps"); } catch { compareApps = []; } }
  const scopesFor = (o) => {
    const set = new Set(S.data.secrets.filter((s) => o && s.eso.kind === o.kind && s.eso.prefix === o.id).map((s) => s.eso.scope));
    const shared = o?.kind === "platform" || !naming ? [] : [naming.shared_scope];
    return [...shared, ...[...set].filter((s) => !shared.includes(s)).sort()];
  };
  const ed = valueEditor();

  const res = await modal((box, close) => {
    const mode = { value: naming ? "eso" : "raw" }; // built from parts, or typed
    const modeTab = (value, text) => h("button", { class: "tab", type: "button", "data-mode": value, onclick: () => { mode.value = value; update(); } }, text);
    const modeTabs = h("div", { class: "tabs mode-tabs" }, modeTab("eso", T("By app and environment")), modeTab("raw", T("Outside environments and scopes")));
    const prefix = h("select", {}, owners.map((o) => h("option", { value: presetKey(o) }, o.label === o.id ? o.id : `${o.id} (${o.label})`)));
    const first = owners.find((o) => presetKey(o) === S.preset) || owners.find((o) => o.kind === "app") || owners[0];
    if (first) prefix.value = presetKey(first);
    const owner = () => owners.find((o) => presetKey(o) === prefix.value);
    const scope = h("select");
    const scoped = () => owner()?.kind === "platform" || (!!naming && hasScope(naming, owner()?.app));
    const scopeManual = h("input", { type: "text", placeholder: T("new scope (e.g. api, otel)"), hidden: true });
    const key = h("input", { type: "text", placeholder: "DATABASE-URL" });
    const raw = h("input", { type: "text", placeholder: T("full secret name") });
    const sameValues = h("input", { type: "checkbox" });
    const envGrid = h("div", { class: "env-grid" });
    const envFields = h("div", { hidden: true }, h("label", { class: "check" }, sameValues, T("Same value in all selected environments")),
      envGrid);
    const commonValue = h("div", {}, h("label", { class: "f" }, T("Value")), ...ed.el);
    const envEditors = new Map();
    const envCards = new Map();
    const mapHint = h("div", { class: "note small", hidden: true },
      T("To create this secret in every environment of the app at once, map the app's vaults in Settings. "),
      h("button", { class: "btn sm", type: "button", onclick: () => { close(null); openSettings(); } }, icon("gear"), T("Settings")));
    const scopeField = h("div", {}, h("label", { class: "f" }, "Scope"), scope, scopeManual);
    const esoFields = h("div", {},
      h("label", { class: "f" }, [T("App-env"), ...(naming?.groups || []).map((g) => g.prefix)].join(" / ")), prefix,
      scopeField,
      h("label", { class: "f" }, T("Key")), key,
      envFields, mapHint);
    const rawFields = h("div", { hidden: true }, h("label", { class: "f" }, T("Secret name")), raw);
    const preview = h("div", { class: "box preview" });
    const notes = h("div");
    const mappingForPrefix = () => {
      const o = owner();
      if (o?.kind !== "app") return null;
      const app = compareApps.find((a) => a.app === o.app && a.envs.some((e) => e.env === o.env));
      return app ? { app: app.app, envs: app.envs } : null;
    };
    const renderEnvironments = () => {
      const mapping = mappingForPrefix();
      envCards.clear();
      envGrid.replaceChildren();
      if (!mapping) return;
      for (const entry of mapping.envs) {
        const checkbox = h("input", { type: "checkbox", checked: entry.env === owner().env });
        const editorKey = `${mapping.app}/${entry.env}`;
        let editor = envEditors.get(editorKey);
        if (!editor) {
          editor = valueEditor();
          envEditors.set(editorKey, editor);
        }
        const valueArea = h("div", { class: "env-value" }, ...editor.el);
        const card = h("div", { class: "card env-option" },
          h("label", { class: "env-label" }, checkbox,
            h("span", { class: "env-name" }, entry.env),
            h("span", { class: "env-vault" }, entry.vault)),
          valueArea);
        envCards.set(entry.env, { entry, checkbox, editor, card, valueArea });
        checkbox.addEventListener("change", update);
        envGrid.append(card);
      }
    };
    const fillScopes = () => {
      scope.replaceChildren(...scopesFor(owner()).map((s) => h("option", { value: s }, s)), h("option", { value: "__manual" }, T("+ new scope…")));
      renderEnvironments();
      update();
    };
    const scopeValue = () => (scope.value === "__manual" ? scopeManual.value.trim() : scope.value);
    const selectedEnvs = () => [...envCards.values()].filter(({ checkbox }) => checkbox.checked);
    // The server builds the names from the naming settings and reads each one back; the page never does.
    const buildNames = async (targets) => (await api("POST", "/api/build-name", { targets, scope: scopeValue(), key: key.value })).names;
    const ownTarget = () => { const o = owner(); return o.kind === "app" ? { app: o.app, env: o.env } : { group: o.id }; };
    let latest = 0;
    const update = async () => {
      const turn = ++latest;
      esoFields.hidden = mode.value !== "eso"; rawFields.hidden = mode.value !== "raw";
      modeTabs.querySelectorAll(".tab").forEach((t) => t.classList.toggle("active", t.dataset.mode === mode.value));
      scopeManual.hidden = scope.value !== "__manual";
      scopeField.hidden = !scoped();
      const mapping = mode.value === "eso" ? mappingForPrefix() : null;
      envFields.hidden = !mapping;
      mapHint.hidden = mode.value !== "eso" || owner()?.kind === "platform" || !!mapping;
      commonValue.hidden = !!mapping && !sameValues.checked;
      for (const { checkbox, card, valueArea } of envCards.values()) {
        card.classList.toggle("selected", checkbox.checked);
        valueArea.hidden = !checkbox.checked || sameValues.checked;
      }
      const selected = mapping ? selectedEnvs() : [];
      const n = raw.value.trim();
      let built = mode.value === "raw" && n ? [{ name: n }] : [];
      if (mode.value === "eso" && owner() && (scopeValue() || !scoped()) && key.value.trim() && (!mapping || selected.length)) {
        try { built = await buildNames(mapping ? selected.map(({ entry }) => ({ app: mapping.app, env: entry.env })) : [ownTarget()]); }
        catch (e) { built = [{ error: e.message }]; }
        if (turn !== latest) return; // something else was typed meanwhile
      }
      const names = built.filter((b) => b.name).map((b) => b.name);
      preview.replaceChildren(...(names.length ? names.map((name) => h("div", {}, name))
        : [h("span", { class: "muted" }, mapping && !selected.length ? T("Select at least one environment.") : T("Name preview"))]));
      const msgs = [...new Set(built.filter((b) => b.error).map((b) => M(b.error)))].map((m) => ["err", m]);
      if (names.some((name) => !/^[0-9A-Za-z-]{1,127}$/.test(name))) msgs.push(["err", T("Invalid name: letters, digits and '-' only (at most 127).")]);
      const local = mapping ? built.filter((b, i) => b.name && selected[i]?.entry.vault === S.vault.name) : built.filter((b) => b.name);
      if (local.some((b) => existing.has(b.name))) msgs.push(["", T("One of these names already exists — saving creates a NEW VERSION.")]);
      if (local.some((b) => deletedNames.has(b.name))) msgs.push(["err", T("One of these names is soft-deleted. Recover or purge it from the Deleted tab first.")]);
      const apps = built.map((b) => b.eso).filter((e) => e?.kind === "app");
      if (apps.length) {
        msgs.push(["", T`.NET key: ${apps[0].dotnet_key}`]);
        const overrides = ({ eso: e }) => e?.kind === "app" && !isShared(e)
          && S.data.secrets.some((s) => isShared(s.eso) && ofApp(e.app, e.env)(s.eso) && s.eso.path === e.path);
        if (local.some(overrides)) msgs.push(["", T`The same key exists in the ${naming.shared_scope} scope; this value will override it.`]);
      }
      notes.replaceChildren(...msgs.map(([c, m]) => h("div", { class: "note " + c }, m)));
    };
    prefix.addEventListener("change", fillScopes);
    scope.addEventListener("change", update);
    let typing;
    [scopeManual, key, raw].forEach((x) => x.addEventListener("input", () => { clearTimeout(typing); typing = setTimeout(update, 120); }));
    sameValues.addEventListener("change", update);
    fillScopes();

    add(box, h("h3", {}, T("New secret")),
      target(),
      naming ? modeTabs : null, esoFields, rawFields, preview, notes,
      commonValue,
      h("div", { class: "actions" }, h("button", { class: "btn", onclick: () => close(null) }, T("Cancel")),
        h("button", { class: "btn primary", onclick: async () => {
          const single = (n) => {
            if (!n || !/^[0-9A-Za-z-]{1,127}$/.test(n)) return toast(T("Enter a valid name."), true);
            if (deletedNames.has(n)) return toast(T("The name is soft-deleted; recover or purge it first."), true);
            if (!ed.value) return toast(T("The value cannot be empty."), true);
            close({ targets: [{ name: n, value: ed.value, vault: S.vault.name, env: null }], exists: existing.has(n) });
          };
          if (mode.value === "raw") return single(raw.value.trim());
          if (!owner() || (scoped() && !scopeValue()) || !key.value.trim()) return toast(T("Enter a scope and a config path."), true);
          const mapping = mappingForPrefix();
          const selected = mapping ? selectedEnvs() : [];
          if (mapping && !selected.length) return toast(T("Select at least one environment."), true);
          let built;
          try { built = await buildNames(mapping ? selected.map(({ entry }) => ({ app: mapping.app, env: entry.env })) : [ownTarget()]); }
          catch (e) { return toast(e.message, true); }
          const wrong = built.find((b) => b.error);
          if (wrong) return toast(M(wrong.error), true);
          if (!mapping) return single(built[0].name);
          const targets = [];
          for (const [i, { entry, editor }] of selected.entries()) {
            const name = built[i].name;
            if (entry.vault === S.vault.name && deletedNames.has(name))
              return toast(T`${name} is soft-deleted; recover or purge it first.`, true);
            const value = sameValues.checked ? ed.value : editor.value;
            if (!value) return toast(T`Enter a value for ${entry.env}.`, true);
            targets.push({ name, value, vault: entry.vault, env: entry.env });
          }
          close({ targets, exists: targets.some((t) => t.vault === S.vault.name && existing.has(t.name)) });
        } }, T("Save"))));
    setTimeout(() => (naming ? key : raw).focus());
  });
  if (!res) return;
  const targets = res.targets;
  const c = await confirmDialog({
    title: targets.length === 1 ? (res.exists ? T`New version: ${targets[0].name}` : T`Create: ${targets[0].name}`)
      : T`Create secrets in ${targets.length} environments`,
    names: targets.map((t) => `${t.env || T("selected env")} · ${t.vault} · ${t.name}`),
    okText: T("Save"),
    prod: false,
  });
  if (!c) return;

  const vaultNames = [...new Set(targets.map((t) => t.vault))];
  const statuses = [];
  try {
    for (const vault of vaultNames) {
      statuses.push(await api("GET", `/api/vaults/${enc(vault)}/write-status`));
    }
  } catch (e) { toast(e.message, true); return; }

  const confirmations = new Map();
  for (const status of statuses.filter((x) => x.confirm)) {
    const names = targets.filter((t) => t.vault === status.vault).map((t) => t.name);
    const prodConfirmation = await confirmDialog({
      title: T("Write to this vault?"),
      names,
      okText: T("Write"),
      danger: true,
      vaultName: status.vault,
      prod: true,
    });
    if (!prodConfirmation) return;
    confirmations.set(status.vault, prodConfirmation);
  }

  let success = 0;
  let firstCurrentName = null;
  for (const target of targets) {
    try {
      const opts = confirmations.has(target.vault) ? confirmations.get(target.vault) : {};
      await api("PUT", `/api/vaults/${enc(target.vault)}/secrets/${enc(target.name)}`,
        { value: target.value }, opts);
      success++;
      if (target.vault === S.vault.name) firstCurrentName ||= target.name;
    } catch (e) {
      toast(`${target.name}: ${e.message}`, true);
    }
  }
  if (success) {
    toast(T`${success}/${targets.length} secrets saved.`);
    await loadSecrets(false);
    if (firstCurrentName) {
      await openSecret(firstCurrentName);
      offerSync(firstCurrentName);
    }
  }
}

// ---- ESO force-sync -------------------------------------------------------
// The clusters a search could not look at, or not completely.
const missed = (r) => [
  r.unreachable.length ? h("div", { class: "note" }, T`Could not be reached: ${r.unreachable.join(", ")}. The VPN may be off.`) : null,
  r.denied.length ? h("div", { class: "note" }, T`You may not list all secret stores in: ${r.denied.join(", ")}. Something may be missing here.`) : null,
].filter(Boolean);

async function loadEso(name, box, options = {}) {
  const again = (opts, text) => h("button", { class: "btn sm", onclick: () => loadEso(name, box, opts) }, text);
  box.replaceChildren(h("div", { class: "muted" }, T("Searching with kubectl…")));
  let r;
  try { r = await api("GET", vpath(`/externalsecrets?${new URLSearchParams({ name, ...options })}`)); }
  catch (e) { box.replaceChildren(h("div", { class: "note err" }, e.message)); return; }
  if (r.choose) {
    let pick = r.contexts[0];
    box.replaceChildren(h("p", {}, T("Several clusters read this vault. Which one should kvm look in? It remembers your answer.")),
      ...r.contexts.map((c) => h("label", { class: "check" }, h("input", { type: "radio", name: "cluster", checked: c === pick, onchange: () => { pick = c; } }), h("span", { class: "mono" }, c))),
      h("button", { class: "btn sm primary", onclick: async () => {
        try { await api("PUT", "/api/vault-context", { vault: S.vault.name, context: pick }); } catch (e) { toast(e.message, true); return; }
        loadEso(name, box);
      } }, T("Look here")), ...missed(r));
    return;
  }
  if (!r.items.length) {
    const text = M(r.detail) || (r.contexts.length ? T`Nothing in ${r.contexts.join(", ")} reads this secret.` : "");
    box.replaceChildren(...(text ? [h("div", { class: "muted small" }, text)] : []), ...missed(r),
      again({ refresh: true, choose: true }, T("Look for clusters again")));
    return;
  }
  box.replaceChildren(...r.items.map((es) => {
    const st = h("span", { class: "badge " + (es.ready === "True" ? "on" : "off"), title: es.message || "" }, es.reason || es.ready || "?");
    return h("div", { class: "row" },
      h("div", {}, h("div", { class: "mono" }, `${es.context}/${es.namespace}/${es.name}`),
        h("div", { class: "muted small" }, T("Kubernetes secret: "), h("span", { class: "mono" }, es.target))), st,
      h("div", { class: "spacer" }),
      h("button", { class: "btn sm", onclick: async (ev) => {
        const confirmation = await confirmDialog({
          title: "ExternalSecret force-sync",
          body: T`${es.namespace}/${es.name} will be re-synced.`,
          okText: "Force-sync",
        });
        if (!confirmation) return;
        ev.target.disabled = true;
        try {
          const s = await api("POST", vpath("/force-sync"),
            { context: es.context, namespace: es.namespace, name: es.name, secret: name }, confirmation);
          st.textContent = s.reason || s.ready; st.className = "badge " + (s.ready === "True" ? "on" : "off");
          toast(`Force-sync: ${es.namespace}/${es.name} → ${s.reason || s.ready}`, s.ready !== "True");
        } catch (e) { toast(e.message, true); }
        ev.target.disabled = false;
      } }, "Force-sync"));
  }), h("div", { class: "muted" }, T("Note: pods using envFrom see the new value after a rollout.")), ...missed(r),
    again({ refresh: true, choose: true }, T("Look in another cluster")));
}

// After a change: kvm goes to a cluster only when asked.
function offerSync(name) {
  const box = $("#eso-box");
  if (!box) return;
  box.replaceChildren(h("div", { class: "note" }, T("Kubernetes takes the new value over at its next sync. To sync now, find it in the cluster.")),
    h("button", { class: "btn sm primary", onclick: () => loadEso(name, box) }, T("Find in cluster")));
  box.scrollIntoView({ behavior: "smooth", block: "center" });
}

// ---- deleted view ---------------------------------------------------------
async function renderDeleted() {
  $("#secret-table").hidden = true; $("#bulk-bar").hidden = true;
  const tbody = $("#deleted-table tbody");
  if (!S.deleted) {
    $("#list-hint").hidden = false; $("#list-hint").textContent = T("Loading deleted secrets…");
    $("#deleted-table").hidden = true;
    try { S.deleted = await api("GET", vpath("/deleted")); }
    catch (e) { toast(e.message, true); S.deleted = []; }
    if (S.view !== "deleted") return;
  }
  const m = matcher();
  const rows = S.deleted.filter((d) => m(d.name));
  $("#count").textContent = T`${rows.length} deleted`;
  $("#list-hint").hidden = rows.length > 0; $("#list-hint").textContent = T("No deleted secrets.");
  $("#deleted-table").hidden = !rows.length;
  const purgeBlocked = S.vault.purge_protection;
  tbody.replaceChildren(...rows.map((d) => h("tr", {},
    h("td", { class: "name" }, d.name), h("td", { class: "muted" }, fmt(d.deleted_on)), h("td", { class: "muted" }, fmt(d.purge_on)),
    h("td", {}, h("div", { class: "row" },
      h("button", { class: "btn sm", onclick: () => recover(d.name) }, T("Recover")),
      h("button", { class: "btn sm danger", disabled: purgeBlocked, title: purgeBlocked ? T("Purge protection is on") : "",
        onclick: () => purge(d.name) }, T("Purge")))))));
}

async function recover(name) {
  const r = await confirmDialog({ title: T`Recover: ${name}`, okText: T("Recover") });
  if (!r) return;
  try {
    await api("POST", vpath(`/deleted/${enc(name)}/recover`), undefined, r);
    toast(T`${name} recovered.`);
    S.deleted = null; await loadSecrets(false);
  } catch (e) { toast(e.message, true); }
}

async function purge(name) {
  const r = await confirmDialog({ title: T`Purge: ${name}`, danger: true, always: true, okText: T("Purge"), require: isProd() ? null : name,
    body: T("Purge cannot be undone. All versions are deleted permanently.") });
  if (!r) return;
  try {
    await api("DELETE", vpath(`/deleted/${enc(name)}`), undefined, r);
    toast(T`${name} purged.`);
    S.deleted = null; render();
  } catch (e) { toast(e.message, true); }
}

// ---- env comparison -------------------------------------------------------
const CELL = {
  ok: () => h("span", { class: "ok-text" }, "✓"),
  disabled: () => h("span", { class: "badge off" }, T("disabled")),
  missing: () => h("span", { class: "miss" }, T("✗ missing")),
  error: () => h("span", { class: "muted", title: T("Vault could not be listed") }, "?"),
};
const CELL_MD = { ok: "✓", disabled: T("disabled"), missing: T("✗ missing"), error: "?" };

async function openCompare() {
  if (S.settings && !(await leaveSettings())) return;
  S.settings = false; S.compare = true; closeDrawer(); showVault();
  if (!S.cmpApps.length) {
    try { S.cmpApps = await api("GET", "/api/compare/apps"); } catch (e) { toast(e.message, true); return; }
  }
  if (!S.cmpApps.length) {
    $("#cmp-app").replaceChildren(); $("#cmp-base").replaceChildren(); $("#cmp-summary").replaceChildren();
    $("#cmp-body").replaceChildren(h("div", { class: "note" },
      h("p", {}, T("No apps are set up yet. The comparison needs to know which vault each environment of an app uses.")),
      h("button", { class: "btn primary", onclick: () => openSettings() }, icon("gear"), T("Open Settings"))));
    return;
  }
  const lastApp = localStorage.getItem("kvm-cmp-app");
  const app = S.cmpApps.find((a) => a.app === lastApp) || S.cmpApps[0];
  $("#cmp-app").replaceChildren(...S.cmpApps.map((a) => h("option", { value: a.app }, a.app)));
  $("#cmp-app").value = app.app;
  fillBase(app, localStorage.getItem("kvm-cmp-base-" + app.app));
  runCompare(false);
}

function closeCompare() { S.compare = false; showVault(); }

function fillBase(app, pick) {
  $("#cmp-base").replaceChildren(...app.envs.map((e) => h("option", { value: e.env }, `${e.env}  (${e.vault})`)));
  $("#cmp-base").value = app.envs.some((e) => e.env === pick) ? pick : app.envs[0].env;
}

async function runCompare(refresh) {
  const app = $("#cmp-app").value, base = $("#cmp-base").value;
  localStorage.setItem("kvm-cmp-app", app); localStorage.setItem("kvm-cmp-base-" + app, base);
  $("#cmp-body").replaceChildren(h("div", { class: "placeholder" }, T("Reading vault metadata…")));
  $("#cmp-summary").replaceChildren();
  try {
    const q = new URLSearchParams({ app, base, ...(refresh ? { refresh: "true" } : {}) });
    const r = await api("GET", `/api/compare?${q}`);
    if ($("#cmp-app").value !== app || $("#cmp-base").value !== base) return;
    S.cmp = r;
    if (!r.scopes.includes(S.cmpScope)) S.cmpScope = r.scopes[0] || null;
  } catch (e) { toast(e.message, true); $("#cmp-body").replaceChildren(h("div", { class: "note err" }, e.message)); return; }
  renderCompare();
}

// Scope filter and "only missing" are applied client-side on the full report.
function cmpView() {
  const r = S.cmp;
  const inScope = (x) => S.cmpMode !== "scope" || x.scope === S.cmpScope;
  const others = r.envs.filter((e) => !e.base).map((e) => e.env);
  const bad = (x) => others.some((env) => ["missing", "disabled"].includes(x.cells[env]))
    || x.cells[r.base] === "disabled";
  const rows = r.rows.filter(inScope);
  const extra = r.extra.filter(inScope);
  const envs = r.envs.map((e) => ({
    ...e,
    total: rows.concat(extra).filter((x) => ["ok", "disabled"].includes(x.cells[e.env])).length,
    missing: e.base ? 0 : rows.filter((x) => x.cells[e.env] === "missing").length,
    disabled: rows.concat(extra).filter((x) => x.cells[e.env] === "disabled").length,
  }));
  return {
    envs, base: r.base,
    rows: S.cmpOnlyMissing ? rows.filter(bad) : rows, allRows: rows.length,
    extra, // every key outside base is by definition missing in base
    scopeLabel: S.cmpMode === "scope" ? T`scope: ${S.cmpScope}` : T("all secrets"),
  };
}

function renderCompare() {
  const r = S.cmp;
  if (!r) return;
  const scoped = hasScope(r.naming, r.app);
  if (!scoped) S.cmpMode = "all";
  $('[data-cmp-mode="scope"]').hidden = !scoped;
  $("#cmp-scope").hidden = S.cmpMode !== "scope";
  document.querySelectorAll("[data-cmp-mode]").forEach((t) => t.classList.toggle("active", t.dataset.cmpMode === S.cmpMode));
  $("#cmp-scope").replaceChildren(...r.scopes.map((s) => h("option", { value: s, selected: s === S.cmpScope }, s)));
  const v = cmpView();
  $("#cmp-summary").replaceChildren(...v.envs.map((e) => h("div", { class: "card cmp-card" + (e.base ? " on" : "") },
    h("div", {}, h("span", { class: "env" }, `${r.app}-${e.env}`), e.base ? h("span", { class: "badge k2", style: "margin-left:6px" }, T("base")) : null),
    h("div", { class: "vault" }, e.vault),
    e.error ? h("div", { class: "note err" }, M(e.error))
      : h("div", { class: "nums" }, h("span", {}, T`${e.total} secret`),
        e.base ? null : h("span", { class: e.missing ? "miss" : "ok-text" }, e.missing ? T`${e.missing} missing` : T("none missing")),
        e.disabled ? h("span", { class: "badge off" }, T`${e.disabled} disabled`) : null))));
  const table = (rows) => h("table", { class: "grid cmp" },
    h("thead", {}, h("tr", {}, h("th", {}, scoped ? "Secret (<scope>--<config-path>)" : "Secret"),
      v.envs.map((e) => h("th", { class: "cell" }, e.env + (e.base ? T(" (base)") : ""))))),
    h("tbody", {}, rows.map((x) => h("tr", {},
      h("td", {}, h("span", { class: "name" },
        x.scope && h("span", { class: "badge " + (x.scope === r.naming.shared_scope ? "k2" : "k1"), style: "margin-right:6px" }, x.scope), x.path)),
      v.envs.map((e) => h("td", { class: "cell" }, CELL[x.cells[e.env]]()))))));
  $("#cmp-body").replaceChildren(
    h("div", { class: "cmp-h" }, T`Base (${r.base}) secrets — ${v.scopeLabel}: `,
      S.cmpOnlyMissing ? T`${v.rows.length} missing/disabled of ${v.allRows}` : `${v.allRows}`),
    v.rows.length ? table(v.rows) : h("div", { class: "placeholder" },
      v.allRows ? T("Every base secret exists in the other envs. ✓") : T("The base env has no secrets in this scope.")),
    h("div", { class: "cmp-h" }, T`Not in base (${r.base}): ${v.extra.length}`),
    v.extra.length ? table(v.extra) : h("div", { class: "placeholder" }, T("None.")));
}

function compareMarkdown() {
  const r = S.cmp, v = cmpView();
  const head = `| Secret | ${v.envs.map((e) => e.env + (e.base ? T(" (base)") : "")).join(" | ")} |\n|---|${v.envs.map(() => "---").join("|")}|`;
  const line = (x) => `| \`${x.key}\` | ${v.envs.map((e) => CELL_MD[x.cells[e.env]]).join(" | ")} |`;
  const out = [
    T`## ${r.app} secret comparison — base: ${r.base} (${v.scopeLabel})`,
    "", T`_${new Date().toLocaleString(DATES)} · secret names only, compared by scope and key_`, "",
    T("| Env | Vault | Secrets | Missing (vs base) | Disabled |"), "|---|---|---|---|---|",
    ...v.envs.map((e) => `| ${r.app}-${e.env}${e.base ? T(" (base)") : ""} | ${e.vault} | ${e.error ? T("error: ") + M(e.error) : e.total} | ${e.base ? "—" : e.missing} | ${e.disabled} |`),
    "", T`### Base (${r.base}) secrets${S.cmpOnlyMissing ? T(" — missing / disabled") : ""}`, "",
    ...(v.rows.length ? [head, ...v.rows.map(line)] : [T("None missing. ✓")]),
    "", T`### Not in base (${r.base})`, "",
    ...(v.extra.length ? [head, ...v.extra.map(line)] : [T("None.")]),
  ];
  return out.join("\n");
}

// ---- wiring ---------------------------------------------------------------
let searchTimer;
$("#sub-select").addEventListener("change", (e) => selectSub(e.target.value));
$("#btn-compare").addEventListener("click", () => (S.compare ? closeCompare() : openCompare()));
$("#cmp-close").addEventListener("click", closeCompare);
$("#cmp-app").addEventListener("change", (e) => {
  const app = S.cmpApps.find((a) => a.app === e.target.value);
  fillBase(app, localStorage.getItem("kvm-cmp-base-" + app.app));
  runCompare(false);
});
$("#cmp-base").addEventListener("change", () => runCompare(false));
$("#cmp-refresh").addEventListener("click", () => runCompare(true));
$("#cmp-scope").addEventListener("change", (e) => { S.cmpScope = e.target.value; renderCompare(); });
$("#cmp-only-missing").addEventListener("change", (e) => { S.cmpOnlyMissing = e.target.checked; renderCompare(); });
document.querySelectorAll("[data-cmp-mode]").forEach((t) => t.addEventListener("click", () => {
  S.cmpMode = t.dataset.cmpMode; renderCompare();
}));
$("#cmp-md").addEventListener("click", async () => {
  if (!S.cmp) return;
  try { await copyText(compareMarkdown()); toast(T("Report copied to the clipboard as Markdown.")); }
  catch (e) { toast(e.message, true); }
});
$("#search").addEventListener("input", (e) => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => { S.query = e.target.value; render(); }, 120);
});
$("#regex").addEventListener("change", (e) => { S.regex = e.target.checked; render(); });
$("#status-filter").addEventListener("change", (e) => { S.status = e.target.value; render(); });
$("#btn-refresh").addEventListener("click", async () => { S.deleted = null; await loadSecrets(true); toast(T("Metadata refreshed.")); });
$("#btn-new").addEventListener("click", newSecret);
$("#save-filter").addEventListener("click", saveFilter);
$("#hide-filters").addEventListener("click", () => showFilters(false));
$("#show-filters").addEventListener("click", () => showFilters(true));
$("#vault-mark").addEventListener("click", () => { S.ask = !S.ask; S.markPick = null; renderMark(); });
$("#bulk-clear").addEventListener("click", () => { S.selected.clear(); render(); });
document.querySelectorAll("[data-bulk]").forEach((b) => b.addEventListener("click", () => bulk(b.dataset.bulk)));
document.querySelectorAll(".tab[data-view]").forEach((t) => t.addEventListener("click", () => {
  S.view = t.dataset.view; closeDrawer(); showVault();
}));
document.querySelectorAll("#secret-table th.sortable").forEach(pressable);
document.querySelectorAll("#secret-table th.sortable").forEach((th) => th.addEventListener("click", () => {
  const key = th.dataset.sort;
  S.sort = { key, dir: S.sort.key === key ? -S.sort.dir : 1 };
  render();
}));
$("#select-all").addEventListener("change", (e) => {
  const rows = filtered() || [];
  rows.forEach((r) => (e.target.checked ? S.selected.add(r.name) : S.selected.delete(r.name)));
  render();
});
document.addEventListener("keydown", (e) => {
  if (e.key === "/" && document.activeElement.tagName !== "INPUT" && document.activeElement.tagName !== "TEXTAREA" && !$("#modal-root").children.length) {
    e.preventDefault(); $("#search").focus();
  }
  if (e.key === "Escape" && !$("#modal-root").children.length && S.open) closeDrawer();
});

api("GET", "/api/state").then((s) => { if (!S.data) { S.state = s; showVault(); } }).catch((e) => toast(e.message, true));
loadSubs();

// ---- how the names are built --------------------------------------------------
// The user explains one real name: what is the app, the environment, the service and the key. Saves in the file at once.
async function explainNames(app) {
  if (!S.vault || !S.data) return toast(T("Open a vault on the left first. kvm needs its secret names."), true);
  if (settingsDirty()) return toast(T("Save or discard your other changes first."), true);
  const vault = S.vault.name;
  const ask = (body) => api("POST", "/api/layout", { vault, app, ...body });
  let st;
  try { st = await ask({}); } catch (e) { return toast(e.message, true); }
  const ROLES = [["app", T("App")], ["env", T("Environment")], ["scope", T("Service (scope)")], ["key", T("Key")]];
  const say = (e) => (e.kind !== "app" ? T("not an app's secret, stays as it is")
    : [[T("App"), e.app], [T("Environment"), e.env], [T("Service"), e.scope], [T("Key"), e.path]].filter(([, v]) => v).map(([k, v]) => `${k}: ${v}`).join(" · "));
  const saved = await modal((box, close) => {
    box.classList.add("wide");
    const name = h("input", { type: "text", class: "mono", list: "example-names", value: st.name, placeholder: "shop-test--api--Key", spellcheck: "false", "aria-label": T("Example name") });
    const parts = h("div", { class: "pieces" }), result = h("div", { class: "naming-preview" });
    const save = h("button", { class: "btn primary", onclick: async () => {
      if (st.regex && !(await confirmDialog({ title: T("Replace the regex?"), prod: false, okText: T("Replace"),
        body: T("Your settings file reads the names with a regex. Saving this removes it and uses what you chose here.") }))) return;
      try { S.state = await api("PUT", "/api/layout", { vault, name: st.name, pieces: st.pieces, own: st.own, replace: st.regex }); close(true); }
      catch (e) { toast(e.message, true); }
    } }, T("Save"));
    let turn = 0;
    const load = async (body) => {
      const mine = ++turn;
      try { const next = await ask(body); if (mine === turn) { st = next; draw(); } } catch (e) { toast(e.message, true); }
    };
    const choose = (i, role) => {
      st.pieces[i].role = role;
      if (role === "key") st.pieces.slice(i + 1).forEach((p) => { p.role ||= "join"; });
      load({ name: st.name, pieces: st.pieces, own: st.own });
    };
    const forWhom = h("div", { class: "for-whom" });
    const draw = () => {
      parts.replaceChildren(...st.pieces.map((p, i) => h("div", { class: "piece" + (p.role === "join" ? " joined" : "") },
        h("div", { class: "mono" }, p.dash, h("b", {}, p.text)),
        h("select", { "aria-label": p.text, onchange: (e) => choose(i, e.target.value) },
          h("option", { value: "", selected: !p.role }, T("choose…")),
          ROLES.map(([v, text]) => h("option", { value: v, selected: p.role === v }, text)),
          i ? h("option", { value: "join", selected: p.role === "join" }, T("same as before")) : null))));
      const pick = (own, text) => h("label", { class: "check" }, h("input", { type: "radio", name: "for-whom", checked: st.own === own,
        onchange: () => load({ name: st.name, pieces: st.pieces, own }) }), text);
      forWhom.replaceChildren(...(st.app ? [pick(true, T`Only ${st.app}`), pick(false, T("Every app that has no names of its own"))] : []));
      result.replaceChildren();
      if (st.error) add(result, h("div", { class: "note" }, M(st.error)));
      else if (st.samples.length) add(result, h("div", { class: "f" }, T("kvm will then read names of this vault like this:")),
        h("table", {}, st.samples.map((x) => h("tr", {}, h("td", { class: "mono" }, x.name), h("td", { class: "muted" }, say(x.eso))))));
      save.disabled = !!st.error || !st.name;
    };
    let typing;
    name.addEventListener("input", () => { clearTimeout(typing); typing = setTimeout(() => load({ name: name.value.trim() || " " }), 200); });
    add(box, h("h3", {}, T`How are the secret names of ${app} built?`),
      h("p", { class: "muted" }, st.name ? T("kvm picked a name from this vault. Say what its parts are, or take another name.")
        : T("Pick a name from this vault or type one, then say what its parts are.")),
      name, h("datalist", { id: "example-names" }, S.data.secrets.map((s) => h("option", { value: s.name }))),
      parts, forWhom, result,
      h("div", { class: "actions" }, h("button", { class: "btn", onclick: () => close(false) }, T("Cancel")), save));
    draw();
  });
  if (!saved) return;
  S.settings = false; S.cmpApps = [];
  await loadSecrets(false);
  toast(T("Saved. kvm now sorts your secrets by app and environment."));
}

// ---- settings ---------------------------------------------------------------
// Edits apps (app -> env -> vault), production guards, kube contexts and the naming in kvm.yaml.
const clone = (v) => JSON.parse(JSON.stringify(v));
const draftJSON = () => JSON.stringify(S.set?.draft);
const settingsDirty = () => !!S.set && draftJSON() !== JSON.stringify(S.set.saved);

async function openSettings() {
  if (S.settings) return;
  S.compare = false; S.settings = true; closeDrawer(); showVault();
  const view = $("#settings-view");
  view.replaceChildren(h("div", { class: "placeholder" }, T("Loading settings…")));
  try {
    const st = await api("GET", "/api/settings");
    S.set = { ...st, saved: clone(st.config), draft: clone(st.config) };
  } catch (e) { view.replaceChildren(h("div", { class: "note err" }, e.message)); return; }
  renderSettings();
}

async function leaveSettings() {
  if (settingsDirty()) {
    const ok = await confirmDialog({ title: T("Discard changes?"), body: T("Your changes to the settings are not saved yet."),
      okText: T("Discard changes"), cancelText: T("Keep editing"), danger: true, prod: false });
    if (!ok) return false;
  }
  return true;
}

async function closeSettings() {
  if (!(await leaveSettings())) return;
  S.settings = false; showVault();
}

// Vault names for the inputs: the ones listed in this subscription plus those already in the settings.
function vaultOptions() {
  const names = new Set(S.vaults.map((v) => v.name));
  const d = S.set.draft;
  for (const a of d.apps) for (const e of a.envs) if (e.vault) names.add(e.vault);
  for (const v of [...d.prod_vaults, ...d.non_prod_vaults, ...Object.keys(d.kube_contexts)]) names.add(v);
  return h("datalist", { id: "vault-names" }, [...names].sort().map((n) => h("option", { value: n })));
}

// The protection was switched while the page is open: the draft stays, the file's hash is new.
async function refreshSettingsFile() {
  const st = await api("GET", "/api/settings");
  S.set.sha = st.sha; S.set.exists = st.exists;
  renderSettings();
}

function renderSettings() {
  const st = S.set, d = st.draft;
  const view = $("#settings-view");
  const rerender = () => renderSettings();
  const changed = () => { save.disabled = !st.writable || !settingsDirty(); discard.disabled = !settingsDirty(); };
  const save = h("button", { class: "btn primary", onclick: saveSettings }, T("Save"));
  const discard = h("button", { class: "btn", onclick: () => { st.draft = clone(st.saved); rerender(); } }, T("Discard changes"));
  const section = (id, title, text, ...body) => h("section", { class: "card set-section", id }, h("h3", {}, title), h("p", { class: "muted" }, text), body);
  const toggle = (key, text) => h("label", { class: "check set-toggle" },
    h("input", { type: "checkbox", checked: d[key] ?? true, onchange: (e) => { d[key] = e.target.checked; rerender(); } }), text);
  const on = (key) => d[key] ?? true;

  const legacy = st.legacy?.found && !st.exists ? h("div", { class: "note" },
    h("p", {}, T("Settings from the earlier tools (ops-portal / opskit) were found. Import them to get started; nothing is written until you save.")),
    h("div", { class: "muted small mono" }, st.legacy.path),
    h("button", { class: "btn primary", onclick: importLegacy }, T("Import earlier settings"))) : null;

  // ---- vaults
  const names = new Set([...S.vaults.map((v) => v.name), ...d.prod_vaults, ...d.non_prod_vaults, ...d.apps.flatMap((a) => a.envs.map((e) => e.vault))]);
  names.delete("");
  const markRow = (vault) => {
    const env = st.prod_envs?.[vault];
    const value = d.prod_vaults.includes(vault) ? "prod" : d.non_prod_vaults.includes(vault) ? "test" : null;
    const pick = async (v) => {
      const typed = v === "test" ? await askForPGP(vault, st.pgp_envs?.[vault]) : "";
      if (typed === null) return rerender();
      if (typed) (st.confirmed ||= []).push(typed);
      const without = (list) => list.filter((x) => x !== vault);
      d.prod_vaults = v === "prod" ? [...without(d.prod_vaults), vault] : without(d.prod_vaults);
      d.non_prod_vaults = v === "test" ? [...without(d.non_prod_vaults), vault] : without(d.non_prod_vaults);
      rerender();
    };
    return h("div", { class: "mark-row" },
      h("div", {}, h("div", { class: "mono" }, vault),
        !value ? h("div", { class: "muted small" }, T("not chosen yet, counts as production"))
          : env && value === "prod" ? h("div", { class: "muted small" }, prodNote(env)) : null),
      seg(vault, value, pick));
  };
  const protection = S.state.prod_confirmation
    ? [h("span", { class: "muted" }, T("kvm asks for the vault's name before it changes a production vault.")),
      h("button", { class: "btn sm", onclick: turnProtectionOff }, T("Turn it off…"))]
    : null; // the bar on top says so, and turns it on

  // ---- filters
  const filters = d.filters || [];
  const filterRow = (f, i) => h("div", { class: "set-row filter-row" },
    h("input", { type: "text", class: "vault-in filter-match", value: plainMatch(f.match), placeholder: "mail", "aria-label": T("Names that start with"), spellcheck: "false",
      oninput: (e) => { f.match = e.target.value.trim(); changed(); } }),
    h("input", { type: "text", class: "env-in wide filter-label", value: f.label || "", placeholder: T("name of the button"), "aria-label": T("Name of the button"),
      oninput: (e) => { f.label = e.target.value; changed(); } }),
    h("label", { class: "check" }, h("input", { type: "checkbox", checked: !f.hidden, onchange: (e) => { f.hidden = !e.target.checked; changed(); } }), T("Show")),
    xButton(T("Remove"), () => { d.filters = filters.filter((_, k) => k !== i); rerender(); }));

  // ---- apps
  const exampleName = (app) => (d.naming?.regex && !d.naming.apps?.[app.app] ? T("as the settings file says")
    : layoutOf({ template: d.naming?.template || "{app}-{env}--{scope}--{key}", apps: d.naming?.apps }, app.app)
      .replace("{app}", app.app).replace("{env}", app.envs[0]?.env || "test").replace("{scope}", T("service")).replace("{key}", T("Key")));
  // The vault the other apps use for an environment, when it is the same one.
  const usualVault = (env) => {
    const vaults = new Set(d.apps.flatMap((a) => a.envs).filter((e) => e.env === env && e.vault).map((e) => e.vault));
    return vaults.size === 1 ? [...vaults][0] : "";
  };
  const openApps = st.openApps ||= new Set(); // which rows are open, as long as the page is
  const appCard = (app, ai) => {
    const envRow = (env, ei) => h("div", { class: "set-row" },
      h("input", { type: "text", class: "env-in", value: env.env, placeholder: T("env (test, stage, prod…)"),
        oninput: (e) => { env.env = e.target.value.trim(); changed(); } }),
      h("span", { class: "muted" }, "→"),
      h("input", { type: "text", class: "vault-in", value: env.vault, placeholder: T("Key Vault name"), list: "vault-names",
        oninput: (e) => { env.vault = e.target.value.trim(); changed(); } }),
      h("button", { class: "btn ghost sm", title: T("Move up"), "aria-label": T("Move up"), disabled: ei === 0,
        onclick: () => { [app.envs[ei - 1], app.envs[ei]] = [app.envs[ei], app.envs[ei - 1]]; rerender(); } }, icon("arrow-up")),
      xButton(T("Remove environment"), () => { app.envs.splice(ei, 1); rerender(); }));
    const line = h("summary");
    const fill = () => line.replaceChildren(h("b", {}, app.app || T("new app")), h("span", { class: "mono muted" }, app.app && exampleName(app)),
      h("span", { class: "muted" }, app.envs.map((e) => e.env).filter(Boolean).join(" · ")));
    fill();
    return h("details", { class: "card set-card", open: openApps.has(app), oninput: fill,
      ontoggle: (e) => openApps[e.target.open ? "add" : "delete"](app) }, line,
      h("div", { class: "set-row" },
        h("input", { type: "text", class: "app-in", value: app.app, placeholder: T("app name, e.g. shop"),
          oninput: (e) => { app.app = e.target.value.trim(); changed(); } }),
        h("div", { class: "spacer" }),
        h("button", { class: "btn ghost sm err-text", onclick: () => { d.apps.splice(ai, 1); delete d.naming?.apps?.[app.app]; rerender(); } }, T("Remove app"))),
      st.saved.apps.some((a) => a.app === app.app) ? h("div", { class: "set-row app-names" }, h("span", { class: "muted small" }, T("Names: ")),
        h("button", { class: "btn sm", onclick: () => explainNames(app.app) }, T("Change…"))) : null,
      app.envs.map(envRow),
      h("button", { class: "btn sm", onclick: () => { app.envs.push({ env: "", vault: "" }); rerender(); } }, icon("plus"), T("Add environment")));
  };

  // ---- clusters: what the settings say, and what a search found. Only Save writes it down.
  const written = st.saved.kube_contexts, search = st.clusters;
  const clusterRow = (vault) => {
    const found = (search?.vaults[vault] || []).map((r) => r.context), now = d.kube_contexts[vault] || "";
    const choices = [...new Set([written[vault], now, ...found])].filter(Boolean);
    const looked = search && ![...search.unreachable, ...search.denied].includes(written[vault]);
    const note = !written[vault] ? "" : found.length && !found.includes(written[vault]) ? T`found in: ${found.join(", ")}`
      : looked && !found.length ? T("no store that reads it was found there") : "";
    const pick = (e) => { if (e.target.value) d.kube_contexts[vault] = e.target.value; else delete d.kube_contexts[vault]; changed(); };
    return h("div", { class: "mark-row" },
      h("div", {}, h("div", { class: "mono" }, vault), note ? h("div", { class: "muted small" }, note) : null),
      !choices.length ? h("span", { class: "muted" }, T("not found"))
        : written[vault] && choices.length === 1 ? h("span", { class: "mono" }, now)
          : h("select", { "aria-label": T`Cluster of ${vault}`, onchange: pick },
            written[vault] ? null : h("option", { value: "" }, T("Choose…")),
            choices.map((c) => h("option", { value: c, selected: c === now }, c))));
  };
  const clusterRows = [...new Set([...Object.keys(written), ...Object.keys(d.kube_contexts), ...(search ? [...names, ...Object.keys(search.vaults)] : [])])].sort().map(clusterRow);
  const findClusters = async () => {
    st.searching = true; rerender();
    try {
      st.clusters = await api("GET", "/api/clusters");
      // One cluster and nothing chosen: put it in for review.
      for (const [vault, found] of Object.entries(st.clusters.vaults)) if (found.length === 1) st.draft.kube_contexts[vault] ||= found[0].context;
    } catch (e) { toast(e.message, true); }
    st.searching = false;
    if (S.settings && S.set === st) renderSettings();
  };

  view.replaceChildren();
  add(view,
    h("div", { class: "vault-head" },
      h("div", { class: "vault-id" }, h("h2", {}, T("Settings")), h("div", { class: "muted small mono" }, st.file || T("read-only"))),
      h("div", { class: "spacer" }), discard, save,
      h("button", { class: "btn ghost", onclick: closeSettings }, T("Close"))),
    !st.writable ? h("div", { class: "note err" }, T("These settings are read-only here.")) : null,
    legacy,
    vaultOptions(),
    section("set-vaults", T("Your vaults"), T("Which ones are for testing? Every other vault counts as production."),
      [...names].sort().map(markRow), h("div", { class: "row protect" }, protection)),
    section("set-filters", T("Filter buttons"), T("kvm makes buttons from the beginnings your secret names share. Here you can rename or hide them, and add your own by the text the names start with."),
      toggle("show_filters", T("Show filter buttons")),
      on("show_filters") ? [filters.map(filterRow),
        h("button", { class: "btn sm", onclick: () => { d.filters = [...filters, { match: "", label: "" }]; rerender(); } }, icon("plus"), T("Add filter"))] : null),
    section("set-layout", T("Apps and environments"), T("For secret names such as shop-test--api--Key. kvm then sorts them by app, environment and service, and compares environments."),
      toggle("use_naming", T("Show apps and environments")),
      on("use_naming") ? [
        h("h4", {}, T("Which vault does each environment use?")),
        d.apps.map(appCard),
        h("button", { class: "btn", onclick: () => { const app = { app: "", envs: ["test", "prod"].map((env) => ({ env, vault: usualVault(env) })) };
          d.apps.push(app); openApps.add(app); rerender(); } }, icon("plus"), T("Add app")),
        d.naming?.regex || d.naming?.shared_scope ? h("p", { class: "muted small custom-naming" }, T("Your settings file describes your own way of naming secrets (naming:). kvm uses it.")) : null] : null),
    section("set-kubernetes", "Kubernetes", T("If your cluster reads secrets from Key Vault (External Secrets Operator), kvm can find where a secret is used and sync it. It goes to a cluster only when you press the button."),
      toggle("external_secrets", T("Show Find in cluster")),
      on("external_secrets") && S.state.external_secrets ? [
        h("h4", {}, T("Which cluster reads each vault?")),
        clusterRows,
        h("div", { class: "row protect" }, h("button", { class: "btn sm", disabled: !!st.searching, onclick: findClusters }, st.searching ? T("Searching with kubectl…") : T("Find clusters")),
          search ? h("span", { class: "muted small" }, T("Check the list and press Save. Nothing is written before that.")) : null),
        search ? missed(search) : null] : null),
  );
  changed();
}

async function importLegacy() {
  try {
    const r = await api("GET", "/api/settings/legacy");
    const { naming, filters, show_filters, external_secrets } = S.set.draft; // the earlier tools had none of these
    S.set.draft = { ...r.config, naming: naming || r.config.naming, filters, show_filters, external_secrets };
    renderSettings();
    toast(T("Earlier settings imported. Review them and press Save."));
  } catch (e) { toast(e.message, true); }
}

async function saveSettings() {
  const d = S.set.draft;
  const added = d.apps.filter((a) => !S.set.saved.apps.some((b) => b.app === a.app)).map((a) => a.app);
  const body = { ...d, apps: d.apps.map((a) => ({ ...a, envs: a.envs.filter((e) => e.env || e.vault) })),
    kube_contexts: Object.fromEntries(Object.entries(d.kube_contexts).filter(([v, c]) => v || c)),
    filters: d.filters && d.filters.filter((f) => f.match || f.label) };
  try {
    const st = await api("PUT", "/api/settings", { sha: S.set.sha, config: body }, { confirm: S.set.confirmed?.join(",") });
    S.set = { ...st, saved: clone(st.config), draft: clone(st.config) };
    S.cmpApps = []; // the comparison and the create dialog read the new mapping
    S.state = await api("GET", "/api/state");
    if (S.vault) await loadSecrets(false); else showVault(); // and the list the new naming
    renderSettings();
    toast(T("Settings saved."));
    // A new app may have names of its own: ask when the open vault has some that kvm cannot read yet.
    if (S.vault && (st.config.use_naming ?? true)) for (const app of added) {
      const p = await api("POST", "/api/layout", { vault: S.vault.name, app });
      if (p.name && !p.known) { explainNames(app); break; }
    }
  } catch (e) {
    toast(e.message, true);
    for (const a of d.apps) if (S.set.draft === d && e.message.includes(a.app)) S.set.openApps.add(a); // show what is wrong
    renderSettings();
  }
}

$("#btn-settings").addEventListener("click", () => (S.settings ? closeSettings() : openSettings()));
