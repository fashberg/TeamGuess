import { expect, test, type Page, type Route } from "@playwright/test";

// Admin → Auto crop with mocked /api/admin/autocrop* endpoints (and originals): default selection leaves self-chosen
// crops out and disables photos without original; apply sends the selected targets with the slider values.
const SHOTS = "../e2e-results/screens";

async function devLogin(page: Page, search: string) {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill(search);
  await page.getByTestId("dev-user").filter({ hasText: search }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
}

/** 600×800 portrait PNG with a light "face" in the upper middle. */
async function testImage(page: Page) {
  const url = await page.evaluate(() => {
    const c = document.createElement("canvas");
    c.width = 600;
    c.height = 800;
    const ctx = c.getContext("2d")!;
    const g = ctx.createLinearGradient(0, 0, 600, 800);
    g.addColorStop(0, "#3a6ea5");
    g.addColorStop(1, "#c04e3c");
    ctx.fillStyle = g;
    ctx.fillRect(0, 0, 600, 800);
    ctx.fillStyle = "#f3cfb3";
    ctx.beginPath();
    ctx.ellipse(300, 300, 110, 140, 0, 0, Math.PI * 2);
    ctx.fill();
    ctx.fillStyle = "#222";
    ctx.fillRect(250, 270, 25, 12);
    ctx.fillRect(325, 270, 25, 12);
    return c.toDataURL("image/png");
  });
  return Buffer.from(url.split(",")[1], "base64");
}

const params = { faceShare: 0.5, eyeLine: 0.42, maxPad: 1.15 };
const photos = [
  { kind: "user", id: "u-auto", name: "Anna Auto", photo: "/e2e-current.png", state: "auto", hasOriginal: true },
  { kind: "user", id: "u-manual", name: "Max Manuell", photo: "/e2e-current.png", state: "manual", hasOriginal: true },
  { kind: "person", id: "p-noface", name: "Nora Noface", photo: "/e2e-current.png", state: "noface", hasOriginal: true },
  { kind: "user", id: "u-orig", name: "Olaf Original", photo: "/e2e-current.png", state: "", hasOriginal: false },
];

test("auto crop: default selection, live preview, apply sends selected targets with params", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  const img = await testImage(page);
  const applied: { targets: { kind: string; id: string }[]; params?: typeof params }[] = [];
  let saved: typeof params | null = null;

  await page.route(/\/api\/admin\/autocrop(\?.*)?$/, async (route: Route) => {
    if (route.request().method() === "PUT") {
      saved = route.request().postDataJSON();
      return route.fulfill({ json: { params: saved } });
    }
    return route.fulfill({ json: { params: saved ?? params, defaults: params,
      ranges: { faceShare: [0.2, 0.9], eyeLine: [0.25, 0.6], maxPad: [1.0, 1.5] }, photos } });
  });
  await page.route(/\/api\/admin\/autocrop\/face\/(user|person)\/([^/?]+)/, (route) => {
    const id = /face\/\w+\/([^/?]+)/.exec(route.request().url())![1];
    if (id === "u-orig") return route.fulfill({ status: 404, json: { error: "no_original" } });
    return route.fulfill({ json: { width: 600, height: 800,
      face: id === "p-noface" ? null : { x: 190, y: 160, w: 220, h: 280, eyeX: 300, eyeY: 276 } } });
  });
  await page.route(/\/api\/admin\/autocrop\/apply/, (route) => {
    const body = route.request().postDataJSON();
    applied.push(body);
    return route.fulfill({ json: { results: body.targets.map((t: { kind: string; id: string }) => ({ ...t, status: t.id === "p-noface" ? "noface" : "cropped", photo: "/e2e-current.png" })) } });
  });
  await page.route(/\/photo\/original/, (route) => route.fulfill({ body: img, contentType: "image/png" }));
  await page.route(/\/e2e-current\.png/, (route) => route.fulfill({ body: img, contentType: "image/png" }));

  await page.goto("/admin/autocrop");
  await expect(page.getByTestId("autocrop-page")).toBeVisible();
  // default: everything with an original except self-chosen crops
  await expect(page.getByTestId("autocrop-check-u-auto")).toBeChecked();
  await expect(page.getByTestId("autocrop-check-p-noface")).toBeChecked();
  await expect(page.getByTestId("autocrop-check-u-manual")).not.toBeChecked();
  await expect(page.getByTestId("autocrop-check-u-orig")).toBeDisabled();
  await expect(page.getByTestId("autocrop-apply")).toContainText("(2)");
  await expect(page.getByTestId("autocrop-save")).toBeDisabled();

  // move the zoom slider with the keyboard: value label changes, save becomes possible
  const slider = page.getByTestId("autocrop-slider-faceShare").locator("input");
  await slider.focus();
  for (let i = 0; i < 10; i++) await page.keyboard.press("ArrowRight");
  await expect(page.getByTestId("autocrop-value-faceShare")).toHaveText("60 %");
  await expect(page.getByTestId("autocrop-save")).toBeEnabled();
  // previews load lazily (IntersectionObserver, 200 px margin): on the phone viewport the grid starts below the fold
  await page.getByTestId("autocrop-tile-u-auto").scrollIntoViewIfNeeded();
  await page.getByTestId("autocrop-tile-u-auto").locator("img").first().waitFor();
  await page.screenshot({ path: `${SHOTS}/autocrop.png`, fullPage: true });
  await page.getByTestId("autocrop-save").click();
  await expect.poll(() => saved?.faceShare).toBeCloseTo(0.6);

  // include the self-chosen one → the confirm dialog warns
  await page.getByTestId("autocrop-check-u-manual").check();
  await page.getByTestId("autocrop-apply").click();
  await expect(page.getByTestId("autocrop-confirm-manual")).toBeVisible();
  await page.getByTestId("autocrop-confirm").click();
  await expect(page.getByTestId("autocrop-summary")).toBeVisible();
  expect(applied).toHaveLength(1);
  expect(applied[0].targets.map((t) => t.id).sort()).toEqual(["p-noface", "u-auto", "u-manual"]);
  expect(applied[0].targets.find((t) => t.id === "p-noface")?.kind).toBe("person");
  expect(applied[0].params?.faceShare).toBeCloseTo(0.6);
  expect(applied[0].params?.eyeLine).toBeCloseTo(0.42);

  // phone width: no horizontal page scroll
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBeTruthy();
  await page.screenshot({ path: `${SHOTS}/autocrop-390.png`, fullPage: true });
});
