import { expect, test, type Page } from "@playwright/test";

// Admin → Users in a tenant without SSO (local tenant "manual-test", admin "Maria Admin"): add a person with an
// email invitation. The local API sends mail via Mailpit (:8025) – checked when reachable.
const MAILPIT = process.env.MAILPIT_URL ?? "http://localhost:8025";

async function devLogin(page: Page, search: string) {
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); } catch { /* don't care */ } });
  // dev login via API: the dev picker on /login/local only lists the default tenant
  const users = await (await page.request.get(`/api/auth/dev/users?tenant=manual-test&q=${encodeURIComponent(search)}`)).json();
  test.skip(!users.users?.length, "local tenant manual-test with Maria Admin missing");
  const res = await page.request.post("/api/auth/dev/login", { data: { tenant: "manual-test", userId: users.users[0].id } });
  expect(res.ok()).toBeTruthy();
}

async function mailTo(page: Page, email: string): Promise<{ Subject: string; Text: string } | null | undefined> {
  const ping = await page.request.get(`${MAILPIT}/api/v1/info`).catch(() => null);
  if (!ping?.ok()) return undefined; // no Mailpit → skip the mail check
  for (let i = 0; i < 25; i++) {
    const res = await page.request.get(`${MAILPIT}/api/v1/search?query=${encodeURIComponent(`to:"${email}"`)}`);
    const list = (await res.json()).messages as { ID: string }[];
    if (list?.length) return (await page.request.get(`${MAILPIT}/api/v1/message/${list[0].ID}`)).json();
    await page.waitForTimeout(200);
  }
  return null;
}

test("manual tenant: admin adds a person with invitation → row appears, invite link signs in without a code", async ({ page }) => {
  await devLogin(page, "Maria Admin");
  await page.goto("/admin/users");
  await page.getByTestId("add-person").click();
  const dlg = page.getByTestId("add-person-dialog");
  await expect(dlg).toBeVisible();

  const stamp = Date.now();
  const email = `e2e.person.${stamp}@manual.test`;
  const name = `Erika E2E${stamp % 100000}`;
  // invitation is only possible with an email address
  await expect(dlg.getByTestId("add-person-invite")).toBeDisabled();
  await dlg.getByTestId("profile-email").fill(email);
  await expect(dlg.getByTestId("add-person-invite")).toBeEnabled();
  await expect(dlg.getByTestId("add-person-invite")).toBeChecked();
  await dlg.getByTestId("profile-givenName").fill(name.split(" ")[0]);
  await dlg.getByTestId("profile-surname").fill(name.split(" ")[1]);
  await dlg.getByTestId("profile-jobTitle").fill("QA Engineer");
  await dlg.getByTestId("profile-department").fill("Quality");
  await dlg.getByTestId("profile-location").fill("Köln");
  // role employee → invitation disabled; back to player
  await dlg.getByTestId("add-person-role").locator("..").click();
  await page.getByTestId("add-person-role-employee").click();
  await expect(dlg.getByTestId("add-person-invite")).toBeDisabled();
  await dlg.getByTestId("add-person-role").locator("..").click();
  await page.getByTestId("add-person-role-player").click();
  await expect(dlg.getByTestId("add-person-invite")).toBeChecked();
  await dlg.getByTestId("profile-save").click();
  await expect(dlg).toBeHidden();

  // the new row is listed
  await page.getByPlaceholder(/Suchen|Search/).fill(email);
  const row = page.getByTestId("user-row").filter({ hasText: name });
  await expect(row).toBeVisible();
  await expect(row).toHaveAttribute("data-role", "player");
  await expect(row).toContainText(email);

  const mail = await mailTo(page, email);
  test.skip(mail === undefined, "Mailpit not reachable");
  expect(mail, "invitation mail").toBeTruthy();
  expect(mail!.Subject).toMatch(/eingeladen|invited you/);
  // personal one-time link – no "first sign-in" with an email code any more
  expect(mail!.Text).not.toContain("first=1");
  const link = mail!.Text.match(/https?:\/\/\S+\/invite\/[A-Za-z0-9_-]+/)![0];

  // the invitation link: choose "set a password" (instead of "play now") → signed in right away, without any email code
  await page.request.post("/api/auth/logout");
  const before = (await (await page.request.get(`${MAILPIT}/api/v1/search?query=${encodeURIComponent(`to:"${email}"`)}`)).json()).messages.length;
  await page.goto(new URL(link).pathname);
  await expect(page.getByTestId("invite-form")).toContainText(name);
  await expect(page.getByTestId("invite-form")).toContainText("Manual");
  await expect(page.locator(`input[value="${email}"]:not([hidden])`)).toHaveCount(0); // the invited address isn't shown
  await expect(page.getByTestId("pin-input")).toHaveCount(0);
  await expect(page.getByTestId("invite-play")).toBeVisible();
  await page.getByTestId("invite-choose-password").click();
  await page.getByTestId("invite-password").fill("e2e-invite-passwort");
  await page.getByTestId("invite-password2").fill("e2e-invite-passwort");
  await page.getByTestId("invite-submit").click();
  await expect(page).not.toHaveURL(/\/invite\//);
  await expect(page).not.toHaveURL(/\/login/);
  const me = await page.request.get("/api/me");
  expect(me.ok()).toBeTruthy();
  expect((await me.json()).user.email).toBe(email);
  // no login-code mail was sent
  const after = (await (await page.request.get(`${MAILPIT}/api/v1/search?query=${encodeURIComponent(`to:"${email}"`)}`)).json()).messages.length;
  expect(after).toBe(before);

  // the link works only once
  await page.request.post("/api/auth/logout");
  await page.goto(new URL(link).pathname);
  await expect(page.getByTestId("invite-invite_used")).toBeVisible();
  await expect(page.getByTestId("invite-login-link")).toHaveAttribute("href", /\/login\/manual-test|\/$/);

  // duplicate email → error at the email field
  await devLogin(page, "Maria Admin");
  await page.goto("/admin/users");
  await page.getByTestId("add-person").click();
  await dlg.getByTestId("profile-email").fill(email);
  await dlg.getByTestId("profile-givenName").fill("Dup");
  await dlg.getByTestId("profile-surname").fill("Licate");
  await dlg.getByTestId("profile-jobTitle").fill("QA");
  await dlg.getByTestId("profile-department").fill("Quality");
  await dlg.getByTestId("profile-location").fill("Köln");
  await dlg.getByTestId("profile-save").click();
  await expect(dlg.getByText(/bereits verwendet|already in use/).first()).toBeVisible();
});
