import { expect, test, type Page } from "@playwright/test";
import { familyState, mockFamily } from "./family-fixture";

// Family visibility filter (docs/multifamily.md) against the mocked family API (e2e/family-fixture.ts) plus mocked
// /api/settings: the range slider on the settings page (label per step, PUT familyRadius), the range slider in the
// tree (min..tenant max, count of what a larger range shows) and the game notice for 409 family_view_too_small.

test.afterEach(async ({ page }) => { await page.unrouteAll({ behavior: "ignoreErrors" }); });
test.use({ viewport: { width: 390, height: 844 } });

async function login(page: Page) {
  const users = await (await page.request.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await page.request.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); sessionStorage.setItem("tg_family_landed", "1"); } catch { /* ignore */ } });
}

/** GET /api/settings with the filter on (range = own choice or default); PUT records the bodies. */
async function mockSettings(page: Page, puts: Record<string, unknown>[], max = 10) {
  let radius: number | null = null;
  await page.route("**/api/settings", async (route) => {
    const req = route.request();
    if (req.method() === "PUT") {
      const body = req.postDataJSON() as Record<string, unknown>;
      puts.push(body);
      if (typeof body.familyRadius === "number") radius = body.familyRadius || null;
      return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ ...body, familyRadius: radius }) });
    }
    const res = await route.fetch();
    const st = await res.json();
    return route.fulfill({ status: 200, contentType: "application/json",
      body: JSON.stringify({ ...st, familyRadius: radius, familyVisibility: { enabled: true, default: 6, max, min: 5, radius: radius ?? 6 } }) });
  });
}

test("settings: range slider shows the step label and saves familyRadius", async ({ page }) => {
  const puts: Record<string, unknown>[] = [];
  await login(page);
  await mockFamily(page, familyState());
  await mockSettings(page, puts);
  await page.goto("/settings");
  const card = page.getByTestId("family-radius");
  await expect(card).toBeVisible();
  await expect(page.getByTestId("family-radius-slider-value")).toHaveText("6");
  await expect(page.getByTestId("family-radius-slider-label")).toContainText(/zweiten Grades|second cousins/);
  await page.getByTestId("family-radius-slider-input").focus();
  await page.keyboard.press("ArrowRight");
  await expect.poll(() => puts.at(-1)?.familyRadius).toBe(7);
  await expect(page.getByTestId("family-radius-slider-value")).toHaveText("7");
  await expect(page.getByTestId("family-radius-slider-label")).toContainText(/entfernter|distant/);
});

test("tree: range slider min..tenant max, counts only what a larger range shows, saves the step", async ({ page }) => {
  const puts: Record<string, unknown>[] = [];
  await login(page);
  // 22 hidden at step 6, 18 still hidden at the tenant maximum 8 → only 4 can be reached by the slider
  await mockFamily(page, familyState(), { treeExtra: { hiddenCount: 22, hiddenByRadius: { 5: 25, 6: 22, 7: 20, 8: 18 } } });
  await mockSettings(page, puts, 8);
  await page.goto("/family/tree");
  const bar = page.getByTestId("family-range-bar");
  await expect(page.getByTestId("family-range-text")).toHaveText("4 weitere Verwandte siehst du mit einer größeren Reichweite.");
  await expect(page.getByTestId("family-range-value")).toHaveText("6");
  await expect(bar.locator('input[type="range"]')).toHaveAttribute("max", "8");
  await expect(bar.locator('input[type="range"]')).toHaveAttribute("min", "5");
  // to the maximum: everything reachable is visible, the bar stays (to make the range smaller again)
  await page.getByTestId("family-range-input").focus();
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("ArrowRight");
  await expect(page.getByTestId("family-range-value")).toHaveText("8");
  await expect(page.getByTestId("family-range-text")).toContainText("wie weit die Verwandtschaft maximal entfernt sein darf");
  await expect.poll(() => puts.at(-1)?.familyRadius).toBe(8);
  expect(puts.filter((p) => p.familyRadius !== undefined)).toHaveLength(1); // saved once after the pause
  await page.keyboard.press("ArrowLeft");
  await page.keyboard.press("ArrowLeft");
  await page.keyboard.press("ArrowLeft");
  await expect(page.getByTestId("family-range-value")).toHaveText("5");
  await expect(page.getByTestId("family-range-text")).toContainText("7 weitere Verwandte");
  await expect.poll(() => puts.at(-1)?.familyRadius).toBe(5);
});

test("game: family_view_too_small shows a friendly notice with links", async ({ page }) => {
  await login(page);
  await mockFamily(page, familyState());
  await page.route("**/api/game/next", (route) => route.fulfill({ status: 409, contentType: "application/json", body: JSON.stringify({ error: "family_view_too_small" }) }));
  await page.goto("/play");
  await expect(page.getByTestId("family-view-too-small")).toBeVisible();
  await expect(page.getByTestId("family-view-to-family")).toHaveAttribute("href", "/family");
  await expect(page.getByTestId("family-view-to-settings")).toHaveAttribute("href", "/settings#family-radius");
});

test("to-do confirm_claim: confirms the claim via POST confirm-claim", async ({ page }) => {
  await login(page);
  await mockFamily(page, familyState());
  let confirmed = false;
  await page.route("**/api/family/todos", (route) => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(confirmed
    ? { count: 0, items: [] }
    : { count: 1, items: [{ kind: "confirm_claim", action: "confirm_claim", personId: "p-anja", personName: "Anja Brandt", key: "claim:p-anja", pinned: true }] }) }));
  await page.route("**/api/family/persons/p-anja/confirm-claim", (route) => { confirmed = true; return route.fulfill({ status: 200, contentType: "application/json", body: "{\"ok\":true}" }); });
  await page.goto("/profile");
  const todo = page.getByTestId("todo-confirm_claim");
  await expect(todo).toContainText("Anja Brandt");
  await todo.getByTestId("todo-confirm-claim").click();
  await expect.poll(() => confirmed).toBe(true);
  await expect(page.getByTestId("todo-confirm_claim")).toHaveCount(0);
});

test("family list: range slider below the actions with the play hint", async ({ page }) => {
  await login(page);
  await mockFamily(page, familyState(), { treeExtra: { hiddenCount: 22, hiddenByRadius: { 5: 25, 6: 22, 7: 20, 8: 18 } } });
  await mockSettings(page, [], 8);
  await page.goto("/family");
  const bar = page.getByTestId("family-range-bar");
  await expect(bar).toBeVisible();
  await expect(page.getByTestId("family-range-text")).toHaveText("4 weitere Verwandte siehst du mit einer größeren Reichweite.");
  await expect(page.getByTestId("family-range-play")).toContainText("Du spielst nur mit diesen Personen");
  await expect(page.getByTestId("family-range-play")).toContainText(/Das sind aktuell \d+ Personen\./);
  // points factor of the chosen step (few persons in the mock → below ×1)
  await expect(page.getByTestId("family-range-factor")).toHaveText(/^Punkte ×0,\d$/);
  // below the actions card
  const actions = (await page.getByTestId("family-actions").boundingBox())!;
  expect((await bar.boundingBox())!.y).toBeGreaterThan(actions.y);
});
