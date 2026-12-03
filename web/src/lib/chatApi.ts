// Chat: 1:1 conversations and (family) group chats with moderators, picture and system messages (group endpoints
// below; membership changes arrive as realtime `chat_group` → refetch). Family tenants: own nav item + chat list;
// company tenants: only the panel on the 1:1 duel result screen. Messages come from GET /api/chat/{id}/messages
// (latest page, older pages prepended by loadOlderChatMessages); new messages arrive via the realtime `chat` event and
// the send mutation, both appended to the cache with applyChatMessage (deduplicated by id).
import { api } from "./api";

export interface ChatMember { userId: string; name: string; photo?: string | null; /** kids mode → teddy */ kids?: boolean;
  /** group pickers: already a member (not selectable) */ blocked?: "member" }
/** Group timeline event (system message), names resolved by the server ("" = deleted account). */
export interface ChatSystem {
  type: "created" | "added" | "removed" | "left" | "renamed" | "photo" | "photo_removed" | "moderator" | "moderator_off" | "moderator_auto";
  actor: { userId: string; name: string };
  users: { userId: string; name: string }[];
  title?: string;
}
/** Own messages: WhatsApp-style ticks; "pending" = optimistic, client-side only (POST still running). */
export type ChatStatus = "pending" | "sent" | "delivered" | "read";
const STATUS_RANK: Record<ChatStatus, number> = { pending: 0, sent: 1, delivered: 2, read: 3 };
/** Higher of two states (receipts never downgrade). */
const upStatus = (a?: ChatStatus, b?: ChatStatus) => (!a ? b : !b ? a : STATUS_RANK[b] > STATUS_RANK[a] ? b : a);

export interface ChatLast { id: string; senderId: string; /** preview (max ~80 chars), null for photo-only messages */ text: string | null; image: boolean; at: string; status?: ChatStatus;
  /** group timeline event */ system?: ChatSystem }
/** `members` excludes the caller (1:1: members[0] is the other person). Conversations without messages are not listed. */
export interface ChatConversation {
  id: string;
  kind: "direct" | "group";
  title?: string | null;
  members: ChatMember[];
  last: ChatLast | null;
  unread: number;
  updatedAt: string;
  /** groups: picture URL (member-only) and the caller's role */
  photo?: string | null;
  role?: "member" | "moderator";
}
export interface ChatMessage { id: string; senderId: string; /** null for photo-only messages */ text: string | null; /** ready-made URL (/api/chat/media/{id}) or null */ image: string | null; at: string;
  /** own messages only */ status?: ChatStatus;
  /** groups: sender name (also of former members) */ senderName?: string;
  /** group timeline event (no text/image/status) */ system?: ChatSystem }
export interface ChatGroupMember extends ChatMember { role: "member" | "moderator"; me?: boolean }
export interface ChatGroupInfo {
  id: string; title: string | null; photo: string | null; role: "member" | "moderator"; members: ChatGroupMember[];
  /** written messages exist → adding members asks about the history */ hasMessages: boolean; maxModerators: number; maxMembers: number;
}
/** What new members see of the existing messages (default: only new ones). */
export type ChatHistory = { history: "none" | "all" } | { history: "days"; days: number };
export interface ChatPage { messages: ChatMessage[]; hasMore: boolean }
export interface ChatListResponse { conversations: ChatConversation[]; unreadTotal: number; /** under 14: no chat list */ minor?: boolean }

export const CHAT_PAGE = 25;
export const CHAT_MAX_LEN = 4000;

const time = (m: { at: string }) => Date.parse(m.at) || 0;
const byTime = (a: ChatMessage, b: ChatMessage) => time(a) - time(b) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);

/** Union of two pages by id, oldest → newest. */
const mergeMessages = (a: ChatMessage[], b: ChatMessage[]) => {
  const map = new Map<string, ChatMessage>();
  for (const m of a) map.set(m.id, m);
  for (const m of b) map.set(m.id, m);
  return [...map.values()].sort(byTime);
};

/** The other person of a 1:1 conversation (or the first member that isn't me). */
export const otherMember = (c: Pick<ChatConversation, "members">, meId?: string) =>
  c.members.find((m) => m.userId !== meId) ?? c.members[0];

/** Display name: group title, else the other member(s). */
export const conversationName = (c: ChatConversation, meId?: string) =>
  c.title || c.members.filter((m) => m.userId !== meId).map((m) => m.name).join(", ") || otherMember(c, meId)?.name || "";

/** Loose thunk type: the store's RootState is typed from the base api (injected endpoints aren't part of it). */
type Thunk = (dispatch: (a: unknown) => unknown, getState: () => unknown) => void;

export const chatApi = api.enhanceEndpoints({ addTagTypes: ["Chat", "ChatPeople", "ChatGroup"] }).injectEndpoints({
  endpoints: (b) => ({
    // one conversation (also without messages – they aren't in the list), e.g. when a fresh chat is reloaded
    chatConversation: b.query<ChatConversation, string>({ query: (id) => `/chat/${id}`, providesTags: ["Chat"] }),
    chatList: b.query<ChatListResponse, void>({
      query: () => "/chat",
      providesTags: ["Chat"],
      // the list carries the authoritative unread total → keep the nav badge (/me.chatUnread) in sync
      async onQueryStarted(_, { dispatch, queryFulfilled }) {
        try {
          const { data } = await queryFulfilled;
          dispatch(api.util.updateQueryData("me", undefined, (d) => { d.chatUnread = data.unreadTotal ?? 0; }));
        } catch { /* ignore */ }
      },
    }),
    /** People the user may start a chat with (family: visible persons with a login; company: duel opponents). */
    chatPeople: b.query<ChatMember[], string>({
      query: (q) => `/chat/people?q=${encodeURIComponent(q)}`,
      transformResponse: (r: ChatMember[] | { people?: ChatMember[] }) => (Array.isArray(r) ? r : r.people ?? []),
      providesTags: ["ChatPeople"],
    }),
    /** Group pickers (never people under 14); with `conversation`, its members are blocked "member". */
    chatGroupPeople: b.query<ChatMember[], { q: string; conversation?: string }>({
      query: ({ q, conversation }) => `/chat/people?group=1&q=${encodeURIComponent(q)}${conversation ? `&conversation=${encodeURIComponent(conversation)}` : ""}`,
      providesTags: ["ChatPeople", "ChatGroup"],
    }),
    /** New group (family): title + members → the conversation. Errors: title_missing, title_too_long, members_missing,
     *  chat_minor, chat_not_available, chat_group_full, rate_limited. */
    createChatGroup: b.mutation<ChatConversation, { title: string; memberIds: string[] }>({
      query: (body) => ({ url: "/chat/groups", method: "POST", body }),
      async onQueryStarted(_, { queryFulfilled }) {
        try { const { data } = await queryFulfilled; knownConversations.set(data.id, data); } catch { /* handled by the caller */ }
      },
      invalidatesTags: ["Chat"],
    }),
    chatGroupInfo: b.query<ChatGroupInfo, string>({ query: (id) => `/chat/${id}/group`, providesTags: ["ChatGroup"] }),
    renameChatGroup: b.mutation<{ ok: boolean; title: string }, { id: string; title: string }>({
      query: ({ id, title }) => ({ url: `/chat/${id}/group`, method: "PATCH", body: { title } }),
      invalidatesTags: ["Chat", "ChatGroup"],
    }),
    /** Group picture: original + crop from the PhotoCropper (multipart like profile photos). */
    setChatGroupPhoto: b.mutation<{ photo: string }, { id: string; body: FormData }>({
      query: ({ id, body }) => ({ url: `/chat/${id}/group/photo`, method: "PUT", body }),
      invalidatesTags: ["Chat", "ChatGroup"],
    }),
    deleteChatGroupPhoto: b.mutation<{ ok: boolean }, string>({
      query: (id) => ({ url: `/chat/${id}/group/photo`, method: "DELETE" }),
      invalidatesTags: ["Chat", "ChatGroup"],
    }),
    addChatGroupMembers: b.mutation<{ added: string[] }, { id: string; userIds: string[] } & ChatHistory>({
      query: ({ id, ...body }) => ({ url: `/chat/${id}/members`, method: "POST", body }),
      invalidatesTags: ["Chat", "ChatGroup"],
    }),
    removeChatGroupMember: b.mutation<{ ok: boolean }, { id: string; userId: string }>({
      query: ({ id, userId }) => ({ url: `/chat/${id}/members/${userId}`, method: "DELETE" }),
      invalidatesTags: ["Chat", "ChatGroup"],
    }),
    setChatGroupModerator: b.mutation<{ ok: boolean }, { id: string; userId: string; moderator: boolean }>({
      query: ({ id, userId, moderator }) => ({ url: `/chat/${id}/members/${userId}/role`, method: "PUT", body: { moderator } }),
      invalidatesTags: ["ChatGroup"],
    }),
    /** Leave a group; deleted = it was the last member. */
    leaveChatGroup: b.mutation<{ ok: boolean; deleted: boolean }, string>({
      query: (id) => ({ url: `/chat/${id}/leave`, method: "POST" }),
      async onQueryStarted(id, { queryFulfilled }) {
        try { await queryFulfilled; knownConversations.delete(id); } catch { /* handled by the caller */ }
      },
      invalidatesTags: ["Chat", "ChatGroup"],
    }),
    /** Existing or new 1:1 conversation. 403 chat_not_available (company tenants: no duel together). */
    chatDirect: b.mutation<ChatConversation, string>({
      query: (userId) => ({ url: "/chat/direct", method: "POST", body: { userId } }),
      async onQueryStarted(_, { queryFulfilled }) {
        try {
          // conversations without messages are not in GET /api/chat → remember it for the conversation page
          const { data } = await queryFulfilled;
          knownConversations.set(data.id, data);
        } catch { /* handled by the caller */ }
      },
    }),
    /** Latest page of a conversation; refetches merge into the loaded pages (older pages stay). */
    chatMessages: b.query<ChatPage, string>({
      query: (id) => `/chat/${id}/messages?limit=${CHAT_PAGE}`,
      merge: (current, incoming) => {
        const oldestCurrent = current.messages[0];
        const oldestIncoming = incoming.messages[0];
        const keepsOlder = !!oldestCurrent && (!oldestIncoming || time(oldestCurrent) < time(oldestIncoming));
        return { messages: mergeMessages(current.messages, incoming.messages), hasMore: keepsOlder ? current.hasMore : incoming.hasMore };
      },
      providesTags: (_r, _e, id) => [{ type: "Chat", id: `messages:${id}` }],
    }),
    /** Older page (before the oldest loaded message), prepended to the chatMessages cache. */
    loadOlderChatMessages: b.mutation<ChatPage, { id: string; before: string }>({
      query: ({ id, before }) => `/chat/${id}/messages?before=${encodeURIComponent(before)}&limit=${CHAT_PAGE}`,
      async onQueryStarted({ id }, { dispatch, queryFulfilled }) {
        try {
          const { data } = await queryFulfilled;
          dispatch(chatApi.util.updateQueryData("chatMessages", id, (d) => {
            d.messages = mergeMessages(data.messages, d.messages);
            d.hasMore = data.hasMore;
          }));
        } catch { /* the caller retries on the next scroll */ }
      },
    }),
    /** Text ≤ 4000 chars and/or an uploaded image key. 429 rate_limited. */
    sendChatMessage: b.mutation<ChatMessage, { id: string; text?: string; image?: string }>({
      query: ({ id, text, image }) => ({ url: `/chat/${id}/messages`, method: "POST", body: { ...(text ? { text } : {}), ...(image ? { image } : {}) } }),
      async onQueryStarted({ id, text, image }, { dispatch, getState, requestId, queryFulfilled }) {
        // optimistic text message with a clock icon until the POST returns (photos: wait for the server's URL)
        const tmpId = `tmp-${requestId}`;
        const meId = selectMe(getState())?.user.id;
        if (text && !image && meId) {
          dispatch(chatApi.util.updateQueryData("chatMessages", id, (d) => {
            d.messages = mergeMessages(d.messages, [{ id: tmpId, senderId: meId, text, image: null, at: new Date().toISOString(), status: "pending" }]);
          }));
        }
        const dropTmp = () => dispatch(chatApi.util.updateQueryData("chatMessages", id, (d) => { d.messages = d.messages.filter((m) => m.id !== tmpId); }));
        try {
          const { data } = await queryFulfilled;
          dropTmp();
          dispatch(applyChatMessage(id, { ...data, status: upStatus("sent", data.status) }, { own: true }) as never);
        } catch { dropTmp(); /* handled by the caller */ }
      },
    }),
    markChatRead: b.mutation<{ ok: boolean; unreadTotal?: number }, string>({
      query: (id) => ({ url: `/chat/${id}/read`, method: "POST" }),
      async onQueryStarted(id, { dispatch, queryFulfilled }) {
        dispatch(applyChatRead(id, false) as never); // optimistic: badge and list row drop right away
        try {
          const { data } = await queryFulfilled;
          if (typeof data.unreadTotal === "number") dispatch(setChatUnreadTotal(data.unreadTotal) as never); // authoritative total
        } catch { /* ignore */ }
      },
    }),
    /** Photo for a message (multipart `file`, max 20 MB) → key for POST messages {image}. Errors: file_too_large,
     *  image_too_large, invalid_image, 429 rate_limited. */
    chatUpload: b.mutation<{ key: string }, File>({
      query: (file) => {
        const body = new FormData();
        body.append("file", file);
        return { url: "/chat/upload", method: "POST", body };
      },
    }),
  }),
});

export const {
  useChatListQuery, useChatConversationQuery, useChatPeopleQuery, useChatDirectMutation, useChatMessagesQuery, useLoadOlderChatMessagesMutation,
  useSendChatMessageMutation, useMarkChatReadMutation, useChatUploadMutation, useChatGroupPeopleQuery, useCreateChatGroupMutation,
  useChatGroupInfoQuery, useRenameChatGroupMutation, useSetChatGroupPhotoMutation, useDeleteChatGroupPhotoMutation,
  useAddChatGroupMembersMutation, useRemoveChatGroupMemberMutation, useSetChatGroupModeratorMutation, useLeaveChatGroupMutation,
} = chatApi;

/** Conversations returned by POST /direct (may have no messages yet, so the list doesn't contain them). */
export const knownConversations = new Map<string, ChatConversation>();

// ---------------------------------------------------------------------------------------------------------------------
// Client-side presence: which conversation is on screen right now (no unread bump / toast for it) and whether the
// duel result chat panel is open (company tenants show chat toasts only there).

let activeChat: string | null = null;
let duelChatOpen = 0;

/** The conversation page / duel panel registers its conversation while mounted. Returns the cleanup. */
export function setActiveChat(id: string | null) {
  activeChat = id;
  return () => { if (activeChat === id) activeChat = null; };
}
export const isChatOnScreen = (id: string) =>
  activeChat === id && (typeof document === "undefined" || document.visibilityState === "visible");

export function registerDuelChatPanel() {
  duelChatOpen++;
  return () => { duelChatOpen = Math.max(0, duelChatOpen - 1); };
}
export const duelChatPanelOpen = () => duelChatOpen > 0;

type ListState = Parameters<ReturnType<typeof chatApi.endpoints.chatList.select>>[0];
type MeState = Parameters<ReturnType<typeof api.endpoints.me.select>>[0];
const selectChatList = (state: unknown) => chatApi.endpoints.chatList.select()(state as ListState).data;
const selectMe = (state: unknown) => api.endpoints.me.select()(state as MeState).data;

/**
 * New message (own send or realtime): append it to the open conversation (if cached) and move the conversation to the
 * top of the list with the new preview. Unread counters go up only for messages of others that aren't on screen.
 */
export const applyChatMessage = (conversationId: string, message: ChatMessage, opts: { own?: boolean } = {}): Thunk => (dispatch, getState) => {
  const state = getState();
  const meId = selectMe(state)?.user.id;
  const own = opts.own || message.senderId === meId;
  dispatch(chatApi.util.updateQueryData("chatMessages", conversationId, (d) => {
    // the realtime echo of an own message may beat the POST response → replace the optimistic copy
    if (own) {
      const tmp = d.messages.findIndex((m) => m.status === "pending" && m.id.startsWith("tmp-") && m.text === message.text && !message.image);
      if (tmp >= 0) d.messages.splice(tmp, 1);
    }
    const existing = d.messages.find((m) => m.id === message.id);
    if (existing) existing.status = upStatus(existing.status, message.status);
    else d.messages = mergeMessages(d.messages, [own && !message.system ? { ...message, status: upStatus("sent", message.status) } : message]);
  }));
  const bump = !own && !message.system && !isChatOnScreen(conversationId);
  const list = selectChatList(state);
  const known = list?.conversations.find((c) => c.id === conversationId);
  if (list && !known) {
    dispatch(chatApi.util.invalidateTags(["Chat"])); // new conversation: reload the list (brings the unread total too)
  } else if (known && known.last?.id !== message.id) {
    dispatch(chatApi.util.updateQueryData("chatList", undefined, (d) => {
      const c = d.conversations.find((x) => x.id === conversationId);
      if (!c) return;
      const text = message.text ? (message.text.length > 80 ? `${message.text.slice(0, 79)}…` : message.text) : null;
      c.last = { id: message.id, senderId: message.senderId, text, image: !!message.image, at: message.at,
        ...(message.system ? { system: message.system } : own ? { status: upStatus("sent", message.status) } : {}) };
      c.updatedAt = message.at;
      if (bump) { c.unread += 1; d.unreadTotal += 1; }
      d.conversations.sort((a, b2) => (Date.parse(b2.updatedAt) || 0) - (Date.parse(a.updatedAt) || 0));
    }));
  }
  if (bump && !(list && !known)) dispatch(api.util.updateQueryData("me", undefined, (d) => { d.chatUnread = (d.chatUnread ?? 0) + 1; }));
};

/** Server's unread total (read response) → list + nav badge. */
export const setChatUnreadTotal = (total: number): Thunk => (dispatch) => {
  dispatch(chatApi.util.updateQueryData("chatList", undefined, (d) => { d.unreadTotal = total; }));
  dispatch(api.util.updateQueryData("me", undefined, (d) => { if (d.chatUnread !== undefined || total) d.chatUnread = total; }));
};

/** Conversation read (own POST or realtime `chat_read` from another session): clear its unread count.
 *  `refetchUnknown`: count not in the list → reload /me for the badge (realtime; the own POST returns the total). */
export const applyChatRead = (conversationId: string, refetchUnknown = true): Thunk => (dispatch, getState) => {
  const list = selectChatList(getState());
  const c = list?.conversations.find((x) => x.id === conversationId);
  if (!list || !c) {
    if (refetchUnknown && selectMe(getState())?.chatUnread) dispatch(api.util.invalidateTags(["Me"])); // unknown count → let /me tell
    return;
  }
  if (!c.unread) return;
  const n = c.unread;
  dispatch(chatApi.util.updateQueryData("chatList", undefined, (d) => {
    const x = d.conversations.find((y) => y.id === conversationId);
    if (x) x.unread = 0;
    d.unreadTotal = Math.max(0, d.unreadTotal - n);
  }));
  dispatch(api.util.updateQueryData("me", undefined, (d) => { d.chatUnread = Math.max(0, (d.chatUnread ?? 0) - n); }));
};

/** Name of a message sender from the cached list (for toasts), if known. */
export const chatSenderName = (state: unknown, conversationId: string, senderId: string) => {
  const list = selectChatList(state);
  const c = list?.conversations.find((x) => x.id === conversationId);
  return c?.members.find((m) => m.userId === senderId);
};

/**
 * Realtime `chat_receipt`: a member received/read the conversation up to the given times → raise the ticks of own
 * messages sent at or before them (never downgrade).
 */
export const applyChatReceipt = (conversationId: string, deliveredAt?: string | null, readAt?: string | null): Thunk => (dispatch, getState) => {
  const meId = selectMe(getState())?.user.id;
  if (!meId) return;
  const r = readAt ? Date.parse(readAt) : NaN, dl = deliveredAt ? Date.parse(deliveredAt) : NaN;
  const statusAt = (at: string): ChatStatus | undefined => {
    const t = Date.parse(at);
    return t <= r ? "read" : t <= dl ? "delivered" : undefined;
  };
  dispatch(chatApi.util.updateQueryData("chatMessages", conversationId, (d) => {
    for (const m of d.messages) {
      if (m.senderId !== meId || m.status === "pending" || m.system) continue;
      const st = statusAt(m.at);
      if (st) m.status = upStatus(m.status, st);
    }
  }));
  dispatch(chatApi.util.updateQueryData("chatList", undefined, (d) => {
    const c = d.conversations.find((x) => x.id === conversationId);
    if (!c?.last || c.last.senderId !== meId || c.last.system) return;
    const st = statusAt(c.last.at);
    if (st) c.last.status = upStatus(c.last.status, st);
  }));
};

const deliveredSent = new Map<string, number>();
/** POST /api/chat/{id}/delivered for a message of someone else (fire-and-forget, at most once per ~2 s per conversation). */
export function markChatDelivered(conversationId: string) {
  const now = Date.now();
  if (now - (deliveredSent.get(conversationId) ?? 0) < 2000) return;
  deliveredSent.set(conversationId, now);
  void fetch(`/api/chat/${encodeURIComponent(conversationId)}/delivered`, { method: "POST", credentials: "include" }).catch(() => undefined);
}
