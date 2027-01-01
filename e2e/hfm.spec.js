const { test, expect } = require("./fixtures");

const release = (page, name) => page.locator("#rows tr", { has: page.getByText(name, { exact: true }) });

test("diff and apply a release", async ({ page }) => {
  await page.goto("/hfm/");
  await expect(page.locator("#rows tr")).toHaveCount(6);

  await release(page, "shop-api").locator("input[type=checkbox]").check();
  const panel = page.locator("#action-panel");
  await panel.getByRole("button", { name: "None", exact: true }).click();
  await panel.getByText("test", { exact: true }).click();
  await panel.getByRole("button", { name: "Diff → Apply", exact: true }).click();

  const job = page.locator("#job-detail");
  await expect(job).toContainText("image.tag: 1.7.2");
  await expect(job).toContainText("image.tag: 1.8.0");
  await job.getByRole("button", { name: "Apply (1)" }).click();
  await page.locator("#modal").getByRole("button", { name: "Apply (1)" }).click();
  await expect(job.getByText("applied", { exact: true })).toBeVisible();
});

test("a production apply asks for PROD", async ({ page }) => {
  await page.goto("/hfm/");
  await release(page, "shop-api").locator("input[type=checkbox]").check();
  const panel = page.locator("#action-panel");
  await panel.getByRole("button", { name: "None", exact: true }).click();
  await panel.getByText("prod", { exact: true }).click();
  await panel.getByRole("button", { name: "Diff → Apply", exact: true }).click();
  await page.locator("#job-detail").getByRole("button", { name: "Apply (1)" }).click();

  const modal = page.locator("#modal");
  const apply = modal.getByRole("button", { name: "Apply (1)" });
  await expect(apply).toBeDisabled();
  await modal.getByPlaceholder("Type PROD").fill("PROD");
  await apply.click();
  await expect(page.locator("#job-detail").getByText("applied", { exact: true })).toBeVisible();
});

test("find and write a newer chart version", async ({ page }) => {
  await page.goto("/hfm/");
  await page.getByRole("button", { name: "Updates" }).click();
  await page.locator("#check-all").click();
  const row = page.locator("#upd-rows tr", { hasText: "oci://registry.example.com/charts/gateway" });
  await expect(row).toContainText("2.7.0");
  await row.locator("input[type=checkbox]").check();
  await page.locator("#write-versions").click();
  await page.locator("#modal").getByRole("button", { name: "Write" }).click();
  await page.locator("#modal").getByRole("button", { name: "Later" }).click();
  await page.getByRole("button", { name: "Releases" }).click();
  await expect(release(page, "gateway")).toContainText("2.7.0");
});

test("an environment without a kube context says so", async ({ page }) => {
  // The state the server gives for it; the server's side has its own test.
  await page.route("**/hfm/api/state", async (route) => {
    const res = await route.fetch();
    const state = await res.json();
    state.envs = state.envs.filter((e) => e.name !== "dr");
    state.failed_envs = [{ name: "dr", no_context: true, error: "kube context not found. Add kubeContext to the release, to the environment or to helmDefaults in the Helmfile; hfm does not use the context selected in kubectl. Missing for: dr (shop-dr/shop-api)" }];
    await route.fulfill({ response: res, json: state });
  });
  await page.goto("/hfm/");
  await expect(page.locator("#env-failures")).toContainText("1 environment(s) cannot be used");
  await expect(page.locator("#env-failures pre")).toBeVisible();
  await expect(page.locator("#env-failures pre")).toContainText("shop-dr/shop-api");
  await page.context().addCookies([{ name: "palamar_lang", value: "tr", url: page.url() }]);
  await page.reload();
  await expect(page.locator("#env-failures pre")).toContainText("Eksik olanlar: dr (shop-dr/shop-api)");
});
