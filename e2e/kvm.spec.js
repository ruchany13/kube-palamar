const { test, expect } = require("./fixtures");

const name = "shop-test--api--Browser--Test";
const toast = (page, text) => expect(page.locator("#toasts")).toContainText(text);

async function openVault(page, vault) {
  await page.goto("/kvm/");
  await page.locator("#vault-list li", { hasText: vault }).click();
  await expect(page.locator("#vault-meta")).toContainText("secret ·");
}

test("create, read, delete, recover and purge a secret", async ({ page }) => {
  await openVault(page, "kv-demo-test-01");
  const modal = page.locator("#modal-root .modal");

  await page.locator("#btn-new").click();
  await modal.locator("select").first().selectOption("raw");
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

test("compare environments shows the missing secret", async ({ page }) => {
  await page.goto("/kvm/");
  await page.locator("#btn-compare").click();
  await expect(page.locator("#cmp-body")).toContainText("Stripe--ApiKey");
});

test("a production vault asks for its name", async ({ page }) => {
  await page.goto("/kvm/");
  await page.locator("#sub-select").selectOption({ label: "demo-prod" });
  await page.locator("#vault-list li", { hasText: "kv-demo-prod-01" }).click();
  await expect(page.locator("#prod-banner")).toBeVisible();
  await page.locator("#search").fill("Queue");
  await page.locator("#secret-table tbody tr").click();
  await page.locator("#drawer").getByRole("button", { name: "Disable" }).click();
  const modal = page.locator("#modal-root .modal");
  const ok = modal.locator(".actions button").last();
  await expect(ok).toBeDisabled();
  await modal.locator("input").fill("kv-demo-prod-01");
  await ok.click();
  await expect(page.locator("#secret-table tbody tr")).toContainText("disabled");
});

test("the naming settings change how names are read and built", async ({ page }) => {
  await openVault(page, "kv-demo-test-01");
  const chips = page.locator("#presets");
  await expect(chips).toContainText("Infra");
  const naming = page.locator("#set-naming");
  const save = page.locator("#settings-view").getByRole("button", { name: "Save" });

  await page.locator("#btn-settings").click();
  await expect(naming.locator(".naming-preview")).toContainText("shop-test--common--ConnectionStrings--Default");
  // A group that reads as an app's prefix is refused, with the reason.
  await naming.locator(".group-prefix").fill("shop-test");
  await expect(naming.locator(".naming-preview .err")).toContainText("could not be told apart");
  await naming.locator(".group-prefix").fill("platform");
  await naming.locator(".group-label").fill("Shared services");
  await naming.getByLabel(/^Template/).fill("{env}-{app}--{scope}--{key}");
  await expect(naming.locator(".naming-preview")).toContainText("test-shop--common--ConnectionStrings--Default");
  await naming.getByLabel(/^Template/).fill("");
  await naming.getByLabel(/^Regex/).fill("(?P<app>[a-z]+)-(?P<env>[a-z]+)--(?P<scope>common|api)--(?P<key>.+)");
  await naming.locator("> input").fill("shop-test--worker--Queue--Url");
  await expect(naming.locator(".naming-preview")).toContainText("non-standard");
  await save.click();
  await toast(page, "Settings saved.");

  // kvm reads the vault with the new settings: the worker's secrets no longer follow the convention.
  await page.locator("#btn-settings").click();
  await expect(chips).toContainText("Shared services");
  await chips.getByRole("button", { name: /Non-standard/ }).click();
  await expect(page.locator("#secret-table")).toContainText("shop-test--worker--Queue--Url");

  const modal = page.locator("#modal-root .modal");
  await page.locator("#btn-new").click();
  await modal.getByPlaceholder(/ConnectionStrings:DefaultConnection/).fill("Redis:Host");
  await modal.locator("select").nth(2).selectOption("api");
  await expect(modal.locator(".preview")).toHaveText("shop-test--api--Redis--Host");
  await expect(modal).toContainText("exists in the common scope");
  // A name that would not read back is refused before anything is written.
  await modal.locator("select").nth(2).selectOption("__manual");
  await modal.getByPlaceholder(/new scope/).fill("worker");
  await expect(modal).toContainText("would not be recognised");
  await modal.getByRole("button", { name: "Save" }).click();
  await toast(page, "would not be recognised");
  await modal.getByRole("button", { name: "Cancel" }).click();

  await page.locator("#btn-settings").click();
  await naming.getByLabel(/^Regex/).fill("");
  await naming.getByRole("button", { name: "Use the default" }).click();
  await save.click();
  await expect(save).toBeDisabled();
  await page.locator("#btn-settings").click();
  await expect(chips).toContainText("Infra");
});
