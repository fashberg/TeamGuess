import { expect, test, type APIRequestContext, type Page } from "@playwright/test";

// Tenant question language "de": a player with English UI sees German question texts (the API collapses the
// DE/EN pairs) while the UI labels stay English; the question editor offers German only, without AI preview.
// The demo tenant's setting is switched for this test only and restored afterwards (no other spec depends on it).

type TenantRow = Record<string, unknown> & { id: string; slug: string; settings: Record<string, unknown> };

async function setQuestionLanguages(req: APIRequestContext, value: "both" | "de" | "en") {
  await req.put("/api/me/admin-mode", { data: { on: true } }); // playing switched the admin mode off
  const tenants = (await (await req.get("/api/admin/tenants")).json()).tenants as TenantRow[];
  const demo = tenants.find((t) => t.slug === "demo");
  expect(demo, "demo tenant").toBeTruthy();
  // full object like global-setup (the update replaces name/domains/status); settings are merged
  const res = await req.put(`/api/admin/tenants/${demo!.id}`, { data: {
    name: demo!.name, slug: demo!.slug, entraTenantId: demo!.entraTenantId, emailDomains: demo!.emailDomains,
    graphClientId: demo!.graphClientId, status: demo!.status, settings: { questionLanguages: value },
  } });
  expect(res.ok(), await res.text()).toBeTruthy();
}

async function devLoginEnglish(page: Page) {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  // English UI regardless of the stored setting: the shell mirrors settings.locale into the tg_locale cookie
  await page.route("**/api/me", async (route) => {
    const res = await route.fetch();
    const json = await res.json();
    if (json.settings) json.settings.locale = "en";
    await route.fulfill({ response: res, json });
  });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill("Sam Admin");
  await page.getByTestId("dev-user").filter({ hasText: "Sam Admin" }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
}

test("single question language: German questions in an English UI, editor without translation", async ({ browser }) => {
  test.setTimeout(120_000);
  const ctx = await browser.newContext({ locale: "en-US" });
  await ctx.addCookies([{ name: "tg_locale", value: "en", url: test.info().project.use.baseURL ?? "http://localhost:1337" }]);
  const page = await ctx.newPage();
  await devLoginEnglish(page);
  await setQuestionLanguages(page.request, "de");
  try {
    await page.reload();
    const me = await (await page.request.get("/api/me")).json();
    expect(me.tenant.questionLanguages).toBe("de");

    // play: payload collapsed to German, shown as is; UI labels English
    const next = page.waitForResponse((r) => r.url().includes("/api/game/next") && r.status() === 200);
    await page.getByTestId("play-button").click();
    const q = await (await next).json();
    expect(q.textEn).toBe(q.textDe);
    for (const o of q.options as { de: string; en: string }[]) expect(o.en).toBe(o.de);
    await expect(page.getByTestId("question-text")).toHaveText(q.textDe);
    await expect(page.getByTestId("skip")).toContainText("Skip");
    await page.getByTestId("skip").click();
    await expect(page.getByTestId("result")).toContainText("Skipped");

    // editor: German only, no live translation (and no translate request)
    let translateCalls = 0;
    await page.route("**/api/questions/translate", (route) => { translateCalls++; return route.continue(); });
    await page.route("**/api/questions/eligibility", async (route) => {
      const res = await route.fetch();
      const json = await res.json();
      await route.fulfill({ response: res, json: { ...json, canCreate: true, credits: Math.max(1, json.credits ?? 0), reason: undefined } });
    });
    await page.goto("/create");
    await page.getByTestId("cat-personal").click();
    await expect(page.getByTestId("question-input")).toBeVisible(); // one click on the box continues to step 2
    await expect(page.getByTestId("question-input")).toBeFocused(); // cursor in the question field
    await expect(page.getByTestId("question-lang-fixed")).toHaveCount(0); // no language notice …
    await expect(page.getByTestId("live-translation")).toHaveCount(0); // … no translation box
    await expect(page.getByTestId("ai-quota")).toHaveCount(0); // … and no AI counter
    const input = page.getByTestId("question-input");
    await input.fill("Wer von uns hat schon einmal in Rom gewohnt?");
    await input.blur();
    await page.waitForTimeout(400);
    expect(translateCalls).toBe(0);
    expect((await page.request.post("/api/questions/translate", { data: { text: "Wer von uns war in Rom?" } })).status()).toBe(409);
    // the step dots go back: step 1 (category) again
    await page.getByTestId("wizard-step-0").click();
    await expect(page.getByTestId("cat-personal")).toBeVisible();
  } finally {
    await setQuestionLanguages(page.request, "both");
    await ctx.close();
  }
});
