const { test, expect } = require("./fixtures");

test("the portal lists the tools and the settings open", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator('a[href="/hfm/"]').first()).toBeVisible();
  await expect(page.locator('a[href="/kvm/"]').first()).toBeVisible();
  await expect(page.locator('a[href="/bgm/"]').first()).toBeVisible();
  await page.goto("/settings");
  await expect(page.getByRole("row", { name: /kv-demo-prod-01/ })).toBeVisible();
});
