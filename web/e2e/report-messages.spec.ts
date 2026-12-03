import { expect, test, type Page } from "@playwright/test";

// Staff answers to question reports: admin replies on the reports page, the player sees the answer at the very top
// of the home page and replies with an outcome or marks it read. API routes are mocked (contract-level test).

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
const staffMsg = { id: "m1", authorRole: "staff", body: "Danke! Martina hat drei Kinder – wir haben das korrigiert.", kind: "message", createdAt: new Date(now - 60_000).toISOString() };

test("admin answers a report: reply box sends the body, thread shows player outcome", async ({ page }) => {
  await devLogin(page, "Admin");
  const report = {
    id: "rep-1", reporterId: "u-martin", reporterName: "Martin Player", reason: "wrong", comment: "Die Zahl stimmt nicht",
    createdAt: new Date(now - 86_400_000).toISOString(), reporterInAnswer: false, tookOffline: false, status: "open",
    resolvedByName: null, resolvedAt: null, thread: { messages: 2, unreadFromPlayer: 1, state: "still_broken", last: null },
  };
  await page.route(/\/api\/admin\/reports\?/, (r) => r.fulfill({ json: { openCount: 1, groups: [{
    key: "k1", kind: "auto", questionId: null, template: "count_children", subjectId: "p1", subjectName: "Martina Vollrath",
    textDe: "Wie viele Kinder hat Martina Vollrath?", textEn: "How many children does Martina Vollrath have?",
    offline: false, questionStatus: null, lastAt: report.createdAt, reports: [report],
  }] } }));
  const posted: unknown[] = [];
  const thread = [staffMsg, { id: "m2", authorRole: "player", body: "Immer noch falsch", kind: "still_broken", createdAt: new Date(now).toISOString() }];
  await page.route("**/api/admin/reports/rep-1/messages*", (r) => {
    if (r.request().method() === "POST") {
      posted.push(r.request().postDataJSON());
      return r.fulfill({ json: { message: { ...staffMsg, id: "m3", body: "x" } } });
    }
    return r.fulfill({ json: { reportId: "rep-1", reporterId: "u-martin", status: "open", state: "still_broken", messages: thread } });
  });
  await page.goto("/admin/reports");
  const row = page.getByTestId("report-row").filter({ hasText: "Martin Player" });
  await expect(row).toBeVisible();
  // existing thread is shown right away (thread.messages > 0), with the player's outcome chip and the unread marker
  await expect(row.getByTestId("report-thread-message")).toHaveCount(2);
  await expect(row.getByTestId("report-outcome-still_broken")).toBeVisible();
  await expect(row.getByTestId("report-unread-replies")).toBeVisible();

  await row.getByTestId("report-reply-toggle").click();
  await expect(row.getByLabel(/Antwort an Martin Player|Reply to Martin Player/)).toBeVisible();
  await expect(row.getByTestId("report-reply-send")).toBeDisabled();
  await row.getByTestId("report-reply-input").fill("  Jetzt sollte es passen.  ");
  await row.getByTestId("report-reply-send").click();
  await expect.poll(() => posted).toEqual([{ body: "Jetzt sollte es passen." }]);
  await expect(row.getByTestId("report-reply-input")).toHaveValue("");
});

async function mockPlayer(page: Page) {
  let open = true;
  const replies: unknown[] = [];
  const reads: string[] = [];
  await page.route(/\/api\/me(\?.*)?$/, async (r) => {
    const res = await r.fetch();
    const me = await res.json();
    return r.fulfill({ response: res, json: { ...me, reportMessages: open ? 1 : 0 } });
  });
  await page.route("**/api/me/report-messages", (r) => r.fulfill({ json: open ? [{
    reportId: "rep-1", question: { text: "Wie viele Kinder hat Martina Vollrath?", kind: "auto" },
    reportedAt: new Date(now - 86_400_000).toISOString(), reason: "wrong", messages: [staffMsg],
  }] : [] }));
  await page.route("**/api/me/report-messages/rep-1", (r) => { replies.push(r.request().postDataJSON()); open = false; return r.fulfill({ json: { ok: true } }); });
  await page.route("**/api/me/report-messages/rep-1/read", (r) => { reads.push(r.request().method()); open = false; return r.fulfill({ json: { ok: true } }); });
  return { replies, reads };
}

test("player sees the staff answer at the very top of home and replies 'still broken' with text", async ({ page }) => {
  await devLogin(page, "Admin");
  const { replies, reads } = await mockPlayer(page);
  await page.goto("/");
  const card = page.getByTestId("report-message-card");
  await expect(card).toBeVisible();
  await expect(card.getByTestId("report-message-question")).toHaveText("Wie viele Kinder hat Martina Vollrath?");
  await expect(card).toContainText(staffMsg.body);
  await expect(card).toContainText(/Nachricht zu deiner Meldung|Message about your report/);
  // above everything else on the home page, incl. the hero
  const cardBox = (await card.boundingBox())!;
  const heroBox = (await page.getByTestId("hero").boundingBox())!;
  expect(cardBox.y).toBeLessThan(heroBox.y);

  await card.getByTestId("report-message-input").fill("Da fehlt noch ein Kind");
  await card.getByTestId("report-message-still-broken").click();
  await expect(card).toBeHidden();
  expect(replies).toEqual([{ body: "Da fehlt noch ein Kind", outcome: "still_broken" }]);
  expect(reads).toEqual([]);
  await page.reload();
  await expect(page.getByTestId("hero")).toBeVisible();
  await expect(page.getByTestId("report-message-card")).toHaveCount(0);
});

test("player resolves without text, or dismisses with ×", async ({ page }) => {
  await devLogin(page, "Admin");
  let m = await mockPlayer(page);
  await page.goto("/");
  await page.getByTestId("report-message-resolved").click();
  await expect(page.getByTestId("report-message-card")).toBeHidden();
  expect(m.replies).toEqual([{ outcome: "resolved" }]);

  await page.unrouteAll({ behavior: "ignoreErrors" });
  m = await mockPlayer(page);
  await page.reload();
  await page.getByTestId("report-message-dismiss").click();
  await expect(page.getByTestId("report-message-card")).toBeHidden();
  expect(m.reads).toEqual(["POST"]);
  expect(m.replies).toEqual([]);
});

test("real API: staff answer reaches the reporter, whose reply lands in the staff thread", async ({ page, browser }) => {
  test.setTimeout(120_000);
  await devLogin(page, "Admin");
  await page.request.put("/api/me/admin-mode", { data: { on: true } });
  type Rep = { id: string; reporterId: string | null; reporterName: string | null };
  let target: Rep | undefined;
  for (const status of ["open", "resolved"]) {
    const res = await page.request.get(`/api/admin/reports?status=${status}`);
    if (!res.ok()) continue;
    const data = await res.json() as { groups: { reports: Rep[] }[] };
    target = data.groups.flatMap((g) => g.reports).find((r) => r.reporterId && r.reporterName);
    if (target) break;
  }
  test.skip(!target, "no report with an existing reporter in the local DB (run report.spec first)");
  const rep = target!;
  const staffText = `E2E staff answer ${Date.now()}`;
  const replyText = `E2E player reply ${Date.now()}`;

  await page.goto("/admin/reports");
  await page.getByTestId("reports-filter-open").click();
  let row = page.getByTestId("report-row").filter({ hasText: rep.reporterName! });
  if (!(await row.count())) {
    await page.getByTestId("reports-filter-resolved").click();
    row = page.getByTestId("report-row").filter({ hasText: rep.reporterName! });
  }
  // the right row: the one whose thread we answer is identified via the POST URL
  const [res] = await Promise.all([
    page.waitForResponse((r) => r.url().includes(`/api/admin/reports/`) && r.url().includes("/messages") && r.request().method() === "POST"),
    (async () => {
      const first = row.first();
      await first.getByTestId("report-reply-toggle").click();
      await first.getByTestId("report-reply-input").fill(staffText);
      await first.getByTestId("report-reply-send").click();
    })(),
  ]);
  expect(res.status()).toBe(200);
  const reportId = res.url().match(/reports\/([^/]+)\/messages/)![1];

  const ctx = await browser.newContext();
  const player = await ctx.newPage();
  await devLogin(player, rep.reporterName!);
  const card = player.getByTestId("report-message-card").filter({ hasText: staffText });
  await expect(card).toBeVisible();
  await card.getByTestId("report-message-input").fill(replyText);
  await card.getByTestId("report-message-still-broken").click();
  await expect(card).toBeHidden();
  await ctx.close();

  const thread = await (await page.request.get(`/api/admin/reports/${reportId}/messages`)).json() as { messages: { body: string; kind: string; authorRole: string }[] };
  expect(thread.messages.at(-1)).toMatchObject({ body: replyText, kind: "still_broken", authorRole: "player" });
});
