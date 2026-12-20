const { defineConfig } = require("@playwright/test");

const liveBaseURL = process.env.E2E_BASE_URL || "";
const baseURL = liveBaseURL || "http://127.0.0.1:18081";

module.exports = defineConfig({
  testDir: "./tests/e2e",
  timeout: 120000,
  expect: { timeout: 15000 },
  use: {
    baseURL,
    headless: true,
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
  },
  webServer: liveBaseURL
    ? undefined
    : {
        command: "go run ./tests/e2e/fixture",
        url: baseURL + "/healthz",
        reuseExistingServer: false,
        timeout: 120000,
      },
});
