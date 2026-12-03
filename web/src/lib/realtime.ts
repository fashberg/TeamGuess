"use client";
import { useEffect, useRef } from "react";
import { useTranslations } from "next-intl";
import { api } from "./api";
import { reportsApi } from "./reportsApi";
import { applyDuelEvent, duelApi, type Duel } from "./duelApi";
import { applyChatMessage, applyChatRead, applyChatReceipt, markChatDelivered, chatApi, chatSenderName, duelChatPanelOpen, isChatOnScreen, type ChatMessage } from "./chatApi";
import { withTeddy } from "@/components/KidsBadge";
import { useQuestionLocale } from "./questionLang";
import type { RootState } from "./store";
import { useAppDispatch } from "./hooks";
import { pushToast } from "./store";

interface RtEvent { type: string; data?: Record<string, unknown> }

/** Connects the WebSocket and translates events into cache invalidations and toasts. */
export function useRealtime(enabled: boolean, notifications: boolean, tenantId?: string) {
  const dispatch = useAppDispatch();
  const t = useTranslations("realtime");
  const tReasons = useTranslations("myQuestions.reasons");
  // question language for titles in toasts – in a ref so a change doesn't reconnect the socket
  const qLang = useQuestionLocale();
  const qLangRef = useRef(qLang);
  qLangRef.current = qLang;

  useEffect(() => {
    if (!enabled) return;
    let ws: WebSocket | null = null;
    let retry = 1000;
    let closed = false;
    let lbTimer: ReturnType<typeof setTimeout> | null = null;
    let todoTimer: ReturnType<typeof setTimeout> | null = null;
    let opened = false; // reconnects (not the first connect) refetch state that may have changed meanwhile
    let duelNotified = ""; // duel id the "you were challenged" toast was shown for

    const reason = (r: unknown) => (typeof r === "string" && tReasons.has(r) ? tReasons(r) : String(r ?? ""));

    const handle = (ev: RtEvent) => {
      switch (ev.type) {
        case "online": { // live "x online" on the start page (server debounces connects/disconnects)
          const count = Number((ev.data as { count?: number } | undefined)?.count);
          if (Number.isFinite(count)) dispatch(api.util.updateQueryData("me", undefined, (d) => { d.online = count; }));
          break;
        }
        case "leaderboard":
          // Throttled: with many players, don't reload on every point
          if (!lbTimer) lbTimer = setTimeout(() => { dispatch(api.util.invalidateTags(["Leaderboard"])); lbTimer = null; }, 3000);
          break;
        case "question_played": {
          dispatch(api.util.invalidateTags(["MyQuestions", "Eligibility"]));
          if (notifications) {
            const d = ev.data ?? {};
            const result = d.skipped ? t("questionPlayedSkipped") : d.correct ? t("questionPlayedCorrect") : t("questionPlayedWrong");
            const qid = typeof d.questionId === "string" ? d.questionId : "";
            const str = (v: unknown) => (typeof v === "string" ? v.trim() : "");
            let title = qLangRef.current === "en" ? str(d.textEn) || str(d.textDe) : str(d.textDe) || str(d.textEn);
            if (title.length > 60) title = `${title.slice(0, 59).trimEnd()}…`;
            dispatch(pushToast({ message: title ? t("questionPlayedTitle", { result, title }) : t("questionPlayed", { result }), severity: "info",
              action: { label: t("questionPlayedOpen"), href: qid ? `/my-questions?q=${encodeURIComponent(qid)}` : "/my-questions" } }));
          }
          break;
        }
        case "question_status": {
          dispatch(api.util.invalidateTags(["MyQuestions", "Eligibility", "Me"]));
          const d = ev.data ?? {};
          const map: Record<string, { msg: string; sev: "success" | "warning" | "info" }> = {
            active: { msg: t("questionActive"), sev: "success" },
            rejected: { msg: t("questionRejected", { reason: reason(d.reason) }), sev: "warning" },
            review: { msg: t("questionReview"), sev: "info" },
            deactivated: { msg: d.reason === "reported" ? t("questionReported") : t("questionDeactivated"), sev: "info" },
          };
          // Daily AI limit reached: question stays in the queue
          if (d.status === "pending" && d.reason === "ai_quota") map.pending = { msg: reason(d.reason), sev: "info" };
          const m = map[String(d.status)];
          if (m) dispatch(pushToast({ message: m.msg, severity: m.sev, action: { label: "→", href: "/my-questions" } }));
          break;
        }
        case "question_report":
          // Staff only: a player reported a question
          dispatch(reportsApi.util.invalidateTags(["Reports", "Overview", "AdminQuestions", "CompanyQuestions"]));
          dispatch(pushToast({ message: t(ev.data?.offline ? "questionReportOffline" : "questionReport"), severity: "warning",
            action: { label: "→", href: "/admin/reports" } }));
          break;
        case "report_message":
          // Player: staff answered one of the own question reports → message card at the top of the home page
          // (a justified report: points credited – data.reward = total)
          dispatch(reportsApi.util.invalidateTags(["Me", "ReportMessages"]));
          dispatch(pushToast(ev.data?.reward
            ? { message: t("reportReward", { points: Number(ev.data.reward) }), severity: "success", action: { label: "→", href: "/" } }
            : { message: t("reportMessage"), severity: "info", action: { label: "→", href: "/" } }));
          break;
        case "report_reply":
          // Staff: the reporter replied to an answer (thread + unread markers in the reports list)
          dispatch(reportsApi.util.invalidateTags(["Reports", "Overview", { type: "ReportThread", id: String(ev.data?.reportId ?? "") }]));
          dispatch(pushToast({ message: t("reportReply"), severity: "info", action: { label: "→", href: "/admin/reports" } }));
          break;
        case "question_message":
          // Creator: staff wrote about one of the own questions → message card at the top of the home page
          dispatch(reportsApi.util.invalidateTags(["Me", "QuestionMessages" as never, "MyQuestions"]));
          dispatch(pushToast({ message: t("questionMessage"), severity: "info", action: { label: "→", href: "/" } }));
          break;
        case "question_about_me":
          // Family subject: someone asked an "about someone else" question about me → accept/reject card on the home page
          dispatch(reportsApi.util.invalidateTags(["Me", "QuestionsAboutMe" as never]));
          dispatch(pushToast({ message: ev.data?.name ? t("questionAboutMe", { name: String(ev.data.name) }) : t("questionAboutMeAnon"),
            severity: "info", action: { label: "→", href: "/" } }));
          break;
        case "question_reply":
          // Staff: the creator replied to a moderation message (or edited/deactivated the question)
          dispatch(reportsApi.util.invalidateTags(["AdminQuestions", "Overview", { type: "QuestionThread" as never, id: String(ev.data?.questionId ?? "") }]));
          dispatch(pushToast({ message: t("questionReply"), severity: "info", action: { label: "→", href: "/admin/questions" } }));
          break;
        case "admin_todo":
          // Staff only: an item entered/left a to-do list (moderation, anomalies, reports, suggestions) –
          // by anyone, incl. jobs → refresh the tab badges and open lists (lightly throttled)
          if (!todoTimer) todoTimer = setTimeout(() => {
            todoTimer = null;
            dispatch(reportsApi.util.invalidateTags(["Overview", "Reports", "AdminQuestions", "CompanyQuestions", "Flags" as never,
              "FamilyModeration" as never]));
          }, 300);
          break;
        case "family_dispute":
          // Admins of family tenants: a family member disputes a fact about them
          dispatch(api.util.invalidateTags(["Family" as never, "FamilyTodos" as never]));
          dispatch(pushToast({ message: t("familyDispute"), severity: "warning", action: { label: "→", href: "/admin/family" } }));
          break;
        case "family_changed":
          // A moderator approved/rejected a family entry concerning the user → family pages, "Stimmt das?" to-dos, points
          dispatch(api.util.invalidateTags(["Family" as never, "FamilyTodos" as never, "Me", "Leaderboard"]));
          break;
        case "credit_earned":
          dispatch(api.util.invalidateTags(["Me", "Eligibility"]));
          break;
        case "level_up":
          dispatch(api.util.invalidateTags(["Me"]));
          break;
        case "suggestion_accepted":
          dispatch(api.util.invalidateTags(["Me", "CompanySuggestions", "Leaderboard"]));
          dispatch(pushToast({ message: t("suggestionAccepted", { points: Number(ev.data?.points ?? 50) }), severity: "success",
            action: { label: "→", href: "/my-questions" } }));
          break;
        case "duel": {
          // Live 1:1 duel: the pushed state (personalized for this user) goes straight into the cache
          const duel = ev.data as unknown as Duel | undefined;
          if (!duel?.id) break;
          dispatch(applyDuelEvent(duel) as unknown as Parameters<typeof dispatch>[0]);
          // Elsewhere in the app when a match starts (someone challenged me) → small notice with a link to the duel
          if (duel.status === "pending" && duel.phase === "ready" && duelNotified !== duel.id
            && !window.location.pathname.startsWith("/duel")) {
            duelNotified = duel.id;
            dispatch(pushToast({ message: t("duelChallenged", { name: duel.opponent?.name ?? "" }), severity: "info",
              action: { label: t("duelGo"), href: "/duel" } }));
          }
          break;
        }
        case "duel_queue":
          // waiting list changed (someone joined/left) → reload the duel state
          dispatch(duelApi.util.invalidateTags(["Duel"]));
          break;
        case "chat": {
          // New chat message (to all members, incl. the sender's other sessions) → append + list/badge; toast when it is
          // from someone else and not on screen (family: everywhere; company: only on the duel result screen)
          const d = ev.data as { conversationId?: string; message?: ChatMessage; senderName?: string } | undefined;
          if (!d?.conversationId || !d.message?.id) break;
          const { conversationId, message, senderName } = d;
          dispatch(applyChatMessage(conversationId, message) as unknown as Parameters<typeof dispatch>[0]);
          // a message of someone else reached this device → "delivered" ticks for the sender
          dispatch(((_: unknown, getState: () => RootState) => {
            const meId = api.endpoints.me.select()(getState()).data?.user.id;
            if (meId && message.senderId !== meId) markChatDelivered(conversationId);
          }) as unknown as Parameters<typeof dispatch>[0]);
          dispatch(((_: unknown, getState: () => RootState) => {
            const state = getState();
            const me = api.endpoints.me.select()(state).data;
            if (!me || message.senderId === me.user.id || message.system || isChatOnScreen(conversationId)) return;
            if (me.chatAvailable === false) return; // under 14: no chat toasts (only the post-duel panel)
            if (window.location.pathname === "/chat") return; // the chat list shows it (bold row + badge)
            const family = me.tenant.edition === "family";
            if (!family && !duelChatPanelOpen()) return;
            const sender = chatSenderName(state, conversationId, message.senderId);
            const name = sender ? withTeddy(sender.name, sender.kids) : senderName;
            dispatch(pushToast({
              message: name ? t("chatMessage", { name }) : t("chatMessageAnon"),
              severity: "info",
              ...(family ? { action: { label: t("chatOpen"), href: `/chat/${conversationId}` } } : {}),
            }));
          }) as unknown as Parameters<typeof dispatch>[0]);
          break;
        }
        case "chat_receipt": {
          // a member received/read the conversation → ticks of own messages
          const d = ev.data as { conversationId?: string; deliveredAt?: string | null; readAt?: string | null } | undefined;
          if (d?.conversationId) dispatch(applyChatReceipt(d.conversationId, d.deliveredAt, d.readAt) as unknown as Parameters<typeof dispatch>[0]);
          break;
        }
        case "chat_group": {
          // group members/name/picture changed (or I was added/removed) → reload list, conversation and group info
          dispatch(chatApi.util.invalidateTags(["Chat", "ChatGroup"]));
          break;
        }
        case "chat_read": {
          const id = String(ev.data?.conversationId ?? "");
          if (id) dispatch(applyChatRead(id) as unknown as Parameters<typeof dispatch>[0]);
          break;
        }
        case "referral":
          dispatch(api.util.invalidateTags(["Me", "Referral"]));
          dispatch(pushToast({ message: t("referral", { points: Number(ev.data?.points ?? 0) }), severity: "success",
            action: { label: "→", href: "/profile#invited" } }));
          break;
      }
    };

    const connect = () => {
      const url = process.env.NEXT_PUBLIC_WS_URL || `${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/ws`;
      ws = new WebSocket(url);
      ws.onopen = () => {
        retry = 1000;
        // missed events while disconnected: a running duel moves on without us → refetch its state
        if (opened) {
          dispatch(duelApi.util.invalidateTags(["Duel"]));
          dispatch(chatApi.util.invalidateTags(["Chat"])); // missed chat messages: list + open conversations (merged)
          dispatch(api.util.invalidateTags(["Me"])); // unread badge
        }
        opened = true;
      };
      ws.onmessage = (m) => { try { handle(JSON.parse(m.data)); } catch { /* ignore */ } };
      ws.onclose = (ev) => {
        if (closed) return;
        // Server closed the connection (account disabled, sessions ended) → reload /me so the app
        // detects the missing session immediately (instead of on the next request)
        if (ev.code === 1008) dispatch(api.util.invalidateTags(["Me"]));
        setTimeout(connect, retry);
        retry = Math.min(retry * 2, 30000);
      };
    };
    connect();
    return () => {
      closed = true;
      if (lbTimer) clearTimeout(lbTimer);
      if (todoTimer) clearTimeout(todoTimer);
      ws?.close();
    };
  }, [enabled, notifications, tenantId, dispatch, t, tReasons]); // tenantId: switch → new connection
}
