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

test("the settings say which environments are test ones", async ({ page }) => {
  const open = async () => {
    await page.goto("/hfm/");
    await page.getByRole("button", { name: "Reload" }).click();
    await expect.poll(async () => (await (await page.request.get("/hfm/api/state", { headers: { "X-HFM": "1" } })).json())
      .envs.filter((e) => !e.prod).map((e) => e.name)).toEqual(expected);
  };
  const fields = { key: page.getByLabel("Test environments: value"), values: page.getByLabel("is one of"), envs: page.getByLabel("or the environment is") };
  const save = async (key, values, envs) => {
    await page.goto("/#settings");
    await fields.key.fill(key);
    await fields.values.fill(values);
    await fields.envs.fill(envs);
    await page.getByRole("button", { name: /^(Save|Create palamar.yaml)$/ }).click();
    await expect(page.locator("#toasts")).toContainText("Saved");
    await page.reload();
    await expect(fields.key).toHaveValue(key);
    await expect(fields.values).toHaveValue(values);
    await expect(fields.envs).toHaveValue(envs);
  };
  let expected = ["test", "stage"];
  await open();
  await save("cluster", "demo-dr, demo-none", "stage");
  expected = ["stage", "dr"];
  await open();
  await save("", "", "");
  expected = ["test", "stage"];
  await open();
});
