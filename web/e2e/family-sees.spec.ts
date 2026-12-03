import { expect, test, type Page } from "@playwright/test";
import { familyState, mockFamily } from "./family-fixture";

// "Wen meiner Kontakte sieht …?" in the tree card (visibility filter on, mocked family API): the toggle appears for
// players with a login only, switches the tree to the viewer's largest range (?radius=max), marks seen/hidden nodes
// and shows the legend with the count outside the viewer's reach. SHOTS=<dir> writes a 390px screenshot.

const SHOTS = process.env.SHOTS;
test.afterEach(async ({ page }) => { await page.unrouteAll({ behavior: "ignoreErrors" }); });
test.use({ viewport: { width: 390, height: 844 } });

async function login(page: Page) {
  const users = await (await page.request.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await page.request.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); sessionStorage.setItem("tg_family_landed", "1"); } catch { /* ignore */ } });
}

test("tree: which of my contacts does Markus see", async ({ page }) => {
  await login(page);
  await mockFamily(page, familyState(), { treeExtra: { hiddenCount: 4, hiddenByRadius: { 5: 6, 6: 4, 7: 2, 8: 1 } } });
  await page.route("**/api/settings", async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const st = await (await route.fetch()).json();
    return route.fulfill({ status: 200, contentType: "application/json",
      body: JSON.stringify({ ...st, familyVisibility: { enabled: true, default: 6, max: 8, min: 5, radius: 6 } }) });
  });
  let sees = 0;
  await page.route("**/api/family/persons/p-markus/sees", (route) => {
    sees++;
    return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({
      radius: 5, max: 8, atMax: false, seen: ["p-sabine", "p-lena", "p-finn", "p-klaus"], hidden: ["p-helga", "p-werner"], extra: 3 }) });
  });
  const radii: string[] = [];
  page.on("request", (r) => { const u = new URL(r.url()); if (u.pathname === "/api/family/tree") radii.push(u.searchParams.get("radius") ?? ""); });
  await page.goto("/family/tree");
  const node = (id: string) => page.locator(`[data-node-id="${id}"]`);
  const pick = async (name: RegExp) => {
    await page.getByTestId("tree-search-btn").click();
    await page.getByTestId("tree-search").fill(name.source);
    await page.getByRole("option", { name }).click();
  };
  // no login (Thomas) → no toggle
  await pick(/Thomas Hoffmann/);
  await expect(page.getByTestId("tree-card-name")).toHaveText("Thomas Hoffmann");
  await expect(page.getByTestId("tree-sees-toggle")).toHaveCount(0);
  // Markus has a login
  await pick(/Markus Weber/);
  const toggle = page.getByTestId("tree-sees-toggle");
  await expect(toggle).toHaveText("Wen meiner Kontakte sieht Markus?");
  await toggle.click();
  const legend = page.getByTestId("tree-sees-legend");
  await expect(legend).toContainText("sieht Markus");
  await expect(legend).toContainText("hat Markus ausgeblendet (Reichweite 5 von 8)");
  await expect(page.getByTestId("tree-sees-extra")).toHaveText("Markus sieht 3 weitere Personen, auf die du keinen Zugriff hast.");
  await expect(node("p-lena")).toHaveAttribute("data-sees", "seen");
  await expect(node("p-helga")).toHaveAttribute("data-sees", "hidden");
  await expect(node("p-thomas")).not.toHaveAttribute("data-sees", /.+/);
  expect(radii).toContain("8"); // the tree at the viewer's maximum
  expect(sees).toBe(1);
  if (SHOTS) await page.screenshot({ path: `${SHOTS}/family-tree-sees.png` });
  // off again: marks gone
  await toggle.click();
  await expect(legend).toHaveCount(0);
  await expect(node("p-lena")).not.toHaveAttribute("data-sees", /.+/);
  // another person selected → mode ends
  await toggle.click();
  await expect(node("p-lena")).toHaveAttribute("data-sees", "seen");
  await pick(/Anja Brandt/);
  await expect(page.locator('[data-sees]')).toHaveCount(0);
  // own person: no toggle
  await pick(/Sabine Weber/);
  await expect(page.getByTestId("tree-sees-toggle")).toHaveCount(0);
});
