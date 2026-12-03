"use client";
// Tenant question language (settings.questionLanguages): with a single language, every question, answer and
// reveal is shown in it regardless of the person's UI language (the API already collapses play payloads);
// the editors offer only that language and skip the AI translation.
import { useLocale } from "next-intl";
import { useMeQuery } from "./api";
import type { QuestionLanguages } from "./types";

/** The single question language of a tenant setting ("de" | "en"), null = both languages. */
export const singleQuestionLang = (v?: QuestionLanguages | null): "de" | "en" | null => (v === "de" || v === "en" ? v : null);

/** The current tenant's single question language from /me, null = both languages. */
export function useQuestionLang(): "de" | "en" | null {
  const { data: me } = useMeQuery();
  return singleQuestionLang(me?.tenant.questionLanguages);
}

/** Language to show question content in: the tenant's question language, otherwise the UI language. */
export function useQuestionLocale(): "de" | "en" {
  const locale = useLocale();
  return useQuestionLang() ?? (locale === "en" ? "en" : "de");
}

/** Like useLocalized, but for question texts (respects the tenant's question language). */
export function useQuestionLocalized() {
  const lang = useQuestionLocale();
  return (de?: string | null, en?: string | null) => (lang === "en" ? en || de : de || en) ?? "";
}
