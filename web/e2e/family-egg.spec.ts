import { expect, test, type Page } from "@playwright/test";
import { familyState, mockFamily } from "./family-fixture";

// Hidden easter egg of the family tree (triple click on empty space) against the mocked family API
// (e2e/family-fixture.ts): complete families win (POST /game/egg-win mocked), incomplete ones don't, Escape returns.
test.afterEach(async ({ page }) => { await page.unrouteAll({ behavior: "ignoreErrors" }); });
test.use({ viewport: { width: 1280, height: 800 } });

async function login(page: Page) {
  const users = await (await page.request.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await page.request.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); sessionStorage.setItem("tg_family_landed", "1"); } catch { /* ignore */ } });
}

type Egg = { tap: (id: string) => void; context: (id: string) => void; green: () => string[]; list: () => { id: string; kind: string; big: boolean; gone: boolean }[] };
const tap = (page: Page, id: string) => page.evaluate((id) => (window as unknown as { __egg: Egg }).__egg.tap(id), id);

/** an empty spot of the tree (no node, no box, no toolbar) */
async function emptySpot(page: Page) {
  const box = (await page.getByTestId("family-tree").boundingBox())!;
  const x = box.x + 14, y = box.y + 14;
  expect(await page.evaluate(([x, y]) => !document.elementFromPoint(x, y)?.closest("[data-node-id],[data-group],[data-tree-ui]"), [x, y])).toBe(true);
  return { x, y };
}

test("family tree easter egg: triple click on empty space (a double click doesn't), a complete family wins, an incomplete one doesn't, Escape returns", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  let claimed: string[] = [];
  await page.route("**/api/game/egg-win", async (route) => {
    claimed = (route.request().postDataJSON() as { personIds: string[] }).personIds;
    await route.fulfill({ json: { points: 50 * claimed.length, people: claimed.length, round: 1, capped: false } });
  });
  await page.goto("/family/tree");
  const tree = page.getByTestId("family-tree");
  await expect(page.getByTestId("tree-node").first()).toBeVisible();
  const persons = await page.getByTestId("tree-node").count();
  await page.waitForTimeout(600);

  const { x, y } = await emptySpot(page);
  await page.mouse.dblclick(x, y);
  await page.waitForTimeout(800);
  await expect(page.getByTestId("org-egg")).toHaveCount(0);
  await page.mouse.click(x, y, { clickCount: 3, delay: 40 });
  await expect(page.getByTestId("org-egg")).toBeVisible();
  await expect(tree).toHaveAttribute("data-egg", "play", { timeout: 12000 });
  await expect(page.getByTestId("org-egg")).toHaveAttribute("data-people", String(persons)); // persons only, no pets
  const bodies = await page.evaluate(() => (window as unknown as { __egg: Egg }).__egg.list().filter((b) => b.kind !== "emoji").map((b) => b.id));
  expect(bodies).toContain("__emblem");
  expect(bodies).not.toContain("p-bello");
  await expect(page.getByTestId("tree-header")).toHaveCSS("opacity", "0");

  // parents + one of two children: connected (green), but no win
  for (const id of ["p-sabine", "p-markus", "p-lena"]) await tap(page, id);
  expect(new Set(await page.evaluate(() => (window as unknown as { __egg: Egg }).__egg.green()))).toEqual(new Set(["p-sabine", "p-markus", "p-lena"]));
  await page.waitForTimeout(300);
  await expect(page.getByTestId("org-egg-win")).toHaveCount(0);
  // the whole family wins
  await tap(page, "p-finn");
  await expect(page.getByTestId("org-egg-win")).toBeVisible();
  await expect(page.getByTestId("org-egg-win-title")).toContainText("+200");
  await expect(page.getByTestId("org-egg-win-title")).toContainText("(50/Familienmitglied)");
  expect(new Set(claimed)).toEqual(new Set(["p-sabine", "p-markus", "p-lena", "p-finn"]));
  await expect(page.getByTestId("org-egg")).toHaveAttribute("data-gone", String(persons - 4), { timeout: 5000 });
  await page.getByTestId("org-egg-finish").click();
  await expect(page.getByTestId("org-egg")).toHaveCount(0, { timeout: 15000 });
  await expect(tree).toHaveAttribute("data-egg", "");
  await expect(page.getByTestId("tree-node")).toHaveCount(persons);

  // again: an incomplete selection across two families doesn't win; Escape (twice) returns to the tree
  await page.mouse.click(x, y, { clickCount: 3, delay: 40 });
  await expect(tree).toHaveAttribute("data-egg", "play", { timeout: 12000 });
  for (const id of ["p-bernd", "p-ute", "p-monika"]) await tap(page, id);
  await page.waitForTimeout(300);
  await expect(page.getByTestId("org-egg-win")).toHaveCount(0);
  await page.keyboard.press("Escape");
  await expect(tree).toHaveAttribute("data-egg", "exit");
  await page.keyboard.press("Escape");
  await expect(page.getByTestId("org-egg")).toHaveCount(0, { timeout: 15000 });
  await expect(tree).toHaveAttribute("data-egg", "");
  await expect(page.getByTestId("tree-header")).toHaveCSS("opacity", "1");
  await expect(page).toHaveURL(/\/family\/tree/);
});

test("family tree easter egg: IDDQD completes a partial family one by one, reviving a burst child – win without points", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  let winCalls = 0;
  await page.route("**/api/game/egg-win", async (route) => { winCalls++; await route.fulfill({ json: { points: 0, people: 0, round: 1, capped: false } }); });
  await page.goto("/family/tree");
  await expect(page.getByTestId("tree-node").first()).toBeVisible();
  await page.waitForTimeout(600);
  const { x, y } = await emptySpot(page);
  await page.mouse.click(x, y, { clickCount: 3, delay: 40 });
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-egg", "play", { timeout: 12000 });
  await tap(page, "p-sabine");
  await tap(page, "p-lena");
  await page.evaluate(() => (window as unknown as { __egg: Egg }).__egg.context("p-finn")); // burst
  await expect(page.getByTestId("org-egg")).toHaveAttribute("data-gone", "1");
  const t0 = Date.now();
  await page.keyboard.type("iddqd");
  await expect(page.getByTestId("org-egg-cheater")).toBeVisible();
  await expect(page.getByTestId("org-egg-win")).toBeVisible({ timeout: 10000 });
  expect(Date.now() - t0).toBeGreaterThan(600); // Markus and Finn one after another (≤ 3/s)
  const big = await page.evaluate(() => (window as unknown as { __egg: Egg }).__egg.list().filter((b) => b.big).map((b) => b.id));
  expect(new Set(big)).toEqual(new Set(["p-sabine", "p-markus", "p-lena", "p-finn"]));
  expect(await page.evaluate(() => (window as unknown as { __egg: Egg }).__egg.list().find((b) => b.id === "p-finn")!.gone)).toBe(false); // revived
  await expect(page.getByTestId("org-egg-win-cheat")).toContainText("Hätte ohne Cheaten ergeben: +200 Punkte");
  expect(winCalls).toBe(0);
  await page.getByTestId("org-egg-finish").click();
  await expect(page.getByTestId("org-egg")).toHaveCount(0, { timeout: 15000 });
});

test("family tree easter egg: an in-law partner without a family of their own is a required member of their partner's family", async ({ page }) => {
  const s = familyState();
  // Julia: Thomas' partner, no parents, no children → belongs to the family Monika + Klaus
  s.persons.push({ id: "p-julia", kind: "person", givenName: "Julia", surname: "Hoffmann", gender: "f", birthDate: "1985-02-02", generation: 2 });
  s.relations.push({ id: "r-julia", kind: "partner", aId: "p-thomas", bId: "p-julia", status: "current" });
  await login(page);
  await mockFamily(page, s);
  let claimed: string[] = [];
  await page.route("**/api/game/egg-win", async (route) => {
    claimed = (route.request().postDataJSON() as { personIds: string[] }).personIds;
    await route.fulfill({ json: { points: 50 * claimed.length, people: claimed.length, round: 1, capped: false } });
  });
  await page.goto("/family/tree");
  await expect(page.getByTestId("tree-node").first()).toBeVisible();
  await page.waitForTimeout(600);
  const { x, y } = await emptySpot(page);
  await page.mouse.click(x, y, { clickCount: 3, delay: 40 });
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-egg", "play", { timeout: 12000 });
  // strict: Sabine's family below her belongs to it too
  const team = ["p-monika", "p-klaus", "p-sabine", "p-thomas", "p-markus", "p-lena", "p-finn"];
  for (const id of team) await tap(page, id);
  await page.waitForTimeout(300);
  await expect(page.getByTestId("org-egg-win")).toHaveCount(0); // Julia missing
  await tap(page, "p-julia");
  await expect(page.getByTestId("org-egg-win")).toBeVisible();
  expect(new Set(claimed)).toEqual(new Set([...team, "p-julia"]));
});

test("family tree easter egg: a partner without parents who has children is no in-law – IDDQD adds their children", async ({ page }) => {
  // Markus (no visible parents) is married to Sabine and the father of Lena + Finn: covered only by that family
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  let winCalls = 0;
  await page.route("**/api/game/egg-win", async (route) => { winCalls++; await route.fulfill({ json: { points: 0, people: 0, round: 1, capped: false } }); });
  await page.goto("/family/tree");
  await expect(page.getByTestId("tree-node").first()).toBeVisible();
  await page.waitForTimeout(600);
  const { x, y } = await emptySpot(page);
  await page.mouse.click(x, y, { clickCount: 3, delay: 40 });
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-egg", "play", { timeout: 12000 });
  // Sabine's family of origin + Markus without his children: no win
  for (const id of ["p-markus", "p-monika", "p-klaus", "p-sabine", "p-thomas"]) await tap(page, id);
  await page.waitForTimeout(300);
  await expect(page.getByTestId("org-egg-win")).toHaveCount(0);
  // deselect all but Thomas + Markus, then IDDQD: Lena and Finn must be part of the completion
  for (const id of ["p-monika", "p-klaus", "p-sabine"]) await tap(page, id);
  await page.waitForTimeout(400); // no double tap
  await page.keyboard.type("iddqd");
  await expect(page.getByTestId("org-egg-win")).toBeVisible({ timeout: 10000 });
  const big = await page.evaluate(() => (window as unknown as { __egg: Egg }).__egg.list().filter((b) => b.big).map((b) => b.id));
  expect(new Set(big)).toEqual(new Set(["p-monika", "p-klaus", "p-sabine", "p-thomas", "p-markus", "p-lena", "p-finn"]));
  expect(winCalls).toBe(0);
});

test("family tree easter egg: ex-partners are optional – IDDQD leaves them out, selected they still win", async ({ page }) => {
  const s = familyState();
  // Werner's ex-wife Gerda (former couple) → Kurt; Thomas' ex Vera has no family of her own
  s.persons.push({ id: "p-gerda", kind: "person", givenName: "Gerda", surname: "Lang", gender: "f", birthDate: "1930-03-03", generation: 0 },
    { id: "p-kurt", kind: "person", givenName: "Kurt", surname: "Brandt", gender: "m", birthDate: "1950-04-04", generation: 1 },
    { id: "p-vera", kind: "person", givenName: "Vera", surname: "Roth", gender: "f", birthDate: "1984-05-05", generation: 2 });
  s.relations.push({ id: "r-gw", kind: "partner", aId: "p-werner", bId: "p-gerda", status: "former" },
    { id: "r-gk1", kind: "parent", aId: "p-werner", bId: "p-kurt" }, { id: "r-gk2", kind: "parent", aId: "p-gerda", bId: "p-kurt" },
    { id: "r-tv", kind: "partner", aId: "p-thomas", bId: "p-vera", status: "former" });
  await login(page);
  await mockFamily(page, s);
  let winCalls = 0;
  await page.route("**/api/game/egg-win", async (route) => { winCalls++; await route.fulfill({ json: { points: 0, people: 0, round: 1, capped: false } }); });
  await page.goto("/family/tree");
  await expect(page.getByTestId("tree-node").first()).toBeVisible();
  await page.waitForTimeout(600);
  const { x, y } = await emptySpot(page);
  const bigIds = () => page.evaluate(() => (window as unknown as { __egg: Egg }).__egg.list().filter((b) => b.big).map((b) => b.id));
  // Werner's line: everyone below Werner + Helga + Kurt, without Gerda and Vera
  const line = ["p-werner", "p-helga", "p-monika", "p-bernd", "p-kurt", "p-klaus", "p-ute", "p-sabine", "p-thomas", "p-anja", "p-markus", "p-lena", "p-finn"];
  await page.mouse.click(x, y, { clickCount: 3, delay: 40 });
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-egg", "play", { timeout: 12000 });
  await tap(page, "p-werner");
  await tap(page, "p-kurt");
  await page.keyboard.type("iddqd");
  await expect(page.getByTestId("org-egg-win")).toBeVisible({ timeout: 15000 });
  expect(new Set(await bigIds())).toEqual(new Set(line));
  await page.getByTestId("org-egg-finish").click();
  await expect(page.getByTestId("org-egg")).toHaveCount(0, { timeout: 15000 });
  // with the exes selected: still a win, they stay part of it
  await page.mouse.click(x, y, { clickCount: 3, delay: 40 });
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-egg", "play", { timeout: 12000 });
  for (const id of ["p-werner", "p-gerda", "p-vera"]) await tap(page, id);
  await page.keyboard.type("iddqd");
  await expect(page.getByTestId("org-egg-win")).toBeVisible({ timeout: 15000 });
  expect(new Set(await bigIds())).toEqual(new Set([...line, "p-gerda", "p-vera"]));
  expect(winCalls).toBe(0);
});
