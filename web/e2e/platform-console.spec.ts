import { expect, test, type Page } from "@playwright/test";

// The e2e servers run in single mode; the host mode and the passkey flag come from /api/auth/config, so they are
// patched here to check the frontend behaviour of subdomain mode (admin host = platform console) and of passkeys.
async function patchConfig(page: Page, patch: Record<string, unknown>) {
  await page.route("**/api/auth/config", async (route) => {
    const res = await route.fetch();
    route.fulfill({ response: res, json: { ...(await res.json()), ...patch } });
  });
}

test("passkey sign-in button only when the backend offers passkeys", async ({ page }) => {
  await patchConfig(page, { passkeys: false });
  await page.goto("/login/local");
  await expect(page.getByTestId("admin-login")).toBeVisible();
  await expect(page.getByTestId("passkey-login-button")).toHaveCount(0);

  await page.unroute("**/api/auth/config");
  await patchConfig(page, { passkeys: true });
  await page.reload();
  await expect(page.getByTestId("passkey-login-button")).toBeVisible();
  // the password stays available as fallback, the username field offers passkeys via autofill
  await expect(page.getByTestId("admin-password")).toBeVisible();
  await expect(page.getByTestId("admin-login")).toHaveAttribute("autocomplete", "username webauthn");
});

test("admin host is a platform console: Admin | Statistics | Profile, no game", async ({ page }) => {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill("Sam Admin");
  await page.getByTestId("dev-user").filter({ hasText: "Sam Admin" }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();

  await patchConfig(page, { host: { mode: "admin", baseDomain: "lvh.me", tenant: null, unknownTenant: false } });
  await page.goto("/admin");
  await expect(page.getByTestId("nav-admin")).toBeVisible();
  await expect(page.getByTestId("nav-statistics")).toBeVisible();
  await expect(page.getByTestId("nav-profile")).toBeVisible();
  await expect(page.getByTestId("nav-play")).toHaveCount(0);
  // platform tabs only, no tenant picker; tenants can be opened on their own host
  await expect(page.getByTestId("admin-tab-tenants")).toBeVisible();
  await expect(page.getByTestId("admin-tab-users")).toHaveCount(0);
  await expect(page.getByTestId("admin-tab-questions")).toHaveCount(0);
  await expect(page.getByTestId("enter-tenant-demo")).toBeVisible();

  await page.getByTestId("nav-statistics").click();
  await page.waitForURL((u) => u.pathname === "/admin/overview");

  // game routes redirect to the console
  await page.goto("/play");
  await page.waitForURL((u) => u.pathname === "/admin");
  await page.goto("/leaderboard");
  await page.waitForURL((u) => u.pathname === "/admin");
  await page.screenshot({ path: "../e2e-results/platform-console.png" });
});

test("passkey suggestion: the action jumps to the passkey section and opens the add form; dismissal is remembered", async ({ page }) => {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await patchConfig(page, { passkeys: true });
  await page.route("**/api/me/security", (r) => r.fulfill({ json: { hasPassword: true, totpEnabled: false, totpRequired: false, authMode: "manual", passkeys: true } }));
  await page.route("**/api/me/passkeys", (r) => r.fulfill({ json: { passkeys: [] } }));
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill("Sam Admin");
  await page.getByTestId("dev-user").filter({ hasText: "Sam Admin" }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
  await page.evaluate(() => sessionStorage.setItem("tg_passkey_offer", "1")); // as after a password login
  await page.reload();
  await page.getByTestId("passkey-offer-action").click();
  await expect(page).toHaveURL(/\/settings#passkeys$/); // the one-shot parameter is gone again
  await expect(page.getByTestId("passkey-name")).toBeVisible();
  await expect(page.getByTestId("passkey-name")).toBeInViewport();
  // acted on → not suggested again
  await page.goto("/");
  await expect(page.getByTestId("play-button")).toBeVisible();
  await expect(page.getByTestId("passkey-offer")).toHaveCount(0);
});
