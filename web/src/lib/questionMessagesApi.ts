// Moderation messages on personal questions: staff write to the creator (optionally together with approve/reject),
// the creator sees them at the top of the home page and replies, edits or deactivates the question.
import { api, withTenant } from "./api";
import type { QuestionStatus } from "./types";

export const QUESTION_MESSAGE_MAX = 2000;

export type QuestionModAction = "approve" | "reject" | "comment";
/** kind: message | approved | rejected | edited (creator edited the question) | deactivated – unknown kinds show no chip. */
export interface QuestionMessage {
  id: string; authorRole: "staff" | "player" | string; authorName?: string | null; body: string; kind: string; createdAt: string;
  readAt?: string | null;
}

/** Creator view: own question with unread staff messages. */
export interface CreatorQuestionThread {
  questionId: string; /** company/family question suggestion of the person: no editing/deactivating */ suggestion?: boolean; question: { text: string; textDe?: string | null; textEn?: string | null; status: QuestionStatus; statusReason?: string | null };
  messages: QuestionMessage[];
}

const list = <T,>(key: string) => (r: T[] | Record<string, T[]>) => (Array.isArray(r) ? r : r?.[key] ?? []);

export const questionMessagesApi = api.enhanceEndpoints({ addTagTypes: ["QuestionThread", "QuestionMessages"] }).injectEndpoints({
  endpoints: (b) => ({
    // Staff
    adminQuestionMessages: b.query<QuestionMessage[], { tenant?: string; id: string }>({
      query: ({ tenant, id }) => withTenant(`/admin/questions/${id}/messages`, tenant),
      transformResponse: list<QuestionMessage>("messages"),
      providesTags: (_r, _e, { id }) => [{ type: "QuestionThread", id }],
    }),
    sendQuestionMessage: b.mutation<unknown, { tenant?: string; id: string; body: string; action?: QuestionModAction }>({
      query: ({ tenant, id, body, action }) => ({ url: withTenant(`/admin/questions/${id}/messages`, tenant), method: "POST", body: { body, action } }),
      invalidatesTags: (_r, _e, { id }) => [{ type: "QuestionThread", id }, "AdminQuestions", "CompanyQuestions", "Overview"],
    }),
    // Creator
    myQuestionMessages: b.query<CreatorQuestionThread[], void>({
      query: () => "/me/question-messages",
      transformResponse: list<CreatorQuestionThread>("threads"),
      providesTags: ["QuestionMessages"],
    }),
    replyQuestionMessage: b.mutation<unknown, { id: string; body?: string; action?: "deactivate" }>({
      query: ({ id, body, action }) => ({ url: `/me/question-messages/${id}`, method: "POST", body: { body, action } }),
      invalidatesTags: ["QuestionMessages", "Me", "MyQuestions", "Eligibility"],
    }),
    readQuestionMessages: b.mutation<unknown, string>({
      query: (id) => ({ url: `/me/question-messages/${id}/read`, method: "POST" }),
      invalidatesTags: ["QuestionMessages", "Me"],
    }),
  }),
});

export const {
  useAdminQuestionMessagesQuery, useSendQuestionMessageMutation, useMyQuestionMessagesQuery, useReplyQuestionMessageMutation,
  useReadQuestionMessagesMutation,
} = questionMessagesApi;
