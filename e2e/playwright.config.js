// The pages run against palamar-demo: made-up data, no cluster and no Azure. Its state lives in memory and
// the tests change it, so there is one worker, no retry and a fresh server for every run.
const { defineConfig } = require("@playwright/test");

const port = Number(process.env.E2E_PORT) || 8771; // not `make demo`'s port; two runs at once need two
const url = `http://127.0.0.1:${port}`;

module.exports = defineConfig({
  testDir: ".",
  workers: 1,
  retries: 0,
  timeout: 30_000,
  forbidOnly: !!process.env.CI,
  reporter: process.env.CI ? [["github"], ["list"], ["html", { open: "never" }]] : "list",
  use: { baseURL: url, viewport: { width: 1400, height: 900 }, screenshot: "only-on-failure" },
  webServer: {
    command: `go build -o bin/palamar-demo ./cmd/palamar-demo && exec ./bin/palamar-demo --port ${port}`,
    cwd: "..", url, timeout: 180_000, reuseExistingServer: false,
    gracefulShutdown: { signal: "SIGTERM", timeout: 5000 },
  },
});
