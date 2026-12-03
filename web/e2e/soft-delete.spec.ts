import { expect, request, test, type Page } from "@playwright/test";

// Admin "delete person" is always a soft delete first: the person moves to "Gelöscht" (Admin → Users) or
// "Gelöschte Personen" (Admin → Familie), can be restored there and only then deleted permanently.
// Runs against the real API in own manual tenants (company + family), managed by the platform admin.

async function superAdmin(baseURL?: string) {
  const ctx = await request.newContext({ baseURL });
  const users = await (await ctx.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await ctx.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  return ctx;
}

async function ensureTenant(baseURL: string | undefined, slug: string, edition: "company" | "family") {
  const ctx = await superAdmin(baseURL);
  const tenants = (await (await ctx.get("/api/admin/tenants")).json()).tenants as { id: string; slug: string }[];
  let tn = tenants.find((x) => x.slug === slug);
  if (!tn) {
    const res = await ctx.post("/api/admin/tenants", { data: { name: `E2E Löschen ${edition}`, slug, edition, emailDomains: [],
      status: edition === "family" ? "invite" : "active", plan: "unlimited", settings: { authMode: "manual", dailyQuestionLimit: 0 } } });
    expect(res.ok(), await res.text()).toBeTruthy();
    tn = await res.json();
  }
  return { ctx, id: tn!.id };
}

/** Platform admin in the browser with the given tenant selected in the admin area. */
async function adminPage(page: Page, tenantId: string) {
  await page.addInitScript((id) => {
    try {
      localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10));
      localStorage.setItem("tg_admin_tenant", id);
    } catch { /* ignore */ }
  }, tenantId);
  const users = await (await page.request.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await page.request.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
}

test("admin deletes a user → listed under Gelöscht → restore → delete permanently", async ({ page, baseURL }) => {
  const { ctx, id: tenantId } = await ensureTenant(baseURL, "e2e-soft-delete", "company");
  const surname = `Lösch${Date.now() % 1_000_000}`;
  const res = await ctx.post(`/api/admin/users?tenant=${tenantId}`, { data: { givenName: "Doris", surname, email: `doris-${Date.now()}@e2e.test`,
    role: "player", jobTitle: "Tester", department: "QA", location: "Köln" } });
  expect(res.ok(), await res.text()).toBeTruthy();
  const name = `Doris ${surname}`;
  await ctx.dispose();

  await adminPage(page, tenantId);
  await page.goto("/admin/users");
  await page.getByPlaceholder(/Suchen|Search/).fill(surname);
  const row = page.getByTestId("user-row").filter({ hasText: name });
  await expect(row).toHaveCount(1);
  await row.getByTestId("delete-user").click();
  await expect(page.getByTestId("delete-dialog")).toContainText("30 Tage");
  await page.getByTestId("delete-confirm").click();
  await expect(row).toHaveCount(0);

  // "Gelöscht": the person is there with dates; restore brings it back to the normal list
  await page.getByTestId("role-filter-deleted").click();
  await expect(page.getByTestId("deleted-info")).toBeVisible();
  const deleted = page.getByTestId("deleted-user-row").filter({ hasText: name });
  await expect(deleted).toHaveCount(1);
  await expect(deleted.getByTestId("deleted-dates")).toContainText(/Endgültige Löschung am/);
  await deleted.getByTestId("restore-user").click();
  await expect(deleted).toHaveCount(0);
  await page.getByTestId("role-filter-all").click();
  await expect(row).toHaveCount(1);

  // delete again → permanent deletion needs the typed name
  await row.getByTestId("delete-user").click();
  await page.getByTestId("delete-confirm").click();
  await page.getByTestId("role-filter-deleted").click();
  await deleted.getByTestId("purge-user").click();
  await expect(page.getByTestId("purge-confirm")).toBeDisabled();
  await page.getByTestId("purge-name").fill(name);
  await page.getByTestId("purge-confirm").click();
  await expect(deleted).toHaveCount(0);
  await page.getByTestId("role-filter-all").click();
  await expect(row).toHaveCount(0);
});

test("family admin deletes a person → Gelöschte Personen → restore", async ({ page, baseURL }) => {
  const { ctx, id: tenantId } = await ensureTenant(baseURL, "e2e-soft-delete-fam", "family");
  const tenants = (await (await ctx.get("/api/admin/tenants")).json()).tenants as { slug: string; edition?: string }[];
  test.skip(!tenants.some((t) => t.edition === "family"), "backend without family edition");
  const surname = `Weg${Date.now() % 1_000_000}`;
  const res = await ctx.post(`/api/admin/family/persons?tenant=${tenantId}`, { data: { kind: "person", givenName: "Greta", surname, gender: "f", birthDate: "1990-02-03" } });
  expect(res.ok(), await res.text()).toBeTruthy();
  const name = `Greta ${surname}`;
  await ctx.dispose();

  await adminPage(page, tenantId);
  await page.goto("/admin/family");
  const row = page.getByTestId("family-admin-row").filter({ hasText: name });
  await expect(row).toHaveCount(1);
  await row.getByTestId("family-admin-actions").click();
  await page.getByTestId("family-admin-delete").click();
  await expect(page.getByRole("dialog")).toContainText("wiederherstellen");
  await page.getByTestId("family-admin-delete-confirm").click();
  await expect(row).toHaveCount(0);

  const deleted = page.getByTestId("family-deleted-row").filter({ hasText: name });
  await expect(deleted).toHaveCount(1);
  await deleted.getByTestId("family-restore").click();
  await expect(deleted).toHaveCount(0);
  await expect(row).toHaveCount(1);

  // clean up: delete + purge (typed name)
  await row.getByTestId("family-admin-actions").click();
  await page.getByTestId("family-admin-delete").click();
  await page.getByTestId("family-admin-delete-confirm").click();
  await deleted.getByTestId("family-purge").click();
  await page.getByTestId("family-purge-name").fill(name);
  await page.getByTestId("family-purge-confirm").click();
  await expect(deleted).toHaveCount(0);
});
