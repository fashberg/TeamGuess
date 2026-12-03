import { expect, test } from "@playwright/test";

// Already signed in: the login pages (/login, /login/<own tenant>) go straight to the start page; /login/local stays.

test("signed-in users are redirected from the login page to /", async ({ page }) => {
  const users = await (await page.request.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await page.request.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  await page.goto("/login");
  await expect(page).toHaveURL(/\/$/);
  await page.goto("/login/demo");
  await expect(page).toHaveURL(/\/$/);
  await page.goto("/login/local");
  await expect(page).toHaveURL(/\/login\/local$/);
});

test("signed-out users still see the login page", async ({ page }) => {
  await page.goto("/login/demo");
  await expect(page).toHaveURL(/\/login\/demo$/);
  await expect(page.getByRole("heading", { name: "Demo GmbH" })).toBeVisible();
});
