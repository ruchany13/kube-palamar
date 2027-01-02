// The first run, on the real palamar with a home directory of its own: it has no settings, no login and no cluster.
const { test, expect } = require("./fixtures");
const { execFileSync, spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const url = `http://127.0.0.1:${process.env.SETUP_PORT || 8773}`;
const root = path.join(__dirname, "..");
const bin = path.join(root, "bin", "palamar");
let home, server;

test.beforeAll(() => {
  test.setTimeout(180_000);
  execFileSync("go", ["build", "-o", bin, "./cmd/palamar"], { cwd: root });
});

/** Starts palamar with these files in its settings directory. */
async function start(files = {}) {
  home = fs.mkdtempSync(path.join(os.tmpdir(), "palamar-setup-"));
  fs.mkdirSync(path.join(home, "palamar"));
  for (const [name, text] of Object.entries(files)) fs.writeFileSync(path.join(home, "palamar", name), text);
  const env = Object.fromEntries(Object.entries(process.env).filter(([k]) => !/^(PALAMAR|HFM|KVM|PGP|BGM|OPS)_|^(KUBECONFIG|AZURE_CONFIG_DIR)$/.test(k)));
  server = spawn(bin, ["serve", "--port", new URL(url).port], { cwd: home, stdio: "ignore",
    env: { ...env, HOME: home, USERPROFILE: home, XDG_CONFIG_HOME: home, XDG_STATE_HOME: path.join(home, "state") } });
  await expect.poll(() => fetch(url).then((r) => r.ok, () => false)).toBe(true);
}
const settings = () => path.join(home, "palamar", "palamar.yaml");

test.afterEach(async () => {
  const gone = new Promise((done) => server.once("exit", done));
  server.kill();
  await gone;
  fs.rmSync(home, { recursive: true, force: true });
});

test("one click sets palamar up", async ({ page }) => {
  await start();
  await page.goto(url);
  await expect(page.getByRole("heading", { name: "Set up palamar" })).toBeVisible();
  await expect(page.locator("#setup-found")).toHaveText("You choose your vaults and environments in the tools.");
  await expect(page.getByRole("checkbox", { name: /Helmfile Manager/ })).toBeChecked();
  await expect(page.getByRole("checkbox", { name: /PG Provision/ })).not.toBeChecked();
  await expect(page.getByRole("radio")).toHaveCount(0);
  expect(fs.existsSync(settings())).toBe(false);

  // Nothing else can be opened around it.
  await page.goto(`${url}/#settings`);
  await expect(page.getByRole("heading", { name: "Set up palamar" })).toBeVisible();
  await page.getByRole("checkbox", { name: /KV Manager/ }).uncheck();
  await page.getByRole("button", { name: "Start" }).click();
  await expect(page.getByRole("heading", { name: "Set up palamar" })).toBeHidden();
  await expect(page.locator('#palamar-bar a[href="/hfm/"]')).toBeVisible();
  await expect(page.locator('#palamar-bar a[href="/kvm/"]')).toHaveCount(0);
  expect(fs.readFileSync(settings(), "utf8")).toContain("- hfm");
});

test("a tool that is opened first needs no setup", async ({ page }) => {
  await start({ "kvm.yaml": "prod_vaults: [kv-shop-prod-01]\n" });
  // Until hfm has started, its page answers 503 and reloads by itself.
  await expect.poll(async () => (await page.request.get(`${url}/hfm/`)).status()).toBe(200);
  await page.goto(`${url}/hfm/`);
  await expect(page.locator("#palamar-bar .cur")).toContainText("hfm");
  expect(fs.readFileSync(settings(), "utf8")).toContain("kv-shop-prod-01");
  await page.goto(url);
  await expect(page.locator("#cards a")).toHaveCount(3);
});

test("setup says what it takes over", async ({ page }) => {
  await start({ "kvm.yaml": "apps: {shop: {test: kv-shop-test-01, prod: kv-shop-prod-01}}\n" });
  await page.goto(url);
  await expect(page.locator("#setup-found")).toHaveText("Your earlier settings are used: 1 product(s): shop (test, prod)");
  await page.getByRole("button", { name: "Türkçe" }).click();
  await expect(page.locator("#setup-found")).toHaveText("Önceki ayarlarınız kullanılıyor: 1 ürün: shop (test, prod)");
  await page.getByRole("button", { name: "Başla" }).click();
  await expect(page.locator("#cards a")).toHaveCount(3);
  expect(fs.readFileSync(settings(), "utf8")).toContain("kv-shop-prod-01");
});

test("a file that cannot be read stops setup and says why", async ({ page }) => {
  await start({ "kvm.yaml": "apps: [\n" });
  await page.goto(`${url}/hfm/`); // leads to the same page
  await expect(page.locator("#setup-body .note")).toContainText("nothing was written");
  await expect(page.locator("#setup-body .note")).toContainText("kvm.yaml");
  await expect(page.getByRole("button", { name: "Start" })).toHaveCount(0);
  expect(fs.existsSync(settings())).toBe(false);

  fs.writeFileSync(path.join(home, "palamar", "kvm.yaml"), "prod_vaults: [kv-shop-prod-01]\n");
  await page.getByRole("button", { name: "Retry" }).click();
  await expect(page.locator("#setup-found")).toContainText("1 vaults marked");
});
