import { expect, test, type Page } from "@playwright/test";
import { familyState, mockFamily } from "./family-fixture";

// "Wer bist du?" after joining via a personal invitation link: creating yourself asks "Wie bist du mit … verwandt?"
// with the inviter (/me family.inviter) preselected; the relation is sent with the create request, "Überspringen"
// sends none, relation errors are shown in the section. Mocked family API (e2e/family-fixture.ts).
test.afterEach(async ({ page }) => { await page.unrouteAll({ behavior: "ignoreErrors" }); });
test.use({ viewport: { width: 390, height: 844 } });

const INVITER = { personId: "p-klaus", name: "Klaus Hoffmann", gender: "m" };

async function setup(page: Page, opts: { inviter?: boolean; createError?: string } = {}) {
  const users = await (await page.request.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await page.request.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); sessionStorage.setItem("tg_family_landed", "1"); } catch { /* ignore */ } });
  const s = familyState();
  await mockFamily(page, s, { personId: null });
  const sent: Record<string, unknown>[] = [];
  // later routes win: /me with the inviter, POST /persons (self) recording the body
  await page.route("**/api/me", async (route) => {
    const me = await (await route.fetch()).json();
    me.tenant.edition = "family";
    me.family = { personId: null, todos: 0, canContribute: true, ...(opts.inviter === false ? {} : { inviter: INVITER }) };
    me.profileComplete = true;
    me.user.displayName = "Lena Hoffmann"; me.user.givenName = "Lena"; me.user.surname = "Hoffmann"; me.user.photo = null;
    await route.fulfill({ contentType: "application/json", body: JSON.stringify(me) });
  });
  await page.route("**/api/family/persons", async (route) => {
    if (route.request().method() !== "POST") return route.fallback();
    const b = route.request().postDataJSON() as Record<string, unknown>;
    sent.push(b);
    if (opts.createError && b.relation) return route.fulfill({ status: 409, contentType: "application/json", body: JSON.stringify({ error: opts.createError }) });
    await route.fulfill({ status: 201, contentType: "application/json", body: JSON.stringify({ person: { id: "p-me", kind: "person", displayName: "Lena Hoffmann",
      givenName: "Lena", surname: "Hoffmann", gender: b.gender }, points: 0, reason: "self" }) });
  });
  await page.goto("/profile/edit");
  await expect(page.getByTestId("who-are-you")).toBeVisible();
  await page.getByTestId("who-new").click();
  return sent;
}

test("invitee: inviter preselected → 'Tochter' → create sends the relation", async ({ page }, info) => {
  const sent = await setup(page);
  await expect(page.getByTestId("who-rel-title")).toHaveText("Wie bist du mit Klaus Hoffmann verwandt?");
  await expect(page.getByTestId("who-rel-other")).toHaveValue("Klaus Hoffmann");
  await page.getByTestId("rel-daughter").click();
  await expect(page.getByTestId("who-rel-sentence")).toHaveText("Du bist die Tochter von Klaus Hoffmann.");
  // the chip presets the gender: only female chips are left
  await expect(page.getByTestId("rel-son")).toHaveCount(0);
  await page.getByTestId("who-relation").scrollIntoViewIfNeeded();
  await page.waitForTimeout(300);
  await page.screenshot({ path: info.outputPath("who-relation-390.png"), fullPage: true });
  await page.getByTestId("who-create").click();
  await expect.poll(() => sent.length).toBe(1);
  expect(sent[0]).toMatchObject({ self: true, givenName: "Lena", surname: "Hoffmann", gender: "f", relation: { kind: "daughter", otherId: "p-klaus" } });
});

test("invitee: 'Überspringen' creates the own person without a relation", async ({ page }) => {
  const sent = await setup(page);
  await page.getByTestId("rel-daughter").click();
  await page.getByTestId("who-rel-skip").click();
  await expect(page.getByTestId("who-rel-sentence")).toHaveCount(0);
  await expect(page.getByTestId("who-rel-add")).toBeVisible();
  await page.getByTestId("who-create").click();
  await expect.poll(() => sent.length).toBe(1);
  expect(sent[0].self).toBe(true);
  expect(sent[0]).not.toHaveProperty("relation");
});

test("relation errors are shown in the relation section", async ({ page }) => {
  const sent = await setup(page, { createError: "close_kin" });
  await page.getByTestId("rel-son").click();
  await page.getByTestId("who-create").click();
  await expect(page.getByTestId("who-rel-error")).toBeVisible();
  await expect(page.getByTestId("who-error")).toHaveCount(0);
  expect(sent[0]).toMatchObject({ gender: "m", relation: { kind: "son", otherId: "p-klaus" } });
});

test("without an inviter the relation section is optional with an empty picker", async ({ page }) => {
  const sent = await setup(page, { inviter: false });
  await expect(page.getByTestId("who-rel-title")).toHaveText("Wie bist du mit deiner Familie verbunden?");
  await expect(page.getByTestId("who-rel-other")).toHaveValue("");
  await page.getByTestId("who-create").click();
  await expect.poll(() => sent.length).toBe(1);
  expect(sent[0]).not.toHaveProperty("relation");
});
