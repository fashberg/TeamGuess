import { expect, test, type Page } from "@playwright/test";
import { familyState, mockFamily } from "./family-fixture";

// "Sind das alle Kinder?" against the mocked family API (e2e/family-fixture.ts, opt-in completeness): the to-do lists
// the known children and confirms them with PUT …/complete {aspect, childIds}; "Es fehlt noch jemand" opens the add
// dialog with a child preset and the to-do comes back afterwards (stale); a 409 "changed" shows a short info; the person
// page shows the status line with "Das sind alle" and undo. SHOTS=<dir> writes 390px screenshots.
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
  await page.screenshot({ path: `${SHOTS}/family-completeness-${name}.png`, fullPage: false });
}

/** Completeness on; the to-dos ask whether Monika (children: Sabine, Thomas) has more children. */
function state() {
  const s = familyState();
  s.completeness = new Map();
  s.completeTodo = "p-monika";
  return s;
}

test("to-do: known children shown, 'Korrekt, alle sind erfasst' confirms them with the shown child ids", async ({ page }) => {
  const s = state();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/profile");
  const todo = page.getByTestId("todo-complete_children");
  await expect(todo).toContainText("Ist es korrekt, dass Monika Hoffmann außer Sabine Weber und Thomas Hoffmann keine weiteren Kinder hat");
  await expect(todo.getByTestId("todo-complete-child")).toHaveText([/Sabine Weber$/, /Thomas Hoffmann$/]);
  await expect(todo.getByTestId("todo-points")).toHaveText("+25");
  await expect(todo.getByTestId("todo-complete-missing")).toHaveText("Es fehlt noch jemand");
  await todo.evaluate((el) => el.scrollIntoView({ block: "center" }));
  await shot(page, "todo");
  await todo.getByTestId("todo-complete-yes").click();
  await expect(page.getByText("Danke! +25 Punkte")).toBeVisible();
  expect(s.completeBody).toEqual({ aspect: "children", childIds: ["p-sabine", "p-thomas"] });
  await expect(page.getByTestId("todo-complete_children")).toHaveCount(0);
});

test("to-do: 'Es fehlt noch jemand' opens the add dialog as child of the person; the to-do asks again afterwards", async ({ page }) => {
  const s = state();
  s.completeness!.set("p-monika", { childIds: ["p-sabine"], by: null }); // stale: Thomas was added after the mark
  await login(page);
  await mockFamily(page, s);
  await page.goto("/profile");
  const todo = page.getByTestId("todo-complete_children");
  await expect(todo).toContainText("Sind es jetzt alle Kinder von Monika Hoffmann?");
  await todo.getByTestId("todo-complete-missing").click();
  const dlg = page.getByTestId("add-person-dialog");
  await dlg.getByTestId("person-given").fill("Petra");
  await dlg.getByTestId("gender-f").click();
  await dlg.getByTestId("person-next").click();
  await expect(dlg.getByTestId("person-sentence")).toContainText("Monika Hoffmann");
  await dlg.getByTestId("person-next").click();
  await dlg.getByTestId("person-save").click();
  await expect(page.getByTestId("person-created")).toBeVisible();
  const petra = s.persons.find((p) => p.givenName === "Petra")!;
  expect(s.relations.some((r) => r.kind === "parent" && r.aId === "p-monika" && r.bId === petra.id)).toBe(true);
  await dlg.getByTestId("person-done").click();
  await expect(dlg).toHaveCount(0);
  // same to-do again, now with the new child
  await expect(page.getByTestId("todo-complete_children").getByTestId("todo-complete-child")).toHaveText([/Sabine Weber$/, /Thomas Hoffmann$/, /Petra$/]);
});

test("to-do: 409 'changed' shows a short info and keeps the to-do", async ({ page }) => {
  const s = state();
  s.completeConflict = true;
  await login(page);
  await mockFamily(page, s);
  await page.goto("/profile");
  await page.getByTestId("todo-complete_children").getByTestId("todo-complete-yes").click();
  await expect(page.getByText("Inzwischen wurde etwas geändert – bitte nochmal prüfen.")).toBeVisible();
  await expect(page.getByTestId("todo-complete_children")).toBeVisible();
  expect(s.completeness!.has("p-monika")).toBe(false);
});

test("person page: status line, 'Das sind alle' and undo; minors show nothing", async ({ page }) => {
  const s = state();
  s.completeTodo = null;
  await login(page);
  await mockFamily(page, s);
  await page.goto("/family/p-monika");
  const box = page.getByTestId("children-complete");
  await expect(box.getByTestId("children-complete-status")).toHaveText("Kinder: noch nicht bestätigt");
  await expect(box.getByTestId("children-complete-undo")).toHaveCount(0);
  await box.getByTestId("children-complete-set").click();
  await expect(page.getByText("Danke! +25 Punkte")).toBeVisible();
  expect(s.completeBody).toEqual({ aspect: "children", childIds: ["p-sabine", "p-thomas"] });
  await expect(box.getByTestId("children-complete-status")).toHaveText("Kinder: vollständig ✓ (bestätigt von Sabine Weber)");
  await expect(box.getByTestId("children-complete-set")).toHaveCount(0);
  await box.scrollIntoViewIfNeeded();
  await shot(page, "person");
  await box.getByTestId("children-complete-undo").click();
  await expect(page.getByText("Bestätigung zurückgenommen.")).toBeVisible();
  await expect(box.getByTestId("children-complete-status")).toHaveText("Kinder: noch nicht bestätigt");
  expect(s.completeness!.has("p-monika")).toBe(false);

  // stale mark: a child added after the confirmation
  s.completeness!.set("p-monika", { childIds: ["p-sabine"], by: { id: "u-x", name: "Sina" } });
  await page.reload();
  await expect(box.getByTestId("children-complete-status")).toHaveText("Kinder: neue Kinder seit der Bestätigung – bitte nochmal prüfen");
  await expect(box.getByTestId("children-complete-set")).toBeVisible();

  // minor (Finn, born 2011): implicitly complete → no line
  await page.goto("/family/p-finn");
  await expect(page.getByTestId("family-person")).toBeVisible();
  await expect(page.getByTestId("children-complete")).toHaveCount(0);
});
