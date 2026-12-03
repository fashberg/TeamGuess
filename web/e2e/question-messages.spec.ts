import { expect, test, type Page } from "@playwright/test";

// Moderation messages on personal questions: staff approve/reject/comment with a message to the creator, the
// creator sees it at the very top of the home page and replies, edits, deactivates or marks it read.
// API routes are mocked (contract-level test).

async function devLogin(page: Page, search: string) {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill(search);
  await page.getByTestId("dev-user").filter({ hasText: search }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
}

const now = Date.now();
// mocked /api/me refetches may still be in flight when a test ends
test.afterEach(async ({ page }) => { await page.unrouteAll({ behavior: "ignoreErrors" }); });
const staffMsg = { id: "m1", authorRole: "staff", body: "Bitte formuliere die Frage etwas eindeutiger.", kind: "rejected", createdAt: new Date(now - 60_000).toISOString() };
const question = {
  id: "q-msg-1", creatorId: "u-creator", creatorName: "Clara Creator", category: "personal", target: "person", sourceLang: "de",
  textDe: "Welches Instrument spiele ich?", textEn: "Which instrument do I play?", options: [], status: "review", statusReason: null,
  plays: 0, correct: 0, skips: 0, rankScore: 0, lastShownAt: null, activatedAt: null, createdAt: new Date(now - 86_400_000).toISOString(),
  accuracy: 0, skipRate: 0, thread: { messages: 2, unreadFromPlayer: 1, state: "edited" },
};

test("staff rejects only with a reason for the creator; plain approve without text uses the status endpoint", async ({ page }) => {
  await devLogin(page, "Admin");
  await page.route(/\/api\/admin\/questions\?/, (r) => r.fulfill({ json: { questions: [question], total: 1 } }));
  const posted: unknown[] = [];
  const statuses: unknown[] = [];
  await page.route("**/api/admin/questions/q-msg-1/messages*", (r) => {
    if (r.request().method() === "POST") { posted.push(r.request().postDataJSON()); return r.fulfill({ json: { message: { ...staffMsg, id: "m9" } } }); }
    return r.fulfill({ json: { messages: [staffMsg, { id: "m2", authorRole: "player", body: "Ist es so besser?", kind: "edited", createdAt: new Date(now).toISOString() }] } });
  });
  await page.route("**/api/admin/questions/q-msg-1/status*", (r) => { statuses.push(r.request().postDataJSON()); return r.fulfill({ json: { ok: true } }); });
  await page.goto("/admin/moderation");
  const card = page.getByTestId("admin-question-card").filter({ hasText: "Welches Instrument spiele ich?" });
  await expect(card).toBeVisible();
  // thread with the creator's reply is shown on the card
  await expect(card.getByTestId("question-thread").getByTestId("report-thread-message")).toHaveCount(2);
  await expect(card.getByTestId("report-outcome-edited")).toBeVisible();

  await card.getByTestId("question-reject").click();
  await expect(page.getByLabel(/Grund der Ablehnung|Reason for the rejection/)).toBeVisible();
  await expect(page.getByTestId("question-mod-submit")).toBeDisabled(); // every rejection needs a reason
  await page.getByTestId("question-mod-input").fill("Zu ungenau formuliert.");
  await page.getByTestId("question-mod-submit").click();
  await expect.poll(() => posted).toEqual([{ body: "Zu ungenau formuliert.", action: "reject" }]);
  expect(statuses).toEqual([]);

  // approve without text → status endpoint, no message
  await card.getByTestId("question-approve").click();
  await page.getByTestId("question-mod-submit").click();
  await expect.poll(() => statuses).toEqual([expect.objectContaining({ status: "active" })]);
  expect(posted).toHaveLength(1);

  // plain message: send needs text
  await card.getByTestId("question-message").click();
  await expect(page.getByTestId("question-mod-submit")).toBeDisabled();
  await page.getByTestId("question-mod-input").fill("Danke!");
  await page.getByTestId("question-mod-submit").click();
  await expect.poll(() => posted).toHaveLength(2);
  expect(posted[1]).toEqual({ body: "Danke!", action: "comment" });
});

async function mockCreator(page: Page) {
  let open = true;
  const replies: unknown[] = [];
  const reads: string[] = [];
  await page.route(/\/api\/me(\?.*)?$/, async (r) => {
    const res = await r.fetch();
    const me = await res.json();
    return r.fulfill({ response: res, json: { ...me, questionMessages: open ? 1 : 0 } });
  });
  await page.route("**/api/me/question-messages", (r) => r.fulfill({ json: open ? [{
    questionId: "q-msg-1", question: { text: "Welches Instrument spiele ich?", status: "rejected" }, messages: [staffMsg],
  }] : [] }));
  await page.route("**/api/me/question-messages/q-msg-1", (r) => { replies.push(r.request().postDataJSON()); open = false; return r.fulfill({ json: { ok: true } }); });
  await page.route("**/api/me/question-messages/q-msg-1/read", (r) => { reads.push(r.request().method()); open = false; return r.fulfill({ json: { ok: true } }); });
  return { replies, reads };
}

test("creator sees the moderation message at the very top of home and answers", async ({ page }) => {
  await devLogin(page, "Admin");
  let m = await mockCreator(page);
  await page.goto("/");
  const card = page.getByTestId("question-message-card");
  await expect(card).toBeVisible();
  await expect(card.getByTestId("question-message-question")).toHaveText("Welches Instrument spiele ich?");
  await expect(card).toContainText(staffMsg.body);
  await expect(card).toContainText(/Abgelehnt|Rejected/);
  expect((await card.boundingBox())!.y).toBeLessThan((await page.getByTestId("hero").boundingBox())!.y);
  await expect(card.getByTestId("question-message-edit")).toHaveAttribute("href", "/create?edit=q-msg-1");
  // rejected question: nothing left to deactivate
  await expect(card.getByTestId("question-message-deactivate")).toHaveCount(0);

  await expect(card.getByTestId("question-message-send")).toBeDisabled();
  await card.getByTestId("question-message-input").fill("Ich überarbeite sie.");
  await card.getByTestId("question-message-send").click();
  await expect(card).toBeHidden();
  expect(m.replies).toEqual([{ body: "Ich überarbeite sie." }]);

  // × marks read
  await page.unrouteAll({ behavior: "ignoreErrors" });
  m = await mockCreator(page);
  await page.reload();
  await page.getByTestId("question-message-dismiss").click();
  await expect(page.getByTestId("question-message-card")).toBeHidden();
  expect(m.reads).toEqual(["POST"]);
  expect(m.replies).toEqual([]);
});

test("creator deactivates an active question after confirming", async ({ page }) => {
  await devLogin(page, "Admin");
  const replies: unknown[] = [];
  let open = true;
  await page.route(/\/api\/me(\?.*)?$/, async (r) => {
    const res = await r.fetch();
    return r.fulfill({ response: res, json: { ...(await res.json()), questionMessages: open ? 1 : 0 } });
  });
  await page.route("**/api/me/question-messages", (r) => r.fulfill({ json: open ? [{
    questionId: "q-msg-2", question: { text: "Wo habe ich studiert?", status: "active" },
    messages: [{ ...staffMsg, kind: "approved", body: "Schöne Frage!" }],
  }] : [] }));
  await page.route("**/api/me/question-messages/q-msg-2", (r) => { replies.push(r.request().postDataJSON()); open = false; return r.fulfill({ json: { ok: true } }); });
  await page.goto("/");
  const card = page.getByTestId("question-message-card");
  await expect(card.getByTestId("report-outcome-approved")).toBeVisible();
  await card.getByTestId("question-message-deactivate").click();
  await page.getByTestId("question-message-deactivate-confirm").click();
  await expect(card).toBeHidden();
  expect(replies).toEqual([{ action: "deactivate" }]);
});

test("real API: staff message reaches the creator, who writes back", async ({ page, browser }) => {
  test.setTimeout(120_000);
  await devLogin(page, "Admin");
  await page.request.put("/api/me/admin-mode", { data: { on: true } });
  type Q = { id: string; category: string; creatorName?: string; textDe: string | null; textEn: string | null; status: string };
  const res = await page.request.get("/api/admin/questions?status=active&q=&offset=0&limit=25");
  const qs = res.ok() ? ((await res.json()) as { questions: Q[] }).questions : [];
  const q = qs.find((x) => x.category !== "company" && x.creatorName && x.creatorName !== "Sam Admin");
  test.skip(!q, "no active personal question with a creator in the local DB");
  const staffText = `E2E moderation note ${Date.now()}`;
  const replyText = `E2E creator reply ${Date.now()}`;
  const post = await page.request.post(`/api/admin/questions/${q!.id}/messages`, { data: { body: staffText, action: "comment" } });
  expect(post.status()).toBe(200);

  const ctx = await browser.newContext();
  const creator = await ctx.newPage();
  await devLogin(creator, q!.creatorName!);
  const card = creator.getByTestId("question-message-card").filter({ hasText: staffText });
  await expect(card).toBeVisible();
  await card.getByTestId("question-message-input").fill(replyText);
  await card.getByTestId("question-message-send").click();
  await expect(card).toBeHidden();
  await ctx.close();

  // staff side: the card on the questions page shows the thread incl. the creator's reply
  await page.goto("/admin/questions");
  const thread = await (await page.request.get(`/api/admin/questions/${q!.id}/messages`)).json() as { messages: { body: string; authorRole: string }[] };
  expect(thread.messages.at(-1)).toMatchObject({ body: replyText, authorRole: "player" });
});
