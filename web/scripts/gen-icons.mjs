// Generates the PWA/home-screen PNG icons in public/icons/ from public/icon.svg (run once after changing the SVG):
//   cd web && node scripts/gen-icons.mjs
// Renders with Playwright's Chromium (already a dev dependency), so gradients and the "?" glyph look like in the browser.
// - icon-<n>.png: the regular rounded icon (purpose "any")
// - maskable-<n>.png: full-bleed background, artwork shrunk into the 80 % safe zone (purpose "maskable")
// - apple-touch-icon.png: 180 px full-bleed (iOS rounds the corners itself)
import { readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "@playwright/test";

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
const svg = readFileSync(join(root, "public/icon.svg"), "utf8");

/** Full-bleed variant: square background without rounded corners, artwork scaled around the center. */
function fullBleed(scale) {
  const inner = svg.replace(/^[\s\S]*?<\/defs>/, "").replace(/<\/svg>\s*$/, "").replace(/<rect[^>]*\/>/, "");
  const defs = svg.match(/<defs>[\s\S]*?<\/defs>/)?.[0] ?? "";
  const off = (512 * (1 - scale)) / 2;
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512">${defs}<rect width="512" height="512" fill="url(#g)"/>` +
    `<g transform="translate(${off} ${off}) scale(${scale})">${inner}</g></svg>`;
}

const jobs = [
  { file: "icon-192.png", size: 192, svg },
  { file: "icon-512.png", size: 512, svg },
  { file: "maskable-192.png", size: 192, svg: fullBleed(0.7) },
  { file: "maskable-512.png", size: 512, svg: fullBleed(0.7) },
  { file: "apple-touch-icon.png", size: 180, svg: fullBleed(0.86) },
];

const browser = await chromium.launch();
const page = await browser.newPage();
for (const j of jobs) {
  await page.setViewportSize({ width: j.size, height: j.size });
  const src = j.svg.replace("<svg ", `<svg width="${j.size}" height="${j.size}" `);
  await page.setContent(`<html><body style="margin:0;background:transparent">${src}</body></html>`);
  const png = await page.locator("svg").screenshot({ omitBackground: true });
  writeFileSync(join(root, "public/icons", j.file), png);
  console.log("wrote", j.file);
}
await browser.close();
