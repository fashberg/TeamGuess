import { execFileSync } from "node:child_process";
import { expect, test, type Page } from "@playwright/test";

async function devLogin(page: Page, search: string) {
  // Suppress the daily bonus dialog (once a day on the home page) – it would intercept clicks
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill(search);
  await page.getByTestId("dev-user").filter({ hasText: search }).first().click(); // only click after filtering
  await expect(page.getByTestId("play-button")).toBeVisible();
}

/** next-intl reports missing translations as console errors (MISSING_MESSAGE / FORMATTING_ERROR). */
function watchIntl(page: Page) {
  const errors: string[] = [];
  page.on("console", (m) => { if (/MISSING_MESSAGE|FORMATTING_ERROR|INVALID_KEY/.test(m.text())) errors.push(m.text()); });
  return errors;
}

test("home shows invite card with QR and about tile; /about shows version and SBOM", async ({ page }) => {
  const intl = watchIntl(page);
  await devLogin(page, "Felix");
  await expect(page.getByTestId("invite-card")).toBeVisible();
  await expect(page.getByTestId("invite-qr")).toHaveAttribute("src", /^data:image\/png;base64,|\.png/);
  await expect(page.getByTestId("invite-link")).toContainText("/login/demo?ref=");
  await expect(page.getByTestId("about-tile")).toBeVisible();
  await expect(page.getByTestId("about-tile").locator("a")).toHaveAttribute("href", "/about");
  // Cards above load asynchronously (layout shifts) → repeat the click if needed
  await expect(async () => {
    await page.getByTestId("about-tile").click();
    await expect(page).toHaveURL(/\/about$/, { timeout: 2_000 });
  }).toPass({ timeout: 15_000 });
  await expect(page.getByTestId("about-version")).toContainText(/Version \S+/);
  await expect(page.getByText(/Vibecoded .*Folke Ashberg/)).toBeVisible();
  const list = page.getByTestId("sbom-list");
  await expect(list).toBeVisible();
  await expect(list.locator(":scope > div").first()).toBeVisible();
  expect(await list.locator(":scope > div").count()).toBeGreaterThan(5);
  expect(intl).toEqual([]);
});

test("help page: tile on home and link in profile, all rule sections render", async ({ page }) => {
  const intl = watchIntl(page);
  await devLogin(page, "Felix");
  await expect(page.getByTestId("help-tile").locator("a")).toHaveAttribute("href", "/help");
  await page.goto("/profile");
  await expect(page.getByTestId("profile-help")).toHaveAttribute("href", "/help");
  await page.getByTestId("profile-help").click();
  await expect(page).toHaveURL(/\/help$/);
  for (const id of ["timing", "scoring", "levels", "penalty", "modes", "selection", "own", "fair"]) {
    await expect(page.getByTestId(`help-${id}`)).toBeVisible();
  }
  await expect(page.getByTestId("help-timing")).toContainText("60");
  await page.getByTestId("help-selection").click();
  await expect(page.getByTestId("help-selection")).toContainText(/Lerntrainer|Learn trainer/);
  // Privacy: the help section links to /privacy; /about too. /privacy: opt-out first, learning coach link, then the notice
  await page.goto("/help#privacy");
  await expect(page.getByTestId("help-privacy").getByRole("button").first()).toHaveAttribute("aria-expanded", "true");
  await expect(page.getByTestId("help-privacy-link")).toHaveAttribute("href", "/privacy");
  await page.goto("/about");
  await page.getByTestId("about-privacy").click();
  await expect(page).toHaveURL(/\/privacy$/);
  await expect(page.getByTestId("privacy-optout").getByTestId("optout-switch")).toBeVisible();
  await expect(page.getByTestId("privacy-learn-trainer").locator("a")).toHaveAttribute("href", "/settings#learn-trainer");
  await expect(page.getByTestId("privacy-text")).toContainText(/Opt-out/);
  expect(intl).toEqual([]);
});

test("profile shows invited section; public profile has no edit button", async ({ page }) => {
  const intl = watchIntl(page);
  await devLogin(page, "Felix");
  await page.goto("/profile");
  await expect(page.locator("#invited")).toBeVisible();
  const me = await (await page.request.get("/api/me")).json();
  const lb = await (await page.request.get("/api/leaderboard?period=all")).json();
  let other: string | undefined = lb.rows?.find((r: { userId: string }) => r.userId !== me.user.id)?.userId;
  if (!other) {
    const rnd = await (await page.request.get(`/api/directory/random?n=1&exclude=${me.user.id}`)).json();
    other = rnd.users[0].id;
  }
  await page.goto(`/people/${other}`);
  await expect(page.getByTestId("public-profile")).toBeVisible();
  await expect(page.getByTestId("profile-name")).toBeVisible();
  await expect(page.getByTestId("profile-edit")).toHaveCount(0);
  // Clicking the photo enlarges it, another click closes it
  if (await page.getByTestId("avatar-zoom").count()) {
    await page.getByTestId("avatar-zoom").first().click();
    await expect(page.getByTestId("avatar-zoomed")).toBeVisible();
    await page.getByTestId("avatar-zoomed").click();
    await expect(page.getByTestId("avatar-zoomed")).toHaveCount(0);
  }
  // Unknown ID → notice instead of crash
  await page.goto("/people/00000000-0000-0000-0000-000000000000");
  await expect(page.getByText(/Profil gibt es nicht|profile doesn't exist/)).toBeVisible();
  expect(intl).toEqual([]);
});

test("admin autogen: level overview and specials with live preview", async ({ page }) => {
  const intl = watchIntl(page);
  await devLogin(page, "Sam Admin");
  await page.goto("/admin/autogen");
  await page.getByTestId("autogen-levels").click();
  await expect(page.getByTestId("level-overview")).toBeVisible();
  await expect(page.getByTestId("tier-1")).toBeVisible();
  await expect(page.getByTestId("tier-1")).toContainText(/Level 1/);
  await page.getByTestId("autogen-specials").click();
  await expect(page).toHaveURL(/\/admin\/autogen\/specials/);
  await expect(page.getByTestId("specials")).toBeVisible();
  await expect(page.getByTestId("special-row").first()).toBeVisible();
  await page.getByTestId("specials-add").click();
  await expect(page.getByTestId("special-preview")).toBeVisible({ timeout: 15_000 });
  await expect(page.getByTestId("special-save")).toBeEnabled();
  await page.getByRole("button", { name: /Abbrechen|Cancel/ }).click();
  expect(intl).toEqual([]);
});

test("english UI has no missing translations on the new pages", async ({ browser }) => {
  const ctx = await browser.newContext({ locale: "en-US" });
  const page = await ctx.newPage();
  const intl = watchIntl(page);
  await devLogin(page, "Sam Admin");
  await expect(page.getByTestId("invite-card")).toContainText("Invite colleagues");
  for (const path of ["/about", "/profile", "/admin/autogen", "/admin/autogen/specials", "/play"]) {
    await page.goto(path);
    await page.waitForLoadState("networkidle");
    await expect(page.locator("body")).not.toContainText(/\b(about|invite|daily|specials|admin|play|profile|realtime)\.[a-z][a-zA-Z]+\b/);
  }
  expect(intl).toEqual([]);
  await ctx.close();
});

/** Demo user who has never logged in (first_login_at IS NULL) – only reliably determinable via the DB. */
function neverLoggedInUser(): string | null {
  const url = process.env.DATABASE_URL ?? "postgres://teamguess:teamguess@localhost:55432/teamguess?sslmode=disable";
  try {
    const out = execFileSync("psql", [url, "-Atc",
      `SELECT u.id FROM users u JOIN tenants t ON t.id=u.tenant_id
       WHERE t.slug='demo' AND u.first_login_at IS NULL
         AND NOT EXISTS (SELECT 1 FROM player_stats ps WHERE ps.user_id=u.id)
         AND NOT EXISTS (SELECT 1 FROM referrals r WHERE r.invitee_id=u.id)
       ORDER BY random() LIMIT 1`], { encoding: "utf8", timeout: 10_000 }).trim();
    return out || null;
  } catch {
    return null;
  }
}

test("referral: invitee's first login credits the inviter", async ({ page, browser }) => {
  const invitee = neverLoggedInUser();
  test.skip(!invitee, "psql/DB not reachable or no never-logged-in demo user left");
  await devLogin(page, "Felix");
  const ref = await (await page.request.get("/api/me/referral")).json();
  expect(ref.code).toBeTruthy();
  expect(ref.link).toContain(`/login/demo?ref=${ref.code}`);

  const ctx = await browser.newContext();
  const b = await ctx.newPage();
  // same path as the login page with ?ref=… (set cookie), then dev login as B
  expect((await b.request.post("/api/auth/ref", { data: { code: ref.code } })).ok()).toBeTruthy();
  expect((await b.request.post("/api/auth/dev/login", { data: { tenant: "demo", userId: invitee } })).ok()).toBeTruthy();
  await ctx.close();

  await expect.poll(async () => {
    const r = await (await page.request.get("/api/me/referrals")).json();
    return r.referrals.map((x: { userId: string }) => x.userId);
  }, { timeout: 10_000 }).toContain(invitee);
  await page.goto("/profile#invited");
  await expect(page.getByTestId("invited-row").first()).toBeVisible();
});

test("learn trainer: progress on profile; turning it off asks first and deletes the progress", async ({ page }) => {
  const intl = watchIntl(page);
  await devLogin(page, "Lena Köhler");
  // Initial state: trainer on (earlier runs may have turned it off)
  const settings = await (await page.request.get("/api/settings")).json();
  await page.request.put("/api/settings", { data: { ...settings, learnTrainer: true } });
  await page.goto("/profile");
  await expect(page.getByTestId("learn-progress")).toBeVisible();
  await expect(page.getByTestId("learn-facet-face")).toContainText(/\d+ von \d+|\d+ of \d+/);

  await page.goto("/settings");
  const sw = page.getByTestId("learn-trainer-switch").locator("input");
  await expect(sw).toBeChecked();
  await sw.click();
  await expect(page.getByTestId("learn-trainer-confirm")).toBeVisible();
  await page.getByRole("button", { name: /Abbrechen|Cancel/ }).click();
  await expect(sw).toBeChecked(); // cancelled → stays on
  await sw.click();
  // Switch shows the state optimistically – wait for the saved setting
  await Promise.all([
    page.waitForResponse((r) => r.url().endsWith("/api/settings") && r.request().method() === "PUT" && r.ok()),
    page.getByTestId("learn-trainer-confirm").click(),
  ]);
  await expect(sw).not.toBeChecked();
  expect((await (await page.request.get("/api/me/knowledge")).json()).active).toBe(false);
  await page.goto("/profile");
  await expect(page.getByTestId("profile-edit")).toBeVisible();
  await expect(page.getByTestId("learn-progress")).toHaveCount(0);
  // turn back on (no confirmation)
  await page.goto("/settings");
  await page.getByTestId("learn-trainer-switch").locator("input").click();
  await expect(page.getByTestId("learn-trainer-switch").locator("input")).toBeChecked();
  expect(intl).toEqual([]);
});

test("avatar menu: profile first, same entries as the profile list without 'my questions'", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  await page.getByTestId("account-menu-button").click();
  const items = page.getByTestId("account-menu").locator("[data-testid^=account-menu-]");
  await expect(items.first()).toHaveAttribute("data-testid", "account-menu-profile");
  for (const k of ["settings", "admin", "help", "privacy", "about", "logout"]) await expect(page.getByTestId(`account-menu-${k}`)).toBeVisible();
  await expect(page.getByTestId("account-menu-my-questions")).toHaveCount(0);
  await page.getByTestId("account-menu-privacy").click();
  await expect(page).toHaveURL(/\/privacy$/);
  await expect(page.getByTestId("account-menu")).toBeHidden();
  // the profile page keeps the full list incl. "my questions"
  await page.goto("/profile");
  await expect(page.getByTestId("profile-my-questions")).toHaveAttribute("href", "/my-questions");
  await expect(page.getByTestId("profile-logout")).toBeVisible();
});

test("closed beta: the invite card is greyed out, link and QR blurred, with a hint", async ({ page }) => {
  await page.route("**/api/me", async (route) => {
    const res = await route.fetch();
    const json = await res.json();
    if (json.tenant) json.tenant.status = "beta";
    await route.fulfill({ response: res, json });
  });
  await devLogin(page, "Sam Admin");
  const card = page.getByTestId("invite-card");
  await expect(card).toHaveAttribute("data-disabled", "true");
  await expect(card.getByTestId("invite-beta-disabled")).toHaveText("Im Closed-Beta-Modus deaktiviert – nur Admins können einladen");
  await expect(card.getByTestId("invite-copy")).toBeDisabled();
  expect(await card.getByTestId("invite-qr").evaluate((el) => getComputedStyle(el).filter)).toContain("blur");
});

test("home: greeting + play always first (after the tenant switcher and the 1:1 duel card), help and about always last", async ({ page }) => {
  await devLogin(page, "Sam");
  for (let i = 0; i < 3; i++) { // the cards in between are shuffled per visit
    if (i) { await page.reload(); await expect(page.getByTestId("play-button")).toBeVisible(); }
    const hero = page.getByTestId("hero");
    const ids = await hero.locator("xpath=..").evaluate((el) => [...el.children].map((c) => c.getAttribute("data-testid")).filter((id) => id && id !== "tenant-switcher" && id !== "duel-home-card"));
    expect(ids[0]).toBe("hero");
    expect(ids.slice(-2)).toEqual(["help-tile", "about-tile"]);
  }
});

test.describe("search fields ready to type", () => {
  test("phone: no focus (no keyboard pop-up)", async ({ page }) => {
    await devLogin(page, "Sam");
    await page.goto("/people");
    await expect(page.getByTestId("company-search")).toBeVisible();
    await expect(page.getByTestId("company-search")).not.toBeFocused();
  });
  test.describe("desktop", () => {
    test.use({ isMobile: false, hasTouch: false, viewport: { width: 1280, height: 800 } });
    test("company page focuses the search", async ({ page }) => {
      await devLogin(page, "Sam");
      await page.goto("/people");
      await expect(page.getByTestId("company-search")).toBeFocused();
    });
  });
});

test("key / opens the person search and leads to the business card", async ({ page }) => {
  await devLogin(page, "Sam");
  await page.keyboard.press("/");
  const input = page.getByTestId("person-search");
  await expect(input).toBeFocused();
  await input.fill("a");
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/people\/[0-9a-f-]{36}$/);
});

test("create wizard: back on the first step leaves the wizard like the browser's back button", async ({ page }) => {
  await devLogin(page, "Felix");
  await page.goto("/help");
  await page.goto("/create");
  await expect(page.getByTestId("wizard-back")).toBeEnabled();
  await page.getByTestId("wizard-back").click();
  await expect(page).toHaveURL(/\/help$/);
});
