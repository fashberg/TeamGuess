import { expect, test } from "@playwright/test";

// "Work profile" hint below the SSO login: only on Android, collapsed by default, unfolded after a login error;
// the copy button puts the site's address on the clipboard. Uses the SSO test tenant "e2e-sso" (global setup).

const ANDROID = "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Mobile Safari/537.36";
const IPHONE = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1";

test.describe("android", () => {
  test.use({ userAgent: ANDROID, permissions: ["clipboard-read", "clipboard-write"] });

  test("after a login error the hint is unfolded and copies the link", async ({ page }) => {
    await page.goto("/login/e2e-sso?error=login_failed");
    await expect(page.getByTestId("work-profile-hint")).toBeVisible();
    await expect(page.getByTestId("work-profile-body")).toBeVisible();
    const origin = new URL(page.url()).origin;
    await expect(page.getByTestId("work-profile-url")).toHaveText(origin);
    await page.screenshot({ path: "../e2e-results/work-profile-hint.png", fullPage: true });
    await page.getByTestId("work-profile-copy").click();
    await expect(page.getByTestId("work-profile-copy")).toContainText(/kopiert|copied/);
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(origin);
    await page.getByTestId("work-profile-toggle").click();
    await expect(page.getByTestId("work-profile-body")).toBeHidden();
  });

  test("without an error it starts collapsed (email form on /login)", async ({ page }) => {
    await page.goto("/login");
    await expect(page.getByTestId("work-profile-hint")).toBeVisible();
    await expect(page.getByTestId("work-profile-body")).toBeHidden();
    await page.getByTestId("work-profile-toggle").click();
    await expect(page.getByTestId("work-profile-body")).toBeVisible();
  });
});

test.describe("not android", () => {
  test.use({ userAgent: IPHONE });

  test("no hint", async ({ page }) => {
    await page.goto("/login/e2e-sso?error=login_failed");
    await expect(page.getByRole("link", { name: /Microsoft|erneut|again/i }).first()).toBeVisible();
    await expect(page.getByTestId("work-profile-hint")).toHaveCount(0);
  });
});
