const { test, expect } = require("./fixtures");

const rows = (page) => page.locator("#table tbody tr");
async function open(page, subscription) {
  await page.goto("/bgm/");
  await page.locator("#sub").selectOption({ label: subscription });
  await expect(page.locator("#status")).toContainText("Costs read", { timeout: 15_000 });
}

test("resources are grouped with their count and cost", async ({ page }) => {
  await open(page, "demo-nonprod");
  const pvc = rows(page).filter({ hasText: "PVC (disk)" });
  await expect(pvc.locator("td").nth(2)).toHaveText("4");
  await expect(pvc).toContainText("+1 not listed");
  await expect(rows(page).filter({ hasText: "Virtual network" }).locator("td").nth(2)).toHaveText("2");
  // 98 + 612 last month, 588 + 1834 in six months.
  const pg = rows(page).filter({ hasText: "PostgreSQL" }).locator("td");
  await expect(pg.nth(3)).toContainText("710");
  await expect(pg.nth(4)).toContainText(/2.422/);

  await page.getByRole("button", { name: "1 month" }).click();
  await expect(page.locator("#table thead th")).toHaveCount(6);
  await page.getByLabel("Only with a cost").check();
  await expect(rows(page).filter({ hasText: "Virtual network" })).toHaveCount(0);
});

test("PostgreSQL opens into servers with their usage", async ({ page }) => {
  await open(page, "demo-nonprod");
  await rows(page).getByRole("button", { name: "PostgreSQL" }).click();
  await expect(rows(page)).toHaveCount(2);
  await rows(page).filter({ hasText: "psql-demo-stage" }).click();
  const drawer = page.locator("#drawer");
  await expect(drawer).toContainText("Usage, last 30 days");
  await expect(drawer.locator("tr", { hasText: "CPU" })).toContainText("1.8%");
  await expect(drawer.locator("tr", { hasText: "Connections" })).toContainText("no data");
  await page.goBack();
  await expect(page.locator("#title")).toHaveText("What is there");
  await expect(drawer).toBeHidden();
});

test("PVCs show their claim, and a cluster what it is made of", async ({ page }) => {
  await open(page, "demo-nonprod");
  await rows(page).getByRole("button", { name: "PVC (disk)" }).click();
  await expect(rows(page).filter({ hasText: "data-old-search-0" })).toContainText("Released");
  await expect(rows(page).filter({ hasText: "reports" })).toContainText("shop-test");
  await expect(rows(page).filter({ hasText: "reports" })).toContainText("aks-demo-test");
  await page.getByRole("button", { name: "← All resources" }).click();
  await rows(page).getByRole("button", { name: "AKS" }).click();
  await rows(page).filter({ hasText: "aks-demo-test" }).click();
  await expect(page.locator("#drawer")).toContainText("aks-apps-1002-vmss");
});

test("without access to costs the resources are still listed", async ({ page }) => {
  await page.goto("/bgm/");
  await page.locator("#sub").selectOption({ label: "demo-no-cost-access" });
  await expect(page.locator("#notes")).toContainText("Cost Management Reader");
  await expect(rows(page).filter({ hasText: "Container registry" }).locator("td").nth(3)).toHaveText("—");
});
