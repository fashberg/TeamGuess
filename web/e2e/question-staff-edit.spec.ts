import { expect, test, type Page } from "@playwright/test";

// Question moderation: "Bearbeiten" opens the player's own question editor (QuestionWizard in staff mode) – with the
// question photo, the picked persons' photos, the free-text answers and the translation by hand.
// API routes are mocked (contract-level test).

async function devLogin(page: Page, search: string) {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill(search);
  await page.getByTestId("dev-user").filter({ hasText: search }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
}

// 1×1 PNG: images and avatars render instead of falling back to initials
const PNG = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==", "base64");
const now = Date.now();
const base = {
  creatorId: "u-creator", creatorName: "Clara Creator", sourceLang: "de", status: "review", statusReason: null,
  plays: 0, correct: 0, skips: 0, rankScore: 0, lastShownAt: null, activatedAt: null, createdAt: new Date(now - 86_400_000).toISOString(),
  accuracy: 0, skipRate: 0,
};

test.afterEach(async ({ page }) => { await page.unrouteAll({ behavior: "ignoreErrors" }); });

async function mockModeration(page: Page, q: Record<string, unknown>, edit: Record<string, unknown>) {
  const puts: unknown[] = [];
  await page.route("**/api/media/**", (r) => r.fulfill({ body: PNG, contentType: "image/png" }));
  await page.route(/\/api\/admin\/questions\?/, (r) => r.fulfill({ json: { questions: [q], total: 1 } }));
  await page.route(`**/api/admin/questions/${q.id}/edit*`, (r) => r.fulfill({ json: edit }));
  await page.route(`**/api/admin/questions/${q.id}/messages*`, (r) => r.fulfill({ json: { messages: [] } }));
  await page.route(new RegExp(`/api/admin/questions/${q.id}(\\?.*)?$`), (r) => {
    if (r.request().method() === "PUT") { puts.push(r.request().postDataJSON()); return r.fulfill({ json: { ok: true } }); }
    return r.fulfill({ json: { question: q, optionLabels: [], moderation: [] } });
  });
  return puts;
}

test("moderation edit shows the question photo and the photos of the answers in the player's editor", async ({ page }) => {
  await devLogin(page, "Admin");
  const img = "t1/uploads/question-photo.jpg";
  const q = { ...base, id: "q-edit-1", category: "personal", target: "person", textDe: "Wer ist mit dem Fahrrad über die Alpen gefahren?",
    textEn: "Who crossed the Alps by bike?", image: img,
    options: [{ kind: "self" }, { kind: "user", ref: "u-bob" }, { kind: "random" }, { kind: "random" }] };
  const puts = await mockModeration(page, q, {
    question: q, image: img,
    options: [{ kind: "self" }, { kind: "user", ref: "u-bob", name: "Bob Bike", photo: "t1/photos/bob.jpg" }, { kind: "random" }, { kind: "random" }],
    creator: { id: "u-creator", name: "Clara Creator", photo: "t1/photos/clara.jpg", department: null },
  });
  await page.goto("/admin/moderation");
  const card = page.getByTestId("admin-question-card").filter({ hasText: "Alpen" });
  await card.getByTestId("question-edit").click();

  const dlg = page.getByTestId("question-edit-dialog");
  await expect(dlg.getByTestId("staff-edit-hint")).toBeVisible();
  // step 1 of the player's wizard: question text, translation by hand, the question photo with edit/remove
  await expect(dlg.getByTestId("question-input")).toHaveValue("Wer ist mit dem Fahrrad über die Alpen gefahren?");
  await expect(dlg.getByTestId("question-translation")).toHaveValue("Who crossed the Alps by bike?");
  await expect(dlg.locator(`img[src="/api/media/${img}"]`)).toBeVisible();
  await expect(dlg.getByTestId("image-edit")).toBeVisible();
  await dlg.getByTestId("question-translation").fill("Who has crossed the Alps by bike?");
  await page.screenshot({ path: "../e2e-results/staff-edit-step1.png" });

  // step 2: the creator as the correct answer and the picked person, both with their photos
  await dlg.getByTestId("wizard-next").click();
  const correct = dlg.getByTestId("correct-answer");
  await expect(correct).toContainText("Clara Creator");
  await expect(correct.locator("img")).toHaveAttribute("src", /clara\.jpg/);
  await expect(dlg.getByTestId("slot-0-person")).toHaveValue("Bob Bike");
  await expect(dlg.locator("img[src*='bob.jpg']")).toBeVisible();
  await page.screenshot({ path: "../e2e-results/staff-edit-step2.png" });

  // step 3: preview with the photo, then save → admin endpoint with both languages, the image and the wrong answers
  await dlg.getByTestId("wizard-next").click();
  await expect(dlg.getByTestId("preview-options")).toBeVisible();
  await expect(dlg.locator(`img[src="/api/media/${img}"]`)).toBeVisible();
  await dlg.getByTestId("wizard-submit").click();
  await expect.poll(() => puts).toEqual([{
    textDe: "Wer ist mit dem Fahrrad über die Alpen gefahren?", textEn: "Who has crossed the Alps by bike?", imageKey: img,
    distractors: [{ mode: "pick", ref: "u-bob" }, { mode: "random" }, { mode: "random" }],
  }]);
  await expect(dlg).toBeHidden();
});

test("moderation edit of a general question: free-text answers with translations, image removed, correct answer first", async ({ page }) => {
  await devLogin(page, "Admin");
  const img = "t1/uploads/flag.jpg";
  const options = [
    { kind: "text", de: "Kanada", en: "Canada" }, { kind: "text", de: "USA", en: "USA" },
    { kind: "text", de: "Mexiko", en: "Mexico" }, { kind: "text", de: "Kuba", en: "Cuba" },
  ];
  const q = { ...base, id: "q-edit-2", category: "general", target: "freetext", textDe: "Zu welchem Land gehört diese Flagge?",
    textEn: "Which country does this flag belong to?", image: img, options };
  const puts = await mockModeration(page, q, { question: q, image: img, options,
    creator: { id: "u-creator", name: "Clara Creator", photo: null, department: null } });
  await page.goto("/admin/moderation");
  await page.getByTestId("admin-question-card").filter({ hasText: "Flagge" }).getByTestId("question-edit").click();
  const dlg = page.getByTestId("question-edit-dialog");
  await expect(dlg.locator(`img[src="/api/media/${img}"]`)).toBeVisible();
  await dlg.getByRole("button", { name: /Entfernen|Remove/ }).click();
  await dlg.getByTestId("wizard-next").click();

  await expect(dlg.getByTestId("answer-0")).toHaveValue("Kanada");
  await expect(dlg.getByTestId("answer-translation-2")).toHaveValue("Mexico");
  await dlg.getByTestId("answer-translation-3").fill("Cuba (island)");
  await dlg.getByRole("radio").nth(2).check(); // the staff fix the correct answer: Mexiko
  await dlg.getByTestId("wizard-next").click();
  await dlg.getByTestId("wizard-submit").click();
  await expect.poll(() => puts).toEqual([{
    textDe: "Zu welchem Land gehört diese Flagge?", textEn: "Which country does this flag belong to?", imageKey: null,
    answers: [{ de: "Mexiko", en: "Mexico" }, { de: "Kanada", en: "Canada" }, { de: "USA", en: "USA" }, { de: "Kuba", en: "Cuba (island)" }],
  }]);
});
