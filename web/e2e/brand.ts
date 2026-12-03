// Company skin helpers for e2e tests: the fictional "Acme" brand package from examples/company-skin – zipped for
// uploads (tiny stored-ZIP writer, no dependency) and as a ready brand view for mocked API responses.
import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import type { Page } from "@playwright/test";

export const EXAMPLE_DIR = path.join(__dirname, "..", "..", "examples", "company-skin");

const CRC_TABLE = Array.from({ length: 256 }, (_, n) => {
  let c = n;
  for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
  return c >>> 0;
});
const crc32 = (b: Buffer) => {
  let c = 0xffffffff;
  for (const x of b) c = CRC_TABLE[(c ^ x) & 0xff] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
};

/** Minimal ZIP (method "stored") of the given files. */
export function zipFiles(files: Record<string, Buffer>): Buffer {
  const locals: Buffer[] = [], centrals: Buffer[] = [];
  let offset = 0;
  for (const [name, data] of Object.entries(files)) {
    const n = Buffer.from(name), crc = crc32(data);
    const lh = Buffer.alloc(30);
    lh.writeUInt32LE(0x04034b50, 0); lh.writeUInt16LE(20, 4); lh.writeUInt32LE(crc, 14);
    lh.writeUInt32LE(data.length, 18); lh.writeUInt32LE(data.length, 22); lh.writeUInt16LE(n.length, 26);
    const ch = Buffer.alloc(46);
    ch.writeUInt32LE(0x02014b50, 0); ch.writeUInt16LE(20, 4); ch.writeUInt16LE(20, 6); ch.writeUInt32LE(crc, 16);
    ch.writeUInt32LE(data.length, 20); ch.writeUInt32LE(data.length, 24); ch.writeUInt16LE(n.length, 28); ch.writeUInt32LE(offset, 42);
    locals.push(lh, n, data);
    centrals.push(ch, n);
    offset += 30 + n.length + data.length;
  }
  const cd = Buffer.concat(centrals);
  const end = Buffer.alloc(22);
  const count = Object.keys(files).length;
  end.writeUInt32LE(0x06054b50, 0); end.writeUInt16LE(count, 8); end.writeUInt16LE(count, 10);
  end.writeUInt32LE(cd.length, 12); end.writeUInt32LE(offset, 16);
  return Buffer.concat([...locals, cd, end]);
}

const exampleFiles = () => Object.fromEntries(readdirSync(EXAMPLE_DIR).filter((f) => f !== "README.md")
  .map((f) => [f, readFileSync(path.join(EXAMPLE_DIR, f))]));

/** The Acme package as an upload ZIP. */
export const acmeZip = () => zipFiles(exampleFiles());

/** Uploads the Acme package for a tenant (super admin session). */
export async function uploadAcme(page: Page, tenantId: string) {
  const res = await page.request.put(`/api/admin/tenants/${tenantId}/brand`, {
    multipart: { file: { name: "acme-skin.zip", mimeType: "application/zip", buffer: acmeZip() } } });
  if (!res.ok()) throw new Error(`brand upload: ${res.status()} ${await res.text()}`);
  return (await res.json()).brand as { name: string; version: string; logo: { light: string; dark: string } };
}

/** Brand view as the API would send it for tenant `slug` (assets served by routeAcmeAssets). */
export function acmeBrandView(slug: string) {
  const m = JSON.parse(readFileSync(path.join(EXAMPLE_DIR, "skin.json"), "utf8"));
  const version = "0123456789ab";
  const url = (f: string) => `/api/brand/${slug}/${version}/${f}`;
  return { ...m, version, logo: { light: url(m.logo.light), dark: url(m.logo.dark) }, favicon: url(m.favicon), icon: url(m.icon) };
}

/** Serves the example files under /api/brand/<slug>/<version>/ (for mocked API data). */
export async function routeAcmeAssets(page: Page) {
  const files = exampleFiles();
  await page.route("**/api/brand/**", (route) => {
    const name = new URL(route.request().url()).pathname.split("/").pop() ?? "";
    const body = files[name];
    if (!body) return route.fulfill({ status: 404 });
    return route.fulfill({ status: 200, body, contentType: name.endsWith(".svg") ? "image/svg+xml" : "image/png" });
  });
}
