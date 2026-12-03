import { expect, test, type Page } from "@playwright/test";
import { familyState, mockFamily } from "./family-fixture";

// Family to-dos against the mocked family API (e2e/family-fixture.ts): a to-do with one parent known asks only for
// the missing one, opens the relation dialog prefilled (person fixed, only the missing kind, existing relations as
// chips), "Hinzufügen" keeps the dialog open with a list of added relations; "Diese Beziehung nicht erfassen" removes
// the to-do and shows a note with undo on the person page. SHOTS=<dir> writes 390px screenshots.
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
  await page.screenshot({ path: `${SHOTS}/family-todos-${name}.png`, fullPage: false });
}

/** Markus Weber has a mother (Hildegard) but no father. */
function stateWithMother() {
  const s = familyState();
  s.persons.push({ id: "p-hilde", kind: "person", givenName: "Hildegard", surname: "Weber", gender: "f", birthDate: "1950-02-03", generation: 1, kinship: "deine Schwiegermutter" });
  s.relations.push({ id: "r-hilde", kind: "parent", aId: "p-hilde", bId: "p-markus" });
  return s;
}

test("one parent known: to-do asks for the father, dialog prefilled, add keeps it open and clears the selection", async ({ page }) => {
  const s = stateWithMother();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/profile");
  const todo = page.getByTestId("todo-missing_father");
  await expect(todo).toContainText("Wer ist der Vater von Markus Weber?");
  await expect(page.getByTestId("todo-missing_parents")).toHaveCount(0);
  await todo.evaluate((el) => el.scrollIntoView({ block: "center" }));
  await shot(page, "card");

  await todo.getByTestId("todo-add-relation").click();
  const dlg = page.getByTestId("add-relation-dialog");
  await expect(dlg).toContainText("Beziehung zu Markus Weber");
  // only the missing kind, preselected; existing relations as chips
  await expect(dlg.getByTestId("rel-father")).toBeVisible();
  await expect(dlg.getByTestId("rel-mother")).toHaveCount(0);
  await expect(dlg.getByTestId("rel-child")).toHaveCount(0);
  await expect(dlg.getByTestId("existing-rel").filter({ hasText: "Hildegard Weber" })).toContainText("Mutter");
  await expect(dlg.getByTestId("relation-other")).toBeVisible();
  await dlg.getByTestId("relation-other").click();
  await page.getByRole("option", { name: /Bernd Brandt/ }).click();
  await expect(dlg.getByTestId("relation-sentence")).toContainText("Bernd Brandt ist der Vater von Markus Weber");
  await shot(page, "dialog");
  await expect(dlg.getByTestId("relation-save")).toHaveText("Hinzufügen");
  await dlg.getByTestId("relation-save").click();
  await expect(page.getByText("Danke! +50 Punkte")).toBeVisible();
  // dialog stays open: the added relation is listed, the selection is cleared, father is now complete
  await expect(dlg.getByTestId("relation-added-row")).toHaveText("Bernd Brandt ist der Vater von Markus Weber.");
  await expect(dlg.getByTestId("relation-other")).toHaveCount(0);
  await expect(dlg.getByTestId("relation-save")).toBeDisabled();
  await expect(dlg.getByTestId("rel-father")).toHaveClass(/Mui-disabled/);
  await expect(dlg.getByTestId("relation-disabled-hint")).toContainText("Beide Eltern sind schon eingetragen");
  await expect(dlg.getByTestId("existing-rel").filter({ hasText: "Bernd Brandt" })).toContainText("Vater");
  await shot(page, "dialog-added");
  expect(s.relations.some((r) => r.kind === "parent" && r.aId === "p-bernd" && r.bId === "p-markus")).toBe(true);
  await dlg.getByTestId("relation-done").click();
  await expect(dlg).toHaveCount(0);
  await expect(page.getByTestId("todo-missing_father")).toHaveCount(0);
});

test("'Diese Beziehung nicht erfassen' removes the to-do; the person page shows the note with undo", async ({ page }) => {
  const s = stateWithMother();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/profile");
  const todo = page.getByTestId("todo-missing_father");
  await expect(todo.getByTestId("todo-not-record")).toHaveText("Diese Beziehung nicht erfassen");
  await todo.getByTestId("todo-not-record").click();
  await expect(page.getByTestId("todo-missing_father")).toHaveCount(0);
  expect(s.notRecorded.get("p-markus")).toEqual(["father"]);

  await page.goto("/family/p-markus");
  const note = page.getByTestId("not-recorded-note");
  await expect(note).toHaveText("Vater: nicht erfasst");
  await note.scrollIntoViewIfNeeded();
  await shot(page, "person-note");
  await note.getByTestId("not-recorded-undo").click();
  await expect(page.getByTestId("not-recorded-note")).toHaveCount(0);
  await page.goto("/profile");
  await expect(page.getByTestId("todo-missing_father")).toBeVisible();
});

test("to-dos rotate: a window of five, 'Später' and 'nicht erfassen' make room for the next ones", async ({ page }) => {
  const s = familyState();
  for (const g of ["Eva", "Emil", "Ella", "Erik"]) // four children without birthday → four more to-dos (8 in total)
    s.persons.push({ id: `p-extra-${g.toLowerCase()}`, kind: "person", givenName: g, surname: "Weber", gender: "x", generation: 3, kinship: "dein Kind" });
  await login(page);
  await mockFamily(page, s);
  await page.goto("/profile");
  const card = page.getByTestId("family-todos");
  const rows = card.locator("[data-todo-key]");
  await expect(card.getByTestId("todo-count")).toHaveText("8");
  await expect(rows).toHaveCount(5);
  await expect(card.getByTestId("todos-more")).toContainText("Noch 3 weitere Aufgaben");
  await expect(rows.first()).toHaveAttribute("data-todo-key", /^unconfirmed_fact:/); // pinned: no "Später"
  await expect(rows.first().getByTestId("todo-skip")).toHaveCount(0);
  await expect(card.getByTestId("todo-missing_parents")).toBeVisible();
  await expect(card.getByText("Emil Weber")).toHaveCount(0);
  await shot(page, "rotate-before");

  // "Später" on the parents to-do → it moves to the back, Emil's birthday moves up
  await card.getByTestId("todo-missing_parents").getByTestId("todo-skip").click();
  await expect(card.getByTestId("todo-missing_parents")).toHaveCount(0);
  await expect(card.locator('[data-todo-key="missing_birthday:p-extra-emil:"]')).toBeVisible();
  await expect(rows).toHaveCount(5);
  await expect(card.getByTestId("todo-count")).toHaveText("8"); // still open, only put off

  // "nicht erfassen" on Eva's birthday → gone for good, Ella moves up, 7 left
  await card.locator('[data-todo-key="missing_birthday:p-extra-eva:"]').getByTestId("todo-not-record").click();
  await expect(card.locator('[data-todo-key="missing_birthday:p-extra-eva:"]')).toHaveCount(0);
  await expect(card.locator('[data-todo-key="missing_birthday:p-extra-ella:"]')).toBeVisible();
  await expect(card.getByTestId("todo-count")).toHaveText("7");
  await expect(card.getByTestId("todos-more")).toContainText("Noch 2 weitere Aufgaben");

  // "Mehr anzeigen" → the rest, the skipped one last
  await card.getByTestId("todos-show-more").click();
  await expect(rows).toHaveCount(7);
  await expect(rows.last()).toHaveAttribute("data-todo-key", /^missing_parents:p-markus:/);
  await expect(card.getByTestId("todos-more")).toHaveCount(0);
  await expect(card.getByTestId("todo-skip")).toHaveCount(0); // everything visible → nothing to rotate in
  await shot(page, "rotate-after");
});

test("'Wer sind die Eltern von …?' → new person: the gender from step 1 preselects father/mother in step 2", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/profile");
  const todo = page.getByTestId("todo-missing_parents");
  await todo.getByTestId("todo-add-person").click();
  await page.getByTestId("person-given").fill("Rolf");
  await page.getByTestId("gender-m").click();
  await page.getByTestId("person-next").click();
  await expect(page.getByTestId("rel-father")).toHaveClass(/MuiChip-filled/);
  await expect(page.getByTestId("rel-mother")).toHaveCount(0); // a man: male chips only
  await expect(page.getByTestId("person-sentence")).toContainText("Rolf ist der Vater von Markus Weber");
  // back, switch to female → Mutter
  await page.getByRole("button", { name: "Zurück" }).click();
  await page.getByTestId("gender-f").click();
  await page.getByTestId("person-next").click();
  await expect(page.getByTestId("rel-mother")).toHaveClass(/MuiChip-filled/);
  await page.getByTestId("person-next").click();
  await page.getByTestId("person-save").click();
  await expect(page.getByTestId("person-created")).toBeVisible();
  const rolf = s.persons.find((p) => p.givenName === "Rolf")!;
  expect(s.relations.some((r) => r.kind === "parent" && r.aId === rolf.id && r.bId === "p-markus")).toBe(true);
});

test("'Hast du ein Foto von …?' opens the photo dialog right away; saving removes the to-do", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/profile");
  const todo = page.getByTestId("todo-missing_photo");
  await todo.getByTestId("todo-photo").click();
  const dlg = page.getByTestId("photo-dialog");
  await expect(dlg).toBeVisible();
  const png = await page.evaluate(() => { const c = document.createElement("canvas"); c.width = 400; c.height = 400;
    const x = c.getContext("2d")!; x.fillStyle = "#c86"; x.fillRect(0, 0, 400, 400); return c.toDataURL("image/png").split(",")[1]; });
  await dlg.getByTestId("photo-file").setInputFiles({ name: "t.png", mimeType: "image/png", buffer: Buffer.from(png, "base64") });
  await dlg.getByTestId("photo-save").click();
  await expect(dlg).toHaveCount(0);
  expect(s.photos.has("p-thomas")).toBe(true);
  await expect(page.getByTestId("todo-missing_photo")).toHaveCount(0);
});

test("residence guesses: one place → 'Stimmt so' sets it; several → one button per place + 'Nichts davon'", async ({ page }) => {
  const s = familyState();
  s.residenceGuess = ["Kassel"];
  await login(page);
  await mockFamily(page, s);
  await page.goto("/profile");
  const todo = page.getByTestId("todo-residence_suggestion");
  await expect(todo).toContainText("Wohnt Thomas Hoffmann auch in Kassel?");
  await expect(todo.getByTestId("todo-residence-no")).toHaveText("Stimmt nicht (+25)");
  await todo.getByTestId("todo-residence-yes").click();
  await expect(page.getByText("Danke! +25 Punkte")).toBeVisible();
  expect(s.residenceAnswer).toEqual({ value: "Kassel" });
  await expect(page.getByTestId("todo-residence_suggestion")).toHaveCount(0);

  s.residenceGuess = ["Kassel", "Göttingen"];
  s.residenceAnswer = null;
  await page.reload();
  await expect(todo).toContainText("Wo wohnt Thomas Hoffmann?");
  await expect(todo.getByTestId("todo-residence-option")).toHaveText(["Kassel (+25)", "Göttingen (+25)"]);
  await todo.getByTestId("todo-residence-no").click();
  await expect(page.getByTestId("todo-residence_suggestion")).toHaveCount(0);
  expect(s.residenceAnswer).toEqual({ reject: ["Kassel", "Göttingen"] });
});

test("missing gender: 'Männlich' / 'Weiblich' / 'Nichts davon', +25 each", async ({ page }) => {
  const s = familyState();
  s.genderTodo = true;
  await login(page);
  await mockFamily(page, s);
  await page.goto("/profile");
  const todo = page.getByTestId("todo-missing_gender");
  await expect(todo).toContainText("Ist Thomas Hoffmann männlich oder weiblich?");
  await expect(todo.getByTestId("todo-gender-m")).toHaveText("Männlich (+25)");
  await expect(todo.getByTestId("todo-gender-f")).toHaveText("Weiblich (+25)");
  await expect(todo.getByTestId("todo-gender-none")).toHaveText("Nichts davon (+25)");
  await todo.getByTestId("todo-gender-m").click();
  await expect(page.getByText("Danke! +25 Punkte")).toBeVisible();
  expect(s.genderAnswer).toEqual({ gender: "m" });
  await expect(page.getByTestId("todo-missing_gender")).toHaveCount(0);
});

test("person page: couple suggestion below the stored relations with quick answers", async ({ page }) => {
  const s = familyState();
  s.coupleSuggestion = true;
  await login(page);
  await mockFamily(page, s);
  await page.goto("/family/p-monika");
  const sug = page.getByTestId("relations").getByTestId("relation-suggestion");
  await expect(sug).toContainText("Bernd Brandt und Ute Brandt – ein Paar? (gemeinsames Kind)");
  await sug.getByTestId("relation-suggestion-wasMarried").click();
  await expect.poll(() => s.suggestionAccepted).toEqual({ kind: "was_married", personId: "p-bernd", otherId: "p-ute" });
  await expect(page.getByTestId("relations").getByTestId("relation-suggestion")).toHaveCount(0);
});

test("to-do texts: the person's name links to their page", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  await page.goto("/profile");
  const link = page.getByTestId("todo-missing_photo").getByTestId("todo-person-link");
  await expect(link).toHaveText("Thomas Hoffmann");
  await expect(link).toHaveAttribute("href", "/family/p-thomas");
});
