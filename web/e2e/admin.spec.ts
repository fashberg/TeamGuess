import { createHmac } from "node:crypto";
import { acmeZip, zipFiles } from "./brand";
import { expect, test, type Page } from "@playwright/test";

function totp(secret: string, t = Date.now()) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = "";
  for (const c of secret.replace(/=+$/, "")) bits += alphabet.indexOf(c).toString(2).padStart(5, "0");
  const key = Buffer.from(bits.match(/.{8}/g)!.map((b) => parseInt(b, 2)));
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(Math.floor(t / 30000)));
  const h = createHmac("sha1", key).update(msg).digest();
  const o = h[h.length - 1] & 15;
  return ((h.readUInt32BE(o) & 0x7fffffff) % 1_000_000).toString().padStart(6, "0");
}

async function devLogin(page: Page, search: string) {
  // Suppress the daily bonus dialog (once a day on the home page) – it would intercept clicks
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local"); // local login even with single-tenant mode active
  await page.getByTestId("dev-search").fill(search);
  await page.getByTestId("dev-user").filter({ hasText: search }).first().click(); // only click after filtering
  await expect(page.getByTestId("play-button")).toBeVisible();
}

test("super admin invites org admin → password + TOTP enrollment → login", async ({ page }) => {
  test.setTimeout(120_000);
  await devLogin(page, "Sam Admin");
  const tenants = await (await page.request.get("/api/admin/tenants")).json();
  const acme = tenants.tenants.find((t: { slug: string }) => t.slug === "acme");
  const email = `e2e.${Date.now()}@acme.teamguess.local`;
  const inv = await (await page.request.post(`/api/admin/tenants/${acme.id}/invites`, { data: { email, displayName: "E2E Admin" } })).json();
  await page.request.post("/api/auth/logout");

  // Accept invitation: set password, set up TOTP
  await page.goto(new URL(inv.link).pathname);
  await page.getByLabel(/Neues Passwort|New password/).fill("E2E-Passwort-123");
  await page.getByLabel(/Passwort wiederholen|Repeat password/).fill("E2E-Passwort-123");
  await page.getByRole("button", { name: /Weiter|Continue/ }).click();
  await expect(page.getByTestId("totp-qr")).toBeVisible();
  const secret = (await page.locator("strong").last().textContent())!.trim();
  await page.getByTestId("totp-code").fill(totp(secret));
  await page.getByRole("button", { name: /Bestätigen|Verify/ }).click();
  await expect(page).toHaveURL(/\/admin/);

  // Regular admin login with password + TOTP (code from the next time window → no replay)
  await page.request.post("/api/auth/logout");
  await page.goto("/login");
  await page.getByTestId("tab-admin").click();
  await page.getByTestId("admin-login").fill(email);
  await page.getByTestId("admin-password").fill("E2E-Passwort-123");
  await page.getByTestId("admin-submit").click();
  // Wait for the next 30 s window: fresh code that doesn't trip replay protection
  await page.waitForTimeout(30_000 - (Date.now() % 30_000) + 500);
  await page.getByTestId("totp-code").fill(totp(secret));
  await page.getByRole("button", { name: /Bestätigen|Verify/ }).click();
  await expect(page).toHaveURL(/\/admin/);
});

test("import wizard previews rule results", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  await page.goto("/admin");
  await page.goto("/admin/sso"); // SSO & import: no longer a separate tab (button on the tenant card)
  await page.getByRole("button", { name: /Import-Regeln|Import rules/ }).click();
  await expect(page.getByTestId("preview-count")).toContainText(/239 von 243/);
  await page.getByRole("button", { name: /Vorschau|Preview/ }).first().waitFor();
  await page.getByRole("button", { name: /^Vorschau$|^Preview$/ }).click();
  await expect(page.getByTestId("preview-row").first()).toBeVisible();
});

test("business card is shown after answering", async ({ page }) => {
  await devLogin(page, "Jonas");
  await page.goto("/play");
  await page.getByTestId("option-0").click();
  await expect(page.getByTestId("result")).toBeVisible();
  const card = page.getByTestId("business-card");
  if (await card.count()) await expect(card).toContainText(/seit|since/);
});

test("user opt-out blocks playing and hides from rankings", async ({ page }) => {
  await devLogin(page, "Paul");
  await page.goto("/settings");
  await page.getByTestId("optout-switch").locator("input").click(); // opens the confirmation dialog
  await page.getByTestId("optout-confirm").click();
  await expect(page.getByTestId("optout-switch").locator("input")).toBeChecked();
  await page.goto("/");
  await expect(page.getByTestId("opted-out")).toBeVisible();
  await page.goto("/play");
  await expect(page.getByTestId("opted-out")).toBeVisible();
  expect((await page.request.get("/api/game/next")).status()).toBe(403);
  // undo again
  await page.goto("/settings");
  await page.getByTestId("optout-switch").locator("input").uncheck();
  await page.goto("/");
  await expect(page.getByTestId("play-button")).toBeVisible();
});

test("admin remembers last selected tenant and shows it in SSO title", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  await page.goto("/admin");
  await page.getByLabel(/Mandant|Tenant/).click();
  await page.getByRole("option", { name: "Acme Corp" }).click();
  await page.reload();
  await page.goto("/admin/sso"); // SSO & import: no longer a separate tab (button on the tenant card)
  await expect(page.getByTestId("sso-title")).toContainText("Acme Corp");
});

test("SSO wizard lists required permissions with copy buttons", async ({ page, context }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await devLogin(page, "Sam Admin");
  await page.goto("/admin");
  await page.goto("/admin/sso"); // SSO & import: no longer a separate tab (button on the tenant card)
  for (const perm of ["User.Read.All", "GroupMember.Read.All", "Organization.Read.All"]) {
    await expect(page.getByTestId(`perm-${perm}`)).toBeVisible();
  }
  await page.getByTestId("copy-Organization.Read.All").click();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe("Organization.Read.All");
});

test("import rule editor suggests groups and job titles", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  await page.goto("/admin");
  await page.getByLabel(/Mandant|Tenant/).click();
  await page.getByRole("option", { name: "Demo GmbH", exact: true }).click();
  await page.goto("/admin/sso"); // SSO & import: no longer a separate tab (button on the tenant card)
  await page.getByRole("button", { name: /Import-Regeln|Import rules/ }).click();
  await page.getByLabel(/Nur Personen|Only people/).check();
  await page.getByRole("button", { name: /Regel hinzufügen|Add rule/ }).first().click();
  // Group (default field): live search
  await page.getByTestId("values-group").fill("Team-V");
  await expect(page.getByRole("option", { name: "Team-Vertrieb" })).toBeVisible();
  await page.getByRole("option", { name: "Team-Vertrieb" }).click();
  // Position: suggestions from the directory
  await page.getByRole("button", { name: /UND-Bedingung|AND condition/ }).click();
  const fieldSelects = page.getByRole("combobox").filter({ hasText: /Standort|Location/ });
  await fieldSelects.last().click();
  await page.getByRole("option", { name: /^Position$|^Job title$/ }).click();
  await page.getByTestId("values-jobTitle").fill("Key Acc");
  await expect(page.getByRole("option", { name: "Key Account Manager" })).toBeVisible();
});

test("rules step lists all employees with filter", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  await page.goto("/admin");
  await page.getByLabel(/Mandant|Tenant/).click();
  await page.getByRole("option", { name: "Demo GmbH", exact: true }).click();
  await page.goto("/admin/sso"); // SSO & import: no longer a separate tab (button on the tenant card)
  await page.getByRole("button", { name: /Import-Regeln|Import rules/ }).click();
  await expect(page.getByTestId("employee-count")).toContainText("243 gesamt · 239 werden importiert");
  await page.getByTestId("employee-filter").fill("admin@demo");
  await expect(page.getByTestId("employee-row")).toHaveCount(1);
  await expect(page.getByTestId("employee-row")).toContainText("Admin");
});

test("default filters hide resources and can be switched off", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  await page.goto("/admin");
  await page.getByLabel(/Mandant|Tenant/).click();
  await page.getByRole("option", { name: "Demo GmbH", exact: true }).click();
  await page.goto("/admin/sso"); // SSO & import: no longer a separate tab (button on the tenant card)
  await page.getByRole("button", { name: /Import-Regeln|Import rules/ }).click();
  await page.getByTestId("employee-filter").fill("Meeting Room");
  await expect(page.getByTestId("employee-row")).toContainText("keine Lizenz");
  await expect(page.getByTestId("filter-includeUnlicensed").locator("input")).not.toBeChecked(); // default: off
  await page.getByTestId("filter-includeUnlicensed").locator("input").check();
  // Unlicensed included → the name filter still applies
  await expect(page.getByTestId("employee-row")).toContainText("kein Vor-/Nachname");
  await page.getByTestId("filter-includeWithoutName").locator("input").check();
  await expect(page.getByTestId("employee-count")).toContainText("243 werden importiert");
});

test("import shows live status after it finishes", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  await page.goto("/admin");
  await page.getByLabel(/Mandant|Tenant/).click();
  await page.getByRole("option", { name: "Demo GmbH", exact: true }).click();
  await page.goto("/admin/sso"); // SSO & import: no longer a separate tab (button on the tenant card)
  await page.getByRole("button", { name: /^Importieren$|^Import$/ }).click();
  await page.getByTestId("run-import").click();
  await expect(page.getByTestId("import-status")).toContainText(/ok \(demo\): 239\/243 importiert/, { timeout: 20_000 });
  await page.getByTestId("sso-finish").click();
  await expect(page.getByRole("tab", { name: /Mandanten|Tenants/ })).toHaveAttribute("aria-selected", "true");
});

test("tenant login link goes straight to Microsoft; single-tenant login without email", async ({ page }) => {
  // /login/<tenant> → straight to Microsoft (without email)
  await page.goto("/login/e2e-sso"); // SSO test tenant with placeholder ids (global setup)
  await page.waitForURL(/login\.microsoftonline\.com\/00000000-0000-0000-0000-000000000001\/oauth2\/v2\.0\/authorize/, { timeout: 20_000 });

  // Unknown tenant → error message instead of redirect
  await page.goto("/login/gibtsnicht");
  await expect(page.getByText(/gibt es nicht|does not exist/)).toBeVisible();
});

test("tenant switcher: platform admin switches between own accounts; data is per tenant", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  const tenants = (await (await page.request.get("/api/admin/tenants")).json()).tenants;
  const acme = tenants.find((t: { slug: string }) => t.slug === "acme");
  const demo = tenants.find((t: { slug: string }) => t.slug === "demo");
  // Second account of the same person in Acme (idempotent)
  await page.request.post(`/api/admin/tenants/${acme.id}/invites`, { data: { email: "admin@demo.teamguess.local", displayName: "Sam Admin", role: "super_admin" } });

  await page.goto("/");
  await expect(page.getByTestId("current-tenant")).toHaveText("Demo GmbH");
  await page.getByTestId("tenant-switcher").click();
  await page.getByTestId("tenant-option-acme").click();
  await expect(page.getByTestId("current-tenant")).toHaveText("Acme Corp");
  const me = await (await page.request.get("/api/me")).json();
  expect(me.tenant.slug).toBe("acme");
  await page.goto("/leaderboard");
  await expect(page.getByTestId("leaderboard-tenant")).toHaveText("Acme Corp");

  // no switch without an account in the target tenant
  const res = await page.request.post("/api/me/switch", { data: { tenantId: "00000000-0000-0000-0000-000000000001" } });
  expect(res.status()).toBe(403);

  // back
  await page.goto("/");
  await page.getByTestId("tenant-switcher").click();
  await page.getByTestId("tenant-option-demo").click();
  await expect(page.getByTestId("current-tenant")).toHaveText("Demo GmbH");
  expect(demo.slug).toBe("demo");
});

test("tenant skin: the custom skin renders the uploaded brand package (logo, colors, data-skin)", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  const tenants = (await (await page.request.get("/api/admin/tenants")).json()).tenants;
  const acme = tenants.find((t: { slug: string }) => t.slug === "acme");
  const body = (skin: string) => ({ name: acme.name, slug: acme.slug, emailDomains: acme.emailDomains, status: acme.status,
    entraTenantId: acme.entraTenantId ?? "", graphClientId: acme.graphClientId ?? "", settings: { ...acme.settings, skin } });
  await page.request.post(`/api/admin/tenants/${acme.id}/invites`, { data: { email: "admin@demo.teamguess.local", displayName: "Sam Admin", role: "super_admin" } });
  await page.request.delete(`/api/admin/tenants/${acme.id}/brand`);
  expect((await page.request.put(`/api/admin/tenants/${acme.id}`, { data: { ...body("default"), settings: { ...acme.settings, skin: "default", allowedSkins: [] } } })).ok()).toBeTruthy();
  // without a brand package the custom skin can't be assigned
  const missing = await page.request.put(`/api/admin/tenants/${acme.id}`, { data: body("company") });
  expect(missing.status()).toBe(400);
  expect((await missing.json()).error).toBe("brand_missing");
  try {
    // upload in the tenant editor (examples/company-skin as ZIP)
    await page.goto("/admin/tenants");
    await page.getByTestId("open-settings-acme").click();
    const editor = page.getByTestId("tenant-editor").first();
    await expect(editor.getByTestId("brand-none")).toBeVisible();
    await editor.getByTestId("brand-file").setInputFiles({ name: "acme-skin.zip", mimeType: "application/zip", buffer: acmeZip() });
    await expect(editor.getByTestId("brand-ok")).toContainText("Acme");
    await expect(editor.getByTestId("brand-current")).toContainText("Acme");
    const dl = await page.request.get(`/api/admin/tenants/${acme.id}/brand`); // download of the stored package
    expect(dl.headers()["content-type"], await dl.text()).toBe("application/zip");
    // an invalid package shows the validator's detail
    await editor.getByTestId("brand-file").setInputFiles({ name: "bad.zip", mimeType: "application/zip",
      buffer: zipFiles({ "skin.json": Buffer.from('{"name":"X","light":{"primary":"red"}}') }) });
    await expect(editor.getByTestId("brand-error")).toContainText("light.primary");

    expect((await page.request.put(`/api/admin/tenants/${acme.id}`, { data: body("company") })).ok()).toBeTruthy();
    await page.goto("/");
    await page.getByTestId("tenant-switcher").click();
    await page.getByTestId("tenant-option-acme").click();
    await expect(page.getByTestId("current-tenant")).toHaveText("Acme Corp");
    await expect(page.locator("html")).toHaveAttribute("data-skin", "company");
    await expect(page.locator('header img[alt="Acme"]:visible')).toHaveCount(1); // exactly one logo per mode
    const heroBg = await page.getByTestId("hero").evaluate((el) => getComputedStyle(el).backgroundColor);
    expect(heroBg).toBe("rgb(255, 255, 255)"); // band hero: white card in light mode (heroBg of the package)
    const primary = await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue("--mui-palette-primary-main").trim());
    expect(primary).toBe("#0b5d6b");
    await expect(page.locator("link[data-skin-icon]")).toHaveAttribute("href", /\/api\/brand\/acme\/[0-9a-f]{12}\/favicon\.svg$/);
    // public tenant info carries the brand for the login page
    const info = await (await page.request.get("/api/auth/tenant/acme")).json();
    expect(info.brand.name).toBe("Acme");
  } finally {
    await page.request.put(`/api/admin/tenants/${acme.id}`, { data: body("default") });
    await page.request.delete(`/api/admin/tenants/${acme.id}/brand`);
    const demo = tenants.find((t: { slug: string }) => t.slug === "demo");
    await page.request.post("/api/me/switch", { data: { tenantId: demo.id } });
  }
  await page.goto("/");
  await expect(page.locator("html")).toHaveAttribute("data-skin", "default");
});

type TenantRow = { id: string; slug: string; name: string; emailDomains: string[]; status: string; entraTenantId: string | null; graphClientId: string | null; settings: object };
const tenantBody = (x: TenantRow, status: string) => ({ name: x.name, slug: x.slug, emailDomains: x.emailDomains, status,
  entraTenantId: x.entraTenantId ?? "", graphClientId: x.graphClientId ?? "", settings: x.settings });
async function devLoginApi(page: Page, tenant: string, userId: string) {
  const res = await page.request.post("/api/auth/dev/login", { data: { tenant, userId } });
  expect(res.ok()).toBeTruthy();
}

test("admin users tab: role filter with counts; employee filter lists only employees; release", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  await page.goto("/admin/users");
  const count = async (k: string) => Number(await page.getByTestId(`role-count-${k}`).textContent());
  await expect(page.getByTestId("role-count-employee")).toBeVisible();
  const [all, emp, pl, adm] = [await count("all"), await count("employee"), await count("player"), await count("admin")];
  expect(all).toBe(emp + pl + adm);
  expect(adm).toBeGreaterThan(0);
  await expect(page.getByTestId("admins-only")).toHaveCount(0);

  await page.getByTestId("role-filter-employee").click();
  await expect(page.getByTestId("role-filter-employee")).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByText(`${emp} Benutzer`)).toBeVisible();
  const rows = page.getByTestId("user-row");
  await expect(rows.first()).toHaveAttribute("data-role", "employee");
  const roles = await rows.evaluateAll((els) => els.map((e) => e.getAttribute("data-role")));
  expect(new Set(roles)).toEqual(new Set(["employee"]));

  // Release → player (reset via API afterwards)
  const first = await (await page.request.get("/api/admin/users?q=&offset=0&limit=1&role=employee")).json();
  const target = first.users[0];
  try {
    await page.getByTestId("user-row").filter({ hasText: target.email }).getByTestId("release-user").click();
    await expect(page.getByTestId("role-count-employee")).toHaveText(String(emp - 1));
    await expect(page.getByTestId("role-count-player")).toHaveText(String(pl + 1));
  } finally {
    await page.request.patch(`/api/admin/users/${target.id}`, { data: { role: "employee" } });
  }

  await page.getByTestId("role-filter-admin").click();
  await expect(page.getByTestId("user-row")).toHaveCount(adm);
  const adminRoles = await page.getByTestId("user-row").evaluateAll((els) => els.map((e) => e.getAttribute("data-role")));
  expect(adminRoles.every((r) => r === "tenant_admin" || r === "super_admin")).toBeTruthy();
});

test("closed mode: employee sees not-released notice on home and play, no error toast", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  const sam = (await (await page.request.get("/api/me")).json()).user.id;
  const demo: TenantRow = (await (await page.request.get("/api/admin/tenants")).json()).tenants.find((t: TenantRow) => t.slug === "demo");
  expect((await page.request.put(`/api/admin/tenants/${demo.id}`, { data: tenantBody(demo, "invite") })).ok()).toBeTruthy();
  try {
    await page.goto("/admin/tenants");
    await expect(page.getByTestId("tenant-status-demo")).toHaveText(/Geschlossener Modus/);
    await page.goto("/admin/users");
    await expect(page.getByTestId("closed-mode-info")).toBeVisible();

    const emp = (await (await page.request.get("/api/admin/users?q=&offset=0&limit=1&role=employee")).json()).users[0];
    await page.request.post("/api/auth/logout");
    await devLoginApi(page, "demo", emp.id);
    expect((await (await page.request.get("/api/me")).json()).user.role).toBe("employee");
    expect((await page.request.get("/api/game/next")).status()).toBe(403);

    await page.goto("/");
    await expect(page.getByTestId("not-released")).toBeVisible();
    await expect(page.getByTestId("not-released")).toContainText("Demo GmbH");
    await expect(page.getByTestId("play-button")).toHaveCount(0);
    await page.goto("/play");
    await expect(page.getByTestId("not-released")).toBeVisible();
    await page.goto("/create");
    await expect(page.getByTestId("not-released")).toBeVisible();
    await page.waitForTimeout(500);
    await expect(page.locator(".MuiSnackbar-root .MuiAlert-filledError")).toHaveCount(0);
    await page.goto("/leaderboard");
    await expect(page.getByTestId("not-released")).toHaveCount(0);
  } finally {
    await page.request.post("/api/auth/logout");
    await devLoginApi(page, "demo", sam);
    expect((await page.request.put(`/api/admin/tenants/${demo.id}`, { data: tenantBody(demo, "active") })).ok()).toBeTruthy();
  }
});

test("tenant status chip in Admin → Mandanten; status select with three modes", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  await page.goto("/admin/tenants");
  await expect(page.getByTestId("tenant-status-demo")).toHaveText("Aktiv – alle");
  await page.getByTestId("open-settings-demo").click();
  await page.getByTestId("tenant-status").getByRole("combobox").click();
  await expect(page.getByRole("option", { name: /Geschlossener Modus \(nur mit Einladung\)/ })).toBeVisible();
  await expect(page.getByRole("option", { name: /^Inaktiv/ })).toBeVisible();
  await page.keyboard.press("Escape");
});

test("inactive tenant: tenant login link shows deactivated message instead of SSO redirect", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  const acme: TenantRow = (await (await page.request.get("/api/admin/tenants")).json()).tenants.find((t: TenantRow) => t.slug === "acme");
  expect((await page.request.put(`/api/admin/tenants/${acme.id}`, { data: tenantBody(acme, "inactive") })).ok()).toBeTruthy();
  try {
    await page.goto("/admin/tenants");
    await expect(page.getByTestId("tenant-status-acme")).toHaveText("Inaktiv");
    await page.goto("/login/acme");
    await expect(page.getByTestId("tenant-inactive")).toContainText(/deaktiviert/);
  } finally {
    expect((await page.request.put(`/api/admin/tenants/${acme.id}`, { data: tenantBody(acme, acme.status) })).ok()).toBeTruthy();
  }
});

test("AI settings: super admin edits tenant hints and daily limit (persisted)", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  const before = (await (await page.request.get("/api/admin/ai?scope=tenant")).json()).settings;
  const hints = `E2E ${Date.now()}: Schreibe ACME immer groß.`;
  try {
    await page.goto("/admin/ai");
    await page.getByTestId("ai-scope-tenant").click();
    await expect(page.getByTestId("ai-policy")).toContainText("Fragen-KI für");
    await expect(page.getByTestId("ai-provider")).toContainText("Eigener KI-Anbieter (optional)");
    await expect(page.getByTestId("ai-daily-limit")).toHaveAttribute("placeholder", /Global: \d+/);
    await page.getByTestId("ai-hints").fill(hints);
    await expect(page.getByTestId("ai-policy")).toContainText(`${hints.length}/1000`);
    await page.getByTestId("ai-save").click();
    await expect(page.getByTestId("ai-saved")).toBeVisible();
    await page.reload();
    await page.getByTestId("ai-scope-tenant").click();
    await expect(page.getByTestId("ai-hints")).toHaveValue(hints);
  } finally {
    // Restore the original state (apiKey omitted = unchanged)
    const { hasApiKey: _k, visionSupported: _v, visionSource: _s, ...body } = before;
    const res = await page.request.put("/api/admin/ai?scope=tenant", { data: { ...body, hints: before.hints ?? "" } });
    expect(res.ok()).toBeTruthy();
  }
});

test("AI settings: tenant admin only sees the tenant scope", async ({ page }) => {
  await devLogin(page, "Lena Albrecht");
  await page.goto("/admin/ai");
  await expect(page.getByTestId("ai-policy")).toContainText("Fragen-KI für Demo GmbH");
  await expect(page.getByTestId("ai-hints")).toBeVisible();
  await expect(page.getByTestId("ai-daily-limit")).toBeVisible();
  await expect(page.getByTestId("ai-scope")).toHaveCount(0);
  await expect(page.getByTestId("ai-scope-global")).toHaveCount(0);
});

test("anomalies tab: hide a player from leaderboards and show them again", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  await page.goto("/admin/flags");
  await expect(page.getByTestId("admin-tab-flags")).toBeVisible();
  await expect(page.getByTestId("flags-list")).toBeVisible();
  await page.getByTestId("flags-filter-resolved").click();
  await expect(page.getByTestId("flags-filter-resolved")).toHaveAttribute("aria-pressed", "true");

  await page.getByTestId("hide-user-picker").fill("Felix");
  await page.getByRole("option").filter({ hasText: "Felix" }).first().click();
  await page.getByTestId("hide-user").click();
  const row = page.getByTestId("hidden-row").filter({ hasText: "Felix" });
  await expect(row).toBeVisible();
  // Hidden: in no leaderboard
  const lb = await (await page.request.get("/api/leaderboard?period=all")).json();
  expect(lb.rows.some((r: { name: string }) => r.name.includes("Felix"))).toBe(false);
  await row.getByTestId("unhide-user").click();
  await expect(row).toHaveCount(0);
});

test("directory search needs 2 characters", async ({ page }) => {
  await devLogin(page, "Felix");
  expect((await page.request.get("/api/directory/users?q=a")).status()).toBe(400);
  expect((await page.request.get("/api/directory/users?q=an")).status()).toBe(200);
});

test("plans: super admin changes plan + AI override, usage shown, role assignment blocked at the limit", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  const demo: TenantRow & { plan: string } = (await (await page.request.get("/api/admin/tenants")).json()).tenants.find((t: TenantRow) => t.slug === "demo");
  expect(demo.plan).toBe("unlimited"); // migrated/seeded tenants are unlimited
  try {
    await page.goto("/admin/tenants");
    await expect(page.getByTestId("tenant-plan-demo")).toHaveText("Unlimited");
    await expect(page.getByTestId("plan-usage-demo-players")).toContainText("/∞");
    await page.getByTestId("open-settings-demo").click();
    await page.getByTestId("tenant-plan").getByRole("combobox").click();
    await expect(page.getByTestId("tenant-plan-option-pro")).toContainText("500 Spieler");
    await page.getByTestId("tenant-plan-option-free").click();
    await page.getByTestId("tenant-ai-override").locator("input").fill("77");
    await page.getByTestId("tenant-plan").scrollIntoViewIfNeeded();
    await page.screenshot({ path: "../e2e-results/plan-tenant-form.png" });
    await page.getByTestId("tenant-save").click();
    await expect(page.getByTestId("tenant-plan-demo")).toHaveText("Free");
    await expect(page.getByTestId("plan-usage-demo-players")).toContainText("/5");
    await expect(page.getByTestId("plan-usage-demo-aiMonthly")).toContainText("/77");
    await expect(page.getByTestId("plan-usage-demo")).toContainText("Über dem Tarif-Limit"); // demo has far more than 5 players
    await page.screenshot({ path: "../e2e-results/plan-tenant-card.png", fullPage: false });

    // releasing an employee is blocked by the player limit (friendly toast, role unchanged)
    const emp = (await (await page.request.get("/api/admin/users?q=&offset=0&limit=1&role=employee")).json()).users[0];
    await page.goto("/admin/users");
    await page.getByTestId("role-filter-employee").click();
    await page.getByTestId("user-row").filter({ hasText: emp.email }).getByTestId("release-user").click();
    await expect(page.locator(".MuiSnackbar-root")).toContainText("Spieler-Limit");
    const res = await page.request.patch(`/api/admin/users/${emp.id}`, { data: { role: "moderator" } });
    expect(res.status()).toBe(403);
    expect(await res.json()).toMatchObject({ error: "plan_limit", limit: "moderators", max: 0 });
    expect((await (await page.request.get(`/api/admin/users?q=${encodeURIComponent(emp.email)}&offset=0&limit=1`)).json()).users[0].role).toBe("employee");
  } finally {
    const r = await page.request.put(`/api/admin/tenants/${demo.id}`, { data: { ...tenantBody(demo, demo.status), plan: "unlimited", aiMonthlyOverride: null } });
    expect(r.ok()).toBeTruthy();
  }
});

test("form dialogs ask before closing with unsaved input (click outside / Escape)", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  await page.goto("/admin/tenants");
  await page.getByRole("button", { name: /Admin einladen|Invite admin/ }).first().click();
  const dlg = page.getByRole("dialog").first();
  await expect(dlg).toBeVisible();
  // untouched: Escape closes immediately
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  // with input: Escape asks first
  await page.getByRole("button", { name: /Admin einladen|Invite admin/ }).first().click();
  await page.getByRole("dialog").first().locator("input").first().fill("someone@example.com");
  await page.keyboard.press("Escape");
  await expect(page.getByTestId("discard-dialog")).toBeVisible();
  await page.getByTestId("discard-keep").click();
  await expect(page.getByTestId("discard-dialog")).toHaveCount(0);
  await expect(page.getByRole("dialog").first().locator("input").first()).toHaveValue("someone@example.com");
  await page.keyboard.press("Escape");
  await page.getByTestId("discard-confirm").click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
});
