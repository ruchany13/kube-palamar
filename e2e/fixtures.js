// Every test fails on a JavaScript error, a console error or a request the server refused.
const base = require("@playwright/test");

exports.expect = base.expect;
exports.test = base.test.extend({
  problems: [async ({ page }, use) => {
    const problems = [];
    page.on("pageerror", (e) => problems.push(`page error: ${e.message}`));
    page.on("console", (m) => { if (m.type() === "error") problems.push(`console: ${m.text()} ${m.location().url}`); });
    page.on("response", (r) => { if (r.status() >= 400) problems.push(`HTTP ${r.status()}: ${r.url()}`); });
    await use(problems);
    base.expect(problems).toEqual([]);
  }, { auto: true }],
});
