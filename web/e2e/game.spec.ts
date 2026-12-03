import { expect, test, type Page } from "@playwright/test";

async function devLogin(page: Page, search: string) {
  // Suppress the daily bonus dialog (once a day on the home page) – it would intercept clicks
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local"); // local login even with single-tenant mode active
  await page.getByTestId("dev-search").fill(search);
  await page.getByTestId("dev-user").filter({ hasText: search }).first().click(); // only click after filtering
  await expect(page.getByTestId("play-button")).toBeVisible();
}

test("login, play a round, see result and points", async ({ page }) => {
  await devLogin(page, "Admin");
  await page.getByTestId("play-button").click();
  await expect(page.getByTestId("question-text")).toBeVisible();
  await page.getByTestId("option-0").click();
  await expect(page.getByTestId("result")).toBeVisible();
  await page.getByTestId("next").click();
  await expect(page.getByTestId("question-text")).toBeVisible();
  await page.getByTestId("skip").click();
  await expect(page.getByTestId("result")).toContainText(/Übersprungen|Skipped/);
});

test("profile shows own data and edit link", async ({ page }) => {
  await devLogin(page, "Admin");
  await page.goto("/profile");
  await expect(page.getByText("Sam Admin").first()).toBeVisible();
  await expect(page.getByTestId("profile-edit")).toHaveAttribute("href", /myaccount\.microsoft\.com/);
});

test("english browser gets english UI", async ({ browser }) => {
  const ctx = await browser.newContext({ locale: "en-US" });
  const page = await ctx.newPage();
  await page.goto("/login");
  await expect(page.getByText("Welcome to TeamGuess")).toBeVisible();
  await ctx.close();
});

test("dark mode follows system preference", async ({ browser }) => {
  const ctx = await browser.newContext({ colorScheme: "dark" });
  const page = await ctx.newPage();
  await page.goto("/login");
  await expect(page.locator("html")).toHaveClass(/dark/);
  await ctx.close();
});

test("audio toggle cycles music+sfx → sfx → off and persists", async ({ page }) => {
  await devLogin(page, "Felix");
  for (const f of ["quiz-quest.mp3", "quiz-time-2.mp3", "quiz-time-3.mp3", "correct.mp3", "wrong.mp3", "levelup.mp3"]) {
    const res = await page.request.get(`/audio/${f}`);
    expect(res.status(), f).toBe(200);
    expect(res.headers()["content-type"]).toContain("audio");
  }
  // Force the initial state (setting is stored server-side – an aborted run would otherwise leave "off")
  const settings = await (await page.request.get("/api/settings")).json();
  expect((await page.request.put("/api/settings", { data: { ...settings, audio: "all" } })).ok()).toBeTruthy();
  await page.reload();
  const saved = () => page.waitForResponse((r) => r.url().endsWith("/api/settings") && r.request().method() === "PUT");
  const toggle = page.getByTestId("audio-toggle");
  await expect(toggle).toHaveAttribute("data-mode", "all");
  await Promise.all([saved(), toggle.click()]);
  await expect(toggle).toHaveAttribute("data-mode", "sfx");
  await Promise.all([saved(), toggle.click()]);
  await expect(toggle).toHaveAttribute("data-mode", "off");
  await page.reload();
  await expect(page.getByTestId("audio-toggle")).toHaveAttribute("data-mode", "off");
  await Promise.all([saved(), page.getByTestId("audio-toggle").click()]);
  await expect(page.getByTestId("audio-toggle")).toHaveAttribute("data-mode", "all");
});

test("earning a question credit shows the reward dialog", async ({ page }) => {
  test.setTimeout(300_000); // /game/next is limited to 1 question per 1.2 s and 40 per minute
  // Pick a player below level 5 (from level 5 the level gate locks the game without own questions)
  const admin = page.request; // fetch the list as admin first, then clear cookies and log in as a player
  const sam = (await (await admin.get("/api/auth/dev/users?tenant=demo&q=Sam")).json()).users[0];
  await admin.post("/api/auth/dev/login", { data: { tenant: "demo", userId: sam.id } });
  const list = (await (await admin.get("/api/admin/users?role=player&limit=200")).json()).users as { displayName: string; level: number; accountEnabled: boolean; userOptOut: boolean; adminOptOut: boolean }[];
  // only active accounts without opt-out (disabled ones aren't in the dev login; the privacy job deletes their game data)
  const pick = list.find((u) => u.accountEnabled && !u.userOptOut && !u.adminOptOut && u.level <= 2 && /^[A-Za-zÄÖÜäöüß]+ [A-Za-zÄÖÜäöüß-]+$/.test(u.displayName));
  if (!pick) test.skip(true, "keine passende Spieler:in unter Level 5");
  await page.context().clearCookies();
  await devLogin(page, pick!.displayName);
  // Play via API until just before the next reward (rising credit curve: creditNeeded − 1 correct)
  for (let i = 0; i < 400; i++) {
    const me = await (await page.request.get("/api/me")).json();
    if (me.stats.creditProgress === (me.stats.creditNeeded ?? 10) - 1) break;
    const r = await page.request.get("/api/game/next");
    if (r.status() === 429) { // rate limit (too_fast): wait like the app
      await page.waitForTimeout(Math.max((await r.json()).retryAfterMs ?? 1_200, 200));
      continue;
    }
    const q = await r.json();
    await page.request.post("/api/game/answer", { data: { id: q.id, choice: Math.floor(Math.random() * 4) } });
  }
  // Keep playing in the UI until a correct answer triggers the reward
  await page.goto("/play");
  for (let i = 0; i < 60; i++) {
    await page.getByTestId("option-0").click();
    await expect(page.getByTestId("result")).toBeVisible();
    await page.waitForTimeout(1300); // reward intentionally appears shortly after the result
    const levelUpOk = page.getByRole("button", { name: "OK", exact: true });
    if (await levelUpOk.isVisible()) { await levelUpOk.click(); await page.waitForTimeout(1000); }
    if (await page.getByTestId("reward-dialog").isVisible()) break;
    await page.getByTestId("next").click();
  }
  const dialog = page.getByTestId("reward-dialog");
  await expect(dialog).toContainText(/Wunderbar!/);
  await expect(dialog).toContainText(/Kolleg:innen erkannt/);
  await expect(dialog).toContainText(/eigene Frage über dich erstellen/);
  await page.getByTestId("reward-create").click();
  await expect(page).toHaveURL(/\/create/);
});

test("question editor translates live on blur and detects the language", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  const el = await (await page.request.get("/api/questions/eligibility")).json();
  test.skip(!el.canCreate, "kein Credit für den Editor verfügbar");
  await page.goto("/create");
  await page.getByTestId("cat-personal").click();
  const input = page.getByTestId("question-input");
  await input.fill("Wer von uns spielt Schlagzeug in einer Band?");
  await input.blur();
  // provider-agnostic: fake provider returns "[EN] …", real models a real translation
  await expect(page.getByTestId("live-translation")).toContainText(/Deutsch erkannt/, { timeout: 20_000 });
  await expect(page.getByTestId("translation-text")).not.toBeEmpty();
  await input.fill("Who of us plays drums in a band?");
  await input.blur();
  await expect(page.getByTestId("live-translation")).toContainText(/Englisch erkannt/, { timeout: 20_000 });
  await expect(page.getByTestId("translation-text")).not.toContainText('"');
});

/** Opens the editor (content step) with mocked AI quota and credit – independent of the real state.
 *  Nothing is submitted; release/quota are mocked for display only. */
async function openEditorWithQuota(page: Page) {
  await page.route("**/api/questions/eligibility", async (route) => {
    const res = await route.fetch();
    const json = await res.json();
    await route.fulfill({ response: res, json: { ...json, canCreate: true, credits: Math.max(1, json.credits ?? 0), reason: undefined } });
  });
  await page.route("**/api/me", async (route) => {
    const res = await route.fetch();
    const json = await res.json();
    json.ai = { used: 3, limit: 25, resetAt: new Date(Date.now() + 6 * 3600_000).toISOString() };
    await route.fulfill({ response: res, json });
  });
  await page.goto("/create");
  await page.getByTestId("cat-personal").click();
}

test("question editor applies the AI typo correction automatically without a new AI call", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  const corrected = "Wer von uns spielt Schlagzeug in einer Band?";
  let calls = 0;
  await page.route("**/api/questions/translate", (route) => {
    calls++;
    return route.fulfill({ json: { detectedLang: "de", targetLang: "en", translation: "Who of us plays drums in a band?", corrected, changed: true } });
  });
  await openEditorWithQuota(page);
  await expect(page.getByTestId("ai-quota")).toHaveText("KI: 3/25 heute");
  const input = page.getByTestId("question-input");
  await input.fill("Wer von uns spielt Schlagzeuk in einer Bnad?");
  await input.blur();
  await expect(input).toHaveValue(corrected);
  await expect(page.getByTestId("auto-corrected")).toBeVisible();
  await expect(page.getByTestId("translation-text")).toContainText("Who of us plays drums in a band?");
  await input.focus();
  await input.blur();
  await page.waitForTimeout(300);
  expect(calls).toBe(1); // corrected text counts as already translated
});

test("question editor shows a friendly hint when the daily AI limit is reached (no error toast, no retries)", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  let calls = 0;
  await page.route("**/api/questions/translate", (route) => {
    calls++;
    return route.fulfill({ status: 429, json: { error: "ai_quota", limit: 25, resetAt: new Date(Date.now() + 6 * 3600_000).toISOString() } });
  });
  await openEditorWithQuota(page);
  const input = page.getByTestId("question-input");
  await input.fill("Wer von uns spielt Schlagzeug in einer Band?");
  await input.blur();
  await expect(page.getByTestId("ai-quota-hint")).toContainText("Tageslimit für KI erreicht (25/Tag)");
  await expect(page.getByTestId("ai-quota-hint")).toContainText("spätestens morgen");
  await expect(page.locator(".MuiSnackbar-root")).toHaveCount(0);
  await input.fill("Wer von uns spielt Gitarre in einer Band?");
  await input.blur();
  await page.waitForTimeout(300);
  expect(calls).toBe(1); // no further AI requests until resetAt
  await expect(page.getByTestId("wizard-next")).toBeEnabled(); // saving remains possible
});

test("translate endpoint rejects over-long input", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  const res = await page.request.post("/api/questions/translate", { data: { text: "x".repeat(301) } });
  expect(res.status()).toBe(400);
});

test("own question preview shuffles answers and shows sample names for random slots", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  const el = await (await page.request.get("/api/questions/eligibility")).json();
  test.skip(!el.canCreate, "kein Credit für den Editor verfügbar");
  await page.goto("/create");
  await page.getByTestId("cat-personal").click();
  await page.getByTestId("question-input").fill("Wer von uns hat einen Pilotenschein?");
  await page.getByTestId("wizard-next").click(); // answers (3× random)
  await page.getByTestId("wizard-next").click(); // preview
  await expect(page.getByTestId("preview-options").locator("> *")).toHaveCount(4);
  await expect(page.getByTestId("preview-random")).toHaveCount(3);
  await expect(page.getByTestId("preview-random").first()).not.toContainText(/zufällig|random/i);
  const positions = new Set<number>();
  for (let i = 0; i < 8; i++) {
    const kids = page.getByTestId("preview-options").locator("> *");
    for (let j = 0; j < 4; j++) {
      if ((await kids.nth(j).getAttribute("data-testid")) === "preview-correct") positions.add(j);
    }
    await page.getByTestId("preview-reroll").click();
    await page.waitForTimeout(150);
  }
  expect(positions.size).toBeGreaterThan(1); // correct answer not always in the same position
});

test("single-account players see no tenant switcher; play view hides bottom navigation", async ({ page }) => {
  await devLogin(page, "Jonas");
  await expect(page.getByTestId("tenant-switcher")).toHaveCount(0);
  await expect(page.getByTestId("nav-game")).toBeVisible();
  await page.goto("/play");
  await expect(page.getByTestId("question-text")).toBeVisible();
  await expect(page.getByTestId("nav-game")).toHaveCount(0);
  for (let i = 0; i < 4; i++) await expect(page.getByTestId(`option-${i}`)).toBeInViewport();
  await page.getByTestId("play-close").click();
  await expect(page).toHaveURL(/\/$/);
});

async function swipe(page: Page, dx: number, dy = 0) {
  await page.evaluate(([dx, dy]) => {
    if (dy) window.scrollTo(0, document.documentElement.scrollHeight); // "up" only counts at the bottom of the page
    const x0 = window.innerWidth / 2 - dx / 2, y0 = 500 - dy / 2;
    const mk = (x: number, y: number) => new Touch({ identifier: 1, target: document.body, clientX: x, clientY: y });
    document.body.dispatchEvent(new TouchEvent("touchstart", { touches: [mk(x0, y0)], changedTouches: [mk(x0, y0)], bubbles: true }));
    document.body.dispatchEvent(new TouchEvent("touchend", { touches: [], changedTouches: [mk(x0 + dx, y0 + dy)], bubbles: true }));
  }, [dx, dy]);
}

test("mobile swipe: left = skip / next question, right = back to home", async ({ page }) => {
  await devLogin(page, "Admin");
  await page.goto("/play");
  await expect(page.getByTestId("question-text")).toBeVisible();
  await swipe(page, -200); // open question: skip
  await expect(page.getByTestId("result")).toContainText(/Übersprungen|Skipped/);
  await page.getByTestId("next").click();
  await expect(page.getByTestId("question-text")).toBeVisible();
  await page.getByTestId("option-0").click();
  await expect(page.getByTestId("result")).toBeVisible();
  await page.keyboard.press("Escape"); // close a level-up/reward dialog if any
  await expect(page.locator(".MuiDialog-root")).toHaveCount(0);
  await swipe(page, -200);
  await expect(page.getByTestId("result")).toHaveCount(0);
  await expect(page.getByTestId("question-text")).toBeVisible();
  await swipe(page, 200);
  await expect(page).toHaveURL(/\/$/);
  await expect(page.getByTestId("play-button")).toBeVisible();
});

test("swipe up on a revealed person offers mail/Teams chat; public profile: right = message, left = home", async ({ page }) => {
  await devLogin(page, "Admin");
  // Game: keep answering until a person is revealed (business card)
  await page.goto("/play");
  let revealed = false;
  for (let i = 0; i < 6 && !revealed; i++) {
    await expect(page.getByTestId("question-text")).toBeVisible();
    await page.getByTestId("option-0").click();
    await expect(page.getByTestId("result")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.locator(".MuiDialog-root")).toHaveCount(0);
    revealed = (await page.getByTestId("business-card").count()) > 0;
    if (!revealed) await page.getByTestId("next").click();
  }
  if (revealed) {
    await swipe(page, 0, -200);
    await expect(page.getByTestId("message-dialog")).toContainText(/nicht Tinder/);
    await expect(page.getByTestId("message-mail")).toHaveAttribute("href", /^mailto:.+@/);
    await expect(page.getByTestId("message-chat")).toHaveAttribute("href", /teams\.microsoft\.com\/l\/chat\/0\/0\?users=/);
    await expect(page.getByTestId("message-home")).toHaveAttribute("href", "/");
    await page.keyboard.press("Escape");
  }

  // Public profile of a colleague
  const me = (await (await page.request.get("/api/me")).json()).user.id;
  const rows = (await (await page.request.get("/api/leaderboard?period=all")).json()).rows as { userId: string }[];
  const other = rows.find((r) => r.userId !== me)!;
  await page.goto(`/people/${other.userId}`);
  await expect(page.getByTestId("public-profile")).toBeVisible();
  await swipe(page, 200);
  await expect(page.getByTestId("message-dialog")).toBeVisible();
  await expect(page.getByTestId("message-mail")).toHaveAttribute("href", /^mailto:.+@/);
  await page.keyboard.press("Escape");
  await expect(page.locator(".MuiDialog-root")).toHaveCount(0);
  await swipe(page, -200);
  await expect(page).toHaveURL(/\/$/);
});

test("back from a profile opened during play shows 'Ready? Go!'; entering via play button does not", async ({ page }) => {
  await devLogin(page, "Admin");
  await page.getByTestId("play-button").click(); // entering via "Play now" → straight to a question
  await expect(page.getByTestId("question-text")).toBeVisible();
  await expect(page.getByTestId("play-ready")).toHaveCount(0);
  let profile = false;
  for (let i = 0; i < 8 && !profile; i++) {
    await expect(page.getByTestId("question-text")).toBeVisible();
    await page.getByTestId("option-0").click();
    await expect(page.getByTestId("result")).toBeVisible();
    // level-up/reward popups ignore Escape for the first 0.9 s (anti-mis-tap lock) → retry
    await expect(async () => {
      await page.keyboard.press("Escape");
      await expect(page.locator(".MuiDialog-root")).toHaveCount(0, { timeout: 500 });
    }).toPass({ timeout: 5_000 });
    profile = (await page.getByTestId("card-profile-link").count()) > 0;
    if (!profile) await page.getByTestId("next").click();
  }
  test.skip(!profile, "keine Visitenkarte mit Profil-Link aufgelöst");
  await page.getByTestId("card-profile-link").click();
  await expect(page).toHaveURL(/\/people\//);
  await page.goBack();
  await expect(page.getByTestId("play-ready")).toBeVisible();
  await expect(page.getByTestId("question-text")).toHaveCount(0); // timer only starts with "Go!"
  await page.getByTestId("play-go").click();
  await expect(page.getByTestId("question-text")).toBeVisible();
});

test("question of the day: result button leads back home", async ({ page }) => {
  await devLogin(page, "Lea");
  const st = await (await page.request.get("/api/game/qotd")).json();
  test.skip(!st || st.played || st.available === false, "Frage des Tages heute schon gespielt oder nicht verfügbar");
  await page.goto("/play?qotd=1");
  await expect(page.getByTestId("question-text")).toBeVisible();
  await page.getByTestId("option-0").click();
  await expect(page.getByTestId("result")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByTestId("next")).toHaveText(/Zurück zur Startseite|Back to home/);
  await page.getByTestId("next").click();
  await expect(page).toHaveURL(/\/$/);
});

test("leaderboard periods switch by swiping", async ({ page }) => {
  await devLogin(page, "Admin");
  await page.goto("/leaderboard");
  const selected = page.getByTestId("leaderboard-periods").locator('[role="tab"][aria-selected="true"]');
  await expect(selected).toHaveText(/Woche|week/i);
  await swipe(page, -200); // left → next period
  await expect(selected).toHaveText(/Monat|month/i);
  await swipe(page, -200);
  await expect(selected).toHaveText(/Gesamt|all/i);
  await swipe(page, -200); // at the end it stays on the last one
  await expect(selected).toHaveText(/Gesamt|all/i);
  await swipe(page, 200); // right → back
  await expect(selected).toHaveText(/Monat|month/i);
});

test("answer survives a lost response: retry gets 409 and shows the stored result; images use handles", async ({ page }) => {
  await devLogin(page, "Admin");
  const shown: string[] = [];
  page.on("request", (r) => { if (r.url().includes("/api/game/shown")) shown.push(r.postData() ?? ""); });
  let calls = 0;
  let sent: { clientElapsedMs?: number } = {};
  await page.route("**/api/game/answer", async (route) => {
    calls++;
    if (calls === 1) { // answer reaches the server, but the response gets "lost" (502 from the proxy)
      sent = JSON.parse(route.request().postData() ?? "{}");
      await route.fetch();
      return route.fulfill({ status: 502, body: "Bad Gateway" });
    }
    return route.continue();
  });
  await page.goto("/play");
  await expect(page.getByTestId("question-text")).toBeVisible();
  // question images are instance handles, not photo keys
  for (const src of await page.locator('img[src^="/api/media/"]').evaluateAll((els) => els.map((e) => e.getAttribute("src") ?? ""))) {
    expect(src).toMatch(/^\/api\/media\/q\/[0-9a-f-]{36}\/\d$/);
  }
  await expect.poll(() => shown.length).toBeGreaterThan(0); // display confirmed
  await page.getByTestId("option-0").click();
  await expect(page.getByTestId("result")).toBeVisible({ timeout: 15_000 });
  expect(calls).toBeGreaterThanOrEqual(2);
  expect(typeof sent.clientElapsedMs).toBe("number");
});

test("result sheet names the correct answer when no card shows it (text, image); skipping reveals nothing", async ({ page }) => {
  await devLogin(page, "Admin");
  const me = await (await page.request.get("/api/me")).json();
  let options: { de: string; en: string; image?: string }[] = [];
  await page.route("**/api/game/next", (r) => r.fulfill({ json: {
    id: crypto.randomUUID(), kind: "personalized", category: "company", textDe: "Firmenfrage?", textEn: "Company question?", options,
    photoOnly: options.some((o) => o.image), difficulty: 2, isQotd: false, expiresAt: new Date(Date.now() + 3_600_000).toISOString(),
    issuedAt: new Date().toISOString(), remainingMs: 60_000 } }));
  await page.route("**/api/game/shown", (r) => r.fulfill({ json: { set: true } }));
  const res = (o: object) => ({ correct: false, skipped: false, correctIndex: 2, chosenIndex: 0, points: 0, basePoints: 0, dailyBonus: 0, answeredToday: 1,
    qotdBonus: 0, combo: 0, streakDays: 1, level: me.level, levelUp: false, creditEarned: false, credits: 0, creditProgress: 0, correctTotal: 0,
    ownQuestions: 0, createBlocked: false, totalPoints: 0, ...o });
  await page.route("**/api/game/answer", (r) => r.fulfill({ json: res({}) }));
  await page.route("**/api/game/skip", (r) => r.fulfill({ json: res({ skipped: true, chosenIndex: null }) }));
  options = ["Alpha", "Beta", "Gamma", "Delta"].map((x) => ({ de: x, en: x }));
  await page.goto("/play");
  await page.getByTestId("option-0").click();
  await expect(page.getByTestId("reveal-correct-answer")).toContainText("Gamma");
  await page.goto("/play");
  await page.getByTestId("skip").click();
  await expect(page.getByTestId("result")).toContainText(/Übersprungen|Skipped/);
  await expect(page.getByTestId("reveal-correct-answer")).toHaveCount(0); // skipping never reveals the answer
  // image answers without caption: the correct image itself
  options = [0, 1, 2, 3].map(() => ({ de: "", en: "", image: `t/answer-${Math.random()}.jpg` }));
  await page.goto("/play");
  await page.getByTestId("option-0").click();
  await expect(page.getByTestId("reveal-correct-image")).toBeVisible();
});

test("next question: 429 too_fast is retried transparently", async ({ page }) => {
  await devLogin(page, "Admin");
  let calls = 0;
  await page.route("**/api/game/next", async (route) => {
    calls++;
    if (calls === 1) return route.fulfill({ status: 429, json: { error: "too_fast", retryAfterMs: 300 } });
    return route.continue();
  });
  await page.goto("/play");
  await expect(page.getByTestId("question-text")).toBeVisible();
  expect(calls).toBeGreaterThanOrEqual(2);
});
