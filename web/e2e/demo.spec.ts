import { expect, request, test } from "@playwright/test";

// Demo tenant: "Enter demo" creates an anonymous guest who can play right away; the hint lamp lights up on the
// correct answer after 3 s. The test tenant is created (and filled with demo data) once via the super admin API.
const SLUG = "e2e-demo";

test.beforeAll(async ({ baseURL }) => {
  const ctx = await request.newContext({ baseURL });
  const users = await (await ctx.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await ctx.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  const tenants = (await (await ctx.get("/api/admin/tenants")).json()).tenants as { id: string; slug: string; counts?: { users: number } }[];
  let tn = tenants.find((x) => x.slug === SLUG);
  if (!tn) {
    const res = await ctx.post("/api/admin/tenants", { data: { name: "E2E Demo", slug: SLUG, edition: "company", emailDomains: [], status: "active",
      settings: { demo: true, dailyQuestionLimit: 0 } } });
    expect(res.ok(), await res.text()).toBeTruthy();
    tn = await res.json();
  }
  if ((tn!.counts?.users ?? 0) < 50) {
    const res = await ctx.post(`/api/admin/tenants/${tn!.id}/demo-data`, { timeout: 120_000 });
    expect(res.ok(), await res.text()).toBeTruthy();
  }
  await ctx.dispose();
});

test("enter demo as guest, play, hint lamp shows the correct answer", async ({ page }) => {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto(`/login/${SLUG}`);
  // Only the demo button – no SSO redirect, no email form
  await expect(page.getByTestId("demo-enter")).toBeVisible();
  await expect(page.getByRole("textbox")).toHaveCount(0);
  await page.getByTestId("demo-enter").click();
  await expect(page.getByTestId("play-button")).toBeVisible();

  const me = await (await page.request.get("/api/me")).json();
  expect(me.user.guest).toBe(true);
  expect(me.user.email).toBe("");
  expect(me.user.displayName).toMatch(/^(Gast|Guest) \d{4}$/);

  await page.getByTestId("play-button").click();
  await expect(page.getByTestId("question-text")).toBeVisible();
  await expect(page.getByTestId("hint-lamp")).toHaveCount(0); // not before 3 s
  const lamp = page.getByTestId("hint-lamp");
  await expect(lamp).toHaveCount(1, { timeout: 8_000 });
  // The lamp sits inside the correct option → click that option
  const option = page.locator('[data-testid^="option-"]').filter({ has: lamp });
  await option.click();
  await expect(page.getByTestId("result")).toBeVisible();
  await expect(page.getByTestId("result")).toContainText(/Richtig|Correct/);
  // Guests are never part of the questions → general questions only (allowed without a personal one first)
  const el = await (await page.request.get("/api/questions/eligibility")).json();
  expect(el.guest).toBe(true);
  expect(el.generalAllowed).toBe(true);
});
