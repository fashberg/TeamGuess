import { expect, test, type Page, type WebSocketRoute } from "@playwright/test";

// Live leaderboard: a realtime "leaderboard" event refetches the board and changed ranks animate (FLIP, keyed by
// user id): the climber is marked data-moved="up" (the overtaken row "down") and glides via a Web Animation
// (data-flip="moving" while it runs). With prefers-reduced-motion the order just swaps. The WebSocket and the
// leaderboard endpoint are mocked; only login and /api/me are real.

test.afterEach(async ({ page }) => { await page.unrouteAll({ behavior: "ignoreErrors" }); });

async function login(page: Page) {
  const users = await (await page.request.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await page.request.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); sessionStorage.setItem("tg_family_landed", "1"); } catch { /* ignore */ } });
}

const id = (i: number) => `00000000-0000-0000-0000-0000000000a${i}`;
const row = (i: number, name: string, points: number, rank: number) => ({ userId: id(i), name, department: null, level: 3, points, rank });
// Phase 1: Anna, Ben, Carla | Dora, Emil. Phase 2: Ben overtakes Anna (podium), Emil overtakes Dora (list).
const PHASES = [
  [row(0, "Anna A", 400, 1), row(1, "Ben B", 300, 2), row(2, "Carla C", 200, 3), row(3, "Dora D", 100, 4), row(4, "Emil E", 50, 5)],
  [row(1, "Ben B", 450, 1), row(0, "Anna A", 400, 2), row(2, "Carla C", 200, 3), row(4, "Emil E", 120, 4), row(3, "Dora D", 100, 5)],
];

/** Mocks the leaderboard endpoint (current phase) and the realtime socket; returns a function that switches the
 *  phase and pushes a "leaderboard" event. */
async function mockLive(page: Page) {
  let phase = 0;
  const sockets: WebSocketRoute[] = [];
  await page.routeWebSocket(/\/ws$/, (ws) => { sockets.push(ws); }); // not connected to the server
  await page.route((url) => url.pathname.startsWith("/api/leaderboard"), (route) =>
    route.fulfill({ contentType: "application/json", body: JSON.stringify({ rows: PHASES[phase], me: null }) }));
  // record every row that starts a FLIP move
  await page.addInitScript(() => {
    const w = window as unknown as { __flipMoves: string[] };
    w.__flipMoves = [];
    new MutationObserver((ms) => ms.forEach((m) => {
      const el = m.target as HTMLElement;
      if (el.dataset?.flip === "moving") w.__flipMoves.push(el.textContent ?? "");
    })).observe(document, { subtree: true, attributes: true, attributeFilter: ["data-flip"] });
  });
  return async () => {
    phase = 1;
    await expect.poll(() => sockets.length).toBeGreaterThan(0);
    for (const ws of sockets) ws.send(JSON.stringify({ type: "leaderboard", data: {} }));
  };
}

const flipMoves = (page: Page) => page.evaluate(() => (window as unknown as { __flipMoves: string[] }).__flipMoves);

test("leaderboard: overtaking rows glide to their new place, marked up/down", async ({ page }) => {
  await login(page);
  const update = await mockLive(page);
  await page.goto("/leaderboard");
  const rows = page.getByTestId("leader-row");
  const podium = page.getByTestId("podium-place"); // DOM order: 2nd, 1st, 3rd
  await expect(rows).toHaveCount(2);
  await expect(rows.nth(0)).toContainText("Dora D");
  await expect(podium.nth(1)).toContainText("Anna");

  await update(); // realtime refetch is throttled (≤ 1 per 3 s)
  await expect(rows.nth(0)).toContainText("Emil E", { timeout: 10_000 });
  await expect(rows.nth(0)).toHaveAttribute("data-moved", "up");
  await expect(rows.nth(1)).toHaveAttribute("data-moved", "down");
  await expect(page.getByTestId("move-mark-up").first()).toBeVisible();
  await expect(podium.nth(1)).toContainText("Ben");
  await expect(podium.nth(1)).toHaveAttribute("data-moved", "up");
  await expect(podium.nth(0)).toContainText("Anna");
  await expect(podium.nth(1)).toContainText("450"); // count-up arrives at the new value
  await expect(rows.nth(0)).toContainText("120");
  const moves = await flipMoves(page);
  expect(moves.some((t) => t.includes("Emil E"))).toBe(true);
  expect(moves.some((t) => t.includes("Ben"))).toBe(true);
  // highlights fade out again
  await expect(rows.nth(0)).not.toHaveAttribute("data-moved", /./, { timeout: 5_000 });
  await expect(page.locator("[data-flip]")).toHaveCount(0);
});

test("leaderboard: reduced motion swaps the order without animation", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await login(page);
  const update = await mockLive(page);
  await page.goto("/leaderboard");
  const rows = page.getByTestId("leader-row");
  await expect(rows.nth(0)).toContainText("Dora D");

  await update();
  await expect(rows.nth(0)).toContainText("Emil E", { timeout: 10_000 });
  await expect(rows.nth(0)).toContainText("120"); // no count-up: the new value right away
  await expect(page.getByTestId("podium-place").nth(1)).toContainText("450");
  const running = await page.evaluate(() => document.getAnimations()
    .filter((a) => (a.effect as KeyframeEffect | null)?.target?.closest?.('[data-testid="leader-board"]')).map((a) => `${(a as CSSAnimation).animationName ?? "waapi"} ${(a.effect as KeyframeEffect).target?.outerHTML.slice(0, 120)}`));
  expect(running).toEqual([]);
  expect(await flipMoves(page)).toEqual([]);
});

test("home: top of the week reorders live", async ({ page }) => {
  await login(page);
  const update = await mockLive(page);
  await page.goto("/");
  const rows = page.getByTestId("week-top-row");
  await expect(rows.first().getByTestId("points-bar")).toBeVisible(); // share of the leader's points under every row
  await expect(rows.first()).toContainText("Anna A");
  await update();
  await expect(rows.first()).toContainText("Ben B", { timeout: 10_000 });
  await expect(rows.first()).toHaveAttribute("data-moved", "up");
  await expect(rows.nth(1)).toHaveAttribute("data-moved", "down");
  await expect(rows.nth(3)).toHaveAttribute("data-moved", "up"); // Emil passed Dora
  expect((await flipMoves(page)).some((t) => t.includes("Ben B"))).toBe(true);
});
