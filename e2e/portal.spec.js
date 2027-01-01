const { test, expect } = require("./fixtures");

test("the portal lists the tools and the settings open", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator('a[href="/hfm/"]').first()).toBeVisible();
  await expect(page.locator('a[href="/kvm/"]').first()).toBeVisible();
  await expect(page.locator('a[href="/bgm/"]').first()).toBeVisible();
  await page.goto("/settings");
  await expect(page.getByRole("row", { name: /kv-demo-prod-01/ }).first()).toBeVisible();
});

test("the language is changed in the settings, for every tool", async ({ page }) => {
  await page.goto("/#settings");
  await expect(page.locator("#palamar-bar .lang")).toHaveCount(0);
  await page.getByRole("button", { name: "Türkçe" }).click();
  await expect(page.getByRole("heading", { name: "⚙ Ortak ayarlar" })).toBeVisible();
  await expect(page.locator("html")).toHaveAttribute("lang", "tr");

  await page.goto("/hfm/");
  await expect(page.getByRole("button", { name: "Cluster'ları yeniden tara" })).toBeVisible();
  await page.goto("/kvm/");
  await expect(page.locator("#btn-compare")).toHaveText("⇄ Ortamları karşılaştır");
  await page.goto("/bgm/");
  await expect(page.locator("#to-report")).toHaveText("Rapor");
  await page.locator("#subs summary").click();
  await page.locator("#subs").getByRole("button", { name: "demo-nonprod", exact: true }).click();
  await expect(page.locator("#tiles")).toContainText("€2.153", { timeout: 15_000 });
  await page.locator("#to-report").click();
  await expect(page.locator("#report-body")).toContainText("En büyük maliyetler", { timeout: 15_000 });

  await page.goto("/#settings");
  await page.getByRole("button", { name: "English" }).click();
  await expect(page.getByRole("heading", { name: "⚙ Shared settings" })).toBeVisible();
  await page.goto("/bgm/");
  await expect(page.locator("#to-report")).toHaveText("Report");
});

test("the settings lead to the list of environments in hfm", async ({ page }) => {
  await page.goto("/#settings");
  await page.getByRole("link", { name: "Open the list →" }).click();
  await expect(page.locator("#env-setup")).toBeVisible();
});
