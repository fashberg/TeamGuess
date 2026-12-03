import { defineConfig, devices } from "@playwright/test";

// Expects a running API (infra + seed + API on :8080). Mobile-first: Pixel 7 viewport.
// - `pnpm e2e`: against the running dev server (:1337).
// - `pnpm e2e:prod` (E2E_PROD=1): builds a production bundle into .next-e2e and serves it on :1338 – no on-demand
//   compiling, so tests are faster and don't time out while the dev server compiles a page.
// Results/screenshots go to ../e2e-results (outside web/, so the dev server's file watcher ignores them).
// Parallel runs (several agents/terminals): E2E_PORT + E2E_DIST give each run its own server and bundle,
// e.g. `E2E_PORT=1348 E2E_DIST=.next-e2e-b pnpm e2e:prod` – never stop another run's server.
const prod = !!process.env.E2E_PROD;
const port = prod ? Number(process.env.E2E_PORT || 1338) : 1337;
const dist = process.env.E2E_DIST || ".next-e2e";
export default defineConfig({
  testDir: "./e2e",
  outputDir: "../e2e-results",
  globalSetup: "./e2e/global-setup.ts",
  timeout: 60_000,
  fullyParallel: false,
  use: { baseURL: process.env.BASE_URL ?? `http://localhost:${port}`, trace: "retain-on-failure" },
  projects: [
    { name: "mobile", use: { ...devices["Pixel 7"], locale: "de-DE" } },
  ],
  webServer: prod ? {
    // WebSocket straight to the API like the dev server (.env.development) – Next doesn't proxy /ws
    command: `NEXT_PUBLIC_WS_URL=\${NEXT_PUBLIC_WS_URL:-ws://localhost:8080/ws} NEXT_DIST_DIR=${dist} npx next build && NEXT_DIST_DIR=${dist} npx next start -p ${port}`,
    url: `http://localhost:${port}/login`,
    reuseExistingServer: true,
    timeout: 600_000,
    stdout: "ignore",
  } : undefined,
});
