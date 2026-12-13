import { defineConfig, devices } from "@playwright/test";

const baseURL = process.env.CONSOLE_URL ?? "http://127.0.0.1:8080";

export default defineConfig({
  testDir: "e2e",
  timeout: 30_000,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? "github" : "list",
  // A real environment's password must not land in a trace or a screenshot.
  use: process.env.CONSOLE_PASSWORD_FILE
    ? { baseURL, trace: "off", screenshot: "off", video: "off" }
    : { baseURL, trace: "retain-on-failure", screenshot: "only-on-failure" },
  projects: [
    { name: "desktop", use: { ...devices["Desktop Chrome"] } },
    { name: "phone", use: { ...devices["Pixel 7"] } },
  ],
});
