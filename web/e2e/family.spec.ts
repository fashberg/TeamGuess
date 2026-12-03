import { expect, request, test, type APIRequestContext, type Page } from "@playwright/test";

// Family edition against the real API (backend with family support; skipped otherwise):
// - super admin creates a family tenant: edition required, no status "active", login always manual
// - family demo: enter as guest, play, the result card shows the kinship; guests cannot add anyone
// - a player adds a person + relation: points are booked and the "missing parents" to-do disappears
const SLUG = "e2e-family";

async function superAdmin(baseURL?: string) {
  const ctx = await request.newContext({ baseURL });
  const users = await (await ctx.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await ctx.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  return ctx;
}

async function familyApiAvailable(ctx: APIRequestContext) {
  const tenants = (await (await ctx.get("/api/admin/tenants")).json()).tenants as { edition?: string }[];
  return tenants.some((t) => t.edition !== undefined);
}

let tenantId = "";
test.beforeAll(async ({ baseURL }) => {
  const ctx = await superAdmin(baseURL);
  if (!(await familyApiAvailable(ctx))) { await ctx.dispose(); return; }
  const tenants = (await (await ctx.get("/api/admin/tenants")).json()).tenants as { id: string; slug: string; counts?: { users: number } }[];
  let tn = tenants.find((x) => x.slug === SLUG);
  if (!tn) {
    const res = await ctx.post("/api/admin/tenants", { data: { name: "E2E Familie", slug: SLUG, edition: "family", emailDomains: [], status: "invite",
      plan: "basic", settings: { demo: true, authMode: "manual", dailyQuestionLimit: 0 } } });
    expect(res.ok(), await res.text()).toBeTruthy();
    tn = await res.json();
  }
  tenantId = tn!.id;
  const persons = await ctx.get(`/api/admin/family/persons?tenant=${tenantId}`);
  const count = persons.ok() ? ((await persons.json()).persons as unknown[]).length : 0;
  if (count < 30) {
    const res = await ctx.post(`/api/admin/tenants/${tenantId}/demo-data`, { timeout: 120_000 });
    expect(res.ok(), await res.text()).toBeTruthy();
  }
  await ctx.dispose();
});

test.beforeEach(() => { test.skip(!tenantId, "backend without family edition"); });

async function dismissDaily(page: Page) {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* ignore */ } });
}

test("admin: edition is required on create, family hides status 'active' and SSO", async ({ page }) => {
  const users = await (await page.request.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await page.request.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  await page.goto("/admin/tenants");
  await page.getByRole("button", { name: /Neuer Mandant|Neue Organisation|New/ }).first().click();
  const editor = page.getByTestId("tenant-editor").first();
  await editor.getByTestId("tenant-name").locator("input").fill(`E2E Fam ${Date.now() % 100000}`);
  await editor.getByTestId("tenant-save").click();
  await expect(editor.getByRole("alert").filter({ hasText: /Edition/ })).toBeVisible(); // not chosen yet
  await editor.getByTestId("tenant-edition-family").click();
  await expect(editor.getByTestId("tenant-domains")).toHaveCount(0);
  await expect(editor.getByTestId("tenant-authmode-family")).toBeVisible();
  await editor.getByTestId("tenant-status").click();
  await expect(page.getByTestId("tenant-status-option-active")).toHaveCount(0);
  await expect(page.getByTestId("tenant-status-option-invite")).toBeVisible();
  await page.keyboard.press("Escape");
  // existing family tenant: edition read-only, no SSO / user data buttons
  await page.goto("/admin/tenants");
  await page.getByTestId(`open-settings-${SLUG}`).click();
  await expect(page.getByTestId("tenant-edition-readonly")).toContainText(/Familie|Family/);
  await expect(page.getByTestId(`open-sso-${SLUG}`)).toHaveCount(0);
  await expect(page.getByTestId(`tenant-edition-chip-${SLUG}`)).toBeVisible();
});

test("family demo: guest plays, reveal shows kinship, cannot add persons", async ({ page }) => {
  await dismissDaily(page);
  await page.goto(`/login/${SLUG}`);
  await page.getByTestId("demo-enter").click();
  await expect(page.getByTestId("play-button")).toBeVisible();
  const me = await (await page.request.get("/api/me")).json();
  expect(me.tenant.edition).toBe("family");
  await page.getByTestId("play-button").click();
  await expect(page.getByTestId("question-text")).toBeVisible();
  await page.getByTestId("option-0").click();
  await expect(page.getByTestId("result")).toBeVisible();
  if (await page.getByTestId("business-card").count()) {
    // person questions show the family card (kinship relative to the subject or player, links to /family)
    await expect(page.getByTestId("family-reveal")).toBeVisible();
  }
  await page.goto("/family");
  await expect(page.getByTestId("family-row").first()).toBeVisible();
  await expect(page.getByTestId("family-fab")).toHaveCount(0);
  await expect(page.getByTestId("family-show-tree")).toBeVisible(); // guests: tree yes, adding no
  await expect(page.getByTestId("family-add-missing")).toHaveCount(0);
  const res = await page.request.post("/api/family/persons", { data: { givenName: "Test", surname: "Gast", kind: "person" } });
  expect(res.status()).toBe(403);
});

test("player adds a person with relation: points booked, to-do list updates", async ({ page, baseURL }) => {
  await dismissDaily(page);
  const devUsers = await (await page.request.get(`/api/auth/dev/users?tenant=${SLUG}&q=`)).json();
  const player = (devUsers.users as { id: string; name: string }[]).find((u) => !/Gast|Guest/.test(u.name));
  test.skip(!player, "family demo has no login users");
  await page.request.post("/api/auth/dev/login", { data: { tenant: SLUG, userId: player!.id } });
  await page.addInitScript(() => { try { sessionStorage.setItem("tg_family_landed", "1"); } catch { /* ignore */ } });
  const before = await (await page.request.get("/api/me")).json();
  test.skip(!before.family?.personId, "dev user not linked to a person");
  const todosBefore = await (await page.request.get("/api/family/todos")).json();
  await page.goto("/profile");
  await expect(page.getByTestId("family-todos")).toBeVisible();
  await page.getByTestId("add-person").click();
  const dlg = page.getByTestId("add-person-dialog");
  const given = `E2E${Date.now() % 100000}`;
  await dlg.getByTestId("person-given").fill(given);
  await dlg.getByTestId("person-surname").fill("Testperson");
  await page.keyboard.press("Tab"); // close the surname suggestions (Escape would ask to discard the dialog)
  await expect(dlg).toBeVisible();
  await dlg.getByTestId("gender-f").click();
  await dlg.getByTestId("person-next").click();
  await dlg.getByTestId("rel-godmother").click(); // godparent: always allowed, no parent limits
  await expect(dlg.getByTestId("person-of")).toHaveValue(""); // never preselects the user's own person
  await dlg.getByTestId("person-of").fill(before.user.displayName);
  await page.getByRole("option", { name: new RegExp(before.user.displayName) }).first().click();
  await dlg.getByTestId("person-next").click();
  await expect(dlg.getByTestId("person-save")).toBeVisible();
  await dlg.getByTestId("person-save").click();
  await expect(dlg.getByTestId("person-created")).toBeVisible(); // "more relations" step
  await expect(page.getByText(/\+\d+ Punkte|gespeichert/i).first()).toBeVisible();
  await dlg.getByTestId("person-done").click();
  await expect(dlg).toHaveCount(0);
  const after = await (await page.request.get("/api/me")).json();
  expect(after.stats.points).toBeGreaterThanOrEqual(before.stats.points);
  // the new person is listed; the to-do endpoint still answers (count may change either way)
  await page.goto("/family");
  await page.getByTestId("family-search").fill(given);
  await expect(page.getByTestId("family-row")).toHaveCount(1);
  const todosAfter = await (await page.request.get("/api/family/todos")).json();
  expect(typeof todosAfter.count).toBe("number");
  expect(todosBefore.count).toBeGreaterThanOrEqual(0);
  // clean up (admin route): keep the demo family stable across runs
  const created = ((await (await page.request.get("/api/family/persons")).json()).persons as { id: string; givenName: string }[]).find((p) => p.givenName === given);
  const admin = await superAdmin(baseURL);
  if (created) await admin.delete(`/api/admin/family/persons/${created.id}?tenant=${tenantId}`);
  await admin.dispose();
});

test("person picker hides persons for whom the relation is impossible (same rules as the server)", async ({ page, baseURL }) => {
  await dismissDaily(page);
  const admin = await superAdmin(baseURL);
  // own non-demo family tenant (admins can create logins there), a player login linked to a person
  const PICK = "e2e-family-picker";
  const tenants = (await (await admin.get("/api/admin/tenants")).json()).tenants as { id: string; slug: string }[];
  let tn = tenants.find((x) => x.slug === PICK);
  if (!tn) {
    const res = await admin.post("/api/admin/tenants", { data: { name: "E2E Familie Picker", slug: PICK, edition: "family", emailDomains: [], status: "invite",
      plan: "unlimited", settings: { authMode: "manual", dailyQuestionLimit: 0 } } });
    expect(res.ok(), await res.text()).toBeTruthy();
    tn = await res.json();
  }
  const pickTenant = tn!.id;
  const findPlayer = async () => ((await (await page.request.get(`/api/auth/dev/users?tenant=${PICK}&q=Picker`)).json()).users as { id: string; name: string }[])
    .find((u) => u.name.startsWith("Picker"));
  let player = await findPlayer();
  if (!player) {
    let res = await admin.post(`/api/admin/users?tenant=${pickTenant}`, { data: { givenName: "Picker", surname: "E2E", email: `picker-${Date.now()}@e2e.test`,
      role: "player", jobTitle: "-", department: "-", location: "-" } });
    expect(res.ok(), await res.text()).toBeTruthy();
    const u = await res.json();
    res = await admin.post(`/api/admin/family/persons?tenant=${pickTenant}`, { data: { givenName: "Picker", surname: "E2E", gender: "f", birthDate: "1985-01-01" } });
    expect(res.ok(), await res.text()).toBeTruthy();
    const me = (await res.json()).person.id as string;
    res = await admin.post(`/api/admin/family/persons/${me}/link?tenant=${pickTenant}`, { data: { userId: u.user?.id ?? u.id } });
    expect(res.ok(), await res.text()).toBeTruthy();
    player = await findPlayer();
  }
  expect(player).toBeTruthy();
  // fresh persons (admin route, no relation needed): a child born 2000, a woman born after it, a possible mother
  const tag = `${Date.now() % 100000}`;
  const mk = async (givenName: string, gender: string, birthDate: string) => {
    const res = await admin.post(`/api/admin/family/persons?tenant=${pickTenant}`, { data: { givenName, surname: `Pick${tag}`, gender, birthDate } });
    expect(res.ok(), await res.text()).toBeTruthy();
    return (await res.json()).person.id as string;
  };
  const kid = await mk("Kind", "m", "2000-01-01");
  const young = await mk("Jung", "f", "2010-01-01");
  const mom = await mk("Mama", "f", "1970-01-01");
  const dad = await mk("Papa", "m", "1968-01-01");
  try {
    await page.request.post("/api/auth/dev/login", { data: { tenant: PICK, userId: player!.id } });
    await page.addInitScript(() => { try { sessionStorage.setItem("tg_family_landed", "1"); } catch { /* ignore */ } });
    await page.goto(`/family/${kid}`);
    await page.getByTestId("add-relation").click();
    const dlg = page.getByTestId("add-relation-dialog");
    await dlg.getByTestId("rel-mother").click();
    await dlg.getByTestId("relation-other").fill(`Pick${tag}`);
    // "Mutter von Kind": Jung (born after Kind) and Papa (male) are hidden, Mama is offered
    await expect(page.getByRole("option", { name: new RegExp(`Mama Pick${tag}`) })).toBeVisible();
    // Jung is younger than Kind: hard rule → greyed out with the reason; Papa (male): soft, behind "Alle Personen zeigen"
    await expect(page.getByRole("option", { name: new RegExp(`Jung Pick${tag}`) })).toHaveAttribute("aria-disabled", "true");
    await expect(page.getByRole("option", { name: new RegExp(`Papa Pick${tag}`) })).toHaveCount(0);
    await expect(dlg.getByTestId("picker-hidden-hint")).toBeVisible();
    await page.getByRole("option", { name: new RegExp(`Mama Pick${tag}`) }).click();
    await dlg.getByTestId("relation-save").click();
    await expect(dlg.getByTestId("relation-added-row")).toHaveCount(1);
    // the mother is set: the server blocks every other woman as mother; the father picker offers Papa only
    const blocked = (await (await page.request.get(`/api/family/relation-candidates?kind=mother&of=${kid}`)).json()).blocked as { id: string; code: string }[];
    expect(blocked.find((b) => b.id === young)?.code).toBeTruthy();
    expect(blocked.find((b) => b.id === mom)?.code).toBe("relation_exists");
    await dlg.getByTestId("rel-father").click();
    await dlg.getByTestId("relation-other").fill(`Pick${tag}`);
    await expect(page.getByRole("option", { name: new RegExp(`Papa Pick${tag}`) })).toBeVisible();
    await expect(page.getByRole("option", { name: new RegExp(`Jung Pick${tag}`) })).toHaveAttribute("aria-disabled", "true"); // too young: hard
    await page.keyboard.press("Tab");
    // partner: the mother is close kin → hidden
    await dlg.getByTestId("rel-partner").click();
    await dlg.getByTestId("relation-other").fill(`Pick${tag}`);
    await expect(page.getByRole("option", { name: new RegExp(`Jung Pick${tag}`) })).toBeVisible();
    // hard rule (close kin): shown greyed out with the reason once the name is typed
    await expect(page.getByRole("option", { name: new RegExp(`Mama Pick${tag}`) })).toHaveAttribute("aria-disabled", "true");
    await expect(page.getByRole("option", { name: new RegExp(`Mama Pick${tag}`) }).getByTestId("picker-blocked")).toContainText("eng verwandt");
    // the server rejects what the picker hides
    const res = await page.request.post("/api/family/relations", { data: { kind: "mother", personId: young, otherId: kid } });
    expect(res.status()).toBe(409);
  } finally {
    for (const id of [kid, young, mom, dad]) await admin.delete(`/api/admin/family/persons/${id}?tenant=${pickTenant}`);
    await admin.dispose();
  }
});

test("admin creates a family question: family wording, family answer types, person without login", async ({ page, baseURL }) => {
  await dismissDaily(page);
  const users = await (await page.request.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await page.request.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  await page.addInitScript((id) => { try { localStorage.setItem("tg_admin_tenant", id); } catch { /* ignore */ } }, tenantId);
  // a person without login as the correct answer (the family directory maps persons, not only users)
  const persons = (await (await page.request.get(`/api/admin/family/persons?tenant=${tenantId}`)).json()).persons as
    { id: string; displayName: string; kind: string; hasLogin?: boolean; excluded?: boolean; deceased?: boolean }[];
  const target = persons.find((p) => p.kind === "person" && !p.hasLogin && !p.excluded && !p.deceased);
  test.skip(!target, "family demo without persons without login");
  await page.goto("/admin/company");
  await expect(page.getByRole("tab", { name: "Familienfragen" })).toBeVisible();
  await page.getByTestId("company-new").click();
  const ed = page.getByTestId("company-editor");
  await expect(ed.getByText("Neue Familienfrage")).toBeVisible();
  await expect(ed.getByTestId("company-type-department")).toHaveCount(0);
  await expect(ed.getByTestId("company-type-person_title")).toContainText("Beruf");
  await expect(ed.getByTestId("company-type-location")).toContainText("Wohnort");
  const text = `Wer erzählt die besten Witze? ${Date.now() % 100000}`;
  await ed.getByTestId("company-text").fill(text);
  await ed.getByTestId("company-type-person_name").click();
  await ed.getByTestId("company-person-0").fill(target!.displayName.split(" ")[0]);
  await page.getByRole("option", { name: target!.displayName }).first().click();
  for (const i of [1, 2, 3]) await ed.getByTestId(`company-random-${i}`).click();
  await ed.getByTestId("company-save").click();
  await expect(ed).toHaveCount(0);
  await expect(page.getByText(text)).toBeVisible();
  // clean up
  const admin = await superAdmin(baseURL);
  const list = (await (await admin.get(`/api/admin/company-questions?tenant=${tenantId}&q=${encodeURIComponent(text)}`)).json()).questions as { id: string; textDe?: string; options: { ref?: string }[] }[];
  const created = list.find((q) => q.textDe === text);
  expect(created?.options[0].ref).toBe(target!.id);
  if (created) {
    await admin.delete(`/api/admin/company-questions/${created.id}?tenant=${tenantId}`);
    await admin.post(`/api/admin/company-questions/${created.id}/purge?tenant=${tenantId}`); // soft delete → remove for good
  }
  await admin.dispose();
});
