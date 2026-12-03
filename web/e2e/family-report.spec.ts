import { expect, test, type Page } from "@playwright/test";
import { familyState, mockFamily } from "./family-fixture";

// Family tenants: reporting a question as "wrong" first shows the family tree around the question's person
// ("Is someone missing here?") – adding the missing person instead of reporting, or "report anyway".
// Mocked family API (e2e/family-fixture.ts) + mocked game endpoints; only /api/me + login are real.

test.afterEach(async ({ page }) => { await page.unrouteAll({ behavior: "ignoreErrors" }); });
test.use({ viewport: { width: 390, height: 844 } });

async function login(page: Page) {
  const users = await (await page.request.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await page.request.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); sessionStorage.setItem("tg_family_landed", "1"); } catch { /* ignore */ } });
}

type Question = { template: string; textDe: string; options: string[]; reveal: Record<string, unknown> };

/** Plays one family question (answered wrong) against the mocked fixture; returns the state + report POST bodies. */
async function play(page: Page, q: Question, setup?: (s: ReturnType<typeof familyState>) => void) {
  const s = familyState();
  setup?.(s);
  await login(page);
  await mockFamily(page, s);
  const me = await (await page.request.get("/api/me")).json();
  const now = Date.now();
  const reports: unknown[] = [];
  await page.route("**/api/game/next", (r) => r.fulfill({ json: {
    id: `q-fam-report-${q.template}`, kind: "auto", template: q.template, category: "personal", textDe: q.textDe, textEn: q.textDe,
    options: q.options.map((o) => ({ de: o, en: o })), difficulty: 2, isQotd: false,
    expiresAt: new Date(now + 3_600_000).toISOString(), issuedAt: new Date(now).toISOString(), remainingMs: 60_000 } }));
  await page.route("**/api/game/shown", (r) => r.fulfill({ json: { set: true } }));
  await page.route("**/api/game/answer", (r) => r.fulfill({ json: {
    correct: false, skipped: false, correctIndex: 0, chosenIndex: 1, points: 0, basePoints: 0, dailyBonus: 0, answeredToday: 1, qotdBonus: 0, combo: 0,
    streakDays: 1, level: me.level, levelUp: false, creditEarned: false, credits: 0, creditProgress: 0, correctTotal: 0, ownQuestions: 0,
    createBlocked: false, totalPoints: me.stats.points, reveal: q.reveal } }));
  await page.route("**/api/game/instance/*/report", (r) => { reports.push(r.request().postDataJSON()); return r.fulfill({ json: { ok: true, offline: false } }); });
  await page.goto("/play");
  await page.getByTestId("option-1").click();
  await expect(page.getByTestId("result")).toBeVisible();
  await page.getByTestId("report-question").click();
  await expect(page.getByTestId("report-dialog")).toBeVisible();
  return { s, reports };
}

// The user's case: Sina recorded only herself as Martina's child, her sisters are missing → "1 child" was "wrong".
const martina: Question = {
  template: "fam_count_children", textDe: "Wie viele Kinder hat Martina Vollrath?", options: ["1", "3", "2", "4"],
  reveal: { personId: "p-martina", subjectId: "p-martina", subjectName: "Martina Vollrath", name: "Martina Vollrath", born: "1962",
    people: [{ id: "p-sina", name: "Sina Vollrath" }] },
};
const withMartina = (s: ReturnType<typeof familyState>) => {
  s.persons.push({ id: "p-martina", kind: "person", givenName: "Martina", surname: "Vollrath", gender: "f", birthDate: "1962-02-11", generation: 1, kinship: "deine Bekannte" },
    { id: "p-sina", kind: "person", givenName: "Sina", surname: "Vollrath", gender: "f", birthDate: "1990-09-04", generation: 2, kinship: "deine Bekannte" });
  s.relations.push({ id: "r-mv", kind: "parent", aId: "p-martina", bId: "p-sina" });
};

test("family 'wrong': the dialog grows with the recorded children and the missing-person hint; report anyway sends", async ({ page }) => {
  const { reports } = await play(page, martina, withMartina);
  await expect(page.getByTestId("report-check")).toHaveCount(0); // nothing before a reason is chosen
  await page.getByTestId("report-reason-wrong").check();
  // shown right away (before sending): Martina with her one recorded child + the question
  const check = page.getByTestId("report-check");
  await expect(check).toBeVisible();
  await expect(page.getByTestId("report-check-hint")).toContainText(/Fehlt hier vielleicht noch eine Person oder eine Korrektur\?|Is someone missing here, or does something need correcting\?/);
  await expect(page.getByTestId("report-check-person")).toHaveText("Martina Vollrath");
  await expect(check.getByTestId("group-children")).toContainText(/Kinder · 1|Children · 1/);
  await expect(check.getByTestId("relative")).toHaveCount(1);
  await expect(check.getByTestId("relative")).toContainText("Sina");
  // other reasons collapse it again
  await page.getByTestId("report-reason-offensive").check();
  await expect(page.getByTestId("report-check")).toHaveCount(0);
  await expect(page.getByTestId("report-submit")).toHaveText(/Melden|Report/);
  await page.getByTestId("report-reason-wrong").check();
  await expect(page.getByTestId("report-submit")).toHaveText(/Trotzdem melden|Report anyway/);
  // keys are ignored by the play page while the dialog is open (no "next"); focus off the radios (arrows would switch them)
  await page.getByTestId("report-check-hint").click({ position: { x: 5, y: 5 } });
  await page.keyboard.press("ArrowRight");
  await expect(page.getByTestId("question-text")).toHaveText("Wie viele Kinder hat Martina Vollrath?");
  await expect(check).toBeVisible();
  expect(reports).toHaveLength(0);
  await page.getByTestId("report-submit").click();
  await expect(page.getByTestId("report-done")).toContainText(/Danke, wir schauen uns das an|Thanks, we'll take a look/);
  expect(reports).toEqual([{ reason: "wrong", comment: "" }]);
  await page.getByTestId("report-close").click();
  await expect(page.getByTestId("report-question")).toBeDisabled();
});

test("family 'wrong': adding the missing sister (preset as Martina's child) closes the flow without reporting", async ({ page }) => {
  const { s, reports } = await play(page, martina, withMartina);
  await page.getByTestId("report-reason-wrong").check();
  await page.getByTestId("report-add-person").click();
  const dlg = page.getByTestId("add-person-dialog");
  await expect(dlg).toBeVisible();
  await dlg.getByTestId("person-given").fill("Lea");
  await dlg.getByTestId("person-surname").fill("Vollrath");
  await page.keyboard.press("Escape"); // close the surname suggestions
  await dlg.getByTestId("gender-f").click();
  await dlg.getByTestId("person-next").click();
  // preset from the question: "Lea Vollrath ist ein Kind von Martina Vollrath"
  await expect(dlg.getByTestId("person-sentence")).toContainText(/Lea Vollrath ist ein Kind von Martina Vollrath|Lea Vollrath is a child of Martina Vollrath/);
  await dlg.getByTestId("person-next").click();
  await dlg.getByTestId("person-save").click();
  await expect(dlg.getByTestId("person-created")).toBeVisible();
  expect(s.personBody).toMatchObject({ givenName: "Lea", relation: { kind: "child", otherId: "p-martina" } });
  await dlg.getByTestId("person-done").click();
  await expect(page.getByTestId("report-done")).toContainText(/künftige Fragen rechnen mit den neuen Angaben|future questions will use the new information/);
  expect(reports).toHaveLength(0);
  await page.getByTestId("report-close").click();
  await expect(page.getByTestId("report-question")).toContainText(/Ergänzt|Added/);
});

test("family 'wrong' on a question without a relative list: person + compact tree around them", async ({ page }) => {
  await play(page, { template: "fam_birth_year", textDe: "In welchem Jahr wurde Monika Hoffmann geboren?", options: ["1955", "1957", "1953", "1960"],
    reveal: { personId: "p-monika", subjectId: "p-monika", subjectName: "Monika Hoffmann", name: "Monika Hoffmann", born: "1955", highlight: "born" } });
  await page.getByTestId("report-reason-wrong").check();
  const check = page.getByTestId("report-check");
  await expect(check.getByTestId("report-check-person")).toHaveText("Monika Hoffmann");
  await expect(check.getByTestId("family-tree")).toHaveAttribute("data-selected", "p-monika");
  // read-only tree: no "open person" button, dragging a person only pans (relative positions stay)
  await expect(check.getByTestId("tree-card-open")).toHaveCount(0);
  const nodes = check.getByTestId("tree-node");
  const a = nodes.first(), b = nodes.nth(1);
  const rel = async () => { const [ba, bb] = [await a.boundingBox(), await b.boundingBox()]; return { x: bb!.x - ba!.x, y: bb!.y - ba!.y }; };
  await page.waitForTimeout(800); // camera glide + layout settle
  const before = await rel();
  const box = (await a.boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width / 2 + 60, box.y + box.height / 2 + 40, { steps: 8 });
  await page.mouse.up();
  await page.waitForTimeout(600);
  const after = await rel();
  expect(Math.abs(after.x - before.x)).toBeLessThan(2);
  expect(Math.abs(after.y - before.y)).toBeLessThan(2);
  // a double click opens the person in a new tab, the dialog stays
  const box2 = (await check.locator('[data-node-id="p-monika"]').boundingBox())!; // selected = centred in view
  const [tab] = await Promise.all([page.context().waitForEvent("page"),
    page.mouse.dblclick(box2.x + box2.width / 2, box2.y + box2.height / 2)]);
  await expect(tab).toHaveURL(/\/family\/p-/);
  await tab.close();
  await expect(check).toBeVisible();
});

test("family: other reasons send directly (no check step)", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  const me = await (await page.request.get("/api/me")).json();
  const now = Date.now();
  let posted = 0;
  await page.route("**/api/game/next", (r) => r.fulfill({ json: {
    id: "q-fam-report2", kind: "auto", template: "fam_count_children", category: "personal", textDe: "Wie viele Kinder hat Monika Hoffmann?", textEn: "x",
    options: ["2", "3", "1", "4"].map((o) => ({ de: o, en: o })), difficulty: 2, isQotd: false,
    expiresAt: new Date(now + 3_600_000).toISOString(), issuedAt: new Date(now).toISOString(), remainingMs: 60_000 } }));
  await page.route("**/api/game/shown", (r) => r.fulfill({ json: { set: true } }));
  await page.route("**/api/game/answer", (r) => r.fulfill({ json: {
    correct: true, skipped: false, correctIndex: 0, chosenIndex: 0, points: 10, basePoints: 10, dailyBonus: 0, answeredToday: 1, qotdBonus: 0, combo: 1,
    streakDays: 1, level: me.level, levelUp: false, creditEarned: false, credits: 0, creditProgress: 0, correctTotal: 1, ownQuestions: 0,
    createBlocked: false, totalPoints: me.stats.points, reveal: { personId: "p-monika", name: "Monika Hoffmann" } } }));
  await page.route("**/api/game/instance/*/report", (r) => { posted++; return r.fulfill({ json: { ok: true, offline: false } }); });
  await page.goto("/play");
  await page.getByTestId("option-0").click();
  await page.getByTestId("report-question").click();
  await page.getByTestId("report-reason-offensive").check();
  await page.getByTestId("report-submit").click();
  await expect(page.getByTestId("report-done")).toBeVisible();
  await expect(page.getByTestId("report-check")).toHaveCount(0);
  expect(posted).toBe(1);
});

test("age gap: the proof lists both birth dates and the gap (the correct answer)", async ({ page }) => {
  await play(page, { template: "fam_age_gap", textDe: "Wie groß ist der Altersunterschied zwischen Monika Hoffmann und Renate Hoffmann?",
    options: ["5 Jahre und 2 Monate", "4 Jahre", "6 Jahre", "3 Jahre und 1 Monat"],
    reveal: { personId: "p-monika", subjectId: "p-monika", subjectName: "Monika Hoffmann", name: "Monika Hoffmann", born: "1955",
      birthDate: "1955-04-02", highlight: "born",
      people: [{ id: "p-monika", name: "Monika Hoffmann", birthDate: "1955-04-02" },
        { id: "p-renate", name: "Renate Hoffmann", birthDate: "1960-06-20", kinship: "Schwester" }] } });
  const proof = page.getByTestId("reveal-proof");
  await expect(proof).toContainText(/2\. April 1955|April 2, 1955/);
  await expect(proof).toContainText(/20\. Juni 1960|June 20, 1960/);
  await expect(page.getByTestId("reveal-age-gap")).toContainText("5 Jahre und 2 Monate");
});

test("age gap: the proof lists both birth dates and the gap; the check offers to correct both persons", async ({ page }) => {
  await play(page, { template: "fam_age_gap", textDe: "Wie groß ist der Altersunterschied zwischen Monika Hoffmann und Renate Hoffmann?",
    options: ["5 Jahre und 2 Monate", "4 Jahre", "6 Jahre", "3 Jahre und 1 Monat"],
    reveal: { personId: "p-monika", subjectId: "p-monika", subjectName: "Monika Hoffmann", name: "Monika Hoffmann", born: "1955",
      birthDate: "1955-04-02", highlight: "born",
      people: [{ id: "p-monika", name: "Monika Hoffmann", birthDate: "1955-04-02" },
        { id: "p-renate", name: "Renate Hoffmann", birthDate: "1960-06-20", kinship: "Schwester" }] } });
  const proof = page.getByTestId("reveal-proof");
  await expect(proof).toContainText(/2\. April 1955|April 2, 1955/);
  await expect(proof).toContainText(/20\. Juni 1960|June 20, 1960/);
  await expect(page.getByTestId("reveal-age-gap")).toContainText("5 Jahre und 2 Monate");
  await page.getByTestId("report-reason-wrong").check();
  const fix = page.getByTestId("report-correct-person");
  await expect(fix).toHaveCount(2);
  await expect(fix.first()).toHaveAttribute("href", "/family/p-monika?edit=1");
  await expect(fix.first()).toHaveAttribute("target", "_blank");
  await expect(fix.nth(1)).toContainText("Renate Hoffmann");
});
