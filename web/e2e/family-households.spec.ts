import { expect, test, type Page } from "@playwright/test";
import { familyState, mockFamily } from "./family-fixture";

// Households ("Familie <surname>") against the mocked family API (e2e/family-fixture.ts): the family list can be grouped
// by generation or by household (choice persisted per user), and the tree shows a household caption above each head
// couple. Runs with any backend (only /api/me + login are real). SHOTS=<dir> also writes 390px screenshots.
const SHOTS = process.env.SHOTS;

test.afterEach(async ({ page }) => { await page.unrouteAll({ behavior: "ignoreErrors" }); });
test.use({ viewport: { width: 390, height: 844 } });

async function login(page: Page) {
  const users = await (await page.request.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await page.request.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); sessionStorage.setItem("tg_family_landed", "1"); } catch { /* ignore */ } });
}

async function shot(page: Page, name: string) {
  if (!SHOTS) return;
  await page.waitForTimeout(300);
  for (const scheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.evaluate((s) => document.documentElement.setAttribute("data-mui-color-scheme", s), scheme).catch(() => undefined);
    await page.waitForTimeout(150);
    await page.screenshot({ path: `${SHOTS}/households-${name}-${scheme}.png`, fullPage: false });
  }
  await page.emulateMedia({ colorScheme: "light" });
  await page.evaluate(() => document.documentElement.setAttribute("data-mui-color-scheme", "light")).catch(() => undefined);
}

test("family list: group by household (own household first, head + partner first), choice is remembered", async ({ page }) => {
  await login(page);
  await mockFamily(page, familyState());
  await page.goto("/family");
  const headers = page.getByTestId("family-group-header");
  await expect(page.getByTestId("group-by-generation")).toHaveAttribute("aria-pressed", "true");
  await expect(headers.first()).toContainText("Generation 1");

  await page.getByTestId("group-by-household").click();
  await expect(page.getByTestId("group-by-household")).toHaveAttribute("aria-pressed", "true");
  // own household (Weber) first, then alphabetically; the two Brandt households carry the head's first name
  await expect(headers).toHaveText(["Familie Weber · 4", "Familie Brandt (Bernd) · 3", "Familie Brandt (Werner) · 2", "Familie Hoffmann · 3"]);
  // members: head, partner, then by birth year; the pet stays a chip at its owner
  const rows = page.getByTestId("family-row");
  await expect(rows.nth(0)).toContainText("Markus Weber");
  await expect(rows.nth(1)).toContainText("Sabine Weber");
  await expect(rows.nth(2)).toContainText("Lena Weber");
  await expect(rows.nth(3)).toContainText("Finn Weber");
  await expect(rows.nth(3).getByTestId("pet-chip")).toHaveText("Bello");
  await shot(page, "list");

  // search keeps the grouping
  await page.getByTestId("family-search").fill("brandt");
  await expect(headers).toHaveText(["Familie Brandt (Bernd) · 3", "Familie Brandt (Werner) · 2"]);
  await page.getByTestId("family-search").fill("");

  // remembered after a reload
  await page.reload();
  await expect(page.getByTestId("group-by-household")).toHaveAttribute("aria-pressed", "true");
  await expect(headers.first()).toHaveText("Familie Weber · 4");
  await page.getByTestId("group-by-generation").click();
  await expect(headers.first()).toContainText("Generation 1");
});

test("tree: household captions above the head couples follow dragging", async ({ page }) => {
  await login(page);
  await page.addInitScript(() => { try { for (const k of Object.keys(localStorage)) if (k.startsWith("tg_tree_pins:")) localStorage.removeItem(k); } catch { /* ignore */ } });
  await mockFamily(page, familyState());
  await page.goto("/family/tree");
  const labels = page.getByTestId("tree-household");
  await expect(labels).toHaveCount(4);
  await expect(page.locator('[data-testid="tree-household"][data-household="h-weber"]')).toHaveText("Familie Weber");
  await shot(page, "tree");

  // drag Markus (head of the Weber household): the caption moves along
  const label = page.locator('[data-household="h-weber"]');
  const before = await label.getAttribute("transform");
  const node = page.locator('[data-node-id="p-markus"]');
  const box = (await node.boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width / 2 + 60, box.y + box.height / 2 + 40, { steps: 8 });
  await page.mouse.up();
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-moving", "false", { timeout: 8000 });
  expect(await label.getAttribute("transform")).not.toBe(before);
});
