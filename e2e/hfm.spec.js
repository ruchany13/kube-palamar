const { test, expect } = require("./fixtures");

const release = (page, name) => page.locator("#rows tr", { has: page.getByText(name, { exact: true }) });

const fs = require("fs");
const setup = (page) => page.locator("#env-setup");
const mark = (page, env) => setup(page).locator(".env-mark", { has: page.getByText(env, { exact: true }) });
const state = async (page) => (await page.request.get("/hfm/api/state", { headers: { "X-HFM": "1" } })).json();
const testEnvs = async (page) => (await state(page)).envs.filter((e) => !e.prod).map((e) => e.name);

// These run first: nothing has been chosen on the new server.
test("the first visit asks which environments are for testing", async ({ page }) => {
  await page.goto("/hfm/");
  await expect(setup(page).getByRole("heading", { name: "Which environments are for testing?" })).toBeVisible();
  await expect(page.locator("#env-open")).toHaveText("Environments5");
  // tier: test is only a suggestion: it is ticked, and the environment is production until it is saved.
  await expect(mark(page, "test").getByRole("radio", { name: "Test" })).toBeChecked();
  await expect(mark(page, "test")).toContainText("your Helmfile says tier: test");
  await expect(mark(page, "prod").getByRole("radio", { name: "Prod" })).toBeChecked();
  await expect(mark(page, "prod")).toContainText("not chosen yet");
  expect(await testEnvs(page)).toEqual([]);

  // It is not in the way: the list is there, and a diff can be made.
  await expect(page.locator("#rows tr")).toHaveCount(6);
  await setup(page).getByRole("button", { name: "Later" }).click();
  await expect(setup(page)).toBeHidden();
  await page.reload();
  await expect(setup(page)).toBeVisible();

  await setup(page).getByRole("button", { name: "Save" }).click();
  await expect(setup(page)).toBeHidden();
  await expect(page.locator("#env-open")).toHaveText("Environments");
  expect(await testEnvs(page)).toEqual(["test", "stage"]);
  await page.reload();
  await expect(page.locator("#rows tr")).toHaveCount(6);
  await expect(setup(page)).toBeHidden();
});

test("the color of an environment stays, an icon tells what its diff found", async ({ page }) => {
  await page.goto("/hfm/");
  const env = (name) => page.locator("#rows td.envs .badge", { has: page.getByRole("img", { name }) }).first();
  await expect(env("out of sync")).toHaveClass(/\btest\b/, { timeout: 15_000 });
  await expect(env("diff error")).toHaveClass(/\bprod\b/);
});

test("icon and text are in the middle of a badge and a button, in every font", async ({ page }) => {
  await page.goto("/hfm/");
  await expect(page.locator("#rows .badge .icon").first()).toBeVisible();
  for (const font of ["sans-serif", "serif", "monospace"]) for (const line of ["1.2", "2"]) {
    const off = await page.evaluate(([font, line]) => {
      document.body.style.fontFamily = font;
      document.body.style.lineHeight = line;
      const middle = (r) => r.top + r.height / 2;
      return [...document.querySelectorAll(".badge, .btn")].filter((el) => el.offsetParent && el.querySelector(":scope > .icon")).flatMap((el) =>
        [...el.childNodes].filter((n) => n.nodeType === 3 || n.matches(".icon")).map((n) => {
          const range = document.createRange();
          range.selectNode(n);
          return Math.abs(middle(range.getBoundingClientRect()) - middle(el.getBoundingClientRect()));
        }));
    }, [font, line]);
    expect(off.length).toBeGreaterThan(4);
    expect(Math.max(...off)).toBeLessThanOrEqual(1);
  }
});

test("a whole cluster is marked with one click", async ({ page }) => {
  await page.goto("/hfm/");
  await page.locator("#env-open").click();
  const box = setup(page).locator(".env-card", { has: page.getByText("stage", { exact: true }) });
  await box.getByRole("button", { name: "All prod" }).click();
  await expect(mark(page, "test").getByRole("radio", { name: "Prod" })).toBeChecked();
  await expect(mark(page, "stage").getByRole("radio", { name: "Prod" })).toBeChecked();
  expect(await testEnvs(page)).toEqual(["test", "stage"]);
  await setup(page).getByRole("button", { name: "Save" }).click();
  await expect(setup(page)).toBeHidden();
  expect(await testEnvs(page)).toEqual([]);

  await page.locator("#env-open").click();
  await box.getByRole("button", { name: "All test" }).click();
  await setup(page).getByRole("button", { name: "Save" }).click();
  await expect(setup(page)).toBeHidden();
  expect(await testEnvs(page)).toEqual(["test", "stage"]);
});

test("an environment that moves to another cluster is asked again", async ({ page }) => {
  await page.goto("/hfm/");
  const { file } = await state(page);
  const before = fs.readFileSync(file, "utf8");
  try {
    fs.writeFileSync(file, before.replace(/(  stage:\n    values:\n      - cluster: )demo-test/, "$1demo-prod"));
    await page.getByRole("button", { name: "Reload" }).click();
    await expect(setup(page)).toBeVisible();
    await expect(mark(page, "stage")).toContainText("its cluster changed (was demo-test)");
    await expect(mark(page, "stage").getByRole("radio", { name: "Prod" })).toBeChecked();
    await expect(mark(page, "test").getByRole("radio", { name: "Test" })).toBeChecked();
    expect(await testEnvs(page)).toEqual(["test"]);
  } finally { fs.writeFileSync(file, before); }
  await page.getByRole("button", { name: "Reload" }).click();
  await expect(setup(page)).toBeHidden();
  expect(await testEnvs(page)).toEqual(["test", "stage"]);
});

test("a cluster with test and production environments marks each environment", async ({ page }) => {
  await page.goto("/hfm/");
  await page.locator("#env-open").click();
  await mark(page, "test").getByText("Prod", { exact: true }).click();
  await setup(page).getByRole("button", { name: "Save" }).click();
  await expect(setup(page)).toBeHidden();
  await release(page, "shop-api").locator("input[type=checkbox]").check();
  const card = (text) => page.locator("#action-panel .env-card").filter({ hasText: text });
  const mixed = card(/^Kube contextdemo-test/), prod = card(/^Kube contextdemo-prod/);
  await expect(mixed.locator(".env-card-head")).not.toContainText("Prod");
  await expect(mixed.locator(".env-opt", { hasText: "test" })).toContainText("Prod");
  await expect(mixed.locator(".env-opt", { hasText: "stage" })).not.toContainText("Prod");
  await expect(prod.locator(".env-card-head")).toContainText("Prod");
  // pilot's releases go to two clusters: a box of its own that names both.
  await expect(card(/^Kube contextsdemo-proddemo-test/).locator(".env-opt")).toHaveText(["pilot"]);
  await expect(page.locator("#action-panel .env-card")).toHaveCount(4);
  await page.locator("#env-open").click();
  await mark(page, "test").getByText("Test", { exact: true }).click();
  await setup(page).getByRole("button", { name: "Save" }).click();
  await expect(setup(page)).toBeHidden();
});

test("the protection of production is turned off and on", async ({ page }) => {
  await page.goto("/hfm/");
  const bar = page.locator("#unprotected"), modal = page.locator("#modal");
  await expect(page.locator("#rows tr")).toHaveCount(6);
  await expect(bar).toBeHidden();
  await page.locator("#env-open").click();
  await setup(page).getByRole("button", { name: "Turn it off…" }).click();
  await expect(modal).toContainText("One click on Apply will then be enough to change production");
  await expect(modal.getByRole("button", { name: "Turn off" })).toBeDisabled();
  await modal.getByPlaceholder("Type OFF").fill("OFF");
  await modal.getByRole("button", { name: "Turn off" }).click();
  await expect(bar).toContainText("Production is not protected");
  await page.getByRole("button", { name: "Jobs" }).click();
  await expect(bar).toBeVisible();

  // An apply to production says so, and asks for nothing. It is not carried out here.
  await page.getByRole("button", { name: "Releases" }).click();
  await release(page, "shop-api").locator("input[type=checkbox]").check();
  const panel = page.locator("#action-panel");
  await panel.getByRole("button", { name: "None", exact: true }).click();
  await panel.getByText("prod", { exact: true }).click();
  await panel.getByRole("button", { name: "Diff → Apply", exact: true }).click();
  await page.locator("#job-detail").getByRole("button", { name: "Apply (1)" }).click();
  await expect(modal).toContainText("Prod");
  await expect(modal.getByRole("button", { name: "Apply (1)" })).toBeEnabled();
  await modal.getByRole("button", { name: "Cancel" }).click();

  await page.reload();
  await bar.getByRole("button", { name: "Turn protection on" }).click();
  await expect(bar).toBeHidden();
  expect((await state(page)).prod_confirmation).toBe(true);
});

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

test("the Helmfile path and the parallel diffs are set in hfm", async ({ page }) => {
  await page.goto("/hfm/");
  const box = page.locator("#settings"), before = (await state(page)).file;
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await box.getByLabel("Parallel diffs").fill("3");
  await box.getByLabel("Helmfile path").fill(before);
  await box.getByRole("button", { name: "Save" }).click();
  await expect(page.locator("#toasts")).toContainText("Helmfile reloaded.");
  await expect(box).toBeHidden();
  expect((await state(page)).settings).toMatchObject({ helmfile: before, concurrency: 3 });

  // Emptied again: hfm goes back to what it opens without the setting.
  await page.reload();
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await expect(box.getByLabel("Parallel diffs")).toHaveValue("3");
  await box.getByLabel("Parallel diffs").fill("");
  await box.getByLabel("Helmfile path").fill("");
  await box.getByRole("button", { name: "Save" }).click();
  await expect(box).toBeHidden();
  const after = await state(page);
  expect([after.file, after.settings.helmfile, after.settings.concurrency]).toEqual([before, "", 0]);
});

test("without a Helmfile the page asks where it is", async ({ page }) => {
  let missing = true;
  await page.route("**/hfm/api/state", async (route) => {
    const res = await route.fetch(), st = await res.json();
    await route.fulfill({ response: res, json: missing ? { ...st, file: "", envs: [], definitions: [], problem: "hfm does not know your Helmfile yet." } : st });
  });
  await page.goto("/hfm/");
  const box = page.locator("#settings");
  await expect(box.getByRole("heading", { name: "Where is your Helmfile?" })).toBeVisible();
  await expect(page.locator("#views")).toBeHidden();
  await expect(page.locator("#rows")).toBeHidden();
  missing = false;
  await box.getByLabel("Helmfile path").fill((await state(page)).file);
  await box.getByRole("button", { name: "Save" }).click();
  await expect(box).toBeHidden();
  await expect(page.locator("#rows tr")).toHaveCount(6);
});
