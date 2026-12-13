import { readFileSync } from "node:fs";
import { expect, test, type Page } from "@playwright/test";

const username = process.env.CONSOLE_USERNAME ?? "agent-check";
const passwordFile = process.env.CONSOLE_PASSWORD_FILE;
const password = passwordFile ? readFileSync(passwordFile, "utf8").trim() : (process.env.CONSOLE_PASSWORD ?? "");

test.skip(!password, "set CONSOLE_PASSWORD_FILE to a file holding the environment's console password");

async function signIn(page: Page) {
  await page.goto("/console/sign-in");
  await page.getByLabel("Username").fill(username);
  await page.getByLabel("Password").fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
}

async function openAccountMenu(page: Page) {
  await page.getByRole("button", { name: "Account menu" }).filter({ visible: true }).click();
  return page.getByRole("menu");
}

test("a signed-out visit goes to sign-in", async ({ page }) => {
  await page.goto("/console/settings/audit-log");
  await expect(page).toHaveURL(/\/console\/sign-in$/);
  await expect(page.getByRole("heading", { name: "Sign in to Code review" })).toBeVisible();
});

test("a wrong password is refused on the page", async ({ page }) => {
  await page.goto("/console/sign-in");
  await page.getByLabel("Username").fill(username);
  await page.getByLabel("Password").fill("not-the-password-0");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("alert")).toHaveText("That username and password did not match.");
  await expect(page).toHaveURL(/\/console\/sign-in$/);
});

test("the password account signs in as a member, reads the audit log and signs out", async ({ page }) => {
  const blocked: string[] = [];
  page.on("console", (m) => {
    if (m.type() === "error" && /Content Security Policy/i.test(m.text())) blocked.push(m.text());
  });
  await signIn(page);
  const menu = await openAccountMenu(page);
  await expect(menu).toContainText(username);
  await expect(menu).toContainText("Member");
  await menu.getByRole("menuitem", { name: "Settings" }).click();
  await expect(page.getByRole("heading", { name: "Audit log" })).toBeVisible();
  await expect(page.getByRole("table").getByText("Signed in with the password").first()).toBeVisible();
  const signOut = (await openAccountMenu(page)).getByRole("menuitem", { name: "Sign out" });
  await signOut.click();
  await expect(page).toHaveURL(/\/console\/sign-in$/);
  await page.goto("/console/");
  await expect(page).toHaveURL(/\/console\/sign-in$/);  expect(blocked, "the CSP blocked part of the app").toEqual([]);
});

test("the API refuses a sign-in from another site", async ({ request }) => {
  const cross = await request.post("/console/api/sign-in/password", {
    headers: { Origin: "https://evil.example" },
    data: { username, password },
  });
  expect(cross.status()).toBe(403);
});

test("on a phone the drawer opens over the page and takes you to Settings", async ({ page, isMobile }) => {
  test.skip(!isMobile, "the drawer is the phone menu");
  const blocked: string[] = [];
  page.on("console", (m) => {
    if (m.type() === "error" && /Content Security Policy/i.test(m.text())) blocked.push(m.text());
  });
  await signIn(page);
  await page.getByRole("button", { name: "Menu", exact: true }).click();
  const drawer = page.getByRole("dialog", { name: "Menu" });
  await drawer.getByRole("link", { name: "Settings" }).click();
  await expect(page.getByRole("heading", { name: "Audit log" })).toBeVisible();
  await expect(drawer).toBeHidden();
  expect(blocked, "the CSP blocked part of the app").toEqual([]);
});
