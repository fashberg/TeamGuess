"use client";
// One message of a staff ↔ player conversation (question reports, question moderation) – shared by the admin
// pages and the player's message cards on the home page.
import { useLocale, useTranslations } from "next-intl";
import { Box, Chip, Stack, Typography } from "@mui/material";

export interface ThreadMsg {
  id: string; authorRole: string; authorName?: string | null; body: string; kind: string; createdAt: string;
}
export type ThreadChip = { label: string; color: "success" | "warning" | "error" | "info" | "default" } | null;

const OUTCOME_COLOR: Record<string, "success" | "warning"> = { resolved: "success", still_broken: "warning", reward: "success" };

/** Default chip: report outcomes (resolved / still_broken). */
function useReportChip() {
  const t = useTranslations("reports.thread");
  return (m: ThreadMsg): ThreadChip => (OUTCOME_COLOR[m.kind] ? { label: t(`outcomes.${m.kind}`), color: OUTCOME_COLOR[m.kind] } : null);
}

/** One message (staff = shaded box; other side = outlined), optionally with a chip for its kind. A "reward" system
 * message (points credited for a justified report) is highlighted; `body` replaces its stored text (localized). */
export default function ThreadMessage({ m, staffLabel, playerLabel, chip, body }: {
  m: ThreadMsg; staffLabel: string; playerLabel: string; chip?: (m: ThreadMsg) => ThreadChip; body?: string;
}) {
  const reportChip = useReportChip();
  const tThread = useTranslations("reports.thread");
  const locale = useLocale();
  const staff = m.authorRole === "staff";
  const reward = m.kind === "reward";
  const c = (chip ?? reportChip)(m);
  const author = m.authorName || (reward ? tThread("system") : staff ? staffLabel : playerLabel);
  const text = body ?? m.body;
  return (
    <Box data-testid="report-thread-message" data-role={m.authorRole} data-kind={m.kind}
      sx={{ p: 1, borderRadius: 1, bgcolor: reward ? "transparent" : staff ? "action.hover" : "transparent",
        border: staff && !reward ? 0 : 1, borderColor: reward ? "success.main" : "divider" }}>
      <Stack direction="row" spacing={1} useFlexGap sx={{ alignItems: "center", flexWrap: "wrap", rowGap: 0.5 }}>
        <Typography variant="caption" sx={{ fontWeight: 700 }}>{author}</Typography>
        <Typography variant="caption" color="text.secondary">
          {new Date(m.createdAt).toLocaleString(locale, { dateStyle: "short", timeStyle: "short" })}
        </Typography>
        {c && <Chip size="small" color={c.color} label={c.label} data-testid={`report-outcome-${m.kind}`} />}
      </Stack>
      {text && <Typography variant="body2" sx={{ mt: 0.5, whiteSpace: "pre-line", overflowWrap: "anywhere", fontWeight: reward ? 600 : undefined }}>{text}</Typography>}
    </Box>
  );
}
