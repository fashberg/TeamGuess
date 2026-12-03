import { expect, test } from "@playwright/test";

// Staff always see the shield in the header: dashed with the to-do count while admin mode is off; a click switches
// admin mode on and opens the admin area.
test("header shield: dashed while admin mode is off, click switches it on", async ({ page }) => {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill("Admin");
  await page.getByTestId("dev-user").filter({ hasText: "Admin" }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
  const todos = (await (await page.request.get("/api/me/admin-todos")).json()).todos as number;
  await page.request.put("/api/me/admin-mode", { data: { on: false } });
  await page.reload();
  const shield = page.getByTestId("header-admin");
  await expect(shield).toHaveAttribute("data-admin-mode", "off");
  if (todos > 0) await expect(page.getByTestId("header-admin-badge")).toContainText(String(Math.min(todos, 99)).slice(0, 2));
  if (process.env.OUT) await page.screenshot({ path: process.env.OUT, clip: { x: 0, y: 0, width: page.viewportSize()!.width, height: 80 } });
  await shield.click();
  await expect(page).toHaveURL(/\/admin/);
  await expect(page.getByTestId("header-admin")).toHaveAttribute("data-admin-mode", "on");
  expect((await (await page.request.get("/api/me")).json()).adminMode.on).toBe(true);
});
