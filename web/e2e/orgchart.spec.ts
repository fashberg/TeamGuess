import { expect, test, type Page } from "@playwright/test";

// Company page + org chart in the local demo company "hillcrest" (DEMO_TENANTS=hillcrest:company:paper; 26 people,
// 10 departments, Gordon Pettibone → Victor Lindqvist → Margaret Okafor → Eleanor Hillcrest). SHOTS=<dir> writes screenshots.
const SHOTS = process.env.SHOTS;
const TENANT = "hillcrest";

interface ChartPerson { id: string; name: string; managerId: string | null }

async function login(page: Page, name = "Rosie Delacroix") {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  const users = await (await page.request.get(`/api/auth/dev/users?tenant=${TENANT}&q=${encodeURIComponent(name)}`)).json();
  test.skip(!users.users?.length, `local demo tenant ${TENANT} missing`);
  expect((await page.request.post("/api/auth/dev/login", { data: { tenant: TENANT, userId: users.users[0].id } })).ok()).toBeTruthy();
}

async function chartPeople(page: Page): Promise<ChartPerson[]> {
  const res = await page.request.get("/api/directory/chart");
  expect(res.ok()).toBeTruthy();
  return (await res.json()).people;
}

/** Tap (or right-click) an egg body: the bodies live on a canvas – events at the body's current centre (window.__egg). */
async function eggTap(page: Page, id: string, kind: "tap" | "contextmenu" | "double" = "tap") {
  await page.evaluate(([id, kind]) => {
    // the bodies move and may overlap (emojis on top): taps and right-clicks go through the egg's test hook
    const h = (window as unknown as { __egg: { tap: (id: string) => void; context: (id: string) => void } }).__egg;
    if (kind === "contextmenu") { h.context(id); return; }
    for (let k = 0; k < (kind === "double" ? 2 : 1); k++) h.tap(id);
  }, [id, kind] as const);
}
/** The same via real pointer events on the canvas (at the body's current centre). */
async function eggPointerTap(page: Page, id: string, kind: "tap" | "contextmenu" | "double" = "tap") {
  await page.evaluate(([id, kind]) => {
    const b = (window as unknown as { __egg: { list: () => { id: string; x: number; y: number }[] } }).__egg.list().find((x) => x.id === id)!;
    const canvas = document.querySelector('[data-testid="org-egg-canvas"]')!;
    const o = { clientX: b.x, clientY: b.y, pointerId: 7, pointerType: "mouse", button: kind === "contextmenu" ? 2 : 0, bubbles: true };
    if (kind === "contextmenu") canvas.dispatchEvent(new MouseEvent("contextmenu", o));
    else for (let k = 0; k < (kind === "double" ? 2 : 1); k++) { canvas.dispatchEvent(new PointerEvent("pointerdown", o)); canvas.dispatchEvent(new PointerEvent("pointerup", o)); }
  }, [id, kind] as const);
}

/** Drag an egg body horizontally by dx px in `steps` moves `ms` apart (fast = swipe, slow = plain drag). */
async function eggSwipe(page: Page, id: string, dx: number, steps: number, ms: number, dy = 0) {
  await page.evaluate(async ([id, dx, steps, ms, dy]) => {
    const b = (window as unknown as { __egg: { list: () => { id: string; x: number; y: number }[] } }).__egg.list().find((x) => x.id === id)!;
    const canvas = document.querySelector('[data-testid="org-egg-canvas"]')!;
    const ev = (type: string, x: number, y: number) => canvas.dispatchEvent(new PointerEvent(type, { clientX: x, clientY: y, pointerId: 9, pointerType: "mouse", button: 0, bubbles: true }));
    ev("pointerdown", b.x, b.y);
    for (let k = 1; k <= steps; k++) { await new Promise((r) => setTimeout(r, ms)); ev("pointermove", b.x + (dx * k) / steps, b.y + (dy * k) / steps); }
    ev("pointerup", b.x + dx, b.y + dy);
  }, [id, dx, steps, ms, dy] as const);
}

test("company nav item → company page lists colleagues, tree icon opens the chart with the person selected", async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await login(page);
  await page.goto("/");
  const nav = page.locator(".MuiBottomNavigation-root");
  const items = nav.locator("a");
  await expect(items).toHaveCount(5);
  // Start | Spiel | Rangliste | Firma | Profil (no chat item in company tenants)
  await expect(items).toHaveText(["Start", "Spiel", "Rangliste", "Firma", "Profil"]);
  const overflow = await items.evaluateAll((els) => els.map((e) => {
    const label = e.querySelector(".MuiBottomNavigationAction-label") as HTMLElement;
    return label.scrollWidth > label.clientWidth + 1 || e.getBoundingClientRect().right > window.innerWidth + 1;
  }));
  expect(overflow.every((o) => !o)).toBe(true);

  await nav.getByRole("link", { name: "Firma" }).click();
  await expect(page).toHaveURL(/\/people$/);
  await expect(page.getByTestId("company-page")).toBeVisible();
  await expect(page.getByTestId("company-group").first()).toBeVisible();
  expect(await page.getByTestId("company-row").count()).toBeGreaterThan(10);
  await expect(page.getByTestId("company-chart-link")).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  if (SHOTS) await page.screenshot({ path: `${SHOTS}/org-company-390.png` });

  await page.getByTestId("company-search").fill("Beatrix");
  const row = page.getByTestId("company-row").filter({ hasText: "Beatrix Hollis" });
  await expect(row).toHaveCount(1);
  await row.locator("xpath=..").getByTestId("org-chart-link").click();
  await expect(page).toHaveURL(/\/people\/chart\?select=/);
  await expect(page.getByTestId("org-card")).toBeVisible();
  await expect(page.getByTestId("org-card-name")).toHaveText("Beatrix Hollis");
});

test("org chart: deep link selects and centres, reporting line + reports, department boxes, search, open profile", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await login(page);
  const people = await chartPeople(page);
  const gordon = people.find((p) => p.name === "Gordon Pettibone");
  test.skip(!gordon, "Gordon Pettibone missing in the demo data");

  await page.goto(`/people/chart?select=${gordon!.id}`);
  const chart = page.getByTestId("org-chart");
  await expect(chart).toHaveAttribute("data-selected", gordon!.id);
  await expect(page.getByTestId("org-card-name")).toHaveText("Gordon Pettibone");
  await expect(page.getByTestId("org-card-dept")).toHaveText("Management");
  // reporting line up to the top (Gordon → Victor → Margaret → Eleanor) and his direct reports are highlighted
  expect(await page.getByTestId("org-path").count()).toBeGreaterThanOrEqual(3);
  expect(await page.locator('[data-testid="org-node"][data-role="chain"]').count()).toBeGreaterThanOrEqual(3);
  expect(await page.locator('[data-testid="org-node"][data-role="report"]').count()).toBeGreaterThanOrEqual(5);
  // same departments as labelled groups
  await expect(page.getByTestId("org-group-label").filter({ hasText: "Sales" }).first()).toBeAttached();
  await expect(page.getByTestId("org-group-label").filter({ hasText: "Warehouse" }).first()).toBeAttached();
  await expect(chart).toHaveAttribute("data-moving", "false", { timeout: 8000 });
  if (SHOTS) await page.screenshot({ path: `${SHOTS}/org-390.png` });

  // search → select
  await page.getByTestId("org-search-btn").click();
  await page.getByTestId("org-search").fill("Neil");
  await page.getByRole("option", { name: /Neil Barraclough/ }).click();
  await expect(page.getByTestId("org-card-name")).toHaveText("Neil Barraclough");

  // card → profile, which has the tree icon back to the chart
  await page.getByTestId("org-card-open").click();
  await expect(page).toHaveURL(/\/people\/[0-9a-f-]{36}$/);
  await expect(page.getByTestId("profile-name")).toHaveText("Neil Barraclough");
  await page.getByTestId("org-chart-link").click();
  await expect(page.getByTestId("org-card-name")).toHaveText("Neil Barraclough");
});

test("org chart on desktop: fit shows the whole company", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await login(page);
  await page.goto("/people/chart");
  await expect(page.getByTestId("org-node").first()).toBeAttached();
  expect(await page.getByTestId("org-node").count()).toBeGreaterThanOrEqual(25);
  await page.getByTestId("org-fit").click();
  await page.waitForTimeout(700);
  if (SHOTS) await page.screenshot({ path: `${SHOTS}/org-1280.png` });
  // select by tapping a node: card appears; tapping empty space deselects
  const rosie = page.getByTestId("org-node").filter({ has: page.locator("title", { hasText: "Rosie Delacroix" }) });
  await rosie.click();
  await expect(page.getByTestId("org-card-name")).toHaveText("Rosie Delacroix");
  await page.waitForTimeout(700);
  if (SHOTS) await page.screenshot({ path: `${SHOTS}/org-1280-selected.png` });
});

// Large synthetic company (route-mocked /directory/chart): 300 people, 2 top people, teams of 5–15, depth 5.
function bigOrg() {
  let seed = 42;
  const rnd = () => (seed = (seed * 1103515245 + 12345) % 2147483648) / 2147483648;
  const depts = ["Engineering", "Sales", "Marketing", "Finance", "Operations", "Support", "HR", "Legal"];
  const people: { id: string; name: string; title: string; department: string; departments: string[]; managerId: string | null; photo: null }[] = [];
  const mk = (managerId: string | null, dept: string) => {
    const i = people.length;
    const p = { id: `00000000-0000-4000-8000-${String(i).padStart(12, "0")}`, name: `Person ${String(i).padStart(3, "0")}`, title: "Specialist", department: dept, departments: [dept], managerId, photo: null };
    people.push(p);
    return p;
  };
  let lim = 0;
  const grow = (id: string, depth: number) => {
    if (depth >= 4 || people.length >= lim) return;
    const k = 5 + Math.floor(rnd() * 11), kids = [];
    for (let i = 0; i < k && people.length < lim; i++) kids.push(mk(id, depts[Math.floor(rnd() * depts.length)]));
    for (const c of kids) if (rnd() < (depth < 2 ? 0.6 : 0.25)) grow(c.id, depth + 1);
  };
  const r1 = mk(null, "Management"), r2 = mk(null, "Management");
  lim = 160; grow(r1.id, 0);
  lim = 300; grow(r2.id, 0);
  while (people.length < 300) mk(people[Math.floor(rnd() * people.length)].id, depts[Math.floor(rnd() * depts.length)]);
  return people;
}

/** Screen rects of all nodes + group boxes, overlap counts and the aspect ratio of the drawn chart vs. the viewport. */
async function measureChart(page: Page) {
  return page.evaluate(() => {
    type Rc = { x0: number; y0: number; x1: number; y1: number };
    const rc = (el: Element): Rc => { const r = el.getBoundingClientRect(); return { x0: r.left, y0: r.top, x1: r.right, y1: r.bottom }; };
    const nodes = [...document.querySelectorAll('[data-testid="org-node"] > rect, [data-testid="org-company"] > rect')].map(rc);
    const boxes = [...document.querySelectorAll('[data-testid="org-group"] > rect')].map(rc);
    const hit = (a: Rc, b: Rc) => a.x0 < b.x1 - 0.5 && b.x0 < a.x1 - 0.5 && a.y0 < b.y1 - 0.5 && b.y0 < a.y1 - 0.5;
    const overlaps = (list: Rc[]) => { let n = 0; for (let i = 0; i < list.length; i++) for (let j = i + 1; j < list.length; j++) if (hit(list[i], list[j])) n++; return n; };
    const all = [...nodes, ...boxes];
    const w = Math.max(...all.map((r) => r.x1)) - Math.min(...all.map((r) => r.x0));
    const h = Math.max(...all.map((r) => r.y1)) - Math.min(...all.map((r) => r.y0));
    const view = document.querySelector('[data-testid="org-chart"]')!.getBoundingClientRect();
    // department labels stay inside their box; connectors crossing a label (sampled along the paths)
    const groupEls = [...document.querySelectorAll('[data-testid="org-group"]')];
    const labels = [...document.querySelectorAll('[data-testid="org-group-label"]')].filter((l) => l.textContent);
    const labelRects = labels.map(rc);
    const labelsOutside = labels.filter((l, i) => {
      const box = rc(document.querySelector(`[data-testid="org-group"][data-group="${l.getAttribute("data-group")}"] rect`)!), r = labelRects[i];
      return r.x0 < box.x0 - 0.5 || r.x1 > box.x1 + 0.5 || r.y0 < box.y0 - 0.5 || r.y1 > box.y1 + 0.5;
    }).length;
    let labelCrossings = 0;
    for (const path of document.querySelectorAll<SVGPathElement>('[data-testid="org-edges"] path')) {
      const len = path.getTotalLength(), m = path.getScreenCTM();
      if (!m || !len) continue;
      const hitLabels = new Set<number>();
      for (let d = 0; d <= len; d += 3) {
        const p = path.getPointAtLength(d), x = m.a * p.x + m.c * p.y + m.e, y = m.b * p.x + m.d * p.y + m.f;
        labelRects.forEach((r, i) => { if (x > r.x0 + 1 && x < r.x1 - 1 && y > r.y0 + 2 && y < r.y1 - 2) hitLabels.add(i); });
      }
      labelCrossings += hitLabels.size;
    }
    // names/titles stay inside their department box with padding
    let textOutside = 0;
    for (const g of groupEls) {
      const box = rc(g.querySelector("rect")!);
      for (const id of (g.getAttribute("data-ids") ?? "").split(",").filter(Boolean)) {
        for (const t of document.querySelectorAll(`[data-node-id="${id}"] text[data-testid^="org-node-"]`)) {
          const r = rc(t);
          if (r.x0 < box.x0 + 4 || r.x1 > box.x1 - 4 || r.y1 > box.y1) textOutside++;
        }
      }
    }
    const ellipsized = [...document.querySelectorAll('[data-testid="org-node-name"]')].filter((t) => t.textContent?.includes("…")).length;
    return { nodes: document.querySelectorAll('[data-testid="org-node"]').length, nodeOverlaps: overlaps(nodes), boxOverlaps: overlaps(boxes), ratio: w / h, viewRatio: view.width / view.height, labelsOutside, labelCrossings, textOutside, ellipsized };
  });
}

test("org chart: a large company is arranged to the screen's aspect ratio, double width doubles it", async ({ page }) => {
  await page.setViewportSize({ width: 1920, height: 1080 });
  await login(page);
  const people = bigOrg();
  await page.route("**/api/directory/chart", (route) => route.fulfill({ json: { people } }));
  await page.goto("/people/chart");
  await page.evaluate(() => { try { localStorage.removeItem("tg_org_wide"); } catch { /* ignore */ } });
  await page.reload();
  const chart = page.getByTestId("org-chart");
  await expect(page.getByTestId("org-node")).toHaveCount(300);
  await expect(page.getByTestId("org-wide")).toHaveAttribute("data-active", "false");
  await page.getByTestId("org-fit").click();
  await page.waitForTimeout(800);
  await expect(chart).toHaveAttribute("data-moving", "false", { timeout: 8000 });
  const m1 = await measureChart(page);
  console.log("normal", m1);
  expect(m1.nodes).toBe(300);
  expect(m1.nodeOverlaps).toBe(0);
  expect(m1.boxOverlaps).toBe(0);
  expect(m1.labelsOutside).toBe(0);
  expect(m1.ratio).toBeGreaterThan(m1.viewRatio * 0.5);
  expect(m1.ratio).toBeLessThan(m1.viewRatio * 2);
  await page.mouse.move(960, 1060); await page.waitForTimeout(300); // no lingering toolbar tooltip
  if (SHOTS) await page.screenshot({ path: `${SHOTS}/org-big-1920.png` });

  await page.getByTestId("org-wide").click();
  await expect(page.getByTestId("org-wide")).toHaveAttribute("data-active", "true");
  await page.waitForTimeout(900);
  await expect(chart).toHaveAttribute("data-moving", "false", { timeout: 8000 });
  const m2 = await measureChart(page);
  console.log("double", m2);
  expect(m2.nodeOverlaps).toBe(0);
  expect(m2.boxOverlaps).toBe(0);
  expect(m2.ratio).toBeGreaterThan(m2.viewRatio * 2 * 0.5);
  expect(m2.ratio).toBeLessThan(m2.viewRatio * 2 * 2);
  expect(m2.ratio / m1.ratio).toBeGreaterThan(1.4);
  await page.mouse.move(960, 1060); await page.waitForTimeout(300); // no lingering toolbar tooltip
  if (SHOTS) await page.screenshot({ path: `${SHOTS}/org-big-1920-double.png` });

  // persisted per browser
  await page.reload();
  await expect(page.getByTestId("org-wide")).toHaveAttribute("data-active", "true");
});

test("org chart: the three layout variants (bands, stacked, packed) – no overlaps, screen aspect, cycle + persist", async ({ page }) => {
  await page.setViewportSize({ width: 1920, height: 1080 });
  await login(page);
  const people = bigOrg();
  await page.route("**/api/directory/chart", (route) => route.fulfill({ json: { people } }));
  await page.goto("/people/chart");
  await page.evaluate(() => { try { localStorage.removeItem("tg_org_wide"); localStorage.removeItem("tg_org_variant"); } catch { /* ignore */ } });
  await page.reload();
  const chart = page.getByTestId("org-chart");
  const btn = page.getByTestId("org-variant");
  await expect(page.getByTestId("org-node")).toHaveCount(300);
  for (const v of [1, 2, 3]) {
    await expect(btn).toHaveAttribute("data-variant", String(v));
    await expect(btn).toHaveText(String(v));
    await page.getByTestId("org-fit").click();
    await page.waitForTimeout(800);
    await expect(chart).toHaveAttribute("data-moving", "false", { timeout: 8000 });
    const m = await measureChart(page);
    console.log(`variant ${v}`, m);
    expect(m.nodes).toBe(300);
    expect(m.nodeOverlaps).toBe(0);
    expect(m.boxOverlaps).toBe(0);
    expect(m.labelsOutside).toBe(0);
    expect(m.labelCrossings).toBe(0);
    expect(m.textOutside).toBe(0);
    expect(m.ellipsized).toBe(0);
    expect(m.ratio).toBeGreaterThan(m.viewRatio * 0.5);
    expect(m.ratio).toBeLessThan(m.viewRatio * 2);
    await page.mouse.move(960, 1060); await page.waitForTimeout(300); // no lingering toolbar tooltip
    if (SHOTS && v > 1) await page.screenshot({ path: `${SHOTS}/org-v${v}-1920.png` });
    await btn.click();
  }
  await expect(btn).toHaveAttribute("data-variant", "1");
  await btn.click();
  await expect(btn).toHaveAttribute("data-variant", "2");
  // double width keeps working with another variant, both persist over a reload
  await page.getByTestId("org-wide").click();
  await page.waitForTimeout(900);
  const wide = await measureChart(page);
  expect(wide.nodeOverlaps).toBe(0);
  expect(wide.ratio).toBeGreaterThan(wide.viewRatio * 2 * 0.5);
  await page.reload();
  await expect(btn).toHaveAttribute("data-variant", "2");
  await expect(page.getByTestId("org-wide")).toHaveAttribute("data-active", "true");
});

test("org chart: a dropped box or person stays where dropped, whatever it covered moves away (all variants, kept over a reload)", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await login(page);
  const xy = async (id: string) => { const m = /translate\(([-\d.]+),([-\d.]+)\)/.exec((await page.locator(`[data-node-id="${id}"]`).getAttribute("transform")) ?? "")!; return { x: +m[1], y: +m[2] }; };
  const overlaps = () => page.evaluate(() => {
    const rs = [...document.querySelectorAll('[data-testid="org-node"] > rect')].map((e) => e.getBoundingClientRect());
    let n = 0;
    for (let i = 0; i < rs.length; i++) for (let j = i + 1; j < rs.length; j++) { const a = rs[i], b = rs[j]; if (a.left < b.right - 0.5 && b.left < a.right - 0.5 && a.top < b.bottom - 0.5 && b.top < a.bottom - 0.5) n++; }
    return n;
  });
  /** other boxes (and persons) overlapping the box of group gi */
  const boxHits = (gi: number) => page.evaluate((gi) => {
    const groups = [...document.querySelectorAll('[data-testid="org-group"]')];
    const r = groups[gi].querySelector("rect")!.getBoundingClientRect();
    const members = new Set((groups[gi].getAttribute("data-ids") ?? "").split(","));
    let n = 0;
    groups.forEach((g, i) => { if (i === gi) return; const b = g.querySelector("rect")!.getBoundingClientRect(); if (r.left < b.right - 0.5 && b.left < r.right - 0.5 && r.top < b.bottom - 0.5 && b.top < r.bottom - 0.5) n++; });
    for (const el of document.querySelectorAll("[data-node-id]")) {
      if (members.has(el.getAttribute("data-node-id")!)) continue;
      const c = el.querySelector("rect")!.getBoundingClientRect();
      if (r.left < c.right - 0.5 && c.left < r.right - 0.5 && r.top < c.bottom - 0.5 && c.top < r.bottom - 0.5) n++;
    }
    return n;
  }, gi);
  for (const v of [1, 2, 3]) {
    await page.goto("/people/chart");
    await page.evaluate((v) => { for (const k of Object.keys(localStorage)) if (k.startsWith("tg_org_pins:")) localStorage.removeItem(k); localStorage.setItem("tg_org_variant", String(v)); localStorage.removeItem("tg_org_wide"); }, v);
    await page.reload();
    const chart = page.getByTestId("org-chart");
    await expect(page.getByTestId("org-variant")).toHaveAttribute("data-variant", String(v));
    await page.getByTestId("org-fit").click();
    await page.waitForTimeout(700);
    // the box with the most members onto the box of another department
    const info = await page.evaluate(() => [...document.querySelectorAll('[data-testid="org-group"]')].map((g, i) => {
      const r = g.querySelector("rect")!.getBoundingClientRect();
      return { i, n: (g.getAttribute("data-ids") ?? "").split(",").length, ids: (g.getAttribute("data-ids") ?? "").split(","), x: r.left, y: r.top, w: r.width, h: r.height };
    }));
    const src = [...info].sort((a, b) => b.n - a.n)[0];
    const dst = info.filter((g) => g.i !== src.i).sort((a, b) => Math.hypot(a.x - src.x, a.y - src.y) - Math.hypot(b.x - src.x, b.y - src.y))[0];
    const before = await xy(src.ids[0]);
    const g0 = { x: src.x + 4, y: src.y + src.h / 2 }; // left padding strip of the box: no person, no label
    const to = { x: dst.x + 4, y: dst.y + src.h / 2 };
    await page.mouse.move(g0.x, g0.y);
    await page.mouse.down();
    await page.mouse.move(g0.x + 8, g0.y + 8, { steps: 3 });
    await page.mouse.move(to.x, to.y, { steps: 14 });
    await page.mouse.up();
    await expect(chart).toHaveAttribute("data-moving", "false", { timeout: 10000 });
    const after = await xy(src.ids[0]);
    const k = (to.x - g0.x) / (after.x - before.x || 1); // screen px per world px
    expect(Math.abs(after.x - before.x)).toBeGreaterThan(20);
    expect(k).toBeGreaterThan(0);
    expect(await overlaps()).toBe(0);
    expect(await boxHits(src.i)).toBe(0);
    if (SHOTS && v === 1) await page.screenshot({ path: `${SHOTS}/org-drop-box-after.png` });
    // a person dropped onto another person
    const a = await page.locator('[data-testid="org-node"]').nth(5).getAttribute("data-node-id");
    const b = await page.locator('[data-testid="org-node"]').nth(12).getAttribute("data-node-id");
    const ca = (await page.locator(`[data-node-id="${a}"] circle`).nth(1).boundingBox())!, cb = (await page.locator(`[data-node-id="${b}"] circle`).nth(1).boundingBox())!;
    await page.mouse.move(ca.x + ca.width / 2, ca.y + ca.height / 2);
    await page.mouse.down();
    await page.mouse.move(ca.x + ca.width / 2 + 8, ca.y + ca.height / 2 + 8, { steps: 3 });
    await page.mouse.move(cb.x + cb.width / 2 + 10, cb.y + cb.height / 2 + 10, { steps: 14 });
    await page.mouse.up();
    await expect(chart).toHaveAttribute("data-moving", "false", { timeout: 10000 });
    const na = (await page.locator(`[data-node-id="${a}"] circle`).nth(1).boundingBox())!;
    expect(Math.abs(na.x - (cb.x + 10))).toBeLessThan(4);
    expect(Math.abs(na.y - (cb.y + 10))).toBeLessThan(4);
    expect(await overlaps()).toBe(0);
    const pa = await xy(a!), pAfter = await xy(src.ids[0]);
    await page.reload();
    await expect(page.locator(`[data-node-id="${a}"]`)).toBeAttached();
    await expect(chart).toHaveAttribute("data-moving", "false", { timeout: 10000 });
    const ra = await xy(a!), rs = await xy(src.ids[0]);
    expect(Math.abs(ra.x - pa.x) + Math.abs(ra.y - pa.y)).toBeLessThan(3);
    expect(Math.abs(rs.x - pAfter.x) + Math.abs(rs.y - pAfter.y)).toBeLessThan(3);
    expect(await overlaps()).toBe(0);
  }
});

test("org chart: the company is the virtual root above everyone without a manager; its logo hides an easter egg", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await login(page);
  const people = await chartPeople(page);
  const ids = new Set(people.map((p) => p.id));
  const roots = people.filter((p) => !p.managerId || !ids.has(p.managerId)).map((p) => p.id);
  expect(roots.length).toBeGreaterThan(0);
  for (const v of [1, 2, 3]) {
    await page.goto("/people/chart");
    await page.evaluate((v) => { for (const k of Object.keys(localStorage)) if (k.startsWith("tg_org_pins:")) localStorage.removeItem(k); localStorage.setItem("tg_org_variant", String(v)); }, v);
    await page.reload();
    const logo = page.getByTestId("org-company");
    await expect(logo).toHaveCount(1);
    await expect(logo).toHaveAttribute("aria-label", /Hillcrest Paper/);
    // not a person: not counted, not searchable
    expect(await page.getByTestId("org-node").count()).toBe(people.length);
    // connected to every top-level person (directly or via the grid box the person sits in)
    const connected = await page.evaluate(() => {
      const out = new Set<string>();
      for (const e of document.querySelectorAll('[data-testid="org-edges"] path[data-from="__company"]')) {
        const to = e.getAttribute("data-to");
        if (to) out.add(to);
        for (const id of (e.getAttribute("data-group-ids") ?? "").split(",").filter(Boolean)) out.add(id);
      }
      return [...out];
    });
    expect(roots.every((r) => connected.includes(r))).toBe(true);
    // the logo sits above everyone
    const ly = (await logo.boundingBox())!.y;
    for (const r of roots.slice(0, 5)) expect((await page.locator(`[data-node-id="${r}"]`).boundingBox())!.y).toBeGreaterThan(ly);
    if (SHOTS && v === 1) { await page.getByTestId("org-fit").click(); await page.waitForTimeout(700); await page.screenshot({ path: `${SHOTS}/org-company-root.png` }); }
  }
  await page.getByTestId("org-search-btn").click();
  await page.getByTestId("org-search").fill("Hillcrest Paper");
  await expect(page.getByRole("option")).toHaveCount(0);
  await page.getByTestId("org-search-btn").click();
  await page.getByTestId("org-fit").click();
  await page.waitForTimeout(700);
  // hidden easter egg: the logo starts it (no navigation), Escape or a tap on the bouncing logo ends it
  const chart = page.getByTestId("org-chart");
  for (const how of ["escape", "logo", "back"] as const) {
    await page.getByTestId("org-company").click();
    await expect(page.getByTestId("org-egg")).toBeVisible();
    await expect(chart).toHaveAttribute("data-egg", "play", { timeout: 12000 });
    await expect(page.getByTestId("org-egg")).toHaveAttribute("data-people", String(people.length));
    expect(Number(await page.getByTestId("org-egg").getAttribute("data-emojis"))).toBeGreaterThan(20);
    await expect(page.getByTestId("org-group-labels")).toHaveCSS("opacity", "0");
    await expect(page.locator("[data-org-toolbar]")).toHaveCSS("opacity", "0");
    await expect(page.getByTestId("org-header")).toHaveCSS("opacity", "0");
    await page.waitForTimeout(600);
    if (how === "escape") { // the way back takes ~10 s; a second Escape skips to the end
      await page.keyboard.press("Escape");
      await expect(page.getByTestId("org-chart")).toHaveAttribute("data-egg", "exit");
      await page.waitForTimeout(500);
      await page.keyboard.press("Escape");
      await expect(page.getByTestId("org-egg")).toHaveCount(0, { timeout: 1500 });
    }
    else if (how === "logo") await eggTap(page, "__company");
    else await page.evaluate(() => history.back());
    await expect(page.getByTestId("org-egg")).toHaveCount(0, { timeout: 15000 });
    await expect(chart).toHaveAttribute("data-egg", "");
    await expect(page.getByTestId("org-group-labels")).toHaveCSS("opacity", "1");
    expect(await page.getByTestId("org-node").count()).toBe(people.length);
    await expect(page).toHaveURL(/\/people\/chart/);
    await expect(page.getByTestId("org-header")).toHaveCSS("opacity", "1");
  }
});

test("org chart: pins belong to their layout – switching the variant shows a clean arrangement, switching back restores the pins", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await login(page);
  await page.goto("/people/chart");
  await page.evaluate(() => { for (const k of Object.keys(localStorage)) if (k.startsWith("tg_org")) localStorage.removeItem(k); });
  await page.reload();
  const chart = page.getByTestId("org-chart");
  const xy = async (id: string) => { const m = /translate\(([-\d.]+),([-\d.]+)\)/.exec((await page.locator(`[data-node-id="${id}"]`).getAttribute("transform")) ?? "")!; return { x: +m[1], y: +m[2] }; };
  const overlaps = () => page.evaluate(() => {
    const rs = [...document.querySelectorAll('[data-testid="org-node"] > rect, [data-testid="org-company"] > rect')].map((e) => e.getBoundingClientRect());
    let n = 0;
    for (let i = 0; i < rs.length; i++) for (let j = i + 1; j < rs.length; j++) { const a = rs[i], b = rs[j]; if (a.left < b.right - 0.5 && b.left < a.right - 0.5 && a.top < b.bottom - 0.5 && b.top < a.bottom - 0.5) n++; }
    return n;
  });
  await page.getByTestId("org-fit").click();
  await page.waitForTimeout(700);
  // drag a person far away (pins it and pushes others)
  const id = (await page.getByTestId("org-node").nth(3).getAttribute("data-node-id"))!;
  const c = (await page.locator(`[data-node-id="${id}"] circle`).nth(1).boundingBox())!;
  await page.mouse.move(c.x + c.width / 2, c.y + c.height / 2);
  await page.mouse.down();
  await page.mouse.move(c.x + 20, c.y + 20, { steps: 3 });
  await page.mouse.move(c.x + 160, c.y + 120, { steps: 12 });
  await page.mouse.up();
  await expect(chart).toHaveAttribute("data-moving", "false", { timeout: 10000 });
  const pinned = await xy(id);
  for (const v of ["2", "3"]) {
    await page.getByTestId("org-variant").click();
    await expect(page.getByTestId("org-variant")).toHaveAttribute("data-variant", v);
    await page.waitForTimeout(300);
    expect(await overlaps()).toBe(0); // first draw of the new variant is already clean
  }
  await page.getByTestId("org-variant").click();
  await expect(page.getByTestId("org-variant")).toHaveAttribute("data-variant", "1");
  await page.waitForTimeout(300);
  const back = await xy(id);
  expect(Math.abs(back.x - pinned.x) + Math.abs(back.y - pinned.y)).toBeLessThan(3);
  expect(await overlaps()).toBe(0);
});

test("org chart easter egg game: a complete team wins (others burst, banner with points, Finish), incomplete doesn't, right-click bursts", async ({ page }) => {
  await page.setViewportSize({ width: 1920, height: 1080 });
  await login(page);
  const people = bigOrg();
  await page.route("**/api/directory/chart", (route) => route.fulfill({ json: { people } }));
  let claimed: string[] = [];
  await page.route("**/api/game/egg-win", async (route) => {
    claimed = (route.request().postDataJSON() as { personIds: string[] }).personIds;
    await route.fulfill({ json: { points: 50 * claimed.length, people: claimed.length, round: 1, capped: false } });
  });
  // smallest team whose reports have no reports themselves (≥ 2 reports)
  const reports = new Map<string, string[]>();
  for (const p of people) if (p.managerId) reports.set(p.managerId, [...(reports.get(p.managerId) ?? []), p.id]);
  const [mgr, kids] = [...reports].filter(([, r]) => r.length >= 2 && r.every((id) => !reports.has(id))).sort((a, b) => a[1].length - b[1].length)[0];
  const team = [mgr, ...kids];
  await page.goto("/people/chart");
  await page.getByTestId("org-fit").click();
  await page.waitForTimeout(700);
  await page.getByTestId("org-company").click();
  await expect(page.getByTestId("org-chart")).toHaveAttribute("data-egg", "play", { timeout: 12000 });
  const tap = (id: string) => eggTap(page, id);
  const state = (id: string) => page.evaluate((id) => (window as unknown as { __egg: { list: () => { id: string; big: boolean; gone: boolean }[] } }).__egg.list().find((b) => b.id === id)!, id);
  // right-click bursts someone outside the team
  const outsider = people.find((p) => !team.includes(p.id) && p.managerId !== mgr && p.id !== people.find((q) => q.id === mgr)?.managerId)!;
  await eggTap(page, outsider.id, "contextmenu");
  expect((await state(outsider.id)).gone).toBe(true);
  // a double tap bursts a person too (the first tap's enlarge is undone); a double tap on an emoji makes it flee
  const outsider2 = people.find((p) => !team.includes(p.id) && p.id !== outsider.id && p.managerId !== mgr && p.id !== people.find((q) => q.id === mgr)?.managerId)!;
  await eggTap(page, outsider2.id, "double");
  expect(await state(outsider2.id)).toMatchObject({ gone: true, big: false });
  await expect(page.getByTestId("org-egg")).toHaveAttribute("data-big", "0");
  await page.waitForTimeout(200);
  await eggPointerTap(page, "e1", "double"); // real pointer events (emojis are on top)
  expect(await page.evaluate(() => (window as unknown as { __egg: { list: () => { id: string; gone: boolean; fleeing: boolean }[] } }).__egg.list().find((b) => b.id === "e1")!.fleeing)).toBe(true);
  // swipes: fast left = burst, slow left drag = nothing, fast right = select
  const others = people.filter((p) => !team.includes(p.id) && p.id !== outsider.id && p.id !== outsider2.id && p.managerId !== mgr && p.id !== people.find((q) => q.id === mgr)?.managerId);
  await eggSwipe(page, others[0].id, -220, 4, 10);
  expect(await state(others[0].id)).toMatchObject({ gone: true });
  await eggSwipe(page, others[1].id, -150, 30, 25);
  expect(await state(others[1].id)).toMatchObject({ gone: false, big: false });
  await eggSwipe(page, others[2].id, 220, 4, 10);
  expect(await state(others[2].id)).toMatchObject({ gone: false, big: true });
  await page.waitForTimeout(350);
  await tap(others[2].id); // deselect again (keeps the team game below clean)
  expect(await state(others[2].id)).toMatchObject({ big: false });
  // emojis refuse to burst: they run away instead
  await page.waitForTimeout(300);
  await eggTap(page, "e0", "contextmenu");
  const e0 = await page.evaluate(() => (window as unknown as { __egg: { list: () => { id: string; gone: boolean; fleeing: boolean }[] } }).__egg.list().find((b) => b.id === "e0")!);
  expect(e0.gone).toBe(false);
  expect(e0.fleeing).toBe(true);
  // hint: three selected siblings (their manager not selected) are connected → green rings, but no win
  const used = new Set([...team, outsider.id, outsider2.id, ...others.slice(0, 3).map((o) => o.id)]);
  const [, sibs] = [...reports].find(([m, r]) => m !== mgr && !used.has(m) && r.filter((id) => !reports.has(id) && !used.has(id)).length >= 3)!;
  const three3 = sibs.filter((id) => !reports.has(id) && !used.has(id)).slice(0, 3);
  for (const id of three3) await tap(id);
  const green = () => page.evaluate(() => (window as unknown as { __egg: { green: () => string[] } }).__egg.green());
  expect(new Set(await green())).toEqual(new Set(three3));
  await expect(page.getByTestId("org-egg-win")).toHaveCount(0);
  await page.waitForTimeout(350);
  for (const id of three3) await tap(id); // deselect
  expect(await green()).toEqual([]);
  // three unconnected people: no win
  const loose = people.filter((p) => !reports.has(p.id) && !team.includes(p.id) && p.managerId !== mgr && !used.has(p.id) && !three3.includes(p.id));
  const three: typeof people = [];
  for (const p of loose) if (three.length < 3 && !three.some((q) => q.managerId === p.managerId)) three.push(p);
  for (const p of three) await tap(p.id);
  await page.waitForTimeout(400);
  await expect(page.getByTestId("org-egg-win")).toHaveCount(0);
  expect(await green()).toEqual([]); // unconnected: no hint
  for (const p of three) await tap(p.id); // deselect
  // incomplete team: no win
  for (const id of team.slice(0, -1)) await tap(id);
  expect((await state(mgr)).big).toBe(true);
  await page.waitForTimeout(400);
  await expect(page.getByTestId("org-egg-win")).toHaveCount(0);
  // complete it: win
  await tap(team[team.length - 1]);
  await expect(page.getByTestId("org-egg-win")).toBeVisible();
  await expect(page.getByTestId("org-egg-win-title")).toContainText(`+${50 * team.length}`);
  await expect(page.getByTestId("org-egg-win-title")).toContainText("(50/Teammitglied)");
  await expect(page.getByTestId("org-egg-win-note")).toContainText("1/3");
  expect(new Set(claimed)).toEqual(new Set(team));
  // the song stops at once: fanfare, then the victory song (once)
  const music = () => page.evaluate(() => (window as unknown as { __egg: { music: () => { section: string | null; victory: boolean; done: boolean } | null } }).__egg.music());
  await expect.poll(async () => (await music())?.victory).toBe(true);
  await expect.poll(async () => (await music())?.section, { timeout: 8000 }).toMatch(/^victory/);
  await expect(page.getByTestId("org-egg")).toHaveAttribute("data-gone", String(people.length - team.length), { timeout: 5000 });
  await page.waitForTimeout(1200);
  if (SHOTS) await page.screenshot({ path: `${SHOTS}/org-egg-win-mock.png` });
  await page.getByTestId("org-egg-finish").click();
  await expect(page.getByTestId("org-egg")).toHaveCount(0, { timeout: 15000 });
  await expect(page.getByTestId("org-chart")).toHaveAttribute("data-egg", "");
  expect(await page.getByTestId("org-node").count()).toBe(people.length);
});

test("org chart easter egg on touch: tap selects, long-press bursts, fast swipes burst (left) and select (right)", async ({ page }) => {
  await login(page);
  const people = bigOrg();
  await page.route("**/api/directory/chart", (route) => route.fulfill({ json: { people } }));
  await page.goto("/people/chart");
  await page.getByTestId("org-fit").click();
  await page.waitForTimeout(700);
  await page.getByTestId("org-company").tap();
  await expect(page.getByTestId("org-chart")).toHaveAttribute("data-egg", "play", { timeout: 12000 });
  await page.waitForTimeout(500);
  const cdp = await page.context().newCDPSession(page);
  type S = { id: string; x: number; y: number; big: boolean; gone: boolean };
  const state = (id: string) => page.evaluate((id) => (window as unknown as { __egg: { list: () => S[] } }).__egg.list().find((b) => b.id === id)!, id);
  const touch = (type: "touchStart" | "touchMove" | "touchEnd", x: number, y: number) =>
    cdp.send("Input.dispatchTouchEvent", { type, touchPoints: type === "touchEnd" ? [] : [{ x, y, id: 1 }] });
  // pick people far from the edges (they move slowly; the touch starts at their current centre)
  const pick = async (n: number) => {
    const list = await page.evaluate(() => (window as unknown as { __egg: { list: () => (S & { kind: string })[] } }).__egg.list()
      .filter((b) => b.kind === "person" && !b.gone && b.x > 120 && b.x < innerWidth - 120 && b.y > 120 && b.y < innerHeight - 120));
    return list.slice(0, n).map((b) => b.id);
  };
  const [a, b, c, d] = await pick(4);
  const at = async (id: string) => { const s = await state(id); return { x: s.x, y: s.y }; };
  // tap
  let p = await at(a);
  await touch("touchStart", p.x, p.y); await touch("touchEnd", p.x, p.y);
  expect(await state(a)).toMatchObject({ big: true });
  // long-press
  p = await at(b);
  await touch("touchStart", p.x, p.y); await page.waitForTimeout(650); await touch("touchEnd", p.x, p.y);
  expect(await state(b)).toMatchObject({ gone: true });
  // fast swipe left / right
  for (const [id, dx] of [[c, -200], [d, 200]] as const) {
    p = await at(id);
    await touch("touchStart", p.x, p.y);
    for (let k = 1; k <= 2; k++) await touch("touchMove", p.x + (dx * k) / 2, p.y); // CDP round trips are slow: big steps
    await touch("touchEnd", p.x + dx, p.y);
  }
  expect(await state(c)).toMatchObject({ gone: true });
  expect(await state(d)).toMatchObject({ gone: false, big: true });
});

test("org chart easter egg: the first tap on the creator attaches the flag, once per egg", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await login(page);
  const people = bigOrg().map((p, i) => (i === 40 ? { ...p, creator: true } : p));
  await page.route("**/api/directory/chart", (route) => route.fulfill({ json: { people } }));
  await page.goto("/people/chart");
  await page.getByTestId("org-fit").click();
  await page.waitForTimeout(700);
  await page.getByTestId("org-company").click();
  await expect(page.getByTestId("org-chart")).toHaveAttribute("data-egg", "play", { timeout: 12000 });
  const flag = () => page.evaluate(() => (window as unknown as { __egg: { flag: () => { shown: boolean; starts: number } } }).__egg.flag());
  expect(await flag()).toEqual({ shown: false, starts: 0 });
  await eggTap(page, people[0].id); // someone else: no flag
  expect((await flag()).shown).toBe(false);
  await eggTap(page, people[40].id);
  expect(await flag()).toEqual({ shown: true, starts: 1 });
  await page.waitForTimeout(400);
  await eggTap(page, people[40].id);
  await page.waitForTimeout(400);
  await eggTap(page, people[40].id);
  expect(await flag()).toEqual({ shown: true, starts: 1 });
  if (SHOTS) { await page.waitForTimeout(800); await page.screenshot({ path: `${SHOTS}/org-egg-creator-flag.png` }); }
});

test("org chart keyboard: arrows pan, + zooms, 9 shows all", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await login(page);
  await page.goto("/people/chart");
  await expect(page.getByTestId("org-node").first()).toBeAttached();
  const cam = () => page.evaluate(() => { const g = document.querySelector('[data-testid="org-groups"]')!.parentElement!; const m = /translate\(([-\d.]+),([-\d.]+)\) scale\(([-\d.]+)\)/.exec(g.getAttribute("transform") ?? "")!; return { x: +m[1], y: +m[2], k: +m[3] }; });
  await page.waitForTimeout(400);
  const c0 = await cam();
  await page.keyboard.press("ArrowRight");
  await page.waitForTimeout(400);
  const c1 = await cam();
  expect(c1.x).toBeLessThan(c0.x - 10); // the content moves left = view to the right
  await page.keyboard.press("+");
  await page.waitForTimeout(400);
  expect((await cam()).k).toBeGreaterThan(c1.k * 1.1);
  await page.keyboard.press("9");
  await page.waitForTimeout(700);
  const fitBox = await page.evaluate(() => { const r = [...document.querySelectorAll('[data-testid="org-node"]')].map((e) => e.getBoundingClientRect()); return { l: Math.min(...r.map((x) => x.left)), r: Math.max(...r.map((x) => x.right)), t: Math.min(...r.map((x) => x.top)), b: Math.max(...r.map((x) => x.bottom)) }; });
  const vp = (await page.getByTestId("org-chart").boundingBox())!;
  expect(fitBox.l).toBeGreaterThanOrEqual(vp.x - 1); expect(fitBox.r).toBeLessThanOrEqual(vp.x + vp.width + 1);
  expect(fitBox.t).toBeGreaterThanOrEqual(vp.y - 1); expect(fitBox.b).toBeLessThanOrEqual(vp.y + vp.height + 1);
});

test("org chart easter egg: swipe up = rocket, swipe down = king", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await login(page);
  const people = bigOrg();
  await page.route("**/api/directory/chart", (route) => route.fulfill({ json: { people } }));
  await page.goto("/people/chart");
  await page.getByTestId("org-fit").click();
  await page.waitForTimeout(700);
  await page.getByTestId("org-company").click();
  await expect(page.getByTestId("org-chart")).toHaveAttribute("data-egg", "play", { timeout: 12000 });
  type S = { id: string; kind: string; y: number; gone: boolean; rocket: string | null; boss: boolean };
  const list = () => page.evaluate(() => (window as unknown as { __egg: { list: () => S[] } }).__egg.list());
  const [a, b] = (await list()).filter((x) => x.kind === "person" && !x.gone && x.y > 350 && x.y < 500).slice(0, 2);
  await eggSwipe(page, a.id, 0, 4, 10, -220);
  expect((await list()).find((x) => x.id === a.id)!.rocket).toBe("up");
  await eggSwipe(page, b.id, 0, 4, 10, 220);
  const bb = (await list()).find((x) => x.id === b.id)!;
  expect(bb.boss).toBe(true);
  expect(bb.rocket).toBeNull();
  if (SHOTS) { await page.waitForTimeout(1200); await page.screenshot({ path: `${SHOTS}/org-egg-rocket-boss.png` }); }
});

test("org chart: \"/\" opens the search", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await login(page);
  await page.goto("/people/chart");
  await expect(page.getByTestId("org-node").first()).toBeAttached();
  await page.keyboard.press("/");
  await expect(page.getByTestId("org-search")).toBeFocused();
});

test("org chart easter egg: selecting a person under the magnifier enlarges them at once", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await login(page);
  const people = bigOrg();
  await page.route("**/api/directory/chart", (route) => route.fulfill({ json: { people } }));
  await page.goto("/people/chart");
  await page.getByTestId("org-fit").click();
  await page.waitForTimeout(700);
  await page.getByTestId("org-company").click();
  await expect(page.getByTestId("org-chart")).toHaveAttribute("data-egg", "play", { timeout: 12000 });
  type S = { id: string; kind: string; x: number; y: number; gone: boolean; big: boolean; dr: number };
  const list = () => page.evaluate(() => (window as unknown as { __egg: { list: () => S[] } }).__egg.list());
  const one = async (id: string) => (await list()).find((x) => x.id === id)!;
  const p0 = (await list()).find((x) => x.kind === "person" && !x.gone && x.x > 200 && x.x < 1080 && x.y > 200 && x.y < 600)!;
  await page.mouse.move(p0.x, p0.y, { steps: 3 }); // the lens and the slow field are on it now
  await page.waitForTimeout(500);
  const before = await one(p0.id);
  await page.mouse.move(before.x, before.y);
  await page.mouse.down(); await page.mouse.up();
  await page.waitForTimeout(400);
  const after = await one(p0.id);
  expect(after.big).toBe(true);
  expect(after.dr).toBeGreaterThan(before.dr * 1.1);
});

test("org chart easter egg: board meeting (all top people + logo) → party that keeps going behind the dialog, +250, OK ends; IDDQD → no points", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await login(page);
  const people = bigOrg();
  await page.route("**/api/directory/chart", (route) => route.fulfill({ json: { people } }));
  let boardIds: string[] = [], boardCalls = 0;
  await page.route("**/api/game/egg-board", async (route) => { boardCalls++; boardIds = (route.request().postDataJSON() as { personIds: string[] }).personIds; await route.fulfill({ json: { points: 250, capped: false } }); });
  const roots = people.filter((p) => !p.managerId).map((p) => p.id);
  type H = { board: () => { active: boolean; roots: string[] }; green: () => string[]; list: () => { id: string; big: boolean; x: number; y: number }[]; throws: () => number };
  const startEgg = async () => {
    await page.goto("/people/chart");
    await page.getByTestId("org-fit").click();
    await page.waitForTimeout(700);
    await page.getByTestId("org-company").click();
    await expect(page.getByTestId("org-chart")).toHaveAttribute("data-egg", "play", { timeout: 12000 });
  };
  // fair: select the board by hand (green), the logo starts the party
  await startEgg();
  for (const r of roots) await eggTap(page, r);
  expect(new Set(await page.evaluate(() => (window as unknown as { __egg: H }).__egg.green()))).toEqual(new Set(roots));
  await eggTap(page, "__company");
  expect((await page.evaluate(() => (window as unknown as { __egg: H }).__egg.board())).active).toBe(true);
  expect(new Set(boardIds)).toEqual(new Set(roots));
  await page.waitForTimeout(3000);
  if (SHOTS) await page.screenshot({ path: `${SHOTS}/org-egg-board.png` });
  await expect(page.getByTestId("org-egg-board")).toBeVisible({ timeout: 10000 });
  await expect(page.getByTestId("org-egg-board-title")).toContainText("+250");
  await expect(page.getByTestId("org-egg-board-cheat")).toHaveCount(0);
  // the dialog sits in the upper half; behind it the board keeps orbiting and the crowd keeps throwing
  const dlg = (await page.getByTestId("org-egg-board").boundingBox())!;
  expect(dlg.y + dlg.height / 2).toBeLessThan(800 * 0.35);
  const pos = () => page.evaluate((id) => (window as unknown as { __egg: H }).__egg.list().find((b) => b.id === id)!, roots[0]);
  const p0 = await pos();
  await page.waitForTimeout(400);
  const p1 = await pos();
  expect(Math.hypot(p1.x - p0.x, p1.y - p0.y)).toBeGreaterThan(5);
  expect(await page.evaluate(() => (window as unknown as { __egg: H }).__egg.throws())).toBeGreaterThan(0);
  await page.getByTestId("org-egg-board-ok").click();
  await expect(page.getByTestId("org-egg")).toHaveCount(0, { timeout: 15000 });

  // the cheat selects the whole board: green, a toast – the same party, but no points
  boardCalls = 0;
  await startEgg();
  await page.keyboard.type("iddqd");
  await expect(page.getByTestId("org-egg-cheater")).toBeVisible();
  expect(await page.evaluate(() => (window as unknown as { __egg: H }).__egg.list().filter((b) => b.big).map((b) => b.id))).toEqual(expect.arrayContaining(roots));
  expect(new Set(await page.evaluate(() => (window as unknown as { __egg: H }).__egg.green()))).toEqual(new Set(roots));
  await eggTap(page, "__company");
  expect((await page.evaluate(() => (window as unknown as { __egg: H }).__egg.board())).active).toBe(true);
  await expect(page.getByTestId("org-egg-board")).toBeVisible({ timeout: 13000 });
  await expect(page.getByTestId("org-egg-board-cheat")).toContainText("Hätte ohne Cheaten ergeben: +250 Punkte");
  await expect(page.getByTestId("org-egg-board-title")).not.toContainText("+250");
  expect(boardCalls).toBe(0);
  await page.getByTestId("org-egg-board-ok").click();
  await expect(page.getByTestId("org-egg")).toHaveCount(0, { timeout: 15000 });
});

test("org chart easter egg: IDDQD completes a partial team one by one (≤ 3/s), reviving a burst member – win without points", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await login(page);
  const people = bigOrg();
  await page.route("**/api/directory/chart", (route) => route.fulfill({ json: { people } }));
  let winCalls = 0;
  await page.route("**/api/game/egg-win", async (route) => { winCalls++; await route.fulfill({ json: { points: 0, people: 0, round: 1, capped: false } }); });
  const reports = new Map<string, string[]>();
  for (const p of people) if (p.managerId) reports.set(p.managerId, [...(reports.get(p.managerId) ?? []), p.id]);
  // a team whose reports have no reports, with a manager below a root: manager + one report selected
  const [mgr, kids] = [...reports].filter(([m, r]) => r.length >= 3 && r.every((id) => !reports.has(id)) && people.find((p) => p.id === m)!.managerId).sort((a, b) => a[1].length - b[1].length)[0];
  await page.goto("/people/chart");
  await page.getByTestId("org-fit").click();
  await page.waitForTimeout(700);
  await page.getByTestId("org-company").click();
  await expect(page.getByTestId("org-chart")).toHaveAttribute("data-egg", "play", { timeout: 12000 });
  await eggTap(page, mgr);
  await eggTap(page, kids[0]);
  await eggTap(page, kids[1], "contextmenu"); // burst: the team can't be won without them
  await expect(page.getByTestId("org-egg")).toHaveAttribute("data-gone", "1");
  const big = () => page.evaluate(() => Number(document.querySelector('[data-testid="org-egg"]')!.getAttribute("data-big")));
  expect(await big()).toBe(2);
  const t0 = Date.now();
  await page.keyboard.type("iddqd");
  await expect(page.getByTestId("org-egg-cheater")).toBeVisible();
  // one after another, not all at once
  await page.waitForTimeout(500);
  expect(await big()).toBeLessThan(2 + kids.length - 1);
  await expect(page.getByTestId("org-egg-win")).toBeVisible({ timeout: 15000 });
  expect(Date.now() - t0).toBeGreaterThan((kids.length - 1) * 300);
  const revived = await page.evaluate((id) => (window as unknown as { __egg: { list: () => { id: string; big: boolean; gone: boolean }[] } }).__egg.list().find((b) => b.id === id)!, kids[1]);
  expect(revived.gone).toBe(false);
  expect(revived.big).toBe(true);
  await expect(page.getByTestId("org-egg-win-cheat")).toContainText(`Hätte ohne Cheaten ergeben: +${50 * (kids.length + 1)} Punkte`);
  expect(winCalls).toBe(0);
  await page.getByTestId("org-egg-finish").click();
  await expect(page.getByTestId("org-egg")).toHaveCount(0, { timeout: 15000 });
});

test("org chart easter egg: a double click on empty space starts it too (a single click doesn't)", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await login(page);
  await page.goto("/people/chart");
  await page.getByTestId("org-fit").click();
  await page.waitForTimeout(700);
  const chart = page.getByTestId("org-chart");
  const box = (await chart.boundingBox())!;
  // empty background: the top left corner (the company sits top centre, the toolbar on the right)
  const x = box.x + 14, y = box.y + 14;
  expect(await page.evaluate(([x, y]) => !document.elementFromPoint(x, y)?.closest("[data-node-id],[data-group],[data-org-toolbar]"), [x, y])).toBe(true);
  await page.mouse.click(x, y);
  await page.waitForTimeout(500);
  await expect(page.getByTestId("org-egg")).toHaveCount(0);
  await page.mouse.dblclick(x, y);
  await expect(page.getByTestId("org-egg")).toBeVisible();
  await expect(chart).toHaveAttribute("data-egg", "play", { timeout: 12000 });
  await page.keyboard.press("Escape");
  await expect(chart).toHaveAttribute("data-egg", "exit");
  await page.keyboard.press("Escape");
  await expect(page.getByTestId("org-egg")).toHaveCount(0, { timeout: 15000 });
  await expect(chart).toHaveAttribute("data-egg", "");
  await expect(page).toHaveURL(/\/people\/chart/);
});

test("org chart easter egg on a phone: double tap and pinch zoom, one finger pans when zoomed, a tap on a zoomed body selects it", async ({ page }) => {
  await login(page);
  const people = bigOrg().slice(0, 40).map((p, i, all) => ({ ...p, managerId: p.managerId && all.some((q) => q.id === p.managerId) ? p.managerId : null }));
  await page.route("**/api/directory/chart", (route) => route.fulfill({ json: { people } }));
  await page.goto("/people/chart");
  await page.getByTestId("org-fit").click();
  await page.waitForTimeout(700);
  await page.getByTestId("org-company").tap();
  await expect(page.getByTestId("org-chart")).toHaveAttribute("data-egg", "play", { timeout: 12000 });
  await page.waitForTimeout(500);
  const cdp = await page.context().newCDPSession(page);
  type S = { id: string; kind: string; sx: number; sy: number; r: number; big: boolean };
  type H = { cam: () => { k: number; x: number; y: number }; list: () => S[] };
  const cam = () => page.evaluate(() => (window as unknown as { __egg: H }).__egg.cam());
  const touch = (type: "touchStart" | "touchMove" | "touchEnd", pts: { x: number; y: number }[]) =>
    cdp.send("Input.dispatchTouchEvent", { type, touchPoints: pts.map((p, i) => ({ ...p, id: i + 1 })) });
  /** a screen point far from every body */
  const emptyAt = () => page.evaluate(() => {
    const e = (window as unknown as { __egg: H }).__egg, c = e.cam(), list = e.list();
    let best = { x: 0, y: 0, d: -1 };
    for (let x = 30; x < innerWidth - 30; x += 15) for (let y = 120; y < innerHeight - 120; y += 15) {
      const d = Math.min(...list.map((b) => Math.hypot(b.sx - x, b.sy - y) - b.r * c.k));
      if (d > best.d) best = { x, y, d };
    }
    return best;
  });
  expect((await cam()).k).toBe(1);
  // double tap on empty space: ×2 there
  const z = await emptyAt();
  for (let k = 0; k < 2; k++) { await touch("touchStart", [{ x: z.x, y: z.y }]); await touch("touchEnd", []); await page.waitForTimeout(80); }
  await expect.poll(async () => (await cam()).k).toBeCloseTo(2, 2);
  // pinch: two fingers spread apart
  const p = await emptyAt();
  await touch("touchStart", [{ x: p.x, y: p.y - 20 }]);
  await touch("touchStart", [{ x: p.x, y: p.y - 20 }, { x: p.x, y: p.y + 20 }]);
  for (let k = 1; k <= 8; k++) { await touch("touchMove", [{ x: p.x, y: p.y - 20 - k * 12 }, { x: p.x, y: p.y + 20 + k * 12 }]); await page.waitForTimeout(16); }
  await touch("touchEnd", []);
  const c1 = await cam();
  expect(c1.k).toBeGreaterThan(2.5);
  // one finger on empty space pans while zoomed
  const q = await emptyAt();
  await touch("touchStart", [{ x: q.x, y: q.y }]);
  for (let k = 1; k <= 6; k++) { await touch("touchMove", [{ x: q.x - k * 10, y: q.y }]); await page.waitForTimeout(16); }
  await touch("touchEnd", []);
  const c2 = await cam();
  expect(c2.k).toBeCloseTo(c1.k, 3);
  expect(Math.abs(c2.x - c1.x)).toBeGreaterThan(20);
  // a tap on a (zoomed) person on screen selects them
  const target = await page.evaluate(() => (window as unknown as { __egg: H }).__egg.list()
    .filter((b) => b.kind === "person" && !b.big && b.sx > 40 && b.sx < innerWidth - 40 && b.sy > 140 && b.sy < innerHeight - 140)[0]);
  expect(target).toBeTruthy();
  const at = await page.evaluate((id) => (window as unknown as { __egg: H }).__egg.list().find((b) => b.id === id)!, target.id);
  await touch("touchStart", [{ x: at.sx, y: at.sy }]);
  await touch("touchEnd", []);
  await expect.poll(() => page.evaluate((id) => (window as unknown as { __egg: H }).__egg.list().find((b) => b.id === id)!.big, target.id)).toBe(true);
});

test.describe("desktop", () => {
  test.use({ isMobile: false, hasTouch: false, viewport: { width: 1280, height: 800 } });
  test("org chart easter egg: the mouse wheel zooms around the pointer", async ({ page }) => {
    await login(page);
    const people = bigOrg().slice(0, 40).map((p, i, all) => ({ ...p, managerId: p.managerId && all.some((q) => q.id === p.managerId) ? p.managerId : null }));
    await page.route("**/api/directory/chart", (route) => route.fulfill({ json: { people } }));
    await page.goto("/people/chart");
    await page.getByTestId("org-fit").click();
    await page.waitForTimeout(700);
    await page.getByTestId("org-company").click();
    await expect(page.getByTestId("org-chart")).toHaveAttribute("data-egg", "play", { timeout: 12000 });
    const cam = () => page.evaluate(() => (window as unknown as { __egg: { cam: () => { k: number; x: number; y: number } } }).__egg.cam());
    await page.mouse.move(400, 300);
    for (let k = 0; k < 5; k++) { await page.mouse.wheel(0, -200); await page.waitForTimeout(30); }
    const c = await cam();
    expect(c.k).toBeGreaterThan(1.5);
    // the world point under the mouse stays there: screen 400 ↔ world (400 − x) / k
    expect(c.x).toBeLessThan(0);
    for (let k = 0; k < 10; k++) { await page.mouse.wheel(0, 400); await page.waitForTimeout(30); }
    expect((await cam()).k).toBe(1);
    await page.keyboard.press("Escape");
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("org-egg")).toHaveCount(0, { timeout: 15000 });
  });
});
