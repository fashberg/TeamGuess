import { expect, test } from "@playwright/test";

// Super admin "sudo": impersonate from the user list → green frame + admin avatar in the app bar → click ends it.
test("super admin impersonates a player and returns", async ({ page }) => {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill("Sam Admin");
  await page.getByTestId("dev-user").filter({ hasText: "Sam Admin" }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
  const before = await page.evaluate(() => document.documentElement.clientWidth);

  await page.goto("/admin/users");
  const button = page.getByTestId("impersonate-user").first();
  await expect(button).toBeVisible();
  await button.click();
  await page.waitForURL((u) => u.pathname === "/");
  await expect(page.getByTestId("impersonation-frame")).toBeVisible();
  await expect(page.getByTestId("end-impersonation")).toBeVisible();
  // the frame is an overlay: the page keeps its width
  expect(await page.evaluate(() => document.documentElement.clientWidth)).toBe(before);
  const me = await (await page.request.get("/api/me")).json();
  expect(me.impersonation?.name).toBe("Sam Admin");
  expect(me.user.displayName).not.toBe("Sam Admin");
  await page.screenshot({ path: "../e2e-results/impersonation.png" });
  await page.getByTestId("account-menu-button").click();
  await expect(page.getByTestId("account-menu-impersonation")).toContainText(me.user.displayName);
  await page.keyboard.press("Escape");

  await page.getByTestId("end-impersonation").click();
  await page.waitForURL((u) => u.pathname.startsWith("/admin"));
  await expect(page.getByTestId("impersonation-frame")).toHaveCount(0);
  const back = await (await page.request.get("/api/me")).json();
  expect(back.user.displayName).toBe("Sam Admin");
  expect(back.impersonation).toBeNull();
});
