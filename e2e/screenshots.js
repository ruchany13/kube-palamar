// Takes the screenshots of the guides and the website again, in both languages: `make screenshots`. They show
// palamar-demo's made-up data and nothing else. CHROMIUM is the path of another browser than Playwright's own.
const { chromium } = require("@playwright/test");
const { spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const port = 8772;
const url = `http://127.0.0.1:${port}`;
const dir = path.join(os.tmpdir(), "palamar-screenshots"); // hfm shows the path of its file
const root = path.join(__dirname, "..");

const PAGES = {
  hfm: async (page) => {
    await page.goto(`${url}/hfm/`);
    await page.locator("#rows tr").first().waitFor();
    await page.waitForTimeout(500);
    const save = page.locator("#env-setup").getByRole("button", { name: /^(Save|Kaydet)$/ });
    if (await save.isVisible()) await save.click();
    await page.locator("#live-refresh:enabled").waitFor(); // every diff is done
    await page.locator("#rows tr", { has: page.getByText("shop-api", { exact: true }) }).locator("input[type=checkbox]").check();
  },
  kvm: async (page) => {
    await page.goto(`${url}/kvm/`);
    await page.locator("#vault-list li", { hasText: "kv-demo-test-01" }).click();
    await page.locator("#secret-table tbody tr").first().waitFor();
    const save = page.locator("#vault-ask").getByRole("button", { name: /^(Save|Kaydet)$/ });
    if (await save.isVisible()) await save.click();
    await page.locator("#secret-table tbody tr", { hasText: "blog--web--CDN-URL" }).click();
    await page.locator("#drawer").waitFor();
    await page.locator(".main").evaluateAll((all) => all.forEach((el) => el.scrollTo(0, 0)));
  },
  bgm: async (page) => {
    await page.goto(`${url}/bgm/`);
    await page.locator("#subs summary").click();
    await page.locator("#subs").getByLabel("demo-nonprod", { exact: true }).check();
    await page.locator("#subs .foot button").click();
    await page.locator("#status").getByText(/Costs read|Maliyetler okundu/).waitFor();
  },
  "bgm-advice": async (page) => {
    await page.goto(`${url}/bgm/`);
    await page.locator("#subs summary").click();
    for (const name of ["demo-nonprod", "demo-prod", "demo-data"]) await page.locator("#subs").getByLabel(name, { exact: true }).check();
    await page.locator("#subs .foot button").click();
    await page.locator("#status").getByText(/Costs read|Maliyetler okundu/).waitFor();
    await page.locator("#to-advice").click();
    await page.locator(".advice.card summary", { hasText: "aks-demo-data / jobs" }).first().click();
  },
};

async function main() {
  fs.rmSync(dir, { recursive: true, force: true });
  const browser = await chromium.launch({ executablePath: process.env.CHROMIUM || undefined });
  const demo = spawn(path.join(root, "bin/palamar-demo"), ["--port", String(port), "--dir", dir], { stdio: "ignore" });
  try {
    for (let i = 0; !(await fetch(url).then((r) => r.ok, () => false)); i++) {
      if (i === 100) throw new Error("palamar-demo does not answer");
      await new Promise((done) => setTimeout(done, 200));
    }
    for (const [lang, suffix] of [["en", ""], ["tr", "_TR"]]) {
      const context = await browser.newContext({ viewport: { width: 1280, height: 720 }, deviceScaleFactor: 2 });
      await context.addCookies([{ name: "palamar_lang", value: lang, url }]);
      for (const [name, open] of Object.entries(PAGES)) {
        const page = await context.newPage();
        await open(page);
        await page.waitForFunction(() => !document.querySelector("#toasts > *, .toasts > *")); // they go by themselves
        await page.screenshot({ path: path.join(root, `docs/images/${name}${suffix}.png`) });
      }
      await context.close();
    }
  } finally {
    await browser.close();
    demo.kill();
  }
}
main().catch((e) => { console.error(e); process.exitCode = 1; });
