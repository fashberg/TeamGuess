import { expect, test } from "@playwright/test";

// "Who is X's manager?": after a wrong answer the card shows X (the person asked about) with the manager as the
// highlighted answer; the wrongly chosen person is explained in the box above.
test("manager question reveal shows the subject with the manager as highlighted answer", async ({ page }) => {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill("Admin");
  await page.getByTestId("dev-user").filter({ hasText: "Admin" }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
  const me = await (await page.request.get("/api/me")).json();
  const names = ["Anna Becker", "Bernd Krause", "Clara Vogt", "Dieter Lang"];
  await page.route("**/api/game/next", (r) => r.fulfill({ json: {
    id: crypto.randomUUID(), kind: "auto", category: "personal", template: "manager_of", textDe: "Wer ist die Führungskraft von Xaver Huber?",
    textEn: "Who is Xaver Huber's manager?", options: names.map((n) => ({ de: n, en: n })), difficulty: 3, isQotd: false,
    expiresAt: new Date(Date.now() + 3_600_000).toISOString(), issuedAt: new Date().toISOString(), remainingMs: 60_000 } }));
  await page.route("**/api/game/shown", (r) => r.fulfill({ json: { set: true } }));
  await page.route("**/api/game/answer", (r) => r.fulfill({ json: { correct: false, skipped: false, correctIndex: 1, chosenIndex: 0, points: 0,
    basePoints: 0, dailyBonus: 0, answeredToday: 1, qotdBonus: 0, combo: 0, streakDays: 1, level: me.level, levelUp: false, creditEarned: false,
    credits: 0, creditProgress: 0, correctTotal: 0, ownQuestions: 0, createBlocked: false, totalPoints: 0,
    chosen: { name: "Anna Becker", reports: ["Eva Roth", "Felix Moll"], reportsCount: 2 },
    reveal: { userId: "00000000-0000-0000-0000-000000000001", name: "Xaver Huber", department: "Vertrieb", title: "Key Account Manager",
      manager: "Bernd Krause", managerId: "00000000-0000-0000-0000-000000000002", highlight: "manager" } } }));
  await page.goto("/play");
  await page.getByTestId("option-0").click();
  await expect(page.getByTestId("business-card")).toContainText("Xaver Huber");
  const hl = page.getByTestId("reveal-highlight");
  await expect(hl).toHaveAttribute("data-highlight", "manager");
  await expect(hl).toContainText("Bernd Krause");
  await expect(page.getByTestId("reveal-team")).toContainText("Vertrieb");
  await expect(page.getByTestId("reveal-manager-link")).toHaveAttribute("href", "/people/00000000-0000-0000-0000-000000000002");
  await expect(page.getByTestId("reveal-chosen")).toContainText("Anna Becker");
  if (process.env.OUT) await page.screenshot({ path: process.env.OUT });
});
