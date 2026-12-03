import { expect, test, type Page } from "@playwright/test";
import { familyState, mockFamily } from "./family-fixture";

// mocked routes may still be answering when a test ends → remove them so the next test starts clean
test.afterEach(async ({ page }) => { await page.unrouteAll({ behavior: "ignoreErrors" }); });

// Family edition screens against a mocked family API (e2e/family-fixture.ts): profile to-dos + "Meine Familie",
// family list/tree/person page, add person (+ points) and add relation, pet rule, date-of-death validation,
// "Wer bist du?". Runs with any backend (only /api/me + login are real). SHOTS=<dir> also writes 390px screenshots.
const SHOTS = process.env.SHOTS;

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
    await page.screenshot({ path: `${SHOTS}/family-${name}-${scheme}.png`, fullPage: false });
  }
  await page.emulateMedia({ colorScheme: "light" });
  await page.evaluate(() => document.documentElement.setAttribute("data-mui-color-scheme", "light")).catch(() => undefined);
}

test.use({ viewport: { width: 390, height: 844 } });

test("profile shows family to-dos and closest relatives; confirm removes the to-do", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/profile");
  await expect(page.getByTestId("family-person-name")).toContainText("Sabine Weber");
  await expect(page.getByTestId("family-todos")).toBeVisible();
  await expect(page.getByTestId("todo-unconfirmed_fact")).toBeVisible();
  await expect(page.getByTestId("my-family").getByTestId("relative")).toHaveCount(6); // 2 parents, partner, brother, 2 children
  await shot(page, "profile");
  await page.getByTestId("todo-confirm").click();
  await expect(page.getByTestId("todo-unconfirmed_fact")).toHaveCount(0);
  // bottom navigation: "Familie" and "Chat" next to "Spiel"
  await expect(page.getByRole("link", { name: "Familie" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Chat", exact: true })).toBeVisible();
});

test("family list groups by generation, pets hang at their owner, tree renders", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/family");
  await expect(page.getByTestId("family-row").first()).toBeVisible();
  await expect(page.getByText("Generation 1")).toBeVisible();
  // Bello is no list row of its own (only a chip at Finn) unless searched
  await expect(page.getByTestId("pet-chip")).toHaveText("Bello");
  await expect(page.getByTestId("family-row").filter({ hasText: "Haustier von" })).toHaveCount(0);
  await shot(page, "list");
  await page.getByTestId("family-search").fill("bel");
  await expect(page.getByTestId("family-row").filter({ hasText: "Haustier von Finn" })).toHaveCount(1);
  await page.goto("/family/tree");
  await expect(page.getByTestId("tree-node")).toHaveCount(17); // persons only (12 family + 5 tree extras), pets are labels
  await expect(page.locator('[data-node-id="p-finn"]').getByTestId("tree-pets")).toContainText("Bello");
  // reference = me: chips show the kinship relative to Sabine
  const node = (id: string) => page.locator(`[data-node-id="${id}"]`);
  await expect(node("p-thomas").getByTestId("tree-kin")).toHaveText("dein Bruder");
  await shot(page, "tree");
  // select Anja → every chip switches to Anja's view, card with "open" button
  await page.getByTestId("tree-search-btn").click();
  await page.getByTestId("tree-search").fill("Anja");
  await page.getByRole("option", { name: /Anja Brandt/ }).click();
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-selected", "p-anja");
  await expect(page.getByTestId("tree-card-name")).toHaveText("Anja Brandt");
  await expect(node("p-bernd").getByTestId("tree-kin")).toHaveText("Vater");
  await expect(node("p-klaus")).toHaveAttribute("data-cls", "affinal");
  await expect(page.getByTestId("tree-card-you")).toContainText("Cousine");
  await expect(page.getByTestId("tree-path").first()).toBeAttached(); // path Anja → me highlighted
  // social links of the selected person: friend Sabine, boss Klaus (unknown kinds ignored)
  await expect(page.getByTestId("tree-social")).toHaveCount(2);
  await expect(page.locator('[data-testid="tree-social"][data-kind="boss"]')).toHaveCount(1);
  await shot(page, "tree-selected");
  // tap on empty space → back to "me" as reference
  const empty = await page.getByTestId("family-tree").evaluate((el) => {
    const r = el.getBoundingClientRect();
    for (let y = r.top + 20; y < r.bottom - 160; y += 15) for (let x = r.left + 10; x < r.right - 60; x += 15) {
      const hit = document.elementFromPoint(x, y);
      if (hit && (hit === el || hit.tagName === "svg" || (hit.tagName === "path" && !hit.closest("[data-node-id]")))) return { x, y };
    }
    return null;
  });
  await page.mouse.click(empty!.x, empty!.y);
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-selected", "");
  await expect(node("p-bernd").getByTestId("tree-kin")).toHaveText("dein Onkel");
  // the card button opens the person page
  await node("p-thomas").click();
  await page.getByTestId("tree-card-open").click();
  await expect(page).toHaveURL(/\/family\/p-thomas$/);
});

test("tree: a dragged person stays where dropped, the others make room; Reset restores the layout", async ({ page }) => {
  const s = familyState();
  await login(page);
  await page.addInitScript(() => { // start without stored pins (once – the reload below must keep them)
    try { if (!sessionStorage.getItem("e2e_pins_cleared")) { for (const k of Object.keys(localStorage)) if (k.startsWith("tg_tree_pins:")) localStorage.removeItem(k); sessionStorage.setItem("e2e_pins_cleared", "1"); } } catch { /* ignore */ }
  });
  await mockFamily(page, s);
  await page.goto("/family/tree");
  const tree = page.getByTestId("family-tree");
  const node = (id: string) => page.locator(`[data-node-id="${id}"]`);
  await expect(node("p-thomas")).toBeVisible();
  const restT = await node("p-thomas").getAttribute("transform");
  const center = async (id: string) => { const b = (await node(id).locator("circle").first().boundingBox())!; return { x: b.x + b.width / 2, y: b.y + b.height / 2 }; };
  const from = await center("p-thomas");
  const to = { x: Math.min(330, Math.max(60, from.x + 70)), y: from.y + 150 };
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x + 10, from.y + 10, { steps: 3 });
  await page.mouse.move(to.x, to.y, { steps: 12 });
  await page.mouse.up();
  await expect(tree).toHaveAttribute("data-moving", "false", { timeout: 8000 });
  const dropped = await center("p-thomas");
  expect(Math.abs(dropped.x - to.x)).toBeLessThan(3);
  expect(Math.abs(dropped.y - to.y)).toBeLessThan(3);
  await expect(tree).toHaveAttribute("data-selected", ""); // a drag is no tap
  // nobody overlaps the pinned person after settling
  const overlaps = await page.evaluate(() => {
    const pos = [...document.querySelectorAll("[data-node-id]")].map((el) => { const m = /translate\(([-\d.]+),([-\d.]+)\)/.exec(el.getAttribute("transform") ?? "")!; return [+m[1], +m[2]]; });
    let n = 0;
    for (let i = 0; i < pos.length; i++) for (let j = i + 1; j < pos.length; j++) if (Math.abs(pos[i][0] - pos[j][0]) < 100 && Math.abs(pos[i][1] - pos[j][1]) < 100) n++;
    return n;
  });
  expect(overlaps).toBe(0);
  await shot(page, "tree-dragged");
  // the pin survives a reload (localStorage)
  await page.reload();
  await expect(node("p-thomas")).toBeVisible();
  expect(await node("p-thomas").getAttribute("transform")).not.toBe(restT);
  // Reset → back into the computed layout
  await page.getByTestId("tree-reset").click();
  await expect(tree).toHaveAttribute("data-moving", "false", { timeout: 8000 });
  await expect(node("p-thomas")).toHaveAttribute("transform", restT!);
  await shot(page, "tree-reset");
});

test("tree: socially linked families, singles and pets appear as clusters below the main tree", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/family/tree");
  const node = (id: string) => page.locator(`[data-node-id="${id}"]`);
  const xy = async (id: string) => { const m = /translate\(([-\d.]+),([-\d.]+)\)/.exec((await node(id).getAttribute("transform")) ?? "")!; return { x: +m[1], y: +m[2] }; };
  await expect(node("p-x-peter")).toBeAttached();
  // neighbour family: own cluster with label in a band below the main tree, under the person it is linked to (Sabine)
  await expect(page.locator('[data-testid="tree-group"][data-kind="family"]').getByTestId("tree-group-label")).toHaveText("Familie Schulz");
  expect((await xy("p-x-peter")).y).toBeGreaterThan((await xy("p-finn")).y);
  expect(Math.abs((await xy("p-x-peter")).x - (await xy("p-sabine")).x)).toBeLessThan(400);
  expect((await xy("p-x-jonas")).y).toBeGreaterThan((await xy("p-x-peter")).y);
  // single friend of Klaus → friends grid; Erika without any link → "others"; pets with their owners in every cluster
  await expect(page.locator('[data-testid="tree-group"][data-kind="friends"]')).toContainText("Freunde & Nachbarn");
  await expect(page.locator('[data-testid="tree-group"][data-kind="others"]')).toContainText("Weitere Personen");
  await expect(node("p-x-erika")).toBeAttached();
  await expect(node("p-x-gisela").getByTestId("tree-pets")).toContainText("Mieze");
  await expect(node("p-x-rolf").getByTestId("tree-pets")).toContainText("Hansi");
  // faint hint line Schulz → Sabine while nothing is selected
  await expect(page.getByTestId("tree-hints").locator("path")).toHaveCount(1);
  // drag the Schulz box by its label: the whole cluster moves by the same offset and stays there (pins), Reset restores it
  await page.evaluate(() => { for (const k of Object.keys(localStorage)) if (k.startsWith("tg_tree_pins:")) localStorage.removeItem(k); });
  await page.getByTestId("tree-fit").click();
  await page.waitForTimeout(700);
  const before = { peter: await xy("p-x-peter"), jonas: await xy("p-x-jonas"), sabine: await xy("p-sabine") };
  const lb = (await page.getByTestId("tree-group-label").filter({ hasText: "Familie Schulz" }).boundingBox())!;
  const g0 = { x: lb.x + lb.width / 2, y: lb.y + lb.height / 2 };
  await page.mouse.move(g0.x, g0.y);
  await page.mouse.down();
  await page.mouse.move(g0.x + 10, g0.y + 10, { steps: 3 });
  await page.mouse.move(g0.x + 40, g0.y + 120, { steps: 10 });
  await page.mouse.up();
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-moving", "false", { timeout: 8000 });
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-selected", ""); // a drag is no tap
  const after = { peter: await xy("p-x-peter"), jonas: await xy("p-x-jonas") };
  const dx = after.peter.x - before.peter.x, dy = after.peter.y - before.peter.y;
  expect(dy).toBeGreaterThan(60);
  expect(Math.abs(after.jonas.x - before.jonas.x - dx)).toBeLessThan(1);
  expect(Math.abs(after.jonas.y - before.jonas.y - dy)).toBeLessThan(1);
  await page.reload();
  await expect(node("p-x-peter")).toBeAttached();
  expect(Math.abs((await xy("p-x-peter")).y - after.peter.y)).toBeLessThan(1.5);
  await page.getByTestId("tree-reset").click();
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-moving", "false", { timeout: 8000 });
  expect(await xy("p-x-peter")).toEqual(before.peter);
  expect(await xy("p-sabine")).toEqual(before.sabine);
  // fit shows everything
  await page.getByTestId("tree-fit").click();
  await page.waitForTimeout(700);
  const box = (await page.getByTestId("family-tree").boundingBox())!;
  for (const id of ["p-x-erika", "p-x-rolf", "p-x-jonas", "p-helga", "p-finn"]) {
    const b = (await node(id).locator("circle").nth(1).boundingBox())!;
    expect(b.x).toBeGreaterThanOrEqual(box.x - 1); expect(b.x + b.width).toBeLessThanOrEqual(box.x + box.width + 1);
    expect(b.y).toBeGreaterThanOrEqual(box.y - 1); expect(b.y + b.height).toBeLessThanOrEqual(box.y + box.height + 1);
  }
  await shot(page, "tree-clusters");
  // select Peter via search: neighbour arc to Sabine, card, the hint line is hidden
  await page.getByTestId("tree-search-btn").click();
  await page.getByTestId("tree-search").fill("Peter");
  await page.getByRole("option", { name: /Peter Schulz/ }).click();
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-selected", "p-x-peter");
  await expect(page.getByTestId("tree-card-name")).toHaveText("Peter Schulz");
  await expect(page.locator('[data-testid="tree-social"][data-kind="neighbor"]')).toHaveCount(1);
  await expect(page.getByTestId("tree-hints")).toHaveAttribute("stroke-opacity", "0");
  await shot(page, "tree-clusters-selected");
  // ?select=<id> (person page link): opens with that person selected, kinship relative to them, card visible, centred
  await page.goto("/family/tree?select=p-anja");
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-selected", "p-anja");
  await expect(page.getByTestId("tree-card-name")).toHaveText("Anja Brandt");
  await expect(page.getByTestId("tree-card")).toBeVisible();
  await expect(node("p-bernd").getByTestId("tree-kin")).toHaveText("Vater");
  await page.waitForTimeout(700);
  const ab = (await node("p-anja").locator("circle").nth(1).boundingBox())!, tb = (await page.getByTestId("family-tree").boundingBox())!;
  expect(Math.abs(ab.x + ab.width / 2 - (tb.x + tb.width / 2))).toBeLessThan(30);
});

test("tree: a cluster dropped onto the main tree stays there, the persons it covered move out of the way (kept over a reload)", async ({ page }) => {
  const s = familyState();
  await login(page);
  await page.addInitScript(() => {
    try { if (!sessionStorage.getItem("e2e_pins_cleared")) { for (const k of Object.keys(localStorage)) if (k.startsWith("tg_tree_pins:")) localStorage.removeItem(k); sessionStorage.setItem("e2e_pins_cleared", "1"); } } catch { /* ignore */ }
  });
  await mockFamily(page, s);
  await page.goto("/family/tree");
  const tree = page.getByTestId("family-tree");
  const node = (id: string) => page.locator(`[data-node-id="${id}"]`);
  const xy = async (id: string) => { const m = /translate\(([-\d.]+),([-\d.]+)\)/.exec((await node(id).getAttribute("transform")) ?? "")!; return { x: +m[1], y: +m[2] }; };
  await expect(node("p-x-peter")).toBeAttached();
  await page.getByTestId("tree-fit").click();
  await page.waitForTimeout(700);
  const before = { peter: await xy("p-x-peter"), jonas: await xy("p-x-jonas") };
  // drag the "Familie Schulz" box by its label so that Peter lands on Sabine (in the main tree)
  const lb = (await page.getByTestId("tree-group-label").filter({ hasText: "Familie Schulz" }).boundingBox())!;
  const pc = (await node("p-x-peter").locator("circle").nth(1).boundingBox())!, sc = (await node("p-sabine").locator("circle").nth(1).boundingBox())!;
  const g0 = { x: lb.x + lb.width / 2, y: lb.y + lb.height / 2 };
  const d = { x: sc.x - pc.x, y: sc.y - pc.y };
  await page.mouse.move(g0.x, g0.y);
  await page.mouse.down();
  await page.mouse.move(g0.x + 10, g0.y + 10, { steps: 3 });
  await page.mouse.move(g0.x + d.x, g0.y + d.y, { steps: 14 });
  await page.mouse.up();
  await expect(tree).toHaveAttribute("data-moving", "false", { timeout: 10000 });
  const after = { peter: await xy("p-x-peter"), jonas: await xy("p-x-jonas") };
  // the dropped cluster stayed rigid where it was dropped
  expect(Math.abs((after.jonas.x - before.jonas.x) - (after.peter.x - before.peter.x))).toBeLessThan(1);
  expect(Math.abs((after.jonas.y - before.jonas.y) - (after.peter.y - before.peter.y))).toBeLessThan(1);
  expect(after.peter.y).toBeLessThan(before.peter.y - 40);
  const overlaps = async () => page.evaluate(() => {
    const pos = [...document.querySelectorAll("[data-node-id]")].map((el) => { const m = /translate\(([-\d.]+),([-\d.]+)\)/.exec(el.getAttribute("transform") ?? "")!; return [+m[1], +m[2]]; });
    let n = 0;
    for (let i = 0; i < pos.length; i++) for (let j = i + 1; j < pos.length; j++) if (Math.abs(pos[i][0] - pos[j][0]) < 100 && Math.abs(pos[i][1] - pos[j][1]) < 100) n++;
    return n;
  });
  expect(await overlaps()).toBe(0);
  // nobody inside the dropped box
  const inBox = await page.evaluate(() => {
    const g = [...document.querySelectorAll('[data-testid="tree-group"]')].find((x) => x.textContent?.includes("Familie Schulz"))!;
    const r = g.querySelector("rect")!.getBoundingClientRect();
    const members = new Set((g.getAttribute("data-ids") ?? "").split(","));
    return [...document.querySelectorAll<SVGGElement>("[data-node-id]")].filter((el) => {
      if (members.has(el.getAttribute("data-node-id")!)) return false;
      const c = el.querySelector("circle")!.getBoundingClientRect(), x = c.x + c.width / 2, y = c.y + c.height / 2;
      return x > r.left && x < r.right && y > r.top && y < r.bottom;
    }).length;
  });
  expect(inBox).toBe(0);
  await shot(page, "tree-cluster-dropped");
  await page.reload();
  await expect(node("p-x-peter")).toBeAttached();
  await expect(tree).toHaveAttribute("data-moving", "false", { timeout: 10000 });
  const re = await xy("p-x-peter");
  expect(Math.abs(re.x - after.peter.x)).toBeLessThan(2);
  expect(Math.abs(re.y - after.peter.y)).toBeLessThan(2);
  expect(await overlaps()).toBe(0);
});

test("tree: two parents of a common child without a partner edge sit side by side above their child", async ({ page }) => {
  const s = familyState();
  // Thomas marries Julia (in-law); Julia's parents Otto + Anna share her as child but have no partner edge.
  // Monika's parents Helga + Werner lose their partner edge too: they must still form one unit above Monika.
  s.persons.push(
    { id: "p-cp-julia", kind: "person", givenName: "Julia", surname: "Hoffmann", gender: "f", birthDate: "1985-02-11", generation: 2 },
    { id: "p-cp-otto", kind: "person", givenName: "Otto", surname: "Lindner", gender: "m", birthDate: "1956-06-01", generation: 1 },
    { id: "p-cp-anna", kind: "person", givenName: "Anna", surname: "Kraus", gender: "f", birthDate: "1958-09-15", generation: 1 },
  );
  s.relations.push(
    { id: "r-cp1", kind: "partner", aId: "p-thomas", bId: "p-cp-julia", married: true, status: "current" },
    { id: "r-cp2", kind: "parent", aId: "p-cp-otto", bId: "p-cp-julia" }, { id: "r-cp3", kind: "parent", aId: "p-cp-anna", bId: "p-cp-julia" },
  );
  s.relations = s.relations.filter((r) => r.id !== "r5");
  await login(page);
  await page.addInitScript(() => { try { for (const k of Object.keys(localStorage)) if (k.startsWith("tg_tree_pins:")) localStorage.removeItem(k); } catch { /* ignore */ } });
  await mockFamily(page, s);
  await page.goto("/family/tree");
  const node = (id: string) => page.locator(`[data-node-id="${id}"]`);
  const xy = async (id: string) => { const m = /translate\(([-\d.]+),([-\d.]+)\)/.exec((await node(id).getAttribute("transform")) ?? "")!; return { x: +m[1], y: +m[2] }; };
  await expect(node("p-cp-anna")).toBeAttached();
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-moving", "false", { timeout: 8000 });
  const pairAbove = async (a: string, b: string, child: string) => {
    const A = await xy(a), B = await xy(b), C = await xy(child);
    expect(A.y).toBe(B.y);
    expect(A.y).toBeLessThan(C.y);
    const gap = Math.abs(A.x - B.x);
    expect(gap).toBeGreaterThan(100); // no overlap …
    expect(gap).toBeLessThan(150);    // … but adjacent (one node slot)
    expect(Math.abs((A.x + B.x) / 2 - C.x)).toBeLessThan(200); // centred above the child, not at the row ends
  };
  await pairAbove("p-cp-otto", "p-cp-anna", "p-cp-julia");
  await pairAbove("p-helga", "p-werner", "p-monika");
  await shot(page, "tree-coparents");
});

test("person page shows relatives and stored relations", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/family/p-monika");
  await expect(page.getByTestId("family-person-name")).toContainText("Monika Hoffmann");
  await expect(page.getByTestId("kinship-chip").first()).toHaveText("deine Mutter");
  await expect(page.getByTestId("group-children")).toContainText("Sabine");
  await expect(page.getByTestId("relation-row").first()).toBeVisible();
  await shot(page, "person");
  // "Stammbaum" opens the tree with Monika selected (not re-rooted)
  await page.getByTestId("person-tree-link").click();
  await expect(page).toHaveURL(/\/family\/tree\?select=p-monika$/);
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-selected", "p-monika");
  await expect(page.getByTestId("tree-card-name")).toHaveText("Monika Hoffmann");
});

test("add person: 3 steps, duplicate hint, date of death not in the future, +150 points", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/profile");
  await page.getByTestId("add-person").click();
  const dlg = page.getByTestId("add-person-dialog");
  await dlg.getByTestId("person-given").fill("Lena");
  await expect(dlg.getByTestId("duplicate-hint")).toContainText("Lena Weber"); // "Meinst du …?"
  await dlg.getByTestId("person-given").fill("Gisela");
  await dlg.getByTestId("person-surname").fill("Weber");
  await page.keyboard.press("Escape"); // close the surname suggestions
  await dlg.getByTestId("gender-f").click();
  await shot(page, "add-person-1");
  await dlg.getByTestId("person-next").click();
  // "Gisela ist [Mutter] von Markus"; a woman: no male chips
  await expect(dlg.getByTestId("rel-father")).toHaveCount(0);
  await expect(dlg.getByTestId("rel-son")).toHaveCount(0);
  await dlg.getByTestId("rel-mother").click();
  await dlg.getByTestId("person-of").click();
  await page.getByRole("option", { name: /Markus Weber/ }).click();
  await expect(dlg.getByTestId("person-sentence")).toContainText("Gisela Weber ist die Mutter von Markus Weber");
  await shot(page, "add-person-2");
  await dlg.getByTestId("person-next").click();
  // dates: one text field each (PartialDateField, precision from the input); a year in the future blocks saving
  await dlg.getByTestId("person-death-input").fill(String(new Date().getFullYear() + 1));
  await expect(dlg.getByTestId("person-save")).toBeDisabled();
  await dlg.getByTestId("person-death-clear").click();
  await dlg.getByTestId("person-birth-input").fill("11.4.1959");
  await expect(dlg.getByTestId("person-birth-readout")).toContainText("11. April 1959");
  await dlg.getByTestId("person-profession").fill("Floristin");
  await page.keyboard.press("Escape");
  await shot(page, "add-person-3");
  await dlg.getByTestId("person-save").click();
  await expect(page.getByText("+150 Punkte")).toBeVisible();
  await expect(dlg.getByTestId("person-created")).toBeVisible(); // → "more relations" step
  await dlg.getByTestId("person-done").click();
  await expect(dlg).toHaveCount(0);
  const gisela = s.persons.find((p) => p.givenName === "Gisela")!;
  expect(s.relations.some((r) => r.kind === "parent" && r.aId === gisela.id && r.bId === "p-markus")).toBe(true);
});

test("nickname: add person with nickname (shown by default), card shows the real name, edit clears it", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/profile");
  await page.getByTestId("add-person").click();
  const dlg = page.getByTestId("add-person-dialog");
  await dlg.getByTestId("person-given").fill("Wilhelm");
  // "show by default" needs a nickname
  await expect(dlg.getByTestId("person-show-nickname").locator("input")).toBeDisabled();
  await dlg.getByTestId("person-nickname").fill("Willi");
  await dlg.getByTestId("person-show-nickname").locator("input").check();
  await dlg.getByTestId("person-surname").fill("Habelt");
  await page.keyboard.press("Escape");
  await dlg.getByTestId("gender-m").click();
  await dlg.getByTestId("person-next").click();
  await dlg.getByTestId("rel-father").click();
  await dlg.getByTestId("person-of").click();
  await page.getByRole("option", { name: /Markus Weber/ }).click();
  // displayed like the server's name: nickname instead of the given name
  await expect(dlg.getByTestId("person-sentence")).toContainText("Willi Habelt");
  await dlg.getByTestId("person-next").click();
  await dlg.getByTestId("person-save").click();
  await expect(dlg.getByTestId("person-created")).toBeVisible();
  expect(s.personBody).toMatchObject({ givenName: "Wilhelm", nickname: "Willi", showNickname: true, surname: "Habelt" });
  await dlg.getByTestId("person-done").click();
  const id = s.persons.find((p) => p.givenName === "Wilhelm")!.id;

  await page.goto(`/family/${id}`);
  await expect(page.getByTestId("family-person-name")).toContainText("Willi Habelt");
  await expect(page.getByTestId("family-person-nickname")).toHaveText("eigentlich Wilhelm");
  // not shown by default → "genannt Willi" under the real name
  await page.getByTestId("person-edit").click();
  const form = page.getByTestId("family-person-form");
  await expect(form.getByTestId("person-nickname")).toHaveValue("Willi");
  await form.getByTestId("person-show-nickname").locator("input").uncheck();
  await form.getByTestId("person-form-save").click();
  await expect(page.getByTestId("family-person-name")).toContainText("Wilhelm Habelt");
  await expect(page.getByTestId("family-person-nickname")).toHaveText("genannt Willi");
  expect(s.personBody).toMatchObject({ nickname: "Willi", showNickname: false });
  // clearing the nickname: "" in the body, line gone, switch disabled again
  await page.getByTestId("person-edit").click();
  await form.getByTestId("person-nickname").fill("");
  await expect(form.getByTestId("person-show-nickname").locator("input")).toBeDisabled();
  await form.getByTestId("person-form-save").click();
  await expect(page.getByTestId("family-person-name")).toContainText("Wilhelm Habelt");
  await expect(page.getByTestId("family-person-nickname")).toHaveCount(0);
  expect(s.personBody).toMatchObject({ nickname: "", showNickname: false });
});

test("add person: several relations in one go, derived ones are checked off", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/profile");
  await page.getByTestId("add-person").click();
  const dlg = page.getByTestId("add-person-dialog");
  await dlg.getByTestId("person-given").fill("Jana");
  await dlg.getByTestId("person-surname").fill("Hoffmann");
  await page.keyboard.press("Escape");
  await dlg.getByTestId("gender-f").click();
  await dlg.getByTestId("person-next").click();
  // first relation: Jana is Monika's daughter
  await dlg.getByTestId("rel-daughter").click();
  await dlg.getByTestId("person-of").click();
  await page.getByRole("option", { name: /Monika Hoffmann/ }).click();
  await expect(dlg.getByTestId("person-next")).toHaveText("Weitere Details ergänzen"); // no "save now" in step 2
  await expect(dlg.getByTestId("person-save-now")).toHaveCount(0);
  await dlg.getByTestId("person-next").click();
  await dlg.getByTestId("person-save").click();
  await expect(page.getByText("+150 Punkte")).toBeVisible();
  const more = dlg.getByTestId("person-more");
  await expect(more.getByTestId("person-created")).toContainText("Jana Hoffmann");
  await expect(dlg.getByRole("heading", { level: 2 })).toHaveText("Weitere Beziehungen für Jana Hoffmann");
  await expect(more.getByTestId("existing-rel")).toHaveCount(1);
  // the mother is recorded → chip checked off and disabled
  await expect(more.getByTestId("rel-mother")).toHaveAttribute("data-done", "true");
  await expect(more.getByTestId("rel-mother").getByTestId("rel-done-icon")).toBeVisible();
  // second relation: father Klaus; Monika is offered with a check ("Mutter (ergibt sich bereits)") but not selectable
  await more.getByTestId("rel-father").click();
  await more.getByTestId("relation-other").click();
  const monika = page.getByRole("option", { name: /Monika Hoffmann/ });
  await expect(monika).toContainText("Mutter (ergibt sich bereits)");
  await expect(monika).toHaveAttribute("aria-disabled", "true");
  await page.getByRole("option", { name: /Klaus Hoffmann/ }).click();
  await expect(more.getByTestId("relation-sentence")).toContainText("Klaus Hoffmann ist der Vater von Jana Hoffmann");
  await dlg.getByTestId("relation-save").click();
  await expect(page.getByText("Danke! +50 Punkte")).toBeVisible();
  await expect(more.getByTestId("relation-added-row")).toHaveCount(1);
  await expect(more.getByTestId("rel-father")).toHaveAttribute("data-done", "true"); // both parents now
  await expect(more.getByTestId("relation-disabled-hint")).toContainText("Beide Eltern");
  // siblings follow from the parents: Sabine and Thomas are checked off as sisters/brothers
  await more.getByTestId("rel-brother").click();
  await more.getByTestId("relation-other").click();
  const thomas = page.getByRole("option", { name: /Thomas Hoffmann/ });
  await expect(thomas).toContainText("Bruder (ergibt sich bereits)");
  await expect(thomas).toHaveAttribute("aria-disabled", "true");
  await expect(page.getByRole("option", { name: /Sabine Weber/ })).toHaveAttribute("aria-disabled", "true");
  await expect(page.getByRole("option", { name: /Anja Brandt/ })).not.toHaveAttribute("aria-disabled", "true");
  await thomas.scrollIntoViewIfNeeded();
  await shot(page, "add-person-more");
  await page.keyboard.press("Escape");
  // third relation: godmother Ute
  await more.getByTestId("rel-godmother").click();
  await more.getByTestId("relation-other").click();
  await page.getByRole("option", { name: /Ute Brandt/ }).click();
  await dlg.getByTestId("relation-save").click();
  await expect(more.getByTestId("relation-added-row")).toHaveCount(2);
  await expect(more.getByTestId("existing-rel")).toHaveCount(3);
  await shot(page, "add-person-more-2");
  // successful adds don't count as unsaved input: Escape closes without asking
  await page.keyboard.press("Escape");
  await expect(page.getByTestId("discard-dialog")).toHaveCount(0);
  await expect(dlg).toHaveCount(0);
  const jana = s.persons.find((p) => p.givenName === "Jana")!;
  expect(s.relations.filter((r) => r.bId === jana.id && r.kind === "parent").map((r) => r.aId).sort()).toEqual(["p-klaus", "p-monika"]);
  expect(s.relations.some((r) => r.kind === "godparent" && r.aId === "p-ute" && r.bId === jana.id)).toBe(true);
});

test("pets: only owners as relation, no gender/profession fields", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/family");
  await expect(page.getByTestId("family-show-tree")).toHaveAttribute("href", "/family/tree");
  await page.getByTestId("family-add-missing").click(); // the box button opens the same dialog as the FAB
  const dlg = page.getByTestId("add-person-dialog");
  await dlg.getByTestId("kind-pet").click();
  await expect(dlg.getByTestId("family-gender")).toHaveCount(0);
  await dlg.getByTestId("person-given").fill("Minka");
  await dlg.getByTestId("person-species").fill("Katze");
  await dlg.getByTestId("person-next").click();
  await expect(dlg.getByTestId("rel-mother")).toHaveCount(0); // no kinship chips for pets
  await dlg.getByTestId("person-of").click();
  await page.getByRole("option", { name: /Monika Hoffmann/ }).click();
  await dlg.getByTestId("person-next").click();
  await expect(dlg.getByTestId("person-profession")).toHaveCount(0);
  await expect(dlg.getByTestId("person-residence")).toHaveCount(0);
  await dlg.getByTestId("person-save").click();
  await expect(dlg).toHaveCount(0);
  expect(s.relations.some((r) => r.kind === "owner" && r.aId === "p-monika")).toBe(true);
  // AddRelation on a pet offers only "owner"
  await page.goto("/family/p-bello");
  await page.getByTestId("add-relation").click();
  const rd = page.getByTestId("add-relation-dialog");
  await expect(rd.getByTestId("rel-owner")).toBeVisible();
  await expect(rd.getByTestId("rel-mother")).toHaveCount(0);
});

test("add relation from the person page awards +50", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/family/p-anja");
  await page.getByTestId("add-relation").click();
  const dlg = page.getByTestId("add-relation-dialog");
  await dlg.getByTestId("rel-godmother").click();
  await dlg.getByTestId("relation-other").click();
  await page.getByRole("option", { name: /Monika Hoffmann/ }).click();
  await expect(dlg.getByTestId("relation-sentence")).toContainText("Monika Hoffmann ist die Patentante von Anja Brandt");
  await shot(page, "add-relation");
  await dlg.getByTestId("relation-save").click();
  await expect(page.getByText("Danke! +50 Punkte")).toBeVisible();
});

test("person page: add a missing relative, already linked to the person", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/family/p-anja");
  await page.getByTestId("person-add-missing").click();
  const dlg = page.getByTestId("add-person-dialog");
  await dlg.getByTestId("person-given").fill("Erika");
  await dlg.getByTestId("person-next").click();
  await dlg.getByTestId("rel-daughter").click();
  await expect(dlg.getByTestId("person-sentence")).toContainText("Anja Brandt");
});

test("first login: 'Wer bist du?' picker", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s, { personId: null });
  await page.goto("/");
  await expect(page).toHaveURL(/\/profile\/edit/);
  await expect(page.getByTestId("who-are-you")).toBeVisible();
  await expect(page.getByTestId("who-candidate").first()).toBeVisible();
  await shot(page, "who");
  await page.getByTestId("who-new").click();
  await expect(page.getByTestId("who-given")).toHaveValue("Sabine");
});

test("family reveal card: kinship chip, facts, 'Deine Wahl' sentence, links to /family", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  const now = Date.now();
  await page.route("**/api/game/next", (r) => r.fulfill({ contentType: "application/json", body: JSON.stringify({
    id: "q-fam-1", kind: "auto", template: "fam_kinship_person", category: "personal", textDe: "Wer ist die Großtante von Lena Weber?", textEn: "Who is Lena Weber's great-aunt?",
    options: [{ de: "Ute Brandt", en: "Ute Brandt" }, { de: "Anja Brandt", en: "Anja Brandt" }, { de: "Monika Hoffmann", en: "Monika Hoffmann" }, { de: "Helga Brandt", en: "Helga Brandt" }],
    difficulty: 3, isQotd: false, expiresAt: new Date(now + 60_000).toISOString(), issuedAt: new Date(now).toISOString(), remainingMs: 60_000 }) }));
  await page.route("**/api/game/shown", (r) => r.fulfill({ contentType: "application/json", body: '{"set":true}' }));
  await page.route("**/api/game/answer", async (r) => {
    const me = await (await page.request.get("/api/me")).json();
    await r.fulfill({ contentType: "application/json", body: JSON.stringify({
      correct: false, skipped: false, correctIndex: 0, chosenIndex: 1, points: 0, basePoints: 30, dailyBonus: 0, answeredToday: 1, qotdBonus: 0, combo: 0,
      streakDays: 1, level: me.level, levelUp: false, creditEarned: false, credits: 0, creditProgress: 0, correctTotal: 0, ownQuestions: 0, createBlocked: false,
      totalPoints: me.stats.points,
      reveal: { personId: "p-ute", name: "Ute Brandt", kinship: "deine Patentante", kinshipEn: "your godmother", relation: "Großtante von Lena Weber",
        relationEn: "great-aunt of Lena Weber", born: "1960", residence: "Göttingen", profession: "Apothekerin", maidenName: "Sommer",
        partner: "⚭ Bernd Brandt, 1984" },
      chosen: { personId: "p-anja", name: "Anja Brandt", explainDe: "Anja Brandt ist die Cousine von Lenas Mutter.", explainEn: "Anja Brandt is Lena's mother's cousin." },
    }) });
  });
  await page.goto("/play");
  await page.getByTestId("option-1").click();
  await expect(page.getByTestId("result")).toBeVisible();
  await expect(page.getByTestId("reveal-kinship")).toHaveText("deine Patentante");
  await expect(page.getByTestId("family-reveal")).toContainText("Großtante von Lena Weber");
  await expect(page.getByTestId("reveal-chosen")).toContainText("Anja Brandt ist die Cousine von Lenas Mutter.");
  await expect(page.getByTestId("card-profile-link")).toHaveAttribute("href", "/family/p-ute");
  await shot(page, "reveal");
});

test("family reveal highlights the asked fact; answers missing on the card are named", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  const now = Date.now();
  const me = await (await page.request.get("/api/me")).json();
  let q: { template: string; textDe: string; options: string[] } = { template: "", textDe: "", options: [] };
  let reveal: object = {};
  await page.route("**/api/game/next", (r) => r.fulfill({ json: {
    id: crypto.randomUUID(), kind: "auto", template: q.template, textDe: q.textDe, textEn: q.textDe, options: q.options.map((o) => ({ de: o, en: o })),
    difficulty: 2, isQotd: false, expiresAt: new Date(now + 3_600_000).toISOString(), issuedAt: new Date().toISOString(), remainingMs: 60_000 } }));
  await page.route("**/api/game/shown", (r) => r.fulfill({ json: { set: true } }));
  await page.route("**/api/game/answer", (r) => r.fulfill({ json: {
    correct: false, skipped: false, correctIndex: 0, chosenIndex: 1, points: 0, basePoints: 0, dailyBonus: 0, answeredToday: 1, qotdBonus: 0, combo: 0,
    streakDays: 1, level: me.level, levelUp: false, creditEarned: false, credits: 0, creditProgress: 0, correctTotal: 0, ownQuestions: 0,
    createBlocked: false, totalPoints: me.stats.points, reveal } }));
  // church wedding: the partner line names the asked wedding and is highlighted – no extra "correct answer" box
  q = { template: "fam_wedding_year_church", textDe: "In welchem Jahr haben Monika Hoffmann und Klaus Hoffmann kirchlich geheiratet?", options: ["1978", "1975", "1981", "1983"] };
  reveal = { personId: "p-monika", name: "Monika Hoffmann", born: "1955", partner: "⚭ Klaus Hoffmann, 1978", wedding: "church", highlight: "partner" };
  await page.goto("/play");
  await page.getByTestId("option-1").click();
  await expect(page.getByTestId("reveal-highlight")).toHaveAttribute("data-highlight", "partner");
  await expect(page.getByTestId("reveal-highlight")).toHaveText("Klaus Hoffmann, 1978 · kirchlich");
  await expect(page.getByTestId("reveal-correct-answer")).toHaveCount(0);
  await shot(page, "reveal-wedding");
  // generation (not on the regular card) comes with the reveal
  q = { template: "fam_generation", textDe: "Zu welcher Generation gehört Monika Hoffmann?", options: ["Generation der Eltern", "Generation der Kinder", "Generation der Großeltern", "Generation der Urgroßeltern"] };
  reveal = { personId: "p-monika", name: "Monika Hoffmann", born: "1955", generation: "Generation der Eltern", generationEn: "parents' generation", highlight: "generation" };
  await page.goto("/play");
  await page.getByTestId("option-1").click();
  await expect(page.getByTestId("reveal-highlight")).toHaveText("Generation der Eltern");
  // count question: the subject's card can't show the number → named explicitly (plus the proof list)
  q = { template: "fam_count_children", textDe: "Wie viele Kinder hat Monika Hoffmann?", options: ["3", "2", "4", "5"] };
  reveal = { personId: "p-monika", name: "Monika Hoffmann", born: "1955", people: [{ id: "p-sabine", name: "Sabine Weber" }, { id: "p-thomas", name: "Thomas Hoffmann" }, { id: "p-daniel", name: "Daniel Vogt" }] };
  await page.goto("/play");
  await page.getByTestId("option-1").click();
  await expect(page.getByTestId("reveal-correct-answer")).toContainText("3");
  await expect(page.getByTestId("reveal-proof")).toContainText("Daniel Vogt");
  await expect(page.getByTestId("reveal-highlight")).toHaveCount(0);
});

test("person page: edit a partner relation's wedding dates (no future dates)", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/family/p-monika");
  const row = page.getByTestId("relation-row").filter({ hasText: "Klaus Hoffmann" });
  await expect(row).toContainText("standesamtlich");
  // every relation between two persons can be edited (its type at least)
  await expect(page.getByTestId("relation-row").filter({ hasText: "Helga Brandt" }).getByTestId("relation-edit")).toHaveCount(1);
  await row.getByTestId("relation-edit").click();
  const dlg = page.getByTestId("relation-edit-dialog");
  await expect(dlg.getByTestId("edit-rel-married")).toHaveClass(/MuiChip-filled/);
  await expect(dlg.getByTestId("wedding-civil")).toHaveValue("1978-05-12");
  await dlg.getByTestId("wedding-church").fill("2999-01-01");
  await expect(dlg.getByTestId("wedding-save")).toBeDisabled();
  await dlg.getByTestId("wedding-church").fill("1979-06-23");
  await shot(page, "relation-edit");
  await dlg.getByTestId("wedding-save").click();
  await expect(dlg).toHaveCount(0);
  await expect(row).toContainText("1979");
  expect(s.relations.find((r) => r.id === "r6")?.churchDate).toBe("1979-06-23");
  // "was in a relationship with" (former, not married) clears the dates
  await row.getByTestId("relation-edit").click();
  await dlg.getByTestId("edit-rel-wasPartner").click();
  await expect(dlg.getByTestId("wedding-civil")).toHaveCount(0);
  await dlg.getByTestId("wedding-save").click();
  await expect(dlg).toHaveCount(0);
  const r6 = s.relations.find((r) => r.id === "r6")!;
  expect([r6.married, r6.status, r6.civilDate, r6.churchDate]).toEqual([false, "former", null, null]);
});

for (const width of [360, 390]) {
  test(`family bottom navigation shows 5 items at ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    const s = familyState();
    await login(page);
    await mockFamily(page, s);
    await page.goto("/family");
    const nav = page.locator(".MuiBottomNavigation-root");
    const items = nav.locator("a");
    await expect(items).toHaveCount(5);
    // order: Start | Spiel | Familie | Chat | Profil (play, 1:1, leaderboard and questions live in the game hub);
    // no company item in family tenants
    await expect(items).toHaveText(["Start", "Spiel", "Familie", "Chat", "Profil"]);
    await expect(nav.getByRole("link", { name: "Firma" })).toHaveCount(0);
    // every label fits: no item overflows, no horizontal page scroll
    const overflow = await items.evaluateAll((els) => els.map((e) => {
      const label = e.querySelector(".MuiBottomNavigationAction-label") as HTMLElement;
      return label.scrollWidth > label.clientWidth + 1 || e.getBoundingClientRect().right > window.innerWidth + 1;
    }));
    expect(overflow).toEqual([false, false, false, false, false]);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/family-nav-${width}.png` });
  });
}

test("wedding to-dos: yes opens the dates dialog (known date prefilled), no records 'not applicable'", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  // extra to-dos (registered after the fixture → takes precedence for this URL)
  await page.route("**/api/family/todos", (route) => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ count: 2, items: [
    { kind: "wedding_church", relationId: "r5", personId: "p-helga", personName: "Helga Brandt & Werner Brandt", action: "wedding_yesno", notRecord: "wedding",
      preset: { which: "church", civilDate: "1952-05-01", churchDate: null } },
    { kind: "wedding_civil", relationId: "r7", personId: "p-bernd", personName: "Bernd & Ute", action: "wedding_yesno", notRecord: "wedding",
      preset: { which: "civil", civilDate: null, churchDate: null } }] }) }));
  await page.goto("/profile");
  await expect(page.getByText("Haben Helga Brandt & Werner Brandt kirchlich geheiratet?")).toBeVisible();
  await page.getByTestId("todo-wedding-yes").first().click();
  const dlg = page.getByTestId("relation-edit-dialog");
  await expect(dlg).toContainText("Helga Brandt & Werner Brandt");
  await expect(dlg.getByTestId("relation-married")).toHaveCount(0); // dates only
  await expect(dlg.getByTestId("wedding-civil")).toHaveValue("1952-05-01"); // known date prefilled
  await dlg.getByTestId("wedding-church").fill("1952-05-05");
  await dlg.getByTestId("wedding-save").click();
  await expect(dlg).toHaveCount(0);
  expect(s.relations.find((r) => r.id === "r5")?.churchDate).toBe("1952-05-05");
  // "Nein / keine Angabe" on the civil question → noCivil
  await page.getByTestId("todo-wedding-no").last().click();
  await expect.poll(() => (s.relations.find((r) => r.id === "r7") as { noCivil?: boolean } | undefined)?.noCivil).toBe(true);
});

test("tree on a phone: zooming in collapses the header, the handle brings it back", async ({ page }) => {
  await login(page);
  await mockFamily(page, familyState());
  await page.goto("/family/tree");
  const header = page.getByTestId("tree-header");
  await expect(page.getByTestId("tree-back")).toBeVisible();
  await expect(header).toHaveAttribute("data-collapsed", "false");
  // panning alone keeps it
  const box = (await page.getByTestId("family-tree").boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width / 2 + 60, box.y + box.height / 2 + 40, { steps: 5 });
  await page.mouse.up();
  await expect(header).toHaveAttribute("data-collapsed", "false");
  await page.getByTestId("tree-zoom-in").click();
  await expect(header).toHaveAttribute("data-collapsed", "true");
  await expect(page.getByTestId("tree-back")).toBeHidden();
  await page.getByTestId("tree-header-expand").click();
  await expect(header).toHaveAttribute("data-collapsed", "false");
  await expect(page.getByTestId("tree-back")).toBeVisible();
  await shot(page, "tree-header");
});

test.describe("desktop", () => {
  test.use({ isMobile: false, hasTouch: false, viewport: { width: 1280, height: 800 } });
  test("family page focuses the search", async ({ page }) => {
    await login(page);
    await mockFamily(page, familyState());
    await page.goto("/family");
    await expect(page.getByTestId("family-search")).toBeFocused();
  });
});

test("tree keyboard: arrows pan, +/- zoom, 9 shows all, 0 home", async ({ page }) => {
  await login(page);
  await mockFamily(page, familyState());
  await page.goto("/family/tree");
  await expect(page.getByTestId("family-tree")).toHaveAttribute("data-moving", "false", { timeout: 8000 });
  const cam = async () => {
    const m = /translate\(([-\d.]+),([-\d.]+)\) scale\(([-\d.]+)\)/.exec((await page.locator('[data-testid="family-tree"] svg > g').first().getAttribute("transform")) ?? "")!;
    return { x: +m[1], y: +m[2], k: +m[3] };
  };
  const settle = () => page.waitForTimeout(450);
  const c0 = await cam();
  await page.keyboard.press("ArrowRight"); await settle();
  expect((await cam()).x).toBeLessThan(c0.x - 20); // content moves left = view moves right
  await page.keyboard.press("ArrowDown"); await settle();
  expect((await cam()).y).toBeLessThan(c0.y - 20);
  const k1 = (await cam()).k;
  await page.keyboard.press("+"); await settle();
  expect((await cam()).k).toBeGreaterThan(k1 * 1.1);
  await page.keyboard.press("-"); await settle();
  expect(Math.abs((await cam()).k - k1)).toBeLessThan(0.02);
  await page.keyboard.press("9"); await settle();
  const fitted = await cam();
  await page.getByTestId("tree-fit").click(); await settle();
  expect(Math.abs((await cam()).k - fitted.k)).toBeLessThan(0.01);
  // 0 = home (reset button's view)
  await page.keyboard.press("0"); await settle();
  const home = await cam();
  await page.getByTestId("tree-reset").click(); await settle();
  expect(Math.abs((await cam()).k - home.k)).toBeLessThan(0.01);
  // typing in an input must not move the tree
  await page.evaluate(() => { const i = document.createElement("input"); i.id = "kbd-probe"; document.body.appendChild(i); i.focus(); });
  const before = await cam();
  await page.keyboard.press("ArrowLeft"); await settle();
  expect((await cam()).x).toBeCloseTo(before.x, 0);
});

test("key /: tree opens its search, other pages the person search → person in the tree", async ({ page }) => {
  await login(page);
  await mockFamily(page, familyState());
  await page.goto("/family/tree");
  await expect(page.getByTestId("family-tree")).toBeVisible();
  await page.keyboard.press("/");
  await expect(page.getByTestId("tree-search")).toBeFocused();
  await page.goto("/family");
  await expect(page.getByTestId("family-search")).toBeVisible();
  await page.locator("body").click({ position: { x: 5, y: 5 } }); // leave the (desktop-focused) search field
  await page.keyboard.press("/");
  const input = page.getByTestId("person-search");
  await expect(input).toBeFocused();
  await input.fill("Monika");
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/family\/tree\?select=p-monika/);
});
