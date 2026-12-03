import { expect, test, type Page } from "@playwright/test";

// Gender of colleagues (company edition): inferred from the first name, shown to staff in Admin → Benutzer, the user
// data dialog and the gender tab; overridable by admins and moderators; Gesichts-Match setting in the tenant form.

async function devLogin(page: Page, search: string) {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill(search);
  await page.getByTestId("dev-user").filter({ hasText: search }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
}

type GenderInfo = { gender: string; genderSource: string; genderName: string; genderPhoto: string; genderOverride: string };
type Person = { id: string; displayName: string; genderInfo: GenderInfo };

/** A demo person whose gender comes from a male first name (no photo estimate, no override). */
async function malePerson(page: Page) {
  const res = await page.request.get("/api/admin/genders");
  expect(res.ok()).toBeTruthy();
  const people: Person[] = (await res.json()).people;
  const p = people.find((x) => x.genderInfo.genderSource === "name" && x.genderInfo.gender === "m" && !x.genderInfo.genderOverride
    && people.filter((y) => y.displayName === x.displayName).length === 1);
  expect(p, "demo person with a male first name").toBeTruthy();
  return p!;
}

test("admin sees the inferred gender, corrects it in the gender tab and resets it in the override dialog", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  const me = await (await page.request.get("/api/me")).json();
  test.skip(me.tenant.edition === "family", "company tenant required");
  const p = await malePerson(page);
  try {
    await page.goto("/profile"); // admins: wide bar to the admin area
    await expect(page.getByTestId("profile-admin-bar")).toHaveText("Zur Administration");
    // Admin → Benutzer: compact chip ♂ with the source in the tooltip/aria label
    await page.goto("/admin/users");
    await page.getByPlaceholder("Suchen", { exact: true }).fill(p.displayName);
    const row = page.getByTestId("user-row").filter({ hasText: p.displayName });
    await expect(row).toHaveCount(1);
    const chip = row.getByTestId("gender-chip");
    await expect(chip).toHaveText("♂");
    await expect(chip).toHaveAttribute("aria-label", "Geschlecht: männlich – Quelle: Vorname");

    // Admin → Geschlecht: override to female
    await page.getByTestId("admin-tab-gender").click();
    await expect(page.getByTestId("gender-intro")).toContainText("nie angezeigt");
    await page.getByTestId("gender-search").fill(p.displayName);
    const grow = page.getByTestId("gender-row").filter({ hasText: p.displayName });
    await expect(grow).toHaveCount(1);
    await expect(grow.getByTestId("gender-row-text")).toHaveText("männlich · Vorname");
    await grow.getByTestId("gender-select").locator("[role=combobox]").click();
    await page.getByTestId("gender-option-f").click();
    await expect(grow.getByTestId("gender-row-text")).toHaveText("weiblich · manuell korrigiert");
    await expect(grow).toHaveAttribute("data-group", "m"); // grouped by the detected data (first name) …
    await page.getByTestId("gender-filter-override").locator("[role=combobox]").click();
    await page.getByTestId("gender-filter-override-yes").click();
    await expect(page.getByTestId("gender-row").filter({ hasText: p.displayName })).toHaveCount(1);
    await expect(grow).toHaveAttribute("data-group", "f"); // … with the filter "corrected: yes" by the corrected data
    // manual age group: shown on the row, filterable, back to automatic
    await grow.getByTestId("age-select").locator("[role=combobox]").click();
    await page.getByTestId("age-option-50-59").click();
    await expect(grow.getByTestId("gender-row-age")).toHaveText("Alter 50–59 · manuell korrigiert");
    await page.getByTestId("gender-filter-age").locator("[role=combobox]").click();
    await page.getByTestId("gender-filter-age-50-59").click();
    await expect(page.getByTestId("gender-row").filter({ hasText: p.displayName })).toHaveCount(1);
    await expect(page.locator('[data-testid=gender-age-group][data-group=f][data-age="50-59"]')).toContainText("Alter 50–59");
    await grow.getByTestId("age-select").locator("[role=combobox]").click();
    await page.getByTestId("age-option-auto").click();
    await expect(page.getByTestId("gender-row").filter({ hasText: p.displayName })).toHaveCount(0); // no longer 50–59
    const after = (await (await page.request.get("/api/admin/genders")).json()).people.find((x: Person) => x.id === p.id) as Person;
    expect(after.genderInfo).toMatchObject({ gender: "f", genderSource: "override", genderOverride: "f", genderName: "m" });

    // Users list refreshes (shared tag): chip ♀, source "manuell korrigiert"
    await page.getByTestId("admin-tab-users").click();
    await page.getByPlaceholder("Suchen", { exact: true }).fill(p.displayName);
    await expect(page.getByTestId("user-row").filter({ hasText: p.displayName }).getByTestId("gender-chip"))
      .toHaveAttribute("aria-label", "Geschlecht: weiblich – Quelle: manuell korrigiert");

    // User data tab: gender column marked as overridden; override dialog shows the automatic value; uncheck → automatic again
    await page.goto("/admin/userdata");
    await expect(page.getByTestId("userdata")).toBeVisible();
    await page.getByTestId("userdata-search").fill(p.displayName);
    await expect(page.getByTestId("userdata-row")).toHaveCount(1);
    await expect(page.getByTestId("userdata-row").getByTestId("userdata-gender")).toContainText("weiblich (manuell korrigiert)");
    await page.getByTestId("userdata-override").click();
    await expect(page.getByTestId("override-dialog")).toBeVisible();
    await expect(page.getByTestId("override-check-gender").locator("input")).toBeChecked();
    await page.getByTestId("override-check-gender").locator("input").uncheck();
    await expect(page.getByTestId("override-imported-gender")).toHaveValue("männlich (Vorname)");
    await page.getByTestId("override-save").click();
    await expect(page.getByTestId("override-dialog")).toHaveCount(0);
    await expect(page.getByTestId("userdata-row").getByTestId("userdata-gender")).toContainText("männlich (Vorname)");

    // …and set it via the override dialog (checked → select)
    await page.getByTestId("userdata-override").click();
    await page.getByTestId("override-check-gender").locator("input").check();
    await page.getByTestId("override-row-gender").locator("[role=combobox]").click();
    await page.getByTestId("override-gender-x").click();
    await page.getByTestId("override-save").click();
    await expect(page.getByTestId("override-dialog")).toHaveCount(0);
    await expect(page.getByTestId("userdata-row").getByTestId("userdata-gender")).toContainText("unbekannt (manuell korrigiert)");
    const ov = await (await page.request.get(`/api/admin/users/${p.id}/overrides`)).json();
    expect(ov.overridden).toContain("gender");
    expect(ov.genderAuto).toEqual({ gender: "m", source: "name" });
  } finally {
    await page.request.put(`/api/admin/users/${p.id}/gender`, { data: { gender: null } });
  }
  const restored = (await (await page.request.get("/api/admin/genders")).json()).people.find((x: Person) => x.id === p.id) as Person;
  expect(restored.genderInfo.genderSource).toBe("name");
});

test("tenant settings show the Gesichts-Match setting with status and privacy hint", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  const me = await (await page.request.get("/api/me")).json();
  const st = await (await page.request.get("/api/admin/face-match")).json();
  await page.goto("/admin/tenants");
  await page.getByTestId(`open-settings-${me.tenant.slug}`).click();
  const field = page.getByTestId("tenant-face-match");
  await expect(field).toBeVisible();
  await expect(field.getByTestId("face-match-privacy")).toContainText("lokal auf dem Server");
  if (!st.available) await expect(field.getByTestId("face-match-unavailable")).toContainText("Modell nicht installiert");
  else if (st.mode === "local") await expect(field.getByTestId("face-match-progress")).toContainText(`von ${st.total} Fotos analysiert`);
  await field.locator("[role=combobox]").click();
  await expect(page.getByTestId("face-match-option-inherit")).toContainText(st.global === "off" ? "Aus" : "Lokal");
  await page.keyboard.press("Escape");

  // platform default (super admin): Admin → Einstellungen → Spiel
  await page.goto("/admin/settings");
  await expect(page.getByTestId("platform-face-match")).toBeVisible();
});

test("moderator sees the gender tab", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  const me = await (await page.request.get("/api/me")).json();
  test.skip(me.tenant.edition === "family", "company tenant required");
  const users = (await (await page.request.get("/api/admin/users?role=player&limit=50")).json()).users as { id: string; displayName: string; role: string }[];
  const cand = users.find((u) => u.role === "player");
  test.skip(!cand, "no player to promote");
  const res = await page.request.patch(`/api/admin/users/${cand!.id}`, { data: { role: "moderator" } });
  test.skip(!res.ok(), "plan allows no moderators");
  try {
    await page.context().clearCookies();
    await devLogin(page, cand!.displayName);
    await page.goto("/profile"); // wide bar to the admin area, labelled for moderators
    await expect(page.getByTestId("profile-admin-bar")).toHaveText("Zur Moderation");
    await page.getByTestId("profile-admin-bar").click();
    await expect(page).toHaveURL(/\/admin/);
    await page.goto("/admin");
    await expect(page.getByTestId("admin-tab-gender")).toBeVisible();
    await expect(page.getByTestId("admin-tab-users")).toHaveCount(0);
    await page.getByTestId("admin-tab-gender").click();
    await expect(page.getByTestId("gender-review")).toBeVisible();
    await expect(page.getByTestId("gender-row").first()).toBeVisible();
  } finally {
    await page.context().clearCookies();
    await devLogin(page, "Sam Admin");
    await page.request.patch(`/api/admin/users/${cand!.id}`, { data: { role: "player" } });
  }
});
