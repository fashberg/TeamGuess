// Privacy notice (per tenant, otherwise global default) – extends the API slice.
import { api, withTenant } from "./api";

export interface PrivacyTexts { textDe: string; textEn: string; operator?: string }

const privacyApi = api.enhanceEndpoints({ addTagTypes: ["Privacy"] }).injectEndpoints({
  endpoints: (b) => ({
    privacy: b.query<PrivacyTexts & { source: "tenant" | "global" | "default" | "none" }, void>({ query: () => "/about/privacy", providesTags: ["Privacy"] }),
    adminPrivacy: b.query<PrivacyTexts & { scope: "global" | "tenant"; global?: PrivacyTexts; defaultDe?: string; defaultEn?: string }, { scope: "global" | "tenant"; tenant?: string }>({
      query: ({ scope, tenant }) => withTenant(`/admin/privacy?scope=${scope}`, tenant), providesTags: ["Privacy"],
    }),
    saveAdminPrivacy: b.mutation<PrivacyTexts, { scope: "global" | "tenant"; tenant?: string; body: PrivacyTexts }>({
      query: ({ scope, tenant, body }) => ({ url: withTenant(`/admin/privacy?scope=${scope}`, tenant), method: "PUT", body }),
      invalidatesTags: ["Privacy"],
    }),
    translatePrivacy: b.mutation<{ translation: string; lang: "de" | "en" }, { scope: "global" | "tenant"; tenant?: string; text: string; from: "de" | "en" }>({
      query: ({ scope, tenant, text, from }) => ({ url: withTenant(`/admin/privacy/translate?scope=${scope}`, tenant), method: "POST", body: { text, from } }),
    }),
  }),
});

export const { usePrivacyQuery, useAdminPrivacyQuery, useSaveAdminPrivacyMutation, useTranslatePrivacyMutation } = privacyApi;
