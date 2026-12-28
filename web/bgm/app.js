"use strict";

const S = { sub: "", months: Number(localStorage.getItem("bgm-months")) || 6, data: null, open: null, timer: 0, usage: {} };

// ---- helpers --------------------------------------------------------------
const $ = (sel) => document.querySelector(sel);
function h(tag, attrs = {}, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === null || v === undefined || v === false) continue;
    if (k === "class") el.className = v;
    else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else el.setAttribute(k, v === true ? "" : v);
  }
  el.append(...children.flat().filter((c) => c !== null && c !== undefined && c !== false));
  return el;
}
async function api(path) {
  const r = await fetch(path, { headers: { "X-BGM": "1" } });
  const data = r.headers.get("content-type")?.includes("json") ? await r.json() : null;
  if (!r.ok) throw new Error(data?.detail || `HTTP ${r.status}`);
  return data;
}
const sum = (list) => list.reduce((a, b) => a + b, 0);
function money(v) {
  const digits = v !== 0 && Math.abs(v) < 10 ? 2 : 0;
  const opt = { minimumFractionDigits: digits, maximumFractionDigits: digits };
  if (!S.data.currency) return v.toLocaleString(undefined, opt);
  return v.toLocaleString(undefined, { style: "currency", currency: S.data.currency, ...opt });
}
const monthName = (m) => new Date(m.key + "-15T00:00:00Z").toLocaleDateString(undefined, { month: "short", year: "2-digit", timeZone: "UTC" });

// Column numbers: the last finished month, the one before it, the current month and the chosen period.
const cols = () => {
  const cur = S.data.months.length - 1;
  return { last: cur - 1, before: cur - 2, cur, range: Array.from({ length: S.months }, (_, i) => cur - S.months + i) };
};
const ready = (i) => S.data.months[i]?.state === "ok";
/** The cost of some months, or what is missing: "…" while Azure is read, "—" when it failed. */
function amount(cost, idx) {
  if (idx.some((i) => S.data.months[i].state === "loading")) return "…";
  if (!idx.every(ready)) return "—";
  return money(sum(idx.map((i) => cost[i])));
}
function trend(cost) {
  const c = cols();
  if (!ready(c.last) || !ready(c.before)) return "";
  const a = cost[c.before], b = cost[c.last];
  if (Math.abs(a) < 1 && Math.abs(b) < 1) return "";
  if (a < 0.01) return h("span", { class: "up" }, "new");
  const p = Math.round(((b - a) / a) * 100);
  if (p === 0) return h("span", { class: "muted" }, "→ 0%");
  return h("span", { class: p > 0 ? "up" : "down" }, `${p > 0 ? "↑" : "↓"} ${Math.abs(p)}%`);
}

// ---- loading --------------------------------------------------------------
async function loadSubs() {
  const sel = $("#sub");
  try {
    const subs = await api("api/subscriptions");
    const saved = localStorage.getItem("bgm-sub");
    const pick = subs.find((s) => s.id === saved) || (subs.length === 1 ? subs[0] : null);
    sel.replaceChildren(pick ? "" : h("option", { value: "" }, subs.length ? "Pick one…" : "No subscriptions"),
      ...subs.map((s) => h("option", { value: s.id }, s.name)));
    if (pick) { sel.value = pick.id; select(pick.id); }
  } catch (e) {
    sel.replaceChildren(h("option", { value: "" }, "Error"));
    $("#notes").replaceChildren(h("div", { class: "note err" }, e.message));
  }
}

function select(id) {
  S.sub = id; S.data = null; S.open = null;
  if (id) localStorage.setItem("bgm-sub", id);
  load(false);
}

async function load(refresh) {
  clearTimeout(S.timer);
  const sub = S.sub;
  if (!sub) { render(); return; }
  if (refresh) S.usage = {};
  $("#status").textContent = "Reading Azure…";
  try {
    const data = await api(`api/inventory?subscription=${encodeURIComponent(sub)}${refresh ? "&refresh=true" : ""}`);
    if (S.sub !== sub) return;
    S.data = data;
    render();
    if (data.loading) S.timer = setTimeout(() => load(false), data.kinds.length ? 1500 : 700);
  } catch (e) {
    if (S.sub !== sub) return;
    $("#status").textContent = "";
    $("#notes").replaceChildren(h("div", { class: "note err" }, e.message));
  }
}

// ---- drawing --------------------------------------------------------------
const kindKey = () => decodeURIComponent((location.hash.match(/^#kind=(.+)$/) || [])[1] || "");

function render() {
  const d = S.data;
  for (const b of document.querySelectorAll("#range .tab")) {
    const on = Number(b.dataset.months) === S.months;
    b.classList.toggle("active", on);
    b.setAttribute("aria-pressed", on);
  }
  const listed = !!d && (d.kinds.length > 0 || (!d.loading && !d.error));
  $("#view").hidden = !listed;
  $("#placeholder").hidden = listed || !!d?.error;
  $("#placeholder").textContent = S.sub ? "Reading the resources…" : "Pick a subscription.";
  if (!d) { $("#notes").replaceChildren(); $("#drawer").hidden = true; return; }
  renderStatus();
  if (!listed) { $("#drawer").hidden = true; return; }
  renderTiles();
  const kind = d.kinds.find((k) => k.key === kindKey());
  $("#back").hidden = !kind;
  $("#title").textContent = kind ? kind.label : "What is there";
  if (kind) renderItems(kind); else renderKinds();
  renderDrawer();
}

function renderStatus() {
  const d = S.data;
  const waiting = d.months.filter((m) => m.state === "loading").length;
  const read = d.months.map((m) => m.fetched).filter(Boolean).sort().pop();
  $("#status").textContent = d.loading
    ? (waiting ? `Reading costs… ${d.months.length - waiting}/${d.months.length} months` : "Reading…")
    : (read ? `Costs read ${new Date(read).toLocaleString(undefined, { dateStyle: "short", timeStyle: "short" })}` : "");
  const errors = new Map(); // message -> months
  for (const m of d.months) if (m.state === "error") errors.set(m.error, [...(errors.get(m.error) || []), monthName(m)]);
  $("#notes").replaceChildren(
    ...(d.error ? [h("div", { class: "note err" }, `The resources could not be read: ${d.error}`)] : []),
    ...[...errors].map(([msg, months]) => h("div", { class: "note err" }, `No costs for ${months.join(", ")}: ${msg}`)),
    ...d.notes.map((n) => h("div", { class: "note" }, n)));
}

function renderTiles() {
  const c = cols();
  const all = S.data.months.map((_, m) => sum(S.data.kinds.map((k) => k.cost[m])));
  const tile = (t, v, s) => h("div", { class: "tile" }, h("div", { class: "t" }, t), h("div", { class: "v" }, v), h("div", { class: "s" }, s));
  const month = (i) => monthName(S.data.months[i]);
  const change = trend(all);
  $("#tiles").replaceChildren(
    tile(`Last month (${month(c.last)})`, amount(all, [c.last]), change ? h("span", {}, change, ` against ${month(c.before)}`) : ""),
    tile(`This month so far (${month(c.cur)})`, amount(all, [c.cur]), "not finished"),
    ...(S.months > 1 ? [tile(`Last ${S.months} months`, amount(all, c.range), `${month(c.range[0])} – ${month(c.last)}`)] : []));
}

const matches = (...texts) => {
  const q = $("#search").value.trim().toLowerCase();
  return !q || texts.some((t) => (t || "").toLowerCase().includes(q));
};
// "Only with a cost" looks at the months on the page, the current one included.
const paid = (cost) => !$("#paid").checked || [...cols().range, cols().cur].some((i) => Math.abs(cost[i]) >= 0.005);
const byCost = (a, b) => sum(cols().range.map((i) => b.cost[i])) - sum(cols().range.map((i) => a.cost[i]));
const notListed = (n) => h("span", { class: "badge", title: "Azure has a cost for it but lists no such resource: deleted since, or a plan such as Defender for Cloud" }, n);

function table(head, rows, foot) {
  // A cell is text or a node; {n} is a number, {opt} makes room while the drawer is open.
  const cell = (tag) => (c) => {
    if (c instanceof Node && c.tagName === "TD") return c;
    if (c?.n !== undefined) return h(tag, { class: "n" }, c.n);
    if (c?.opt !== undefined) return h(tag, { class: "opt" }, c.opt);
    return h(tag, {}, c);
  };
  $("#table thead").replaceChildren(h("tr", {}, head.map(cell("th"))));
  $("#table tbody").replaceChildren(...(rows.length ? rows.map((r) => h("tr", { class: r.open ? "open" : "", onclick: r.click }, r.cells.map(cell("td"))))
    : [h("tr", {}, h("td", { colspan: head.length, class: "placeholder" }, "Nothing matches."))]));
  $("#table tfoot").replaceChildren(...(rows.length ? [h("tr", {}, foot.map(cell("td")))] : []));
}

function renderKinds() {
  const c = cols();
  const list = S.data.kinds.filter((k) => matches(k.label, k.group) && paid(k.cost)).sort((a, b) => byCost(a, b) || a.label.localeCompare(b.label));
  const wide = S.months > 1;
  const row = (cost) => [{ n: amount(cost, [c.last]) }, ...(wide ? [{ n: amount(cost, c.range) }] : []), { n: amount(cost, [c.cur]) }];
  const all = S.data.months.map((_, m) => sum(list.map((k) => k.cost[m])));
  table(["Resource", "Area", { n: "Count" }, { n: "Last month" }, ...(wide ? [{ n: `Last ${S.months} months` }] : []), { n: "This month so far" }, { n: "Trend" }],
    list.map((k) => ({
      click: () => { location.hash = "kind=" + encodeURIComponent(k.key); },
      cells: [h("td", {}, h("button", { class: "link" }, k.label), k.unlisted ? notListed(`+${k.unlisted} not listed`) : ""),
        h("td", { class: "muted" }, k.group), { n: k.count || "—" }, ...row(k.cost), { n: trend(k.cost) }],
    })),
    ["Total", "", { n: sum(list.map((k) => k.count)) }, ...row(all), { n: trend(all) }]);
}

function renderItems(kind) {
  const c = cols();
  const list = S.data.items.filter((i) => i.kind === kind.key && matches(i.name, i.resource_group, ...i.details.map((d) => d.value)) && paid(i.cost))
    .sort((a, b) => byCost(a, b) || a.name.localeCompare(b.name));
  const facts = [...new Set(list.flatMap((i) => i.details.map((d) => d.name)))].filter((n) => n !== "Disk" && n !== "Node resource group");
  const wide = S.months > 1;
  const months = wide ? c.range : [c.last];
  const row = (cost) => [...months.map((i) => ({ n: amount(cost, [i]) })), ...(wide ? [{ n: amount(cost, c.range) }] : []), { n: amount(cost, [c.cur]) }];
  const all = S.data.months.map((_, m) => sum(list.map((i) => i.cost[m])));
  table(["Name", ...facts.map((f) => ({ opt: f })), ...months.map((i) => ({ n: monthName(S.data.months[i]) })), ...(wide ? [{ n: "Total" }] : []), { n: "This month so far" }],
    list.map((i) => ({
      open: S.open === i.id,
      click: () => { S.open = S.open === i.id ? null : i.id; render(); },
      cells: [h("td", {}, h("button", { class: "link" }, i.name), i.listed || kind.key === "unassigned" ? "" : notListed("not listed")),
        ...facts.map((f) => ({ opt: i.details.find((d) => d.name === f)?.value || "" })), ...row(i.cost)],
    })),
    [`Total (${list.length})`, ...facts.map(() => ({ opt: "" })), ...row(all)]);
}

function renderDrawer() {
  const box = $("#drawer");
  const i = S.data.items.find((x) => x.id === S.open && x.kind === kindKey());
  box.hidden = !i;
  if (!i) return;
  const c = cols();
  const facts = [...i.details.map((d) => [d.name, d.value]), ["Resource group", i.resource_group], ["Location", i.location], ["Type", i.type],
    ["ID", i.id.startsWith("/") ? i.id : ""]].filter(([, v]) => v);
  box.replaceChildren(
    h("div", { class: "head" }, h("h3", {}, i.name), h("button", { class: "btn sm", "aria-label": "Close", onclick: () => { S.open = null; render(); } }, "✕")),
    h("dl", { class: "kv" }, facts.map(([k, v]) => [h("dt", {}, k), h("dd", {}, v)]).flat()),
    ...(i.usage ? usageBox(i) : []),
    h("h4", {}, "Cost per month"),
    h("table", {}, h("tbody", {}, S.data.months.map((m, n) => h("tr", {}, h("td", {}, monthName(m) + (m.current ? " (so far)" : "")), h("td", { class: "n" }, amount(i.cost, [n])))).reverse())),
    ...(i.parts?.length ? [h("h4", {}, "What it is made of"),
      h("table", {}, h("thead", {}, h("tr", {}, h("th", {}, "Part"), h("th", {}, "Kind"), h("th", { class: "n" }, S.months > 1 ? `Last ${S.months} months` : "Last month"))),
        h("tbody", {}, partRow("Cluster itself", "AKS", i.cost.map((v, m) => v - sum(i.parts.map((p) => p.cost[m])))),
          i.parts.map((p) => partRow(h("span", {}, p.name, p.listed ? "" : notListed("not listed")), p.label, p.cost)))),
      h("p", { class: "muted small" }, "Disks of PVCs are under PVC (disk), not here.")] : []));
  function partRow(name, label, cost) { return h("tr", {}, h("td", {}, name), h("td", {}, label), h("td", { class: "n" }, amount(cost, c.range))); }
}

function usageBox(i) {
  const u = S.usage[i.id];
  if (!u) {
    S.usage[i.id] = { loading: true };
    api(`api/usage?subscription=${encodeURIComponent(S.sub)}&id=${encodeURIComponent(i.id)}`)
      .then((data) => { S.usage[i.id] = data; }, (e) => { S.usage[i.id] = { error: e.message }; })
      .then(() => { if (S.data && S.open === i.id) renderDrawer(); });
  }
  const val = (v, unit) => (v === null || v === undefined ? "no data" : v.toLocaleString(undefined, { maximumFractionDigits: v < 10 ? 1 : 0 }) + unit);
  return [h("h4", {}, u?.days ? `Usage, last ${u.days} days` : "Usage"),
    u?.error ? h("div", { class: "note err" }, u.error)
      : !u || u.loading ? h("p", { class: "muted" }, "Reading…")
        : h("table", {}, h("thead", {}, h("tr", {}, h("th", {}, ""), h("th", { class: "n" }, "Average"), h("th", { class: "n" }, "Peak"))),
          h("tbody", {}, u.metrics.map((m) => h("tr", {}, h("td", {}, m.label), h("td", { class: "n" }, val(m.average, m.unit)), h("td", { class: "n" }, val(m.peak, m.unit))))))];
}

// ---- events ---------------------------------------------------------------
$("#sub").addEventListener("change", (e) => { history.replaceState(null, "", location.pathname); select(e.target.value); });
$("#refresh").addEventListener("click", () => load(true));
$("#range").addEventListener("click", (e) => {
  const n = Number(e.target.dataset.months);
  if (!n) return;
  S.months = n; localStorage.setItem("bgm-months", n);
  render();
});
$("#search").addEventListener("input", () => S.data && render());
$("#paid").addEventListener("change", () => S.data && render());
$("#back").addEventListener("click", () => { location.hash = ""; });
window.addEventListener("hashchange", () => { S.open = null; $("#search").value = ""; if (S.data) render(); });
document.addEventListener("keydown", (e) => { if (e.key === "Escape" && S.open) { S.open = null; render(); } });
if (![1, 3, 6].includes(S.months)) S.months = 6;
loadSubs();
