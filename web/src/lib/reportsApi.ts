// Question reports (players report a played question; staff review them) – extends the API slice.
import { api, withTenant } from "./api";

export type ReportReason = "wrong" | "offensive" | "other";
export const REPORT_REASONS: ReportReason[] = ["wrong", "offensive", "other"];
export const REPORT_COMMENT_MAX = 500;
/** Max length of a thread message (staff answer / player reply). */
export const REPORT_MESSAGE_MAX = 2000;

export type ReportKind = "personalized" | "company" | "auto" | "special";

export interface QuestionReport {
  id: string; reporterId: string | null; reporterName: string | null; reason: ReportReason; comment: string; createdAt: string;
  /** The reporter appears in the answer (took the question offline immediately). */
  reporterInAnswer: boolean; tookOffline: boolean;
  status: "open" | "dismissed" | "confirmed"; resolvedByName: string | null; resolvedAt: string | null;
  /** Conversation with the reporter (staff answers, player replies); null = no messages yet. */
  thread?: ReportThreadSummary | null;
  /** Points the answer cost the reporter (refunded if the report is justified); lostEstimated = estimate (older report). */
  lostPoints?: number; lostEstimated?: boolean;
  /** Justified report: total credited (refund + finder's fee) and the refund part; null = not rewarded. */
  rewardPoints?: number | null; rewardRefund?: number | null;
  /** The question exactly as the reporter saw it: text, photo, answers in the shown order; null once the instance is gone. */
  asked?: ReportAsked | null;
}

/** Served question of a report (result: correct | wrong | skipped | expired, empty = unanswered). */
export interface ReportAsked {
  textDe: string; textEn: string; hasImage: boolean; image?: string; result: string;
  options: { de: string; en: string; correct: boolean; chosen: boolean; image?: string; person?: boolean }[];
}

/** Finder's fee for a justified report (backend game.ReportFinderFee). */
export const REPORT_FINDER_FEE = 250;

export interface ReportThreadSummary {
  messages: number; unreadFromPlayer: number;
  /** e.g. waiting_staff | resolved | still_broken (thread state after the last message) */
  state: string; last: ReportMessage | null;
}

/** One message in the thread between staff and the reporting player. Player replies may carry an outcome. */
export type ReportMessageKind = "message" | "resolved" | "still_broken" | "reward";
export interface ReportMessage {
  id: string; authorRole: "staff" | "player"; authorName?: string | null; body: string; kind: ReportMessageKind; createdAt: string;
  readAt?: string | null;
}

/** Player view: a report of their own with unread staff messages. */
export interface PlayerReportThread {
  reportId: string; question: { text: string; textDe?: string; textEn?: string; kind: ReportKind; template?: string | null }; reportedAt: string; reason: ReportReason; comment?: string;
  messages: ReportMessage[];
  /** Justified report: points credited (shown with the "reward" system message). */
  reward?: { points: number; refund: number; finder: number } | null;
}

/** All reports of one question (personalized/company: questionId; auto/special: template + subject). */
export interface ReportGroup {
  key: string; kind: ReportKind; questionId: string | null; template: string | null; subjectId: string | null;
  /** Auto-generated questions: the person asked about. */
  subjectName?: string | null;
  textDe: string; textEn: string; offline: boolean; questionStatus: string | null; lastAt: string; reports: QuestionReport[];
}

export const reportsApi = api.enhanceEndpoints({ addTagTypes: ["Reports", "ReportThread", "ReportMessages"] }).injectEndpoints({
  endpoints: (b) => ({
    reportQuestion: b.mutation<{ ok: boolean; offline: boolean }, { instanceId: string; reason: ReportReason; comment: string }>({
      query: ({ instanceId, reason, comment }) => ({ url: `/game/instance/${instanceId}/report`, method: "POST", body: { reason, comment } }),
      invalidatesTags: ["Reports", "Overview"], // a staff member reporting sees the new report right away
    }),
    adminReports: b.query<{ groups: ReportGroup[]; openCount: number }, { tenant?: string; status: "open" | "resolved" }>({
      query: ({ tenant, status }) => withTenant(`/admin/reports?status=${status}`, tenant), providesTags: ["Reports"],
    }),
    resolveReport: b.mutation<
      { ok: boolean; offline: boolean; justified: boolean; rewarded: number; rewardPoints: number },
      { tenant?: string; key: string; action: "dismiss" | "confirm"; justified?: boolean }
    >({
      query: ({ tenant, key, action, justified }) => ({ url: withTenant("/admin/reports/resolve", tenant), method: "POST", body: { key, action, justified } }),
      invalidatesTags: ["Reports", "Overview", "AdminQuestions", "CompanyQuestions", "Autogen", "Specials"],
    }),
    // Staff: thread of one report + answer to the reporter
    reportThread: b.query<ReportMessage[], { tenant?: string; reportId: string }>({
      query: ({ tenant, reportId }) => withTenant(`/admin/reports/${reportId}/messages`, tenant),
      transformResponse: (r: ReportMessage[] | { messages: ReportMessage[] }) => (Array.isArray(r) ? r : r?.messages ?? []),
      providesTags: (_r, _e, { reportId }) => [{ type: "ReportThread", id: reportId }],
    }),
    sendReportMessage: b.mutation<unknown, { tenant?: string; reportId: string; body: string }>({
      query: ({ tenant, reportId, body }) => ({ url: withTenant(`/admin/reports/${reportId}/messages`, tenant), method: "POST", body: { body } }),
      invalidatesTags: (_r, _e, { reportId }) => [{ type: "ReportThread", id: reportId }, "Reports"],
    }),
    // Player: threads with unread staff messages (shown at the top of the home page)
    myReportMessages: b.query<PlayerReportThread[], void>({
      query: () => "/me/report-messages",
      transformResponse: (r: PlayerReportThread[] | { threads: PlayerReportThread[] }) => (Array.isArray(r) ? r : r?.threads ?? []),
      providesTags: ["ReportMessages"],
    }),
    replyReportMessage: b.mutation<unknown, { reportId: string; body?: string; outcome?: "resolved" | "still_broken" }>({
      query: ({ reportId, body, outcome }) => ({ url: `/me/report-messages/${reportId}`, method: "POST", body: { body, outcome } }),
      invalidatesTags: ["ReportMessages", "Me"],
    }),
    readReportMessages: b.mutation<unknown, string>({
      query: (reportId) => ({ url: `/me/report-messages/${reportId}/read`, method: "POST" }),
      invalidatesTags: ["ReportMessages", "Me"],
    }),
  }),
});

export const {
  useReportQuestionMutation, useAdminReportsQuery, useResolveReportMutation, useReportThreadQuery, useSendReportMessageMutation,
  useMyReportMessagesQuery, useReplyReportMessageMutation, useReadReportMessagesMutation,
} = reportsApi;
