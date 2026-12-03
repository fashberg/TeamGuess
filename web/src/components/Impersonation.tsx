"use client";
// Admin impersonation (backend api/impersonate.go; super admins and tenant admins): a green frame around the visible
// area (fixed overlay, so the layout keeps its size) and, in place of the admin entry in the app bar, the admin's own
// avatar – a click ends the impersonation and returns to the original session (incl. its elevation/visitor state).
import { useTranslations } from "next-intl";
import { Avatar, Box, IconButton, Tooltip } from "@mui/material";
import { useEndImpersonationMutation } from "@/lib/impersonationApi";
import type { Me } from "@/lib/types";

export const IMPERSONATION_COLOR = "#2e7d32";

export function ImpersonationFrame() {
  return (
    <Box aria-hidden data-testid="impersonation-frame" sx={{ position: "fixed", inset: 0, border: `2px solid ${IMPERSONATION_COLOR}`,
      pointerEvents: "none", zIndex: 2000 }} />
  );
}

export function EndImpersonationButton({ impersonation, userName }: { impersonation: NonNullable<Me["impersonation"]>; userName: string }) {
  const t = useTranslations("impersonation");
  const [end, state] = useEndImpersonationMutation();
  const stop = async () => {
    const r = await end().unwrap().catch(() => undefined);
    window.location.href = r?.url ?? "/";
  };
  return (
    <Tooltip title={t("end", { admin: impersonation.name, name: userName })}>
      <IconButton onClick={stop} disabled={state.isLoading} sx={{ p: 0.5 }} aria-label={t("end", { admin: impersonation.name, name: userName })}
        data-testid="end-impersonation">
        <Avatar src={impersonation.photo ? "/api/me/impersonator/photo" : undefined}
          sx={{ width: 30, height: 30, outline: `2px solid ${IMPERSONATION_COLOR}`, outlineOffset: 1 }}>{impersonation.name[0]}</Avatar>
      </IconButton>
    </Tooltip>
  );
}
