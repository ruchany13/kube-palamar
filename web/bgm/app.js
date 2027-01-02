"use strict";

const S = { all: [], subs: [], months: Number(localStorage.getItem("bgm-months")) || 6, data: null, timer: 0, usage: {}, exporting: false, gone: false, free: false, open: new Set(), scroll: {}, print: false, report: null, advice: null, hidden: new Set((localStorage.getItem("bgm-hidden") || "").split(",").filter(Boolean)), cards: new Set() };

// ---- helpers --------------------------------------------------------------
const $ = (sel) => document.querySelector(sel);
async function api(path) {
  const r = await fetch(path, { headers: { "X-BGM": "1" } });
  const data = r.headers.get("content-type")?.includes("json") ? await r.json() : null;
  if (!r.ok) throw new Error(M(data?.detail) || `HTTP ${r.status}`);
  return data;
}
const sum = (list) => list.reduce((a, b) => a + b, 0);
function money(v) {
  if (Math.abs(v) < 0.005) v = 0; // no "-$0.00"
  const digits = v !== 0 && Math.abs(v) < 10 ? 2 : 0;
  const opt = { minimumFractionDigits: digits, maximumFractionDigits: digits };
  if (!S.data.currency) return v.toLocaleString(LOCALE, opt);
  return v.toLocaleString(LOCALE, { style: "currency", currency: S.data.currency, ...opt });
}
// Months, dates and numbers are in the language of the page, whatever the browser's is.
const monthName = (m) => new Date(m.key + "-15T00:00:00Z").toLocaleDateString(LOCALE, { month: "short", year: "numeric", timeZone: "UTC" });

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
/** The chosen period per month. A month before the resource existed counts as zero. */
const average = (cost) => amount(cost.map((v) => v / S.months), cols().range);
const percent = (n) => (LANG === "tr" ? `%${n}` : `${n}%`);
const averageName = () => T`${S.months}-month average`;
function trend(cost) {
  const c = cols();
  if (!ready(c.last) || !ready(c.before)) return "";
  const a = cost[c.before], b = cost[c.last];
  if (Math.abs(a) < 1 && Math.abs(b) < 1) return "";
  if (a < 0.01) return h("span", { class: "up" }, T("new"));
  const p = Math.round(((b - a) / a) * 100);
  if (p === 0) return h("span", { class: "muted" }, `→ ${percent(0)}`);
  return h("span", { class: p > 0 ? "up" : "down" }, `${p > 0 ? "↑" : "↓"} ${percent(Math.abs(p))}`);
}

// ---- subscriptions ----------------------------------------------------------
const subName = (id) => S.all.find((x) => x.id === id)?.name || id;
const several = () => S.subs.length > 1;
/** What the chosen subscriptions are called together. */
function subsName() {
  if (!several()) return S.subs.length ? subName(S.subs[0]) : "";
  return S.subs.length === S.all.length ? T("All subscriptions") : T`${S.subs.length} subscriptions`;
}

async function loadSubs() {
  try {
    S.all = await api("api/subscriptions");
    const saved = (localStorage.getItem("bgm-subs") || localStorage.getItem("bgm-sub") || "").split(",").filter((id) => S.all.some((x) => x.id === id));
    select(saved.length ? saved : S.all.length === 1 ? [S.all[0].id] : []);
  } catch (e) {
    $("#subs summary span").textContent = T("Error");
    $("#notes").replaceChildren(h("div", { class: "note err" }, e.message));
  }
}

const allTogether = () => several() && S.subs.length === S.all.length;

/** The menu: a button for all of them, or boxes for one or some. With all of them shown no box is ticked, so two of four are two clicks. */
function renderPicker() {
  $("#subs summary span").textContent = subsName() || (S.all.length ? T("Pick one or more…") : T("No subscriptions"));
  const several = S.all.length > 1, on = allTogether();
  const all = h("button", { id: "all-subs", class: "btn primary", "aria-pressed": String(on), onclick: () => pick(S.all.map((x) => x.id)) },
    on && icon("check"), T("All subscriptions"));
  const boxes = S.all.map((x) => h("input", { type: "checkbox", value: x.id, checked: !on && S.subs.includes(x.id) }));
  const show = h("button", { class: "btn", onclick: () => pick(boxes.filter((b) => b.checked).map((b) => b.value)) });
  const update = () => {
    const n = boxes.filter((b) => b.checked).length;
    show.disabled = !n;
    show.textContent = n > 1 ? T`Show ${n}` : T("Show");
  };
  for (const b of boxes) b.addEventListener("change", update);
  update();
  $("#subs .menu").replaceChildren(
    ...(several ? [all, h("p", { class: "muted small" }, T("Or choose the ones to show:"))] : []),
    h("div", { class: "rows" }, S.all.map((x, i) => h("div", {}, several ? h("label", { class: "item" }, boxes[i], x.name) : h("button", { class: "item", onclick: () => pick([x.id]) }, x.name)))),
    h("div", { class: "foot" }, h("span", { class: "muted small" }, T("The first reading of a subscription takes a few minutes.")), several && show));
}

function pick(ids) {
  $("#subs").open = false;
  if (route().id || route().kind) history.replaceState(null, "", location.pathname);
  select(ids);
}

function select(ids) {
  S.subs = ids; S.data = null; S.report = null; S.advice = null; S.gone = false; S.open.clear(); S.scroll = {};
  if (ids.length) localStorage.setItem("bgm-subs", ids.join(","));
  renderPicker();
  load(false);
}

async function load(refresh) {
  clearTimeout(S.timer);
  const subs = S.subs.join(",");
  if (!subs) { render(); return; }
  if (refresh) { S.usage = {}; S.report = null; S.advice = null; }
  $("#status").textContent = T("Reading Azure…");
  try {
    const data = await api(`api/inventory?subscription=${subs}${refresh ? "&refresh=true" : ""}`);
    if (S.subs.join(",") !== subs) return;
    S.data = data;
    render();
    if (data.loading) S.timer = setTimeout(() => load(false), data.kinds.length ? 1500 : 700);
  } catch (e) {
    if (S.subs.join(",") !== subs) return;
    $("#status").textContent = "";
    $("#notes").replaceChildren(h("div", { class: "note err" }, e.message));
  }
}

// ---- drawing --------------------------------------------------------------
// The address says what is open: nothing, #kind=… (a list), #kind=…&id=… (one resource), #report or #advice.
function route(hash = location.hash) {
  const m = hash.match(/^#kind=([^&]+)(?:&id=(.+))?$/) || [];
  try { return { kind: decodeURIComponent(m[1] || ""), id: decodeURIComponent(m[2] || "") }; } catch { return { kind: "", id: "" }; }
}
const onReport = () => location.hash === "#report";
const onAdvice = () => location.hash === "#advice";
const kindHash = (key) => "#kind=" + encodeURIComponent(key);
const itemHash = (i) => `${kindHash(i.kind)}&id=${encodeURIComponent(i.id)}`;

function render() {
  const d = S.data;
  for (const b of document.querySelectorAll("#range button")) {
    const on = Number(b.dataset.months) === S.months;
    b.classList.toggle("active", on);
    b.setAttribute("aria-pressed", on);
  }
  $("#range").hidden = onAdvice(); // it is about the last month, whatever the period
  const listed = !!d && (d.kinds.length > 0 || (!d.loading && !d.error));
  $("#view").hidden = !listed;
  $("#placeholder").hidden = listed || !!d?.error;
  $("#placeholder").textContent = S.subs.length ? T("Reading the resources…") : T("Pick one or more subscriptions.");
  if (!d) { $("#notes").replaceChildren(); return; }
  renderStatus();
  if (!listed) return;
  $("#page").hidden = onReport() || onAdvice();
  $("#report").hidden = !onReport();
  $("#advice").hidden = !onAdvice();
  if (onAdvice()) { renderAdvice(); return; }
  if (onReport()) { renderReport(); return; }
  const at = route();
  const kind = d.kinds.find((k) => k.key === at.kind);
  const item = kind && d.items.find((i) => i.kind === kind.key && i.id === at.id);
  renderHead(kind, item);
  renderTiles(item?.cost || kind?.cost || d.months.map((_, m) => sum(d.kinds.map((k) => k.cost[m]))));
  $("#kind-notes").replaceChildren(
    ...(kind?.warning ? [h("div", { class: "note" }, M(kind.warning))] : []),
    ...(kind?.info ? [h("p", { class: "muted" }, M(kind.info))] : []));
  $("#gone-note").hidden = true; // renderItems shows it
  $("#table").hidden = !!item;
  $("#item").hidden = !item;
  renderSubs(!kind);
  if (item) renderItem(item); else if (kind) renderItems(kind); else renderKinds();
}

/** The first page has its title beside the search box; the pages behind it say on top what they are about. */
function renderHead(kind, item) {
  $("#head").hidden = !kind;
  $("#title").hidden = !!kind;
  $(".filters").hidden = !!item;
  if (!kind) return;
  fill($("#back"), icon("arrow-left"), item ? M(kind.label) : T("Resources"));
  $("#page-title").textContent = item ? item.name : M(kind.label);
  $("#page-badges").replaceChildren(...(item ? badges(item) : []));
}

function renderStatus() {
  const d = S.data;
  const waiting = d.months.filter((m) => m.state === "loading").length;
  const read = d.months.map((m) => m.fetched).filter(Boolean).sort().pop();
  $("#status").textContent = d.loading
    ? (waiting ? T`Reading costs… ${d.months.length - waiting}/${d.months.length} months` : T("Reading…"))
    : (read ? T`Costs read ${new Date(read).toLocaleString(DATES, { dateStyle: "medium", timeStyle: "short" })}` : "");
  $("#status").title = $("#status").textContent; // a narrow window cuts it short
  const errors = new Map(); // message -> months
  for (const m of d.months) if (m.state === "error") errors.set(M(m.error), [...(errors.get(M(m.error)) || []), monthName(m)]);
  $("#notes").replaceChildren(
    ...(d.error ? [h("div", { class: "note err" }, T`The resources could not be read: ${M(d.error)}`)] : []),
    ...[...errors].map(([msg, months]) => h("div", { class: "note err" }, T`No costs for ${months.join(", ")}: ${msg}`)),
    ...(several() ? d.subscriptions.filter((x) => x.problem).map((x) => h("div", { class: "note err" }, T`${x.name}: ${M(x.problem)} Its costs are not in the totals.`)) : []),
    ...d.notes.map((n) => h("div", { class: "note" }, M(n))));
}

/** With several subscriptions the first page says what each of them costs. */
function renderSubs(show) {
  const box = $("#by-sub");
  box.hidden = !show || !several();
  if (box.hidden) { box.replaceChildren(); return; }
  box.replaceChildren(h("h2", {}, T("Subscriptions")), subsTable((x) => pick([x.id])));
}

/** open(x) is what a click on a row does; the report has none. */
function subsTable(open) {
  const c = cols(), wide = S.months > 1;
  const list = [...S.data.subscriptions].sort(byCost);
  const all = sum(list.map((x) => spent(x.cost)));
  return h("div", { class: "scroll" }, h("table", { class: `grid list kinds${open ? "" : " still"}` }, h("thead", {}, h("tr", {}, h("th", {}, T("Subscription")), h("th", { class: "n" }, T("Count")), h("th", { class: "n" }, T("Last month")), h("th", { class: "n trend" }, T("Trend")),
    h("th", { class: "opt" }, T("Share")), wide && [h("th", { class: "n" }, periodName()), h("th", { class: "n opt" }, averageName())], h("th", { class: "n" }, T("This month so far")))),
  h("tbody", {}, list.map((x) => h("tr", open ? { title: T("Show only this one"), onclick: () => open(x) } : {}, h("td", {}, h("b", {}, x.name)), h("td", { class: "n" }, x.count),
    ...(x.problem ? ["", " trend", " opt", ...(wide ? ["", " opt"] : []), ""].map((cls) => h("td", { class: `n muted${cls}` }, "—"))
      : [cost(x.cost, [c.last]), h("td", { class: "n trend" }, trend(x.cost)), h("td", { class: "share opt" }, shareBar(x.cost, all).bar),
        ...(wide ? [cost(x.cost, c.range), cost(x.cost.map((v) => v / S.months), c.range, "opt")] : []), cost(x.cost, [c.cur])]))))));
}

function renderTiles(all, box = $("#tiles")) {
  const c = cols();
  const tile = (t, v, s) => h("div", { class: "tile" }, h("div", { class: "t" }, t), h("div", { class: "v" }, v), h("div", { class: "s" }, s));
  const month = (i) => monthName(S.data.months[i]);
  const change = trend(all);
  box.replaceChildren(
    tile(T`Last month (${month(c.last)})`, amount(all, [c.last]), change ? h("span", {}, change, T` against ${month(c.before)}`) : ""),
    tile(T`This month so far (${month(c.cur)})`, amount(all, [c.cur]), T("not finished")),
    ...(S.months > 1 ? [tile(T`Last ${S.months} months`, amount(all, c.range), `${month(c.range[0])} – ${month(c.last)}`),
      tile(averageName(), average(all), T("per month"))] : []));
}

const matches = (...texts) => {
  const q = $("#search").value.trim().toLowerCase();
  return !q || texts.some((t) => (t || "").toLowerCase().includes(q));
};
// "Hide free ones" looks at the months on the page, the current one included. While one is not read, nothing counts as
// free, and a search looks at everything. A reservation is not free when all of it was used: its cost is at what used it.
const hidesFree = () => $("#paid").checked && !$("#search").value.trim() && [...cols().range, cols().cur].every(ready);
const costs = (x) => (x.kind || x.key) === "reservation" || [...cols().range, cols().cur].some((i) => Math.abs(x.cost[i]) >= 0.005);
const byCost = (a, b) => sum(cols().range.map((i) => b.cost[i])) - sum(cols().range.map((i) => a.cost[i]));
const GONE = T("Azure has a cost for it in these months but does not list it any more. Almost always it was deleted");
// Azure lists every disk, so a disk that is missing is gone. Of other kinds it may leave some out.
const goneWord = (kind) => (["pvc", "disk"].includes(kind) ? T("deleted") : T("probably deleted"));
const dayName = (t) => new Date(t).toLocaleDateString(DATES, { day: "numeric", month: "short", year: "numeric" });
/** The day a resource was deleted, when Azure still knew it. Without one nothing is claimed but its last charge. */
const goneBadge = (x) => h("span", { class: "badge", title: GONE }, x.deleted ? T`deleted ${dayName(x.deleted)}` : goneWord(x.kind));
const lastCharge = (cost) => cost.reduce((last, v, i) => (Math.abs(v) >= 0.000001 ? i : last), 0);
const lastChargeName = (x) => T`last charge ${monthName(S.data.months[lastCharge(x.cost)])}`;
/** The newest first: by the day it went, or the end of the last month it was charged. */
const goneAt = (x) => (x.deleted ? x.deleted.slice(0, 10) : `${S.data.months[lastCharge(x.cost)].key}-31`);
const byGone = (a, b) => goneAt(b).localeCompare(goneAt(a)) || byCost(a, b);

function table(head, rows, foot) {
  $("#table").classList.toggle("list", !route().kind || !S.print);
  $("#table").classList.toggle("kinds", !route().kind);
  // A cell is text or a node; {n} is a number, {opt} a column a phone has no room for.
  const cell = (tag) => (c) => {
    if (c instanceof Node && (c.tagName === "TD" || c.tagName === "TH")) return c;
    if (c?.opt !== undefined) return h(tag, { class: "opt" }, c.opt);
    if (c?.n !== undefined) return h(tag, { class: c.less ? "n opt" : "n" }, c.n);
    return h(tag, {}, c);
  };
  $("#table thead").replaceChildren(h("tr", {}, head.map(cell("th"))));
  $("#table tbody").replaceChildren(...(rows.length ? rows.map((r) => h("tr", { class: r.class, onclick: r.click }, r.cells.map(cell("td"))))
    : [h("tr", {}, h("td", { colspan: head.length, class: "placeholder" }, T("Nothing matches.")))]));
  $("#table tfoot").replaceChildren(...(rows.length ? [h("tr", {}, foot.map(cell("td")))] : []));
}

/** A part of the period's total as a bar. */
function shareBar(v, all) {
  const known = cols().range.every(ready), spent = sum(cols().range.map((m) => v[m]));
  const p = known && all > 0 ? Math.min(100, Math.max(0, (spent / all) * 100)) : 0;
  const bar = h("i", {});
  bar.style.width = `${p}%`;
  const text = known ? percent(p > 0 && p < 1 ? "<1" : Math.round(p)) : "";
  return { p, text, bar: h("span", { class: "bar", title: text && T`${text} of the total` }, bar) };
}

function renderKinds() {
  const c = cols();
  const list = S.data.kinds.filter((k) => matches(k.label, M(k.label), k.group, M(k.group)) && (!hidesFree() || costs(k))).sort((a, b) => byCost(a, b) || a.label.localeCompare(b.label));
  const wide = S.months > 1;
  const all = S.data.months.map((_, m) => sum(list.map((k) => k.cost[m])));
  const total = sum(c.range.map((m) => all[m]));
  const row = (v, bar) => [cost(v, [c.last]), h("td", { class: "n trend" }, trend(v)), h("td", { class: "share opt" }, bar ? shareBar(v, total).bar : ""),
    ...(wide ? [cost(v, c.range), cost(v.map((x) => x / S.months), c.range, "opt")] : []), cost(v, [c.cur])];
  const line = (sub) => (k) => ({
    class: sub ? "child" : "",
    click: openRow(kindHash(k.key)),
    cells: [h("td", {}, h("a", { class: "link", href: kindHash(k.key) }, M(k.label)),
      h("div", { class: "about" }, [M(k.group), fromReservations(k)].filter(Boolean).join(" · "))),
    { n: k.count || "—" }, ...row(k.cost, true)],
  });
  // Kinds that cost nothing in any month shown share a row. A month that is not read yet may still have a cost.
  const read = [...c.range, c.cur].every(ready);
  const free = read && !$("#search").value.trim() ? list.filter((k) => [...c.range, c.cur].every((m) => Math.abs(k.cost[m]) < 0.005)) : [];
  const fold = free.length > 1 && free.length < list.length;
  const on = S.free || S.print;
  // So do kinds of which nothing exists any more. Their cost stays in the total.
  const past = $("#search").value.trim() ? [] : list.filter((k) => !k.count && k.unlisted && !(fold && free.includes(k)));
  const foldPast = past.length > 0 && past.length < list.length, onPast = S.gone || S.print;
  const pastRow = () => ({
    click: () => { S.gone = !S.gone; render(); },
    cells: [h("td", {}, foldButton(onPast, T`No longer in Azure (${sum(past.map((k) => k.unlisted))})`, { title: GONE }),
      h("div", { class: "about" }, past.slice(0, 4).map((k) => M(k.label)).join(", ") + (past.length > 4 ? "…" : ""))),
    { n: "—" }, ...row(S.data.months.map((_, m) => sum(past.map((k) => k.cost[m]))), true)],
  });
  const freeRow = () => ({
    click: () => { S.free = !S.free; render(); },
    cells: [h("td", {}, foldButton(on, T`Without a cost (${free.length})`),
      h("div", { class: "about" }, free.slice(0, 4).map((k) => M(k.label)).join(", ") + (free.length > 4 ? "…" : ""))),
    { n: sum(free.map((k) => k.count)) }, ...row(S.data.months.map(() => 0), false)],
  });
  table([T("Resource"), { n: T("Count") }, { n: T("Last month") }, h("th", { class: "n trend" }, T("Trend")), { opt: T("Share") }, ...(wide ? [{ n: T`Last ${S.months} months` }, { n: averageName(), less: true }] : []), { n: T("This month so far") }],
    [...list.filter((k) => !(fold && free.includes(k)) && !(foldPast && past.includes(k))).map(line()),
      ...(foldPast ? [pastRow(), ...(onPast ? past.map(line(true)) : [])] : []), ...(fold ? [freeRow(), ...(on ? free.map(line(true)) : [])] : [])],
    [T("Total"), { n: sum(list.map((k) => k.count)) }, ...row(all, false)]);
}

// ---- a list of resources ----------------------------------------------------
const fact = (i, name) => i.details.find((d) => d.name === name)?.value || "";
// States that need no attention. Any other one is a badge.
const FINE = new Set(["attached", "bound", "running", "ready", "active", "succeeded", "online"]);
const isState = (d) => ["State", "Disk state", "Volume"].includes(d.name);
const HINT = { Unattached: T("No node uses this disk now. It is charged all the same"), Released: T("The claim is gone, the disk is still there and charged") };
const badges = (i) => [
  ...i.details.filter((d) => isState(d) && !FINE.has(d.value.toLowerCase())).map((d) => h("span", { class: "badge warn", title: HINT[d.value] || M(d.name) }, d.value)),
  ...(i.listed || i.kind === "unassigned" ? [] : [goneBadge(i)])];

const factValue = (v) => (/^[\d.]+%$/.test(v) ? percent(v.slice(0, -1)) : M(v));

/** The share of reservations in a cost, for the line under a name. */
function fromReservations(x) {
  const v = x.reserved?.[cols().last] || 0;
  return S.data.spread && ready(cols().last) && v >= 0.5 ? T`${money(v)} of last month from reservations` : "";
}
/** An order: what was paid, and how many of that size were used on average. */
function orderUse(i) {
  const r = i.reservation, m = cols().last;
  if (!r || !r.bought[m]) return "";
  return T`paid ${money(r.paid[m])} last month · ${num(r.used[m], "")} of ${num(r.bought[m], "")} ${r.meter} used`;
}

/** What a resource is, in one line under its name. */
function summary(i) {
  const plain = ["Namespace", "Cluster", "Size", "SKU", "Term"], left = ["Disk", "Node resource group", "Reservation", "Applies to"];
  const list = i.details.filter((d) => !isState(d) && !left.includes(d.name)).map((d) => {
    if (plain.includes(d.name)) return M(d.value);
    if (d.name === "Version") return T`version ${d.value}`;
    if (d.name === "High availability") return d.value === "Disabled" ? T("no high availability") : T`high availability: ${d.value}`;
    return `${M(d.name)}: ${factValue(d.value)}`;
  });
  return [orderUse(i), several() ? subName(i.subscription) : "", ...(list.length ? list : [i.resource_group]), fromReservations(i)].filter(Boolean).join(" · ");
}

/** The months as small columns: the shape at a glance, the amounts in the tooltip and on the resource's own page. */
function spark(cost) {
  const c = cols(), idx = [...c.range, c.cur], top = Math.max(...idx.map((i) => cost[i]), 0.01);
  const text = idx.map((i) => `${monthName(S.data.months[i])}: ${amount(cost, [i])}`).join("\n");
  return h("div", { class: "spark", role: "img", title: text, "aria-label": text }, idx.map((i) => {
    const bar = h("i", { class: i === c.cur ? "cur" : "" });
    bar.style.height = `${ready(i) && cost[i] >= 0.005 ? Math.max((cost[i] / top) * 100, 6) : 0}%`;
    return bar;
  }));
}

/** An amount in a list; nothing spent steps back. */
function cost(v, idx, cls = "") {
  const zero = idx.every(ready) && Math.abs(sum(idx.map((i) => v[i]))) < 0.005;
  return h("td", { class: ["n", zero && "muted", cls].filter(Boolean).join(" ") }, amount(v, idx));
}
const openRow = (hash) => (e) => { if (!e.target.closest("a")) location.hash = hash; }; // a link opens itself, also in a new tab

function renderItems(kind) {
  const c = cols();
  const all = S.data.items.filter((i) => i.kind === kind.key && matches(i.name, i.resource_group, several() ? subName(i.subscription) : "", ...i.details.map((d) => d.value)))
    .sort((a, b) => byCost(a, b) || a.name.localeCompare(b.name));
  const list = hidesFree() && all.some(costs) ? all.filter(costs) : all; // a kind that is free as a whole is not an empty page
  // What exists comes first. The rest costs money too, so it stays in the total, but in one row that opens into it.
  const gone = kind.key === "unassigned" ? [] : list.filter((i) => !i.listed).sort(byGone);
  const fold = gone.length > 0 && gone.length < list.length;
  const goneName = T`No longer in Azure (${gone.length})`;
  $("#gone-note").hidden = !gone.length;
  const total = (items) => S.data.months.map((_, m) => sum(items.map((i) => i.cost[m])));
  const wide = S.months > 1;
  if (S.print) { printItems(list); return; }

  const row = (v) => [...(wide ? [h("td", { class: "months opt" }, spark(v))] : []), cost(v, [c.last]),
    ...(wide ? [cost(v, c.range), cost(v.map((x) => x / S.months), c.range, "opt")] : []), cost(v, [c.cur])];
  const item = (sub) => (i) => ({
    class: sub ? "child" : "",
    click: openRow(itemHash(i)),
    cells: [h("td", {}, h("div", { class: "name row" }, h("a", { class: "link", href: itemHash(i) }, i.name), badges(i)), h("div", { class: "about" }, [i.listed || kind.key === "unassigned" ? "" : lastChargeName(i), summary(i)].filter(Boolean).join(" · "))), ...row(i.cost)],
  });
  const goneRow = () => ({
    click: () => { S.gone = !S.gone; render(); },
    cells: [h("td", {}, foldButton(S.gone, goneName, { title: GONE }),
      h("div", { class: "about" }, T("Deleted, but charged in these months"))), ...row(total(gone))],
  });
  table([T("Name"), ...(wide ? [{ opt: T("Per month") }] : []), { n: T("Last month") }, ...(wide ? [{ n: T`Last ${S.months} months` }, { n: averageName(), less: true }] : []), { n: T("This month so far") }],
    fold ? [...list.filter((i) => i.listed).map(item()), goneRow(), ...(S.gone ? gone.map(item(true)) : [])] : (gone.length ? gone : list).map(item()),
    [T`Total (${list.length})`, ...row(total(list))]);

  /** Paper has no tooltips and no pages behind it, so there every fact and month has a column. */
  function printItems(items) {
    const facts = [...new Set(items.flatMap((i) => i.details.map((d) => d.name)))].filter((n) => !["Disk", "Node resource group", "Reservation", "Applies to"].includes(n));
    const months = wide ? c.range : [c.last];
    const cells = (v) => [...months.map((i) => cost(v, [i])), ...(wide ? [cost(v, c.range), cost(v.map((x) => x / S.months), c.range)] : []), cost(v, [c.cur])];
    const line = (i) => ({ cells: [h("td", {}, h("b", {}, i.name), i.listed || kind.key === "unassigned" ? "" : goneBadge(i)), ...facts.map((f) => factValue(fact(i, f))), ...cells(i.cost)] });
    table([T("Name"), ...facts.map(M), ...months.map((i) => ({ n: monthName(S.data.months[i]).replace(/ /g, "\u00a0") })), ...(wide ? [{ n: T("Total") }, { n: averageName() }] : []), { n: T("This month so far") }],
      fold ? [...items.filter((i) => i.listed).map(line), { cells: [goneName, ...facts.map(() => ""), ...cells(total(gone))] }, ...(S.gone ? gone.map(line) : [])] : items.map(line),
      [T`Total (${items.length})`, ...facts.map(() => ""), ...cells(total(items))]);
  }
}

// ---- one resource -------------------------------------------------------------
const card = (name, ...children) => h("section", { class: "card" }, h("h3", {}, name), ...children);

/** Under the chart: which part of it the portal shows at the reservation instead. */
function reservedNote(i) {
  const note = i.reservation ? T("The columns are the part that nothing used. The rest is in the cost of what used it.") + (orderUse(i) ? ` ${M("Last month")}: ${orderUse(i)}.` : "")
    : fromReservations(i) ? `${fromReservations(i)}. ${T("Azure's portal shows this part at the reservation, not here.")}` : "";
  return note ? h("p", { class: "muted" }, note) : "";
}

function renderItem(i) {
  const facts = [...i.details.map((d) => [M(d.name), factValue(d.value)]), [T("Subscription"), several() ? subName(i.subscription) : ""], [T("Resource group"), i.resource_group], [T("Location"), i.location], [T("Type"), i.type],
    ...(i.listed || i.kind === "unassigned" ? [] : [[T("Deleted on"), i.deleted ? dayName(i.deleted) : T("not known")], [T("Last charge"), monthName(S.data.months[lastCharge(i.cost)])]])].filter(([, v]) => v);
  const id = i.id.startsWith("/") ? i.id : "";
  $("#item").replaceChildren(
    h("div", { class: "cards" },
      h("div", {}, card(T("Cost per month"), chart(i.cost), reservedNote(i)), ...(i.usage && !i.pools ? [usageCard(i)] : [])),
      card(T("Properties"), h("dl", { class: "kv" }, facts.map(([k, v]) => [h("dt", {}, k), h("dd", {}, v)]).flat()),
        id && h("details", { class: "id" }, h("summary", {}, T("Azure resource ID")), h("p", {}, id),
          h("button", { class: "btn sm", onclick: () => copy(id) }, icon("copy"), T("Copy"))))),
    ...(i.pools?.length ? [poolsCard(i)] : []),
    ...(i.parts?.length ? [partsCard(i)] : []));
}

function copy(text) {
  navigator.clipboard.writeText(text).then(() => toast(T("Copied.")), () => toast(T("It could not be copied. Select the text and copy it yourself."), true));
}

function chart(v) {
  const c = cols(), top = Math.max(...v.map((x, i) => (ready(i) ? x : 0)), 0.01);
  return h("div", { class: "chart", role: "list" }, S.data.months.map((m, i) => {
    const bar = h("i", { class: i === c.cur ? "cur" : "" });
    bar.style.height = `${ready(i) && v[i] >= 0.005 ? Math.max((v[i] / top) * 150, 2) : 0}px`;
    return h("div", { class: "col", role: "listitem" }, h("b", {}, amount(v, [i])), bar, h("span", {}, monthName(m).split(" ")[0]), h("small", {}, m.current ? T("so far") : m.key.slice(0, 4)));
  }));
}

const spent = (v) => sum(cols().range.map((m) => v[m]));
const addUp = (parts) => S.data.months.map((_, m) => sum(parts.map((p) => p.cost[m])));
const periodName = () => (S.months > 1 ? T`Last ${S.months} months` : T("Last month"));
const partAmounts = (v) => [cost(v, [cols().last]), ...(S.months > 1 ? [cost(v, cols().range)] : []), cost(v, [cols().cur])];
const partHeads = () => [h("th", { class: "n" }, T("Last month")), S.months > 1 && h("th", { class: "n" }, periodName()), h("th", { class: "n" }, T("This month so far"))];
/** How many parts there are now. When all of them are gone, that is what the number says. */
const count = (parts) => {
  const now = parts.filter((p) => p.listed).length;
  if (!parts.length) return "";
  return now ? h("span", { class: "muted count" }, String(now)) : h("span", { class: "muted count", title: GONE }, T`${parts.length} no longer in Azure`);
};
function toggle(key) {
  if (S.open.has(key)) S.open.delete(key); else S.open.add(key);
  render();
}

const DISKS = T("The disks that were charged in these months, not only those that exist now. Each new node gets its own OS disk, and the autoscaler and upgrades replace nodes all the time.");

const SCALE_SET = "VM scale set", DISK = "Managed disk"; // the labels of the server
const EARLIER = T("Azure keeps the nodes of a pool in a scale set. It stays the same through upgrades and autoscaling; a new one means that the pool was deleted and made again.");

/**
 * What a pool is made of: its machines and their disks. The disks come and go with the nodes and have names nobody
 * reads, so together they are one line. Scale sets the pool had before are apart, with their own disks.
 */
function poolLines(p, key) {
  const wide = S.months > 1, read = S.data.months.filter((m) => m.state === "ok").length;
  const number = (x) => x.name.match(/-(\d+)-vmss$/i)?.[1];
  const sets = p.parts.filter((x) => x.label === SCALE_SET), disks = p.parts.filter((x) => x.label === DISK);
  const now = sets.filter((x) => x.listed);
  const earlier = now.length ? sets.filter((x) => !x.listed).sort(byGone) : [];
  // The name of a disk starts with the name of its scale set, cut off somewhere in the number.
  const setOf = (d) => {
    const n = d.name.match(new RegExp(`^aks-${p.name}-(\\d+)`, "i"))?.[1];
    const all = n ? sets.filter((x) => number(x)?.startsWith(n)) : [];
    return all.length === 1 ? all[0] : null; // unknown or not clear: with those of today
  };
  const old = earlier.map((set) => ({ set, disks: disks.filter((d) => setOf(d) === set) }));
  const own = disks.filter((d) => !old.some((o) => o.disks.includes(d)));
  const row = (name, note, cost, cls = "child", click = null) => h("tr", { class: `${cls}${click ? "" : " flat"}`, onclick: click },
    h("td", {}, name, note), h("td", {}), h("td", {}), h("td", {}), wide && h("td", {}, spark(cost)), ...partAmounts(cost));
  const muted = (text, title) => h("span", { class: "muted count", title }, text);
  const amountOf = (list) => (list.length > 2 * p.nodes && p.listed ? T`${list.length} disks in ${read} months, most of nodes that are gone` : T`${list.length} disks in ${read} months`);
  const show = "old " + key, on = S.open.has(show);
  return [
    ...sets.filter((x) => !earlier.includes(x)).map((x) => row(T("Machines"), [muted([x.name, fromReservations(x)].filter(Boolean).join(" · ")), x.listed ? "" : goneBadge(x)], x.cost)),
    ...(own.length ? [row(T("Disks of the nodes"), muted(amountOf(own), DISKS), addUp(own))] : []),
    ...p.parts.filter((x) => x.label !== SCALE_SET && x.label !== DISK).map((x) => row(x.name, x.listed ? "" : goneBadge(x), x.cost)),
    ...(old.length ? [row(foldButton(on, T`Earlier scale sets (${old.length})`, { title: EARLIER }), "",
      addUp(old.flatMap((o) => [o.set, ...o.disks])), "child", (e) => { e.stopPropagation(); toggle(show); }),
    ...(on ? old.map((o) => row(o.set.name, [goneBadge(o.set), muted([o.set.deleted ? "" : lastChargeName(o.set), o.disks.length ? T`disks: ${o.disks.length}` : ""].filter(Boolean).join(" · "))],
      addUp([o.set, ...o.disks]), "child deeper")) : [])] : []),
  ];
}

/** A cluster has its nodes in pools, so their cost, size and load are shown per pool. */
function poolsCard(i) {
  const c = cols(), wide = S.months > 1, u = usage(i);
  const list = i.pools.map((p) => ({ ...p, parts: i.parts.filter((x) => x.pool === p.name) })).map((p) => ({ ...p, cost: addUp(p.parts) }))
    .filter((p) => p.listed || [...c.range, c.cur].some((m) => p.cost[m] >= 0.005))
    .sort((a, b) => b.listed - a.listed || spent(b.cost) - spent(a.cost));
  const load = (p) => {
    if (!p.listed || !u.days) return [h("td", {}, u.loading && p.listed ? "…" : ""), h("td", {}), h("td", {})];
    const x = u.pools?.[p.name];
    if (!x) return [h("td", { class: "muted" }, T("no data")), h("td", {}), h("td", {})];
    const busy = (m) => h("td", { class: "load" }, meter(m), h("div", { class: "about" }, none(m.average) ? T("no data") : T`${num(m.average, "%")}, peak ${num(m.peak, "%")}`));
    return [h("td", { class: "load" }, none(x.nodes.average) ? h("span", { class: "muted" }, T("no data"))
      : [nodesPerDay(x, u), h("div", { class: "about" }, T`${num(x.nodes.average, "")} on average, peak ${num(x.nodes.peak, "")}`)]), busy(x.cpu), busy(x.memory)];
  };
  const body = list.flatMap((p) => {
    const key = "pool " + p.name, on = S.open.has(key);
    const about = p.listed ? [p.vm, T`${p.nodes} ${p.nodes === 1 ? "node" : "nodes"} now`, p.autoscale ? T`autoscaler ${p.min}–${p.max}` : T("no autoscaler")].filter(Boolean).join(" · ") : T("This pool does not exist any more");
    const open = p.parts.length > 0;
    return [h("tr", { class: open ? "" : "flat", onclick: open ? () => toggle(key) : null },
      h("td", {}, h("div", { class: "name row" }, open ? foldButton(on, p.name) : h("b", {}, p.name),
        p.mode === "System" ? h("span", { class: "muted count" }, T("system")) : "", p.listed ? "" : h("span", { class: "badge", title: GONE }, T("deleted"))), h("div", { class: "about" }, about)),
      ...load(p), wide && h("td", {}, spark(p.cost)), ...partAmounts(p.cost)),
    ...(on ? poolLines(p, key) : [])];
  });
  const reserved = !S.data.spread && S.data.kinds.some((k) => k.key === "reservation");
  return card(T("Node pools"),
    u.error ? h("div", { class: "note err" }, T`Nodes, CPU and memory could not be read: ${M(u.error)}`) : "",
    h("div", { class: "scroll" }, h("table", { class: "grid parts pools" }, h("thead", {}, h("tr", {}, h("th", {}, T("Pool")), h("th", {}, u.days ? T`Nodes, ${u.days} days` : T("Nodes")), h("th", {}, "CPU"), h("th", {}, T("Memory")),
      wide && h("th", {}, T("Per month")), ...partHeads())), h("tbody", {}, body))),
    h("p", { class: "muted" }, T("CPU and memory: the bar is the average of the pool's nodes, the mark the highest value of one node. The values are Azure's and can pass 100%."),
      S.data.spread && fromReservations(i) ? T(" The machines include their share of the reservations that cover them.") : "",
      reserved ? [T(" Nodes that a reservation covers cost little or nothing here. The reservation has "), h("a", { class: "link", href: kindHash("reservation") }, T("a row of its own")), "."] : ""));
}

/** One small column per day: how far the autoscaler moved the pool. */
function nodesPerDay(x, u) {
  const top = Math.max(...x.daily, 1), first = new Date(u.at).getTime() - u.days * 86400000;
  const text = x.daily.map((n, d) => `${new Date(first + d * 86400000).toLocaleDateString(DATES, { day: "numeric", month: "short", timeZone: "UTC" })}: ${num(n, "")}`).join("\n");
  return h("div", { class: "spark days", role: "img", title: text, "aria-label": T`Nodes per day. ${text}` }, x.daily.map((n) => {
    const bar = h("i", {});
    bar.style.height = `${(n / top) * 100}%`;
    return bar;
  }));
}

/** All of a cluster, by kind. The nodes are one line here, because they have a table of their own. */
function partsCard(i) {
  const pools = i.parts.filter((p) => p.pool), groups = new Map();
  for (const p of i.parts) if (!p.pool) groups.set(p.label, [...(groups.get(p.label) || []), p]);
  const rows = [...groups].map(([label, parts]) => ({ label, parts: [...parts].sort((a, b) => b.listed - a.listed || spent(b.cost) - spent(a.cost) || sum(b.cost) - sum(a.cost)), cost: addUp(parts) }));
  if (pools.length) rows.push({ label: T("Node pools"), parts: [], cost: addUp(pools), about: T("with the disks of their nodes") });
  const own = i.cost.map((v, m) => v - sum(i.parts.map((p) => p.cost[m])));
  if (own.some((v) => Math.abs(v) >= 0.005)) rows.push({ label: T("Cluster fee"), parts: [], cost: own });
  rows.sort((a, b) => spent(b.cost) - spent(a.cost));
  const all = spent(i.cost);
  const share = (v) => { const s = shareBar(v, all); return h("td", { class: "share opt" }, h("div", {}, s.bar, h("span", {}, s.text))); };
  const body = rows.flatMap((g) => {
    const on = S.open.has(g.label), open = g.parts.length > 0;
    return [h("tr", { class: open ? "" : "flat", onclick: open ? () => toggle(g.label) : null },
      h("td", {}, h("div", { class: "row" }, open ? foldButton(on, M(g.label)) : h("b", {}, M(g.label)),
        g.about ? h("span", { class: "muted count" }, g.about) : count(g.parts))),
      share(g.cost), ...partAmounts(g.cost)),
    ...(on ? g.parts.map((p) => h("tr", { class: "child flat" }, h("td", {}, p.name, p.listed ? "" : goneBadge(p)), h("td", { class: "opt" }), ...partAmounts(p.cost))) : [])];
  });
  return card(T("What the cost of the cluster is made of"),
    h("div", { class: "scroll" }, h("table", { class: "grid parts" }, h("thead", {}, h("tr", {}, h("th", {}, T("Part")), h("th", { class: "opt" }, T`Share, ${periodName().toLocaleLowerCase(LOCALE)}`), ...partHeads())), h("tbody", {}, body))),
    h("p", { class: "muted" }, T("Disks of PVCs are not here. They are under "), h("a", { class: "link", href: kindHash("pvc") }, "PVC (disk)"), "."));
}

// ---- usage ----------------------------------------------------------------------
const none = (v) => v === null || v === undefined;
const num = (v, unit) => {
  if (none(v)) return T("no data");
  const n = v.toLocaleString(LOCALE, { maximumFractionDigits: v < 10 ? 1 : 0 });
  return unit === "%" ? percent(n) : n + unit;
};

/** The usage of a server or cluster, read when its page opens: {loading}, {error} or the answer. */
function usage(i) {
  if (!i.usage) return {};
  if (!S.usage[i.id]) {
    S.usage[i.id] = { loading: true };
    api(`api/usage?subscription=${i.subscription}&id=${encodeURIComponent(i.id)}`)
      .then((data) => { S.usage[i.id] = data; }, (e) => { S.usage[i.id] = { error: e.message }; })
      .then(() => { if (S.data && route().id === i.id) render(); });
  }
  return S.usage[i.id];
}

/** Average as the filled part, peak as a mark on the same 0-100% track. */
function meter(m) {
  if (none(m.average)) return "";
  const fill = h("i", {}), peak = none(m.peak) ? "" : h("u", {});
  fill.style.width = `${Math.min(m.average, 100)}%`;
  if (peak) peak.style.left = `calc(${Math.min(m.peak, 100)}% - 2px)`;
  return h("span", { class: "bar" }, fill, peak);
}

function usageCard(i) {
  const u = usage(i);
  return card(u.days ? T`Usage, last ${u.days} days` : T("Usage"),
    u.error ? h("div", { class: "note err" }, M(u.error))
      : u.loading ? h("p", { class: "muted" }, T("Reading…"))
        : h("table", { class: "grid usage" }, h("thead", {}, h("tr", {}, h("th", {}, ""), h("th", {}, ""), h("th", { class: "n" }, T("Average")), h("th", { class: "n" }, T("Peak")))),
          h("tbody", {}, u.metrics.map((m) => h("tr", { class: "flat" }, h("td", {}, M(m.label)), h("td", { class: "share" }, m.unit === "%" ? meter(m) : ""),
            h("td", { class: none(m.average) ? "n muted" : "n" }, num(m.average, m.unit)), h("td", { class: none(m.peak) ? "n muted" : "n" }, num(m.peak, m.unit)))))));
}

// ---- report -----------------------------------------------------------------------
// What was spent, on what and what changed. The sentences, the changes and the findings come from the server, so
// the Excel file says the same.
const reportKey = () => `${S.subs.join(",")}/${S.months}`;

function loadReport() {
  const key = reportKey();
  S.report = { key, loading: true };
  api(`api/report?subscription=${S.subs.join(",")}&months=${S.months}`)
    .then((data) => ({ key, data }), (e) => ({ key, error: e.message }))
    .then((r) => {
      if (S.report?.key !== key) return;
      S.report = r;
      for (const i of r.data?.items || []) if (i.usage) S.usage[i.id] = r.data.usage[i.id] || { error: T("see “What is missing”") };
      if (S.data) render();
    });
}

function renderReport() {
  if (!S.data.loading && S.report?.key !== reportKey()) loadReport();
  const r = !S.data.loading && S.report?.data;
  $("#pdf").disabled = !r;
  $("#excel").disabled = !r || S.exporting;
  const box = $("#report-body");
  if (!r) {
    box.replaceChildren(S.report?.error && !S.data.loading ? h("div", { class: "note err" }, S.report.error)
      : h("p", { class: "placeholder" }, S.data.loading ? T("The costs are still being read. The report follows when they are complete.") : T("Reading the usage of the clusters and databases…")));
    return;
  }
  const c = cols(), wide = S.months > 1, name = (i) => monthName(S.data.months[i]);
  const period = wide ? T`${name(c.range[0])} to ${name(c.last)}` : name(c.last);
  const date = (t) => new Date(t).toLocaleString(DATES, { dateStyle: "medium", timeStyle: "short" });
  // A title and what comes first under it stay on one sheet; Firefox does not know "no break after a heading".
  const keep = (...content) => h("div", { class: "keep" }, ...content);
  const section = (title, ...content) => {
    const [first, ...rest] = content.flat(Infinity).filter(Boolean);
    return h("section", { class: "part" }, keep(h("h2", {}, title), first), rest);
  };
  const amounts = (v) => [cost(v, [c.last]), ...(wide ? [cost(v, c.range), cost(v.map((x) => x / S.months), c.range)] : []), cost(v, [c.cur])];
  const heads = () => [h("th", { class: "n" }, name(c.last)), wide && [h("th", { class: "n" }, periodName()), h("th", { class: "n" }, averageName())], h("th", { class: "n" }, T`${name(c.cur)} so far`)];
  const grid = (cls, head, body) => h("div", { class: "scroll" }, h("table", { class: `grid still ${cls}` }, h("thead", {}, h("tr", {}, head)), h("tbody", {}, body)));

  const tiles = h("div", { class: "tiles" }); // its own: a second #tiles would take the numbers of the other pages
  renderTiles(r.total, tiles);
  const kinds = [...r.kinds].sort(byCost);
  const costs = (x) => [...c.range, c.cur].some((m) => Math.abs(x.cost[m]) >= 0.005);
  const free = kinds.filter((k) => !costs(k)), unlisted = r.items.filter((i) => !costs(i)).length;
  const clusters = r.items.filter((i) => i.pools?.length), servers = r.items.filter((i) => i.usage && !i.pools);
  fill(box,
    h("header", {}, h("h1", {}, T("Azure cost report")),
      h("p", {}, h("b", {}, period), " · ", r.subscriptions.map((x) => x.name).join(", ")),
      h("p", { class: "muted" }, T`Written ${date(r.generated)} · ${$("#status").textContent} · Actual cost before tax`)),
    tiles,
    h("div", { class: "cards" }, card(T("What happened"), h("ul", {}, r.highlights.map((x) => h("li", {}, x)))), card(T("Cost per month"), chart(r.total))),
    several() && section(T("Subscriptions"), subsTable()),
    section(T("What changed"),
      changeTable(T`${name(c.last)} against ${name(c.before)}`, r.changes, name(c.before), name(c.last), ready(c.last) && ready(c.before)),
      S.months > 2 && changeTable(T`${name(c.last)} against ${name(c.range[0])}, the start of the period`, r.period_changes, name(c.range[0]), name(c.last), ready(c.last) && ready(c.range[0]))),
    r.attention.length > 0 && section(T("Worth a look"), r.attention.map((f) => h("div", { class: "block" }, h("h3", {}, `${f.title} (${f.rows.length})`), h("p", { class: "muted" }, f.why),
      grid("look", [h("th", {}, T("Resource")), h("th", {}, T("Details")), h("th", { class: "n" }, name(c.last)), h("th", { class: "n" }, T`${name(c.cur)} so far`)],
        f.rows.map((x) => h("tr", {}, h("td", {}, h("b", {}, x.name), h("div", { class: "about" }, [x.kind, several() && x.subscription].filter(Boolean).join(" · "))), h("td", {}, x.detail),
          h("td", { class: "n" }, ready(c.last) ? money(x.last) : "—"), h("td", { class: "n" }, ready(c.cur) ? money(x.current) : "—"))))))),
    section(T("Cost by kind"), grid("months", [h("th", {}, T("Kind")), wide && c.range.map((m) => h("th", { class: "n" }, name(m))), wide ? [h("th", { class: "n" }, T("Total")), h("th", { class: "n" }, T("Average"))] : h("th", { class: "n" }, name(c.last)), h("th", { class: "n" }, T("Trend")), h("th", { class: "n" }, T`${name(c.cur)} so far`)],
      [...kinds.filter(costs), { label: T("Total"), cost: r.total, all: true }].map((k) => h("tr", { class: k.all ? "total" : "" }, h("td", {}, h("b", {}, M(k.label))), wide && c.range.map((m) => cost(k.cost, [m])),
        cost(k.cost, c.range), wide && cost(k.cost.map((v) => v / S.months), c.range), h("td", { class: "n" }, trend(k.cost)), cost(k.cost, [c.cur])))),
    free.length > 0 && h("p", { class: "muted" }, T`Without a cost: ${free.map((k) => `${M(k.label)} (${k.count})`).join(", ")}.`)),
    clusters.length > 0 && section(T("Clusters"), clusters.map((i) => h("div", { class: "block" }, keep(h("h3", {}, i.name, " ", h("span", { class: "muted" }, summary(i))), poolsCard(i)), partsCard(i)))),
    servers.length > 0 && section(T("Databases"), grid("dbs", [h("th", {}, T("Server")), ...["CPU", T("Memory"), T("Storage"), T("Connections")].map((x) => h("th", {}, x)), ...heads()],
      servers.map((i) => h("tr", {}, h("td", {}, h("b", {}, i.name), h("div", { class: "about" }, summary(i))),
        ...[0, 1, 2, 3].map((n) => { const m = S.usage[i.id].metrics?.[n]; return h("td", { class: "load" }, m && [m.unit === "%" ? meter(m) : "", h("div", { class: "about" }, none(m.average) ? T("no data") : T`${num(m.average, m.unit)}, peak ${num(m.peak, m.unit)}`)]); }),
        ...amounts(i.cost)))), h("p", { class: "muted" }, T("Usage of the last 30 days: the bar is the average, the mark the highest value of an hour."))),
    section(T("Resources"), unlisted > 0 && h("p", { class: "muted" }, T`Resources without a cost are not listed here (${unlisted}). The Excel file has them.`), kinds.filter(costs).map((k) => {
      const list = r.items.filter((i) => i.kind === k.key && costs(i)).sort(byCost);
      const disks = ["pvc", "disk"].includes(k.key), gone = disks ? list.filter((i) => !i.listed) : [];
      const rows = list.filter((i) => !gone.includes(i)).map((i) => h("tr", {}, h("td", {}, h("div", { class: "name row" }, h("b", {}, i.name), badges(i)), h("div", { class: "about" }, summary(i))), wide && h("td", { class: "opt" }, spark(i.cost)), ...amounts(i.cost)));
      if (gone.length) { const v = addUp(gone); rows.push(h("tr", {}, h("td", {}, h("b", {}, T`Deleted disks (${gone.length})`)), wide && h("td", { class: "opt" }, spark(v)), ...amounts(v))); }
      return h("div", { class: "block" }, h("h3", {}, M(k.label)), k.info ? h("p", { class: "muted" }, M(k.info)) : "", grid("details", [h("th", {}, T("Name")), wide && h("th", { class: "opt" }, T("Per month")), ...heads()], rows));
    })),
    r.gaps.length > 0 && section(T("What is missing"), h("ul", {}, r.gaps.map((x) => h("li", {}, x)))),
    section(T("How to read this"), h("ul", {},
      h("li", {}, T("The amounts are the actual cost, as in the Azure portal's Cost analysis with the view set to Actual cost. Azure adds charges with a delay of up to a day or two.")),
      h("li", {}, T`${name(c.cur)} is not finished. It is in no total and no average.`),
      wide && h("li", {}, T("A resource younger than the period counts as zero in the months before it, so its average is lower than what it costs per month today.")),
      h("li", {}, r.spread ? T("The price of a reservation is in the cost of what used it, by the hours Azure bills. Only what nothing used is a cost of its own. The total is that of the bill.") : T("A reservation is a cost of its own. What it covers costs little or nothing where it is used.")),
      h("li", {}, T("Deleted and probably deleted: Azure still has a cost for the resource in these months but does not list it any more.")),
      h("li", {}, T("The Excel file also has the resources without a cost, and each deleted disk on its own.")))));
}

/** The largest changes, with a bar to the right for more and to the left for less. */
function changeTable(title, list, before, after, known) {
  if (!known) return h("p", { class: "muted" }, T`${title}: a month could not be read.`);
  if (!list.length) return h("p", { class: "muted" }, T`${title}: nothing changed by 1 or more.`);
  const top = Math.max(...list.map((x) => Math.abs(x.after - x.before)));
  return h("div", { class: "block" }, h("h3", {}, title), list.length >= 10 && h("p", { class: "muted" }, T`The ${list.length} largest changes.`), h("div", { class: "scroll" }, h("table", { class: "grid still changes" },
    h("thead", {}, h("tr", {}, h("th", {}, T("Resource")), h("th", { class: "n" }, before), h("th", { class: "n" }, after), h("th", {}, ""), h("th", { class: "n" }, T("Difference")))),
    h("tbody", {}, list.map((x) => {
      const d = x.after - x.before, bar = h("i", { class: d > 0 ? "more" : "less" });
      bar.style.width = `${(Math.abs(d) / top) * 50}%`;
      return h("tr", {}, h("td", {}, h("div", { class: "name row" }, h("b", {}, x.name), x.state ? h("span", { class: "muted count" }, x.state === "new" ? T("new") : T("no cost any more")) : ""),
        h("div", { class: "about" }, [x.kind, several() && x.subscription].filter(Boolean).join(" · "))),
      h("td", { class: "n" }, money(x.before)), h("td", { class: "n" }, money(x.after)), h("td", { class: "change" }, h("div", { class: "diff" }, bar)),
      h("td", { class: `n ${d > 0 ? "up" : "down"}` }, `${d > 0 ? "+" : ""}${money(d)}`));
    })))));
}

// ---- recommendations ------------------------------------------------------------------
// What could be done to pay less. The server works it out; the page sends the ones that were hidden, so that the total
// and the other recommendations are right without them.
const CONFIDENCE = {
  high: { name: T("sure"), cls: "ok", tile: T("Sure"), why: T("paid for, and nothing uses it") },
  medium: { name: T("likely"), cls: "k2", tile: T("Likely"), why: T("from 30 days of usage and list prices") },
  low: { name: T("to ask"), cls: "warn", tile: T("To ask"), why: T("only someone who knows it can tell") },
  info: { name: T("to know"), cls: "", why: T("no saving is claimed") },
};
const adviceKey = () => `${S.subs.join(",")}/${[...S.hidden].join(",")}`;

function loadAdvice() {
  const key = adviceKey(), before = S.advice?.data; // stays while the total is worked out again
  S.advice = { key, data: before };
  api(`api/advice?subscription=${S.subs.join(",")}&skip=${[...S.hidden].join(",")}`)
    .then((data) => ({ key, data }), (e) => ({ key, error: e.message }))
    .then((a) => {
      if (S.advice?.key !== key) return;
      S.advice = a;
      if (S.data && onAdvice()) render();
    });
}

/** "Not for us" is kept in this browser, and only there. */
function hide(r, on) {
  if (on) S.hidden.add(r.id); else S.hidden.delete(r.id);
  localStorage.setItem("bgm-hidden", [...S.hidden].join(","));
  render();
}

function renderAdvice() {
  if (!S.data.loading && S.advice?.key !== adviceKey()) loadAdvice();
  const a = !S.data.loading && S.advice?.data, box = $("#advice-body");
  if (!a) {
    box.replaceChildren(S.advice?.error && !S.data.loading ? h("div", { class: "note err" }, S.advice.error)
      : h("p", { class: "placeholder" }, S.data.loading ? T("The costs are still being read. The recommendations follow when they are complete.") : T("Reading usage and prices…")));
    return;
  }
  const shown = a.items.filter((r) => !r.hidden), gone = a.items.filter((r) => r.hidden);
  const todo = shown.filter((r) => r.confidence !== "info"), info = shown.filter((r) => r.confidence === "info");
  const tile = (t, v, s) => h("div", { class: "tile" }, h("div", { class: "t" }, t), h("div", { class: "v" }, v), h("div", { class: "s" }, s));
  const cards = (list) => list.map((r) => adviceCard(r, a));
  const on = S.cards.has("hidden");
  const known = new Set(several() ? S.data.subscriptions.filter((x) => x.problem).map((x) => `${x.name}: ${M(x.problem)}`) : []); // said on top of every page
  fill(box,
    h("div", { class: "tiles" }, tile(T("Possible saving per month"), todo.some((r) => r.counted) || !todo.length ? money(a.total) : "—", T("all that can be done together")),
      ["high", "medium", "low"].filter((c) => a.by_confidence[c]).map((c) => tile(CONFIDENCE[c].tile, money(a.by_confidence[c]), CONFIDENCE[c].why))),
    h("p", { class: "muted" }, T("Nothing is changed from here. Amounts that are not on the bill are list prices, without a discount your contract may have.")),
    a.gaps.filter((x) => !known.has(x)).map((x) => h("div", { class: "note" }, x)),
    todo.length ? cards(todo) : h("p", { class: "placeholder" }, a.gaps.length ? T("Nothing was found in what could be read.") : T("Nothing was found that would cost less.")),
    info.length > 0 && [h("h2", {}, T("Good to know")), cards(info)],
    gone.length > 0 && [h("h2", {}, foldButton(on, T`Not for us (${gone.length})`, { id: "hidden", onclick: () => { if (on) S.cards.delete("hidden"); else S.cards.add("hidden"); render(); } })),
      h("p", { class: "muted" }, T("Hidden in this browser and not in the total.")), on && cards(gone)],
    a.notes.length > 0 && [h("h2", {}, T("Left out")), h("ul", { class: "muted" }, a.notes.map((x) => h("li", {}, x)))]);
}

/** The page of a resource, or the list it is in when it has none of its own. */
const resourceHash = (x) => (S.data.items.some((i) => i.kind === x.kind && i.id === x.id) ? itemHash(x) : kindHash(x.kind));

function adviceCard(r, a) {
  const c = CONFIDENCE[r.confidence], other = r.instead_of && a.items.find((x) => x.id === r.instead_of);
  const names = r.resources.slice(0, 3).map((x) => x.name).join(", ") + (r.resources.length > 3 ? "…" : "");
  const about = [several() && [...new Set(r.resources.map((x) => x.subscription))].join(", "), r.resources.length > 1 && names, r.amount === null ? r.unknown : ""].filter(Boolean).join(" · ");
  const list = (title, items) => items.length > 0 && [h("h3", {}, title), h("ul", {}, items.map((x) => h("li", {}, x)))];
  const sumNote = r.amount === null ? "" : r.counted || r.hidden ? T("per month") : T("not in the total");
  return h("details", { class: "card advice", id: r.id, open: S.print || S.cards.has(r.id), ontoggle: (e) => { if (S.print) return; if (e.target.open) S.cards.add(r.id); else S.cards.delete(r.id); } },
    h("summary", {}, icon("chevron-right"), h("div", {}, h("b", {}, r.title), about && h("div", { class: "about" }, about)),
      h("span", { class: `badge ${c.cls}`, title: c.why }, c.name),
      r.confidence === "info" ? "" : h("div", { class: r.counted ? "sum" : "sum muted" }, r.amount === null ? "—" : money(r.amount), h("small", {}, sumNote))),
    h("div", { class: "what" },
      h("p", {}, r.reason),
      other && h("p", {}, T`Do this or “${other.title}”, not both: they save the same money, so only the other one is in the total.`),
      r.change && [h("h3", {}, T("What changed")), h("p", {}, [r.change.text, ...r.change.causes].join(" "))],
      r.evidence.length > 0 && [h("h3", {}, T("Measurements")), h("dl", { class: "kv" }, r.evidence.flatMap((d) => [h("dt", {}, d.name), h("dd", {}, d.value)]))],
      r.options?.length > 0 && [h("h3", {}, T("Term")), h("div", { class: "scroll" }, h("table", { class: "grid still terms" },
        h("thead", {}, h("tr", {}, h("th", {}, ""), r.options.map((o) => h("th", { class: "n" }, o.years === 1 ? T("1 year") : T`${o.years} years`)))),
        h("tbody", {}, h("tr", {}, h("td", {}, T("Price per month")), r.options.map((o) => h("td", { class: "n" }, money(o.cost)))),
          h("tr", {}, h("td", {}, T("Saving per month")), r.options.map((o) => h("td", { class: "n" }, money(o.amount)))))))],
      list(T("Calculation"), r.calculation),
      list(T("Check first"), r.check),
      r.resources.length > 0 && [h("h3", {}, T("Resources")), h("div", { class: "scroll" }, h("table", { class: "grid still" },
        h("tbody", {}, r.resources.map((x) => h("tr", {}, h("td", {}, h("a", { class: "link", href: resourceHash(x) }, x.name), h("div", { class: "about" }, [several() && x.subscription, x.detail].filter(Boolean).join(" · "))),
          h("td", { class: "n" }, x.cost === null ? "—" : money(x.cost), h("div", { class: "about" }, T`in ${monthName({ key: a.month })}`)))))))],
      h("div", { class: "foot" }, r.hidden ? h("button", { class: "btn sm", onclick: () => hide(r, false) }, T("Show again"))
        : h("button", { class: "btn sm", title: T("Hides it in this browser and takes it out of the total. You can show it again below."), onclick: () => hide(r, true) }, T("Not for us")))));
}

// ---- files --------------------------------------------------------------------------
const fileName = () => {
  const now = new Date(), two = (n) => String(n).padStart(2, "0");
  const name = subsName().replace(/[^\p{L}\p{N}._]+/gu, "-").replace(/^[-.]+|[-.]+$/g, "");
  return `budget-${name}-${now.getFullYear()}-${two(now.getMonth() + 1)}-${two(now.getDate())}`;
};

async function exportExcel() {
  const file = fileName() + ".xlsx";
  $("#export-error")?.remove();
  S.exporting = true;
  $("#excel").disabled = true;
  try {
    const r = await fetch(`api/export.xlsx?subscription=${S.subs.join(",")}&months=${S.months}&skip=${[...S.hidden].join(",")}`, { headers: { "X-BGM": "1" } });
    if (!r.ok) throw new Error((await r.json().catch(() => null))?.detail || `HTTP ${r.status}`);
    const url = URL.createObjectURL(await r.blob());
    h("a", { href: url, download: file }).click();
    setTimeout(() => URL.revokeObjectURL(url), 60_000);
  } catch (e) {
    $("#notes").prepend(h("div", { class: "note err", id: "export-error" }, T`The Excel file could not be made: ${e.message}`));
  } finally {
    S.exporting = false;
    $("#excel").disabled = !S.report?.data;
  }
}

// The PDF is the browser's own print of the report; style.css has its look. The title is the file name it suggests.
// Another page can be printed as well, from the browser's menu.
let title = "";
window.addEventListener("beforeprint", () => {
  if (!S.data) return;
  title = document.title;
  document.title = fileName();
  if (onReport()) return;
  if (onAdvice()) { S.print = true; render(); return; }
  const filters = [$("#search").value.trim() && T`matching “${$("#search").value.trim()}”`, hidesFree() && T("without free ones")].filter(Boolean);
  $("#print-head").replaceChildren(h("h1", {}, subsName()),
    h("p", {}, [$("#status").textContent, filters.length && !route().id ? T`Shown: ${filters.join(", ")}` : ""].filter(Boolean).join(" · ")));
  S.print = true;
  render();
});
window.addEventListener("afterprint", () => {
  if (title) document.title = title;
  title = "";
  if (S.print) { S.print = false; render(); }
});

// ---- events ---------------------------------------------------------------
$("#subs").addEventListener("toggle", () => { if ($("#subs").open) renderPicker(); });
document.addEventListener("click", (e) => { if (!e.target.closest("#subs")) $("#subs").open = false; });
$("#to-report").addEventListener("click", () => { location.hash = "report"; });
$("#to-advice").addEventListener("click", () => { location.hash = "advice"; });
$("#advice-back").addEventListener("click", () => { location.hash = ""; });
$("#report-back").addEventListener("click", () => { location.hash = ""; });
$("#refresh").addEventListener("click", () => load(true));
$("#excel").addEventListener("click", exportExcel);
$("#pdf").addEventListener("click", () => window.print());
$("#range").addEventListener("click", (e) => {
  const n = Number(e.target.dataset.months);
  if (!n) return;
  S.months = n; localStorage.setItem("bgm-months", n);
  render();
});
$("#search").addEventListener("input", () => S.data && render());
$("#paid").addEventListener("change", () => S.data && render());
const up = () => { const at = route(); location.hash = at.id ? kindHash(at.kind) : ""; };
$("#back").addEventListener("click", up);
window.addEventListener("hashchange", (e) => {
  const main = $(".main"), from = route(new URL(e.oldURL).hash), to = route();
  const place = (at, hash) => (at.kind ? at.kind + "\n" + at.id : hash);
  S.scroll[place(from, new URL(e.oldURL).hash)] = main.scrollTop;
  if (from.kind !== to.kind) { S.gone = false; $("#search").value = ""; }
  if (from.id !== to.id) S.open.clear();
  if (S.data) render();
  // Back in a list: the place it was left at. A page further in starts at its top.
  const back = !to.kind || (from.id && !to.id);
  main.scrollTop = back ? S.scroll[place(to, location.hash)] || 0 : 0;
});
document.addEventListener("keydown", (e) => { if (e.key === "Escape" && $("#subs").open) { $("#subs").open = false; $("#subs summary").focus(); return; }
  if (e.key === "Escape" && route().id && !e.target.closest?.("input, select")) up(); });
$("#subs summary").append(icon("chevron-right"));
if (![1, 3, 6].includes(S.months)) S.months = 6;
loadSubs();
