import { expect, test, type Page, type Route } from "@playwright/test";
import { familyState, mockFamily } from "./family-fixture";

// Group chats (family edition) against a mocked chat API (/api/chat*), like chat.spec.ts: "Neue Gruppe" (member
// picker with a blocked child under 14, name, create), the group conversation (system messages, sender names) and
// the group info (members with roles, adding with the history question, renaming, leaving).

test.afterEach(async ({ page }) => { await page.unrouteAll({ behavior: "ignoreErrors" }); });
test.use({ viewport: { width: 390, height: 844 } });

async function login(page: Page) {
  const users = await (await page.request.get("/api/auth/dev/users?tenant=demo&q=Sam")).json();
  await page.request.post("/api/auth/dev/login", { data: { tenant: "demo", userId: users.users[0].id } });
  await page.addInitScript(() => { try { localStorage.setItem("tg_daily_seen", new Date().toISOString().slice(0, 10)); sessionStorage.setItem("tg_family_landed", "1"); } catch { /* ignore */ } });
  const me = await (await page.request.get("/api/me")).json();
  return me.user.id as string;
}

const json = (route: Route, body: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
const ago = (min: number) => new Date(Date.now() - min * 60_000).toISOString();

type Msg = { id: string; senderId: string; text: string | null; image: string | null; at: string; senderName?: string; status?: string; system?: unknown };

function groupState(meId: string) {
  const markus = { userId: "u-markus", name: "Markus Weber", photo: null };
  const thomas = { userId: "u-thomas", name: "Thomas Hoffmann", photo: null };
  const oma = { userId: "u-oma", name: "Oma Ilse", photo: null };
  const me = { userId: meId, name: "Sabine Weber", photo: null };
  const created = { id: "g1-0", senderId: "u-markus", text: null, image: null, at: ago(120),
    system: { type: "created", actor: { userId: "u-markus", name: "Markus Weber" }, users: [], title: "Familie Weber" } };
  const s = {
    created: [] as { title: string; memberIds: string[] }[],
    added: [] as unknown[],
    renamed: [] as string[],
    left: [] as string[],
    messages: {
      g1: [created,
        { id: "g1-1", senderId: "u-markus", senderName: "Markus Weber", text: "Wer kommt Sonntag?", image: null, at: ago(60) },
        { id: "g1-2", senderId: meId, text: "Ich!", image: null, at: ago(50), status: "read" }],
    } as Record<string, Msg[]>,
    conversations: [
      { id: "g1", kind: "group", title: "Familie Weber", photo: null, role: "moderator", members: [markus, thomas], unread: 0, updatedAt: ago(50),
        last: { id: "g1-2", senderId: meId, text: "Ich!", image: false, at: ago(50), status: "read" } },
    ] as Record<string, unknown>[],
    info: {
      id: "g1", title: "Familie Weber", photo: null, role: "moderator", hasMessages: true, maxModerators: 4, maxMembers: 100,
      members: [{ ...me, role: "moderator", me: true }, { ...markus, role: "moderator" }, { ...thomas, role: "member" }],
    },
    people: [markus, thomas, oma], // children under 14 are never offered
    me,
  };
  return s;
}

async function mockChat(page: Page, s: ReturnType<typeof groupState>) {
  await page.route((url) => url.pathname.startsWith("/api/chat"), async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const path = url.pathname.replace(/^\/api\/chat/, "");
    if (path === "" && req.method() === "GET") return json(route, { conversations: s.conversations, unreadTotal: 0 });
    if (path === "/people") {
      const q = (url.searchParams.get("q") ?? "").toLowerCase();
      const inGroup = url.searchParams.get("conversation") ? new Set(s.info.members.map((m) => m.userId)) : new Set<string>();
      return json(route, s.people.filter((p) => p.name.toLowerCase().includes(q))
        .map((p) => (inGroup.has(p.userId) ? { ...p, blocked: "member" } : p)));
    }
    if (path === "/groups" && req.method() === "POST") {
      const body = req.postDataJSON();
      s.created.push(body);
      const conv = { id: "g-new", kind: "group", title: body.title, photo: null, role: "moderator",
        members: s.people.filter((p) => body.memberIds.includes(p.userId)), unread: 0, updatedAt: new Date().toISOString(),
        last: { id: "gn-0", senderId: s.me.userId, text: null, image: false, at: new Date().toISOString(),
          system: { type: "created", actor: { userId: s.me.userId, name: s.me.name }, users: [], title: body.title } } };
      s.conversations.unshift(conv);
      s.messages["g-new"] = [{ id: "gn-0", senderId: s.me.userId, text: null, image: null, at: conv.updatedAt, system: conv.last.system }];
      return json(route, conv);
    }
    let m = path.match(/^\/([^/]+)\/group$/);
    if (m && req.method() === "GET") return json(route, s.info);
    if (m && req.method() === "PATCH") {
      const { title } = req.postDataJSON();
      s.renamed.push(title);
      s.info.title = title;
      (s.conversations[0] as { title: string }).title = title;
      return json(route, { ok: true, title });
    }
    m = path.match(/^\/([^/]+)\/members$/);
    if (m && req.method() === "POST") {
      const body = req.postDataJSON();
      s.added.push(body);
      for (const id of body.userIds) {
        const p = s.people.find((x) => x.userId === id)!;
        s.info.members.push({ ...p, role: "member" } as (typeof s.info.members)[number]);
      }
      return json(route, { added: body.userIds });
    }
    m = path.match(/^\/([^/]+)\/leave$/);
    if (m) {
      s.left.push(m[1]);
      s.conversations = s.conversations.filter((c) => c.id !== m![1]);
      return json(route, { ok: true, deleted: false });
    }
    m = path.match(/^\/([^/]+)\/(messages|read|delivered)$/);
    if (m && m[2] !== "messages") return json(route, { ok: true, unreadTotal: 0 });
    if (m && req.method() === "GET") return json(route, { messages: s.messages[m[1]] ?? [], hasMore: false });
    m = path.match(/^\/([^/]+)$/);
    if (m && req.method() === "GET") {
      const c = s.conversations.find((x) => x.id === m![1]);
      return c ? json(route, c) : json(route, { error: "not_found" }, 404);
    }
    return json(route, { error: "not_found" }, 404);
  });
}

test("new group: pick members (child under 14 not selectable), name, create", async ({ page }) => {
  const meId = await login(page);
  const s = groupState(meId);
  await mockFamily(page, familyState());
  await mockChat(page, s);
  await page.goto("/chat");
  const row = page.getByTestId("chat-row").first();
  await expect(row.getByTestId("chat-row-name")).toHaveText("Familie Weber");
  await expect(row.getByTestId("chat-row-preview")).toContainText("Du: Ich!");

  await page.getByTestId("chat-new-group").click();
  const people = page.getByTestId("group-person");
  await expect(people).toHaveCount(3);
  await expect(page.getByTestId("group-next")).toBeDisabled();
  await people.filter({ hasText: "Markus Weber" }).click();
  await page.getByTestId("group-people-search").fill("ilse");
  await expect(people).toHaveCount(1);
  await people.click();
  await expect(page.getByTestId("group-selected").locator(".MuiChip-root")).toHaveCount(2);
  await page.getByTestId("group-next").click();
  await expect(page.getByTestId("group-create")).toBeDisabled();
  await page.getByTestId("group-name").fill("Wanderfreunde");
  await page.getByTestId("group-create").click();
  await expect(page).toHaveURL(/\/chat\/g-new$/);
  expect(s.created).toEqual([{ title: "Wanderfreunde", memberIds: ["u-markus", "u-oma"] }]);
  await expect(page.getByTestId("chat-title")).toHaveText("Wanderfreunde");
  await expect(page.getByTestId("chat-system")).toHaveText("Du hast die Gruppe „Wanderfreunde“ erstellt");
});

test("group conversation and info: sender names, add with history, rename, leave", async ({ page }) => {
  const meId = await login(page);
  const s = groupState(meId);
  await mockFamily(page, familyState());
  await mockChat(page, s);
  await page.goto("/chat/g1");
  await expect(page.getByTestId("chat-title")).toHaveText("Familie Weber");
  await expect(page.getByTestId("chat-system").first()).toHaveText("Markus Weber hat die Gruppe „Familie Weber“ erstellt");
  const msgs = page.getByTestId("chat-message");
  await expect(msgs).toHaveCount(2);
  await expect(msgs.first()).toContainText("Markus Weber");
  await expect(msgs.last().getByTestId("chat-ticks")).toHaveAttribute("data-status", "read");

  await page.getByTestId("chat-group-header").click();
  const info = page.getByTestId("group-info");
  await expect(info.getByTestId("group-member")).toHaveCount(3);
  await expect(info.locator('[data-testid="group-member"][data-role="moderator"]')).toHaveCount(2);

  // add a member: the group has messages → history question (default: only new messages)
  await info.getByTestId("group-add-members").click();
  const add = page.getByTestId("group-add-dialog");
  await expect(add.locator('[data-testid="group-person"][data-blocked="member"]')).toHaveCount(2);
  await add.getByTestId("group-person").filter({ hasText: "Oma Ilse" }).click();
  await add.getByTestId("group-add-submit").dispatchEvent("click"); // the dev-server badge may cover it
  await expect(add.getByTestId("group-history-none").locator("input")).toBeChecked();
  await add.getByTestId("group-history-days").click();
  await add.getByTestId("group-history-days-input").fill("14");
  await add.getByTestId("group-add-submit").dispatchEvent("click"); // the dev-server badge may cover it
  await expect(add).toHaveCount(0);
  expect(s.added).toEqual([{ userIds: ["u-oma"], history: "days", days: 14 }]);
  await expect(info.getByTestId("group-member")).toHaveCount(4);

  // rename
  await info.getByTestId("group-rename").click();
  await info.getByTestId("group-rename-input").fill("Weber-Clan");
  await info.getByTestId("group-rename-save").click();
  await expect(info.getByTestId("group-info-title")).toHaveText("Weber-Clan");
  expect(s.renamed).toEqual(["Weber-Clan"]);

  // leave
  await info.getByTestId("group-leave").click();
  await page.getByTestId("confirm-ok").click();
  await expect(page).toHaveURL(/\/chat$/);
  expect(s.left).toEqual(["g1"]);
});
