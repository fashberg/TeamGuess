import { expect, test, type Page } from "@playwright/test";
import { familyState, mockFamily } from "./family-fixture";

// Family home page: "Heute" card with today's birthdays, wedding anniversaries and death days (mocked GET /family/today),
// placed above the hero; fireworks only on the first visit of the day with a birthday/wedding.
test.afterEach(async ({ page }) => { await page.unrouteAll({ behavior: "ignoreErrors" }); });
// SHOTS=<dir> also writes 390px screenshots of the card (light + dark).
const SHOTS = process.env.SHOTS;
test.use({ viewport: { width: 390, height: 844 } });

async function login(page: Page) {
  const users = await (await page.request.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await page.request.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); sessionStorage.setItem("tg_family_landed", "1"); } catch { /* ignore */ } });
}

test("today card sits above the hero and renders birthday, wedding and death day", async ({ page }) => {
  const s = familyState();
  s.today = [
    { kind: "birthday", persons: [{ id: "p-sabine", name: "Sabine Weber" }], years: 46, self: true },
    { kind: "birthday", persons: [{ id: "p-anja", name: "Anja Brandt" }], years: 40 },
    { kind: "wedding", persons: [{ id: "p-monika", name: "Monika Hoffmann" }, { id: "p-klaus", name: "Klaus Hoffmann" }], years: 48 },
    { kind: "death", persons: [{ id: "p-werner", name: "Werner Brandt", gender: "m" }], years: 17, ageAtDeath: 71, ageToday: 88 },
  ];
  await login(page);
  await mockFamily(page, s);
  await page.goto("/");
  const card = page.getByTestId("family-today");
  await expect(card).toBeVisible();
  const hero = page.getByTestId("hero");
  await expect(hero).toBeVisible();
  expect((await card.boundingBox())!.y).toBeLessThan((await hero.boundingBox())!.y);

  const rows = card.getByTestId("today-event");
  await expect(rows).toHaveCount(4);
  await expect(rows.nth(0)).toHaveAttribute("data-self", "1");
  await expect(rows.nth(0)).toContainText("Alles Gute zum Geburtstag, Sabine!");
  await expect(rows.nth(1)).toContainText("Anja Brandt wird heute 40");
  const wedding = card.locator('[data-kind="wedding"]');
  await expect(wedding).toContainText("Monika & Klaus Hoffmann: 48. Hochzeitstag");
  await expect(wedding.getByTestId("today-person")).toHaveCount(2);
  const death = card.locator('[data-kind="death"]');
  await expect(death).toContainText("Heute vor 17 Jahren ist Werner Brandt gestorben");
  await expect(death.getByTestId("today-death-age")).toHaveText("Gestorben im Alter von 71 Jahren – er wäre heute 88 Jahre alt.");
  await expect(death.getByTestId("today-person")).toHaveAttribute("href", "/family/p-werner");
  // sombre: dark background, unlike the birthday row
  const bg = (sel: string) => card.locator(sel).first().evaluate((el) => getComputedStyle(el).backgroundColor);
  expect(await bg('[data-kind="death"]')).toBe("rgb(26, 26, 28)");
  expect(await bg('[data-kind="birthday"]')).not.toBe("rgb(26, 26, 28)");

  if (SHOTS) for (const scheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.evaluate((x) => { document.documentElement.classList.remove("light", "dark"); document.documentElement.classList.add(x); }, scheme);
    await page.waitForTimeout(200);
    await card.screenshot({ path: `${SHOTS}/family-today-${scheme}.png` });
  }

  // fireworks on the first visit of the day only
  await expect(card).toHaveAttribute("data-fireworks", "1");
  await page.reload();
  await expect(page.getByTestId("family-today")).toBeVisible();
  await page.waitForTimeout(300);
  await expect(page.getByTestId("family-today")).not.toHaveAttribute("data-fireworks", "1");

  await death.getByTestId("today-person").click();
  await expect(page).toHaveURL(/\/family\/p-werner$/);
});

test("death-only day: card without fireworks", async ({ page }) => {
  const s = familyState();
  s.today = [{ kind: "death", persons: [{ id: "p-helga", name: "Helga Brandt" }], years: 1 }];
  await login(page);
  await mockFamily(page, s);
  await page.goto("/");
  const card = page.getByTestId("family-today");
  await expect(card.locator('[data-kind="death"]')).toContainText("Heute vor einem Jahr ist Helga Brandt gestorben");
  await page.waitForTimeout(300);
  await expect(card).not.toHaveAttribute("data-fireworks", "1");
});

test("no events today: no card", async ({ page }) => {
  const s = familyState();
  await login(page);
  await mockFamily(page, s);
  const res = page.waitForResponse((r) => r.url().includes("/api/family/today"));
  await page.goto("/");
  await res;
  await expect(page.getByTestId("hero")).toBeVisible();
  await expect(page.getByTestId("family-today")).toHaveCount(0);
});

test("own birthday: the birthday song starts with the first click, not on other days", async ({ page }) => {
  await login(page);
  const settings = await (await page.request.get("/api/settings")).json();
  expect((await page.request.put("/api/settings", { data: { ...settings, audio: "all" } })).ok()).toBeTruthy();
  const s = familyState();
  s.today = [{ kind: "birthday", persons: [{ id: "p-sabine", name: "Sabine Weber" }], years: 46, self: true }];
  await mockFamily(page, s);
  const song: string[] = [];
  page.on("request", (r) => { if (r.url().includes("/audio/happy-birthday.mp3")) song.push(r.url()); });
  await page.goto("/");
  await expect(page.getByTestId("family-today")).toBeVisible();
  await page.getByTestId("hero").click({ position: { x: 10, y: 10 } });
  await expect.poll(() => song.length).toBeGreaterThan(0);

  // someone else's birthday: no song
  const other = familyState();
  other.today = [{ kind: "birthday", persons: [{ id: "p-anja", name: "Anja Brandt" }], years: 40 }];
  await page.unrouteAll({ behavior: "ignoreErrors" });
  await mockFamily(page, other);
  song.length = 0;
  await page.reload();
  await expect(page.getByTestId("family-today")).toBeVisible();
  await page.getByTestId("hero").click({ position: { x: 10, y: 10 } });
  await page.waitForTimeout(800);
  expect(song).toHaveLength(0);
});
