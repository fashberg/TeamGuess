import { expect, test, type Page } from "@playwright/test";

// Profile photo: upload (crop dialog) → "Ausschnitt anpassen" → zoom/move → save → the photo changes.
// Runs in the local tenant "manual-test" as a fresh person created by "Maria Admin" (same setup as people.spec).
const SHOTS = "../e2e-results/screens";

async function devLogin(page: Page, search: string) {
  const users = await (await page.request.get(`/api/auth/dev/users?tenant=manual-test&q=${encodeURIComponent(search)}`)).json();
  test.skip(!users.users?.length, `local tenant manual-test with ${search} missing`);
  const res = await page.request.post("/api/auth/dev/login", { data: { tenant: "manual-test", userId: users.users[0].id } });
  expect(res.ok()).toBeTruthy();
}

/** Photo-like 900×600 PNG (noise, so the placeholder detection accepts it) with a red block on the left. */
async function testPhoto(page: Page) {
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
    ctx.fillStyle = "#e00";
    ctx.fillRect(20, 200, 120, 200);
    return c.toDataURL("image/png");
  });
  return Buffer.from(url.split(",")[1], "base64");
}

test("profile photo: upload keeps the original, crop can be adjusted later", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await devLogin(page, "Maria Admin");
  const stamp = Date.now() % 1_000_000;
  const given = `Crop${stamp}`;
  const created = await page.request.post("/api/admin/users", { data: {
    givenName: given, surname: "Tester", jobTitle: "QA", department: "Quality", location: "Köln", hireDate: "", email: "", role: "player", invite: false, lang: "de",
  } });
  expect(created.ok(), await created.text()).toBeTruthy();
  await devLogin(page, given);

  await page.goto("/profile/edit");
  await page.getByTestId("photo-change").click();
  const dlg = page.getByTestId("photo-dialog");
  await dlg.getByTestId("photo-file").setInputFiles({ name: "me.png", mimeType: "image/png", buffer: await testPhoto(page) });
  await expect(dlg.getByTestId("photo-cropper")).toBeVisible();
  await page.screenshot({ path: `${SHOTS}/photo-upload-crop-390.png` });
  const upload = page.waitForResponse((r) => r.url().endsWith("/api/me/photo") && r.request().method() === "POST");
  await dlg.getByTestId("photo-save").click();
  expect((await upload).status()).toBe(200);
  await expect(dlg).toBeHidden();

  // centered default crop of a 900×600 image: x=150, y=0, size=600
  const meta = await (await page.request.get("/api/me/photo/crop")).json();
  expect(meta).toMatchObject({ width: 900, height: 600, crop: { x: 150, y: 0, size: 600 } });
  const avatar = page.locator("img[src^='/api/media/']").first();
  const before = await avatar.getAttribute("src");

  // adjust: zoom in (slider via keyboard) and drag
  await page.getByTestId("photo-adjust").click();
  const adj = page.getByTestId("photo-adjust-dialog");
  const cropper = adj.getByTestId("photo-cropper");
  await expect(cropper).toBeVisible();
  await expect(adj.getByTestId("photo-adjust-save")).toBeDisabled();
  await adj.getByTestId("photo-zoom").locator("input").focus();
  for (let i = 0; i < 60; i++) await page.keyboard.press("ArrowRight");
  const box = (await cropper.boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width / 2 + 60, box.y + box.height / 2 + 20, { steps: 5 });
  await page.mouse.up();
  await page.screenshot({ path: `${SHOTS}/photo-adjust-390.png` });
  const recrop = page.waitForResponse((r) => r.url().endsWith("/api/me/photo/crop") && r.request().method() === "PUT");
  await adj.getByTestId("photo-adjust-save").click();
  const res = await recrop;
  expect(res.status()).toBe(200);
  const body = await res.json();
  expect(body.crop.size).toBeLessThan(600);
  expect(body.crop.x).toBeLessThan((900 - body.crop.size) / 2 - 10); // dragged right → crop moves left of center
  await expect(adj).toBeHidden();
  await expect(avatar).not.toHaveAttribute("src", before ?? "");
  expect(await avatar.getAttribute("src")).toContain(body.photo);

  // the adjust dialog reopens with the saved crop; "Auto" goes back to the computed crop (no face here → centred square)
  await page.getByTestId("photo-adjust").click();
  await expect(adj.getByTestId("photo-cropper")).toBeVisible();
  await adj.getByTestId("photo-adjust-auto").click();
  await expect(adj.getByTestId("photo-adjust-save")).toBeEnabled();
  const autoSave = page.waitForResponse((r) => r.url().endsWith("/api/me/photo/crop") && r.request().method() === "PUT");
  await adj.getByTestId("photo-adjust-save").click();
  const autoBody = await (await autoSave).json();
  expect(autoBody.crop).toMatchObject({ x: 150, y: 0, size: 600 });
  await expect(adj).toBeHidden();

  // clean up: remove the photo (original goes with it)
  await page.getByRole("button", { name: /Foto entfernen|Remove photo/ }).click();
  await expect(page.getByTestId("photo-adjust")).toBeHidden();
  expect((await page.request.get("/api/me/photo/crop")).status()).toBe(404);
});

test("upload dialog: the crop suggested around the face is preselected", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await devLogin(page, "Maria Admin");
  const stamp = Date.now() % 1_000_000;
  const given = `Face${stamp}`;
  const created = await page.request.post("/api/admin/users", { data: {
    givenName: given, surname: "Tester", jobTitle: "QA", department: "Quality", location: "Köln", hireDate: "", email: "", role: "player", invite: false, lang: "de",
  } });
  expect(created.ok(), await created.text()).toBeTruthy();
  await devLogin(page, given);
  // the synthetic test image has no face: answer like the detector would for a face in the upper left
  await page.route("**/api/photo/suggest-crop", (route) => route.fulfill({ json: { crop: { x: 100, y: 50, size: 300 }, width: 900, height: 600, face: true } }));
  await page.goto("/profile/edit");
  await page.getByTestId("photo-change").click();
  const dlg = page.getByTestId("photo-dialog");
  await dlg.getByTestId("photo-file").setInputFiles({ name: "me.png", mimeType: "image/png", buffer: await testPhoto(page) });
  await expect(dlg.getByTestId("photo-crop-hint")).toContainText("um das Gesicht");
  const upload = page.waitForResponse((r) => r.url().endsWith("/api/me/photo") && r.request().method() === "POST");
  await dlg.getByTestId("photo-save").click();
  expect((await upload).status()).toBe(200);
  const meta = await (await page.request.get("/api/me/photo/crop")).json();
  expect(meta).toMatchObject({ width: 900, height: 600 });
  expect(Math.abs(meta.crop.x - 100)).toBeLessThanOrEqual(2);
  expect(Math.abs(meta.crop.size - 300)).toBeLessThanOrEqual(2);
});
