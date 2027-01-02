"use strict";

const $ = (id) => document.getElementById(id);
const S = { health: [], set: null, found: null, tools: [], setup: null, timer: 0 };

async function api(path, method = "GET", body) {
  const headers = { "X-Palamar": "1" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const res = await fetch(path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(typeof data.detail === "string" ? M(data.detail) : `HTTP ${res.status}`);
  return data;
}

// ---- portal ------------------------------------------------------------------
function drawCards() {
  fill($("cards"), S.health.length ? null : h("p", { class: "muted" }, T("No tools are turned on. "), h("a", { href: "/#settings" }, T("Turn some on →"))),
    S.health.map((t, i) => h("a", { class: "card", href: `/${t.name}/` },
    h("div", { class: "t" }, icon(t.name), t.title, h("span", { class: "spacer" }), h("span", { class: "badge" }, `Alt+${i + 1}`)),
    h("div", { class: "d" }, M(t.about) || ""),
    h("div", { class: "st" }, h("span", { class: "dot " + t.state }),
      t.state === "ready" ? T("Ready") : t.state === "loading" ? T("Starting…") : T("Could not start")),
    t.error ? h("div", { class: "box err-text" }, M(t.error)) : null,
    t.state === "error" ? h("button", { class: "btn sm mt", title: T("Build it again, e.g. after fixing its settings"),
      onclick: (e) => { e.preventDefault(); retry(t.name); } }, icon("sync"), T("Retry")) : null)));
}

async function retry(name) {
  try { S.health = await api(`/_palamar/api/tools/${name}/retry`, "POST", {}); pollHealth(); }
  catch (e) { toast(e.message, true); }
}

async function pollHealth() {
  clearTimeout(S.timer);
  try { S.health = await api("/_palamar/api/health"); drawCards(); } catch { /* restarting */ }
  clearTimeout(S.timer);
  S.timer = setTimeout(pollHealth, S.health.some((t) => t.state === "loading") ? 2000 : 15000);
}
/** Which tools are on has changed: the cards and the bar read it again. */
function toolsChanged() {
  window.dispatchEvent(new Event("palamar:tools"));
  return pollHealth();
}

// ---- shared settings ---------------------------------------------------------------
// Every change is saved at once; what belongs to one tool is on that tool's own Settings page.
async function loadSettings() {
  try {
    [S.tools, S.set] = await Promise.all([api("/_palamar/api/tools"), api("/_palamar/api/settings")]);
    S.found = null;
    drawSettings();
  } catch (e) { fill($("set-body"), h("p", { class: "note" }, e.message)); }
}

// The whole file goes back, with what this page does not show.
async function save(config, done) {
  try {
    S.set = await api("/_palamar/api/settings", "PUT", { sha: S.set.sha, config });
    toast(done);
    toolsChanged();
  } catch (e) { toast(e.message, true); }
  loadSettings();
}

function toolCard(t) {
  const toggle = (e) => {
    const tools = S.tools.filter((x) => (x.name === t.name ? e.target.checked : x.on)).map((x) => x.name);
    if (!tools.length) { e.target.checked = true; toast(T("Keep at least one tool on."), true); return; }
    save({ ...S.set.config, tools }, e.target.checked ? T`${t.title} is on.` : T`${t.title} is off. Its settings stay.`);
  };
  return toolBox(t, toggle);
}

async function findEarlier() {
  try { S.found = (await api("/_palamar/api/settings/legacy")).config; drawSettings(); } catch (e) { toast(e.message, true); }
}

// An import replaces the products and vaults, and keeps what the earlier tools did not have.
function importEarlier() {
  const now = S.set.config, kv = now.keyvault;
  const keep = Object.fromEntries(["use_naming", "external_secrets", "show_filters", "filters"].filter((k) => kv[k] != null).map((k) => [k, kv[k]]));
  const tools = (now.tools || []).filter((name) => S.tools.some((t) => t.name === name)); // the file may name one this version lacks
  save({ ...S.found, tools, naming: now.naming || S.found.naming, keyvault: { ...S.found.keyvault, ...keep },
    helmfile: S.found.helmfile.file ? S.found.helmfile : now.helmfile, pgp: S.found.pgp.servers?.length ? S.found.pgp : now.pgp }, T`Imported into ${S.set.file}.`);
}

function fileBox() {
  const st = S.set;
  const lines = S.found && seedSummary(S.found);
  return [h("p", {}, h("code", {}, st.file)),
    h("p", { class: "muted small" }, T("The tools keep their settings here. Before each change the previous file is kept as palamar.yaml.bak.")),
    S.found ? h("div", { class: "note" }, h("p", {}, T`Found in ${st.legacy_path}:`), h("ul", {}, (lines.length ? lines : [T("Nothing found in it.")]).map((x) => h("li", {}, x))),
      h("p", {}, T("Importing replaces your products, their environments and your vault marks. Other settings are replaced only if the earlier file has them.")),
      h("div", { class: "row" }, h("button", { class: "btn primary", disabled: !lines.length, onclick: importEarlier }, T("Replace with these")),
        h("button", { class: "btn", onclick: () => { S.found = null; drawSettings(); } }, T("Cancel"))))
      : st.legacy_exists ? h("button", { class: "btn", onclick: findEarlier }, T("Import earlier settings…")) : null];
}

function drawSettings() {
  fill($("set-body"),
    h("h2", {}, T("Language")),
    h("div", { class: "row" }, window.languageSwitch(), h("span", { class: "muted small" }, T("Changes every tool at once, in this browser."))),
    h("h2", {}, T("Tools")),
    h("div", { class: "cards" }, S.tools.map(toolCard)),
    h("h2", {}, T("Settings file")),
    fileBox(),
    h("h2", {}, T("About")),
    h("p", {}, `palamar ${S.set.version} · `, h("a", { href: "https://github.com/ruchany13/kube-palamar#readme", target: "_blank", rel: "noreferrer" }, T("Documentation"))));
}

// ---- setup (first run) -----------------------------------------------------------------
// What earlier settings hold, one line each ([] when there is nothing to name).
function seedSummary(c) {
  const out = [];
  const products = c.products || [];
  if (products.length) out.push(T`${products.length} product(s): ` + products.map((p) => `${p.name} (${(p.environments || []).map((e) => e.name).join(", ")})`).join("; "));
  const kv = c.keyvault || {}, marked = [...(kv.prod_vaults || []), ...(kv.non_prod_vaults || [])].length;
  if (marked) out.push(T`kvm: ${marked} vaults marked as test or production`);
  if (c.helmfile?.file) out.push("Helmfile: " + c.helmfile.file);
  if (c.pgp?.servers?.length) out.push(T`pgp: ${c.pgp.servers.length} PostgreSQL server(s)`);
  return out;
}

function needLine(n) {
  const cls = n.path ? "ok" : n.optional ? "muted" : "bad";
  return h("li", { class: cls },
    n.path ? "✓ " : n.optional ? "○ " : "✗ ", h("code", {}, n.cmd), " ",
    n.path ? h("span", { class: "muted" }, n.path) : (n.optional ? T("not found (optional)") : T("not found on PATH")),
    n.why ? h("span", { class: "muted" }, " — " + M(n.why)) : null);
}

// A tool to turn on or off, with the commands it needs.
const toolBox = (t, onchange) => h("label", { class: "card pick" + (t.on ? " on" : "") },
  h("div", { class: "t" }, h("input", { type: "checkbox", checked: t.on, onchange }), icon(t.name), t.title),
  h("div", { class: "d" }, M(t.about) || ""),
  t.for ? h("div", { class: "d small" }, M(t.for)) : null,
  t.needs.length ? h("ul", { class: "needs" }, t.needs.map(needLine)) : null);

function drawSetup() {
  const st = S.setup, picked = st.tools.filter((t) => t.on);
  const missing = picked.flatMap((t) => t.needs.filter((n) => !n.path && !n.optional).map((n) => n.cmd));
  const lines = st.found ? seedSummary(st.found) : [];
  fill($("setup-body"),
    h("div", { class: "row" }, h("span", { class: "muted" }, T("Language")), window.languageSwitch()),
    st.error ? [h("div", { class: "note err" }, M(st.error)), h("button", { class: "btn", onclick: route }, icon("sync"), T("Retry"))] : [
      h("div", { class: "cards" }, st.tools.map((t) => toolBox(t, (e) => { t.on = e.target.checked; drawSetup(); }))),
      missing.length ? h("div", { class: "note" }, T("Not found on PATH: "), [...new Set(missing)].join(", "),
        T(". Install them before you use those tools; palamar runs them with your own logins.")) : null,
      h("p", { class: "muted", id: "setup-found" }, !st.found ? T("You choose your vaults and environments in the tools.")
        : lines.length ? T`Your earlier settings are used: ${lines.join(" · ")}` : T("Your earlier settings are used.")),
      h("div", { class: "actions" }, h("button", { class: "btn primary", disabled: !picked.length, onclick: finishSetup }, T("Start")))]);
}

async function finishSetup() {
  try {
    await api("/_palamar/api/setup", "POST", { tools: S.setup.tools.filter((t) => t.on).map((t) => t.name) });
    toolsChanged();
  } catch (e) { toast(e.message, true); }
  route();
}

// ---- routing -----------------------------------------------------------------
async function route() {
  try { S.setup = await api("/_palamar/api/setup"); } catch (e) { toast(e.message, true); }
  const page = S.setup?.needed ? "setup" : location.hash === "#settings" ? "settings" : "home"; // setup comes first
  for (const id of ["home", "settings", "setup"]) $(id).hidden = id !== page;
  if (page === "settings") loadSettings();
  if (page === "setup") drawSetup();
}
window.addEventListener("hashchange", route);
route();
pollHealth();
