"use strict";
// The Databases page: connect to a server, see its databases, make one, copy the connection string. It uses the
// helpers of app.js, which is loaded after it.

const D = {
  state: null,   // GET /api/servers
  server: null,  // the picked server's name
  list: null,    // its databases, once connected
  loading: null, // the server being read
  error: "",     // why the picked server could not be opened
  adding: false, q: "", name: "",
  login: null,   // the login pgp has just made: shown once
  vaults: null,
};
const FORMATS = [["uri", "URI"], ["npgsql", ".NET (Npgsql)"], ["jdbc", "JDBC"], ["fields", T("Separate fields")]];

const picked = () => D.state?.servers.find((s) => s.name === D.server);
const asksPROD = (s) => D.state.protected && s.prod;
const at = (s) => `${s.host}:${s.port}`;
const serverPath = (s, rest = "") => `/api/servers/${encodeURIComponent(s.name)}${rest}`;
const row = (...kids) => h("div", { class: "row" }, ...kids);
const buttons = (...kids) => row(h("div", { class: "spacer" }), ...kids);
const field = (label, input, help) => h("label", { class: "fld" }, h("span", {}, label), input, help ? h("span", { class: "muted small" }, help) : null);
const prodBadge = (s) => h("span", { class: "badge " + (s.prod ? "is-prod" : "is-test") }, s.prod ? "PROD" : "TEST");

// A pair of buttons where one or none is pressed.
function choice(options, value, pick, label) {
  return h("div", { class: "seg", role: "group", "aria-label": label }, options.map(([v, text, cls]) =>
    h("button", { type: "button", class: (v === value ? "active " : "") + (cls || ""), "aria-pressed": String(v === value), onclick: () => pick(v) }, text)));
}

async function loadEasy() {
  D.state = await api("/api/servers");
  if (!picked()) { D.server = D.state.servers[0]?.name || null; D.list = null; D.error = ""; }
}

// openDatabases shows the page and reads the picked server when pgp already has its password.
function openDatabases() {
  const s = picked();
  if (s && !D.list && !D.loading && s.password === "open") readServer(); else renderDatabases();
}

function pickServer(name) {
  D.server = name; D.list = null; D.error = ""; D.q = ""; D.name = ""; D.adding = false;
  const s = picked();
  if (["open", "saved", "env", "vault"].includes(s.password)) readServer(); else renderDatabases();
}

async function readServer() {
  const s = picked();
  D.loading = s.name; D.error = "";
  renderDatabases();
  let list = null, error = "";
  try { const out = await api(serverPath(s, "/databases")); list = out.list; D.state = out.state; }
  catch (e) { error = e.message; await loadEasy().catch(() => {}); }
  if (D.server !== s.name) return; // another one was picked meanwhile
  D.loading = null; D.list = list; D.error = error;
  renderDatabases();
}

function entered(out) {
  D.state = out.state; D.list = out.list; D.server = out.list.server; D.adding = false; D.error = "";
  if (out.not_saved) toast(T`Connected, but the password was not saved: ${M(out.not_saved)}`, true);
  api("/api/saved").then((s) => { S.saved = s; }, () => {});
  renderDatabases();
  renderNav();
}

// ---- the page -----------------------------------------------------------------
function renderDatabases() {
  if (!D.state) return;
  renderProtection();
  const { servers, error, file } = D.state;
  const box = $("view-databases");
  const broken = error ? h("div", { class: "note err" }, T`pgp cannot read ${file}, so every server counts as production and nothing can be saved. Fix the file, then reload the page.`, h("pre", { class: "small" }, error)) : null;
  if (!servers.length || D.adding) {
    fill(box, broken, loginCard(), connectCard(), footer());
    $("c-address")?.focus();
    return;
  }
  fill(box, broken, loginCard(), h("div", { class: "db-layout" },
    h("nav", { class: "server-list", "aria-label": T("PostgreSQL servers") },
      servers.map((s) => h("button", { class: "server" + (s.name === D.server ? " active" : ""), "aria-current": s.name === D.server ? "true" : null, onclick: () => pickServer(s.name) },
        h("span", { class: "server-name" }, s.name), prodBadge(s), h("span", { class: "muted small mono server-host" }, at(s)))),
      h("button", { class: "btn", onclick: () => { D.adding = true; renderDatabases(); } }, T("+ Connect a server"))),
    h("section", { class: "server-panel" }, serverPanel(picked()))), footer());
}

function footer() {
  const on = D.state.service_list;
  return h("footer", { class: "db-footer muted small" },
    D.state.protected && D.state.servers.length ? h("div", { class: "row" }, h("span", {}, T("Changes on production servers ask you to type PROD.")),
      h("button", { class: "btn ghost sm link", disabled: !!D.state.error, onclick: turnProtectionOff }, T("Turn it off…"))) : null,
    h("div", { class: "row" }, h("span", {}, on ? T("The service list is on: Status, Provision and Runs work on the products and services in Settings.")
      : T("Do you keep many services with the same database in test and production? The service list sets them up together.")),
      h("button", { class: "btn ghost sm link", disabled: !!D.state.error, onclick: () => setServiceList(!on) }, on ? T("Hide the service list") : T("Show the service list"))));
}

async function setServiceList(on) {
  try {
    D.state = await api("/api/service-list", { method: "PUT", body: { on } });
    renderNav(); renderDatabases();
    if (on) toast(T("Status, Provision and Runs are at the top now."));
  } catch (e) { toast(e.message, true); }
}

// ---- connecting ------------------------------------------------------------------
function rememberBox() {
  if (!S.saved) return { el: null, on: () => false };
  const input = h("input", { type: "checkbox" });
  return { el: h("label", { class: "check" }, input, T("Remember the password on this computer")), on: () => input.checked };
}

// submitter runs send once at a time and shows its error under the form.
function submitter(button, busyText, send) {
  const text = button.textContent, msg = h("div", { class: "form-error", role: "alert" });
  const go = async (ev) => {
    ev?.preventDefault();
    if (button.disabled) return;
    button.disabled = true; button.textContent = busyText; msg.textContent = "";
    try { await send(); } catch (e) { msg.textContent = e.message; }
    button.disabled = false; button.textContent = text;
  };
  return { go, msg };
}

async function unlockedFor(remember) {
  return !remember || S.saved.store !== "file" || ensureUnlocked({ remember: true });
}

function connectCard() {
  const first = !D.state.servers.length;
  let prod = null;
  const address = h("input", { type: "text", id: "c-address", placeholder: "pg-test.example.com:5432", autocomplete: "off", spellcheck: "false" });
  const user = h("input", { type: "text", placeholder: "postgres", autocomplete: "off", spellcheck: "false" });
  const pw = h("input", { type: "password", autocomplete: "off" });
  const app = h("input", { type: "text", placeholder: "pooler.example.com:6432", autocomplete: "off", spellcheck: "false" });
  const remember = rememberBox();
  const kind = h("div", {});
  const renderKind = () => fill(kind, choice([[false, T("Test"), "test"], [true, T("Production"), "prod"]], prod, (v) => { prod = v; renderKind(); }, T("What is this server for?")),
    h("div", { class: "muted small" }, prod === null ? T("If you do not choose, it counts as production.") : prod ? T("pgp asks you to type PROD before it changes anything here.") : T("pgp changes things here without asking you to type PROD.")));
  renderKind();
  const go = h("button", { class: "btn primary", type: "submit" }, T("Connect"));
  const form = submitter(go, T("Connecting…"), async () => {
    if (!address.value.trim()) throw new Error(T("Write the server's address."));
    if (!user.value.trim()) throw new Error(T("Write the admin user's name."));
    if (!pw.value) throw new Error(T("Type the admin password."));
    if (!(await unlockedFor(remember.on()))) return;
    entered(await api("/api/servers", { body: { address: address.value, user: user.value, password: pw.value, prod, remember: remember.on(), app_address: app.value } }));
  });
  return h("form", { class: "card connect", onsubmit: form.go },
    h("h2", {}, first ? T("Connect to your PostgreSQL server") : T("Connect another server")),
    first ? h("p", { class: "muted" }, T("pgp shows the databases on it and makes new ones for your services. Connecting changes nothing on the server.")) : null,
    field(T("Address"), address, T("The port can be left out when it is 5432.")),
    field(T("Admin user"), user, T("A user that may create databases and users.")),
    field(T("Password"), pw), remember.el,
    h("div", { class: "fld" }, h("span", {}, T("What is this server for?")), kind),
    h("details", {}, h("summary", {}, T("Apps connect through another address")), field(T("Address for apps"), app, T("Fill this in when your apps use a connection pooler. pgp itself always connects to the address above."))),
    form.msg, buttons(first ? null : h("button", { class: "btn", type: "button", onclick: () => { D.adding = false; renderDatabases(); } }, T("Cancel")), go));
}

function passwordCard(s) {
  const pw = h("input", { type: "password", autocomplete: "off", "aria-label": T("Password") });
  const remember = rememberBox();
  const go = h("button", { class: "btn primary", type: "submit" }, T("Connect"));
  const form = submitter(go, T("Connecting…"), async () => {
    if (!pw.value) throw new Error(T("Type the admin password."));
    if (!(await unlockedFor(remember.on()))) return;
    entered(await api(serverPath(s, "/connect"), { body: { password: pw.value, remember: remember.on() } }));
  });
  setTimeout(() => pw.isConnected && pw.focus(), 0);
  return h("form", { class: "card", onsubmit: form.go },
    D.error ? h("div", { class: "note err", role: "alert" }, D.error) : null,
    h("div", {}, T`Password of the admin user ${s.user}`),
    row(pw, go, D.error && s.password && s.password !== "locked" ? h("button", { class: "btn", type: "button", onclick: readServer }, T("Try again")) : null),
    remember.el, form.msg,
    s.password === "locked" ? row(h("span", { class: "muted small" }, T("The password is saved on this computer, but locked.")),
      h("button", { class: "btn sm", type: "button", onclick: async () => { if (await unlockSaved()) readServer(); } }, T("Unlock"))) : null,
    h("p", { class: "muted small" }, T("pgp keeps it in memory only and forgets it after 15 minutes without use.")));
}

// ---- one server --------------------------------------------------------------------
function serverPanel(s) {
  const head = h("div", { class: "server-head" },
    h("div", {}, h("h2", {}, s.name, " ", prodBadge(s)), h("div", { class: "muted small mono" }, at(s), D.list ? ` · PostgreSQL ${D.list.version}` : ""),
      s.pooler ? h("div", { class: "muted small" }, T`Apps connect through ${`${s.app_host}:${s.app_port}`}`) : null),
    h("div", { class: "spacer" }),
    row(h("button", { class: "btn sm", onclick: () => editServer(s) }, T("Edit")),
      s.password === "open" ? h("button", { class: "btn sm", title: T("Forget the password now"), onclick: () => disconnect(s) }, T("Disconnect")) : null));
  const ask = s.mark === "new" && !D.state.error ? h("div", { class: "note ask" }, h("span", {}, T("Is this a test server? Until you choose, it counts as production.")),
    row(h("button", { class: "btn sm", onclick: () => setMark(s, false) }, T("It is for testing")), h("button", { class: "btn sm", onclick: () => setMark(s, true) }, T("It is production")))) : null;
  if (D.loading === s.name) return [head, h("div", { class: "placeholder" }, T("Connecting…"))];
  if (!D.list) return [head, ask, passwordCard(s)];
  return [head, ask, newDatabaseCard(s), databaseTable(s)];
}

async function setMark(s, prod) {
  try { D.state = await api(serverPath(s), { method: "PUT", body: { prod } }); renderDatabases(); loadInventory(); return true; }
  catch (e) { toast(e.message, true); return false; }
}

async function disconnect(s) {
  try { D.state = await api(serverPath(s, "/disconnect"), { body: {} }); D.list = null; D.error = ""; renderDatabases(); }
  catch (e) { toast(e.message, true); }
}

function editServer(s) {
  return modal((close) => {
    let prod = s.mark === "new" ? null : s.prod;
    const kind = h("div", {});
    const renderKind = () => fill(kind, choice([[false, T("Test"), "test"], [true, T("Production"), "prod"]], prod, (v) => { prod = v; renderKind(); }, T("What is this server for?")));
    renderKind();
    const app = h("input", { type: "text", value: s.pooler ? `${s.app_host}:${s.app_port}` : "", placeholder: at(s), autocomplete: "off", spellcheck: "false" });
    const go = h("button", { class: "btn primary", type: "submit" }, T("Save"));
    const form = submitter(go, T("Saving…"), async () => {
      const body = { app_address: app.value.trim() };
      if (s.mark !== "env" && prod !== null) body.prod = prod;
      D.state = await api(serverPath(s), { method: "PUT", body });
      close(true); renderDatabases(); loadInventory();
    });
    const remove = async () => {
      try { D.state = await api(serverPath(s), { method: "DELETE" }); close(true); D.server = null; await loadEasy(); openDatabases(); loadInventory(); }
      catch (e) { form.msg.textContent = e.message; }
    };
    return [h("form", { class: "modal-form", onsubmit: form.go }, h("h3", {}, s.name),
      h("div", { class: "fld" }, h("span", {}, T("What is this server for?")),
        s.mark === "env" ? h("div", {}, T`Production, because ${s.prod_envs.join(", ")} uses it.`) : kind),
      field(T("Address for apps"), app, T("It goes into the connection strings. Empty: the same address pgp uses.")),
      s.envs.length ? null : row(h("span", { class: "muted small" }, T("Taking it off the list changes nothing on the server.")), h("button", { class: "btn sm danger", type: "button", onclick: remove }, T("Take it off the list"))),
      form.msg, buttons(h("button", { class: "btn", type: "button", onclick: () => close(null) }, T("Cancel")), go))];
  });
}

// What people type becomes a name that needs no quotes in SQL: "Sipariş Servisi" -> siparis_servisi.
const dbNameOf = (text) => text.toLowerCase().replaceAll("ı", "i").normalize("NFD").replace(/[\u0300-\u036f]/g, "")
  .replace(/[^a-z0-9]+/g, "_").replace(/^[_0-9]+/, "").slice(0, 63).replace(/_+$/, "");

function newDatabaseCard(s) {
  const input = h("input", { type: "text", id: "new-db", value: D.name, placeholder: T("for example orders"), autocomplete: "off", spellcheck: "false" });
  const go = h("button", { class: "btn primary", type: "submit" }, T("Create"));
  const says = h("div", { class: "says", "aria-live": "polite" });
  const form = submitter(go, T("Creating…"), async () => {
    const name = dbNameOf(input.value);
    if (!name || blocked() || !(await leaveLogin())) return;
    let confirm;
    if (asksPROD(s)) {
      confirm = await typeWord({ title: T`Create ${name} on a production server?`, lines: [`${s.name} · ${at(s)}`], word: "PROD", button: T("Create") });
      if (!confirm) return;
    }
    const login = await api(serverPath(s, "/databases"), { body: { database: name }, confirm });
    D.name = "";
    showLogin({ ...login, made: true });
  });
  const blocked = () => D.list.databases.some((d) => d.name === dbNameOf(input.value));
  const update = () => {
    const name = dbNameOf(input.value);
    D.name = input.value; form.msg.textContent = "";
    go.disabled = !name || blocked();
    if (!name) fill(says, h("span", { class: "muted" }, T("Write a name to see what pgp will do.")));
    else if (blocked()) fill(says, T`There is already a database called ${name}. Choose another name.`);
    else fill(says, h("ul", {}, h("li", {}, T("A new database: "), h("b", { class: "mono" }, name)), h("li", {}, T("A new user with its own password: "), h("b", { class: "mono" }, name)),
      h("li", {}, T("Only this user and the server's administrators can open the database."))), h("div", { class: "muted" }, T("Nothing that is already on the server changes.")));
  };
  input.addEventListener("input", update);
  update();
  return h("form", { class: "card", onsubmit: form.go }, h("h3", {}, T("New database")), row(input, go), says, form.msg);
}

function databaseTable(s) {
  const all = D.list.databases;
  const body = h("tbody", {});
  const why = { nologin: T("This user cannot sign in."), admin: T("An administrator of the server.") };
  const draw = () => {
    const q = D.q.trim().toLowerCase();
    const shown = all.filter((d) => !q || d.name.toLowerCase().includes(q) || d.user.toLowerCase().includes(q));
    fill(body, shown.map((d) => h("tr", {}, h("td", { class: "name" }, d.name), h("td", { class: "name" }, d.user),
      h("td", { class: "acts" }, d.fixed === "nologin" ? h("span", { class: "muted small" }, why.nologin) : [
        h("button", { class: "btn sm", onclick: () => tryLogin(s, d) }, T("Test the connection")),
        d.fixed ? h("span", { class: "muted small" }, why[d.fixed]) : h("button", { class: "btn sm", onclick: () => renewPassword(s, d) }, T("Renew the password"))]))),
      shown.length ? null : h("tr", {}, h("td", { class: "muted", colspan: 3 }, all.length ? T("No database matches.") : T("There are no databases yet. Create the first one above."))));
  };
  draw();
  return h("div", {}, h("div", { class: "row list-head" }, h("h3", {}, T("Databases on this server")), h("span", { class: "muted small" }, all.length),
    h("div", { class: "spacer" }), all.length > 8 ? h("input", { type: "search", value: D.q, placeholder: T("Search"), "aria-label": T("Search"), oninput: (e) => { D.q = e.target.value; draw(); } }) : null),
    h("table", { class: "grid dbs" }, h("thead", {}, h("tr", {}, h("th", {}, T("Database")), h("th", {}, T("User")), h("th", {}))), body));
}

// ---- asking first -------------------------------------------------------------------
// typeWord returns the word once it was typed, or null.
function typeWord({ title, lines, word, button, notes = [] }) {
  return modal((close) => {
    const input = h("input", { type: "text", autocomplete: "off", spellcheck: "false", "aria-label": T`Type ${word}` });
    const go = h("button", { class: "btn danger", disabled: true, onclick: () => close(word) }, button);
    input.addEventListener("input", () => { go.disabled = input.value.trim() !== word; });
    input.addEventListener("keydown", (ev) => { if (ev.key === "Enter" && !go.disabled) go.click(); });
    setTimeout(() => input.focus(), 0);
    return [h("h3", {}, title), ...lines.map((l) => h("div", {}, l)), ...notes, h("div", {}, T`Type ${word} to confirm.`), input,
      buttons(h("button", { class: "btn", onclick: () => close(null) }, T("Cancel")), go)];
  }, "prod");
}

const askPlain = (title, lines, button, word) => modal((close) => [h("h3", {}, title), ...lines.map((l) => h("div", {}, l)),
  buttons(h("button", { class: "btn", onclick: () => close(null) }, T("Cancel")), h("button", { class: "btn danger", onclick: () => close(word) }, button))]);

async function renewPassword(s, d) {
  if (!(await leaveLogin())) return;
  const title = T`Give ${d.user} a new password?`;
  const lines = [T("The old password stops working at once. Apps that use it cannot connect until you give them the new one."),
    d.also.length ? T`The same user also owns: ${d.also.join(", ")}` : null,
    d.service ? T`This database is in the service list (${d.service}). If its connection string is in Key Vault, renew the password on the Provision page instead: that also updates Key Vault.` : null].filter(Boolean);
  const confirm = asksPROD(s) ? await typeWord({ title, lines, word: "PROD", button: T("Renew the password"), notes: [h("div", { class: "prod-banner" }, "PROD")] })
    : await askPlain(title, lines, T("Renew the password"), "RENEW");
  if (!confirm) return;
  try { showLogin(await api(serverPath(s, "/renew"), { body: { database: d.name, user: d.user }, confirm })); }
  catch (e) { toast(e.message, true); await loadEasy(); renderDatabases(); }
}

function tryLogin(s, d) {
  return modal((close) => {
    const pw = h("input", { type: "password", autocomplete: "off", "aria-label": T("Password") });
    const result = h("div", { role: "status" });
    const go = h("button", { class: "btn primary", type: "submit" }, T("Test the connection"));
    const form = submitter(go, T("Connecting…"), async () => {
      result.textContent = "";
      if (!pw.value) throw new Error(T("Type the password."));
      const out = await api(serverPath(s, "/try"), { body: { database: d.name, user: d.user, password: pw.value } });
      fill(result, h("div", { class: "note " + (out.ok ? "good" : "err") }, out.ok ? T`It works: ${d.user} can open ${d.name} at ${out.at}.` : M(out.error)));
    });
    setTimeout(() => pw.focus(), 0);
    return [h("form", { class: "modal-form", onsubmit: form.go }, h("h3", {}, T`Test the connection to ${d.name}`),
      h("div", { class: "muted" }, T`Type the password your app uses for ${d.user}. pgp signs in once and changes nothing.`), pw, form.msg, result,
      buttons(h("button", { class: "btn", type: "button", onclick: () => close(null) }, T("Close")), go))];
  });
}

// ---- the connection string, shown once --------------------------------------------------
async function showLogin(login) {
  D.login = { ...login, format: D.format || "uri", used: false, vault: null };
  readServer();
  $("view-databases").scrollTo({ top: 0 });
  if (!D.vaults || D.vaults.reason) {
    D.vaults = null;
    try { D.vaults = await api("/api/vaults"); } catch (e) { D.vaults = { vaults: [], reason: e.message }; }
    renderLogin();
  }
}

// leaveLogin asks before a password that was not copied is thrown away. A change that makes a new one calls it first.
async function leaveLogin() {
  const l = D.login;
  if (!l) return true;
  if (!l.used && !(await askPlain(T("Close without copying?"), [T`pgp does not keep the password of ${l.user}. You would have to renew it to get a new one.`], T("Close"), "yes"))) return false;
  api(`/api/logins/${l.id}`, { method: "DELETE" }).catch(() => {});
  D.login = null;
  $("login")?.remove();
  return true;
}

const loginCard = () => D.login ? h("section", { class: "card login", id: "login" }, loginBody()) : null;
function renderLogin() { if ($("login") && D.login) fill($("login"), loginBody()); }

function copyButton(value, label) {
  return h("button", { class: "btn sm", "aria-label": label || null, onclick: () => navigator.clipboard.writeText(value).then(
    () => { D.login.used = true; toast(T("Copied.")); }, () => toast(T("Copy failed."), true)) }, T("Copy"));
}

function loginBody() {
  const l = D.login;
  const fields = [[T("Host"), l.host], ["Port", String(l.port)], [T("Database"), l.database], [T("User"), l.user], [T("Password"), l.password]];
  return [
    h("h3", {}, l.made ? T`✓ ${l.database} is ready on ${l.server}` : T`✓ ${l.user} has a new password on ${l.server}`),
    l.warning ? h("div", { class: "note" }, M(l.warning)) : null,
    h("div", {}, T("Copy it now: it is shown only once and pgp does not keep it.")),
    choice(FORMATS, l.format, (v) => { l.format = D.format = v; renderLogin(); }, T("Format")),
    l.format === "fields" ? h("div", { class: "cred-fields" }, fields.map(([k, v]) => h("div", {}, h("span", { class: "muted" }, k), h("code", {}, v), copyButton(v, T`Copy: ${k}`))))
      : h("div", { class: "cred-one" }, h("code", { id: "login-value" }, l.formats[l.format]), copyButton(l.formats[l.format])),
    l.vault ? vaultForm(l) : null,
    row(l.vault ? null : h("button", { class: "btn sm", disabled: !D.vaults || !!D.vaults.reason, onclick: () => { l.vault = { vault: D.vaults.vaults.length === 1 ? D.vaults.vaults[0] : "", name: `${l.database.replace(/[^0-9A-Za-z]+/g, "-")}-connection` }; renderLogin(); } }, T("Save to Key Vault…")),
      !D.vaults ? h("span", { class: "muted small" }, T("Looking for your Key Vaults…")) : D.vaults.reason ? h("span", { class: "muted small" }, M(D.vaults.reason)) : null,
      h("div", { class: "spacer" }), h("button", { class: "btn", onclick: leaveLogin }, T("Done")))];
}

function vaultForm(l) {
  const v = l.vault;
  const name = h("input", { type: "text", value: v.name, spellcheck: "false", autocomplete: "off", oninput: (e) => { v.name = e.target.value.trim(); } });
  const vault = h("select", { onchange: (e) => { v.vault = e.target.value; } }, v.vault ? null : h("option", { value: "" }, T("choose…")),
    D.vaults.vaults.map((x) => h("option", { value: x, selected: x === v.vault ? "" : null }, x)));
  const go = h("button", { class: "btn primary", type: "submit" }, T("Save"));
  const form = submitter(go, T("Saving…"), async () => {
    const save = (confirm) => api(`/api/logins/${l.id}/vault`, { body: { vault: v.vault, name: v.name, format: l.format }, confirm });
    let out = await save();
    if (!out.saved) {
      const title = T`${v.name} is already in ${v.vault}. Replace it?`, lines = [T("Apps that read this secret get the new value. Key Vault keeps the old one as an earlier version.")];
      const s = D.state.servers.find((x) => x.name === l.server);
      const confirm = !s || asksPROD(s) ? await typeWord({ title, lines, word: "PROD", button: T("Replace") }) : await askPlain(title, lines, T("Replace"), "REPLACE");
      if (!confirm) return;
      out = await save(confirm);
    }
    toast(T`Saved in ${v.vault} as ${v.name}.`);
    l.used = true; l.vault = null;
    renderLogin();
  });
  return h("form", { class: "vault-form", onsubmit: form.go }, field("Key Vault", vault), field(T("Secret name"), name),
    h("div", { class: "muted small" }, l.format === "fields" ? T("Only the password is saved. To save a whole connection string, choose another format above.") : T("The text shown above is saved.")),
    form.msg, buttons(h("button", { class: "btn", type: "button", onclick: () => { l.vault = null; renderLogin(); } }, T("Cancel")), go));
}

window.addEventListener("beforeunload", (e) => { if (D.login && !D.login.used) e.preventDefault(); });

// ---- production protection ------------------------------------------------------------------
function renderProtection() {
  const box = $("unprotected");
  box.hidden = !D.state || D.state.protected;
  if (!box.hidden) fill(box, h("span", {}, h("strong", {}, T("⚠ Production is not protected.")), " ", T("pgp changes production servers without asking you to type PROD.")),
    h("button", { class: "btn sm", onclick: () => setProtection(true) }, T("Turn protection on")));
}

async function setProtection(on) {
  try {
    D.state = await api("/api/prod-confirmation", { method: "PUT", body: { on }, confirm: on ? undefined : "OFF" });
    toast(on ? T("Protection is on.") : T("Protection is off."));
  } catch (e) { toast(e.message, true); }
  renderProtection();
  if (S.view === "databases") renderDatabases();
}

async function turnProtectionOff() {
  if (await typeWord({ title: T("Stop asking before production changes?"), word: T("OFF"), button: T("Turn off"),
    lines: [T("pgp will then create databases on production servers, and run the service list there, without asking you to type PROD. It stays off until you turn it on again."),
      T("Renewing a password still asks. kvm and hfm are not affected.")] })) setProtection(false);
}
