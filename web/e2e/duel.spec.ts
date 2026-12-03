import { expect, test, type Browser, type Page } from "@playwright/test";

// Live 1:1 duel with two real players in two browser contexts (demo tenant, dev login).

async function login(browser: Browser, name: string): Promise<Page> {
  const ctx = await browser.newContext();
  const page = await ctx.newPage();
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill(name);
  await page.getByTestId("dev-user").filter({ hasText: name }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
  return page;
}

async function leaveQueue(page: Page) {
  await page.request.delete("/api/duel/queue");
}

test("two players: waiting list, home card, challenge, ready, 5 rounds, result", async ({ browser }) => {
  test.setTimeout(180_000);
  const a = await login(browser, "Alexander Albrecht");
  const b = await login(browser, "Alexander Kowalski");
  await leaveQueue(a);
  await leaveQueue(b);

  // A joins the waiting list on the duel page, then keeps playing normally (banner on other pages)
  await a.goto("/duel");
  await expect(a.getByTestId("duel-waiting")).toBeVisible();
  await a.goto("/play");
  await expect(a.getByTestId("duel-queue-banner")).toBeVisible();

  // B sees A waiting on the home page (live) and challenges
  await b.goto("/");
  await expect(b.getByTestId("duel-home-waiting")).toContainText("Alexander Albrecht");
  await b.getByTestId("duel-home-button").click();
  await b.getByTestId("duel-challenge").first().click();

  // ready screen on both sides (A is pulled in via the realtime toast / play-page offer → just open /duel)
  await expect(b.getByTestId("duel-ready")).toBeVisible();
  await a.goto("/duel");
  await expect(a.getByTestId("duel-ready")).toBeVisible();
  await expect(a.getByTestId("duel-ready-opponent")).toContainText("Alexander Kowalski");
  await a.getByTestId("duel-ready-button").click();
  await b.getByTestId("duel-ready-button").click();

  for (let i = 0; i < 5; i++) {
    await expect(a.getByTestId("question-text")).toBeVisible({ timeout: 15_000 });
    await expect(b.getByTestId("question-text")).toHaveText(await a.getByTestId("question-text").innerText());
    await a.getByTestId("option-0").click();
    await expect(b.getByTestId("duel-opponent-answered")).toBeVisible();
    await b.getByTestId("option-1").click();
    await expect(a.getByTestId(`duel-row-${i}-me`)).toHaveAttribute("data-state", /correct|wrong/);
    await expect(b.getByTestId(`duel-row-${i}-opponent`)).toHaveAttribute("data-state", /correct|wrong/);
    if (i < 4) { // reveal: both tap "Ready" → the next question starts right away
      await a.getByTestId("duel-next-ready").click();
      await expect(a.getByTestId("duel-next-waiting")).toBeVisible();
      await b.getByTestId("duel-next-ready").click();
      await expect(a.getByTestId("duel-question")).toHaveAttribute("data-index", String(i + 1), { timeout: 5_000 });
    }
  }

  await expect(a.getByTestId("duel-finished")).toBeVisible({ timeout: 15_000 });
  await expect(b.getByTestId("duel-finished")).toBeVisible({ timeout: 15_000 });
  await a.screenshot({ path: "../e2e-results/duel-finished-a.png" });
  await b.screenshot({ path: "../e2e-results/duel-finished-b.png" });

  // rematch: the loser asks ("Revanche"), the winner sees the offer and accepts → new ready screen for both
  const aWon = (await a.getByTestId("duel-finished").getAttribute("data-result")) === "won";
  const [winner, loser] = aWon ? [a, b] : [b, a];
  if ((await a.getByTestId("duel-finished").getAttribute("data-result")) !== "draw") {
    await expect(loser.getByTestId("duel-rematch")).toHaveAttribute("data-kind", "revenge");
    await expect(winner.getByTestId("duel-rematch")).toHaveAttribute("data-kind", "again");
  }
  await loser.getByTestId("duel-rematch").click();
  await expect(loser.getByTestId("duel-rematch-waiting")).toBeVisible();
  await expect(winner.getByTestId("duel-rematch-offer")).toBeVisible({ timeout: 15_000 });
  await winner.screenshot({ path: "../e2e-results/duel-rematch-offer.png" });
  await winner.getByTestId("duel-rematch").click();
  await expect(winner.getByTestId("duel-ready")).toBeVisible();
  await expect(loser.getByTestId("duel-ready")).toBeVisible();

  // leaving a running duel (not a forfeit): the opponent sees "… has left the duel"
  await winner.getByTestId("duel-ready-button").click();
  await loser.getByTestId("duel-ready-button").click();
  await expect(loser.getByTestId("duel-countdown").or(loser.getByTestId("duel-question"))).toBeVisible();
  await loser.goto("/");
  await expect(winner.getByTestId("duel-opponent-left")).toBeVisible({ timeout: 15_000 });
  await expect(winner.getByTestId("duel-give-up").or(winner.getByTestId("duel-countdown"))).toBeVisible();
  // clean up: the winner gives up the running duel
  const st = await (await winner.request.get("/api/duel")).json();
  if (st.duel?.id) await winner.request.post(`/api/duel/${st.duel.id}/cancel`);
  await leaveQueue(a);
  await leaveQueue(b);
});

test("few players online: invite toast for the others, hide and join", async ({ browser }) => {
  const a = await login(browser, "Alexander Albrecht");
  const b = await login(browser, "Alexander Kowalski");
  await leaveQueue(a);
  await leaveQueue(b);
  await b.goto("/leaderboard");
  await b.evaluate(() => sessionStorage.removeItem("tg_duel_invite_dismissed"));
  await a.goto("/duel");
  await expect(a.getByTestId("duel-waiting")).toBeVisible();

  const toast = b.getByTestId("duel-invite-toast");
  await expect(toast).toContainText("Alexander Albrecht", { timeout: 35_000 });
  await b.screenshot({ path: "../e2e-results/duel-invite-toast.png" });
  await b.getByTestId("duel-invite-hide").click();
  await expect(toast).toBeHidden();
  await b.reload();
  await expect(b.getByTestId("leaderboard-period").or(b.locator("main"))).toBeVisible();
  await expect(toast).toBeHidden(); // dismissed for this waiting person

  await b.evaluate(() => sessionStorage.removeItem("tg_duel_invite_dismissed"));
  await b.reload();
  await expect(toast).toBeVisible({ timeout: 35_000 });
  await b.getByTestId("duel-invite-play").click();
  await expect(b.getByTestId("duel-ready")).toBeVisible();
  await b.getByTestId("duel-cancel").click();
  await leaveQueue(a);
  await leaveQueue(b);
});

test("home card: hidden for new players until 10 answered questions", async ({ browser }) => {
  const page = await login(browser, "Alexander Kowalski");
  await leaveQueue(page);
  for (const answered of [3, 10]) {
    // fake the answer count in /api/me (the demo players have long passed 10 answers)
    await page.unroute("**/api/me");
    await page.route("**/api/me", async (route) => {
      const res = await route.fetch();
      const me = await res.json();
      await route.fulfill({ response: res, json: { ...me, stats: { ...me.stats, answered } } });
    });
    await page.goto("/");
    await expect(page.getByTestId("play-button")).toBeVisible();
    if (answered < 10) {
      await page.waitForResponse((r) => r.url().endsWith("/api/duel")).catch(() => {});
      await expect(page.getByTestId("duel-home-card")).toHaveCount(0);
    } else {
      await expect(page.getByTestId("duel-home-card")).toBeVisible();
    }
  }
});
