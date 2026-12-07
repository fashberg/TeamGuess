import { mkdirSync } from "node:fs";
import { expect, test, type Page } from "@playwright/test";
import { acmeBrandView, routeAcmeAssets } from "./brand";

// Lobby screen (/<slug>/dashboard/?authcode=…) against a mocked /api/lobby: always English (the project runs with
// locale de-DE), every scene renders on the 1080×1920 canvas, QR codes are present, the loop advances on its own, keeps the last data on API errors and letterboxes on
// other screen formats. Screenshots of every scene go to ../e2e-results/lobby/.

const SHOTS = "../e2e-results/lobby";
const COLORS = ["#6dcff5", "#50eb6a", "#f7da62", "#ff8a65", "#ba68c8", "#4db6ac", "#7986cb", "#e57373"];

/** Simple illustrated "photo": coloured square with a head silhouette. */
function svgPhoto(n: number) {
  const c = COLORS[n % COLORS.length];
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><rect width="100" height="100" fill="${c}"/>`
    + `<circle cx="50" cy="40" r="20" fill="#fff" opacity=".85"/><rect x="20" y="66" width="60" height="40" rx="24" fill="#fff" opacity=".85"/></svg>`;
}

const media = (n: number) => `/api/lobby/demo/media/loop/${n}`;
const names = ["Anna Albers", "Ben Brandt", "Carla Claasen", "Dirk Dietz", "Eva Ebert", "Finn Fuchs", "Greta Gruber"];
const depts = ["Organizational Development", "System Administration", "HR", "Finance"]; // long names must fit (rows 4+)
const board = (base: number) => names.map((name, i) => ({ rank: i + 1, name, photo: i === 3 ? undefined : media(i), points: base - i * 137,
  department: depts[i % 4] }));
const person = (i: number) => ({ de: names[i], en: names[i], image: media(i), person: true });

// QR placeholder with a QR-like pixel pattern (the real one is a PNG from the API)
const QR = "data:image/svg+xml;base64," + Buffer.from(
  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 29 29" shape-rendering="crispEdges"><rect width="29" height="29" fill="#fff"/>`
  + Array.from({ length: 29 * 29 }, (_, k) => ((k * 7919) % 11 < 5 ? `<rect x="${k % 29}" y="${Math.floor(k / 29)}" width="1" height="1"/>` : "")).join("")
  + `</svg>`).toString("base64");

function lobbyData(edition: "company" | "family" = "company") {
  return {
    // company: the custom skin with the example brand package (examples/company-skin)
    tenant: edition === "family" ? { name: "Familie Brandt", slug: "demo", edition, skin: "default" }
      : { name: "Acme", slug: "demo", edition, skin: "company", brand: acmeBrandView("demo") },
    joinUrl: "https://teamguess.example.com",
    qr: QR,
    week: board(1240),
    all: board(48210),
    quiz: [
      { kind: "general", category: "company", textDe: "In welchem Jahr wurde das Unternehmen gegründet?", textEn: "In which year was the company founded?",
        options: [{ de: "2009", en: "2009" }, { de: "2012", en: "2012" }, { de: "2015", en: "2015" }, { de: "2018", en: "2018" }], correct: 1 },
      { kind: "perspective", template: "photo_who", textDe: "Wer ist das?", textEn: "Who is this?",
        image: media(2), options: [person(0), person(2), person(5), person(6)], correct: 1,
        reveal: { name: names[2], image: media(2), title: "Head of People", department: "HR", departments: ["HR"], highlight: "name" } },
      { kind: "general", category: "special", textDe: "Welche Abteilung hat die meisten Kolleg:innen?", textEn: "Which department has the most colleagues?",
        options: depts.map((d) => ({ de: d, en: d })), correct: 1,
        reveal: { facts: [{ label: "R&D", count: 23, correct: true }, { label: "Sales", count: 17 }, { label: "Finance", count: 9 }, { label: "HR", count: 5 },
          { label: "Legal", count: 4 }, { label: "IT", count: 3 }] } },
      { kind: "perspective", template: "name_photo", photoOnly: true,
        textDe: `Welches Foto zeigt ${names[6]}?`, textEn: `Which photo shows ${names[6]}?`,
        options: [person(3), person(6), person(0), person(4)], correct: 1,
        reveal: { name: names[6], image: media(6), title: "Consultant", department: "Sales", departments: ["Sales"], highlight: "name" } },
      { kind: "general", category: "company", textDe: "Wer hat unser Sommerfest 2026 organisiert?", textEn: "Who organised our 2026 summer party?",
        options: [person(5), person(1), person(3), person(2)], correct: 2,
        reveal: { name: names[3], title: "Office Manager", department: "Finance", departments: ["Finance"], highlight: "name" } },
      { kind: "perspective", template: "dept_count",
        textDe: "Wie viele Kolleg:innen arbeiten in HR?", textEn: "How many colleagues work in HR?",
        options: [{ de: "17", en: "17" }, { de: "11", en: "11" }, { de: "14", en: "14" }, { de: "20", en: "20" }], correct: 0,
        // 17 people: more than the 6 visible → the list scrolls during the reveal
        reveal: { people: Array.from({ length: 17 }, (_, i) => ({ id: "", name: `${names[i % 7]} ${i + 1}`, image: media(i % 7), department: "HR" })) } },
    ],
  };
}

async function mockLobby(page: Page, data: object | (() => { status: number; body?: object })) {
  const requests: string[] = [];
  await routeAcmeAssets(page);
  await page.route("**/api/lobby/demo/media/**", (route) => {
    const n = Number(route.request().url().split("/").pop());
    return route.fulfill({ status: 200, contentType: "image/svg+xml", body: svgPhoto(n) });
  });
  await page.route("**/api/lobby/demo/session", (route) => {
    requests.push(route.request().headers()["x-lobby-code"] ?? "");
    return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ ok: true }) });
  });
  await page.route("**/api/lobby/demo", (route) => {
    requests.push(route.request().headers()["x-lobby-code"] ?? "");
    const r = typeof data === "function" ? (data as () => { status: number; body?: object })() : { status: 200, body: data };
    return route.fulfill({ status: r.status, contentType: "application/json", body: JSON.stringify(r.body ?? { error: "x" }) });
  });
  page.on("request", (r) => { if (r.url().includes("/api/me")) requests.push("ME"); });
  return requests;
}

test.describe("lobby screen", () => {
  test.use({ viewport: { width: 1080, height: 1920 }, deviceScaleFactor: 1, isMobile: false, hasTouch: false });

  test("every scene renders on the 9:16 canvas (screenshots)", async ({ page }) => {
    test.setTimeout(120_000);
    mkdirSync(SHOTS, { recursive: true });
    const requests = await mockLobby(page, lobbyData());
    // scene order: intro, week, all, 6 × (question, reveal), outro
    const scenes: [string, string][] = [["01-intro", "lobby-intro"], ["02-week", "lobby-board-week"], ["03-all", "lobby-board-all"]];
    for (let i = 0; i < 6; i++) scenes.push([`${String(4 + 2 * i).padStart(2, "0")}-q${i + 1}-question`, "lobby-question"],
      [`${String(5 + 2 * i).padStart(2, "0")}-q${i + 1}-reveal`, "lobby-reveal-scene"]);
    scenes.push(["16-outro", "lobby-outro"]);
    for (const [idx, [name, testId]] of scenes.entries()) {
      await page.goto(`/demo/dashboard/?authcode=secret-code&scene=${idx}&hold=1`);
      await expect(page.getByTestId(testId)).toBeVisible();
      await page.waitForTimeout(3500); // let the entry animations and count-ups finish (sizes are measured after them)
      const box = await page.getByTestId("lobby-canvas").boundingBox();
      expect(Math.round(box!.width)).toBe(1080);
      expect(Math.round(box!.height)).toBe(1920);
      if (testId === "lobby-outro") {
        await expect(page.getByTestId("lobby-qr-large")).toBeVisible();
        await expect(page.getByTestId("lobby-strip")).toHaveCount(0);
        expect((await page.getByTestId("lobby-qr-large").boundingBox())!.width).toBeGreaterThanOrEqual(700);
      } else {
        await expect(page.getByTestId("lobby-qr-small")).toBeVisible();
        expect((await page.getByTestId("lobby-qr-small").boundingBox())!.width).toBeGreaterThanOrEqual(220);
        await expect(page.getByTestId("lobby-strip")).toContainText("teamguess.example.com");
      }
      if (testId.startsWith("lobby-board")) {
        await expect(page.getByTestId("lobby-podium")).toHaveCount(3);
        await expect(page.getByTestId("lobby-row")).toHaveCount(4);
        // names and departments of ranks 4+ are not truncated (with 4-digit points)
        for (const el of [...await page.getByTestId("lobby-row-name").all(), ...await page.getByTestId("lobby-row-dept").all()]) {
          expect(await el.evaluate((e) => e.scrollHeight <= e.clientHeight + 1), await el.textContent() ?? "").toBe(true);
        }
      }
      if (testId === "lobby-question") {
        await expect(page.getByTestId("lobby-option")).toHaveCount(4);
        await expect(page.getByTestId("lobby-countdown")).toBeVisible();
      }
      if (testId === "lobby-reveal-scene") {
        await expect(page.locator('[data-testid="lobby-option"][data-correct="true"]')).toHaveCount(1);
        await expect(page.getByTestId("lobby-reveal")).toBeVisible();
        // the reveal card sits between question and answers without overlapping them
        const card = (await page.getByTestId("lobby-reveal").boundingBox())!;
        const firstOption = (await page.getByTestId("lobby-option").first().boundingBox())!;
        const text = (await page.getByTestId("lobby-question-text").boundingBox())!;
        expect(card.y + card.height).toBeLessThanOrEqual(firstOption.y + 1);
        expect(card.y).toBeGreaterThanOrEqual(text.y + text.height - 1);
      }
      // nothing overflows the main area into the strip
      if (testId !== "lobby-outro") {
        const strip = (await page.getByTestId("lobby-strip").boundingBox())!;
        for (const sel of ["lobby-row", "lobby-option"]) {
          for (const el of await page.getByTestId(sel).all()) expect((await el.boundingBox())!.y + (await el.boundingBox())!.height).toBeLessThanOrEqual(strip.y + 1);
        }
      }
      await page.screenshot({ path: `${SHOTS}/${name}.png` });
    }
    await expect(page.getByTestId("lobby-canvas")).toHaveAttribute("data-skin", "company");
    // English despite the German browser: UI texts and the English question/answer versions
    await page.goto("/demo/dashboard/?authcode=secret-code&scene=5&hold=1");
    await expect(page.getByTestId("lobby-question-text")).toHaveText("Who is this?");
    await expect(page.getByTestId("lobby-quiz-count")).toHaveText("Question 2 of 6");
    await expect(page.getByTestId("lobby-canvas")).not.toContainText(names[4]); // the random player behind a question is never shown
    await expect(page.getByTestId("lobby-strip")).toContainText("Join in at:");
    await page.goto("/demo/dashboard/?authcode=secret-code&scene=3&hold=1");
    await expect(page.getByTestId("lobby-question-text")).toHaveText("In which year was the company founded?");
    expect(requests.every((c) => c === "secret-code")).toBe(true); // code sent as header, never a session lookup
    // the code was exchanged for a cookie and left the address bar; the other parameters stay
    await expect(page).not.toHaveURL(/authcode/);
    expect(page.url()).toContain("scene=3");
    expect(requests).not.toContain("ME");
  });

  test("long questions with photo answers: text, answers and strip never overlap; newbie stamp on photos only at the reveal", async ({ page }) => {
    mkdirSync(SHOTS, { recursive: true });
    const long = "Which photo shows the colleague who organised the big summer party with the whole team and the families in 2026?";
    const d = lobbyData();
    // name_photo (photos only, scene 9) and the company question with labelled photos (scene 11): three-line texts;
    // two answers are newbies
    d.quiz[3] = { ...d.quiz[3], textEn: long, options: d.quiz[3].options.map((o, i) => ({ ...o, newbie: i === 1 })) };
    d.quiz[4] = { ...d.quiz[4], textEn: long + " And who helped?", options: d.quiz[4].options.map((o, i) => ({ ...o, newbie: i === 0 })) };
    await mockLobby(page, d);
    for (const [scene, name] of [[9, "photos"], [10, "photos-reveal"], [11, "labelled"], [12, "labelled-reveal"]] as const) {
      await page.goto(`/demo/dashboard/?authcode=secret-code&scene=${scene}&hold=1`);
      const text = page.getByTestId("lobby-question-text");
      await expect(text).toBeVisible();
      await page.waitForTimeout(2500); // entry animations
      const tb = (await text.boundingBox())!;
      const opts = page.getByTestId("lobby-option");
      const strip = (await page.getByTestId("lobby-strip").boundingBox())!;
      const middle = (await page.getByTestId("lobby-middle").boundingBox())!; // reveal card (or empty)
      expect(middle.y, `${name}: reveal area starts below the question text`).toBeGreaterThanOrEqual(tb.y + tb.height - 1);
      const answers = (await page.getByTestId("lobby-answers").boundingBox())!;
      expect(answers.y, `${name}: answers start below the reveal area`).toBeGreaterThanOrEqual(middle.y + middle.height - 1);
      for (let i = 0; i < 4; i++) {
        const ob = (await opts.nth(i).boundingBox())!;
        expect(ob.y, `${name}: answer ${i} starts below the question text`).toBeGreaterThanOrEqual(tb.y + tb.height);
        expect(ob.y + ob.height, `${name}: answer ${i} ends above the strip`).toBeLessThanOrEqual(strip.y);
      }
      // newbie mark only with the answer, never while guessing
      await expect(page.getByTestId("lobby-newbie")).toHaveCount(name.endsWith("-reveal") ? 1 : 0);
      await page.screenshot({ path: `${SHOTS}/long-question-${name}.png` });
    }
  });

  test("week board without points says so instead of being skipped", async ({ page }) => {
    mkdirSync(SHOTS, { recursive: true });
    await mockLobby(page, { ...lobbyData(), week: [] });
    await page.goto("/demo/dashboard/?authcode=secret-code&scene=1&hold=1");
    await expect(page.getByTestId("lobby-board-week")).toBeVisible();
    await expect(page.getByTestId("lobby-board-empty")).toContainText("Nobody has played this week yet? Let's go!");
    await page.waitForTimeout(1500);
    await page.screenshot({ path: `${SHOTS}/02-week-empty.png` });
  });

  test("loop advances by itself and keeps the last data on API errors", async ({ page }) => {
    let calls = 0;
    await page.clock.install();
    await mockLobby(page, () => (++calls === 1 ? { status: 200, body: lobbyData() } : { status: 500 }));
    await page.goto("/demo/dashboard/?authcode=secret-code");
    await expect(page.getByTestId("lobby-intro")).toBeVisible();
    await page.clock.runFor(10_500);
    await expect(page.getByTestId("lobby-board-week")).toBeVisible();
    await page.clock.runFor(15_000); // leaderboards 15 s each
    await expect(page.getByTestId("lobby-board-all")).toBeVisible();
    await page.clock.runFor(15_000);
    await expect(page.getByTestId("lobby-question")).toBeVisible();
    await expect(page.getByTestId("lobby-quiz-count")).toHaveText("Question 1 of 6"); // mock data: 6 questions
    await page.clock.runFor(15_000); // countdown 15 s
    await expect(page.getByTestId("lobby-reveal-scene")).toBeVisible();
    await page.clock.runFor(5_000); // reveal 5 s
    await expect(page.getByTestId("lobby-quiz-count")).toHaveText("Question 2 of 6");
    await page.clock.runFor(5 * 20_000);
    await expect(page.getByTestId("lobby-outro")).toBeVisible();
    await page.clock.runFor(20_500); // outro 20 s; fetch failed (500) → next loop with the old data
    await expect(page.getByTestId("lobby-intro")).toBeVisible();
    await expect(page.getByTestId("lobby-intro")).toContainText("Acme");
    expect(calls).toBe(2);
  });

  test("loop always lasts 160 s: empty boards and fewer questions are filled up", async ({ page }) => {
    await page.clock.install();
    const d = lobbyData();
    await mockLobby(page, { ...d, week: [], all: [], quiz: d.quiz.slice(0, 3) });
    await page.goto("/demo/dashboard/?authcode=secret-code");
    await expect(page.getByTestId("lobby-intro")).toBeVisible();
    await page.clock.runFor(10_500);
    await expect(page.getByTestId("lobby-board-empty")).toBeVisible();
    await page.clock.runFor(15_000); // no overall board → the week board stays 30 s
    await expect(page.getByTestId("lobby-board-empty")).toBeVisible();
    await page.clock.runFor(15_000);
    await expect(page.getByTestId("lobby-question")).toBeVisible();
    await page.clock.runFor(3 * 20_000);
    await expect(page.getByTestId("lobby-outro")).toBeVisible();
    await page.clock.runFor(55_000); // 2 missing questions → outro 20 + 40 s
    await expect(page.getByTestId("lobby-outro")).toBeVisible();
    await page.clock.runFor(5_000);
    await expect(page.getByTestId("lobby-intro")).toBeVisible();
  });

  test("long reveal lists scroll: start after 2 s, reach the end 2 s before the reveal ends", async ({ page }) => {
    // real time: the scroll is a Web Animation (document timeline), which page.clock doesn't drive
    await mockLobby(page, lobbyData());
    for (const [scene, id] of [[14, "lobby-proof"], [8, "lobby-facts"]] as const) {
      await page.goto(`/demo/dashboard/?authcode=secret-code&scene=${scene}&hold=1`);
      const view = page.getByTestId(id), list = page.getByTestId(`${id}-list`);
      await expect(list).toBeVisible();
      const top = async () => (await list.boundingBox())!.y - (await view.boundingBox())!.y;
      await page.waitForTimeout(1_200);
      expect(await top()).toBe(0); // still at the top during the first 2 s
      await page.waitForTimeout(2_300); // reveal 5 s: scrolling runs from 2 s to 3 s
      const end = (await view.boundingBox())!.height - (await list.boundingBox())!.height;
      expect(end).toBeLessThan(0);
      expect(Math.abs((await top()) - end)).toBeLessThanOrEqual(1); // the last row is visible
    }
  });

  test("invalid link", async ({ page }) => {
    await mockLobby(page, () => ({ status: 401, body: { error: "invalid_code" } }));
    await page.goto("/demo/dashboard/?authcode=wrong");
    await expect(page.getByTestId("lobby-invalid")).toBeVisible();
  });

  test("not frameable unless the tenant allows an origin; the rest of the app never", async ({ request }) => {
    for (const path of ["/demo/dashboard", "/login", "/"]) {
      const res = await request.get(path, { maxRedirects: 0 });
      expect(res.headers()["content-security-policy"], path).toContain("frame-ancestors 'none'");
      expect(res.headers()["x-frame-options"], path).toBe("DENY");
    }
  });

  test("always dark, even with a light colour scheme preference", async ({ page }) => {
    await page.emulateMedia({ colorScheme: "light" });
    await mockLobby(page, lobbyData("family"));
    await page.goto("/demo/dashboard/?authcode=secret-code&scene=1&hold=1");
    await expect(page.getByTestId("lobby-board-week")).toBeVisible();
    // default skin, dark preview background #0f1020
    await expect(page.getByTestId("lobby-canvas")).toHaveCSS("background-color", "rgb(15, 16, 32)");
    await expect(page.getByTestId("lobby-viewport")).toHaveCSS("color-scheme", "dark");
  });

  test("URL parameters: theme=light and lang=de; invalid values fall back to dark/English", async ({ page }) => {
    await mockLobby(page, lobbyData());
    await page.goto("/demo/dashboard/?authcode=secret-code&scene=3&hold=1&theme=light&lang=de");
    await expect(page.getByTestId("lobby-question-text")).toHaveText("In welchem Jahr wurde das Unternehmen gegründet?");
    await expect(page.getByTestId("lobby-quiz-count")).toHaveText("Frage 1 von 6");
    await expect(page.getByTestId("lobby-strip")).toContainText("Mitmachen unter:");
    await expect(page.getByTestId("lobby-viewport")).toHaveCSS("color-scheme", "light");
    await expect(page.getByTestId("lobby-canvas")).toHaveCSS("background-color", "rgb(243, 246, 246)"); // light page background of the brand package
    mkdirSync(SHOTS, { recursive: true });
    await page.waitForTimeout(3500);
    await page.screenshot({ path: `${SHOTS}/18-light-de-question.png` });
    await page.goto("/demo/dashboard/?authcode=secret-code&scene=1&hold=1&theme=light&lang=de");
    await page.waitForTimeout(3500);
    // the longer German title stays on one line: all four rows stay above the strip
    const strip = (await page.getByTestId("lobby-strip").boundingBox())!;
    const last = (await page.getByTestId("lobby-row").last().boundingBox())!;
    expect(last.y + last.height).toBeLessThanOrEqual(strip.y + 1);
    await page.screenshot({ path: `${SHOTS}/19-light-de-week.png` });
    await page.goto("/demo/dashboard/?authcode=secret-code&scene=3&hold=1&theme=pink&lang=fr");
    await expect(page.getByTestId("lobby-quiz-count")).toHaveText("Question 1 of 6");
    await expect(page.getByTestId("lobby-viewport")).toHaveCSS("color-scheme", "dark");
  });

  test("family edition wording", async ({ page }) => {
    await mockLobby(page, lobbyData("family"));
    await page.goto("/demo/dashboard/?authcode=secret-code&scene=0&hold=1");
    await expect(page.getByTestId("lobby-intro")).toContainText("How well do you know your family?");
    await expect(page.getByTestId("lobby-canvas")).not.toContainText(/colleague|team\b|compan/i);
  });
});

test.describe("lobby screen on a landscape display", () => {
  test.use({ viewport: { width: 1920, height: 1080 }, deviceScaleFactor: 1, isMobile: false, hasTouch: false });

  test("keeps 9:16 with letterboxing", async ({ page }) => {
    await mockLobby(page, lobbyData());
    await page.goto("/demo/dashboard/?authcode=secret-code&scene=1&hold=1");
    await expect(page.getByTestId("lobby-board-week")).toBeVisible();
    const box = (await page.getByTestId("lobby-canvas").boundingBox())!;
    expect(Math.round(box.height)).toBe(1080);
    expect(Math.round(box.width)).toBe(608); // 1080 × 9/16
    expect(Math.round(box.x)).toBe(Math.round((1920 - box.width) / 2));
    mkdirSync(SHOTS, { recursive: true });
    await page.waitForTimeout(3500);
    await page.screenshot({ path: `${SHOTS}/17-landscape-letterbox.png` });
  });
});
