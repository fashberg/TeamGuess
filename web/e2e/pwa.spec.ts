import { expect, test, type Page } from "@playwright/test";

// "Install as app" (PWA): profile entry, device-specific dialog, per-tenant manifest.

const IPHONE_SAFARI = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1";

async function devLogin(page: Page, search: string) {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill(search);
  await page.getByTestId("dev-user").filter({ hasText: search }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
}

function watchIntl(page: Page) {
  const errors: string[] = [];
  page.on("console", (m) => { if (/MISSING_MESSAGE|FORMATTING_ERROR|INVALID_KEY/.test(m.text())) errors.push(m.text()); });
  return errors;
}

/** Entries of the profile menu in order (test ids). */
async function menuOrder(page: Page) {
  return page.locator("[data-testid^='profile-']").evaluateAll((els) => els.map((e) => e.getAttribute("data-testid")));
}

test("profile: 'install as app' sits right before logout; iPhone Safari gets the share steps", async ({ browser }) => {
  const ctx = await browser.newContext({ userAgent: IPHONE_SAFARI, locale: "de-DE", viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const page = await ctx.newPage();
  const intl = watchIntl(page);
  await devLogin(page, "Felix");
  await page.goto("/profile");
  const item = page.getByTestId("profile-install");
  await expect(item).toBeVisible();
  await expect(item).toContainText("Als App installieren");
  const order = await menuOrder(page);
  expect(order.indexOf("profile-install")).toBe(order.indexOf("profile-logout") - 1);

  await item.click();
  const dialog = page.getByTestId("install-dialog");
  await expect(dialog).toBeVisible();
  await expect(dialog.getByTestId("install-steps-ios-safari")).toBeVisible();
  await expect(dialog).toContainText("Teilen");
  await expect(dialog).toContainText("Zum Home-Bildschirm");
  await expect(dialog).toContainText("Hinzufügen");
  await expect(dialog.getByTestId("install-button")).toHaveCount(0);
  expect(intl).toEqual([]);
  await ctx.close();
});

test("profile: a captured beforeinstallprompt shows the install button, accepting shows 'done'", async ({ page }) => {
  const intl = watchIntl(page);
  await devLogin(page, "Felix");
  await page.goto("/profile");
  await expect(page.getByTestId("profile-install")).toBeVisible();
  // Fake Chromium's install prompt event (headless Chromium does not fire it for localhost reliably)
  await page.evaluate(() => {
    const e = new Event("beforeinstallprompt", { cancelable: true }) as Event & Record<string, unknown>;
    e.prompt = () => { (window as unknown as { __prompted: boolean }).__prompted = true; return Promise.resolve(); };
    e.userChoice = Promise.resolve({ outcome: "accepted", platform: "web" });
    window.dispatchEvent(e);
  });
  await page.getByTestId("profile-install").click();
  const button = page.getByTestId("install-dialog").getByTestId("install-button");
  await expect(button).toBeVisible();
  await expect(button).toHaveText(/Installieren/);
  await button.click();
  await expect(page.getByTestId("install-done")).toContainText("Fertig – TeamGuess ist jetzt auf deinem Startbildschirm");
  expect(await page.evaluate(() => (window as unknown as { __prompted?: boolean }).__prompted)).toBe(true);
  expect(intl).toEqual([]);
});

test("profile: no install entry when already running as an installed app", async ({ page }) => {
  await page.addInitScript(() => {
    const orig = window.matchMedia.bind(window);
    window.matchMedia = (q: string) => (q.includes("display-mode: standalone")
      ? ({ matches: true, media: q, onchange: null, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {}, dispatchEvent: () => false } as MediaQueryList)
      : orig(q));
  });
  await devLogin(page, "Felix");
  await page.goto("/profile");
  await expect(page.getByTestId("profile-logout")).toBeVisible();
  await expect(page.getByTestId("profile-about")).toBeVisible();
  await expect(page.getByTestId("profile-install")).toHaveCount(0);
});

test("manifest: per-tenant name, PNG icons; app pages point at the tenant manifest", async ({ page, request }) => {
  const generic = await request.get("/manifest.webmanifest");
  expect(generic.ok()).toBe(true);
  expect(generic.headers()["content-type"]).toContain("application/manifest+json");
  const g = await generic.json();
  expect(g.name).toContain("TeamGuess");
  expect(g.display).toBe("standalone");
  expect(g.icons.some((i: { sizes: string; purpose: string }) => i.sizes === "512x512" && i.purpose === "maskable")).toBe(true);

  const tenant = await (await request.get("/api/auth/tenant/demo")).json() as { name: string };
  const m = await (await request.get("/manifest.webmanifest?t=demo")).json();
  expect(m.name).toBe(`${tenant.name} – TeamGuess`);
  expect(m.start_url).toBe("/");
  expect(m.scope).toBe("/");
  expect((await request.get("/icons/icon-192.png")).headers()["content-type"]).toContain("image/png");
  expect((await request.get("/icons/apple-touch-icon.png")).ok()).toBe(true);

  await devLogin(page, "Felix");
  await expect(page.locator('link[rel="manifest"]')).toHaveAttribute("href", "/manifest.webmanifest?t=demo");
});
