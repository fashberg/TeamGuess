import { expect, test, type Page } from "@playwright/test";

async function devLogin(page: Page, search: string) {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill(search);
  await page.getByTestId("dev-user").filter({ hasText: search }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
}

// Dedicated throw-away tenant (reused across runs): the import replaces all of its data, so never use acme/demo here.
const SLUG = "e2e-transfer";

test("super admin exports a tenant as ZIP and re-imports it after typing the slug", async ({ page }) => {
  test.setTimeout(120_000);
  await devLogin(page, "Sam Admin");
  let tenant = (await (await page.request.get("/api/admin/tenants")).json()).tenants.find((t: { slug: string }) => t.slug === SLUG);
  if (!tenant) {
    const res = await page.request.post("/api/admin/tenants", {
      data: { name: "E2E Transfer", slug: SLUG, edition: "company", status: "invite", plan: "unlimited", settings: { authMode: "manual" } },
    });
    expect(res.ok()).toBeTruthy();
    tenant = await res.json();
  }

  await page.goto("/admin/tenants");
  const [download] = await Promise.all([page.waitForEvent("download"), page.getByTestId(`tenant-export-${SLUG}`).click()]);
  expect(download.suggestedFilename()).toMatch(new RegExp(`^teamguess-backup-${SLUG}-\\d{8}-\\d{6}\\.zip$`));
  const file = test.info().outputPath(download.suggestedFilename());
  await download.saveAs(file);

  await page.getByTestId(`tenant-import-${SLUG}`).click();
  const dialog = page.getByTestId("tenant-import-dialog");
  await expect(dialog.getByTestId("tenant-import-warning")).toBeVisible();
  const start = dialog.getByTestId("tenant-import-start");
  await expect(start).toBeDisabled();
  await dialog.getByTestId("tenant-import-file").setInputFiles(file);
  await expect(dialog.getByTestId("tenant-import-filename")).toContainText(".zip");
  await dialog.getByTestId("tenant-import-confirm").fill("wrong-slug");
  await expect(start).toBeDisabled();
  await dialog.getByTestId("tenant-import-confirm").fill(SLUG);
  await expect(start).toBeEnabled();
  await start.click();
  await expect(dialog.getByTestId("tenant-import-result")).toBeVisible({ timeout: 60_000 });
  await expect(dialog.getByTestId("tenant-import-result")).toContainText(SLUG);

  // the API refuses an import without the typed confirmation
  const bad = await page.request.post(`/api/admin/tenants/${tenant.id}/restore`, {
    multipart: { confirm: "nope", file: { name: "x.zip", mimeType: "application/zip", buffer: Buffer.from("PK") } },
  });
  expect(bad.status()).toBe(400);
  expect((await bad.json()).error).toBe("confirm_mismatch");
});

test("super admin deletes a tenant after typing the slug", async ({ page }) => {
  const slug = `e2e-del-${Date.now().toString(36)}`;
  await devLogin(page, "Sam Admin");
  const res = await page.request.post("/api/admin/tenants", {
    data: { name: "E2E Delete", slug, edition: "company", status: "invite", plan: "free", settings: { authMode: "manual" } },
  });
  expect(res.ok()).toBeTruthy();

  await page.goto("/admin/tenants");
  await page.getByTestId(`tenant-delete-${slug}`).click();
  const dialog = page.getByTestId("tenant-delete-dialog");
  const start = dialog.getByTestId("tenant-delete-start");
  await expect(start).toBeDisabled();
  await dialog.getByTestId("tenant-delete-confirm").fill("wrong-slug");
  await expect(start).toBeDisabled();
  await dialog.getByTestId("tenant-delete-confirm").fill(slug);
  await start.click();
  await expect(dialog).toBeHidden();
  await expect(page.getByTestId(`tenant-delete-${slug}`)).toHaveCount(0);
  const list = (await (await page.request.get("/api/admin/tenants")).json()).tenants as { slug: string }[];
  expect(list.some((t) => t.slug === slug)).toBeFalsy();
});
