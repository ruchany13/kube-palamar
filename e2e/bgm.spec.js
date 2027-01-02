const { test, expect } = require("./fixtures");

/** The last finished month as the page writes it, "Nov 2026". The demo's months move with the calendar. */
const lastMonth = () => {
  const now = new Date();
  return new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - 1, 15)).toLocaleDateString("en-US", { month: "short", year: "numeric", timeZone: "UTC" });
};
const rows = (page) => page.locator("#table tbody tr");
async function pick(page, subscription) {
  await page.goto("/bgm/");
  await page.locator("#subs summary").click();
  for (const box of await page.locator("#subs input:checked").all()) await box.uncheck(); // what was shown before
  await page.locator("#subs").getByLabel(subscription, { exact: true }).check();
  await page.getByRole("button", { name: "Show", exact: true }).click();
}
async function together(page) {
  await page.goto("/bgm/");
  await page.locator("#subs summary").click();
  await page.getByRole("button", { name: "All subscriptions" }).click();
  await expect(page.locator("#status")).toContainText("Costs read", { timeout: 15_000 });
}
async function open(page, subscription) {
  await pick(page, subscription);
  await expect(page.locator("#status")).toContainText("Costs read", { timeout: 15_000 });
}

test("resources are grouped with their count and cost", async ({ page }) => {
  await open(page, "demo-nonprod");
  const pvc = rows(page).filter({ hasText: "PVC (disk)" });
  await expect(pvc.locator("td").nth(1)).toHaveText("4");
  // What is gone is not mentioned at first sight; its cost is in the total.
  await expect(pvc).not.toContainText("deleted");
  await expect(rows(page).filter({ hasText: "Virtual machine" })).toHaveCount(1); // named in the row it is folded into
  await page.getByRole("button", { name: "No longer in Azure (1)" }).click();
  await expect(rows(page).getByRole("link", { name: "Virtual machine" })).toBeVisible();
  // 98 + 612 last month, 588 + 1834 in six months.
  const pg = rows(page).filter({ hasText: "PostgreSQL" }).locator("td");
  await expect(pg.nth(2)).toContainText("710");
  await expect(pg.nth(5)).toContainText(/2.422/);
  await expect(page.locator("#table thead th").nth(6)).toHaveText("6-month average");
  await expect(pg.nth(6)).toContainText("404");
  await page.getByRole("button", { name: "3 months" }).click();
  await expect(page.locator("#table thead th").nth(6)).toHaveText("3-month average");
  await expect(pg.nth(6)).toContainText("709"); // (708 + 710 + 710) / 3

  await page.getByRole("button", { name: "1 month" }).click();
  await expect(page.locator("#table thead th")).toHaveCount(6);
});

test("what is free is hidden until it is asked for", async ({ page }) => {
  await open(page, "demo-nonprod");
  const hide = page.getByLabel("Hide free ones"), network = rows(page).filter({ hasText: "Virtual network" });
  await expect(hide).toBeChecked();
  await expect(network).toHaveCount(0);
  await page.locator("#search").fill("virtual net");
  await expect(network).toHaveCount(1);
  await page.locator("#search").fill("");
  await expect(network).toHaveCount(0);
  await hide.uncheck();
  await expect(network.locator("td").nth(1)).toHaveText("2");
  await network.getByRole("link").click();
  await hide.check();
  await expect(rows(page)).toHaveCount(2); // a kind that is free as a whole still shows what is in it
});

test("PostgreSQL opens into servers with their usage", async ({ page }) => {
  await open(page, "demo-nonprod");
  await rows(page).getByRole("link", { name: "PostgreSQL" }).click();
  await expect(rows(page)).toHaveCount(2);
  await expect(page.locator("#tiles")).toContainText("710"); // the servers', not the subscription's
  await page.locator("#search").fill("psql");
  await rows(page).filter({ hasText: "psql-demo-stage" }).click();
  const item = page.locator("#item");
  await expect(page.locator("#page-title")).toHaveText("psql-demo-stage");
  await expect(page.locator("#tiles")).toContainText("612");
  await expect(item).toContainText("Usage, last 30 days");
  await expect(item.locator("tr", { hasText: "CPU" })).toContainText("1.8%");
  await expect(item.locator("tr", { hasText: "Connections" })).toContainText("no data");
  await page.goBack();
  await expect(page.locator("#page-title")).toHaveText("PostgreSQL");
  await expect(page.locator("#search")).toHaveValue("psql");
  await expect(item).toBeHidden();
  await page.getByRole("button", { name: "Resources", exact: true }).click();
  await expect(page.locator("#title")).toBeVisible();
  await expect(page.locator("#search")).toHaveValue("");
});

test("PVCs show their claim, and a cluster what it is made of", async ({ page }) => {
  await open(page, "demo-nonprod");
  await rows(page).getByRole("link", { name: "PVC (disk)" }).click();
  await expect(rows(page).filter({ hasText: "data-old-search-0" })).toContainText("Released");
  await expect(rows(page).filter({ hasText: "data-kafka-0" })).not.toContainText("Bound");
  await expect(rows(page).filter({ hasText: "reports" })).toContainText("shop-test");
  await expect(rows(page).filter({ hasText: "reports" })).toContainText("aks-demo-test");
  await page.getByRole("button", { name: "Resources", exact: true }).click();
  await rows(page).getByRole("link", { name: "AKS" }).click();
  await rows(page).filter({ hasText: "aks-demo-test" }).click();
  const item = page.locator("#item");
  await expect(item).toContainText("Cluster fee");
  const apps = item.locator(".pools tr").filter({ hasText: "autoscaler 2–6" });
  await expect(apps).toContainText("4 nodes now");
  await expect(apps).toContainText("3.3 on average, peak 6");
  await expect(item.locator(".pools tr").filter({ hasText: "batch" })).toContainText("deleted");
  await expect(item).not.toContainText("aks-apps-1002-vmss");
  await apps.getByRole("button", { name: "apps" }).click();
  await expect(item).toContainText("aks-apps-1002-vmss");
  // The scale set the pool had before is folded, with its own disk.
  await expect(item).not.toContainText("aks-apps-0991-vmss");
  await item.getByRole("button", { name: "Earlier scale sets (1)" }).click();
  const earlier = item.locator(".pools tr").filter({ hasText: "aks-apps-0991-vmss" });
  await expect(earlier).toContainText(/deleted \d+ \w+ \d{4}/);
  await expect(earlier).toContainText("disks: 1");
  await page.keyboard.press("Escape");
  await expect(page.locator("#page-title")).toHaveText("AKS");
});

test("what is no longer in Azure shares a row that opens into it", async ({ page }) => {
  await open(page, "demo-nonprod");
  await rows(page).getByRole("link", { name: "PVC (disk)" }).click();
  await expect(rows(page)).toHaveCount(5); // four disks and the row
  const gone = page.getByRole("button", { name: "No longer in Azure (2)" });
  await expect(rows(page).filter({ has: gone })).toContainText("150"); // 38+38+38+12 and 10+10+4
  await gone.click();
  await expect(rows(page)).toHaveCount(7);
  await expect(rows(page).filter({ hasText: "pvc-9f9" })).toContainText("last charge");
  await expect(page.locator("#gone-note")).toBeVisible();
  await gone.click();
  await expect(rows(page)).toHaveCount(5);
});

test("reservations are in the cost of what used them, and a warning when the login may not read them", async ({ page }) => {
  await open(page, "demo-nonprod");
  // 923 from the bill and 54 of the 90 for the reservation: it used 1.2 of 2 machines. The total is still the bill's.
  const aks = rows(page).filter({ has: page.getByRole("link", { name: "AKS" }) });
  await expect(aks).toContainText("977");
  await expect(aks).toContainText("€54 of last month from reservations");
  await expect(page.locator("#tiles")).toContainText("2,153");
  await rows(page).getByRole("link", { name: "Unused reservations" }).click();
  await expect(page.locator("#tiles")).toContainText("36");
  const row = rows(page).filter({ hasText: "Standard_D4ds_v5" });
  await expect(row).toContainText("1 Year");
  await expect(row).toContainText("61%");
  await expect(row).toContainText("paid €90 last month · 1.2 of 2 D4ds v5 used");
  await expect(page.locator("#kind-notes")).toContainText("in the cost of the clusters and databases that used it");
  await expect(page.locator("#kind-notes")).not.toContainText("Reservations Reader");
  await page.getByRole("button", { name: "Resources", exact: true }).click();
  await expect(page.locator("#kind-notes")).toBeEmpty();

  await open(page, "demo-prod");
  await rows(page).getByRole("link", { name: "Unused reservations" }).click(); // all of it was used, and it is there
  await expect(rows(page).filter({ hasText: "Standard_D8ds_v5" })).toContainText("3 Years");
  await expect(page.locator("#kind-notes")).toContainText("Reservations Reader");
});

test("without access to costs the resources are still listed", async ({ page }) => {
  await pick(page, "demo-no-cost-access");
  await expect(page.locator("#notes")).toContainText("Cost Management Reader");
  await expect(rows(page).filter({ hasText: "Container registry" }).locator("td").nth(2)).toHaveText("—");
});

test("subscriptions are shown together and one by one", async ({ page }) => {
  await together(page);
  await expect(page.locator("#subs summary")).toHaveText("All subscriptions");
  await expect(page.locator("#tiles")).toContainText("6,961"); // 2,153, 3,353 and 1,455
  await expect(page.locator("#notes")).toContainText("Its costs are not in the totals");
  await expect(rows(page).filter({ hasText: "PostgreSQL" }).locator("td").nth(1)).toHaveText("4");
  await rows(page).getByRole("link", { name: "PostgreSQL" }).click();
  await expect(rows(page).filter({ hasText: "psql-demo-prod" })).toContainText("demo-prod ·");
  await page.getByRole("button", { name: "Resources", exact: true }).click();

  // What was picked is still there after a reload.
  await page.reload();
  await expect(page.locator("#subs summary")).toHaveText("All subscriptions");
  await page.locator("#by-sub tbody tr").filter({ hasText: "demo-prod" }).click();
  await expect(page.locator("#subs summary")).toHaveText("demo-prod");
  await expect(page.locator("#tiles")).toContainText("3,353");
  await expect(page.locator("#by-sub")).toBeHidden();

  // Two of the four. With all of them shown no box is ticked.
  await page.locator("#subs summary").click();
  await page.getByRole("button", { name: "All subscriptions" }).click();
  await page.locator("#subs summary").click();
  await expect(page.locator("#subs input:checked")).toHaveCount(0);
  await page.locator("#subs").getByLabel("demo-prod", { exact: true }).check();
  await page.locator("#subs").getByLabel("demo-nonprod", { exact: true }).check();
  await page.getByRole("button", { name: "Show 2" }).click();
  await expect(page.locator("#subs summary")).toHaveText("2 subscriptions");
  await expect(page.locator("#tiles")).toContainText("5,506");
});

test("the report says what was spent and what changed", async ({ page }) => {
  await together(page);
  await page.getByRole("button", { name: "Report" }).click();
  const report = page.locator("#report-body");
  await expect(report).toContainText("Azure cost report", { timeout: 15_000 });
  await expect(report).toContainText("The last 6 months cost €37,843 together");
  await expect(report).toContainText("demo-prod has the largest share of the subscriptions: 54%.");
  await expect(report).toContainText(`Reservations cost €632 in ${lastMonth()}. €152 (24%) of that was not used`);
  const part = (title) => report.locator("section").filter({ has: page.getByRole("heading", { name: title, exact: true }) });
  await expect(part("What changed").locator("tr").filter({ hasText: "aks-demo-test" }).first()).toContainText("+€125");
  await expect(part("Worth a look")).toContainText("Disks no node uses (1)");
  await expect(part("Worth a look")).toContainText("does not renew");
  await expect(part("Cost by kind").locator("tr.total")).toContainText("€37,843");
  await expect(part("Clusters")).toContainText("3.3 on average, peak 6");
  await expect(part("Databases")).toContainText("34%, peak 88%");
  await expect(part("Resources")).toContainText("Deleted disks (2)");
  await expect(part("Resources")).toContainText("Resources without a cost are not listed here (");
  await expect(part("What is missing")).toContainText("demo-no-cost-access");
  await expect(report).not.toContainText("[object");

  await page.getByRole("button", { name: "1 month" }).click();
  await expect(report).toContainText("The largest costs of", { timeout: 15_000 });
  await expect(report).not.toContainText("The last 6 months");
  await page.getByRole("button", { name: "Resources", exact: true }).click();
  await expect(report).toBeHidden();
  await expect(page.locator("#title")).toBeVisible();
});

test("after the report every page has its own numbers", async ({ page }) => {
  await together(page);
  await page.getByRole("button", { name: "Report" }).click();
  await expect(page.locator("#report-body .tiles")).toContainText("6,961", { timeout: 15_000 });
  await expect(page.locator("#tiles")).toHaveCount(1); // no second one in the report
  await page.getByRole("button", { name: "Resources", exact: true }).click();
  await rows(page).getByRole("link", { name: "AKS" }).click();
  await rows(page).filter({ hasText: "aks-demo-test" }).click();
  await expect(page.locator("#page-title")).toHaveText("aks-demo-test");
  // Last month, the month so far and six months, as in the chart below them.
  await expect(page.locator("#tiles .v")).toHaveText(["€977", "€863", "€4,824", "€804"]);
  await expect(page.locator("#item .chart b").nth(5)).toHaveText("€977");
  await page.getByRole("button", { name: "3 months" }).click();
  await expect(page.locator("#tiles .v")).toHaveText(["€977", "€863", "€2,659", "€886"]);

  await pick(page, "demo-prod");
  await expect(page.locator("#tiles")).toContainText("3,353");

  // The disks of nodes that are gone are counted, and the row says so.
  await open(page, "demo-nonprod");
  await rows(page).getByRole("link", { name: "AKS" }).click();
  await rows(page).filter({ hasText: "aks-demo-test" }).click();
  await page.locator("#item .pools").getByRole("button", { name: "apps" }).click();
  await expect(page.locator("#item .pools tr").filter({ hasText: "Disks of the nodes" })).toContainText("2 disks in 7 months");
});

test("the report is saved as Excel and prints without its controls", async ({ page }) => {
  await open(page, "demo-nonprod");
  await page.getByRole("button", { name: "Report" }).click();
  const excel = page.getByRole("button", { name: "Excel" });
  await expect(excel).toBeEnabled({ timeout: 15_000 });
  const [file] = await Promise.all([page.waitForEvent("download"), excel.click()]);
  expect(file.suggestedFilename()).toMatch(/^budget-demo-nonprod-\d{4}-\d\d-\d\d\.xlsx$/);
  const data = require("fs").readFileSync(await file.path());
  expect(data.subarray(0, 2).toString()).toBe("PK");

  await page.evaluate(() => { window.print = () => { window.printed = true; }; });
  await page.getByRole("button", { name: "PDF" }).click();
  expect(await page.evaluate(() => window.printed)).toBe(true);
  await page.evaluate(() => window.dispatchEvent(new Event("beforeprint")));
  await page.emulateMedia({ media: "print" });
  await expect(page).toHaveTitle(/^budget-demo-nonprod-/);
  await expect(page.locator("#palamar-bar")).toBeHidden();
  await expect(page.locator(".topbar")).toBeHidden();
  await expect(page.locator("#report-back")).toBeHidden();
  await expect(page.locator("#report-body h1")).toBeVisible();
  await page.emulateMedia({ media: null });
  await page.evaluate(() => window.dispatchEvent(new Event("afterprint")));
  await expect(page).toHaveTitle("Budget Manager");
});

test("a list printed from the browser's menu has every property", async ({ page }) => {
  await open(page, "demo-nonprod");
  await rows(page).getByRole("link", { name: "PostgreSQL" }).click();
  await page.evaluate(() => window.dispatchEvent(new Event("beforeprint")));
  await page.emulateMedia({ media: "print" });
  await expect(page.locator("#print-head")).toContainText("demo-nonprod");
  await expect(page.locator("#back")).toBeHidden();
  await expect(page.locator("#table thead th", { hasText: "High availability" })).toBeVisible();
  await page.emulateMedia({ media: null });
  await page.evaluate(() => window.dispatchEvent(new Event("afterprint")));
  await expect(page.locator("#table thead th", { hasText: "High availability" })).toHaveCount(0);
});

test("the trend stays in a narrow window, and a phone does without it", async ({ page }) => {
  await page.setViewportSize({ width: 600, height: 850 });
  await together(page);
  const trends = page.locator("th:visible", { hasText: "Trend" });
  await expect(trends).toHaveCount(2); // the subscriptions and the kinds
  await expect(page.locator("#table th", { hasText: "Share" })).toBeHidden();
  const over = () => page.locator(".scroll:visible").evaluateAll((all) => all.map((el) => el.scrollWidth - el.clientWidth));
  expect(await over()).toEqual([0, 0]);
  await page.setViewportSize({ width: 390, height: 850 });
  await expect(trends).toHaveCount(0);
  expect(await over()).toEqual([0, 0]);
});

test("nothing sticks out of a small screen", async ({ page }) => {
  await page.setViewportSize({ width: 480, height: 850 });
  const fits = async () => expect(await page.locator(".main").evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
  await together(page);
  await fits();
  await page.locator("#subs summary").click();
  const menu = await page.locator("#subs .menu").boundingBox();
  expect(menu.x).toBeGreaterThanOrEqual(0);
  expect(menu.x + menu.width).toBeLessThanOrEqual(480);
  await page.keyboard.press("Escape");
  await rows(page).getByRole("link", { name: "AKS" }).click();
  await fits();
  await rows(page).filter({ hasText: "aks-demo-test" }).click();
  await expect(page.locator("#item .pools")).toContainText("3.3 on average");
  await fits();
  await page.getByRole("button", { name: "Report" }).click();
  await expect(page.locator("#report-body")).toContainText("Azure cost report", { timeout: 15_000 });
  await fits();
});

const card = (page, title) => page.locator(".advice.card").filter({ has: page.locator("summary", { hasText: title }) });
async function advice(page) {
  await together(page);
  await page.getByRole("button", { name: "Recommendations" }).click();
  await expect(card(page, "Move aks-demo-data / jobs")).toBeVisible({ timeout: 15_000 });
}

test("the recommendations say how much, why and what to check first", async ({ page }) => {
  await advice(page);
  const all = page.locator("#advice-body");
  await expect(page.locator("#range")).toBeHidden();
  await expect(all.locator(".tile").first()).toContainText("€2,156");
  // The dearest first, and what has no amount apart from them.
  const sums = (await all.locator(".advice .sum").allTextContents()).map((x) => Number(x.replace(/[^\d.]/g, "")));
  expect(sums).toEqual([...sums].sort((a, b) => b - a));
  await expect(card(page, "log-demo costs more and more").locator(".sum")).toHaveCount(0);

  const move = card(page, "Move aks-demo-data / jobs");
  await expect(move).not.toHaveAttribute("open", "");
  await move.locator("summary").click();
  await expect(move).toContainText("2 reserved machines of D4as v5 are paid for and not used");
  await expect(move).toContainText("2 × €0.21 per hour × 730 hours = €306");
  await expect(move).toContainText("add a pool of the new size");
  // The same pool with smaller machines saves the same money, so it is not in the total.
  const smaller = card(page, "Standard_D2as_v6 instead of Standard_D4as_v6");
  await expect(smaller.locator(".sum")).toContainText("not in the total");
  await smaller.locator("summary").click();
  await expect(smaller).toContainText("Do this or “Move aks-demo-data / jobs");
  // Both terms of a reservation are one recommendation.
  const reserve = card(page, "Reserve 2 × Standard_D8ds_v5");
  await reserve.locator("summary").click();
  await expect(reserve.locator(".terms th")).toHaveText(["", "1 year", "3 years"]);

  // On paper every card is open, and the buttons are gone.
  await page.evaluate(() => window.dispatchEvent(new Event("beforeprint")));
  await page.emulateMedia({ media: "print" });
  await expect(all.locator(".advice.card:not([open])")).toHaveCount(0);
  await expect(page.locator("#advice-back")).toBeHidden();
  await page.emulateMedia({ media: null });
  await page.evaluate(() => window.dispatchEvent(new Event("afterprint")));
  await expect(card(page, "ip-forgotten")).not.toHaveAttribute("open", "");

  // To the resource and back: the card is still open.
  await move.getByRole("link", { name: "aks-demo-data / jobs" }).click();
  await expect(page.locator("#page-title")).toHaveText("aks-demo-data");
  await page.goBack();
  await expect(move).toHaveAttribute("open", "");
  await page.getByRole("button", { name: "Resources", exact: true }).click();
  await expect(page.locator("#title")).toBeVisible();
  await expect(page.locator("#range")).toBeVisible();
});

test("a recommendation can be hidden and shown again", async ({ page }) => {
  await advice(page);
  const total = page.locator("#advice-body .tile").first(), ip = card(page, "ip-forgotten");
  await ip.locator("summary").click();
  await ip.getByRole("button", { name: "Not for us" }).click();
  await expect(total).toContainText("€2,153");
  await expect(ip).toHaveCount(0);
  await page.reload(); // this browser remembers it
  const hidden = page.getByRole("button", { name: "Not for us (1)" });
  await expect(hidden).toBeVisible({ timeout: 15_000 });
  await expect(total).toContainText("€2,153");
  await hidden.click();
  await ip.locator("summary").click();
  await ip.getByRole("button", { name: "Show again" }).click();
  await expect(total).toContainText("€2,156");
  await expect(hidden).toHaveCount(0);
});

test("the recommendations fit a phone, and are in Turkish too", async ({ page, context, baseURL }) => {
  await page.setViewportSize({ width: 390, height: 850 });
  await advice(page);
  for (const summary of await page.locator(".advice.card > summary").all()) await summary.click();
  expect(await page.locator(".main").evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
  await context.addCookies([{ name: "palamar_lang", value: "tr", url: baseURL }]);
  await page.reload();
  await expect(card(page, "aks-demo-data / jobs pool'unu")).toBeVisible({ timeout: 15_000 });
  await expect(page.locator("#advice-body")).toContainText("Aylık olası tasarruf");
  await context.clearCookies();
});
