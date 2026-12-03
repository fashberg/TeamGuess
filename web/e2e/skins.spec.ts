import { expect, test, type Page } from "@playwright/test";

// Skins: per-user choice (settings), tenant restriction (admin), screenshots of the new skins.

async function devLogin(page: Page, search: string) {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* ignore */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill(search);
  await page.getByTestId("dev-user").filter({ hasText: search }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
}

async function putSkin(page: Page, skin: string) {
  const settings = await (await page.request.get("/api/settings")).json();
  expect((await page.request.put("/api/settings", { data: { ...settings, skin } })).ok()).toBeTruthy();
}

/** Restore the demo tenant's skin settings (all skins, default skin) via the API. */
async function resetTenantSkins(page: Page) {
  const me = await (await page.request.get("/api/me")).json();
  const res = await page.request.put(`/api/admin/tenants/${me.tenant.id}`, {
    data: { name: me.tenant.name, slug: me.tenant.slug, status: me.tenant.status, settings: { skin: "default", allowedSkins: [] } } });
  expect(res.ok(), await res.text()).toBeTruthy();
}

test("player picks a skin in the settings – applied instantly and kept after reload", async ({ page }) => {
  await devLogin(page, "Jonas");
  await putSkin(page, "");
  try {
    await page.goto("/settings");
    await expect(page.getByTestId("skin-picker")).toBeVisible();
    await expect(page.getByTestId("skin-option-team")).toHaveAttribute("aria-pressed", "true");
    const saved = page.waitForResponse((r) => r.url().endsWith("/api/settings") && r.request().method() === "PUT");
    await page.getByTestId("skin-option-notebook").click();
    await expect(page.locator("html")).toHaveAttribute("data-skin", "notebook");
    expect((await saved).ok()).toBeTruthy();
    await page.reload();
    await expect(page.getByTestId("skin-option-notebook")).toHaveAttribute("aria-pressed", "true");
    await expect(page.locator("html")).toHaveAttribute("data-skin", "notebook");
    const me = await (await page.request.get("/api/me")).json();
    expect(me.skins.effective).toBe("notebook");
    expect(me.skins.allowed).not.toContain("company"); // private skin is not part of "all skins"
    // back to the team default
    await page.getByTestId("skin-option-team").click();
    await expect(page.locator("html")).toHaveAttribute("data-skin", "default");
  } finally {
    await putSkin(page, "");
  }
});

test("admin restricts skins – the picker only offers allowed ones", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  await resetTenantSkins(page);
  try {
    await page.goto("/admin/tenants");
    await page.getByTestId("open-settings-demo").click();
    const editor = page.getByTestId("tenant-editor").first();
    const all = editor.getByTestId("tenant-skins-all");
    await all.scrollIntoViewIfNeeded();
    await expect(all.locator("input")).toBeChecked();
    await all.click();
    await expect(editor.getByTestId("tenant-skins-list")).toBeVisible();
    // the private custom skin is only offered once the tenant has a brand package
    await expect(editor.getByTestId("tenant-skin-allow-company")).toHaveCount(0);
    await editor.getByTestId("tenant-skin-allow-arcade").uncheck();
    await editor.getByTestId("tenant-skin-allow-notebook").uncheck();
    await editor.getByTestId("tenant-skin-allow-rocket").uncheck();
    await editor.getByTestId("tenant-skin-allow-slate").uncheck();
    await editor.getByTestId("tenant-save").click();
    await expect(page.getByTestId("tenant-editor")).toHaveCount(0);
    const me = await (await page.request.get("/api/me")).json();
    expect(me.skins.allowed).toEqual(["default", "glass"]);

    await page.goto("/settings");
    await expect(page.getByTestId("skin-option-glass")).toBeVisible();
    await expect(page.getByTestId("skin-option-default")).toBeVisible();
    await expect(page.getByTestId("skin-option-team")).toBeVisible();
    await expect(page.getByTestId("skin-option-arcade")).toHaveCount(0);
    await expect(page.getByTestId("skin-option-notebook")).toHaveCount(0);
    // a disallowed skin is rejected by the API
    const settings = await (await page.request.get("/api/settings")).json();
    const bad = await page.request.put("/api/settings", { data: { ...settings, skin: "arcade" } });
    expect(bad.status()).toBe(400);
  } finally {
    await resetTenantSkins(page);
  }
});

// Screenshots (390 px, light + dark) of home and play result for each new skin – for visual review.
const SHOTS = process.env.SKIN_SHOTS_DIR;
test("skin screenshots", async ({ page }) => {
  test.skip(!SHOTS, "set SKIN_SHOTS_DIR to take screenshots");
  test.setTimeout(240_000);
  await page.setViewportSize({ width: 390, height: 844 });
  await devLogin(page, "Jonas");
  const shot = async (name: string) => {
    for (const scheme of ["light", "dark"] as const) {
      await page.emulateMedia({ colorScheme: scheme });
      await page.waitForTimeout(350);
      await page.screenshot({ path: `${SHOTS}/${name}-${scheme}.png` });
    }
  };
  try {
    for (const skin of ["arcade", "notebook", "glass", "rocket", "slate"]) {
      await putSkin(page, skin);
      await page.goto("/");
      await expect(page.locator("html")).toHaveAttribute("data-skin", skin);
      await expect(page.getByTestId("hero")).toBeVisible();
      await shot(`${skin}-home`);
      await page.getByTestId("play-button").click();
      await expect(page.getByTestId("question-text")).toBeVisible();
      await page.waitForTimeout(400);
      await shot(`${skin}-question`);
      await page.getByTestId("option-0").click();
      await expect(page.getByTestId("result")).toBeVisible();
      await page.waitForTimeout(900);
      await shot(`${skin}-result`);
      await page.goto("/leaderboard");
      await page.waitForTimeout(600);
      await shot(`${skin}-leaderboard`);
      await page.goto("/settings");
      await page.waitForTimeout(400);
      await shot(`${skin}-settings`);
    }
  } finally {
    await putSkin(page, "");
  }
});

test("skin screenshots: admin skin fields + login page", async ({ page }) => {
  test.skip(!SHOTS, "set SKIN_SHOTS_DIR to take screenshots");
  test.setTimeout(180_000);
  await page.setViewportSize({ width: 390, height: 844 });
  await devLogin(page, "Sam Admin");
  const shot = async (name: string) => {
    for (const scheme of ["light", "dark"] as const) {
      await page.emulateMedia({ colorScheme: scheme });
      await page.waitForTimeout(350);
      await page.screenshot({ path: `${SHOTS}/${name}-${scheme}.png` });
    }
  };
  const me = await (await page.request.get("/api/me")).json();
  try {
    for (const skin of ["arcade", "notebook", "glass", "rocket", "slate"]) {
      await putSkin(page, skin);
      await page.goto("/admin/tenants");
      await page.getByTestId("open-settings-demo").click();
      const all = page.getByTestId("tenant-skins-all");
      if (await all.locator("input").isChecked()) await all.click();
      await page.getByTestId("tenant-skins-list").scrollIntoViewIfNeeded();
      await shot(`${skin}-admin`);
      // login page in the tenant default skin
      await page.request.put(`/api/admin/tenants/${me.tenant.id}`, {
        data: { name: me.tenant.name, slug: me.tenant.slug, status: me.tenant.status, settings: { skin, allowedSkins: [] } } });
      const ctx = await page.context().browser()!.newContext({ viewport: { width: 390, height: 844 }, locale: "de-DE" });
      const anon = await ctx.newPage();
      await anon.goto("/login/demo");
      await expect(anon.locator("html")).toHaveAttribute("data-skin", skin);
      for (const scheme of ["light", "dark"] as const) {
        await anon.emulateMedia({ colorScheme: scheme });
        await anon.waitForTimeout(400);
        await anon.screenshot({ path: `${SHOTS}/${skin}-login-${scheme}.png` });
      }
      await ctx.close();
    }
  } finally {
    await putSkin(page, "");
    await resetTenantSkins(page);
  }
});
