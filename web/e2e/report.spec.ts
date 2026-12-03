import { expect, test, type Page } from "@playwright/test";

async function devLogin(page: Page, search: string) {
  // Suppress the daily bonus dialog (once a day on the home page) – it would intercept clicks
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local"); // local login even with single-tenant mode active
  await page.getByTestId("dev-search").fill(search);
  await page.getByTestId("dev-user").filter({ hasText: search }).first().click(); // only click after filtering
  await expect(page.getByTestId("play-button")).toBeVisible();
}

/** Number in the to-do badge of an admin tab (no badge = 0). */
async function badge(page: Page, tab: string) {
  const b = page.getByTestId(`${tab}-tab-badge`);
  return (await b.count()) ? Number(await b.textContent()) : 0;
}

test("player reports a question from the result sheet, admin sees it under reports", async ({ page, browser }) => {
  test.setTimeout(180_000); // /game/next is rate-limited; may need a few questions if some were reported before
  // Second staff session with the admin area open: its tab badges must follow changes in real time
  // (WebSocket "admin_todo" event) without reloading or acting itself
  const watcherCtx = await browser.newContext();
  const watcher = await watcherCtx.newPage();
  await devLogin(watcher, "Admin");
  await watcher.goto("/admin/questions");
  await expect(watcher.getByTestId("admin-tab-reports")).toBeVisible();
  const apiOpenReports = async () => {
    await page.request.put("/api/me/admin-mode", { data: { on: true } }); // playing switched the admin mode off
    const me = await (await page.request.get("/api/me")).json() as { tenant: { id: string } };
    const r = await (await page.request.get("/api/admin/overview")).json() as { tenants: { tenantId: string; openReports?: number }[] };
    return r.tenants.find((x) => x.tenantId === me.tenant.id)?.openReports ?? 0;
  };
  await devLogin(page, "Admin");
  await page.getByTestId("play-button").click();
  const comment = `E2E report ${Date.now()}`;

  // One report per question: questions reported in earlier runs answer 409 already_reported → take the next one
  let reported = false;
  let askedText = "";
  for (let i = 0; i < 8 && !reported; i++) {
    await expect(page.getByTestId("question-text")).toBeVisible();
    askedText = (await page.getByTestId("question-text").innerText()).trim();
    await page.getByTestId("option-0").click();
    await expect(page.getByTestId("result")).toBeVisible();
    await page.getByTestId("report-question").click();
    const dialog = page.getByTestId("report-dialog");
    await expect(dialog).toBeVisible();
    await expect(page.getByTestId("report-submit")).toBeDisabled(); // no reason chosen yet
    await page.getByTestId("report-reason-other").check();
    await expect(page.getByTestId("report-submit")).toBeDisabled(); // "other" needs a comment
    await page.getByTestId("report-comment").fill(comment);
    const [res] = await Promise.all([
      page.waitForResponse((r) => /\/api\/game\/instance\/[^/]+\/report$/.test(r.url()) && r.request().method() === "POST"),
      page.getByTestId("report-submit").click(),
    ]);
    expect([200, 409], `report status ${res.status()}`).toContain(res.status());
    await expect(page.getByTestId("report-done")).toBeVisible();
    reported = res.status() === 200;
    if (reported) await expect(page.getByTestId("report-done")).toContainText(/Danke, wir schauen uns das an|Thanks, we'll take a look/);
    await page.getByTestId("report-close").click();
    await expect(dialog).toBeHidden();
    await expect(page.getByTestId("report-question")).toBeDisabled();
    await expect(page.getByTestId("report-question")).toContainText(/Gemeldet|Reported/);
    if (!reported) await page.getByTestId("next").click();
  }
  expect(reported, "no reportable question found").toBeTruthy();

  // The watcher's reports badge now shows the server's count (pushed, not reloaded)
  const afterReport = await apiOpenReports();
  expect(afterReport).toBeGreaterThan(0);
  await expect.poll(() => badge(watcher, "reports"), { timeout: 10_000 }).toBe(afterReport);

  // Admin view (Sam Admin is admin as well): the group with the comment is listed under open reports
  await page.goto("/admin/reports");
  const list = page.getByTestId("reports-list");
  await expect(list).toBeVisible();
  const group = page.getByTestId("report-group").filter({ hasText: comment });
  await expect(group).toBeVisible();
  await expect(group.getByTestId("report-dismiss")).toBeVisible();
  await expect(group.getByTestId("report-confirm")).toBeVisible();
  // the question exactly as asked: text, answers in the shown order, the reporter's pick (option 1) marked
  const asked = group.getByTestId("report-row").filter({ hasText: comment }).getByTestId("report-asked");
  await expect(asked.getByTestId("report-asked-text")).toHaveText(askedText);
  const opts = asked.getByTestId("report-asked-option");
  expect(await opts.count()).toBeGreaterThanOrEqual(2);
  await expect(opts.first()).toHaveAttribute("data-chosen", "true");
  await expect(asked.locator("[data-correct]")).toHaveCount(1);

  // Dismiss → reactivated, group leaves the open list
  await group.getByTestId("report-dismiss").click();
  await page.getByTestId("report-resolve-submit").click();
  await expect(page.getByTestId("report-group").filter({ hasText: comment })).toHaveCount(0);
  // acting admin: badge refetched after the mutation; watcher: one fewer via the realtime event
  await expect.poll(() => badge(page, "reports"), { timeout: 10_000 }).toBe(afterReport - 1);
  await expect.poll(() => badge(watcher, "reports"), { timeout: 10_000 }).toBe(afterReport - 1);
  await page.getByTestId("reports-filter-resolved").click();
  await expect(page.getByTestId("report-group").filter({ hasText: comment })).toBeVisible();
  await watcherCtx.close();
});
