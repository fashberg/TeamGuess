import { expect, test, type Page, type Route } from "@playwright/test";
import { familyState, mockFamily } from "./family-fixture";

// Chat (family edition) against a mocked chat API (/api/chat*): game hub + bottom navigation, chat list with unread
// badges, conversation (date separators, sending, lazy loading of older messages), "new chat" person search.
// Only /api/me + login are real (the family fixture turns the tenant into a family tenant).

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

function chatState(meId: string) {
  const markus = { userId: "u-markus", name: "Markus Weber", photo: null };
  const lena = { userId: "u-lena", name: "Lena Weber", photo: null, kids: true };
  const me = { userId: meId, name: "Sabine Weber", photo: null };
  // c1: 30 messages (25 + an older page of 5), the last two from Markus unread; c2: a photo from Lena
  const c1 = Array.from({ length: 30 }, (_, i) => ({
    id: `m${String(i).padStart(2, "0")}`, senderId: i % 3 === 0 ? meId : "u-markus", text: `Nachricht ${i}`, image: null,
    at: i < 10 ? ago(60 * 26 + (30 - i)) : ago(30 - i),
  }));
  c1[28].senderId = "u-markus"; c1[29].senderId = "u-markus";
  return {
    reads: [] as string[], sent: [] as { id: string; text?: string; image?: string }[], directs: [] as string[],
    messages: { c1, c2: [{ id: "n1", senderId: "u-lena", text: null, image: "/api/chat/media/n1", at: ago(60 * 24 * 3) }], c3: [] } as Record<string, { id: string; senderId: string; text: string | null; image: string | null; at: string }[]>,
    conversations: [
      { id: "c1", kind: "direct", title: null, members: [markus], unread: 2, updatedAt: c1[29].at,
        last: { id: c1[29].id, senderId: "u-markus", text: c1[29].text, image: false, at: c1[29].at } },
      { id: "c2", kind: "direct", title: null, members: [lena], unread: 0, updatedAt: ago(60 * 24 * 3),
        last: { id: "n1", senderId: "u-lena", text: null, image: true, at: ago(60 * 24 * 3) } },
    ] as { id: string; kind: string; title: null; members: { userId: string; name: string; photo: null; kids?: boolean }[]; unread: number; updatedAt: string; last: unknown }[],
    people: [markus, lena, { userId: "u-thomas", name: "Thomas Hoffmann", photo: null }],
    me,
  };
}

async function mockChat(page: Page, s: ReturnType<typeof chatState>) {
  await page.route((url) => url.pathname.startsWith("/api/chat"), async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const path = url.pathname.replace(/^\/api\/chat/, "");
    if (path === "" && req.method() === "GET") {
      return json(route, { conversations: s.conversations, unreadTotal: s.conversations.reduce((n, c) => n + c.unread, 0) });
    }
    if (path === "/people") {
      const q = (url.searchParams.get("q") ?? "").toLowerCase();
      return json(route, s.people.filter((p) => p.name.toLowerCase().includes(q)));
    }
    if (path === "/direct" && req.method() === "POST") {
      const { userId } = req.postDataJSON();
      s.directs.push(userId);
      // a new conversation has no messages yet → it is not listed by GET /api/chat (members exclude the caller)
      const c = s.conversations.find((x) => x.kind === "direct" && x.members.some((m) => m.userId === userId));
      const p = s.people.find((x) => x.userId === userId)!;
      return json(route, c ?? { id: "c3", kind: "direct", title: null, members: [p], unread: 0, updatedAt: new Date().toISOString(), last: null });
    }
    const m = path.match(/^\/([^/]+)\/(messages|read)$/);
    if (m && m[2] === "read") { s.reads.push(m[1]); const c = s.conversations.find((x) => x.id === m[1]); if (c) c.unread = 0;
      return json(route, { ok: true, unreadTotal: s.conversations.reduce((n, x) => n + x.unread, 0) }); }
    if (m && m[2] === "messages" && req.method() === "GET") {
      const all = s.messages[m[1]] ?? [];
      const before = url.searchParams.get("before");
      const end = before ? all.findIndex((x) => x.id === before) : all.length;
      const start = Math.max(0, end - 25);
      return json(route, { messages: all.slice(start, end), hasMore: start > 0 });
    }
    if (m && m[2] === "messages" && req.method() === "POST") {
      const body = req.postDataJSON();
      s.sent.push({ id: m[1], ...body });
      const msg = { id: `s${s.sent.length}`, senderId: s.me.userId, text: body.text ?? null, image: null, at: new Date().toISOString() };
      (s.messages[m[1]] ??= []).push(msg);
      const c = s.conversations.find((x) => x.id === m[1]);
      if (c) { c.last = { id: msg.id, senderId: msg.senderId, text: msg.text, image: false, at: msg.at }; c.updatedAt = msg.at; }
      return json(route, msg);
    }
    return json(route, { error: "not_found" }, 404);
  });
}

test("family bottom navigation: game hub links and the chat badge", async ({ page }) => {
  const meId = await login(page);
  await mockFamily(page, familyState());
  await mockChat(page, chatState(meId));
  await page.goto("/");
  const nav = page.locator(".MuiBottomNavigation-root");
  await expect(nav.locator("a")).toHaveText(["Start", "Spiel", "Familie", "Chat", "Profil"]);
  await page.getByTestId("nav-game").click();
  await expect(page).toHaveURL(/\/game$/);
  await expect(page.getByTestId("game-play")).toBeVisible();
  await expect(page.getByTestId("game-leaderboard")).toBeVisible();
  await expect(page.getByTestId("game-questions")).toBeVisible();
  await page.getByTestId("game-leaderboard").click();
  await expect(page).toHaveURL(/\/leaderboard$/);
  // "Spiel" stays active on the game pages
  await expect(page.getByTestId("nav-game")).toHaveClass(/Mui-selected/);
});

test("home page: unread chat card at the top opens the conversation", async ({ page }) => {
  const meId = await login(page);
  await mockFamily(page, familyState());
  await mockChat(page, chatState(meId));
  await page.goto("/chat"); // loads the list → unread total into /me
  await page.getByTestId("nav-home").click();
  const card = page.getByTestId("home-chat-unread");
  await expect(card).toContainText("2 ungelesene Nachrichten von Markus Weber");
  await card.click();
  await expect(page).toHaveURL(/\/chat\/c1$/);
});

test("chat list → conversation: unread badge, read, send, older messages", async ({ page }) => {
  const meId = await login(page);
  const s = chatState(meId);
  await mockFamily(page, familyState());
  await mockChat(page, s);
  await page.goto("/chat");
  const rows = page.getByTestId("chat-row");
  await expect(rows).toHaveCount(2);
  await expect(rows.first()).toContainText("Markus Weber");
  await expect(rows.first().getByTestId("chat-row-unread")).toHaveText("2");
  await expect(page.getByTestId("nav-chat-badge")).toContainText("2");
  await expect(rows.nth(1).getByTestId("chat-row-preview")).toContainText("📷 Foto");
  await expect(rows.nth(1).getByTestId("kids-badge")).toBeVisible();

  await rows.first().click();
  await expect(page).toHaveURL(/\/chat\/c1$/);
  await expect(page.getByTestId("chat-title")).toHaveText("Markus Weber");
  await expect(page.locator(".MuiBottomNavigation-root")).toHaveCount(0); // composer at the bottom instead
  await expect(page.getByTestId("chat-message")).toHaveCount(25);
  await expect(page.getByTestId("chat-message").last()).toBeInViewport();
  await expect(page.getByTestId("chat-day").last()).toHaveText("Heute");
  await expect.poll(() => s.reads.includes("c1")).toBe(true);

  // send with Enter (desktop) or the button (touch keyboards)
  await page.getByTestId("chat-input").fill("Hallo Markus 👋");
  // dispatchEvent: the dev server's issue badge (bottom left) may cover the composer
  await page.getByTestId("chat-send").dispatchEvent("click");
  await expect(page.getByTestId("chat-message").last()).toContainText("Hallo Markus 👋");
  await expect(page.getByTestId("chat-message").last()).toHaveAttribute("data-own", "true");
  await expect(page.getByTestId("chat-message").last().getByTestId("chat-ticks")).toHaveAttribute("data-status", "sent");
  expect(s.sent).toEqual([{ id: "c1", text: "Hallo Markus 👋" }]);
  await expect(page.getByTestId("chat-input")).toHaveValue("");

  // scrolling up loads the older page (5 messages) above, with "Gestern" as separator
  await page.getByTestId("chat-messages").evaluate((el) => { el.scrollTop = 0; });
  await expect(page.getByTestId("chat-message")).toHaveCount(31);
  await expect(page.getByTestId("chat-day").first()).toHaveText("Gestern");

  await page.getByTestId("chat-back").click();
  await expect(page).toHaveURL(/\/chat$/);
  await expect(page.getByTestId("nav-chat-badge")).toHaveCount(0);
  await expect(rows.first().getByTestId("chat-row-preview")).toContainText("Du: Hallo Markus");
});

test("new chat: person search opens the conversation", async ({ page }) => {
  const meId = await login(page);
  const s = chatState(meId);
  await mockFamily(page, familyState());
  await mockChat(page, s);
  await page.goto("/chat");
  await page.getByTestId("chat-new").click();
  await page.getByTestId("chat-people-search").fill("thom");
  await expect(page.getByTestId("chat-person")).toHaveCount(1);
  await page.getByTestId("chat-person").click();
  await expect(page).toHaveURL(/\/chat\/c3$/);
  expect(s.directs).toEqual(["u-thomas"]);
  await expect(page.getByTestId("chat-title")).toHaveText("Thomas Hoffmann");
  await expect(page.getByTestId("chat-empty")).toBeVisible();
});
