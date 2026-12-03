"use client";
import { useCallback } from "react";
import { useTranslations } from "next-intl";
import { errorCode } from "./api";
import { useAppDispatch } from "./hooks";
import { pushToast } from "./store";

/** Translates API error codes; unknown codes are shown raw. */
export function useErrorMessage() {
  const t = useTranslations("errors");
  return useCallback((e: unknown) => {
    const code = errorCode(e) ?? ((e as { status?: string })?.status === "FETCH_ERROR" ? "network" : undefined);
    if (code === "plan_limit") { // 403 plan_limit {limit, max}: which plan limit was hit
      const d = (e as { data?: { limit?: string; max?: number } })?.data;
      const key = `planLimit.${d?.limit ?? ""}`;
      return t.has(key) ? t(key, { max: d?.max ?? 0 }) : t("plan_limit");
    }
    return code && t.has(code) ? t(code) : code ? `${t("default")} (${code})` : t("default");
  }, [t]);
}

/** Runs an async action and shows errors as a toast instead of an unhandled rejection. */
export function useSafe() {
  const dispatch = useAppDispatch();
  const message = useErrorMessage();
  return useCallback(
    <A extends unknown[]>(fn: (...args: A) => Promise<unknown>) =>
      async (...args: A) => {
        try {
          await fn(...args);
        } catch (e) {
          dispatch(pushToast({ message: message(e), severity: "error" }));
        }
      },
    [dispatch, message],
  );
}
