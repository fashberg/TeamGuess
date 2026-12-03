import { expect, test } from "@playwright/test";

// Tenant privacy notice: "use own privacy notice" switch (off = platform default); the two text areas sit in a
// collapsed panel that has to be opened every time; switching off and saving removes the own texts.

test("tenant privacy: own notice behind a switch, texts in a collapsed panel", async ({ page }) => {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  await page.goto("/login/local");
  await page.getByTestId("dev-search").fill("Sam Admin");
  await page.getByTestId("dev-user").filter({ hasText: "Sam Admin" }).first().click();
  await expect(page.getByTestId("play-button")).toBeVisible();
  const me = await (await page.request.get("/api/me")).json();
  const slug = me.tenant.slug as string;
  const open = async () => {
    await page.goto("/admin/tenants");
    await page.getByTestId(`open-settings-${slug}`).click();
    return page.getByTestId("tenant-editor");
  };
  let editor = await open();
  const own = editor.getByTestId("privacy-own").locator("input");
  if (await own.isChecked()) { // leftover from an earlier run: switch off first
    await own.uncheck();
    await editor.getByTestId("tenant-save").click();
    editor = await open();
  }
  await expect(editor.getByTestId("privacy-texts")).toHaveCount(0); // off: no text areas
  await editor.getByTestId("privacy-own").locator("input").check();
  await expect(editor.getByTestId("privacy-de")).toBeVisible(); // switching on opens the panel
  await editor.getByTestId("privacy-de").fill("Eigene Datenschutzerklärung für den Test.");
  await editor.getByTestId("tenant-save").click();
  await expect.poll(async () => (await (await page.request.get("/api/about/privacy")).json()).textDe).toContain("Eigene Datenschutzerklärung");

  // reopened: switch on, panel collapsed until opened
  editor = await open();
  await expect(editor.getByTestId("privacy-own").locator("input")).toBeChecked();
  await expect(editor.getByTestId("privacy-de")).toBeHidden();
  await editor.getByTestId("privacy-texts").getByRole("button").first().click();
  await expect(editor.getByTestId("privacy-de")).toHaveValue("Eigene Datenschutzerklärung für den Test.");

  // off + save → own texts removed, the platform default applies again
  await editor.getByTestId("privacy-own").locator("input").uncheck();
  await editor.getByTestId("tenant-save").click();
  await expect.poll(async () => (await (await page.request.get("/api/about/privacy")).json()).textDe).not.toContain("Eigene Datenschutzerklärung");
});
