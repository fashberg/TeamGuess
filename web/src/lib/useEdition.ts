"use client";
// Tenant edition for wording and screens: from /me when logged in, otherwise from the host info (login screens).
// Missing everywhere (older backend) = company, so the UI stays unchanged.
import { useAuthConfigQuery, useMeQuery } from "./api";
import type { Edition } from "./types";

export function useEdition(opts?: { skipMe?: boolean }): Edition {
  const { data: me } = useMeQuery(undefined, { skip: opts?.skipMe });
  const { data: cfg } = useAuthConfigQuery(undefined, { skip: !!me });
  return me?.tenant.edition ?? cfg?.host?.tenant?.edition ?? cfg?.host?.edition ?? "company";
}

export const useIsFamily = (opts?: { skipMe?: boolean }) => useEdition(opts) === "family";
