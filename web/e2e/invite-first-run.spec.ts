import { expect, request, test } from "@playwright/test";

// New member via a personal invitation link (real API): "Sofort spielen" → profile completion (birth date, gender
// missing) → "Loslegen" must land on the home page and stay there (regression: it bounced back to /profile/edit).
// Own non-demo family tenant; the platform admin creates the person + login and copies the invitation link.
const SLUG = "e2e-family-invite";

let tenantId = "";
test.beforeAll(async ({ baseURL }) => {
  const ctx = await request.newContext({ baseURL });
  const users = await (await ctx.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await ctx.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  const tenants = (await (await ctx.get("/api/admin/tenants")).json()).tenants as { id: string; slug: string }[];
  let tn = tenants.find((x) => x.slug === SLUG);
  if (!tn) {
    const res = await ctx.post("/api/admin/tenants", { data: { name: "E2E Familie Einladung", slug: SLUG, edition: "family", emailDomains: [], status: "invite",
      plan: "unlimited", settings: { authMode: "manual", dailyQuestionLimit: 0 } } });
    expect(res.ok(), await res.text()).toBeTruthy();
    tn = await res.json();
  }
  tenantId = tn!.id;
  await ctx.dispose();
});

test("invitation → play now → complete the profile → home page", async ({ browser, baseURL }) => {
  const admin = await request.newContext({ baseURL });
  const users = await (await admin.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await admin.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  const name = "Neu" + Math.random().toString(36).slice(2, 8);
  const res = await admin.post(`/api/admin/users?tenant=${tenantId}`, { data: {
    givenName: name, surname: "Einladung", email: `${name}@invite.test`, role: "player", copyLink: true, lang: "de" } });
  expect(res.ok(), await res.text()).toBeTruthy();
  const link = new URL((await res.json()).link as string);
  await admin.dispose();

  const ctx = await browser.newContext({ locale: "de-DE" });
  const page = await ctx.newPage();
  await page.goto(link.pathname);
  await page.getByTestId("invite-play").click();
  await expect(page).toHaveURL(/\/profile\/edit/, { timeout: 20_000 });
  await page.getByTestId("gender-m").click();
  await page.getByRole("textbox", { name: "Geburtsdatum" }).fill("10.03.1980");
  await page.getByRole("button", { name: /loslegen/i }).dispatchEvent("click"); // dev-server badge may cover it
  await expect(page).toHaveURL(/\/$/, { timeout: 10_000 });
  await page.waitForTimeout(2_000); // no bounce back to the profile form
  await expect(page).toHaveURL(/\/$/);
  await expect(page.getByTestId("hero")).toBeVisible();
  await ctx.close();
});
