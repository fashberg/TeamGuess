import { expect, request, test, type APIRequestContext, type Page } from "@playwright/test";

// Family moderation queue (Admin → Moderation in family tenants), against the real API in an own family tenant:
// a player adds a person with a relation → the moderator sees both entries with links to the persons and the tab
// badge → approve removes the relation from the queue; reject removes the new person (and its relation).

const SLUG = "e2e-family-mod";

async function superAdmin(baseURL?: string) {
  const ctx = await request.newContext({ baseURL });
  const users = await (await ctx.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await ctx.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  return ctx;
}

/** The family tenant with a player and a moderator (created once, reused across runs). */
async function setup(baseURL?: string) {
  const sa = await superAdmin(baseURL);
  const tenants = (await (await sa.get("/api/admin/tenants")).json()).tenants as { id: string; slug: string }[];
  let tn = tenants.find((x) => x.slug === SLUG);
  if (!tn) {
    const res = await sa.post("/api/admin/tenants", { data: { name: "E2E Familien-Moderation", slug: SLUG, edition: "family", emailDomains: [],
      status: "invite", plan: "unlimited", settings: { authMode: "manual", dailyQuestionLimit: 0 } } });
    expect(res.ok(), await res.text()).toBeTruthy();
    tn = await res.json();
  }
  const ensureUser = async (given: string, surname: string, role: string) => {
    const found = (await (await sa.get(`/api/auth/dev/users?tenant=${SLUG}&q=${given}`)).json()).users as { id: string }[];
    if (found.length) return found[0].id;
    const res = await sa.post(`/api/admin/users?tenant=${tn!.id}`, { data: { givenName: given, surname, email: `${given.toLowerCase()}@${SLUG}.test`, role } });
    expect(res.ok(), await res.text()).toBeTruthy();
    return (await res.json()).id as string;
  };
  const player = await ensureUser("Paula", "Moderat", "player");
  const moderator = await ensureUser("Mona", "Moderat", "moderator");
  await sa.dispose();
  return { tenantId: tn!.id, player, moderator };
}

async function devLogin(ctx: APIRequestContext | Page["request"], userId: string) {
  const res = await ctx.post("/api/auth/dev/login", { data: { tenant: SLUG, userId } });
  expect(res.ok(), await res.text()).toBeTruthy();
}

/** The player adds "<given> Neu<n>" as her child; returns her person, the new person and the relation. */
async function playerAddsChild(baseURL: string | undefined, player: string, given: string) {
  const ctx = await request.newContext({ baseURL });
  await devLogin(ctx, player);
  const me = await (await ctx.get("/api/me")).json();
  let self = me.family?.personId as string | null;
  if (!self) {
    const r = await ctx.post("/api/family/persons", { data: { self: true, givenName: "Paula", surname: "Moderat", gender: "f" } });
    expect(r.ok(), await r.text()).toBeTruthy();
    self = (await r.json()).person.id;
  }
  const surname = `Neu${Date.now() % 1_000_000}`;
  const r = await ctx.post("/api/family/persons", { data: { givenName: given, surname, gender: "m", relation: { kind: "child", otherId: self } } });
  expect(r.ok(), await r.text()).toBeTruthy();
  const body = await r.json();
  await ctx.dispose();
  return { self: self!, person: body.person.id as string, relation: body.relation.id as string, name: `${given} ${surname}` };
}

async function moderatorPage(page: Page, moderator: string) {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* ignore */ } });
  await devLogin(page.request, moderator);
  // family onboarding ("Wer bist du?") comes first for members without an own person
  const me = await (await page.request.get("/api/me")).json();
  if (!me.family?.personId) {
    const r = await page.request.post("/api/family/persons", { data: { self: true, givenName: "Mona", surname: "Moderat", gender: "f", birthDate: "1975-03-04" } });
    expect(r.ok(), await r.text()).toBeTruthy();
  } else if (!me.profileComplete) {
    const r = await page.request.put(`/api/family/persons/${me.family.personId}`, { data: { birthDate: "1975-03-04" } });
    expect(r.ok(), await r.text()).toBeTruthy();
  }
}

test("moderator approves a new relation: listed with links to both persons, gone after Bestätigen", async ({ page, baseURL }) => {
  const { player, moderator } = await setup(baseURL);
  const added = await playerAddsChild(baseURL, player, "Klaus");
  await moderatorPage(page, moderator);
  await page.goto("/admin/moderation");
  await expect(page.getByTestId("moderation-tab-badge")).toBeVisible();
  const rel = page.locator(`[data-testid="family-mod-item"][data-id="${added.relation}"]`);
  await expect(rel.getByTestId("family-mod-text")).toHaveText(`Paula Moderat hat eingetragen: Paula Moderat ist die Mutter von ${added.name}.`);
  await expect(rel).toContainText("Eingetragen von Paula Moderat");
  const links = rel.getByTestId("family-mod-person-link");
  await expect(links).toHaveCount(2);
  await expect(links.nth(0)).toHaveAttribute("href", `/family/${added.self}`);
  await expect(links.nth(1)).toHaveAttribute("href", `/family/${added.person}`);
  const person = page.locator(`[data-testid="family-mod-item"][data-id="${added.person}"]`);
  await expect(person).toContainText(`${added.name} (neue Person)`);

  await rel.getByTestId("family-mod-approve").click();
  await expect(page.getByText("Eintrag bestätigt.")).toBeVisible();
  await expect(rel).toHaveCount(0);
  await expect(person).toHaveCount(1); // the person is a separate entry
  await person.getByTestId("family-mod-approve").click();
  await expect(person).toHaveCount(0);
});

test("moderator rejects a new person: entry and its relation disappear", async ({ page, baseURL }) => {
  const { player, moderator } = await setup(baseURL);
  const added = await playerAddsChild(baseURL, player, "Udo");
  await moderatorPage(page, moderator);
  await page.goto("/admin/moderation");
  const person = page.locator(`[data-testid="family-mod-item"][data-id="${added.person}"]`);
  const rel = page.locator(`[data-testid="family-mod-item"][data-id="${added.relation}"]`);
  await expect(person).toBeVisible();
  await expect(rel).toBeVisible();
  // rejecting asks for a reason: no accidental rejects
  await person.getByTestId("family-mod-reject").click();
  const dialog = page.getByTestId("family-mod-reject-dialog");
  await expect(dialog.getByTestId("family-mod-reject-confirm")).toBeDisabled();
  await dialog.getByTestId("family-mod-reason").fill("Gibt es nicht");
  await dialog.getByTestId("family-mod-reject-confirm").click();
  await expect(page.getByText("Eintrag abgelehnt und entfernt.")).toBeVisible();
  await expect(person).toHaveCount(0);
  await expect(rel).toHaveCount(0); // relations of a rejected person go with it
  // listed under "Rejected" with the reason
  const rejected = page.getByTestId("family-mod-rejected-item").filter({ hasText: "Udo" });
  await expect(rejected.getByTestId("family-mod-rejected-reason")).toContainText("Gibt es nicht");

  // the player's person page no longer shows the rejected child
  const ctx = await request.newContext({ baseURL });
  await devLogin(ctx, player);
  const detail = await (await ctx.get(`/api/family/persons/${added.self}`)).json();
  expect((detail.relatives?.children ?? []).map((p: { id: string }) => p.id)).not.toContain(added.person);
  await ctx.dispose();

  // undo: restore puts the person back into the queue
  await rejected.getByTestId("family-mod-restore").click();
  await expect(page.getByText("Ablehnung rückgängig gemacht – der Eintrag ist wieder offen.")).toBeVisible();
  await expect(person).toBeVisible();
  await expect(rejected).toHaveCount(0);
});
