import { useDispatch, useSelector } from "react-redux";
import { useLocale } from "next-intl";
import type { AppDispatch, RootState } from "./store";
import type { PayloadOption } from "./types";

export const useAppDispatch = useDispatch.withTypes<AppDispatch>();
export const useAppSelector = useSelector.withTypes<RootState>();

/** Media key → URL. Keys never start with "/"; ready-made URLs (lobby screen handles /api/lobby/…) pass through. */
export const mediaUrl = (key?: string | null) => (key ? (key.startsWith("/") ? key : `/api/media/${key}`) : undefined);

/** Returns text in the current UI language, with fallback. */
export function useLocalized() {
  const locale = useLocale();
  return (de?: string | null, en?: string | null) => (locale === "en" ? en || de : de || en) ?? "";
}

export const optionLabel = (o: PayloadOption, locale: string) => (locale === "en" ? o.en || o.de : o.de || o.en);

export function setLocaleCookie(locale: "auto" | "de" | "en") {
  if (locale === "auto") document.cookie = "tg_locale=; path=/; max-age=0";
  else document.cookie = `tg_locale=${locale}; path=/; max-age=31536000; samesite=lax`;
}
