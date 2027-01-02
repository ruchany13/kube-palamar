"use strict";

const $ = (id) => document.getElementById(id);
const S = { health: [], set: null, found: null, tools: [], setup: null, pick: null };
const SKIP = "palamar.setup.skipped";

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
  try { S.health = await api(`/_palamar/api/tools/${name}/retry`, "POST", {}); drawCards(); setTimeout(pollHealth, 1500); }
  catch (e) { toast(e.message, true); }
}

async function pollHealth() {
  try { S.health = await api("/_palamar/api/health"); drawCards(); } catch { /* restarting */ }
  setTimeout(pollHealth, S.health.some((t) => t.state === "loading") ? 2000 : 15000);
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
    pollHealthOnce();
  } catch (e) { toast(e.message, true); }
  loadSettings();
}

function toolCard(t) {
  const toggle = (e) => {
    const tools = S.tools.filter((x) => (x.name === t.name ? e.target.checked : x.on)).map((x) => x.name);
    if (!tools.length) { e.target.checked = true; toast(T("Keep at least one tool on."), true); return; }
    save({ ...S.set.config, tools }, e.target.checked ? T`${t.title} is on.` : T`${t.title} is off. Its settings stay.`);
  };
  return toolBox(t, t.on, toggle, !S.set.exists);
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
  if (!st.exists) return h("div", { class: "note" }, h("p", {}, T("There is no shared file yet, so each tool uses its own file. Setup creates it: "), h("code", {}, st.file)),
    h("a", { class: "btn primary", href: "#setup" }, T("Set up →")));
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
async function loadSetup() {
  try { S.setup = await api("/_palamar/api/setup"); } catch (e) { fill($("setup-body"), h("p", { class: "note" }, e.message)); return; }
  const st = S.setup;
  if (!st.needed) { fill($("setup-body"), h("p", {}, T("palamar is set up: "), h("code", {}, st.file), T(". Change the tools on the "), h("a", { href: "#settings" }, T("Shared settings")), T(" page."))); return; }
  const seeded = seedSummary(st.seed);
  S.pick = {
    tools: new Set(st.tools.filter((t) => t.on).map((t) => t.name)),
    start: seeded.length ? "tools" : st.legacy ? "legacy" : "empty",
    helmfile: (st.seed && st.seed.helmfile && st.seed.helmfile.file) || "",
  };
  drawSetup();
}

// What the tools' own files hold, one line each ([] when there is nothing).
function seedSummary(c) {
  if (!c) return [];
  const out = [];
  const products = c.products || [];
  if (products.length) out.push(T`${products.length} product(s): ` + products.map((p) => `${p.name} (${(p.environments || []).map((e) => e.name).join(", ")})`).join("; "));
  const kv = c.keyvault || {}, marked = [...(kv.prod_vaults || []), ...(kv.non_prod_vaults || [])].length;
  if (marked) out.push(T`kvm: ${marked} vaults marked as test or production`);
  if (c.helmfile && c.helmfile.file) out.push("Helmfile: " + c.helmfile.file);
  if (c.pgp && c.pgp.product) out.push(T`pgp: product ${c.pgp.product}, Key Vault ${c.pgp.key_vault ? "on" : "off"}`);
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
const toolBox = (t, on, onchange, disabled = false) => h("label", { class: "card pick" + (on ? " on" : "") },
  h("div", { class: "t" }, h("input", { type: "checkbox", checked: on, disabled, onchange }), icon(t.name), t.title),
  h("div", { class: "d" }, M(t.about) || ""),
  t.for ? h("div", { class: "d small" }, M(t.for)) : null,
  t.needs.length ? h("ul", { class: "needs" }, t.needs.map(needLine)) : null);

function drawSetup() {
  const st = S.setup, p = S.pick;
  const seeded = seedSummary(st.seed);
  const pickTool = (t) => toolBox(t, p.tools.has(t.name), (e) => { p.tools[e.target.checked ? "add" : "delete"](t.name); drawSetup(); });
  const missing = st.tools.filter((t) => p.tools.has(t.name)).flatMap((t) => t.needs.filter((n) => !n.path && !n.optional).map((n) => n.cmd));
  const radio = (value, label, detail, disabled) => h("label", { class: "card choice" + (disabled ? " dis" : "") },
    h("input", { type: "radio", name: "start", checked: p.start === value, disabled, onchange: () => { p.start = value; drawSetup(); } }),
    h("div", {}, h("div", {}, label), detail ? h("div", { class: "muted small" }, detail) : null));
  fill($("setup-body"),
    h("div", { class: "row" }, h("span", { class: "muted" }, T("Language")), window.languageSwitch()),
    h("h2", {}, T("1. Tools")),
    h("div", { class: "cards" }, st.tools.map(pickTool)),
    missing.length ? h("div", { class: "note" }, T("Not found on PATH: "), [...new Set(missing)].join(", "),
      T(". Install them before you use those tools; palamar runs them with your own logins.")) : null,
    h("h2", {}, T("2. Start from")),
    radio("tools", T("The tools' own files (kvm.yaml, pgp.yaml, hfm.yaml)"),
      st.seed_error ? T("They could not be read: ") + M(st.seed_error) : seeded.length ? seeded.join(" · ") : T("Nothing found in them."),
      !!st.seed_error || !seeded.length),
    st.legacy ? radio("legacy", T("The earlier ops config"), st.legacy_path) : null,
    radio("empty", T("Nothing"), T("You choose your vaults and environments in the tools.")),
    p.tools.has("hfm") ? [h("h2", {}, "3. Helmfile"),
      h("div", { class: "row" }, h("input", { class: "wide", value: p.helmfile, placeholder: "~/src/infra/helmfile.yaml.gotmpl",
        oninput: (e) => { p.helmfile = e.target.value.trim(); } }),
      h("span", { class: "muted small" }, T("the helmfile hfm opens; empty keeps what the start point says")))] : null,
    h("p", { class: "muted small" }, T("This creates "), h("code", {}, st.file), T(". From then on hfm, kvm and pgp read it instead of their own files.")),
    h("div", { class: "actions" },
      h("button", { class: "btn primary", disabled: !p.tools.size, onclick: finishSetup }, T`Create ${st.file.split("/").pop()}`),
      h("button", { class: "btn", title: T("Until then the tools use their own files; the portal offers setup again"),
        onclick: () => { localStorage.setItem(SKIP, "1"); location.hash = ""; } }, T("Skip for now"))));
}

async function finishSetup() {
  const p = S.pick;
  try {
    S.setup = await api("/_palamar/api/setup", "POST", { tools: [...p.tools], start: p.start, helmfile: p.helmfile });
    localStorage.removeItem(SKIP);
    toast(T`Created ${S.setup.file}.`);
    location.hash = "";
    pollHealthOnce();
  } catch (e) { toast(e.message, true); }
}

async function pollHealthOnce() {
  window.dispatchEvent(new Event("palamar:tools"));
  try { S.health = await api("/_palamar/api/health"); drawCards(); } catch { /* restarting */ }
}

async function checkSetup() {
  try {
    const st = await api("/_palamar/api/setup");
    fill($("setup-note"), st.needed ? h("div", { class: "note" }, T("palamar is not set up yet, so every tool runs from its own file. "),
      h("a", { href: "#setup" }, T("Set up →"))) : null);
    if (st.needed && !localStorage.getItem(SKIP) && !location.hash) location.hash = "#setup";
  } catch { /* ignore */ }
}

// ---- routing -----------------------------------------------------------------
function route() {
  const page = location.hash === "#settings" ? "settings" : location.hash === "#setup" ? "setup" : "home";
  for (const id of ["home", "settings", "setup"]) $(id).hidden = id !== page;
  if (page === "settings") loadSettings();
  if (page === "setup") loadSetup();
  if (page === "home") checkSetup();
}
window.addEventListener("hashchange", route);
route();
pollHealth();
