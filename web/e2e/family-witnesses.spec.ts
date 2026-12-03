import { expect, test, type Page } from "@playwright/test";
import { familyState, mockFamily } from "./family-fixture";

// Wedding witnesses (Trauzeug:innen) + godparent/witness links in the tree + the "Weitere Beziehungen" toggle,
// against the mocked family API (e2e/family-fixture.ts).
test.afterEach(async ({ page }) => { await page.unrouteAll({ behavior: "ignoreErrors" }); });
test.use({ viewport: { width: 390, height: 844 } });

async function login(page: Page) {
  const users = await (await page.request.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await page.request.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); sessionStorage.setItem("tg_family_landed", "1"); } catch { /* ignore */ } });
}

test("person page: pick up to 4 wedding witnesses (no spouses, no pets), shown in the relation row", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/family/p-monika");
  const row = page.getByTestId("relation-row").filter({ hasText: "Klaus Hoffmann" });
  await row.getByTestId("relation-edit").click();
  const dlg = page.getByTestId("relation-edit-dialog");
  const picker = dlg.getByTestId("witness-picker");
  await expect(picker).toBeVisible();
  // the spouses and pets are no options
  await picker.fill("Klaus");
  await expect(page.getByTestId("witness-option")).toHaveCount(0);
  await picker.fill("Bello");
  await expect(page.getByTestId("witness-option")).toHaveCount(0);
  for (const n of ["Bernd", "Ute", "Thomas", "Anja"]) {
    await picker.fill(n);
    await page.getByTestId("witness-option").filter({ hasText: n }).first().click();
  }
  await expect(dlg.getByTestId("witness-chip")).toHaveCount(4);
  // full: further options are disabled
  await picker.fill("Helga");
  await expect(page.getByTestId("witness-option").first()).toHaveAttribute("aria-disabled", "true");
  await expect(dlg).toContainText("Mehr als 4");
  await picker.press("Escape");
  await dlg.getByTestId("wedding-save").click();
  await expect(dlg).toHaveCount(0);
  expect(s.relations.find((r) => r.id === "r6")?.witnesses).toEqual(["p-bernd", "p-ute", "p-thomas", "p-anja"]);
  await expect(row).toContainText("Trauzeug:innen: Bernd Brandt, Ute Brandt, Thomas Hoffmann, Anja Brandt");
  // a relationship that is not a marriage has no witness picker
  await row.getByTestId("relation-edit").click();
  await dlg.getByTestId("edit-rel-partner").click();
  await expect(dlg.getByTestId("witness-picker")).toHaveCount(0);
});

test("tree: godparent and wedding-witness links of the selected person; 'Weitere Beziehungen' hides them (persisted)", async ({ page }) => {
  const s = familyState();
  s.relations.find((r) => r.id === "r6")!.witnesses = ["p-ute", "p-bernd"];
  await login(page);
  await mockFamily(page, s);
  await page.goto("/family/tree?select=p-monika");
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-selected", "p-monika");
  // Monika (spouse): Ute = Trauzeugin, Bernd = Trauzeuge
  const lbl = (kind: string) => page.locator(`[data-testid="tree-social-label"][data-kind="${kind}"]`);
  await expect(lbl("witness")).toHaveCount(2);
  await expect(lbl("witness").filter({ hasText: "Trauzeugin" })).toHaveCount(1);
  await expect(lbl("witness").filter({ hasText: /Trauzeuge$/ })).toHaveCount(1);
  // Ute: godmother of Sabine ("Patenkind" from her view) and witness at Monika's and Klaus' wedding
  await page.goto("/family/tree?select=p-ute");
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-selected", "p-ute");
  await expect(lbl("godchild")).toHaveText(/Patenkind/);
  await expect(lbl("witnessOf")).toHaveCount(2);
  await expect(lbl("witnessOf").first()).toHaveText(/Trauzeugin bei/);
  // Sabine: Ute is her Patentante
  await page.goto("/family/tree?select=p-sabine");
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-selected", "p-sabine");
  await expect(lbl("godparent")).toHaveText(/Patentante/);
  // position of a node once the layout has settled (selection changes animate the nodes)
  const xy = async () => {
    await expect(page.getByTestId("family-tree")).toHaveAttribute("data-moving", "false", { timeout: 8000 });
    await page.waitForTimeout(300);
    return page.locator('[data-node-id="p-ute"]').getAttribute("transform");
  };
  const before = await xy();
  // on (default): everybody's dashed links (Ute's witness links to Monika/Klaus are not Sabine's)
  const toggle = page.getByTestId("tree-more-toggle");
  await expect(toggle).toHaveAttribute("data-on", "true");
  await expect(toggle).toContainText("Weitere Beziehungen");
  await expect(page.getByTestId("tree-social-all").locator("path")).not.toHaveCount(0);
  // off: only the selected person's links (always shown), same layout; the choice survives a reload
  await toggle.click();
  await expect(toggle).toHaveAttribute("data-on", "false");
  await expect(page.getByTestId("tree-social-all").locator("path")).toHaveCount(0);
  await expect(lbl("godparent")).toHaveCount(1);
  expect(await xy()).toBe(before);
  await page.reload();
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-selected", "p-sabine");
  await expect(page.getByTestId("tree-more-toggle")).toHaveAttribute("data-on", "false");
  await expect(lbl("godparent")).toHaveCount(1);
  await page.getByTestId("tree-more-toggle").click();
  await expect(page.getByTestId("tree-social-all").locator("path")).not.toHaveCount(0);
});

test("tree: opened for a person (?select=) starts readable around them, not zoomed out to the whole tree", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/family/tree?select=p-monika");
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-selected", "p-monika");
  await page.waitForTimeout(900);
  const sel = (await page.locator('[data-node-id="p-monika"] circle').nth(1).boundingBox())!;
  await page.goto("/family/tree");
  await expect(page.locator('[data-node-id="p-monika"]')).toBeAttached();
  await page.waitForTimeout(500);
  const all = (await page.locator('[data-node-id="p-monika"] circle').nth(1).boundingBox())!;
  expect(sel.width).toBeGreaterThan(all.width * 1.2); // closer than the whole-tree view
  const box = (await page.getByTestId("family-tree").boundingBox())!;
  expect(sel.x).toBeGreaterThan(box.x); expect(sel.x + sel.width).toBeLessThan(box.x + box.width); // on screen
});
