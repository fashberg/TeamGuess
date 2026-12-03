import { request, type FullConfig } from "@playwright/test";

// Test tenant "demo": daily limit off (the E2E tests play many questions with the same users).
// Test tenant "e2e-sso": an Entra SSO tenant with placeholder ids (login redirects to Microsoft, never completes).
export default async function globalSetup(config: FullConfig) {
  const baseURL = config.projects[0].use.baseURL ?? "http://localhost:1337";
  const ctx = await request.newContext({ baseURL });
  const users = await (await ctx.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await ctx.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  const tenants = (await (await ctx.get("/api/admin/tenants")).json()).tenants as Record<string, unknown>[];
  const demo = tenants.find((t) => t.slug === "demo");
  if (demo) {
    // Send back the full object (the update replaces name/domains/status); settings are merged
    const res = await ctx.put(`/api/admin/tenants/${demo.id}`, { data: {
      name: demo.name, slug: demo.slug, entraTenantId: demo.entraTenantId, emailDomains: demo.emailDomains,
      graphClientId: demo.graphClientId, status: demo.status, settings: { dailyQuestionLimit: 0 },
    } });
    if (!res.ok()) throw new Error(`global setup: tenant update failed ${res.status()} ${await res.text()}`);
  }
  if (!tenants.some((t) => t.slug === "e2e-sso")) {
    const res = await ctx.post("/api/admin/tenants", { data: {
      name: "E2E SSO", slug: "e2e-sso", edition: "company", emailDomains: ["sso.e2e.test"], status: "active", plan: "pro",
      entraTenantId: "00000000-0000-0000-0000-000000000001", graphClientId: "00000000-0000-0000-0000-000000000002",
      graphClientSecret: "e2e-placeholder", settings: { authMode: "entra" },
    } });
    if (!res.ok()) throw new Error(`global setup: SSO tenant create failed ${res.status()} ${await res.text()}`);
  }
  await ctx.dispose();
}
