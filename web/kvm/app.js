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
  // What the settings turn on: the name layout (app, env, scope) and ExternalSecrets.
  features: { naming: false, external_secrets: false }, noCluster: new Set(),
};

// ---- helpers --------------------------------------------------------------
const $ = (sel) => document.querySelector(sel);
function h(tag, attrs = {}, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === null || v === undefined || v === false) continue;
    if (k === "class") el.className = v;
    else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "checked" || k === "disabled" || k === "value") el[k] = v;
    else if (k === "style") el.style.cssText = v; // the page's CSP blocks a style attribute
    else el.setAttribute(k, v === true ? "" : v);
  }
  for (const c of children.flat(Infinity)) {
    if (c === null || c === undefined || c === false) continue;
    el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return el;
}
const add = (el, ...kids) => el.append(...kids.flat(Infinity).filter((k) => k !== null && k !== undefined && k !== false));
const fmt = (iso) => (iso ? new Date(iso).toLocaleString(DATES, { dateStyle: "short", timeStyle: "short" }) : "—");
const enc = encodeURIComponent;

let busyCount = 0;
function busy(on) { busyCount += on ? 1 : -1; $("#busy").hidden = busyCount <= 0; }

function toast(msg, err = false) {
  const t = h("div", { class: "toast" + (err ? " err" : "") }, msg);
  $("#toasts").append(t);
  setTimeout(() => t.remove(), err ? 9000 : 4000);
}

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
// What the secret names mean (the naming settings with their defaults), as the server read them. Without the name
// layout S.data.naming, every secret's eso and its relations are null, and the page shows none of it.
const isShared = (e, naming = S.data.naming) => e.kind === "app" && e.scope === naming.shared_scope;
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

/** Confirmation dialog. On prod vaults the vault name must always be typed. */
function confirmDialog({ title, body, names = null, require = null, danger = false, okText = T("Confirm"), vaultName = null, prod = null }) {
  const prodVault = prod === null ? isProd() : prod;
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
      isProd() ? h("div", { class: "note err" }, T`PROD vault: ${S.vault.name}`) : null,
      body ? h("div", {}, body) : null,
      names ? h("div", { class: "list-box" }, names.map((n) => h("div", {}, n))) : null,
      need ? h("label", { class: "f" }, T`Type to confirm: `, h("b", { class: "mono" }, need)) : null,
      input,
      h("div", { class: "actions" }, h("button", { class: "btn", onclick: () => close(null) }, T("Cancel")), ok),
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
  Object.assign(S, { data: null, deleted: null, preset: null, query: "", open: null, view: "secrets" });
  S.selected.clear();
  $("#search").value = "";
  renderVaults(); showVault(); closeDrawer();
  await loadSecrets(false);
}

async function loadSecrets(refresh) {
  const name = S.vault.name;
  try {
    const data = await api("GET", vpath(`/secrets${refresh ? "?refresh=true" : ""}`));
    if (S.vault?.name !== name) return;
    S.data = data;
    S.features = { naming: !!data.naming, external_secrets: data.external_secrets };
    if (refresh) S.noCluster.delete(name);
    const names = new Set(data.secrets.map((s) => s.name));
    for (const n of [...S.selected]) if (!names.has(n)) S.selected.delete(n);
    if (S.preset !== "all" && !data.presets.some((p) => presetKey(p) === S.preset)) S.preset = null;
  } catch (e) { toast(e.message, true); }
  showVault();
}

function showVault() {
  const other = S.compare || S.settings;
  $("#btn-compare").hidden = !S.features.naming;
  $("#secret-table").classList.toggle("no-scope", !S.features.naming);
  $("#compare-view").hidden = !S.compare;
  $("#settings-view").hidden = !S.settings;
  $("#btn-compare").classList.toggle("primary", S.compare);
  $("#btn-settings").classList.toggle("primary", S.settings);
  $("#empty-vault").hidden = !!S.vault || other;
  $("#vault-view").hidden = !S.vault || other;
  $("#prod-banner").hidden = !isProd() || other;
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
  renderPresets();
  render();
}

function renderPresets() {
  const p = S.data?.presets || [];
  $("#presets").parentElement.hidden = !S.features.naming && !p.length;
  const chip = (id, label, count) => h("button", { class: "chip" + (S.preset === id ? " active" : ""),
    onclick: () => { S.preset = S.preset === id ? null : id; renderPresets(); render(); } }, label, h("span", { class: "n" }, count));
  $("#presets").replaceChildren(chip("all", T("All"), S.data?.secrets.length || 0),
    ...p.map((x) => chip(presetKey(x), x.kind === "other" ? M(x.label) : x.label, x.count)));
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
    const name = h("input", { type: "text", autofocus: true, placeholder: match, maxlength: 40,
      onkeydown: (e) => { if (e.key === "Enter") close(name.value); } });
    add(box, h("h3", {}, T("Save as filter")),
      h("div", { class: "mono" }, match),
      h("label", { class: "f" }, T("Shown as (optional)")), name,
      h("div", { class: "note" }, T("This only names the filter here. The secrets in the vault keep their names.")),
      h("div", { class: "actions" }, h("button", { class: "btn", onclick: () => close(null) }, T("Cancel")),
        h("button", { class: "btn primary", onclick: () => close(name.value) }, T("Save"))));
  });
  if (label === null) return;
  try {
    const st = await api("GET", "/api/settings");
    await api("PUT", "/api/settings", { sha: st.sha,
      config: { ...st.config, filters: [...(st.config.filters || []), { match, label: label.trim() }] } });
    S.query = ""; $("#search").value = ""; S.preset = `filter:${match}`;
    await loadSecrets(false);
    toast(T("Filter saved."));
  } catch (e) { toast(e.message, true); }
}

function filtered() {
  // With the name layout a vault starts from its chips; without it there may be none, so everything is listed.
  if (!S.data || (S.features.naming && !S.preset && !S.query.trim())) return null;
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
  if (e.kind === "app") return h("span", { class: "badge " + (isShared(e) ? "common" : "svc") }, e.scope);
  if (e.kind === "platform") return h("span", { class: "badge plat" }, e.scope);
  return h("span", { class: "badge other", title: T("Does not follow the ESO naming convention") }, T("non-standard"));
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
const eso = (text, without) => (S.features.external_secrets ? text : without);

async function bulk(action) {
  const names = [...S.selected].sort();
  const label = { delete: "DELETE", disable: T("Disable"), enable: T("Enable") }[action];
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
  const valueBox = h("div", { class: "value-box", hidden: true });
  let hideTimer = null;
  const showBtn = h("button", { class: "btn", onclick: async () => {
    if (!valueBox.hidden) { valueBox.hidden = true; valueBox.textContent = ""; showBtn.textContent = T("👁 Show value"); return; }
    try {
      const { value } = await api("GET", vpath(`/secrets/${enc(p.name)}/value`));
      valueBox.textContent = value; valueBox.hidden = false; showBtn.textContent = T("Hide");
      clearTimeout(hideTimer);
      hideTimer = setTimeout(() => { valueBox.hidden = true; valueBox.textContent = ""; showBtn.textContent = T("👁 Show value"); }, VALUE_HIDE_MS);
    } catch (err) { toast(err.message, true); }
  } }, T("👁 Show value"));
  const copyBtn = h("button", { class: "btn", onclick: () => copyValue(p.name) }, T("📋 Copy"));

  const esoBox = h("div", { id: "eso-box" });
  const esoSection = !S.features.external_secrets || S.noCluster.has(S.vault.name) ? null : h("section", {},
    h("div", { class: "row" }, h("b", {}, "ESO / Kubernetes"), h("div", { class: "spacer" }),
      h("button", { class: "btn sm", onclick: () => loadEso(p.name, esoBox) }, T("Find ExternalSecrets"))),
    esoBox);

  d.replaceChildren();
  add(d,
    h("div", { class: "row" }, h("h3", {}, p.name), h("div", { class: "spacer" }),
      h("button", { class: "btn ghost", onclick: closeDrawer, title: T("Close") }, "✕")),
    h("div", { class: "row" }, e && scopeBadge(e), stateBadge(p.enabled), p.managed ? h("span", { class: "badge" }, T("managed")) : null),
    h("section", {},
      h("dl", { class: "kv" },
        e?.kind === "app" ? [h("dt", {}, T("App-env")), h("dd", {}, e.prefix),
          h("dt", {}, ".NET key"), h("dd", { class: "mono" }, e.dotnet_key),
          h("dt", {}, "K8s Secret"), h("dd", { class: "mono" }, e.k8s_secret)] : null,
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
      h("button", { class: "btn primary", onclick: () => newVersion(p) }, T("✎ New version")),
      h("button", { class: "btn", onclick: () => toggleEnabled(p) }, p.enabled ? T("Disable") : T("Enable")),
      h("div", { class: "spacer" }),
      h("button", { class: "btn danger", onclick: () => deleteOne(p.name) }, T("🗑 Delete")))),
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
      h("div", { class: "value-box" }, value),
      h("div", { class: "actions" },
        h("button", { class: "btn", onclick: () => copyValue(name, version) }, T("📋 Copy")),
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
      isProd() ? h("div", { class: "note err" }, T`PROD vault: ${S.vault.name}`) : null,
      h("label", { class: "f" }, T("New value")), ...ed.el,
      h("label", { class: "f" }, "Content-Type"), ct,
      S.features.external_secrets ? h("div", { class: "note" }, T("Pods see the new value after the ESO sync and a rollout (deployments with the Reloader annotation restart automatically).")) : null,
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
    const mode = h("select", {}, naming ? h("option", { value: "eso" }, T("ESO naming convention")) : null, h("option", { value: "raw" }, T("Enter the full name")));
    const prefix = h("select", {}, owners.map((o) => h("option", { value: presetKey(o) }, o.label === o.id ? o.id : `${o.id} (${o.label})`)));
    const first = owners.find((o) => presetKey(o) === S.preset) || owners.find((o) => o.kind === "app") || owners[0];
    if (first) prefix.value = presetKey(first);
    const owner = () => owners.find((o) => presetKey(o) === prefix.value);
    const scope = h("select");
    const scopeManual = h("input", { type: "text", placeholder: T("new scope (e.g. api, otel)"), hidden: true });
    const key = h("input", { type: "text", placeholder: T("ConnectionStrings:DefaultConnection  or  ConnectionStrings__DefaultConnection") });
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
      h("button", { class: "btn sm", type: "button", onclick: () => { close(null); openSettings(); } }, T("⚙ Settings")));
    const esoFields = h("div", {},
      h("label", { class: "f" }, [T("App-env"), ...(naming?.groups || []).map((g) => g.prefix)].join(" / ")), prefix,
      h("label", { class: "f" }, "Scope"), scope, scopeManual,
      h("label", { class: "f" }, T("Config path / key")), key,
      envFields, mapHint);
    const rawFields = h("div", { hidden: true }, h("label", { class: "f" }, T("Secret name")), raw);
    const preview = h("div", { class: "preview" });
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
        const card = h("div", { class: "env-option" },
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
      scopeManual.hidden = scope.value !== "__manual";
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
      if (mode.value === "eso" && owner() && scopeValue() && key.value.trim() && (!mapping || selected.length)) {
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
        msgs.push(["", T`.NET key: ${apps[0].dotnet_key} → K8s Secret: ${[...new Set(apps.map((e) => e.k8s_secret))].join(", ")}`]);
        const overrides = ({ eso: e }) => e?.kind === "app" && !isShared(e)
          && S.data.secrets.some((s) => isShared(s.eso) && ofApp(e.app, e.env)(s.eso) && s.eso.path === e.path);
        if (local.some(overrides)) msgs.push(["", T`The same key exists in the ${naming.shared_scope} scope; this value will override it.`]);
      }
      notes.replaceChildren(...msgs.map(([c, m]) => h("div", { class: "note " + c }, m)));
    };
    [mode, prefix].forEach((x) => x.addEventListener("change", x === prefix ? fillScopes : update));
    scope.addEventListener("change", update);
    let typing;
    [scopeManual, key, raw].forEach((x) => x.addEventListener("input", () => { clearTimeout(typing); typing = setTimeout(update, 120); }));
    sameValues.addEventListener("change", update);
    fillScopes();

    add(box, h("h3", {}, T("New secret")),
      isProd() ? h("div", { class: "note err" }, T`PROD vault: ${S.vault.name}`) : null,
      naming ? [h("label", { class: "f" }, T("Mode")), mode] : null, esoFields, rawFields, preview, notes,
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
          if (!owner() || !scopeValue() || !key.value.trim()) return toast(T("Enter a scope and a config path."), true);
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
  for (const status of statuses.filter((x) => x.prod)) {
    const names = targets.filter((t) => t.vault === status.vault).map((t) => t.name);
    const prodConfirmation = await confirmDialog({
      title: T`PROD vault: ${status.vault}`,
      body: T("Confirm the secrets to write to this vault."),
      names,
      okText: T("Write to PROD"),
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
async function loadEso(name, box, refresh = false) {
  box.replaceChildren(h("div", { class: "muted" }, T("Searching with kubectl…")));
  let r;
  try { r = await api("GET", vpath(`/externalsecrets?name=${enc(name)}${refresh ? "&refresh=true" : ""}`)); }
  catch (e) { box.replaceChildren(h("div", { class: "note err" }, e.message)); return; }
  if (!r.contexts.length) S.noCluster.add(S.vault.name); // nothing to offer for this vault until ↻ Refresh
  else S.noCluster.delete(S.vault.name);
  if (!r.items.length) {
    box.replaceChildren(h("div", { class: "muted small" }, M(r.detail) || T`No matching ExternalSecret (${r.contexts.join(", ")}).`),
      h("button", { class: "btn sm", onclick: () => loadEso(name, box, true) }, T("Rediscover contexts")));
    return;
  }
  box.replaceChildren(...r.items.map((es) => {
    const st = h("span", { class: "badge " + (es.ready === "True" ? "on" : "off"), title: es.message || "" }, es.reason || es.ready || "?");
    return h("div", { class: "row" },
      h("span", { class: "mono" }, `${es.context}/${es.namespace}/${es.name}`), st,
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
  }), h("div", { class: "muted" }, T("Note: pods using envFrom see the new value after a rollout.")));
}

function offerSync(name) {
  const box = $("#eso-box");
  if (!box) return;
  loadEso(name, box);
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
  const r = await confirmDialog({ title: T`PURGE: ${name}`, danger: true, okText: T("Purge"), require: isProd() ? null : name,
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
  ok: () => h("span", { class: "okc" }, "✓"),
  disabled: () => h("span", { class: "badge off" }, T("disabled")),
  missing: () => h("span", { class: "miss" }, T("✗ missing")),
  error: () => h("span", { class: "muted", title: T("Vault could not be listed") }, "?"),
};
const CELL_MD = { ok: "✓", disabled: T("⚠ disabled"), missing: T("❌ missing"), error: "?" };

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
      h("button", { class: "btn primary", onclick: () => openSettings() }, T("⚙ Open Settings"))));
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
  $("#cmp-scope").hidden = S.cmpMode !== "scope";
  document.querySelectorAll("[data-cmp-mode]").forEach((t) => t.classList.toggle("active", t.dataset.cmpMode === S.cmpMode));
  $("#cmp-scope").replaceChildren(...r.scopes.map((s) => h("option", { value: s, selected: s === S.cmpScope }, s)));
  const v = cmpView();
  $("#cmp-summary").replaceChildren(...v.envs.map((e) => h("div", { class: "cmp-card" + (e.base ? " base" : "") },
    h("div", {}, h("span", { class: "env" }, `${r.app}-${e.env}`), e.base ? h("span", { class: "badge common", style: "margin-left:6px" }, T("base")) : null),
    h("div", { class: "vault" }, e.vault),
    e.error ? h("div", { class: "note err" }, M(e.error))
      : h("div", { class: "nums" }, h("span", {}, T`${e.total} secret`),
        e.base ? null : h("span", { class: e.missing ? "miss" : "okc" }, e.missing ? T`${e.missing} missing` : T("none missing")),
        e.disabled ? h("span", { class: "badge off" }, T`${e.disabled} disabled`) : null))));
  const table = (rows) => h("table", { class: "grid cmp" },
    h("thead", {}, h("tr", {}, h("th", {}, "Secret (<scope>--<config-path>)"),
      v.envs.map((e) => h("th", { class: "cell" }, e.env + (e.base ? T(" (base)") : ""))))),
    h("tbody", {}, rows.map((x) => h("tr", {},
      h("td", {}, h("span", { class: "name" },
        h("span", { class: "badge " + (x.scope === r.naming.shared_scope ? "common" : "svc"), style: "margin-right:6px" }, x.scope), x.path)),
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
$("#bulk-clear").addEventListener("click", () => { S.selected.clear(); render(); });
document.querySelectorAll("[data-bulk]").forEach((b) => b.addEventListener("click", () => bulk(b.dataset.bulk)));
document.querySelectorAll(".tab[data-view]").forEach((t) => t.addEventListener("click", () => {
  S.view = t.dataset.view; closeDrawer(); showVault();
}));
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

api("GET", "/api/features").then((f) => { if (!S.data) { S.features = f; showVault(); } }).catch((e) => toast(e.message, true));
loadSubs();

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
      okText: T("Discard"), danger: true, prod: false });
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

const lines = (text) => [...new Set(text.split(/[\s,]+/).map((s) => s.trim()).filter(Boolean))];

// The naming section of the draft. null is no section, and what is empty or null in it means the default.
function namingSection(st, changed, rerender) {
  const d = st.draft, def = st.naming_default;
  const get = () => ({ template: "", regex: "", shared_scope: "", groups: null, k8s_secrets: { shared: "", service: "" }, ...(d.naming || {}) });
  const set = (part) => {
    const n = { ...get(), ...part };
    const empty = !n.template && !n.regex && !n.shared_scope && n.groups === null && !n.k8s_secrets.shared && !n.k8s_secrets.service;
    d.naming = empty && !st.saved.naming ? null : n;
    changed(); preview();
  };
  const n = get(), groups = clone(n.groups ?? def.groups);
  const field = (label, value, placeholder, apply, hint) => h("label", { class: "set-field" }, h("span", { class: "f" }, label),
    h("input", { type: "text", class: "mono", value, placeholder, spellcheck: "false", oninput: (e) => apply(e.target.value.trim()) }),
    hint ? h("span", { class: "muted small" }, hint) : null);
  const groupRow = (g, i) => h("div", { class: "set-row" },
    h("input", { type: "text", class: "env-in mono group-prefix", value: g.prefix, placeholder: T("prefix, e.g. infra"),
      oninput: (e) => { g.prefix = e.target.value.trim(); set({ groups }); } }),
    h("input", { type: "text", class: "env-in group-label", value: g.label, placeholder: T("label (optional)"),
      oninput: (e) => { g.label = e.target.value; set({ groups }); } }),
    h("button", { class: "btn ghost sm", title: T("Remove"), onclick: () => { groups.splice(i, 1); set({ groups }); rerender(); } }, "✕"));

  const out = h("div", { class: "naming-preview" });
  const tryName = h("input", { type: "text", class: "mono", placeholder: T("paste a secret name to see how it is read"), spellcheck: "false",
    oninput: () => { st.tryName = tryName.value.trim(); preview(); }, value: st.tryName || "" });
  const read = (e) => (e.kind === "other" ? T("non-standard: no part of it is recognised")
    : e.kind === "platform" ? T`group ${e.prefix}, component ${e.scope}, path ${e.path}`
      : T`app ${e.app}, env ${e.env}, scope ${e.scope}, key ${e.path}` + (e.k8s_secret ? ` → K8s Secret ${e.k8s_secret}` : ""));
  let timer, turn = 0;
  const preview = () => {
    clearTimeout(timer);
    timer = setTimeout(async () => {
      const mine = ++turn;
      let r;
      try {
        r = await api("POST", "/api/naming/preview", { naming: d.naming, name: st.tryName || "",
          apps: d.apps.flatMap((a) => a.envs.filter((e) => a.app && e.env).map((e) => ({ app: a.app, env: e.env }))) });
      } catch (e) { r = { error: e.message, names: [] }; }
      if (mine !== turn) return;
      const row = (name, text, err) => h("tr", { class: err ? "err" : "" }, h("td", { class: "mono" }, name), h("td", { class: "muted" }, text));
      out.replaceChildren(...[
        r.error ? h("div", { class: "note err" }, M(r.error)) : null,
        r.names.length ? h("table", {}, r.names.map((x) => (x.error ? row("✗", M(x.error), true) : row(x.name, read(x.eso))))) : null,
        r.read ? h("table", {}, row(st.tryName, read(r.read))) : null].filter(Boolean));
    }, 200);
  };
  preview();

  return h("div", { id: "set-naming" },
    h("h4", {}, T("Secret names")),
    h("p", { class: "muted" }, T("How an app's secret names are laid out. An empty field keeps the default shown in it. New names are always built from the template, and a name that would not read back as the same parts is refused.")),
    field(T("Template"), n.template, def.template, (v) => set({ template: v }), T("with {app}, {env}, {scope} and {key}")),
    field(T("Regex (optional)"), n.regex, "(?P<app>…)-(?P<env>…)--(?P<scope>…)--(?P<key>…)", (v) => set({ regex: v }),
      T("only changes how names are read; empty reads what the template builds")),
    field(T("Shared scope"), n.shared_scope, def.shared_scope, (v) => set({ shared_scope: v }), T("the scope whose values every service of the app gets")),
    st.shared ? h("p", { class: "muted small" }, T("pgp cannot write to Key Vault yet when naming.template or naming.regex is set.")) : null,
    h("div", { class: "f" }, T("Groups: prefixes of secrets that belong to no app")),
    groups.map(groupRow),
    h("div", { class: "set-row" },
      h("button", { class: "btn sm", onclick: () => { groups.push({ prefix: "", label: "" }); set({ groups }); rerender(); } }, T("+ Group")),
      n.groups !== null ? h("button", { class: "btn sm", onclick: () => { set({ groups: null }); rerender(); } }, T("Use the default")) : null),
    h("div", { class: "f" }, T("Kubernetes secrets the values end up in, as the pages show them")),
    h("div", { class: "set-cols" },
      field(T("Shared scope"), n.k8s_secrets.shared, def.k8s_secrets.shared, (v) => set({ k8s_secrets: { ...get().k8s_secrets, shared: v } })),
      field(T("Other scopes"), n.k8s_secrets.service, def.k8s_secrets.service, (v) => set({ k8s_secrets: { ...get().k8s_secrets, service: v } }),
        T("with {app}, {env} and {scope}"))),
    h("div", { class: "f" }, T("Preview")), out, tryName);
}

function renderSettings() {
  const st = S.set, d = st.draft;
  const view = $("#settings-view");
  const rerender = () => renderSettings();
  const changed = () => { save.disabled = !st.writable || !settingsDirty(); discard.disabled = !settingsDirty(); };

  const save = h("button", { class: "btn primary", onclick: saveSettings }, T("Save"));
  const discard = h("button", { class: "btn", onclick: () => { st.draft = clone(st.saved); rerender(); } }, T("Discard changes"));

  const legacy = st.legacy?.found ? h("div", { class: "note" },
    h("p", {}, st.exists
      ? T("Settings from the earlier tools were found. Importing replaces what is on this page; nothing is written until you save.")
      : T("Settings from the earlier tools (ops-portal / opskit) were found. Import them to get started; nothing is written until you save.")),
    h("div", { class: "muted small mono" }, st.legacy.path),
    h("button", { class: "btn" + (st.exists ? "" : " primary"), onclick: importLegacy }, T("Import earlier settings"))) : null;

  // ---- apps
  const appCard = (app, ai) => {
    const envRow = (env, ei) => h("div", { class: "set-row" },
      h("input", { type: "text", class: "env-in", value: env.env, placeholder: T("env (test, stage, prod…)"),
        oninput: (e) => { env.env = e.target.value.trim(); changed(); } }),
      h("span", { class: "muted" }, "→"),
      h("input", { type: "text", class: "vault-in", value: env.vault, placeholder: T("Key Vault name"), list: "vault-names",
        oninput: (e) => { env.vault = e.target.value.trim(); changed(); } }),
      h("button", { class: "btn ghost sm", title: T("Move up"), disabled: ei === 0,
        onclick: () => { [app.envs[ei - 1], app.envs[ei]] = [app.envs[ei], app.envs[ei - 1]]; rerender(); } }, "↑"),
      h("button", { class: "btn ghost sm", title: T("Remove environment"), onclick: () => { app.envs.splice(ei, 1); rerender(); } }, "✕"));
    return h("div", { class: "set-card" },
      h("div", { class: "set-row" },
        h("input", { type: "text", class: "app-in", value: app.app, placeholder: T("app name, e.g. shop (letters and digits)"),
          oninput: (e) => { app.app = e.target.value.trim(); preview.textContent = prefixes(); changed(); } }),
        h("div", { class: "spacer" }),
        h("button", { class: "btn ghost sm danger-text", onclick: () => { d.apps.splice(ai, 1); rerender(); } }, T("Remove app"))),
      app.envs.map(envRow),
      h("button", { class: "btn sm", onclick: () => { app.envs.push({ env: "", vault: "" }); rerender(); } }, T("+ Environment")));
  };
  const prefixes = () => d.apps.flatMap((a) => a.envs.map((e) => `${a.app}-${e.env}--`)).join("  ") || "—";
  const preview = h("span", { class: "mono" }, prefixes());

  // ---- contexts
  const ctxEntries = Object.entries(d.kube_contexts);
  const setContexts = (entries) => { d.kube_contexts = Object.fromEntries(entries.filter(([v]) => v)); };
  const ctxRow = ([vault, ctx], i) => h("div", { class: "set-row" },
    h("input", { type: "text", class: "vault-in", value: vault, placeholder: T("Key Vault name"), list: "vault-names",
      onchange: (e) => { ctxEntries[i][0] = e.target.value.trim(); setContexts(ctxEntries); changed(); } }),
    h("span", { class: "muted" }, "→"),
    h("input", { type: "text", class: "env-in wide", value: ctx, placeholder: "kube context",
      oninput: (e) => { ctxEntries[i][1] = e.target.value.trim(); setContexts(ctxEntries); changed(); } }),
    h("button", { class: "btn ghost sm", title: T("Remove"), onclick: () => { ctxEntries.splice(i, 1); setContexts(ctxEntries); rerender(); } }, "✕"));

  const vaultList = (key, placeholder) => h("textarea", { rows: 4, placeholder, spellcheck: "false",
    oninput: (e) => { d[key] = lines(e.target.value); changed(); } }, d[key].join("\n"));

  // ---- filters
  const filters = d.filters || [];
  const filterRow = (f, i) => h("div", { class: "set-row" },
    h("input", { type: "text", class: "vault-in filter-match", value: f.match, placeholder: "abc-def*", "aria-label": T("Pattern"), spellcheck: "false",
      oninput: (e) => { f.match = e.target.value.trim(); changed(); } }),
    h("span", { class: "muted" }, "→"),
    h("input", { type: "text", class: "env-in wide filter-label", value: f.label || "", placeholder: T("shown as (optional)"), "aria-label": T("Shown as (optional)"),
      oninput: (e) => { f.label = e.target.value; changed(); } }),
    h("button", { class: "btn ghost sm", title: T("Move up"), disabled: i === 0,
      onclick: () => { [filters[i - 1], filters[i]] = [filters[i], filters[i - 1]]; rerender(); } }, "↑"),
    h("button", { class: "btn ghost sm", title: T("Remove"), onclick: () => { filters.splice(i, 1); d.filters = filters; rerender(); } }, "✕"));

  // ---- what is on
  const on = { naming: d.use_naming ?? true, es: d.external_secrets ?? true };
  const toggle = (key, value, text) => h("label", { class: "check set-toggle" },
    h("input", { type: "checkbox", checked: value, onchange: (e) => { d[key] = e.target.checked; rerender(); } }), text);

  view.replaceChildren();
  add(view,
    h("div", { class: "vault-head" },
      h("div", { class: "vault-id" }, h("h2", {}, T("Settings")),
        h("div", { class: "muted small mono" }, st.file || T("read-only"))),
      h("div", { class: "spacer" }), discard, save,
      h("button", { class: "btn ghost", onclick: closeSettings }, T("✕ Close"))),
    !st.writable ? h("div", { class: "note err" }, T("These settings are read-only here.")) : null,
    legacy,
    vaultOptions(),

    h("section", { class: "set-section", id: "set-filters" },
      h("h3", {}, T("Filters")),
      h("p", { class: "muted" }, T("Buttons above the list for the secrets you look at often. * stands for any text: abc-def* lists the names that start with abc-def. The name you give is only shown here; the secrets in the vault keep theirs.")),
      filters.map(filterRow),
      h("button", { class: "btn sm", onclick: () => { d.filters = [...filters, { match: "", label: "" }]; rerender(); } }, T("+ Filter"))),

    h("section", { class: "set-section", id: "set-kubernetes" },
      h("h3", {}, "Kubernetes"),
      h("p", { class: "muted" }, T("If the External Secrets Operator copies your secrets into a cluster, kvm can find the ExternalSecrets that read a secret and sync them at once. It needs kubectl, and nothing is shown where there is none.")),
      toggle("external_secrets", on.es, T("Show ExternalSecrets and force-sync")),
      on.es ? [
        h("h4", {}, T("Kube contexts")),
        h("p", { class: "muted" }, T("Which cluster reads a vault, for finding and syncing ExternalSecrets. Without an entry kvm looks for clusters whose ClusterSecretStore points at the vault.")),
        ctxEntries.map(ctxRow),
        h("button", { class: "btn sm", onclick: () => { ctxEntries.push(["", ""]); d.kube_contexts = Object.fromEntries(ctxEntries); rerender(); } }, "+ Context")] : null),

    h("section", { class: "set-section", id: "set-layout" },
      h("h3", {}, T("Name layout")),
      h("p", { class: "muted" }, T("If your secret names follow a layout such as <app>-<env>--<scope>--<key>, kvm can read it: a button per app and environment, a scope column, names built from their parts, environments compared side by side, and which value overrides which. Turned off, kvm shows the names as they are; what you enter here is kept.")),
      toggle("use_naming", on.naming, T("My secret names follow a layout")),
      on.naming ? [
        h("h4", {}, T("Apps")),
        h("p", { class: "muted" }, T("Which vault each environment of an app uses. Secrets named "),
          h("code", {}, st.config.naming?.template || "<app>-<env>--…"), T(" belong to that environment. The order of the environments is the column order of the comparison. This mapping turns on "),
          h("b", {}, T("Compare envs")), T(" and creating a secret in several environments at once.")),
        d.apps.map(appCard),
        h("div", { class: "set-row" },
          h("button", { class: "btn", onclick: () => { d.apps.push({ app: "", envs: [{ env: "test", vault: "" }, { env: "prod", vault: "" }] }); rerender(); } }, T("+ App")),
          h("span", { class: "muted small" }, T("Prefixes: ")), preview),
        namingSection(st, changed, rerender)] : null),

    h("section", { class: "set-section", id: "set-prod" },
      h("h3", {}, T("Production guard")),
      h("p", { class: "muted" }, T("Writing to a production vault asks you to type its name. kvm guesses it from the vault's name and secrets; these lists settle it. One vault per line.")),
      h("div", { class: "set-cols" },
        h("label", {}, h("span", { class: "f" }, T("Always production")), vaultList("prod_vaults", "kv-shop-prod-01")),
        h("label", {}, h("span", { class: "f" }, T("Never production")), vaultList("non_prod_vaults", "kv-shop-test-01")))),
  );
  changed();
}

async function importLegacy() {
  try {
    const r = await api("GET", "/api/settings/legacy");
    const { naming, filters, external_secrets } = S.set.draft; // the earlier tools had none of these
    S.set.draft = { ...r.config, naming, filters, external_secrets };
    renderSettings();
    toast(T("Earlier settings imported. Review them and press Save."));
  } catch (e) { toast(e.message, true); }
}

async function saveSettings() {
  const d = S.set.draft;
  const body = { ...d, apps: d.apps.map((a) => ({ ...a, envs: a.envs.filter((e) => e.env || e.vault) })),
    kube_contexts: Object.fromEntries(Object.entries(d.kube_contexts).filter(([v, c]) => v || c)),
    filters: d.filters && d.filters.filter((f) => f.match || f.label),
    naming: d.naming && { ...d.naming, groups: d.naming.groups && d.naming.groups.filter((g) => g.prefix || g.label) } };
  try {
    const st = await api("PUT", "/api/settings", { sha: S.set.sha, config: body });
    S.set = { ...st, saved: clone(st.config), draft: clone(st.config) };
    S.cmpApps = []; // the comparison and the create dialog read the new mapping
    S.features = await api("GET", "/api/features");
    if (S.vault) loadSecrets(false); else showVault(); // and the list the new naming
    renderSettings();
    toast(T("Settings saved."));
  } catch (e) { toast(e.message, true); }
}

$("#btn-settings").addEventListener("click", () => (S.settings ? closeSettings() : openSettings()));
