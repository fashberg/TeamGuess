import { expect, test, type Page } from "@playwright/test";

async function devLogin(page: Page, search: string) {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill(search);
  await page.getByTestId("dev-user").filter({ hasText: search }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
}

type Row = { id: string; email: string; displayName: string; hireDate: string | null; overridden: string[] };

async function acme(page: Page) {
  const tenants = await (await page.request.get("/api/admin/tenants")).json();
  return tenants.tenants.find((t: { slug: string }) => t.slug === "acme") as { id: string; slug: string; name: string };
}

/** Admin → User data tab for another tenant: pick it in the (single-mode) tenant picker via its remembered value. */
async function openUserData(page: Page, tn: { id: string; name: string }) {
  await page.evaluate((id) => localStorage.setItem("tg_admin_tenant", id), tn.id);
  await page.goto("/admin/userdata");
  await expect(page.getByTestId("userdata")).toContainText(tn.name);
}

test("user data: search, sort and hire date override (mobile cards)", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  const tn = await acme(page);
  const data = await (await page.request.get(`/api/admin/tenants/${tn.id}/userdata`)).json();
  const users: Row[] = data.users;
  expect(users.length).toBeGreaterThan(3);
  const target = users.find((u) => u.overridden.length === 0 && u.email.includes("@"))!;
  try {
    await openUserData(page, tn);
    await expect(page.getByTestId("admin-tab-userdata")).toBeVisible();
    await expect(page.getByTestId("userdata-count")).toContainText(`${users.length} von ${users.length}`);

    // Free-text search over all columns (here: email)
    await page.getByTestId("userdata-search").fill(target.email);
    await expect(page.getByTestId("userdata-row")).toHaveCount(1);
    await expect(page.getByTestId("userdata-row")).toContainText(target.displayName);

    // Override the hire date
    await page.getByTestId("userdata-override").click();
    await expect(page.getByTestId("override-dialog")).toBeVisible();
    await expect(page.getByTestId("override-imported-hireDate")).toBeDisabled();
    await page.getByTestId("override-check-hireDate").locator("input").check();
    await page.getByTestId("override-input-hireDate").fill("2011-11-11");
    await page.getByTestId("override-save").click();
    await expect(page.getByTestId("override-dialog")).toHaveCount(0);
    await expect(page.getByTestId("userdata-row").getByTestId("userdata-hireDate")).toContainText("11.11.2011");
    const after = await (await page.request.get(`/api/admin/users/${target.id}/overrides?tenant=${tn.id}`)).json();
    expect(after.overridden).toEqual(["hireDate"]);
    expect(after.imported.hireDate ?? null).toBe(target.hireDate);

    // Uncheck → imported value again
    await page.getByTestId("userdata-override").click();
    await page.getByTestId("override-check-hireDate").locator("input").uncheck();
    await page.getByTestId("override-save").click();
    await expect(page.getByTestId("override-dialog")).toHaveCount(0);
    const restored = await (await page.request.get(`/api/admin/tenants/${tn.id}/userdata`)).json();
    expect(restored.users.find((u: Row) => u.id === target.id).hireDate).toBe(target.hireDate);

    // Sort (mobile: select + direction) by display name descending
    await page.getByTestId("userdata-search").fill("");
    await page.getByTestId("userdata-sort").click();
    await page.getByRole("option", { name: "Anzeigename" }).click();
    await page.getByRole("button", { name: /Sortierrichtung/ }).click();
    const names = [...users].map((u) => u.displayName).sort((a, b) => b.localeCompare(a, "de", { sensitivity: "base" }));
    await expect(page.getByTestId("userdata-row").first()).toContainText(names[0]);
  } finally {
    await page.request.put(`/api/admin/users/${target.id}/overrides?tenant=${tn.id}`, { data: { fields: {} } });
  }
});

test.describe("desktop", () => {
  test.use({ viewport: { width: 1440, height: 900 }, isMobile: false, hasTouch: false });
  test("user data table sorts by column header and marks overrides", async ({ page }) => {
    await devLogin(page, "Sam Admin");
    const tn = await acme(page);
    const users: Row[] = (await (await page.request.get(`/api/admin/tenants/${tn.id}/userdata`)).json()).users;
    const target = users.find((u) => u.overridden.length === 0)!;
    await page.request.put(`/api/admin/users/${target.id}/overrides?tenant=${tn.id}`, { data: { fields: { jobTitle: "E2E Override Title" } } });
    try {
      await openUserData(page, tn);
      await page.getByTestId("userdata-sort-email").click(); // ascending
      const emails = users.map((u) => u.email.toLowerCase()).sort((a, b) => a.localeCompare(b, "de", { sensitivity: "base", numeric: true }));
      await expect(page.getByTestId("userdata-row").first().getByTestId("userdata-email")).toHaveText(emails[0]);
      await page.getByTestId("userdata-sort-email").click(); // descending
      await expect(page.getByTestId("userdata-row").first().getByTestId("userdata-email")).toHaveText(emails[emails.length - 1]);
      await page.getByTestId("userdata-search").fill("E2E Override Title");
      await expect(page.getByTestId("userdata-row")).toHaveCount(1);
      await expect(page.getByTestId("userdata-row").getByTestId("userdata-jobTitle")).toContainText("E2E Override Title");
      // overridden values are green and marked
      await expect(page.getByTestId("userdata-row").getByTestId("userdata-jobTitle")).toHaveAttribute("data-overridden", "true");
      await expect(page.getByTestId("userdata-legend")).toBeVisible();
      // XLSX toolbar: export + template downloads of this tenant
      await expect(page.getByTestId("userdata-export")).toHaveAttribute("href", `/api/admin/tenants/${tn.id}/userdata.xlsx?lang=de`);
      await expect(page.getByTestId("userdata-template")).toHaveAttribute("href", `/api/admin/tenants/${tn.id}/userdata/template.xlsx?lang=de`);
    } finally {
      await page.request.put(`/api/admin/users/${target.id}/overrides?tenant=${tn.id}`, { data: { fields: {} } });
    }
  });
});

test("tenant invite link: create, regenerate, copy", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  const tn = await acme(page);
  await page.goto("/admin/tenants");
  await page.getByTestId(`open-invite-link-${tn.slug}`).click();
  const dlg = page.getByTestId("invite-link-dialog");
  await expect(dlg.getByTestId("invite-link-create").or(dlg.getByTestId("invite-link-url"))).toBeVisible();
  if (await dlg.getByTestId("invite-link-create").isVisible()) await dlg.getByTestId("invite-link-create").click();
  await expect(dlg.getByTestId("invite-link-url")).toContainText("?ref=t");
  const first = await dlg.getByTestId("invite-link-url").textContent();
  await dlg.getByTestId("invite-link-regenerate").click();
  await dlg.getByTestId("invite-link-confirm").click();
  await expect(dlg.getByTestId("invite-link-url")).not.toHaveText(first!);
  await page.request.delete(`/api/admin/tenants/${tn.id}/invite-link`);
});
