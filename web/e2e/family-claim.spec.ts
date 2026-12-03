import { expect, request, test, type APIRequestContext, type Page } from "@playwright/test";

// Family onboarding against the real API: a fresh login whose name matches an imported person is asked
// "Bist du …?" – yes claims the person (merging the unused login created by the import), no continues
// with creating a new person. Own non-demo family tenant (admins can create logins there).
const SLUG = "e2e-family-claim";
const SHOT_DIR = process.env.CLAIM_SHOT_DIR;

async function superAdmin(baseURL?: string) {
  const ctx = await request.newContext({ baseURL });
  const users = await (await ctx.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await ctx.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  return ctx;
}

// letters only: name matching folds digits away, so "Claimtest123" and "Claimtest456" would be the same name
const rndName = (prefix: string) => prefix + Array.from({ length: 8 }, () => "bcdfghjklmnprstvwz"[Math.floor(Math.random() * 18)]).join("");

let tenantId = "";
test.beforeAll(async ({ baseURL }) => {
  const ctx = await superAdmin(baseURL);
  const tenants = (await (await ctx.get("/api/admin/tenants")).json()).tenants as { id: string; slug: string; edition?: string }[];
  if (!tenants.some((t) => t.edition !== undefined)) { await ctx.dispose(); return; } // backend without family edition
  let tn = tenants.find((x) => x.slug === SLUG);
  if (!tn) {
    const res = await ctx.post("/api/admin/tenants", { data: { name: "E2E Familie Claim", slug: SLUG, edition: "family", emailDomains: [], status: "invite",
      plan: "unlimited", settings: { authMode: "manual", dailyQuestionLimit: 0 } } });
    expect(res.ok(), await res.text()).toBeTruthy();
    tn = await res.json();
  }
  tenantId = tn!.id;
  await ctx.dispose();
});

test.beforeEach(() => { test.skip(!tenantId, "backend without family edition"); });

/** Imported family: "<given> <surname>" (born 1979, Kassel) with father "Herbert <surname>". */
async function importPerson(admin: APIRequestContext, given: string, surname: string, opts: { unusedLogin?: string } = {}) {
  const q = `?tenant=${tenantId}`;
  let res = await admin.post(`/api/admin/family/persons${q}`, { data: { kind: "person", givenName: given, surname, gender: "f", birthDate: "1979-03-04", residence: "Kassel" } });
  expect(res.ok(), await res.text()).toBeTruthy();
  const id = (await res.json()).person.id as string;
  res = await admin.post(`/api/admin/family/persons${q}`, { data: { kind: "person", givenName: "Herbert", surname, gender: "m", birthDate: "1950-01-10",
    relation: { kind: "father", otherId: id } } });
  expect(res.ok(), await res.text()).toBeTruthy();
  if (opts.unusedLogin) { // like `server import-family` with emails: a login that has never been used
    res = await admin.post(`/api/admin/family/persons/${id}/link${q}`, { data: { email: opts.unusedLogin } });
    expect(res.ok(), await res.text()).toBeTruthy();
  }
  return id;
}

/** A fresh login (player) without a family person in the claim tenant, logged in via dev login. */
async function freshLogin(page: Page, admin: APIRequestContext, given: string, surname: string) {
  const email = `claim-${Date.now()}-${Math.floor(Math.random() * 1e6)}@e2e.test`;
  const res = await admin.post(`/api/admin/users?tenant=${tenantId}`, { data: { givenName: given, surname, email, role: "player",
    jobTitle: "-", department: "-", location: "-" } }); // admin create still requires the company profile fields
  expect(res.ok(), await res.text()).toBeTruthy();
  const user = await res.json();
  const userId = (user.user?.id ?? user.id) as string;
  // admin-created logins in family tenants get their own person right away; detach and drop it so the login is
  // "fresh" like a self-registered one (no person yet → "Wer bist du?" / "Bist du …?")
  const rows = (await (await admin.get(`/api/admin/family/persons?tenant=${tenantId}`)).json()).persons as { id: string; email?: string }[];
  const own = rows.find((r) => r.email === email);
  if (own) {
    let r = await admin.post(`/api/admin/family/persons/${own.id}/link?tenant=${tenantId}`, { data: { userId: null } });
    expect(r.ok(), await r.text()).toBeTruthy();
    r = await admin.delete(`/api/admin/family/persons/${own.id}?tenant=${tenantId}`);
    expect(r.ok(), await r.text()).toBeTruthy();
  }
  await page.request.post("/api/auth/dev/login", { data: { tenant: SLUG, userId } });
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* ignore */ } });
  return userId;
}

test("login with the name of an imported person: 'Bist du …?' → yes claims it (unused login merged)", async ({ page, baseURL }) => {
  const admin = await superAdmin(baseURL);
  const surname = rndName("Claim");
  const unused = `kornelia.${Date.now()}@e2e.test`;
  const personId = await importPerson(admin, "Kornelia", surname, { unusedLogin: unused });
  await page.setViewportSize({ width: 390, height: 844 });
  await freshLogin(page, admin, "kornelia", surname.toUpperCase()); // case-insensitive match
  await page.goto("/profile/edit");
  const card = page.getByTestId("claim-ask");
  await expect(card).toBeVisible();
  await expect(page.getByTestId("claim-ask-title")).toHaveText(`Bist du Kornelia ${surname}?`);
  await expect(page.getByTestId("claim-ask-facts")).toContainText("1979");
  await expect(page.getByTestId("claim-ask-hint")).toHaveText(`Tochter von Herbert ${surname}`);
  if (SHOT_DIR) {
    for (const scheme of ["light", "dark"] as const) {
      await page.emulateMedia({ colorScheme: scheme });
      await page.evaluate((s) => document.documentElement.setAttribute("data-mui-color-scheme", s), scheme).catch(() => undefined);
      await page.waitForTimeout(250);
      await page.screenshot({ path: `${SHOT_DIR}/claim-ask-390-${scheme}.png`, fullPage: true });
    }
  }
  await page.getByTestId("claim-yes").click();
  await expect(card).toHaveCount(0);
  await expect.poll(async () => (await (await page.request.get("/api/me")).json()).family?.personId).toBe(personId);
  // the person form of the claimed person follows (birth date taken from the import)
  await expect(page.getByTestId("who-are-you")).toHaveCount(0);
  // the unused login is gone: the admin person row now shows the caller's login
  const rows = (await (await admin.get(`/api/admin/family/persons?tenant=${tenantId}`)).json()).persons as { id: string; email: string }[];
  expect(rows.find((r) => r.id === personId)?.email).not.toBe(unused);
  await admin.dispose();
});

test("'Nein, weiter' continues creating a new person", async ({ page, baseURL }) => {
  const admin = await superAdmin(baseURL);
  const surname = rndName("Claim");
  const imported = await importPerson(admin, "Theodora", surname);
  await freshLogin(page, admin, "Neu", rndName("Nutzer"));
  await page.goto("/profile/edit");
  await expect(page.getByTestId("who-are-you")).toBeVisible();
  await expect(page.getByTestId("claim-ask")).toHaveCount(0); // own name matches nobody
  await page.getByTestId("who-new").click();
  await page.getByTestId("who-given").fill("Theodora");
  await page.getByTestId("who-surname").fill(surname.toLowerCase());
  await page.getByTestId("who-create").click();
  await expect(page.getByTestId("claim-ask")).toBeVisible();
  await expect(page.getByTestId("claim-ask-title")).toHaveText(`Bist du Theodora ${surname}?`);
  await page.getByTestId("claim-no").click();
  await expect(page.getByTestId("who-are-you")).toHaveCount(0); // new person created → person form
  const me = await (await page.request.get("/api/me")).json();
  expect(me.family?.personId).toBeTruthy();
  expect(me.family.personId).not.toBe(imported);
  await admin.dispose();
});

test("invite link (?ref=) opens the new-account step directly", async ({ page }) => {
  await page.goto(`/login/${SLUG}?ref=abcdefgh`);
  await expect(page.getByText("Schön, dass du dabei bist!")).toBeVisible();
  await expect(page.getByText("Willkommen!")).toBeVisible();
});
