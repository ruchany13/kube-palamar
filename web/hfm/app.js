"use strict";

// Old bookmarks may still carry a "#t=…" token fragment; it is no longer used.
if (location.hash.startsWith("#t=")) history.replaceState(null, "", location.pathname);

const $ = (id) => document.getElementById(id);
const S = {
  state: null, view: "releases", sel: new Set(), envs: new Set(), q: "", showInactive: false, open: null,
  jobs: [], jobId: null, job: null, openRuns: new Set(), outputs: {}, applySel: {}, poll: null,
  versions: { candidates: [], results: {} }, updSel: new Set(), updTarget: {}, onlyUpdates: false, checking: false,
  vdiff: {}, vdLoading: null,
  live: { contexts: {}, definitions: {}, sync: {}, scan_job: null }, liveBusy: false, scanPoll: null, onlyDrift: false, onlyDriftUpd: false, detailsOpen: false,
  setPanel: false, setDraft: null, // the Settings panel and what was typed in it
  envPanel: null, envPick: {}, // the Environments panel: null opens it when something was not asked yet
};

// ---- helpers ---------------------------------------------------------------
async function api(path, opts = {}) {
  const headers = { "X-HFM": "1", ...(opts.headers || {}) };
  if (opts.body !== undefined) headers["Content-Type"] = "application/json";
  const res = await fetch(path.replace(/^\//, ""), { method: opts.method || (opts.body !== undefined ? "POST" : "GET"), headers,
    body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const d = data.detail;
    throw new Error(typeof d === "string" ? M(d) : d ? JSON.stringify(d) : `HTTP ${res.status}`);
  }
  return data;
}

function modal(build, cls = "") {
  return new Promise((resolve) => {
    $("modal").className = "modal" + (cls ? " " + cls : "");
    const close = (v) => { $("modal-bg").hidden = true; $("modal").replaceChildren(); $("modal").className = "modal"; resolve(v); };
    fill($("modal"), build(close));
    $("modal-bg").hidden = false;
  });
}

function badge(text, cls = "") { return h("span", { class: "badge " + cls }, text); }
const envInfo = (name) => S.state.envs.find((e) => e.name === name) || {};
const envChip = (name) => badge(name, envInfo(name).prod ? "prod" : "test");
const fmtTime = (t) => (t ? new Date(t * 1000).toLocaleTimeString(DATES) : "");
const STATUS = {
  pending: [T("pending"), ""], running: [T("running"), "run"], changes: [T("changes"), "warn"],
  no_changes: [T("no changes"), "ok"], error: [T("error"), "err"], cancelled: [T("cancelled"), ""], skipped: [T("skipped"), ""],
  applied: [T("applied"), "ok"], conflict: [T("diff differs per env"), "warn"], done: [T("done"), "ok"],
};
const statusBadge = (s) => badge((STATUS[s] || [s])[0], (STATUS[s] || [])[1] || "");
function summaryText(s) {
  if (!s || s.added === undefined) return "";
  return `+${s.added} ~${s.changed} -${s.removed}`;
}
const shortExpr = (e) => e.replace(/^\{\{-?\s*|\s*-?\}\}$/g, "").replace(/\.Environment\.Values\./g, "");

// ---- state -----------------------------------------------------------------
async function loadState(reload = false) {
  $("reload").classList.add("busy");
  try {
    S.state = reload ? await api("/api/reload", { body: {} }) : await api("/api/state");
    $("file").textContent = S.state.file;
    $("file").title = S.state.file;
    const names = new Set(S.state.envs.map((e) => e.name));
    S.envs = new Set([...S.envs].filter((e) => names.has(e)));
    S.sel = new Set([...S.sel].filter((i) => S.state.definitions[i]?.active));
    renderState();
    if (reload && !S.state.problem) { toast(T("Helmfile reloaded.")); loadLive(true); }
  } catch (e) { toast(e.message, true); }
  finally { $("reload").classList.remove("busy"); }
}

function renderState() {
  renderProtection(); renderSettings(); renderEnvSetup(); renderEnvFailures(); renderReleases(); renderDrawer();
  if (S.view === "jobs" && S.job) renderJob();
}

// ---- settings ----------------------------------------------------------------
// The panel is also the page while there is no Helmfile to show.
function renderSettings() {
  const box = $("settings"), st = S.state.settings, problem = S.state.problem, own = st.hfm_yaml || {};
  const show = S.setPanel || !!problem;
  box.hidden = !show;
  $("set-open").setAttribute("aria-expanded", String(show));
  $("views").hidden = $("env-open").hidden = !!problem;
  $("view-releases").classList.toggle("no-file", !!problem);
  if (problem && S.view !== "releases") setView("releases");
  if (!show) { S.setDraft = null; box.replaceChildren(); return; }
  const d = S.setDraft ||= { helmfile: st.helmfile, concurrency: st.concurrency || "" };
  const field = (id, name, help, attrs) => h("div", { class: "field" }, h("label", { for: id }, name),
    h("input", { id, ...attrs }), h("p", { class: "muted small" }, help));
  fill(box,
    h("h2", {}, !problem ? T("Settings") : S.state.file ? T("hfm could not load your Helmfile") : T("Where is your Helmfile?")),
    problem && S.state.file ? [h("p", { class: "mono small" }, S.state.file), h("pre", { class: "box err-text" }, M(problem)),
      h("p", {}, T("Fix the file and press Reload, or choose another one here."))] : null,
    field("set-file", T("Helmfile path"), st.fixed ? T("hfm was started with --file or HFM_FILE, so it opens that file and not this one.")
      : own.helmfile ? T`If this is empty, hfm opens the file from hfm.yaml: ${own.helmfile}` : T("The file you run helmfile with on this computer."),
    { type: "text", class: "mono", value: d.helmfile, placeholder: "~/src/infra/helmfile.yaml.gotmpl", spellcheck: "false", oninput: (e) => { d.helmfile = e.target.value.trim(); } }),
    field("set-parallel", T("Parallel diffs"), T`How many diffs run at once, 1-100. If this is empty: ${own.concurrency || 8}. Applies always run one at a time.`,
      { type: "number", min: 1, max: 100, value: d.concurrency, placeholder: String(own.concurrency || 8), oninput: (e) => { d.concurrency = e.target.value; } }),
    st.error ? h("div", { class: "note err" }, T`hfm cannot read ${st.file}. Fix the file, then press Reload.`, h("pre", { class: "small" }, st.error)) : null,
    h("div", { class: "row" }, h("button", { class: "btn primary", disabled: !!st.error, onclick: saveSettings }, T("Save")),
      problem ? null : h("button", { class: "btn", onclick: () => { S.setPanel = false; renderState(); } }, T("Close"))));
}

async function saveSettings(ev) {
  const was = S.state.settings.helmfile, { helmfile, concurrency } = S.setDraft;
  ev.target.disabled = true;
  try {
    S.state = await api("/api/settings", { method: "PUT", body: { sha: S.state.settings.sha, helmfile, concurrency: Number(concurrency) } });
    S.setPanel = false; S.setDraft = null;
    toast(T("Saved."));
    if (S.state.problem || helmfile !== was) await loadState(true); else renderState();
  } catch (e) { toast(e.message, true); ev.target.disabled = false; }
}

// ---- test or production? ----------------------------------------------------
const askable = () => S.state.envs.filter((e) => e.contexts.length);
const unasked = () => askable().filter((e) => e.mark.state === "new" || e.mark.state === "moved");
const isTestMark = (e) => S.envPick[e.name] ?? (e.mark.state === "test" || (e.mark.state === "new" && !!e.mark.suggest));
const byContexts = (envs) => { // the same kube contexts, the same box
  const boxes = new Map();
  for (const e of envs) {
    const key = e.contexts.join("\n");
    boxes.set(key, [...(boxes.get(key) || []), e]);
  }
  return [...boxes.values()];
};
const contextHead = (contexts) => h("div", {}, h("div", { class: "env-card-kind" }, contexts.length > 1 ? T("Kube contexts") : T("Kube context")),
  contexts.map((c) => h("div", { class: "mono env-card-name" }, c)));

// Why an environment counts as production although nobody said so.
function markNote(e) {
  if (e.mark.state === "moved") return T`its cluster changed (was ${(e.mark.was || []).join(", ") || "–"}); choose again`;
  if (e.mark.state !== "new") return "";
  return e.mark.suggest === "helmfile" ? T("not chosen yet; your Helmfile says tier: test")
    : e.mark.suggest ? T("not chosen yet; it is in test_envs of your settings") : T("not chosen yet");
}

function renderEnvSetup() {
  const box = $("env-setup"), open = unasked().length;
  $("env-open").replaceChildren(T("Environments"), ...(open ? [h("span", { class: "count" }, open)] : []));
  const show = !S.setPanel && (S.envPanel ?? open > 0) && askable().length > 0;
  box.hidden = !show;
  $("env-open").setAttribute("aria-expanded", String(show));
  if (!show) { box.replaceChildren(); return; }
  const pick = (envs, test) => { for (const e of envs) S.envPick[e.name] = test; renderEnvSetup(); };
  const choice = (e, test) => h("label", { class: (test ? "test" : "prod") + (isTestMark(e) === test ? " on" : "") },
    h("input", { type: "radio", name: `mark-${e.name}`, checked: isTestMark(e) === test, onchange: () => pick([e], test) }), test ? T("Test") : T("Prod"));
  const error = S.state.settings.error;
  const on = S.state.prod_confirmation;
  box.replaceChildren(
    h("h2", {}, T("Which environments are for testing?")),
    h("p", {}, on ? T("Mark the ones you can change freely as Test. Everything else counts as production: hfm asks you to type PROD before it applies anything there.")
      : T("Mark the ones you can change freely as Test. Everything else counts as production and is shown in red. hfm does not ask before it changes them, because protection is off.")),
    h("div", { class: "env-picker" }, byContexts(askable()).map((envs) => h("div", { class: "card env-card" },
      h("div", { class: "env-card-head" }, contextHead(envs[0].contexts),
        h("div", { class: "env-all" }, h("button", { class: "btn sm", onclick: () => pick(envs, true) }, T("All test")),
          h("button", { class: "btn sm", onclick: () => pick(envs, false) }, T("All prod")))),
      envs.map((e) => h("div", { class: "env-mark" },
        h("div", {}, h("div", { class: "mono" }, e.name), markNote(e) ? h("div", { class: "muted small" }, markNote(e)) : null),
        h("div", { class: "seg", role: "radiogroup", "aria-label": e.name }, choice(e, true), choice(e, false))))))),
    ...[
      error ? h("div", { class: "note err" }, T`hfm cannot read ${S.state.settings.file}, so everything counts as production. Fix the file, then press Reload.`, h("pre", { class: "small" }, error)) : null,
      h("div", { class: "row" },
        h("button", { class: "btn primary", disabled: !!error, onclick: saveEnvs }, T("Save")),
        h("button", { class: "btn", onclick: () => { S.envPanel = false; S.envPick = {}; renderEnvSetup(); } }, open ? T("Later") : T("Close")),
        open ? h("span", { class: "muted" }, T("Nothing changes until you save. Until then, environments you have not chosen count as production.")) : null),
      on ? h("div", { class: "row protect" }, h("span", { class: "muted small" }, T("Typing PROD before a production apply is on.")),
        h("button", { class: "btn ghost sm", disabled: !!error, onclick: turnProtectionOff }, T("Turn it off…"))) : null,
    ].filter(Boolean));
}

async function saveEnvs() {
  const envs = Object.fromEntries(askable().map((e) => [e.name, { test: isTestMark(e), contexts: e.contexts }]));
  try {
    S.state = await api("/api/envs", { method: "PUT", body: { sha: S.state.settings.sha, envs } });
    S.envPanel = null; S.envPick = {};
    renderState();
    toast(T("Saved. You can change this any time with the Environments button."));
  } catch (e) { toast(e.message, true); loadState(); } // the file or the clusters changed: show them, keep the picks
}

function renderProtection() {
  const box = $("unprotected");
  box.hidden = S.state.prod_confirmation;
  box.replaceChildren(...(box.hidden ? [] : [
    h("span", {}, T("Production is not protected.")),
    h("button", { class: "btn sm", onclick: () => setProtection(true) }, T("Turn protection on"))]));
}

async function setProtection(on) {
  try {
    // Turning it on must not fail because something else in the file changed meanwhile.
    if (on) S.state = await api("/api/state");
    S.state = await api("/api/prod-confirmation", { method: "PUT", body: { sha: S.state.settings.sha, on }, headers: on ? {} : { "X-HFM-Confirm": "OFF" } });
    renderState();
    if (on) toast(T("Protection is on: a production apply asks for PROD.")); // off: the bar says so
  } catch (e) { toast(e.message, true); loadState(); }
}

async function turnProtectionOff() {
  const word = T("OFF");
  const ok = await modal((close) => {
    const input = h("input", { type: "text", placeholder: T`Type ${word}`, autocomplete: "off" });
    const go = h("button", { class: "btn primary danger-fill", disabled: true, onclick: () => close(true) }, T("Turn off"));
    input.addEventListener("input", () => { go.disabled = input.value !== word; });
    return [h("h3", {}, T("Stop asking before production changes?")),
      h("p", {}, T("One click on Apply will then be enough to change production. This covers every environment and stays off until you turn it on again.")),
      h("p", { class: "muted" }, T("Only hfm is affected. kvm and pgp keep asking.")),
      h("div", { class: "note err" }, T`Type ${word} to confirm.`), input,
      h("div", { class: "actions" }, h("button", { class: "btn", onclick: () => close(false) }, T("Cancel")), go)];
  });
  if (ok) setProtection(false);
}

// Environments whose `helmfile build` failed are left out; show why, so the rest stays usable.
function renderEnvFailures() {
  const box = $("env-failures");
  const failed = S.state.failed_envs || [];
  box.hidden = !failed.length;
  box.replaceChildren(...(failed.length ? [
    h("div", {}, h("strong", { class: "warn-text" }, T`${failed.length} environment(s) cannot be used and are hidden: `),
      failed.map((f) => f.name).join(", "), h("span", { class: "muted" }, T(". Fix the Helmfile, then press Reload."))),
    ...failed.map((f) => h("details", { open: !!f.no_context }, h("summary", {}, f.no_context ? T`${f.name}: kube context not found` : `helmfile -e ${f.name} build`),
      h("pre", { class: "mono small" }, M(f.error)))),
  ] : []));
}

// ---- cluster status (helm list) ---------------------------------------------
const LIVE = {
  ok: [T("in sync"), "ok", "check"], unknown: [T("installed"), "ok", "check"], drift: [T("out of sync"), "warn", "alert"],
  missing: [T("missing on cluster"), "err", "x-circle"], failed: [T("helm failed"), "err", "x-circle"], unreachable: [T("unreachable"), "err", "circle-slash"],
  error: [T("status error"), "err", "x-circle"],
  pending: [T("not scanned"), ""],
};
const OUT_OF_SYNC = new Set(["drift", "missing", "failed"]);
const liveOf = (index) => S.live.definitions[index];
const liveInst = (index, id) => liveOf(index)?.installations.find((x) => x.id === id);
const isVersionStale = (index) => (liveOf(index)?.installations || []).some((i) => OUT_OF_SYNC.has(i.state));
function liveBadge(state, text) {
  const [label, cls, sign] = LIVE[state] || [state, ""];
  return badge([sign && icon(sign), text || label], cls + " with-icon");
}

function instLine(i) {
  const where = `${i.context} / ${i.namespace || "-"} / ${i.name}`;
  const ver = i.deployed || i.chart;
  return [where, (LIVE[i.state] || [i.state])[0], ver ? T`cluster ${ver}` : "",
    i.desired.length ? T`helmfile ${i.desired.join(", ")}` : "", i.revision ? T`rev ${i.revision}` : "",
    i.updated ? String(i.updated).slice(0, 16) : "", i.status && i.status !== "deployed" ? T`helm: ${i.status}` : "",
    M(i.error) || ""].filter(Boolean).join(" · ");
}

// local-helm has no version in Helmfile; the desired version comes from its Chart.yaml (reported by /api/live).
function wantedVersions(d) {
  if (d.versions.length) return d.versions;
  return [...new Set((liveOf(d.index)?.installations || []).flatMap((i) => i.desired))];
}

// Updates view: installations whose deployed chart version differs (helm list) → one target each (first env).
function versionStaleTargets(index) {
  return (liveOf(index)?.installations || []).filter((i) => OUT_OF_SYNC.has(i.state)).map((i) => ({ index, env: i.envs[0] }));
}

// ---- Releases sync state: latest `helmfile diff` result per installation ------
// Rescan runs `helmfile diff` for every active env target; manual diffs and applies update it too.
const SYNC = {
  changes: [T("out of sync"), "warn", "alert"], no_changes: [T("in sync"), "ok", "check"], applied: ["applied", "ok", "check"],
  error: [T("diff error"), "err", "x-circle"], scanning: [T("diffing…"), ""], none: [T("not diffed"), ""],
};
const SYNC_ORDER = ["error", "changes", "scanning", "none", "applied", "no_changes"];
const syncInst = (id) => S.live.sync?.[id];
function syncState(sy) {
  if (!sy) return "none";
  if (sy.status) return sy.status;
  return sy.scanning ? "scanning" : "none";
}
function defSync(d) {
  const states = d.installations.map((i) => syncState(syncInst(i.id)));
  return SYNC_ORDER.find((s) => states.includes(s)) || "none";
}
const isOutOfSync = (index) => S.state.definitions[index].installations.some((i) => syncInst(i.id)?.status === "changes");
function syncBadge(state) {
  const [label, cls, sign] = SYNC[state] || [state, ""];
  return badge([sign && icon(sign), label], cls + " with-icon");
}
function syncLine(i) {
  const sy = syncInst(i.id);
  const st = syncState(sy);
  const sm = sy?.summary || {};
  const counts = st === "changes" ? [sm.added && `+${sm.added}`, sm.changed && `~${sm.changed}`, sm.removed && `-${sm.removed}`]
    .filter(Boolean).join(" ") : "";
  return [`${i.context} / ${i.namespace || "-"} / ${i.name}`, SYNC[st][0], counts,
    sy?.envs?.length && st !== "no_changes" ? T`env ${sy.envs.join(", ")}` : "",
    sy?.at ? T`diffed ${fmtTime(sy.at)}` : "", sy?.scanning && sy.status ? T("re-diffing…") : ""].filter(Boolean).join(" · ");
}
// Out-of-sync installations → every env whose diff showed changes, so Diff → Apply covers exactly those.
function outOfSyncTargets(index) {
  return S.state.definitions[index].installations.flatMap((i) => {
    const sy = syncInst(i.id);
    return sy?.status === "changes" ? sy.envs.map((env) => ({ index, env })) : [];
  });
}

async function loadLive(refresh = false, contexts = null) {
  if (refresh) { S.liveBusy = true; renderLiveInfo(); renderReleases(); }
  const wasScanning = !!S.live.scan_job;
  try {
    S.live = refresh ? await api("/api/live/refresh", { body: { contexts } }) : await api("/api/live");
    const errs = Object.entries(S.live.contexts).filter(([, c]) => c.error);
    const names = (list) => list.map(([c]) => c || T("(current context)")).join(", ");
    const down = errs.filter(([, c]) => c.unreachable), failed = errs.filter(([, c]) => !c.unreachable);
    if (refresh && down.length) toast(T`Unreachable cluster: ${names(down)}`, true);
    if (refresh && failed.length) toast(T`helm list failed on: ${names(failed)}`, true);
    if (refresh && S.live.scan_error) toast(T`Sync scan not started: ${M(S.live.scan_error)}`, true);
    if (wasScanning && !S.live.scan_job && !refresh) {
      const n = S.state.definitions.filter((d) => isOutOfSync(d.index)).length;
      toast(n ? T`Sync scan finished: ${n} release(s) out of sync.` : T("Sync scan finished: everything in sync."));
    }
  } catch (e) { toast(e.message, true); }
  S.liveBusy = false;
  // Poll while the helmfile diff scan runs so badges fill in as each diff finishes.
  clearTimeout(S.scanPoll);
  if (S.live.scan_job) S.scanPoll = setTimeout(() => { loadLive(false); loadJobs(); }, 2000);
  renderLiveInfo(); renderReleases(); renderDrawer(); if (S.versions.candidates.length) renderUpdates();
}

function renderLiveInfo() {
  const times = Object.values(S.live.contexts).map((c) => c.at);
  const sync = Object.values(S.live.sync || {});
  const scanning = sync.filter((x) => x.scanning).length;
  const last = Math.max(0, ...sync.map((x) => x.at || 0));
  $("live-at").textContent = S.liveBusy ? T("scanning clusters…")
    : S.live.scan_job ? T`helmfile diff: ${scanning} installation(s) left…`
    : last ? T`diffed ${fmtTime(last)}` : times.length ? T`clusters scanned ${fmtTime(Math.min(...times))}` : "";
  $("live-refresh").disabled = S.liveBusy || !!S.live.scan_job;
}

function targets() {
  const out = [];
  const installs = new Set();
  for (const i of S.sel) {
    const d = S.state.definitions[i];
    for (const env of S.envs) {
      const t = d.targets[env];
      if (t && t.installed) { out.push({ index: i, env }); installs.add(t.installation_id); }
    }
  }
  return { list: out, installs: installs.size };
}

// ---- releases view ---------------------------------------------------------
function chartShort(d) {
  return [...new Set(d.charts.map((c) => {
    const base = c.replace(/\/+$/, "").split("/").pop();
    if (d.kind === "kustomize") { const m = c.match(/kustomize\/([^/]+)/); return m ? `kustomize/${m[1]}` : "kustomize"; }
    if (d.kind === "local-helm") return `local/${base}`;
    if (d.kind === "oci") return `oci/${base}`;
    return c;
  }))].join(", ");
}

function visibleDefs() {
  const q = S.q.trim().toLowerCase();
  return S.state.definitions.filter((d) => {
    if (!S.showInactive && !d.active) return false;
    if (S.onlyDrift && !isOutOfSync(d.index)) return false;
    if (!q) return true;
    const hay = [d.label, d.comment, d.charts.join(" "), d.installed_expr, d.kind,
      d.installations.map((i) => `${i.context} ${i.namespace} ${i.name}`).join(" "), d.active_envs.join(" ")]
      .join(" ").toLowerCase();
    return q.split(/\s+/).every((w) => hay.includes(w));
  });
}

function statusCell(d) {
  if (!d.active) return h("span", { class: "muted" }, T("not installed"));
  return h("span", { title: d.installations.map(syncLine).join("\n") }, syncBadge(defSync(d)));
}

// Env chip that also carries the sync state of the installation behind that env.
function envStateChip(d, env) {
  const t = d.targets[env];
  const sy = t && syncInst(t.installation_id);
  // The color says test or production, the icon what this env's own diff showed (not that of another env of the same installation).
  const [label, , sign] = (sy && ["changes", "error"].includes(sy.status) && sy.envs.includes(env) && SYNC[sy.status])
    || (t && liveInst(d.index, t.installation_id)?.state === "unreachable" && LIVE.unreachable) || [];
  const inst = t && d.installations.find((i) => i.id === t.installation_id);
  return h("span", { class: `badge ${envInfo(env).prod ? "prod" : "test"} with-icon`, title: inst ? syncLine(inst) : env },
    env, sign && icon(sign, label));
}

function renderReleases() {
  const defs = visibleDefs();
  $("rel-count").textContent = T`${defs.length} / ${S.state.definitions.length} releases`;
  $("rows").replaceChildren(...defs.map((d) => {
    const cb = h("input", { type: "checkbox", checked: S.sel.has(d.index), disabled: !d.active, title: T("Select for diff / apply"),
      onclick: (ev) => { ev.stopPropagation(); ev.target.checked ? S.sel.add(d.index) : S.sel.delete(d.index); renderReleases(); } });
    const ver = wantedVersions(d);
    return h("tr", { class: (S.sel.has(d.index) ? "sel" : "") + (S.open === d.index ? " open" : "") + (d.active ? "" : " inactive"),
      onclick: () => { S.open = S.open === d.index ? null : d.index; renderReleases(); renderDrawer(); } },
      h("td", { class: "cb", onclick: (ev) => ev.stopPropagation() }, cb),
      h("td", {}, h("div", { class: "name" }, d.label), d.comment ? h("div", { class: "muted small" }, d.comment) : null),
      h("td", { class: "name muted opt", title: d.charts.join("\n") }, chartShort(d)),
      h("td", { class: "mono" }, ver.join(", ") || h("span", { class: "muted" }, "—")),
      h("td", { class: "status" }, statusCell(d)),
      h("td", { class: "envs" }, d.active_envs.map((e) => envStateChip(d, e))));
  }));
  const vis = defs.filter((d) => d.active);
  $("sel-all").checked = vis.length > 0 && vis.every((d) => S.sel.has(d.index));
  renderActionPanel();
}

// Shown only when releases are selected: pick target envs (only where the selection is installed), then run.
function renderActionPanel() {
  const panel = $("action-panel");
  if (!S.sel.size) { panel.hidden = true; return; }
  panel.hidden = false;
  const defs = [...S.sel].map((i) => S.state.definitions[i]);
  const avail = S.state.envs.filter((e) => defs.some((d) => d.targets[e.name]?.installed));
  S.envs = new Set([...S.envs].filter((n) => avail.some((e) => e.name === n)));
  const pick = (names) => { S.envs = new Set(names); renderActionPanel(); };
  const stale = new Set(defs.flatMap((d) => outOfSyncTargets(d.index).map((t) => t.env)));
  const t = targets();
  const prod = t.list.some((x) => envInfo(x.env).prod);
  panel.replaceChildren(
    h("div", { class: "row" },
      h("b", {}, T`${S.sel.size} release${S.sel.size > 1 ? "s" : ""} selected`),
      h("span", { class: "muted" }, T("· choose target environments")), h("div", { class: "spacer" }),
      h("button", { class: "btn ghost sm", onclick: () => { S.sel.clear(); renderReleases(); } }, T("Clear selection"))),
    h("p", { class: "muted small env-help" }, T("Each box is a kube context from your kubeconfig, that is, one Kubernetes cluster. The rows in it are the Helmfile environments installed on that cluster; an environment that uses several has a box naming all of them. Before an apply to production hfm asks you to type PROD.")),
    h("div", { class: "env-picker" }, byContexts(avail).map((envs) => {
      // A cluster can have both kinds: then each production environment carries the mark, not the card.
      const isProd = envs.every((e) => e.prod);
      return h("div", { class: "card env-card" },
        h("div", { class: "env-card-head" }, contextHead(envs[0].contexts), isProd ? prodBadge() : null),
        envs.map((e) => {
          const n = defs.filter((d) => d.targets[e.name]?.installed).length;
          return h("label", { class: "env-opt" + (S.envs.has(e.name) ? " on" : "") },
            h("input", { type: "checkbox", checked: S.envs.has(e.name),
              onchange: (ev) => { ev.target.checked ? S.envs.add(e.name) : S.envs.delete(e.name); renderActionPanel(); } }),
            h("span", { class: "mono" }, e.name),
            e.prod && !isProd ? prodBadge() : null,
            stale.has(e.name) ? h("span", { class: "warn-text", title: T("Has out-of-sync installations") }, icon("alert", T("Has out-of-sync installations"))) : null,
            defs.length > 1 ? h("span", { class: "muted small" }, `${n}/${defs.length}`) : null);
        }));
    })),
    h("div", { class: "row" },
      h("span", { class: "muted small" }, T("Quick:")),
      h("button", { class: "btn ghost sm", onclick: () => pick(avail.map((e) => e.name)) }, T("All")),
      h("button", { class: "btn ghost sm", onclick: () => pick(avail.filter((e) => !e.prod).map((e) => e.name)) }, T("Test")),
      h("button", { class: "btn ghost sm", onclick: () => pick(avail.filter((e) => e.prod).map((e) => e.name)) }, T("Prod")),
      stale.size ? h("button", { class: "btn ghost sm", onclick: () => pick([...stale]) }, T("Out of sync")) : null,
      h("button", { class: "btn ghost sm", onclick: () => pick([]) }, T("None")),
      h("div", { class: "spacer" }),
      t.list.length ? h("span", {}, h("b", {}, T`${t.list.length} target${t.list.length > 1 ? "s" : ""}`),
        h("span", { class: "muted" }, T` → ${t.installs} installation${t.installs > 1 ? "s" : ""}`))
        : h("span", { class: "muted" }, T("No environment selected")),
      prod ? prodBadge() : null,
      h("button", { class: "btn", disabled: !t.list.length, onclick: () => startDiff("diff") }, T("Diff")),
      h("button", { class: "btn primary", disabled: !t.list.length, onclick: () => startDiff("apply") }, T("Diff → Apply"))));
}

async function startDiff(intent, list) {
  try {
    const job = await api("/api/jobs/diff", { body: { targets: list || targets().list, intent } });
    S.applySel[job.id] = null;
    openJob(job.id);
  } catch (e) { toast(e.message, true); }
}

function renderDrawer() {
  const dr = $("drawer");
  if (S.open === null || S.view !== "releases" || !S.state.definitions[S.open]) { dr.hidden = true; return; }
  const d = S.state.definitions[S.open];
  dr.hidden = false;
  const l = liveOf(d.index);
  const rows = d.installations.map((i) => ({ i, l: l?.installations.find((x) => x.id === i.id) }));
  const ver = wantedVersions(d);
  const perRowDesired = new Set(rows.map((r) => (r.l?.desired || []).join(","))).size > 1;
  const stale = outOfSyncTargets(d.index);
  const firstEnv = d.active_envs[0];
  const values = firstEnv ? d.targets[firstEnv].values : [];
  dr.replaceChildren(...[
    h("div", { class: "row" }, h("h3", {}, d.label), h("div", { class: "spacer" }),
      xButton(T("Close"), () => { S.open = null; renderReleases(); renderDrawer(); })),
    d.comment ? h("div", { class: "muted" }, d.comment) : null,
    h("div", { class: "summary-line" },
      d.active ? syncBadge(defSync(d)) : badge(T("not installed")),
      h("span", { class: "muted" }, "Helmfile"), h("b", { class: "mono" }, ver.join(", ") || "—"),
      d.kind === "local-helm" && ver.length ? h("span", { class: "muted small" }, "(Chart.yaml)") : null),
    d.installations.length ? h("section", {},
      h("table", { class: "versions" },
        h("tr", { class: "muted" }, h("td", {}, T("Env")), h("td", {}, T("Cluster / namespace")),
          perRowDesired ? h("td", {}, "Helmfile") : null, h("td", {}, T("On cluster")), h("td", {})),
        rows.map(({ i, l: li }) => {
          const bad = li && (OUT_OF_SYNC.has(li.state) || li.state === "error" || li.state === "unreachable");
          return h("tr", { title: [syncLine(i), li ? instLine(li) : ""].filter(Boolean).join("\n") },
            h("td", {}, i.envs.map(envChip)),
            h("td", { class: "mono" }, i.context, h("span", { class: "muted" }, ` / ${i.namespace || "-"}`),
              i.name !== d.label ? h("div", { class: "muted small" }, i.name) : null),
            perRowDesired ? h("td", { class: "mono" }, (li?.desired || []).join(", ") || "—") : null,
            h("td", { class: "mono" + (bad ? " warn-text" : "") }, li ? (li.deployed || (li.state === "unknown" ? "✓" : "—")) : "…"),
            h("td", {}, syncBadge(syncState(syncInst(i.id)))));
        })),
      h("div", { class: "row actions-row" },
        stale.length ? h("button", { class: "btn primary sm", title: T("Diff (then apply) only the installations that differ from Helmfile"),
          onclick: () => startDiff("apply", stale) }, T`Diff → Apply out-of-sync (${stale.length})`) : null,
        h("button", { class: "btn sm", onclick: () => { S.sel.add(d.index); renderReleases(); } },
          S.sel.has(d.index) ? T("Selected ✓") : T("Select for diff / apply"))))
      : h("div", { class: "muted" }, T("Not installed in any environment.")),
    h("details", { class: "more", open: S.detailsOpen, ontoggle: (ev) => { S.detailsOpen = ev.target.open; } },
      h("summary", { class: "muted" }, T("Details")),
      h("dl", { class: "kv" },
        h("dt", {}, "Chart"), h("dd", { class: "mono" }, d.charts.join(", ")),
        h("dt", {}, T("Type")), h("dd", {}, d.kind),
        h("dt", {}, "installed"), h("dd", { class: "mono" }, d.installed_expr || "–"),
        h("dt", {}, "needs"), h("dd", { class: "mono" }, d.needs.join(", ") || "—")),
      values.length ? h("div", {}, h("div", { class: "muted small" }, T`Values (${firstEnv})`),
        h("div", { class: "box" }, values.map((v) => h("div", {}, v)))) : null),
  ].filter(Boolean));
}

// ---- jobs view -------------------------------------------------------------
async function loadJobs() {
  try {
    S.jobs = await api("/api/jobs");
    const running = S.jobs.filter((j) => ["pending", "running"].includes(j.status)).length;
    $("job-badge").textContent = running ? `(${running})` : "";
    if (S.view === "jobs") renderJobList();
  } catch (e) { toast(e.message, true); }
}

function renderJobList() {
  $("job-list").replaceChildren(...(S.jobs.length ? S.jobs.map((j) => h("div", {
    class: j.id === S.jobId ? "active" : "", onclick: () => openJob(j.id) },
    h("div", { class: "row" }, h("b", {}, j.kind === "apply" ? T("Apply") : j.intent === "apply" ? T("Diff → Apply") : j.intent === "scan" ? T("Sync scan") : T("Diff")),
      h("div", { class: "spacer" }), statusBadge(j.status)),
    h("div", { class: "muted small" }, `${fmtTime(j.created)} · ${Object.entries(j.counts).map(([k, v]) => `${(STATUS[k] || [k])[0]}: ${v}`).join(", ")}`)))
    : [h("div", { class: "placeholder" }, T("No jobs yet."))]));
}

function openJob(id) {
  S.jobId = id; S.job = null; S.openRuns = new Set();
  setView("jobs");
  refreshJob();
}

async function refreshJob() {
  clearTimeout(S.poll);
  if (!S.jobId) return;
  try {
    const job = await api(`/api/jobs/${S.jobId}`);
    const wasRunning = S.job && ["pending", "running"].includes(S.job.status);
    S.job = job;
    if (job.kind === "diff" && job.status === "done" && S.applySel[job.id] == null) {
      S.applySel[job.id] = new Set(job.intent === "apply" ? defaultApplyGroups(job) : []);
      job.groups.filter((g) => g.status === "changes" || g.status === "error")
        .slice(0, 6).forEach((g) => S.openRuns.add(g.runs[0]));
    }
    if (job.kind === "apply") job.runs.filter((r) => r.status === "running" || r.status === "error").forEach((r) => S.openRuns.add(r.id));
    await Promise.all([...S.openRuns].map(fetchOutput));
    if (S.view === "jobs") renderJob();
    const running = ["pending", "running"].includes(job.status);
    if (running) S.poll = setTimeout(refreshJob, 1500);
    if (running || wasRunning) loadJobs();
    if (wasRunning && !running) {
      toast(T`Job finished: ${(STATUS[job.status] || [job.status])[0]}`, job.status === "error");
      if (job.kind === "apply") { await loadState(); loadLive(true, [...new Set(job.runs.map((r) => r.context))]); }
      else loadLive(false);  // diff results update the Releases sync state
    }
  } catch (e) { toast(e.message, true); }
}

async function fetchOutput(runId) {
  const cache = S.outputs[runId] ||= { lines: [], offset: 0, status: null };
  if (cache.status && !["pending", "running"].includes(cache.status)) return;
  const data = await api(`/api/jobs/${S.jobId}/runs/${runId}?offset=${cache.offset}`);
  cache.lines.push(...data.lines); cache.offset = data.offset; cache.status = data.status;
}

// Log panes are rebuilt on every poll; logPane keeps each one's scroll position across rebuilds. A pane
// follows new lines (stays at the bottom) while its run is active, until the user scrolls up; scrolling
// back to the bottom follows again. restoreLogPanes runs after the new panes are in the document.
S.logView = {};
S.prepOpen = {};
const atBottom = (el) => el.scrollHeight - el.scrollTop - el.clientHeight < 24;
function logPane(key, active, pre) {
  const view = S.logView[key] ||= { follow: active, top: 0 };
  pre.dataset.log = key;
  pre.addEventListener("scroll", () => { view.follow = atBottom(pre); view.top = pre.scrollTop; });
  return pre;
}
function restoreLogPanes(root) {
  root.querySelectorAll("pre[data-log]").forEach((pre) => {
    const view = S.logView[pre.dataset.log];
    pre.scrollTop = view.follow ? pre.scrollHeight : view.top;
  });
}

function outputBox(runId) {
  const cache = S.outputs[runId];
  if (!cache?.status) return h("div", { class: "muted" }, T("loading…"));
  const pre = logPane(`run:${S.jobId}:${runId}`, ["pending", "running"].includes(cache.status), h("pre", { class: "box diff" }, cache.lines.map((l) => {
    const cls = /^(\+\+\+|---) /.test(l) ? "" : l.startsWith("+") ? "add" : l.startsWith("-") ? "del"
      : / has (changed|been added|been removed)/.test(l) || l.startsWith("diff -u ") ? "hdr"
      : /^(Comparing|Building|Listing|Upgrading|Release ".*" has been upgraded|UPDATED RELEASES|Affected releases)/.test(l) ? "info"
      : /error|Error|ERROR|failed/.test(l) ? "errl" : "";
    return h("div", { class: cls }, l || " ");
  })));
  return pre;
}

function toggleRun(runId) {
  if (S.openRuns.has(runId)) { S.openRuns.delete(runId); renderJob(); return; }
  S.openRuns.add(runId);
  fetchOutput(runId).then(renderJob).catch((e) => toast(e.message, true));
  renderJob();
}

function renderJob() {
  renderJobList();
  const job = S.job;
  const box = $("job-detail");
  if (!job) { box.replaceChildren(h("div", { class: "placeholder" }, "loading…")); return; }
  const running = ["pending", "running"].includes(job.status);
  const head = h("div", { class: "job-head" },
    h("h2", {}, job.kind === "apply" ? T("Apply") : job.intent === "apply" ? T("Diff → Apply") : T("Diff")),
    statusBadge(job.status), h("span", { class: "muted" }, fmtTime(job.created)),
    job.source ? h("a", { href: "#", class: "muted", onclick: (ev) => { ev.preventDefault(); openJob(job.source); } }, T("source diff")) : null,
    h("div", { class: "spacer" }),
    running ? h("button", { class: "btn danger sm", onclick: async () => {
      try { await api(`/api/jobs/${job.id}/cancel`, { body: {} }); toast(job.kind === "apply" ? T("Will stop after the current installation.") : T("Cancelled.")); refreshJob(); }
      catch (e) { toast(e.message, true); }
    } }, job.kind === "apply" ? T("Stop remaining") : T("Cancel")) : null);
  const parts = [head];
  if (job.error) parts.push(h("div", { class: "note err" }, M(job.error)));
  if (job.log.length) {
    const prep = h("details", { class: "prep", open: !!S.prepOpen[job.id] }, h("summary", { class: "muted" }, T("Preparation")),
      logPane(`prep:${job.id}`, running, h("pre", { class: "box diff" }, job.log.join("\n"))));
    prep.addEventListener("toggle", () => { S.prepOpen[job.id] = prep.open; if (prep.open) restoreLogPanes(prep); });
    parts.push(prep);
  }
  if (job.kind === "diff") parts.push(...renderDiffJob(job, running)); else parts.push(...renderApplyJob(job));
  const top = box.scrollTop;
  box.replaceChildren(...parts);
  box.scrollTop = top;
  restoreLogPanes(box);
}

// Apply selection is per distinct diff (group). One installation can receive only one diff.
function defaultApplyGroups(job) {
  const conflicted = new Set(job.installations.filter((i) => i.status === "conflict").map((i) => i.id));
  return job.groups.filter((g) => g.status === "changes" && !g.installations.some((i) => conflicted.has(i))).map((g) => g.id);
}

function toggleGroup(job, g, on) {
  const sel = S.applySel[job.id];
  if (!on) { sel.delete(g.id); renderJob(); return; }
  const dropped = job.groups.filter((o) => o.id !== g.id && sel.has(o.id) && o.installations.some((i) => g.installations.includes(i)));
  dropped.forEach((o) => sel.delete(o.id));
  if (dropped.length) toast(T`Only one diff can be applied per installation; deselected ${dropped.map((o) => o.envs.join(", ")).join(" | ")}.`);
  sel.add(g.id);
  renderJob();
}

function renderDiffJob(job, running) {
  const runsById = Object.fromEntries(job.runs.map((r) => [r.id, r]));
  const out = [];
  if (running || !job.installations.length) {
    out.push(h("table", { class: "grid compact" }, h("tbody", {}, job.runs.map((r) => h("tr", { onclick: () => toggleRun(r.id) },
      h("td", { class: "name" }, r.label), h("td", {}, envChip(r.env)), h("td", {}, statusBadge(r.status)),
      h("td", { class: "mono small" }, summaryText(r.summary)))))));
    for (const id of S.openRuns) if (runsById[id]) out.push(h("div", { class: "card" }, h("b", {}, `${runsById[id].label} · ${runsById[id].env}`), outputBox(id)));
    return out;
  }
  const sel = S.applySel[job.id] ||= new Set();
  const conflicts = job.installations.filter((i) => i.status === "conflict");
  const instCount = job.installations.length;
  out.push(h("div", { class: "muted" }, T`${job.runs.length} env targets → ${instCount} installations → ${job.groups.length} distinct diffs`));
  if (conflicts.length) out.push(h("div", { class: "note" },
    T`${conflicts.length} installation(s) got different diffs from different envs (${conflicts.map((i) => `${i.label}: ${i.envs.join(", ")}`).join("; ")}). `
    + T("Each env diff is shown separately below; pick which one to apply for these installations. Other selections are unaffected.")));

  const selected = job.groups.filter((g) => sel.has(g.id));
  const applyCount = new Set(selected.flatMap((g) => g.installations)).size;
  const safe = defaultApplyGroups(job);
  out.push(h("div", { class: "bulk-bar" },
    h("label", { title: safe.length ? "" : T("No conflict-free changes; pick from the cards") },
      h("input", { type: "checkbox", disabled: !safe.length,
      checked: safe.length > 0 && safe.every((id) => sel.has(id)),
      onclick: (ev) => { safe.forEach((id) => ev.target.checked ? sel.add(id) : sel.delete(id)); renderJob(); } }),
      T(" Select conflict-free changes")),
    h("span", {}, T`${selected.length} diffs · ${applyCount} installations selected`), h("div", { class: "spacer" }),
    h("button", { class: "btn", onclick: () => startDiff(job.intent, job.runs.map((r) => ({ index: r.index, env: r.env }))) }, T("Re-run diff")),
    h("button", { class: "btn primary", disabled: !selected.length, onclick: () => confirmApply(job, selected) }, T`Apply (${applyCount})`)));

  out.push(h("h3", {}, T("Diffs")));
  for (const g of job.groups) {
    const rid = g.runs[0];
    const open = S.openRuns.has(rid);
    const conflict = g.installations.some((i) => conflicts.some((c) => c.id === i));
    out.push(h("div", { class: "card" + (g.status === "changes" ? " changes" : g.status === "error" ? " error" : "") + (sel.has(g.id) ? " sel" : "") },
      h("div", { class: "row clickable", onclick: () => toggleRun(rid) },
        h("input", { type: "checkbox", disabled: g.status !== "changes", checked: sel.has(g.id), title: T("Select for apply"),
          onclick: (ev) => { ev.stopPropagation(); toggleGroup(job, g, ev.target.checked); } }),
        h("span", { class: "caret" }, open ? "▾" : "▸"), h("b", { class: "name" }, g.label), statusBadge(g.status),
        g.kind === "crds" ? h("span", { title: T("kubectl --server-side, from crds.yaml; applied before the releases") }, badge("CRD · kubectl")) : null,
        groupProd(g) ? prodBadge() : null,
        conflict ? badge(T("installation has differing diffs"), "warn") : null,
        h("span", { class: "mono small" }, summaryText(g.summary)), h("div", { class: "spacer" }),
        g.envs.map(envChip), g.envs.length > 1 ? h("span", { class: "muted small" }, T("same diff")) : null),
      h("div", { class: "mono small muted" }, g.targets.join("  ·  ")),
      open ? outputBox(rid) : null));
  }
  return out;
}

function renderApplyJob(job) {
  return [h("table", { class: "grid compact" }, h("tbody", {}, job.runs.map((r, n) => h("tr", { onclick: () => toggleRun(r.id) },
    h("td", { class: "muted" }, n + 1), h("td", { class: "name" }, r.label),
    h("td", { class: "mono small" }, `${r.context} / ${r.namespace || "—"} / ${r.name}`), h("td", {}, envChip(r.env)),
    h("td", {}, statusBadge(r.status)), h("td", { class: "mono small" }, r.command))))),
    ...job.runs.filter((r) => S.openRuns.has(r.id)).map((r) => h("div", { class: "card" }, h("b", {}, `${r.label} · ${r.env}`), outputBox(r.id)))];
}

// As the environments are marked now; the diff may be older. CRDs belong to the whole cluster.
const groupProd = (g) => (g.kind === "crds" && g.prod) || g.envs.some((name) => envInfo(name).prod !== false);

async function confirmApply(job, selected) {
  const prod = selected.some(groupProd), ask = prod && S.state.prod_confirmation;
  const count = new Set(selected.flatMap((g) => g.installations)).size;
  const ok = await modal((close) => {
    const input = h("input", { type: "text", placeholder: T("Type PROD"), autocomplete: "off" });
    const go = h("button", { class: "btn primary" + (prod ? " danger-fill" : ""), disabled: ask, onclick: () => close(true) }, T`Apply (${count})`);
    input.addEventListener("input", () => { go.disabled = input.value !== "PROD"; });
    return [h("h3", {}, T("Confirm apply")),
      h("p", { class: "muted" }, T`${count} installation(s) will be applied sequentially (envs sharing the same diff run once per installation). On error, the rest are skipped; installations on an unreachable cluster fail first and the others still run.`),
      h("div", { class: "box" }, selected.map((g) => h("div", {}, `${g.label} [${g.envs.join(", ")}] ${summaryText(g.summary)} → ${g.targets.join(" · ")}`,
        groupProd(g) ? [" ", prodBadge()] : null))),
      ask ? [h("label", { class: "f" }, T("To change production, type "), h("b", { class: "mono" }, "PROD")), input] : null,
      h("div", { class: "actions" }, h("button", { class: "btn", onclick: () => close(false) }, T("Cancel")), go)];
  });
  if (!ok) return;
  try {
    const applyJob = await api("/api/jobs/apply", { body: { diff_job: job.id, runs: selected.flatMap((g) => g.runs) },
      headers: ask ? { "X-HFM-Confirm": "PROD" } : {} });
    openJob(applyJob.id);
  } catch (e) { toast(e.message, true); loadState(); } // the marks or the protection may have changed
}

// ---- updates view ----------------------------------------------------------
function clusterVersions(c) {
  const l = liveOf(c.index);
  if (!l) return h("span", { class: "muted" }, S.liveBusy ? T("scanning…") : "—");
  const bad = l.installations.filter((i) => OUT_OF_SYNC.has(i.state) || i.state === "error" || i.state === "unreachable");
  const stale = versionStaleTargets(c.index);
  return h("div", { title: l.installations.map(instLine).join("\n") }, liveBadge(OUT_OF_SYNC.has(l.state) ? "drift" : l.state),
    bad.map((i) => h("div", { class: "mono small" }, h("span", { class: "warn-text" }, i.deployed || LIVE[i.state][0]),
      h("span", { class: "muted" }, T` on ${i.context}${i.namespace ? "/" + i.namespace : ""}`))),
    stale.length ? h("div", {}, h("button", { class: "btn sm", title: T("Diff → Apply only the installations that differ from Helmfile"),
      onclick: () => startDiff("apply", stale) }, T`Diff → Apply out-of-sync (${stale.length})`)) : null);
}

async function loadVersions() {
  try {
    const data = await api("/api/versions");
    S.versions.candidates = data.candidates;
    S.versions.results = Object.fromEntries(data.results.map((r) => [r.index, r]));
    renderUpdates();
  } catch (e) { toast(e.message, true); }
}

async function checkVersions(indexes) {
  S.checking = true; renderUpdates();
  try {
    const res = await api("/api/versions/check", { body: { indexes } });
    for (const r of res) { S.versions.results[r.index] = r; if (r.latest && r.status === "update") S.updTarget[r.index] ||= r.latest; }
    const n = res.filter((r) => r.status === "update").length;
    toast(T`${res.length} charts checked, ${n} with updates.`);
  } catch (e) { toast(e.message, true); }
  S.checking = false; renderUpdates();
}

function renderUpdates() {
  const rows = S.versions.candidates.filter((c) => (!S.onlyUpdates || S.versions.results[c.index]?.status === "update")
    && (!S.onlyDriftUpd || isVersionStale(c.index)));
  $("upd-rows").replaceChildren(...rows.map((c) => {
    const r = S.versions.results[c.index];
    const canUpdate = r?.status === "update";
    if (!canUpdate) S.updSel.delete(c.index);
    const select = canUpdate ? h("select", { onchange: (ev) => { S.updTarget[c.index] = ev.target.value; } },
      r.newer.map((v) => h("option", { value: v.version, selected: (S.updTarget[c.index] || r.latest) === v.version },
        `${v.version}${v.app_version ? T` (app ${v.app_version})` : ""}`))) : null;
    return h("tr", { class: S.updSel.has(c.index) ? "sel" : "" },
      h("td", { class: "cb" }, h("input", { type: "checkbox", checked: S.updSel.has(c.index),
        onclick: (ev) => { ev.target.checked ? S.updSel.add(c.index) : S.updSel.delete(c.index); renderUpdates(); } })),
      h("td", { class: "name" }, c.label),
      h("td", { class: "name" }, c.chart),
      h("td", { class: "mono" }, c.version, r?.current_app_version ? h("div", { class: "muted small" }, T`app ${r.current_app_version}`) : null),
      h("td", { class: "live" }, clusterVersions(c)),
      h("td", { class: "mono" }, !r ? h("span", { class: "muted" }, T("not checked"))
        : r.status === "error" ? h("span", { class: "err-text" }, M(r.error))
        : r.status === "current" ? badge(T("up to date"), "ok")
        : [r.latest, r.major ? badge("major", "err") : null, r.latest_app_version ? h("div", { class: "muted small" }, T`app ${r.latest_app_version}`) : null]),
      h("td", {}, select, canUpdate ? valuesDiffCell(c, r) : null),
      h("td", { class: "envs" }, c.active_envs.map(envChip)));
  }));
  $("upd-all").checked = rows.length > 0 && rows.every((c) => S.updSel.has(c.index));
  $("check-all").disabled = S.checking;
  $("check-all").textContent = S.checking ? T("Checking…") : T("Check all");
  $("check-sel").disabled = S.checking || !S.updSel.size;
  const writable = [...S.updSel].filter((i) => S.versions.results[i]?.status === "update");
  $("write-versions").disabled = S.checking || !writable.length;
  $("write-versions").textContent = T`Write to Helmfile${writable.length ? ` (${writable.length})` : ""}`;
}

// ---- values diff (chart defaults old → new against the Helmfile's values files) ----
const vdKey = (index, to) => `${index}@${to}`;
const vdTarget = (c, r) => S.updTarget[c.index] || r.latest;

function vdCounts(d) {
  return { removed: d.removed_overrides.length, changed: d.override_changed.length + d.changed_defaults.length,
    info: d.added.length + d.removed.length };
}

function valuesDiffCell(c, r) {
  const to = vdTarget(c, r);
  const d = S.vdiff[vdKey(c.index, to)];
  const busy = S.vdLoading === vdKey(c.index, to);
  const n = d && vdCounts(d);
  return h("div", { class: "vd-cell" },
    h("button", { class: "btn sm", disabled: busy, title: T`Compare chart default values ${c.version} → ${to} with this release's values files`,
      onclick: (ev) => { ev.stopPropagation(); openValuesDiff(c.index, to); } }, busy ? T("Values…") : T("Values diff")),
    n ? [n.removed ? badge(T`${n.removed} not working`, "err") : null,
      n.changed ? badge(T`${n.changed} changed`, "warn") : null,
      !n.removed && !n.changed ? badge(n.info ? T`${n.info} info` : T("no changes"), "ok") : null] : null);
}

function fmtVal(v) {
  if (v === undefined) return "—";
  const text = JSON.stringify(v);
  const short = text.length > 140 ? text.slice(0, 137) + "…" : text;
  return h("span", { class: "mono vd-val", title: text.length > 140 ? JSON.stringify(v, null, 2) : null }, short);
}

function sourcesCell(sets) {
  return sets.map((s) => h("div", {}, fmtVal(s.value),
    h("div", { class: "muted small" }, s.file, " · ", s.envs.join(", "))));
}

function vdSection(title, cls, items, head, row, { open = true, note = null } = {}) {
  if (!items.length) return null;
  return h("details", { class: "vd", open },
    h("summary", {}, badge(String(items.length), cls), " ", h("b", {}, title), note ? h("span", { class: "muted small" }, "  " + note) : null),
    h("table", { class: "grid compact vd-table" },
      h("thead", {}, h("tr", {}, head.map((x) => h("th", {}, x)))),
      h("tbody", {}, items.map((it) => h("tr", {}, row(it).map((cell) => h("td", {}, cell)))))));
}

async function openValuesDiff(index, to) {
  const key = vdKey(index, to);
  S.vdLoading = key; renderUpdates();
  let d;
  try { d = await api("/api/versions/values-diff", { body: { index, to } }); S.vdiff[key] = d; }
  catch (e) { toast(e.message, true); }
  S.vdLoading = null; renderUpdates();
  if (!d) return;
  const path = (it) => h("span", { class: "mono" }, it.path);
  const skipped = d.files.filter((f) => f.status !== "ok");
  const total = Object.values(vdCounts(d)).reduce((a, b) => a + b, 0) + d.unknown_overrides.length + d.subchart_overrides.length;
  await modal((close) => [
    h("h3", {}, T`${d.label}: values ${d.from} → ${d.to}`),
    h("p", { class: "muted small" }, T`${d.chart} · chart defaults vs. your values files (${d.envs.length} env)`),
    total ? null : h("p", {}, badge(T("no changes"), "ok"), T(" Nothing changes for this release.")),
    vdSection(T("Your values that stop working"), "err", d.removed_overrides, [T("Parameter"), T("Your value"), T("Old default"), T("New name?")],
      (it) => [path(it), sourcesCell(it.overrides),
        [fmtVal(it.old), it.removed_parent ? h("div", { class: "muted small" }, T`parent ${it.removed_parent} removed`) : null],
        it.hints.length ? it.hints.map((x) => h("div", { class: "mono" }, x)) : h("span", { class: "muted" }, "—")],
      { note: T("Key removed from the chart; Helm will ignore it.") }),
    vdSection(T("Defaults that will change"), "warn", d.changed_defaults, [T("Parameter"), T("Old default"), T("New default")],
      (it) => [path(it), fmtVal(it.old), fmtVal(it.new)], { note: T("You don't set these; the running value changes.") }),
    vdSection(T("Your values: chart default changed"), "", d.override_changed, [T("Parameter"), T("Your value"), T("Old default"), T("New default"), ""],
      (it) => [path(it), sourcesCell(it.overrides), it.old_missing ? h("span", { class: "muted" }, T("(not a parameter)")) : fmtVal(it.old), fmtVal(it.new),
        it.redundant ? badge(T("now redundant"), "ok") : it.old_missing ? badge(T("takes effect"), "warn") : null],
      { note: T("Your value stays; review if still needed.") }),
    vdSection(T("New in chart"), "", d.added, [T("Parameter"), T("Default"), ""],
      (it) => [path(it), fmtVal(it.new), [it.leaves > 1 ? h("span", { class: "muted small" }, T`${it.leaves} keys `) : null,
        it.under_override ? badge(T("near your values"), "warn") : null]], { open: d.added.length <= 15 }),
    vdSection(T("Removed from chart (unused)"), "", d.removed, [T("Parameter"), T("Old default"), ""],
      (it) => [path(it), fmtVal(it.old), it.leaves > 1 ? h("span", { class: "muted small" }, T`${it.leaves} keys`) : null],
      { open: d.removed.length <= 15 }),
    vdSection(T("Your values not in chart defaults"), "", d.unknown_overrides, [T("Parameter"), T("Your value")],
      (it) => [[path(it), it.leaves > 1 ? h("div", { class: "muted small" }, T`${it.leaves} keys`) : null], sourcesCell(it.overrides)], { open: false, note: T("Can't verify: commented-out default, custom entry, or typo.") }),
    vdSection(T("Subchart values (not checked)"), "", d.subchart_overrides, [T("Parameter"), T("Your value")],
      (it) => [[path(it), it.leaves > 1 ? h("div", { class: "muted small" }, T`${it.leaves} keys`) : null], sourcesCell(it.overrides)],
      { open: false, note: d.subcharts.length ? T`Subcharts: ${d.subcharts.join(", ")}` : null }),
    h("details", { class: "vd" }, h("summary", { class: "muted small" }, T`Values files (${d.files.length})`,
      skipped.length ? h("span", { class: "warn-text" }, T` · ${skipped.length} not read`) : null),
      h("div", { class: "box" }, d.files.map((f) => h("div", {}, f.file, "  ",
        f.status === "ok" ? h("span", { class: "muted" }, f.envs.join(", "))
          : h("span", { class: "warn-text" }, f.status === "templated" ? T("templated (.gotmpl), not read")
            : f.status === "missing" ? T("file not found") : T`error: ${M(f.error)}`))))),
    h("div", { class: "actions" }, h("button", { class: "btn", onclick: () => close() }, T("Close"))),
  ], "wide");
}

async function writeVersions() {
  const changes = [...S.updSel].map((i) => S.versions.results[i]).filter((r) => r?.status === "update")
    .map((r) => ({ index: r.index, label: r.label, from: r.current, to: S.updTarget[r.index] || r.latest, major: r.major }));
  if (!changes.length) return;
  const ok = await modal((close) => [h("h3", {}, T("Update Helmfile versions")),
    h("p", { class: "muted" }, T("Only the version line of each release block changes. You can start a diff afterwards.")),
    h("div", { class: "box" }, changes.map((c) => h("div", {}, `${c.label}: ${c.from} → ${c.to}${c.major ? "  (MAJOR)" : ""}`))),
    h("div", { class: "actions" }, h("button", { class: "btn", onclick: () => close(false) }, T("Cancel")),
      h("button", { class: "btn primary", onclick: () => close(true) }, T("Write")))]);
  if (!ok) return;
  try {
    const res = await api("/api/versions/apply", { body: { changes: changes.map(({ index, from, to }) => ({ index, from, to })) } });
    S.state = res.state;
    res.changed.forEach((i) => { S.updSel.delete(i); delete S.updTarget[i]; });
    toast(T`${res.changed.length} release version(s) updated.`);
    await loadVersions(); renderReleases(); loadLive(false);
    const list = res.changed.flatMap((i) => S.state.definitions[i].active_envs.map((env) => ({ index: i, env })));
    const next = await modal((close) => [h("h3", {}, T("Start a diff?")),
      h("p", {}, T`Diff ${res.changed.length} release(s) in all active environments (${list.length} targets).`),
      h("div", { class: "actions" }, h("button", { class: "btn", onclick: () => close(null) }, T("Later")),
        h("button", { class: "btn", onclick: () => close("diff") }, T("Diff")),
        h("button", { class: "btn primary", onclick: () => close("apply") }, T("Diff → Apply")))]);
    if (next && list.length) startDiff(next, list);
  } catch (e) { toast(e.message, true); }
}

// ---- view switching / wiring -------------------------------------------------
function setView(view) {
  S.view = view;
  document.querySelectorAll("#views .tab").forEach((t) => t.classList.toggle("active", t.dataset.view === view));
  for (const v of ["releases", "updates", "jobs"]) $(`view-${v}`).hidden = v !== view;
  renderDrawer();
  if (view === "jobs") { loadJobs(); if (S.job) renderJob(); }
  if (view === "updates" && !S.versions.candidates.length) loadVersions();
}

document.querySelectorAll("#views .tab").forEach((t) => t.addEventListener("click", () => setView(t.dataset.view)));
$("reload").onclick = () => loadState(true);
$("env-open").onclick = () => {
  if (!S.state) return;
  const hide = S.view === "releases" && !$("env-setup").hidden;
  S.envPanel = !hide; S.envPick = {}; S.setPanel = false;
  setView("releases"); renderState();
  if (!hide) $("env-setup").scrollIntoView({ block: "start" });
};
$("set-open").onclick = () => {
  if (!S.state) return;
  S.setPanel = S.view !== "releases" || $("settings").hidden;
  setView("releases"); renderState();
  if (S.setPanel) $("settings").scrollIntoView({ block: "start" });
};
$("q").oninput = (ev) => { S.q = ev.target.value; renderReleases(); };
$("show-inactive").onchange = (ev) => { S.showInactive = ev.target.checked; renderReleases(); };
$("sel-all").onclick = (ev) => { visibleDefs().filter((d) => d.active).forEach((d) => ev.target.checked ? S.sel.add(d.index) : S.sel.delete(d.index)); renderReleases(); };
$("check-all").onclick = () => checkVersions(null);
$("check-sel").onclick = () => checkVersions([...S.updSel]);
$("only-updates").onchange = (ev) => { S.onlyUpdates = ev.target.checked; renderUpdates(); };
$("only-drift-upd").onchange = (ev) => { S.onlyDriftUpd = ev.target.checked; renderUpdates(); };
$("only-drift").onchange = (ev) => { S.onlyDrift = ev.target.checked; renderReleases(); };
$("live-refresh").onclick = () => loadLive(true);
$("upd-all").onclick = (ev) => { S.versions.candidates.forEach((c) => ev.target.checked ? S.updSel.add(c.index) : S.updSel.delete(c.index)); renderUpdates(); };
$("write-versions").onclick = writeVersions;

loadState().then(() => S.state?.problem || loadLive(true)); loadJobs();
