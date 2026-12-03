import { expect, test, type Page } from "@playwright/test";

// 1×1 PNG for all mocked media (question and answer photos)
const PNG = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==", "base64");

async function devLogin(page: Page, search: string) {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill(search);
  await page.getByTestId("dev-user").filter({ hasText: search }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
}

/** Mocks a photo question ("Who is this?") with four photo answers; returns the number of submitted answers. */
async function mockPhotoQuestion(page: Page) {
  const me = await (await page.request.get("/api/me")).json();
  const answers: unknown[] = [];
  await page.route("**/api/media/**", (r) => r.fulfill({ contentType: "image/png", body: PNG }));
  await page.route("**/api/game/next", (r) => r.fulfill({ json: {
    id: crypto.randomUUID(), kind: "auto", category: "personal", template: "photo_who", textDe: "Wer ist das?", textEn: "Who is this?",
    image: "q/00000000-0000-0000-0000-000000000000/0",
    options: [0, 1, 2, 3].map((i) => ({ de: "", en: "", image: `q/00000000-0000-0000-0000-000000000000/${i + 1}` })),
    photoOnly: true, difficulty: 2, isQotd: false, expiresAt: new Date(Date.now() + 3_600_000).toISOString(),
    issuedAt: new Date().toISOString(), remainingMs: 60_000 } }));
  await page.route("**/api/game/shown", (r) => r.fulfill({ json: { set: true } }));
  await page.route("**/api/game/answer", (r) => {
    answers.push(JSON.parse(r.request().postData() ?? "{}"));
    return r.fulfill({ json: { correct: true, skipped: false, correctIndex: 1, chosenIndex: 1, points: 10, basePoints: 10, dailyBonus: 0, answeredToday: 1,
      qotdBonus: 0, combo: 1, streakDays: 1, level: me.level, levelUp: false, creditEarned: false, credits: 0, creditProgress: 0, correctTotal: 1,
      ownQuestions: 0, createBlocked: false, totalPoints: 10 } });
  });
  return answers;
}

async function longPress(page: Page, testId: string, hold: (p: Page) => Promise<void>) {
  const box = (await page.getByTestId(testId).boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await hold(page);
  await page.mouse.up();
}

test("question photo: tap enlarges, tap closes, Enter/Escape work; answering still possible", async ({ page }) => {
  await devLogin(page, "Admin");
  const answers = await mockPhotoQuestion(page);
  await page.goto("/play");
  await expect(page.getByTestId("question-image")).toBeVisible();
  await page.getByTestId("question-image").click();
  await expect(page.getByTestId("question-image-zoomed")).toBeVisible();
  await expect(page.getByTestId("question-image-zoomed")).toHaveAttribute("aria-modal", "true");
  await page.getByTestId("question-image-zoomed").click({ position: { x: 10, y: 10 } });
  await expect(page.getByTestId("question-image-zoomed")).toHaveCount(0);
  // keyboard: Enter opens, Escape closes; number keys don't answer while the photo is open
  await page.getByTestId("question-image").focus();
  await page.keyboard.press("Enter");
  await expect(page.getByTestId("question-image-zoomed")).toBeVisible();
  await page.keyboard.press("1");
  await page.keyboard.press("Escape");
  await expect(page.getByTestId("question-image-zoomed")).toHaveCount(0);
  expect(answers).toHaveLength(0);
  await page.getByTestId("option-1").click();
  await expect(page.getByTestId("result")).toBeVisible();
  expect(answers).toHaveLength(1);
});

test("photo answers: long press peeks while held without answering, short tap answers", async ({ page }) => {
  await devLogin(page, "Admin");
  const answers = await mockPhotoQuestion(page);
  await page.goto("/play");
  await expect(page.getByTestId("option-2")).toBeVisible();
  await longPress(page, "option-2", async (p) => {
    await expect(p.getByTestId("option-peek")).toBeVisible();
    await p.waitForTimeout(300);
    await expect(p.getByTestId("option-peek")).toBeVisible(); // stays open while held
  });
  await expect(page.getByTestId("option-peek")).toHaveCount(0);
  await page.waitForTimeout(300);
  expect(answers).toHaveLength(0);
  await expect(page.getByTestId("result")).toHaveCount(0);
  // short tap: no peek, answers
  await page.getByTestId("option-1").click();
  await expect(page.getByTestId("result")).toBeVisible();
  expect(answers).toHaveLength(1);
  expect((answers[0] as { choice: number }).choice).toBe(1);
});

test("profile photos: long press peeks while held, release closes", async ({ page }) => {
  await devLogin(page, "Admin");
  await page.route("**/api/media/**", (r) => r.fulfill({ contentType: "image/png", body: PNG }));
  await page.route("**/api/me", async (route) => { // own profile with a photo, independent of the seed
    const res = await route.fetch();
    const json = await res.json();
    json.user.photo = "p/test.png";
    await route.fulfill({ response: res, json });
  });
  await page.goto("/profile");
  await expect(page.getByTestId("avatar-zoom").first()).toBeVisible();
  await longPress(page, "avatar-zoom", async (p) => { await expect(p.getByTestId("avatar-peek")).toBeVisible(); });
  await expect(page.getByTestId("avatar-peek")).toHaveCount(0);
  await expect(page.getByTestId("avatar-zoomed")).toHaveCount(0); // long press doesn't open the sticky view
  // a short click still opens the sticky view (zoom), another click closes it
  await page.getByTestId("avatar-zoom").first().click();
  await expect(page.getByTestId("avatar-zoomed")).toBeVisible();
  await page.getByTestId("avatar-zoomed").click();
  await expect(page.getByTestId("avatar-zoomed")).toHaveCount(0);
});
