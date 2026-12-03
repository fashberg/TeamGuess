"use client";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Chip, Typography } from "@mui/material";
import type { PlanDef, PlanId, PlanLimits, PlanUsage, Tenant } from "@/lib/types";

/** Usage keys shown per tenant (same order as in the plan table). */
const KEYS = ["players", "moderators", "admins", "objects", "aiMonthly"] as const;
type Key = (typeof KEYS)[number];

const used = (u: PlanUsage | undefined, k: Key) => (k === "aiMonthly" ? u?.aiMonth : u?.[k]) ?? 0;
const limitOf = (l: PlanLimits, k: Key): number | null => l[k];

export const planColor = (p?: PlanId) =>
  (p === "free" ? "default" : p === "basic" ? "info" : p === "pro" ? "secondary" : "success") as "default" | "info" | "secondary" | "success";

export function PlanChip({ plan, testId }: { plan?: PlanId; testId?: string }) {
  const t = useTranslations("admin.plan");
  if (!plan) return null;
  return <Chip size="small" label={t(`names.${plan}`)} color={planColor(plan)} variant="outlined" data-testid={testId} />;
}

/** First line of the tenant card: plan + every limit as used / max ("Players 4/5"); at/over limit in
 *  warning/error colour (downgrades can leave a tenant over limit). Questions per day is a per-person cap. */
export function PlanUsageGrid({ tenant }: { tenant: Tenant }) {
  const t = useTranslations("admin.plan");
  const locale = useLocale();
  const l = tenant.limits;
  if (!l) return null;
  const n = (v: number | null) => (v == null ? "∞" : v.toLocaleString(locale));
  const over = KEYS.some((k) => { const m = limitOf(l, k); return m != null && used(tenant.usage, k) > m; });
  const item = (key: string, label: string, value: string, color?: string) => (
    <Box key={key} component="span" data-testid={`plan-usage-${tenant.slug}-${key}`}
      sx={{ px: 1, py: 0.25, borderRadius: "6px", bgcolor: "action.hover", whiteSpace: "nowrap", fontSize: "0.8rem" }}>
      <Box component="span" sx={{ color: "text.secondary" }}>{label} </Box>
      <Box component="span" sx={{ fontWeight: 700, color, fontVariantNumeric: "tabular-nums" }}>{value}</Box>
    </Box>
  );
  return (
    <Box sx={{ mb: 1 }} data-testid={`plan-usage-${tenant.slug}`}>
      <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.75, alignItems: "center" }}>
        <PlanChip plan={tenant.plan} testId={`tenant-plan-${tenant.slug}`} />
        {KEYS.map((k) => {
          const m = limitOf(l, k), u = used(tenant.usage, k);
          const color = m != null && u > m ? "error.main" : m != null && u >= m ? "warning.main" : undefined;
          return item(k, t(`usage.${k}`), `${u.toLocaleString(locale)}/${n(m)}`, color);
        })}
        {item("questionsPerDay", t("usage.questionsPerDay"), n(l.questionsPerDay))}
        {item("sso", "SSO", l.sso ? "✓" : "–")}
      </Box>
      {over && <Typography variant="caption" color="error" component="div" sx={{ mt: 0.5 }}>{t("overLimit")}</Typography>}
      {!l.sso && tenant.settings.authMode !== "manual" && (
        <Alert severity="warning" sx={{ mt: 1 }} data-testid={`plan-sso-hint-${tenant.slug}`}>{t("ssoNotIncluded")}</Alert>
      )}
    </Box>
  );
}

/** Compact description of a plan's limits (plan select, read-only view for tenant admins). */
export function usePlanSummary() {
  const t = useTranslations("admin.plan");
  const locale = useLocale();
  return (l: PlanLimits) => {
    const n = (v: number | null) => (v == null ? "∞" : v.toLocaleString(locale));
    return t("summary", { players: n(l.players), moderators: n(l.moderators), admins: n(l.admins), objects: n(l.objects),
      ai: n(l.aiMonthly), questions: n(l.questionsPerDay), sso: l.sso ? t("ssoYes") : t("ssoNo") });
  };
}

export type { PlanDef };
