"use strict";

const $ = (id) => document.getElementById(id);
const S = { health: [], set: null, draft: null, dirty: false, tools: [], setup: null, pick: null };
const SKIP = "palamar.setup.skipped";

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
const fill = (el, ...kids) => el.replaceChildren(...kids.flat().filter((k) => k !== null && k !== undefined && k !== false));

async function api(path, method = "GET", body) {
  const headers = { "X-Palamar": "1" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const res = await fetch(path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(typeof data.detail === "string" ? M(data.detail) : `HTTP ${res.status}`);
  return data;
}

function toast(msg, err = false) {
  const t = h("div", { class: "toast" + (err ? " err" : "") }, msg);
  $("toasts").append(t);
  setTimeout(() => t.remove(), err ? 9000 : 4000);
}

// ---- portal ------------------------------------------------------------------
function drawCards() {
  fill($("cards"), S.health.length ? null : h("p", { class: "muted" }, T("No tools are turned on. "), h("a", { href: "/#settings" }, T("Turn some on →"))),
    S.health.map((t, i) => h("a", { class: "card", href: `/${t.name}/` },
    h("div", { class: "t" }, `${t.icon} ${t.title}`, h("span", { class: "spacer" }), h("span", { class: "badge" }, `Alt+${i + 1}`)),
    h("div", { class: "d" }, M(t.about) || ""),
    h("div", { class: "st" }, h("span", { class: "dot " + t.state }),
      t.state === "ready" ? T("Ready") : t.state === "loading" ? T("Starting…") : T("Could not start")),
    t.error ? h("div", { class: "err" }, M(t.error)) : null,
    t.state === "error" ? h("button", { class: "btn sm mt", title: T("Build it again, e.g. after fixing its settings"),
      onclick: (e) => { e.preventDefault(); retry(t.name); } }, T("↻ Retry")) : null)));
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
const clone = (v) => JSON.parse(JSON.stringify(v));

function emptyConfig() {
  return { products: [], keyvault: { prod_vaults: [], non_prod_vaults: [], kube_contexts: {} }, helmfile: { file: "", test_key: "", test_values: [], test_envs: [], concurrency: 0 }, pgp: {} };
}

function normalize(c) {
  c = clone(c || {});
  const e = emptyConfig();
  c.products = (c.products || []).map((p) => ({ name: p.name, environments: p.environments || [], pgp: p.pgp || null }));
  c.keyvault = { ...e.keyvault, ...(c.keyvault || {}) };
  c.helmfile = { ...e.helmfile, ...(c.helmfile || {}) };
  for (const k of ["test_values", "test_envs"]) c.helmfile[k] ||= [];
  c.pgp = c.pgp || {};
  c.tools = c.tools || [];
  return c;
}

async function loadSettings() {
  try {
    S.tools = await api("/_palamar/api/tools");
    S.set = await api("/_palamar/api/settings");
    S.draft = normalize(S.set.config);
    S.dirty = false;
  } catch (e) {
    fill($("set-body"), h("p", { class: "note warn" }, e.message));
    return;
  }
  drawSettings();
}

function setDraft(c, why) {
  // The earlier tools had no naming settings: an import keeps the ones in use.
  const kv = S.set?.exists ? S.draft?.keyvault || {} : {}; // and what kvm shows
  const keep = Object.fromEntries(["use_naming", "external_secrets", "filters"].filter((k) => kv[k] != null).map((k) => [k, kv[k]]));
  S.draft = normalize({ ...c, naming: c.naming || S.draft?.naming, keyvault: { ...(c.keyvault || {}), ...keep } });
  S.dirty = true;
  drawSettings();
  if (why) toast(why);
}

async function seed(kind) {
  try {
    const r = await api(kind === "legacy" ? "/_palamar/api/settings/legacy" : "/_palamar/api/settings/seed");
    setDraft(r.config, kind === "legacy" ? T`Loaded ${r.path}. Review it, then Save.` : T("Loaded from the tools' own files. Review it, then Save."));
  } catch (e) { toast(e.message, true); }
}

function envRow(p, env, i) {
  const set = (k) => (e) => { env[k] = e.target.type === "checkbox" ? e.target.checked : e.target.value.trim(); S.dirty = true; };
  return h("tr", {},
    h("td", {}, h("input", { value: env.name || "", placeholder: "test", oninput: set("name") })),
    h("td", {}, h("input", { value: env.vault || "", placeholder: "kv-shop-test-01", oninput: set("vault") })),
    h("td", {}, h("input", { value: env.kube_context || "", placeholder: T("kube context"), oninput: set("kube_context") })),
    h("td", {}, h("input", { value: env.namespace || "", placeholder: "namespace", oninput: set("namespace") })),
    h("td", {}, h("label", { class: "check" }, h("input", { type: "checkbox", checked: !!env.prod, onchange: set("prod") }), "prod")),
    h("td", {}, env.postgres ? h("span", { class: "badge", title: T("PostgreSQL server (pgp.servers): edited on pgp's Settings page") },
      "🐘 " + [env.postgres, ...Object.values(env.postgres_servers || {})].join(", ")) : null),
    h("td", {}, h("button", { class: "btn sm danger", title: T("Remove environment"), onclick: () => {
      if (env.postgres && !confirm(T`${p.name}/${env.name} uses PostgreSQL server ${env.postgres}; pgp stops provisioning it there. Remove it?`)) return;
      p.environments.splice(i, 1); S.dirty = true; drawSettings();
    } }, "✕")));
}

function productBox(p, i) {
  return h("div", { class: "product" },
    h("div", { class: "row" },
      h("label", {}, T("Product "), h("input", { value: p.name || "", placeholder: "shop", title: T("The <app> of <app>-<env>--<scope>--<key> secret names"),
        oninput: (e) => { p.name = e.target.value.trim(); S.dirty = true; } })),
      h("span", { class: "spacer" }),
      h("button", { class: "btn sm", onclick: () => { p.environments.push({ name: "" }); S.dirty = true; drawSettings(); } }, T("+ Environment")),
      h("button", { class: "btn sm danger", onclick: () => {
        const n = (p.pgp?.services || []).length;
        if (!confirm(T`Remove product ${p.name || T("(unnamed)")} and its environments${n ? T` and its ${n} pgp services` : ""}?`)) return;
        S.draft.products.splice(i, 1); S.dirty = true; drawSettings();
      } }, T("Remove product"))),
    p.environments.length ? h("table", { class: "grid" },
      h("thead", {}, h("tr", {}, [T("Environment"), "Key Vault", T("Kube context"), T("Namespace"), "", "PostgreSQL", ""].map((t) => h("th", {}, t)))),
      h("tbody", {}, p.environments.map((env, j) => envRow(p, env, j)))) : h("p", { class: "muted" }, T("No environments yet.")));
}

function summary(c) {
  const kv = c.keyvault || {};
  const extra = [];
  if ((kv.prod_vaults || []).length) extra.push(T`production vaults outside the environments: ${kv.prod_vaults.join(", ")}`);
  if ((kv.non_prod_vaults || []).length) extra.push(T`non-production vaults: ${kv.non_prod_vaults.join(", ")}`);
  const ctx = Object.keys(kv.kube_contexts || {});
  if (ctx.length) extra.push(T`kube context overrides: ${ctx.length}`);
  if ((kv.filters || []).length) extra.push(T`filters: ${kv.filters.length}`);
  if (kv.use_naming === false) extra.push(T("the name layout is off"));
  if (c.naming) extra.push(T("secret names of your own (naming)"));
  const pg = c.pgp || {};
  const services = c.products.reduce((n, p) => n + ((p.pgp && p.pgp.services) || []).length, 0);
  const pgLine = (pg.servers || []).length || services
    ? T`pgp: ${(pg.servers || []).length} PostgreSQL servers, ${(pg.server_roles || []).length} server roles, ${services} services, Key Vault ${pg.key_vault ? T("on") : T("off")}`
    : T("pgp: not set up yet.");
  return h("div", { class: "note small" },
    h("div", {}, "kvm: ", extra.length ? extra.join("; ") : T("nothing besides the environments above."), " ", h("a", { href: "/kvm/" }, T("Edit in kvm →"))),
    h("div", {}, pgLine, " ", h("a", { href: "/pgp/" }, T("Edit in pgp →"))));
}

function helmfileBox(f) {
  const text = (v) => v;
  const list = (v) => v.split(",").map((x) => x.trim()).filter(Boolean);
  // One setting: its name, the input and what it does, below each other.
  const field = (name, k, read, attrs, help) => h("div", { class: "field" },
    h("label", { for: `hf-${k}` }, name),
    h("input", { id: `hf-${k}`, value: Array.isArray(f[k]) ? f[k].join(", ") : f[k] || "", ...attrs,
      oninput: (e) => { f[k] = read(e.target.value.trim()); S.dirty = true; } }),
    h("p", { class: "muted small" }, help));
  return h("div", { class: "fields" },
    h("section", {}, h("h3", {}, T("Helmfile file")),
      field(T("Path"), "file", text, { placeholder: "~/src/infra/helmfile.yaml.gotmpl" },
        T("hfm loads it; empty uses hfm.yaml's file. A change is picked up by hfm's Reload."))),
    h("section", {}, h("h3", {}, T("Test environments")),
      h("p", { class: "small" }, T("An environment is production unless it is marked as a test one here. An apply to production asks you to type PROD.")),
      field(T("Name of the value"), "test_key", text, { placeholder: "tier" },
        T("A top-level value of the environment in the Helmfile. Empty: tier.")),
      field(T("It means test when it is"), "test_values", list, { placeholder: "test" },
        T("One or more, separated by commas. Empty: test.")),
      h("p", { class: "small example" }, T("Example: with the name "), h("code", {}, "stage"), T(" and the values "), h("code", {}, "nonprod, dev"),
        T(", an environment with "), h("code", {}, "stage: nonprod"), T(" is a test environment.")),
      h("p", { class: "muted small" }, T("What you enter in these two replaces the default rule tier = test and is not added to it: environments marked only with tier = test become production.")),
      field(T("Test environments by name"), "test_envs", list, { placeholder: "dev, staging" },
        T("These are test environments whatever their values say. Separate several with commas."))),
    h("section", {}, h("h3", {}, T("Performance")),
      field(T("Parallel diffs"), "concurrency", Number, { type: "number", min: 1, max: 100, placeholder: "8" },
        T("How many diffs run at once, 1-100. Empty: 8. Applies always run one at a time."))),
    h("p", { class: "muted small" }, T("An empty field uses the same setting of hfm.yaml first, if there is one.")));
}

// The tools palamar shows; an empty list in the file means all of them.
function toolsBox(c) {
  const on = (name) => !c.tools.length || c.tools.includes(name);
  const toggle = (name) => (e) => {
    const next = S.tools.map((t) => t.name).filter((n) => (n === name ? e.target.checked : on(n)));
    if (!next.length) { e.target.checked = true; toast(T("Keep at least one tool on."), true); return; }
    c.tools = next; S.dirty = true;
  };
  return h("div", { class: "row" }, S.tools.map((t) => h("label", { class: "check", title: M(t.about) },
    h("input", { type: "checkbox", checked: on(t.name), onchange: toggle(t.name) }), `${t.icon} ${t.title}`)),
  h("span", { class: "muted small" }, T("Turned-off tools leave the portal and the top bar; their settings stay.")));
}

function drawSettings() {
  const st = S.set, c = S.draft;
  const top = st.exists
    ? h("p", { class: "muted" }, T("File: "), h("code", {}, st.file), T(". kvm, pgp and hfm read it; their own Settings pages edit their part of it."))
    : h("div", { class: "note warn" },
      h("div", {}, T("There is no shared file yet ("), h("code", {}, st.file), T("), so each tool uses its own file. Saving here creates it, and from then on kvm, pgp and hfm read it.")),
      h("div", { class: "row mt" }, T("Start from:"),
        h("button", { class: "btn sm", onclick: () => seed("tools") }, T("The tools' own files")),
        st.legacy_exists ? h("button", { class: "btn sm", onclick: () => seed("legacy") }, T("The earlier ops config")) : null,
        h("button", { class: "btn sm", onclick: () => setDraft(emptyConfig()) }, T("Nothing"))));
  fill($("set-body"),
    top,
    st.exists && st.legacy_exists ? h("div", { class: "row" }, h("button", { class: "btn sm", onclick: () => seed("legacy") }, T`Import ${st.legacy_path}`),
      h("span", { class: "muted small" }, T("replaces the page's draft; nothing is written until you save"))) : null,
    h("h2", {}, T("Language")),
    h("div", { class: "row" }, window.languageSwitch(), h("span", { class: "muted small" }, T("Changes every tool at once, in this browser."))),
    h("h2", {}, T("Tools")),
    toolsBox(c),
    h("h2", {}, T("Products and environments")),
    h("p", { class: "muted small" }, T("An environment's vault is what kvm opens and where pgp stores credentials; the prod flag asks for confirmation before writes.")),
    c.products.map(productBox),
    h("button", { class: "btn", onclick: () => { c.products.push({ name: "", environments: [{ name: "" }] }); S.dirty = true; drawSettings(); } }, T("+ Product")),
    h("h2", {}, "Helmfile"),
    helmfileBox(c.helmfile),
    h("h2", {}, T("Other parts")),
    summary(c),
    h("div", { class: "actions" },
      h("button", { class: "btn primary", onclick: save }, st.exists ? T("Save") : T`Create ${st.file.split("/").pop()}`),
      h("button", { class: "btn", onclick: loadSettings }, T("Discard changes"))));
}

function cleanDraft(c) {
  c = clone(c);
  c.products = c.products.filter((p) => p.name || p.environments.length).map((p) => ({
    name: p.name, environments: p.environments.filter((e) => e.name), pgp: p.pgp || null,
  }));
  return c;
}

async function save() {
  try {
    S.set = await api("/_palamar/api/settings", "PUT", { sha: S.set.sha, config: cleanDraft(S.draft) });
    S.draft = normalize(S.set.config);
    S.dirty = false;
    drawSettings();
    toast(T`Saved ${S.set.file}. The tools use it from their next request; hfm on Reload.`);
    pollHealthOnce();
  } catch (e) { toast(e.message, true); }
}

// ---- setup (first run) -----------------------------------------------------------------
async function loadSetup() {
  try { S.setup = await api("/_palamar/api/setup"); } catch (e) { fill($("setup-body"), h("p", { class: "note warn" }, e.message)); return; }
  const st = S.setup;
  if (!st.needed) { fill($("setup-body"), h("p", {}, T("palamar is set up: "), h("code", {}, st.file), T(". Change the tools on the "), h("a", { href: "#settings" }, T("⚙ Shared settings")), T(" page."))); return; }
  const seeded = seedSummary(st.seed);
  S.pick = {
    tools: new Set(st.tools.map((t) => t.name)),
    start: seeded.length ? "tools" : st.legacy ? "legacy" : "empty",
    helmfile: (st.seed && st.seed.helmfile && st.seed.helmfile.file) || "",
    naming: null, // not answered: as the start point has it
  };
  drawSetup();
}

// What the tools' own files hold, one line each ([] when there is nothing).
function seedSummary(c) {
  if (!c) return [];
  const out = [];
  const products = c.products || [];
  if (products.length) out.push(T`${products.length} product(s): ` + products.map((p) => `${p.name} (${(p.environments || []).map((e) => e.name).join(", ")})`).join("; "));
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

function drawSetup() {
  const st = S.setup, p = S.pick;
  const seeded = seedSummary(st.seed);
  const toolCard = (t) => {
    const on = p.tools.has(t.name);
    return h("label", { class: "card pick" + (on ? " on" : "") },
      h("div", { class: "t" }, h("input", { type: "checkbox", checked: on, onchange: (e) => {
        if (e.target.checked) p.tools.add(t.name); else p.tools.delete(t.name);
        drawSetup();
      } }), `${t.icon} ${t.title}`),
      h("div", { class: "d" }, M(t.about) || ""),
      t.needs.length ? h("ul", { class: "needs" }, t.needs.map(needLine)) : null);
  };
  const missing = st.tools.filter((t) => p.tools.has(t.name)).flatMap((t) => t.needs.filter((n) => !n.path && !n.optional).map((n) => n.cmd));
  const radio = (value, label, detail, disabled) => h("label", { class: "choice" + (disabled ? " dis" : "") },
    h("input", { type: "radio", name: "start", checked: p.start === value, disabled, onchange: () => { p.start = value; drawSetup(); } }),
    h("div", {}, h("div", {}, label), detail ? h("div", { class: "muted small" }, detail) : null));
  const named = p.naming ?? (p.start === "tools" ? st.seed?.keyvault?.use_naming === true : p.start === "legacy");
  const layout = (value, label, detail) => h("label", { class: "choice" },
    h("input", { type: "radio", name: "layout", checked: named === value, onchange: () => { p.naming = value; drawSetup(); } }),
    h("div", {}, h("div", {}, label), h("div", { class: "muted small" }, detail)));
  fill($("setup-body"),
    h("div", { class: "row" }, h("span", { class: "muted" }, T("Language")), window.languageSwitch()),
    h("h2", {}, T("1. Tools")),
    h("div", { class: "cards" }, st.tools.map(toolCard)),
    missing.length ? h("div", { class: "note warn" }, T("Not found on PATH: "), [...new Set(missing)].join(", "),
      T(". Install them before you use those tools; palamar runs them with your own logins.")) : null,
    h("h2", {}, T("2. Start from")),
    radio("tools", T("The tools' own files (kvm.yaml, pgp.yaml, hfm.yaml)"),
      st.seed_error ? T("They could not be read: ") + M(st.seed_error) : seeded.length ? seeded.join(" · ") : T("Nothing found in them."),
      !!st.seed_error || !seeded.length),
    st.legacy ? radio("legacy", T("The earlier ops config"), st.legacy_path) : null,
    radio("empty", T("Nothing"), T("Add products and environments on the Settings page afterwards.")),
    p.tools.has("kvm") ? [h("h2", {}, T("Do your secret names follow a layout?")),
      layout(false, T("No, just show my vaults"), T("A clear list of your secrets, with search and your own filters.")),
      layout(true, T("Yes, such as <app>-<env>--<scope>--<key>"), T("Adds apps, environments and scopes, and compares environments. You can describe your own layout afterwards.")),
      h("p", { class: "muted small" }, T("You can change this at any time in kvm's settings."))] : null,
    p.tools.has("hfm") ? [h("h2", {}, "Helmfile"),
      h("div", { class: "row" }, h("input", { class: "wide", value: p.helmfile, placeholder: "~/src/infra/helmfile.yaml.gotmpl",
        oninput: (e) => { p.helmfile = e.target.value.trim(); } }),
      h("span", { class: "muted small" }, T("the helmfile hfm opens; empty keeps what the start point says")))] : null,
    h("p", { class: "muted small" }, T("This creates "), h("code", {}, st.file), T(". From then on hfm, kvm and pgp read it instead of their own files.")),
    h("div", { class: "actions" },
      h("button", { class: "btn primary", disabled: !p.tools.size, onclick: finishSetup }, T`Create ${st.file.split("/").pop()}`),
      h("button", { class: "btn", title: T("All tools stay on and use their own files; the portal offers setup again"),
        onclick: () => { localStorage.setItem(SKIP, "1"); location.hash = ""; } }, T("Skip for now"))));
}

async function finishSetup() {
  const p = S.pick;
  try {
    S.setup = await api("/_palamar/api/setup", "POST", { tools: [...p.tools], start: p.start, helmfile: p.helmfile, use_naming: p.naming });
    localStorage.removeItem(SKIP);
    S.set = null;
    const needProducts = (p.tools.has("kvm") || p.tools.has("pgp")) && p.start === "empty";
    toast(needProducts ? T("Created. Now add your products and environments.") : T`Created ${S.setup.file}.`);
    location.hash = needProducts ? "#settings" : "";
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
    fill($("setup-note"), st.needed ? h("div", { class: "note warn" }, T("palamar is not set up yet, so every tool runs from its own file. "),
      h("a", { href: "#setup" }, T("Set up →"))) : null);
    if (st.needed && !localStorage.getItem(SKIP) && !location.hash) location.hash = "#setup";
  } catch { /* ignore */ }
}

// ---- routing -----------------------------------------------------------------
function route() {
  const page = location.hash === "#settings" ? "settings" : location.hash === "#setup" ? "setup" : "home";
  for (const id of ["home", "settings", "setup"]) $(id).hidden = id !== page;
  if (page === "settings" && (!S.set || !S.dirty)) loadSettings();
  if (page === "setup") loadSetup();
  if (page === "home") checkSetup();
}
window.addEventListener("hashchange", route);
window.addEventListener("beforeunload", (e) => { if (S.dirty) e.preventDefault(); });
route();
pollHealth();
