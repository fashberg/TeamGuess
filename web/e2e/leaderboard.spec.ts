import { expect, test, type Page } from "@playwright/test";
import { familyState, mockFamily } from "./family-fixture";

// Leaderboard page: period selector (this week / this month / all time) applies to every board; boards below it
// are company/family (players), department/residence and location/family name. The leaderboard endpoints are
// mocked (rows depend on the query), so the spec runs with any backend; only login and /api/me are real.

test.afterEach(async ({ page }) => { await page.unrouteAll({ behavior: "ignoreErrors" }); });

async function login(page: Page) {
  const users = await (await page.request.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await page.request.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); sessionStorage.setItem("tg_family_landed", "1"); } catch { /* ignore */ } });
}

/** Mocks both leaderboard endpoints; returns the list of requested "path?query" strings. */
async function mockBoards(page: Page) {
  const calls: string[] = [];
  await page.route((url) => url.pathname.startsWith("/api/leaderboard"), async (route) => {
    const url = new URL(route.request().url());
    const period = url.searchParams.get("period") ?? "";
    calls.push(`${url.pathname}?${url.searchParams.toString()}`);
    if (url.pathname === "/api/leaderboard/departments") {
      const by = url.searchParams.get("by") ?? "";
      if (by === "family") { // households: name = surname (may be empty), key = household id
        const rows = [
          { department: `Müller`, name: `Müller`, key: "h1", points: 170, players: 2, perPlayer: 85 },
          { department: "", name: "", key: "h2", points: 90, players: 3, perPlayer: 30 },
        ];
        return route.fulfill({ contentType: "application/json", body: JSON.stringify({ rows }) });
      }
      const rows = [
        { department: `${by}-${period}-A`, points: 170, players: 2, perPlayer: 85 },
        { department: `${by}-${period}-B`, points: 90, players: 3, perPlayer: 30 },
      ];
      return route.fulfill({ contentType: "application/json", body: JSON.stringify({ rows }) });
    }
    const rows = ["Anna", "Ben", "Carla", "Dora"].map((n, i) => ({ userId: `00000000-0000-0000-0000-00000000000${i}`, name: `${n} ${period}`,
      department: null, level: 3, points: 400 - i * 100, rank: i + 1 }));
    return route.fulfill({ contentType: "application/json", body: JSON.stringify({ rows, me: null }) });
  });
  return calls;
}

const last = (calls: string[]) => calls[calls.length - 1];

test("company: period applies to players, departments and locations", async ({ page }) => {
  await login(page);
  const calls = await mockBoards(page);
  await page.goto("/leaderboard");
  const period = page.getByTestId("leaderboard-periods").locator('[role="tab"][aria-selected="true"]');
  await expect(period).toHaveText("Diese Woche");
  await expect(page.getByTestId("period-month")).toHaveText("Dieser Monat");
  await expect(page.getByTestId("period-all")).toHaveText("Gesamt");
  await expect(page.getByTestId("board-players")).toHaveText("Firma");
  await expect(page.getByTestId("board-department")).toHaveText("Abteilung");
  await expect(page.getByTestId("board-location")).toHaveText("Standort");
  await expect(page.getByTestId("board-players")).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByTestId("leader-row")).toContainText("Dora week"); // ranks 4+ as rows (1–3 on the podium)
  expect(last(calls)).toBe("/api/leaderboard?period=week");

  await page.getByTestId("period-month").click();
  await expect(page.getByTestId("leader-row")).toContainText("Dora month");
  expect(last(calls)).toBe("/api/leaderboard?period=month");

  // group board keeps the chosen period (no silent "current week" any more)
  await page.getByTestId("board-department").click();
  await expect(page.getByTestId("group-row").first()).toContainText("department-month-A");
  await expect(page.getByTestId("group-row").first()).toContainText("2 Spieler · Ø 85 pro Person");
  await expect(page.getByTestId("group-row").first()).toContainText("🥇");
  expect(last(calls)).toBe("/api/leaderboard/departments?period=month&by=department");

  await page.getByTestId("board-location").click();
  await expect(page.getByTestId("group-row").first()).toContainText("location-month-A");
  await page.getByTestId("period-all").click();
  await expect(page.getByTestId("group-row").first()).toContainText("location-all-A");
  expect(last(calls)).toBe("/api/leaderboard/departments?period=all&by=location");

  await page.getByTestId("period-week").click();
  await expect(page.getByTestId("group-row").first()).toContainText("location-week-A");
});

test("family: boards are everyone, family (households), place of residence and family name", async ({ page }) => {
  await login(page);
  await mockFamily(page, familyState());
  const calls = await mockBoards(page);
  await page.goto("/leaderboard");
  await expect(page.getByTestId("board-players")).toHaveText("Alle");
  await expect(page.getByTestId("board-household")).toHaveText("Familie");
  await expect(page.getByTestId("board-department")).toHaveText("Wohnort");
  await expect(page.getByTestId("board-location")).toHaveText("Nachname");

  await page.getByTestId("period-month").click();
  await page.getByTestId("board-department").click();
  await expect(page.getByTestId("group-row").first()).toContainText("residence-month-A");
  expect(last(calls)).toBe("/api/leaderboard/departments?period=month&by=residence");

  await page.getByTestId("board-location").click();
  await expect(page.getByTestId("group-row").first()).toContainText("surname-month-A");
  expect(last(calls)).toBe("/api/leaderboard/departments?period=month&by=surname");

  await page.getByTestId("board-household").click();
  await expect(page.getByTestId("group-row").first()).toContainText("Familie Müller");
  await expect(page.getByTestId("group-row").nth(1)).toContainText("Familie ohne Namen");
  expect(last(calls)).toBe("/api/leaderboard/departments?period=month&by=family");
});

test("empty periods say that nobody has scored in that week / month yet", async ({ page }) => {
  await login(page);
  await page.route((url) => url.pathname.startsWith("/api/leaderboard"), (route) =>
    route.fulfill({ contentType: "application/json", body: JSON.stringify({ rows: [], me: null }) }));
  await page.goto("/leaderboard");
  await expect(page.getByTestId("leaderboard-empty")).toHaveText(/diese Woche|this week/);
  await page.screenshot({ path: "../e2e-results/leaderboard-empty-week.png" });
  await page.getByTestId("period-month").click();
  await expect(page.getByTestId("leaderboard-empty")).toHaveText(/diesen Monat|this month/);
  await page.getByTestId("period-all").click();
  await expect(page.getByTestId("leaderboard-empty")).not.toHaveText(/Woche|Monat|week|month/);
});
