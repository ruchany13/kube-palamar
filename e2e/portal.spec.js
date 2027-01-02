const { test, expect } = require("./fixtures");

test("the portal lists the tools and the settings open", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator('a[href="/hfm/"]').first()).toBeVisible();
  await expect(page.locator('a[href="/kvm/"]').first()).toBeVisible();
  await expect(page.locator('a[href="/bgm/"]').first()).toBeVisible();
  await page.goto("/settings");
  await expect(page.getByRole("heading", { name: "Shared settings" })).toBeVisible();
});

test("the top bar leaves room for itself and fits a small screen", async ({ page }) => {
  await page.route("**/_palamar/api/health", async (route) => { // with every tool there is
    const res = await route.fetch();
    await route.fulfill({ response: res, json: [...(await res.json()), { name: "pgp", title: "PG Provision Manager", state: "ready" }] });
  });
  for (const width of [1280, 480, 360]) {
    await page.setViewportSize({ width, height: 700 });
    for (const path of ["/", "/hfm/", "/kvm/"]) {
      await page.goto(path);
      await expect(page.locator('#palamar-bar a[href="/pgp/"]')).toBeVisible();
      const bar = await page.locator("#palamar-bar").boundingBox();
      expect(bar.height).toBe(38);
      expect((await page.locator("body").boundingBox()).y).toBe(38);
      for (const link of await page.locator("#palamar-bar a").all()) {
        const box = await link.boundingBox();
        expect(box.y).toBeGreaterThanOrEqual(3);
        expect(box.y + box.height).toBeLessThanOrEqual(35);
        expect(box.x + box.width).toBeLessThanOrEqual(width);
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    }
  }
});

test("the language is changed in the settings, for every tool", async ({ page }) => {
  await page.goto("/#settings");
  await expect(page.locator("#palamar-bar .lang")).toHaveCount(0);
  await page.getByRole("button", { name: "Türkçe" }).click();
  await expect(page.getByRole("heading", { name: "Ortak ayarlar" })).toBeVisible();
  await expect(page.locator("html")).toHaveAttribute("lang", "tr");

  await page.goto("/hfm/");
  await expect(page.getByRole("button", { name: "Cluster'ları yeniden tara" })).toBeVisible();
  await page.goto("/kvm/");
  await expect(page.locator("#btn-compare")).toHaveText("Ortamları karşılaştır");
  await page.goto("/bgm/");
  await expect(page.locator("#to-report")).toHaveText("Rapor");
  await page.locator("#subs summary").click();
  await page.locator("#subs").getByLabel("demo-nonprod", { exact: true }).check();
  await page.getByRole("button", { name: "Göster", exact: true }).click();
  await expect(page.locator("#tiles")).toContainText("€2.153", { timeout: 15_000 });
  await page.locator("#to-report").click();
  await expect(page.locator("#report-body")).toContainText("En büyük maliyetler", { timeout: 15_000 });

  await page.goto("/#settings");
  await page.getByRole("button", { name: "English" }).click();
  await expect(page.getByRole("heading", { name: "Shared settings" })).toBeVisible();
  await page.goto("/bgm/");
  await expect(page.locator("#to-report")).toHaveText("Report");
});

// The demo's file, without what this page may change.
const file = async (page) => {
  const { config } = await (await page.request.get("/_palamar/api/settings", { headers: { "X-Palamar": "1" } })).json();
  delete config.tools;
  return config;
};

test("the shared settings have only what every tool shares, and keep the rest", async ({ page }) => {
  await page.goto("/#settings");
  const body = page.locator("#set-body");
  await expect(body.getByRole("heading")).toHaveText(["Language", "Tools", "Settings file", "About"]);
  await expect(body.locator("code").last()).toContainText("palamar.yaml");
  await expect(body.getByRole("link", { name: "Documentation" })).toBeVisible();

  const before = await file(page);
  expect(before.products[0].environments[2]).toMatchObject({ vault: "kv-demo-prod-01", kube_context: "demo-prod", prod: true });
  const bgm = body.getByRole("checkbox", { name: /Budget Manager/ });
  await bgm.uncheck();
  await expect(page.locator("#toasts")).toContainText("Budget Manager is off.");
  await expect(page.locator('#palamar-bar a[href="/bgm/"]')).toHaveCount(0);
  await bgm.check();
  await expect(page.locator('#palamar-bar a[href="/bgm/"]')).toBeVisible();
  expect(await file(page)).toEqual(before);
});

test("earlier settings are shown before they replace anything", async ({ page }) => {
  await page.route("**/_palamar/api/settings", async (route) => {
    if (route.request().method() === "PUT") throw new Error("nothing may be saved here");
    const res = await route.fetch();
    await route.fulfill({ response: res, json: { ...(await res.json()), legacy_exists: true, legacy_path: "/old/config.yaml" } });
  });
  await page.route("**/_palamar/api/settings/legacy", (route) => route.fulfill({ json: { path: "/old/config.yaml",
    config: { products: [{ name: "old", environments: [{ name: "test", vault: "kv-old" }] }], keyvault: {}, helmfile: { file: "" }, pgp: {} } } }));
  await page.goto("/#settings");
  await page.getByRole("button", { name: "Import earlier settings…" }).click();
  await expect(page.locator("#set-body .note")).toContainText("old (test)");
  await page.getByRole("button", { name: "Cancel" }).click();
  await expect(page.locator("#set-body .note")).toHaveCount(0);
});
