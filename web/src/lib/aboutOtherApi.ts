// Family question type "about someone else" (category "other"): the subject's side (questions others asked about me,
// accept/reject) and the subject detection that offers converting a general question / family question suggestion.
import { api } from "./api";
import type { QuestionStatus } from "./types";

export const ABOUT_ME_REASON_MAX = 500;

export type SubjectStatus = "open" | "accepted" | "rejected";

/** A question another family member asked about me (GET /me/questions-about-me). */
export interface QuestionAboutMe {
  id: string;
  creator: { userId: string; name: string; photo?: string | null };
  textDe: string | null; textEn: string | null;
  /** the subject's decision */
  status: SubjectStatus;
  /** the question's own state (pending/review/active/…), if the server sends it */
  questionStatus?: QuestionStatus | null;
  createdAt: string; decidedAt?: string | null;
  mature?: boolean; image?: string | null;
  /** optional reason given when rejecting */
  reason?: string | null;
  /** person: I am the correct answer; freetext: a question about me with text answers ("options", index 0 = correct) */
  target?: "person" | "freetext";
  options?: { kind: "person" | "random" | "text"; de?: string; en?: string; personId?: string; name?: string; photo?: string | null; correct: boolean }[];
}

/** POST /questions/detect-subject: does a general question / suggestion revolve around one family person? */
export interface DetectSubjectResult { aboutPerson: boolean; personId?: string | null; personName?: string | null; personPhoto?: string | null }

const list = (r: QuestionAboutMe[] | { questions?: QuestionAboutMe[] }) => (Array.isArray(r) ? r : r?.questions ?? []);

export const aboutOtherApi = api.enhanceEndpoints({ addTagTypes: ["QuestionsAboutMe"] }).injectEndpoints({
  endpoints: (b) => ({
    questionsAboutMe: b.query<QuestionAboutMe[], void>({
      query: () => "/me/questions-about-me",
      transformResponse: list,
      providesTags: ["QuestionsAboutMe"],
    }),
    decideQuestionAboutMe: b.mutation<unknown, { id: string; action: "accept" | "reject"; reason?: string }>({
      query: ({ id, action, reason }) => ({ url: `/me/questions-about-me/${id}`, method: "POST", body: { action, ...(reason ? { reason } : {}) } }),
      invalidatesTags: ["QuestionsAboutMe", "Me"],
    }),
    detectSubject: b.mutation<DetectSubjectResult, { text: string; lang: string; options?: string[] }>({
      query: (body) => ({ url: "/questions/detect-subject", method: "POST", body }),
    }),
  }),
});

export const { useQuestionsAboutMeQuery, useDecideQuestionAboutMeMutation, useDetectSubjectMutation } = aboutOtherApi;
