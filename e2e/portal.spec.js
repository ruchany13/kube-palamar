const { test, expect } = require("./fixtures");

test("the portal lists the tools and the settings open", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator('a[href="/hfm/"]').first()).toBeVisible();
  await expect(page.locator('a[href="/kvm/"]').first()).toBeVisible();
  await expect(page.locator('a[href="/bgm/"]').first()).toBeVisible();
  await page.goto("/settings");
  await expect(page.getByRole("row", { name: /kv-demo-prod-01/ })).toBeVisible();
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

// Saves the rule on the Shared settings page and loads it in hfm; envs are the test environments it gives.
async function saveTestRule(page, { key = "", values = "", names = "" }, envs) {
  const fields = [[page.getByLabel("Name of the value"), key], [page.getByLabel("It means test when it is"), values],
    [page.getByLabel("Test environments by name"), names]];
  await page.goto("/#settings");
  for (const [field, text] of fields) await field.fill(text);
  await page.getByRole("button", { name: /^(Save|Create palamar.yaml)$/ }).click();
  await expect(page.locator("#toasts")).toContainText("Saved");
  await page.reload();
  for (const [field, text] of fields) await expect(field).toHaveValue(text);
  await page.goto("/hfm/");
  await page.getByRole("button", { name: "Reload" }).click();
  await expect.poll(async () => (await (await page.request.get("/hfm/api/state", { headers: { "X-HFM": "1" } })).json())
    .envs.filter((e) => !e.prod).map((e) => e.name)).toEqual(envs);
}

test("the settings say which environments are test ones", async ({ page }) => {
  await saveTestRule(page, { key: "cluster", values: "demo-dr, demo-none", names: "stage" }, ["stage", "dr"]);
  await saveTestRule(page, {}, ["test", "stage"]);
});

test("a cluster with test and production environments marks each environment", async ({ page }) => {
  const card = (...contexts) => page.locator("#action-panel .env-card").filter({ has: page.locator(".env-card-head") })
    .filter({ hasText: new RegExp(`^Kube context${contexts.length > 1 ? "s" : ""}${contexts.join("")}`) });
  const row = (cluster, env) => card(cluster).locator(".env-opt", { has: page.getByText(env, { exact: true }) });
  const select = async () => {
    await page.goto("/hfm/");
    await page.locator("#rows tr", { has: page.getByText("shop-api", { exact: true }) }).locator("input[type=checkbox]").check();
  };
  await saveTestRule(page, { key: "cluster", values: "demo-dr", names: "stage" }, ["stage", "dr"]);
  await select();
  await expect(card("demo-test").locator(".env-card-head")).not.toContainText("PROD");
  await expect(row("demo-test", "test")).toContainText("PROD");
  await expect(row("demo-test", "stage")).not.toContainText("PROD");
  await expect(card("demo-prod").locator(".env-card-head")).toContainText("PROD");
  await expect(row("demo-prod", "prod")).not.toContainText("PROD");
  // pilot's releases go to two clusters: a box of its own that names both.
  await expect(card("demo-prod", "demo-test").locator(".env-opt")).toHaveText(["pilot"]);
  await expect(page.locator("#action-panel .env-card")).toHaveCount(4);
  await expect(page.locator("#action-panel")).toContainText("one Kubernetes cluster");

  await saveTestRule(page, {}, ["test", "stage"]);
  await select();
  await expect(card("demo-test")).not.toContainText("PROD");
});
