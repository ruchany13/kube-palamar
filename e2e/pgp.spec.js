const { test, expect } = require("./fixtures");

const toast = (page, text) => expect(page.locator("#toasts")).toContainText(text);
const modal = (page) => page.locator("#modal");
const button = (at, name) => at.getByRole("button", { name, exact: true });

async function connect(page, address, kind) {
  await page.goto("/pgp/");
  await button(page, "+ Connect a server").click();
  const form = page.locator("form.connect");
  await form.getByLabel("Address", { exact: false }).first().fill(address);
  await form.getByLabel("Admin user", { exact: false }).fill("pgadmin");
  await form.locator("input[type=password]").fill("demo");
  if (kind) await button(form, kind).click();
  await button(form, "Connect").click();
}

async function openServer(page, name) {
  await page.goto("/pgp/");
  await page.locator(".server", { hasText: name }).click();
  const password = page.locator(".server-panel input[type=password]");
  const ready = page.locator("#new-db");
  await expect(password.or(ready)).toBeVisible();
  if (await password.isVisible()) {
    await password.fill("demo");
    await button(page.locator(".server-panel"), "Connect").click();
  }
  await expect(ready).toBeVisible();
}

test("connect a test server, make a database, save its connection string and renew the password", async ({ page }) => {
  await connect(page, "pg-demo-new.example.internal", "Test");
  const table = page.locator("table.dbs tbody");
  await expect(table).toContainText("wiki");
  await expect(page.locator(".server-head .badge")).toHaveText("TEST");

  await page.locator("#new-db").fill("wiki");
  await expect(page.locator(".says")).toContainText("already a database called wiki");
  await expect(button(page, "Create")).toBeDisabled();
  await page.locator("#new-db").fill("Sipariş Servisi");
  await expect(page.locator(".says")).toContainText("siparis_servisi");
  await button(page, "Create").click();

  const login = page.locator("#login");
  await expect(login).toContainText("siparis_servisi is ready on pg-demo-new");
  await expect(page.locator("#login-value")).toHaveText(/^postgresql:\/\/siparis_servisi:[0-9a-f]{64}@pg-demo-new\.example\.internal:5432\/siparis_servisi\?sslmode=require$/);
  await button(login, "JDBC").click();
  await expect(page.locator("#login-value")).toHaveText(/^jdbc:postgresql:/);
  await button(login, ".NET (Npgsql)").click();
  await expect(page.locator("#login-value")).toHaveText(/^Host=/);
  const save = async () => {
    await button(login, "Save to Key Vault…").click();
    await login.locator("select").selectOption("kv-demo-test-01");
    await button(login, "Save").click();
  };
  await save();
  await toast(page, "Saved in kv-demo-test-01 as siparis-servisi-connection.");
  // Another text under the same name is not written without asking.
  await button(login, "URI").click();
  await save();
  await expect(modal(page)).toContainText("is already in kv-demo-test-01. Replace it?");
  await button(modal(page), "Cancel").click();
  await button(login, "Cancel").click();
  await button(login, "Done").click();
  await expect(login).toHaveCount(0);

  const row = table.locator("tr", { hasText: "siparis_servisi" });
  await button(row, "Renew the password").click();
  await button(modal(page), "Renew the password").click();
  await expect(login).toContainText("siparis_servisi has a new password");
  await button(login, "Separate fields").click();
  const password = await login.locator(".cred-fields code").last().textContent();
  await button(login, "Done").click();
  await button(modal(page), "Close").click(); // it was not copied

  await button(row, "Test the connection").click();
  await modal(page).locator("input").fill("not the password");
  await button(modal(page), "Test the connection").click();
  await expect(modal(page)).toContainText("did not accept the password");
  await modal(page).locator("input").fill(password);
  await button(modal(page), "Test the connection").click();
  await expect(modal(page)).toContainText("It works");
});

test("a server that is not marked counts as production", async ({ page }) => {
  await openServer(page, "pg-demo-prod");
  await page.locator("#new-db").fill("orders");
  await button(page, "Create").click();
  const go = button(modal(page), "Create");
  await modal(page).locator("input").fill("prod");
  await expect(go).toBeDisabled();
  await modal(page).locator("input").fill("PROD");
  await go.click();
  await expect(page.locator("#login-value")).toContainText("@pooler.demo-prod.example.internal:6432/orders");
});

test("protection is turned off by typing, shows a strip and comes back with one click", async ({ page }) => {
  await openServer(page, "pg-demo-prod");
  await button(page, "Turn it off…").click();
  await modal(page).locator("input").fill("OFF");
  await button(modal(page), "Turn off").click();
  const strip = page.locator("#unprotected");
  await expect(strip).toBeVisible();
  await page.reload();
  await expect(strip).toBeVisible();

  // Renewing asks even now.
  await openServer(page, "pg-demo-prod");
  await button(page.locator("table.dbs tr", { hasText: "invoices" }), "Renew the password").click();
  await expect(modal(page)).toContainText("Give invoices a new password?");
  await button(modal(page), "Cancel").click();

  await button(strip, "Turn protection on").click();
  await expect(strip).toBeHidden();
});

test("the service list is shown and hidden", async ({ page }) => {
  await page.goto("/pgp/");
  const tab = button(page.locator("header"), "Provision");
  await expect(page.locator(".server").first()).toBeVisible();
  await expect(tab).toBeHidden();
  await button(page, "Show the service list").click();
  await tab.click();
  await expect(page.locator("#view-databases")).toBeHidden();
  await expect(page.locator("#view-provision")).toContainText("payments");
  await button(page.locator("header"), "Databases").click();
  await button(page, "Hide the service list").click();
  await expect(tab).toBeHidden();
});
