const { test, expect } = require("./fixtures");

const name = "shop-test--api--Browser--Test";
const ALL = 39; // secrets in kv-demo-test-01
const toast = (page, text) => expect(page.locator("#toasts")).toContainText(text);
const ask = (page) => page.locator("#vault-ask");
const chip = (page, text) => page.locator("#presets .chip", { hasText: text });
const rows = (page) => page.locator("#secret-table tbody tr");
const modal = (page) => page.locator("#modal-root .modal");

async function openVault(page, vault) {
  await page.goto("/kvm/");
  await page.locator("#vault-list li", { hasText: vault }).click();
  await expect(page.locator("#vault-meta")).toContainText("secret ·");
}

/** Searches for a name that only one secret has, and opens it. */
async function openSecret(page, text) {
  await page.locator("#search").fill(text);
  await expect(rows(page)).toHaveCount(1);
  await rows(page).click();
}

async function openSettings(page) {
  await page.locator("#btn-settings").click();
  await expect(page.locator("#set-vaults")).toBeVisible();
}

async function saveSettings(page) {
  const save = page.locator("#settings-view").getByRole("button", { name: "Save" });
  await save.click();
  await expect(save).toBeDisabled();
  await page.locator("#btn-settings").click();
}

// These run first and in this order: nothing has been chosen on the new server.
test("a first visit works without any settings", async ({ page }) => {
  await openVault(page, "kv-demo-test-01");
  await expect(rows(page)).toHaveCount(ALL);
  await expect(page.locator("#btn-compare")).toBeHidden();
  await expect(page.locator("th.scope")).toBeHidden();
  await expect(chip(page, "mail")).toContainText("5");
  await openSecret(page, "mail-smtp-host");
  await page.locator("#drawer").getByRole("button", { name: "Show value" }).click();
  await expect(page.locator("#drawer .value-box")).toHaveText("smtp.example.internal");
});

test("a vault is production until it is marked as a test one", async ({ page }) => {
  await openVault(page, "kv-demo-test-01");
  await expect(ask(page)).toContainText("Until you save, it counts as production.");
  await expect(ask(page).getByRole("radio", { name: "Test" })).toBeChecked(); // from the vault's name
  await expect(page.locator("#vault-mark")).toHaveText("Prod");
  await ask(page).getByRole("button", { name: "Save" }).click();
  await expect(ask(page)).toBeHidden();
  await expect(page.locator("#vault-mark")).toHaveText("Test");
  await openVault(page, "kv-demo-test-01");
  await expect(ask(page)).toBeHidden();

  // The pill opens the question again.
  await page.locator("#vault-mark").click();
  await expect(ask(page).getByRole("radio", { name: "Test" })).toBeChecked();
  await ask(page).getByRole("button", { name: "Close" }).click();
  await expect(ask(page)).toBeHidden();

  // An environment that is production in palamar.yaml is not asked about.
  await page.locator("#sub-select").selectOption({ label: "demo-prod" });
  await page.locator("#vault-list li", { hasText: "kv-demo-prod-01" }).click();
  await expect(page.locator("#vault-mark")).toHaveText("Prod");
  await expect(ask(page)).toBeHidden();

  await openSettings(page);
  const row = (vault) => page.locator("#set-vaults .mark-row", { hasText: vault });
  await expect(row("kv-demo-test-01").getByRole("radio", { name: "Test" })).toBeChecked();
  await expect(row("kv-demo-prod-01")).toContainText("shop/prod is marked as production");
  await expect(row("kv-demo-prod-01").getByRole("radio", { name: "Prod" })).toBeChecked();
  await expect(row("kv-demo-stage-01")).toContainText("not chosen yet, counts as production");
});

test("the list works from the keyboard, with a ring around what has the focus", async ({ page }) => {
  await openVault(page, "kv-demo-test-01");
  await page.locator("#select-all").focus();
  await page.keyboard.press("Tab"); // the header that sorts by name
  await expect(page.locator("#secret-table th").nth(1)).toHaveCSS("outline-style", "solid");
  const first = await rows(page).first().innerText();
  await page.keyboard.press("Enter");
  await expect(rows(page).first()).not.toHaveText(first);
  await rows(page).first().focus();
  await page.keyboard.press("Tab"); // its checkbox
  await page.keyboard.press("Tab"); // the next row
  await expect(rows(page).nth(1)).toBeFocused();
  await expect(rows(page).nth(1)).toHaveCSS("outline-style", "solid");
  await page.keyboard.press("Enter");
  await expect(page.locator("#drawer h3")).toHaveText(await rows(page).nth(1).locator(".name").innerText());
});

test("create, read, delete, recover and purge a secret", async ({ page }) => {
  await openVault(page, "kv-demo-test-01");
  const modal = page.locator("#modal-root .modal");

  await page.locator("#btn-new").click();
  await modal.getByPlaceholder("full secret name").fill(name);
  await modal.locator("textarea:visible").fill("from the browser");
  await modal.getByRole("button", { name: "Save" }).click();
  await expect(modal.getByRole("heading")).toHaveText(`Create: ${name}`);
  await modal.getByRole("button", { name: "Save" }).click();

  await page.locator("#search").fill("Browser");
  const row = page.locator("#secret-table tbody tr");
  await expect(row).toHaveCount(1);
  await row.click();
  const drawer = page.locator("#drawer");
  await drawer.getByRole("button", { name: "Show value" }).click();
  await expect(drawer.locator(".value-box")).toHaveText("from the browser");

  const confirm = async (button) => {
    await modal.locator("input").fill(name);
    await modal.getByRole("button", { name: button }).click();
  };
  await drawer.getByRole("button", { name: "Delete" }).click();
  await confirm("Delete");
  await toast(page, `${name} deleted.`);

  const deleted = page.locator("#deleted-table tbody tr", { hasText: name });
  await page.getByRole("button", { name: "Deleted", exact: true }).click();
  await deleted.getByRole("button", { name: "Recover" }).click();
  await modal.getByRole("button", { name: "Recover" }).click();
  await toast(page, `${name} recovered.`);

  await page.getByRole("button", { name: "Secrets", exact: true }).click();
  await row.click();
  await drawer.getByRole("button", { name: "Delete" }).click();
  await confirm("Delete");
  await expect(row).toHaveCount(0);
  await page.getByRole("button", { name: "Deleted", exact: true }).click();
  await deleted.getByRole("button", { name: "Purge" }).click();
  await confirm("Purge");
  await toast(page, `${name} purged.`);
  await expect(deleted).toHaveCount(0);
});

test("a production vault asks for its name", async ({ page }) => {
  await page.goto("/kvm/");
  await page.locator("#sub-select").selectOption({ label: "demo-prod" });
  await page.locator("#vault-list li", { hasText: "kv-demo-prod-01" }).click();
  await expect(page.locator("#vault-mark")).toHaveText("Prod");
  await openSecret(page, "worker--Queue");
  await page.locator("#drawer").getByRole("button", { name: "Disable" }).click();
  const modal = page.locator("#modal-root .modal");
  const ok = modal.locator(".actions button").last();
  await expect(ok).toBeDisabled();
  await expect(modal.locator(".target")).toHaveText("kv-demo-prod-01Prod");
  await modal.locator("input").fill("kv-demo-prod-01");
  await ok.click();
  await expect(page.locator("#secret-table tbody tr")).toContainText("disabled");
});

test("the protection of production is turned off and on", async ({ page }) => {
  const bar = page.locator("#unprotected");
  await page.goto("/kvm/");
  await openSettings(page);
  await page.getByRole("button", { name: "Turn it off…" }).click();
  const off = modal(page).getByRole("button", { name: "Turn off" });
  await expect(off).toBeDisabled();
  await modal(page).locator("input").fill("OFF");
  await off.click();
  await expect(bar).toContainText("Production is not protected");
  await page.locator("#btn-settings").click();

  await page.locator("#sub-select").selectOption({ label: "demo-prod" });
  await page.locator("#vault-list li", { hasText: "kv-demo-prod-01" }).click();
  await expect(bar).toBeVisible();
  await openSecret(page, "worker--Queue");
  await page.locator("#drawer").getByRole("button", { name: /^(Enable|Disable)$/ }).click();
  await expect(modal(page)).toContainText("kv-demo-prod-01Prod");
  await expect(modal(page).locator("input")).toHaveCount(0);
  await modal(page).getByRole("button", { name: "Cancel" }).click();

  await page.reload();
  await bar.getByRole("button", { name: "Turn protection on" }).click();
  await expect(bar).toBeHidden();
});

test("deleting for good asks even without the protection", async ({ page }) => {
  const H = { "X-KVM": "1" }, v = "/kvm/api/vaults/kv-demo-stage-01"; // nobody marked it: production
  const put = (path, data, headers = {}) => page.request.put(path, { headers: { ...H, ...headers }, data });
  await put("/kvm/api/prod-confirmation", { on: false }, { "X-KVM-Confirm": "OFF" });
  await put(`${v}/secrets/purge-me`, { value: "x" });
  await page.request.delete(`${v}/secrets/purge-me`, { headers: H });
  await openVault(page, "kv-demo-stage-01");
  await page.getByRole("button", { name: "Deleted", exact: true }).click();
  await page.locator("#deleted-table tbody tr", { hasText: "purge-me" }).getByRole("button", { name: "Purge" }).click();
  const purge = modal(page).getByRole("button", { name: "Purge" });
  await expect(purge).toBeDisabled();
  await modal(page).locator("input").fill("kv-demo-stage-01");
  await purge.click();
  await toast(page, "purge-me purged.");
  await put("/kvm/api/prod-confirmation", { on: true });
});

test("filter buttons are found, named, hidden and turned off", async ({ page }) => {
  await openVault(page, "kv-demo-test-01");
  await chip(page, "mail").click();
  await expect(rows(page)).toHaveCount(5);
  await page.getByRole("button", { name: "Change the button mail" }).click();
  await modal(page).locator("input").fill("Mail server");
  await modal(page).getByRole("button", { name: "Save" }).click();
  await expect(chip(page, "Mail server")).toContainText("5");

  await page.getByRole("button", { name: "Change the button Mail server" }).click();
  await modal(page).getByRole("button", { name: "Hide this button" }).click();
  await expect(chip(page, "Mail")).toHaveCount(0);
  await expect(rows(page)).toHaveCount(ALL);

  // A search becomes a button of one's own.
  await page.locator("#search").fill("tls");
  await page.locator("#save-filter").click();
  await modal(page).locator("input").fill("Certificates");
  await modal(page).getByRole("button", { name: "Save" }).click();
  await expect(chip(page, "Certificates")).toHaveClass(/active/);
  await expect(rows(page)).toHaveCount(3);

  // All of them can go, and come back with what was saved.
  await page.getByRole("button", { name: "Hide filters" }).click();
  await expect(page.locator("#presets")).toBeHidden();
  await expect(rows(page)).toHaveCount(ALL);
  await openVault(page, "kv-demo-test-01");
  await expect(page.locator("#presets")).toBeHidden();
  await page.getByRole("button", { name: "Show filters" }).click();
  await expect(chip(page, "Certificates")).toBeVisible();

  await openSettings(page);
  const row = (i) => page.locator("#set-filters .filter-row").nth(i);
  await expect(row(0).locator(".filter-match")).toHaveValue("mail-"); // the hidden one; no * to type or see
  await row(1).getByTitle("Remove").click();
  await row(0).getByTitle("Remove").click();
  await page.getByRole("button", { name: "Add filter" }).click();
  await row(0).locator(".filter-match").fill("rep");
  await saveSettings(page);
  await expect(chip(page, "rep")).toContainText("1");
  await openSettings(page);
  await row(0).getByTitle("Remove").click();
  await saveSettings(page);
  await expect(chip(page, "Certificates")).toHaveCount(0);
  await expect(chip(page, "mail")).toBeVisible();
});

test("Kubernetes is asked only with the button", async ({ page }) => {
  const calls = [];
  page.on("request", (r) => { if (r.url().includes("externalsecrets")) calls.push(r.url()); });
  await openVault(page, "kv-demo-test-01");
  const drawer = page.locator("#drawer");
  await openSecret(page, "Stripe");
  await drawer.getByRole("button", { name: "New version" }).click();
  await modal(page).locator("textarea").fill("new value");
  await modal(page).getByRole("button", { name: "Save" }).click();
  await modal(page).getByRole("button", { name: "Save" }).click();
  await expect(drawer).toContainText("Kubernetes takes the new value over at its next sync");
  expect(calls).toEqual([]);
  await drawer.getByRole("button", { name: "Find in cluster" }).last().click();
  await expect(drawer).toContainText("demo-test/shop-test/shop-api");
  await expect(drawer).toContainText("Kubernetes secret: shop-api-secrets"); // read from the ExternalSecret

  await openSettings(page);
  await page.getByLabel("Show Find in cluster").uncheck();
  await saveSettings(page);
  await rows(page).click();
  await expect(drawer).toContainText("Content-Type");
  await expect(drawer.getByRole("button", { name: "Find in cluster" })).toHaveCount(0);
  await openSettings(page);
  await page.getByLabel("Show Find in cluster").check();
  await saveSettings(page);
});

test("which cluster reads which vault is found with a button and written with Save", async ({ page }) => {
  const calls = [];
  page.on("request", (r) => { if (r.url().endsWith("/api/clusters")) calls.push(r.url()); });
  const file = async () => (await (await page.request.get("/kvm/api/settings", { headers: { "X-KVM": "1" } })).json()).config.kube_contexts;
  await openVault(page, "kv-demo-test-01");
  await openSettings(page);
  const box = page.locator("#set-kubernetes"), row = (vault) => box.locator(".mark-row", { hasText: vault });
  await expect(row("kv-demo-test-01")).toContainText("demo-test"); // from the file, without a search
  await expect(row("kv-demo-shared-01")).toHaveCount(0);
  expect(calls).toEqual([]);

  const before = await file();
  await box.getByRole("button", { name: "Find clusters" }).click();
  await expect(box).toContainText("Could not be reached: demo-dr");
  await expect(row("kv-demo-locked-01").locator("select")).toHaveValue("demo-prod"); // the only one
  await expect(row("kv-demo-shared-01").locator("select")).toHaveValue(""); // two: the user chooses
  expect(await file()).toEqual(before);
  await row("kv-demo-shared-01").locator("select").selectOption("demo-prod");
  await saveSettings(page);
  expect(await file()).toEqual({ ...before, "kv-demo-locked-01": "demo-prod", "kv-demo-shared-01": "demo-prod" });
  await expect(row("kv-demo-shared-01")).toContainText("demo-prod");
});

test("apps and environments are a view that can be turned on", async ({ page }) => {
  await openVault(page, "kv-demo-test-01");
  await openSettings(page);
  await page.getByLabel("Show apps and environments").check();
  await expect(page.locator("#set-layout .app-in").first()).toHaveValue("shop");
  await saveSettings(page);
  await expect(chip(page, "mail")).toBeVisible(); // names outside the layout keep their buttons
  await chip(page, "shop-test").click();
  await expect(page.locator("th.scope")).toBeVisible();

  // The last button has what is behind no other, also the names of a button that was hidden. No secret is counted twice.
  const last = page.locator("#presets .chip").last();
  const counts = async () => (await page.locator("#presets .chip .n").allTextContents()).map(Number);
  const left = (await counts()).at(-1);
  await last.click();
  await expect(last).toContainText("Not in a filter");
  await expect(rows(page)).toHaveCount(left);
  expect((await counts()).slice(1).reduce((a, b) => a + b)).toBe(ALL);
  // A name outside the layout is no mistake: nothing in its row or its panel warns about it.
  const odd = rows(page).filter({ hasText: "manual-note" });
  await expect(odd.locator("td.scope")).toBeEmpty();
  await odd.click();
  await expect(page.locator("#drawer")).toContainText("Content-Type");
  await expect(page.locator("#drawer .note")).toHaveCount(0);
  await page.getByRole("button", { name: "Change the button mail" }).click();
  await modal(page).getByRole("button", { name: "Hide this button" }).click();
  await expect(last).toContainText(String(left + 5));
  await expect(rows(page)).toHaveCount(left + 5);
  await page.request.put("/kvm/api/filters", { headers: { "X-KVM": "1" }, data: { remove: "mail-*" } });
  await openVault(page, "kv-demo-test-01");
  await chip(page, "shop-test").click();

  // The form builds the name from its parts, for several environments; the full name is one click away.
  await page.locator("#btn-new").click();
  await modal(page).getByPlaceholder("DATABASE-URL").fill("Redis:Host");
  await modal(page).locator("select").nth(1).selectOption("api");
  await expect(modal(page).locator(".preview")).toHaveText("shop-test--api--Redis--Host");
  await expect(modal(page).locator(".env-option")).toHaveCount(3);
  await modal(page).locator("select").nth(1).selectOption("__manual");
  await modal(page).getByPlaceholder(/new scope/).fill("Api_v2");
  await modal(page).getByRole("button", { name: "Save" }).click();
  await toast(page, "does not fit the naming template");
  await modal(page).getByRole("button", { name: "Outside environments and scopes" }).click();
  await expect(modal(page).getByPlaceholder("full secret name")).toBeVisible();
  await modal(page).getByRole("button", { name: "Cancel" }).click();

  // The buttons can be hidden here too, and the list stays.
  await page.getByRole("button", { name: "Hide filters" }).click();
  await expect(rows(page)).toHaveCount(ALL);
  await page.getByRole("button", { name: "Show filters" }).click();

  await page.locator("#btn-compare").click();
  await expect(page.locator("#cmp-body")).toContainText("Stripe--ApiKey");

  await openSettings(page);
  await page.getByLabel("Show apps and environments").uncheck();
  await expect(page.locator("#set-layout .app-in")).toHaveCount(0);
  await saveSettings(page);
  await expect(page.locator("#btn-compare")).toBeHidden();
});

test("the user shows with one name how the names are built", async ({ page }) => {
  await openVault(page, "kv-demo-test-01");
  await openSettings(page);
  await page.getByLabel("Show apps and environments").check();
  await saveSettings(page);
  await openSettings(page);
  const shop = page.locator("#set-layout .set-card", { hasText: "shop-test--service--Key" });
  await expect(shop.locator("summary")).toContainText("test · stage · prod");
  await expect(shop.locator(".app-in")).toBeHidden(); // a row until it is opened, with the keyboard too
  await shop.locator("summary").press("Enter");
  await shop.getByRole("button", { name: "Change…" }).click();
  // kvm picked a real name and knows its parts; there is no template to read or write.
  const piece = (text) => modal(page).getByRole("combobox", { name: text, exact: true });
  await expect(piece("shop")).toHaveValue("app");
  await expect(piece("test")).toHaveValue("env");
  await expect(piece("api")).toHaveValue("scope");
  // The next choice comes before the answer to this one; both count.
  await page.route("**/api/layout", async (route) => { await new Promise((r) => setTimeout(r, 300)); await route.continue(); });
  await modal(page).getByLabel("Every app that has no names of its own").check();
  await expect(modal(page)).toContainText("App: shop · Environment: test · Service: api");
  await expect(modal(page)).not.toContainText("{");

  // A choice that is not clear says why, and cannot be saved.
  await piece("test").selectOption("join");
  await expect(modal(page).locator(".joined")).toHaveCount(2); // the answer is here; the end of the key was one before
  await expect(modal(page).getByRole("button", { name: "Save" })).toBeEnabled(); // shop-test is then the app
  await expect(modal(page).getByLabel("Every app that has no names of its own")).toBeChecked();
  await piece("api").selectOption("app");
  await expect(modal(page)).toContainText("Two parts have the same meaning");
  await expect(modal(page).getByRole("button", { name: "Save" })).toBeDisabled();

  // An example of one's own.
  await modal(page).getByLabel("Example name").fill("shop-test-DbName");
  await expect(piece("DbName")).toHaveValue("key");
  await modal(page).getByLabel("Example name").fill("shop-test--worker--Queue--Url");
  await expect(piece("worker")).toHaveValue("scope");
  await modal(page).getByRole("button", { name: "Save" }).click();
  await toast(page, "kvm now sorts your secrets by app and environment");
  await expect(chip(page, "shop-test")).toContainText("6");
  await expect(page.locator("#btn-compare")).toBeVisible();

  await openSettings(page);
  await page.getByLabel("Show apps and environments").uncheck();
  await saveSettings(page);
});

test("every app can have names of its own", async ({ page }) => {
  await openVault(page, "kv-demo-test-01");
  await openSettings(page);
  await page.getByLabel("Show apps and environments").check();
  await saveSettings(page);
  // storefront-test-web-NEXT-PUBLIC-API-URL, blog--web--CDN-URL and crm-api-SMTP-HOST, next to shop's usual names.
  for (const [button, n] of [["shop-test", 6], ["storefront-test", 8], ["blog", 6], ["crm", 6]]) await expect(chip(page, button)).toContainText(String(n));
  await chip(page, "storefront-test").click();
  await expect(rows(page).first()).toContainText("api");

  await page.locator("#btn-new").click();
  await modal(page).locator("select").first().selectOption({ label: "crm" });
  await modal(page).locator("select").nth(1).selectOption("api");
  await modal(page).getByPlaceholder("DATABASE-URL").fill("API-VERSION");
  await expect(modal(page).locator(".preview")).toHaveText("crm-api-API-VERSION");
  await modal(page).getByRole("button", { name: "Cancel" }).click();

  // A new app: kvm finds its names, asks how they are built, and makes its button.
  await expect(chip(page, "platform")).toHaveCount(0);
  await openSettings(page);
  await page.getByRole("button", { name: "Add app" }).click();
  const card = page.locator("#set-layout .set-card").last();
  await card.locator(".app-in").fill("platform");
  await expect(card.locator(".vault-in").first()).toHaveValue("kv-demo-test-01"); // as the other apps have it
  await card.getByTitle("Remove environment").last().click();
  await page.locator("#settings-view").getByRole("button", { name: "Save" }).click();
  await expect(modal(page)).toContainText("How are the secret names of platform built?");
  await expect(modal(page).getByLabel("Only platform")).toBeChecked();
  await expect(modal(page)).toContainText("App: platform · Environment: test · Service: loki · Key: bucket");
  await modal(page).getByRole("button", { name: "Save" }).click();
  await expect(chip(page, "platform")).toContainText("2");
  await expect(chip(page, "shop-test")).toContainText("6"); // the others are read as before

  await openSettings(page);
  const row = (app) => page.locator("#set-layout .set-card").filter({ has: page.locator("summary b", { hasText: new RegExp(`^${app}$`) }) });
  await expect(row("platform").locator("summary")).toContainText("platform--service--Key");
  // What is typed stays when the row is closed.
  await row("crm").locator("summary").click();
  await row("crm").locator(".vault-in").first().fill("no vault!");
  await row("crm").locator("summary").click();
  await expect(row("crm").locator(".vault-in").first()).toBeHidden();
  await expect(row("crm").locator(".vault-in").first()).toHaveValue("no vault!");
  await page.locator("#settings-view").getByRole("button", { name: "Close", exact: true }).click();
  await expect(modal(page).locator(".actions .btn")).toHaveText(["Keep editing", "Discard changes"]);
  await modal(page).getByRole("button", { name: "Keep editing" }).click();
  await page.locator("#settings-view").getByRole("button", { name: "Discard changes" }).click();
  await page.getByLabel("Show apps and environments").uncheck();
  await saveSettings(page);
});

test("the production mark of palamar.yaml is changed here, and asks when pgp goes by it too", async ({ page }) => {
  const url = "/_palamar/api/settings", headers = { "X-Palamar": "1" };
  const read = async () => (await page.request.get(url, { headers })).json();
  const write = async (config) => expect((await page.request.put(url, { headers, data: { sha: (await read()).sha, config } })).ok()).toBe(true);
  const before = (await read()).config;
  const config = structuredClone(before);
  config.products.find((p) => p.name === "shop").environments.find((e) => e.name === "prod").postgres = "demo";
  config.pgp.servers = [{ name: "demo", admin_host: "pg.example.internal", app_host: "pg.example.internal", app_port: 5432 }];
  await write(config);
  const flags = async () => (await read()).config.products.flatMap((p) => p.environments).filter((e) => e.vault === "kv-demo-prod-01").map((e) => e.prod);
  const open = async () => {
    await page.goto("/kvm/");
    await page.locator("#sub-select").selectOption({ label: "demo-prod" });
    await page.locator("#vault-list li", { hasText: "kv-demo-prod-01" }).click();
    await expect(page.locator("#vault-meta")).toContainText("secret ·");
  };

  await open();
  await page.locator("#vault-mark").click();
  await expect(ask(page)).toContainText("shop/prod is marked as production.");
  await ask(page).getByText("Test", { exact: true }).click();
  await ask(page).getByRole("button", { name: "Save" }).click();
  await expect(modal(page)).toContainText("pgp uses this mark too: shop/prod.");
  const ok = modal(page).getByRole("button", { name: "Mark as test" });
  await expect(ok).toBeDisabled();
  await modal(page).getByRole("button", { name: "Cancel" }).click();
  expect(await flags()).toEqual([true, true, true, true]);

  // On the Settings page it is asked when Test is picked, and written with Save.
  await openSettings(page);
  const row = page.locator("#set-vaults .mark-row", { hasText: "kv-demo-prod-01" });
  await row.getByText("Test", { exact: true }).click();
  await modal(page).getByRole("button", { name: "Cancel" }).click();
  await expect(row.getByRole("radio", { name: "Prod" })).toBeChecked();
  await row.getByText("Test", { exact: true }).click();
  await modal(page).getByRole("textbox").fill("kv-demo-prod-01");
  await ok.click();
  await expect(row.getByRole("radio", { name: "Test" })).toBeChecked();
  expect(await flags()).toEqual([true, true, true, true]);
  await saveSettings(page);
  expect(await flags()).toEqual([false, false, false, false]);
  await open();
  await expect(page.locator("#vault-mark")).toHaveText("Test");

  // Choosing Prod again is a complete undo.
  await page.locator("#vault-mark").click();
  await ask(page).getByText("Prod", { exact: true }).click();
  await ask(page).getByRole("button", { name: "Save" }).click();
  await expect(page.locator("#vault-mark")).toHaveText("Prod");
  expect(await flags()).toEqual([true, true, true, true]);
  await write(before);
});
