import { expect, test, type Page } from "@playwright/test";

// Own questions that duplicate an automatic question type (backend game/autooverlap.go): the editor checks the text
// when leaving the question step and shows the structured notice. The preflight is mocked so the UI path doesn't
// depend on the demo data.

async function devLogin(page: Page, search: string) {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill(search);
  await page.getByTestId("dev-user").filter({ hasText: search }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
}

async function openEditor(page: Page) {
  await page.route("**/api/questions/eligibility", async (route) => {
    const res = await route.fetch();
    const json = await res.json();
    await route.fulfill({ response: res, json: { ...json, canCreate: true, credits: Math.max(1, json.credits ?? 0), reason: undefined } });
  });
  await page.route("**/api/questions/translate", (route) => route.fulfill({ status: 503, json: { error: "ai_disabled" } }));
  await page.goto("/create");
  await page.getByTestId("cat-personal").click();
}

const overlap = (hard: boolean) => ({
  hard, reason: hard ? "exists" : "uncertain", topic: "department", template: "name_department", source: "org_chart",
  exampleDe: "In welcher Abteilung arbeitet Sam Admin?", exampleEn: "Which department does Sam Admin work in?",
  suggestionsDe: ["Wer hat in seiner Abteilung ein ganz besonderes Ritual eingeführt?"],
  suggestionsEn: ["Who introduced a special ritual in their department?"],
});

test("a question that is already asked automatically is refused with an example and suggestions", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  let checks = 0;
  await page.route("**/api/questions/overlap", (route) => {
    checks++;
    const text = (route.request().postDataJSON() as { text: string }).text;
    return route.fulfill({ json: { overlap: text.includes("Abteilung arbeitet") ? overlap(true) : null } });
  });
  await openEditor(page);
  const input = page.getByTestId("question-input");
  await input.fill("In welcher Abteilung arbeitet Sam Admin?");
  await page.getByTestId("wizard-next").click();
  const notice = page.getByTestId("auto-overlap");
  await expect(notice).toBeVisible();
  await expect(notice).toHaveAttribute("data-hard", "true");
  await expect(notice).toContainText("Nach genau solchen Daten wird bereits automatisch gefragt");
  await expect(page.getByTestId("auto-overlap-example")).toContainText("„In welcher Abteilung arbeitet Sam Admin?“");
  await expect(notice).toContainText("Organigramm");
  await expect(page.getByTestId("auto-overlap-confirm")).toHaveCount(0); // hard: no way around it
  await expect(page.getByTestId("wizard-next")).toBeDisabled();
  // taking over a suggestion replaces the text and clears the notice
  await page.getByTestId("auto-overlap-suggestion").first().getByRole("button").click();
  await expect(input).toHaveValue("Wer hat in seiner Abteilung ein ganz besonderes Ritual eingeführt?");
  await expect(notice).toHaveCount(0);
  await page.getByTestId("wizard-next").click();
  await expect(page.getByTestId("slot-0-random")).toBeVisible(); // answers step
  expect(checks).toBe(2);
});

test("an unsure overlap only warns and can be confirmed", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  await page.route("**/api/questions/overlap", (route) => route.fulfill({ json: { overlap: overlap(false) } }));
  await openEditor(page);
  await page.getByTestId("question-input").fill("Wer sitzt in der Abteilung am Fenster?");
  await page.getByTestId("wizard-next").click();
  await expect(page.getByTestId("auto-overlap")).toHaveAttribute("data-hard", "false");
  await expect(page.getByTestId("auto-overlap")).toContainText("Zum Beispiel:");
  await page.getByTestId("auto-overlap-confirm").click();
  await expect(page.getByTestId("slot-0-random")).toBeVisible();
});

// ---- Suggestions, mandatory rejection reasons, what the suggester sees ----

const suggestion = {
  id: "q-sug-1", creatorId: "00000000-0000-0000-0000-000000000000", category: "company", target: "freetext", sourceLang: "de",
  textDe: "Wie alt ist Stefan Hartmann?", textEn: null, options: [], status: "review", statusReason: "company_suggestion",
  plays: 0, correct: 0, skips: 0, rankScore: 0, lastShownAt: null, activatedAt: null, createdAt: new Date().toISOString(),
  accuracy: 0, skipRate: 0, suggestedBy: { id: "u-sina", name: "Sina Hartmann" }, suggestionStatus: "pending",
  autoOverlap: { ...overlap(true), topic: "age", template: "fam_age", source: "family_tree", exampleDe: "Wie alt ist Stefan Hartmann?" },
};

test("moderators see the overlap of a suggestion and can only reject it with a reason", async ({ page }) => {
  await devLogin(page, "Admin");
  await page.route(/\/api\/admin\/questions\?/, (r) => r.fulfill({ json: { questions: [suggestion], total: 1 } }));
  const posted: unknown[] = [];
  const statuses: unknown[] = [];
  await page.route("**/api/admin/questions/q-sug-1/messages*", (r) => {
    if (r.request().method() === "POST") { posted.push(r.request().postDataJSON()); return r.fulfill({ json: { message: {} } }); }
    return r.fulfill({ json: { messages: [] } });
  });
  await page.route("**/api/admin/questions/q-sug-1/status*", (r) => { statuses.push(r.request().postDataJSON()); return r.fulfill({ json: { ok: true } }); });
  await page.goto("/admin/moderation");
  const card = page.getByTestId("admin-question-card").filter({ hasText: "Wie alt ist Stefan Hartmann?" });
  await expect(card.getByTestId("admin-auto-overlap")).toContainText("Automatische Frage: „Wie alt ist Stefan Hartmann?“ – Daten aus dem Stammbaum.");
  await card.getByTestId("question-reject").click();
  await expect(page.getByTestId("question-mod-submit")).toBeDisabled(); // no rejection without a reason
  await page.getByTestId("question-mod-input").fill("Das Alter fragt TeamGuess schon automatisch.");
  await page.getByTestId("question-mod-submit").click();
  await expect.poll(() => posted).toEqual([{ body: "Das Alter fragt TeamGuess schon automatisch.", action: "reject" }]);
  expect(statuses).toEqual([]);
});

test("the suggestion editor checks the text and refuses a duplicate of an automatic question", async ({ page }) => {
  await devLogin(page, "Admin");
  await page.route("**/api/questions/overlap", (route) => {
    const b = route.request().postDataJSON() as { category: string };
    return route.fulfill({ json: { overlap: b.category === "company" ? overlap(true) : null } });
  });
  await page.route("**/api/questions/eligibility", async (route) => {
    const res = await route.fetch();
    await route.fulfill({ response: res, json: { ...(await res.json()), gateLocked: false } });
  });
  await page.goto("/create");
  await page.getByTestId("cat-company").click();
  await page.getByTestId("company-text").fill("In welcher Abteilung arbeitet Sam Admin?");
  await page.getByTestId("company-text").blur();
  const notice = page.getByTestId("auto-overlap");
  await expect(notice).toContainText("deshalb kann ich das nicht als Vorschlag akzeptieren");
  await expect(page.getByTestId("company-save")).toBeDisabled();
  await page.getByTestId("company-text").fill("Wann wurde unser erstes Büro eröffnet?");
  await expect(notice).toHaveCount(0);
});

test("the suggester sees the rejection reason on the home page, without edit/deactivate", async ({ page }) => {
  await devLogin(page, "Admin");
  await page.route(/\/api\/me(\?.*)?$/, async (r) => {
    const res = await r.fetch();
    return r.fulfill({ response: res, json: { ...(await res.json()), questionMessages: 1 } });
  });
  await page.route("**/api/me/question-messages", (r) => r.fulfill({ json: [{
    questionId: "q-sug-1", suggestion: true, question: { text: "Wie alt ist Stefan Hartmann?", status: "rejected" },
    messages: [{ id: "m1", authorRole: "staff", kind: "rejected", createdAt: new Date().toISOString(),
      body: "Danach wird schon automatisch gefragt (Daten aus dem Stammbaum): „Wie alt ist Stefan Hartmann?“." }],
  }] }));
  await page.goto("/");
  const card = page.getByTestId("question-message-card");
  await expect(card).toContainText("Nachricht zu deinem Fragen-Vorschlag");
  await expect(card).toContainText("Danach wird schon automatisch gefragt");
  await expect(card.getByTestId("question-message-edit")).toHaveCount(0);
  await expect(card.getByTestId("question-message-deactivate")).toHaveCount(0);
  await page.unrouteAll({ behavior: "ignoreErrors" });
});
