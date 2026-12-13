"use strict";

const $ = (id) => document.getElementById(id);
const S = { health: [], set: null, draft: null, dirty: false };

const ABOUT = {
  hfm: "Diff and apply Helmfile releases per environment, and bump chart versions.",
  kvm: "Browse, compare and edit Azure Key Vault secrets with your az login session.",
  pgp: "Create PostgreSQL roles and databases per service, with or without Key Vault.",
};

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
  if (!res.ok) throw new Error(typeof data.detail === "string" ? data.detail : `HTTP ${res.status}`);
  return data;
}

function toast(msg, err = false) {
  const t = h("div", { class: "toast" + (err ? " err" : "") }, msg);
  $("toasts").append(t);
  setTimeout(() => t.remove(), err ? 9000 : 4000);
}

// ---- portal ------------------------------------------------------------------
function drawCards() {
  fill($("cards"), S.health.map((t, i) => h("a", { class: "card", href: `/${t.name}/` },
    h("div", { class: "t" }, `${t.icon} ${t.title}`, h("span", { class: "spacer" }), h("span", { class: "badge" }, `Alt+${i + 1}`)),
    h("div", { class: "d" }, ABOUT[t.name] || ""),
    h("div", { class: "st" }, h("span", { class: "dot " + t.state }),
      t.state === "ready" ? "Ready" : t.state === "loading" ? "Starting…" : "Could not start"),
    t.error ? h("div", { class: "err" }, t.error) : null,
    t.state === "error" ? h("button", { class: "btn sm mt", title: "Build it again, e.g. after fixing its settings",
      onclick: (e) => { e.preventDefault(); retry(t.name); } }, "↻ Retry") : null)));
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
  return { products: [], keyvault: { prod_vaults: [], non_prod_vaults: [], kube_contexts: {} }, helmfile: { file: "" }, pgp: {} };
}

function normalize(c) {
  c = clone(c || {});
  const e = emptyConfig();
  c.products = (c.products || []).map((p) => ({ name: p.name, environments: p.environments || [] }));
  c.keyvault = { ...e.keyvault, ...(c.keyvault || {}) };
  c.helmfile = { file: (c.helmfile && c.helmfile.file) || "" };
  c.pgp = c.pgp || {};
  return c;
}

async function loadSettings() {
  try {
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
  S.draft = normalize(c);
  S.dirty = true;
  drawSettings();
  if (why) toast(why);
}

async function seed(kind) {
  try {
    const r = await api(kind === "legacy" ? "/_palamar/api/settings/legacy" : "/_palamar/api/settings/seed");
    setDraft(r.config, kind === "legacy" ? `Loaded ${r.path}. Review it, then Save.` : "Loaded from the tools' own files. Review it, then Save.");
  } catch (e) { toast(e.message, true); }
}

function envRow(p, env, i) {
  const set = (k) => (e) => { env[k] = e.target.type === "checkbox" ? e.target.checked : e.target.value.trim(); S.dirty = true; };
  return h("tr", {},
    h("td", {}, h("input", { value: env.name || "", placeholder: "test", oninput: set("name") })),
    h("td", {}, h("input", { value: env.vault || "", placeholder: "kv-shop-test-01", oninput: set("vault") })),
    h("td", {}, h("input", { value: env.kube_context || "", placeholder: "kube context", oninput: set("kube_context") })),
    h("td", {}, h("input", { value: env.namespace || "", placeholder: "namespace", oninput: set("namespace") })),
    h("td", {}, h("label", { class: "check" }, h("input", { type: "checkbox", checked: !!env.prod, onchange: set("prod") }), "prod")),
    h("td", {}, env.postgres ? h("span", { class: "badge", title: "PostgreSQL server: edited on pgp's Settings page" }, "🐘 " + (env.postgres.admin_host || "postgres")) : null),
    h("td", {}, h("button", { class: "btn sm danger", title: "Remove environment", onclick: () => {
      if (env.postgres && !confirm(`${p.name}/${env.name} has PostgreSQL settings; they go too. Remove it?`)) return;
      p.environments.splice(i, 1); S.dirty = true; drawSettings();
    } }, "✕")));
}

function productBox(p, i) {
  return h("div", { class: "product" },
    h("div", { class: "row" },
      h("label", {}, "Product ", h("input", { value: p.name || "", placeholder: "shop", title: "The <app> of <app>-<env>--<scope>--<key> secret names",
        oninput: (e) => { p.name = e.target.value.trim(); S.dirty = true; } })),
      h("span", { class: "spacer" }),
      h("button", { class: "btn sm", onclick: () => { p.environments.push({ name: "" }); S.dirty = true; drawSettings(); } }, "+ Environment"),
      h("button", { class: "btn sm danger", onclick: () => {
        if (!confirm(`Remove product ${p.name || "(unnamed)"} and its environments?`)) return;
        S.draft.products.splice(i, 1); S.dirty = true; drawSettings();
      } }, "Remove product")),
    p.environments.length ? h("table", { class: "grid" },
      h("thead", {}, h("tr", {}, ["Environment", "Key Vault", "Kube context", "Namespace", "", "PostgreSQL", ""].map((t) => h("th", {}, t)))),
      h("tbody", {}, p.environments.map((env, j) => envRow(p, env, j)))) : h("p", { class: "muted" }, "No environments yet."));
}

function summary(c) {
  const kv = c.keyvault || {};
  const extra = [];
  if ((kv.prod_vaults || []).length) extra.push(`production vaults outside the environments: ${kv.prod_vaults.join(", ")}`);
  if ((kv.non_prod_vaults || []).length) extra.push(`non-production vaults: ${kv.non_prod_vaults.join(", ")}`);
  const ctx = Object.keys(kv.kube_contexts || {});
  if (ctx.length) extra.push(`kube context overrides: ${ctx.length}`);
  const pg = c.pgp || {};
  const pgLine = pg.product || (pg.services || []).length || pg.services_file
    ? `pgp: product ${pg.product || "(first with PostgreSQL)"}, Key Vault ${pg.key_vault ? "on" : "off"}, ${pg.services_file ? "services from " + pg.services_file : (pg.services || []).length + " services"}`
    : "pgp: not set up yet.";
  return h("div", { class: "note small" },
    h("div", {}, "kvm: ", extra.length ? extra.join("; ") : "nothing besides the environments above.", " ", h("a", { href: "/kvm/" }, "Edit in kvm →")),
    h("div", {}, pgLine, " ", h("a", { href: "/pgp/" }, "Edit in pgp →")));
}

function drawSettings() {
  const st = S.set, c = S.draft;
  const top = st.exists
    ? h("p", { class: "muted" }, "File: ", h("code", {}, st.file), ". kvm, pgp and hfm read it; their own Settings pages edit their part of it.")
    : h("div", { class: "note warn" },
      h("div", {}, "There is no shared file yet (", h("code", {}, st.file), "), so each tool uses its own file. Saving here creates it, and from then on kvm, pgp and hfm read it."),
      h("div", { class: "row mt" }, "Start from:",
        h("button", { class: "btn sm", onclick: () => seed("tools") }, "The tools' own files"),
        st.legacy_exists ? h("button", { class: "btn sm", onclick: () => seed("legacy") }, "The earlier ops config") : null,
        h("button", { class: "btn sm", onclick: () => setDraft(emptyConfig()) }, "Nothing")));
  fill($("set-body"),
    top,
    st.exists && st.legacy_exists ? h("div", { class: "row" }, h("button", { class: "btn sm", onclick: () => seed("legacy") }, "Import " + st.legacy_path),
      h("span", { class: "muted small" }, "replaces the page's draft; nothing is written until you save")) : null,
    h("h2", {}, "Products and environments"),
    h("p", { class: "muted small" }, "An environment's vault is what kvm opens and where pgp stores credentials; the prod flag asks for confirmation before writes."),
    c.products.map(productBox),
    h("button", { class: "btn", onclick: () => { c.products.push({ name: "", environments: [{ name: "" }] }); S.dirty = true; drawSettings(); } }, "+ Product"),
    h("h2", {}, "Helmfile"),
    h("div", { class: "row" }, h("input", { value: c.helmfile.file, placeholder: "~/src/infra/helmfile.yaml.gotmpl", class: "wide",
      oninput: (e) => { c.helmfile.file = e.target.value.trim(); S.dirty = true; } }),
      h("span", { class: "muted small" }, "hfm loads it; empty uses hfm.yaml's file. A change is picked up by hfm's ↻ Reload.")),
    h("h2", {}, "Other parts"),
    summary(c),
    h("div", { class: "actions" },
      h("button", { class: "btn primary", onclick: save }, st.exists ? "Save" : "Create " + st.file.split("/").pop()),
      h("button", { class: "btn", onclick: loadSettings }, "Discard changes")));
}

function cleanDraft(c) {
  c = clone(c);
  c.products = c.products.filter((p) => p.name || p.environments.length).map((p) => ({
    name: p.name, environments: p.environments.filter((e) => e.name),
  }));
  return c;
}

async function save() {
  try {
    S.set = await api("/_palamar/api/settings", "PUT", { sha: S.set.sha, config: cleanDraft(S.draft) });
    S.draft = normalize(S.set.config);
    S.dirty = false;
    drawSettings();
    toast("Saved " + S.set.file + ". The tools use it from their next request; hfm on ↻ Reload.");
  } catch (e) { toast(e.message, true); }
}

// ---- routing -----------------------------------------------------------------
function route() {
  const settings = location.hash === "#settings";
  $("home").hidden = settings;
  $("settings").hidden = !settings;
  if (settings && (!S.set || !S.dirty)) loadSettings();
}
window.addEventListener("hashchange", route);
window.addEventListener("beforeunload", (e) => { if (S.dirty) e.preventDefault(); });
route();
pollHealth();
