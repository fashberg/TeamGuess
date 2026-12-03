import { expect, test, type Page } from "@playwright/test";

// Question images go through the image editor (components/ImageEditor.tsx) before the upload: format presets with
// portrait/landscape switch, rotation, zoom; an uploaded image can be edited again from its kept original.
const SHOTS = "../e2e-results/screens";

async function devLogin(page: Page, search: string) {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill(search);
  await page.getByTestId("dev-user").filter({ hasText: search }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
}

/** Photo-like 900×600 PNG (noise + gradient). */
async function testImage(page: Page) {
  const url = await page.evaluate(() => {
    const c = document.createElement("canvas");
    c.width = 900;
    c.height = 600;
    const ctx = c.getContext("2d")!;
    const d = ctx.createImageData(900, 600);
    for (let i = 0; i < d.data.length; i += 4) {
      const p = i / 4;
      d.data[i] = Math.random() * 255;
      d.data[i + 1] = ((p % 900) / 900) * 255;
      d.data[i + 2] = (Math.floor(p / 900) / 600) * 255;
      d.data[i + 3] = 255;
    }
    ctx.putImageData(d, 0, 0);
    return c.toDataURL("image/png");
  });
  return Buffer.from(url.split(",")[1], "base64");
}

/** width / height of the uploaded preview image. */
async function previewRatio(page: Page) {
  const img = page.locator("img[src*='/api/media/']").first();
  await expect(img).toBeVisible();
  await expect.poll(() => img.evaluate((el: HTMLImageElement) => el.naturalWidth)).toBeGreaterThan(0);
  return img.evaluate((el: HTMLImageElement) => el.naturalWidth / el.naturalHeight);
}

test("question image: crop to a format, rotate, upload and edit again", async ({ page }) => {
  await devLogin(page, "Sam Admin");
  await page.route("**/api/questions/eligibility", async (route) => {
    const res = await route.fetch();
    const json = await res.json();
    await route.fulfill({ response: res, json: { ...json, canCreate: true, credits: Math.max(1, json.credits ?? 0), reason: undefined } });
  });
  await page.goto("/create");
  await page.getByTestId("cat-personal").click();

  await page.getByTestId("image-file").setInputFiles({ name: "test.png", mimeType: "image/png", buffer: await testImage(page) });
  const editor = page.getByTestId("image-editor");
  await expect(editor).toBeVisible();
  // portrait/landscape only for non-square formats
  await expect(page.getByTestId("image-editor-portrait")).toBeDisabled();
  await page.getByTestId("image-editor-ratio-1:1").click();
  await expect(page.getByTestId("image-editor-portrait")).toBeDisabled();
  await page.getByTestId("image-editor-ratio-16:9").click();
  await expect(page.getByTestId("image-editor-portrait")).toBeEnabled();
  await page.getByTestId("image-editor-portrait").click();
  await page.getByTestId("image-editor-rotate-right").click();
  await expect(page.getByTestId("image-editor-landscape")).toHaveAttribute("aria-pressed", "true"); // the frame turns with the image
  await page.getByTestId("image-editor-portrait").click();
  await page.screenshot({ path: `${SHOTS}/image-editor.png` });
  await page.getByTestId("image-editor-apply").click();
  await expect(editor).toHaveCount(0);
  expect(Math.abs((await previewRatio(page)) - 9 / 16)).toBeLessThan(0.02);

  // edit again: starts from the kept original with the previous format (16:9 portrait)
  await page.getByTestId("image-edit").click();
  await expect(editor).toBeVisible();
  await expect(page.getByTestId("image-editor-ratio-16:9")).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByTestId("image-editor-portrait")).toHaveAttribute("aria-pressed", "true");
  await page.getByTestId("image-editor-ratio-1:1").click();
  await page.getByTestId("image-editor-apply").click();
  await expect(editor).toHaveCount(0);
  await expect.poll(() => previewRatio(page)).toBeCloseTo(1, 1);

  // cancelling uploads nothing
  const uploads: string[] = [];
  page.on("request", (r) => { if (r.method() === "POST" && r.url().includes("/api/uploads")) uploads.push(r.url()); });
  await page.getByTestId("image-edit").click();
  await expect(editor).toBeVisible();
  await editor.getByRole("button", { name: "Abbrechen" }).click();
  await expect(editor).toHaveCount(0);
  expect(uploads).toHaveLength(0);
});
