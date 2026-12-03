import { expect, test } from "@playwright/test";

// Product landing page on the base domain (subdomain mode). Needs a web server started with BASE_DOMAIN, e.g.
// `BASE_DOMAIN=lvh.me E2E_PORT=1348 E2E_DIST=.next-e2e-landing npx -y pnpm@9.15.9 e2e:prod --workers=1 landing` –
// skipped otherwise. The base host is simulated via X-Forwarded-Host (no DNS for lvh.me needed).
const base = process.env.BASE_DOMAIN;
test.skip(!base, "landing page needs BASE_DOMAIN on the web server");
test.use({ extraHTTPHeaders: { "X-Forwarded-Host": base ?? "" } });

test("landing: open source section + GitHub link, no plans, no signup/mailto", async ({ page }) => {
  await page.goto("/");
  const oss = page.getByTestId("landing-opensource");
  await expect(oss).toBeVisible();
  await expect(page.getByTestId("landing-oss-badge")).toHaveAttribute("href", "https://github.com/fashberg/TeamGuess");
  await expect(page.getByTestId("landing-github")).toHaveAttribute("href", "https://github.com/fashberg/TeamGuess");
  await expect(page.getByTestId("landing-selfhost")).toHaveAttribute("href", "https://github.com/fashberg/TeamGuess#self-hosting");
  // teamguess.app is a non-profit for friends and family: no sign-up, self-hosting instead
  await expect(page.getByTestId("landing-hosting")).toContainText("Folke Ashberg");
  await expect(page.getByTestId("landing-hosting-selfhost")).toHaveAttribute("href", /#self-hosting$/);
  // demos stay the way to try it
  await expect(page.getByTestId("landing-demo-demo")).toBeVisible();
  await expect(page.getByTestId("landing-demo-familydemo")).toBeVisible();
  // no pricing, no request form, no mailto links
  await expect(page.getByTestId("landing-plans")).toHaveCount(0);
  await expect(page.locator("[data-testid^='plan-']")).toHaveCount(0);
  await expect(page.locator("a[href^='mailto:']")).toHaveCount(0);
  await expect(page.getByTestId("landing-legal-link")).toHaveAttribute("href", "/privacy-impress.html");
});

test("landing: app screenshots in the hero and in their own section, matching locale + colour scheme", async ({ page }) => {
  await page.goto("/");
  const hero = page.getByTestId("landing-hero-shots");
  await expect(hero.locator("img:visible")).toHaveCount(2); // only the variant of the current colour scheme is shown
  const section = page.getByTestId("landing-screenshots");
  await section.scrollIntoViewIfNeeded();
  await expect(section.locator("img:visible")).toHaveCount(3);
  for (const img of await page.locator("img[src^='/screens/']:visible").all()) {
    await expect(img).toHaveJSProperty("complete", true);
    expect(await img.evaluate((el: HTMLImageElement) => el.naturalWidth)).toBeGreaterThan(0); // the file exists
    await expect(img).toHaveAttribute("src", /\/screens\/(photo|result|home|leaderboard|family)-(de|en)-(light|dark)\.webp$/);
  }
});

test("landing: no horizontal scroll at phone width", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByTestId("landing-opensource")).toBeVisible();
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(overflow).toBeLessThanOrEqual(0);
});
