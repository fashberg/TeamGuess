"use client";
// Family tenants, my-questions page: the person's own family question suggestions with their status and an edit
// button (also for accepted ones – the edit is re-checked by the AI).
import { useState } from "react";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import { Box, Button, Card, CardContent, Chip, Stack, Typography } from "@mui/material";
import EditRoundedIcon from "@mui/icons-material/EditRounded";
import BusinessRoundedIcon from "@mui/icons-material/BusinessRounded";
import type { CompanyQuestion } from "@/lib/manualApi";
import { mediaUrl } from "@/lib/hooks";
import { useQuestionLocalized } from "@/lib/questionLang";
import { useReason } from "@/components/QuestionStatusChip";
import MatureBadge from "@/components/MatureBadge";
import { CompanyQuestionEditor } from "@/components/admin/CompanyQuestions";

export type SuggestionState = "open" | "review" | "accepted" | "rejected" | "deactivated" | "converted";

/** One state per suggestion, from the moderation state of the suggestion and the question's own status. */
export function suggestionState(q: CompanyQuestion): SuggestionState {
  if (q.status === "converted") return "converted";
  if (q.suggestionStatus === "rejected" || q.status === "rejected") return "rejected";
  if (q.status === "deactivated" || q.status === "deleted") return "deactivated";
  if (q.suggestionStatus === "accepted" || q.status === "active") return "accepted";
  if (q.status === "review" || q.status === "ai_error") return "review";
  return "open";
}

const COLOR: Record<SuggestionState, "default" | "info" | "warning" | "success" | "error"> = {
  open: "info", review: "warning", accepted: "success", rejected: "error", deactivated: "default", converted: "default",
};

export function SuggestionRow({ q, sx, id }: { q: CompanyQuestion; sx?: object; id?: string }) {
  const t = useTranslations("myQuestions");
  const locale = useLocale();
  const loc = useQuestionLocalized();
  const reason = useReason();
  const [editing, setEditing] = useState(false);
  const state = suggestionState(q);
  return (
    <Card id={id} data-testid="my-suggestion" data-state={state} sx={sx}>
      <CardContent>
        <Stack direction="row" spacing={1} sx={{ mb: 1, flexWrap: "wrap", rowGap: 1, alignItems: "center" }}>
          <Chip size="small" icon={<BusinessRoundedIcon />} label={t("groups.family")} color="primary" variant="outlined" />
          <Box sx={{ flex: 1 }} />
          <Chip size="small" label={t(`suggestionStatus.${state}`)} color={COLOR[state]} data-testid="suggestion-status" />
        </Stack>
        <Stack direction="row" spacing={2}>
          {q.image && <Box component="img" src={mediaUrl(q.image)} alt="" sx={{ width: 64, height: 64, borderRadius: 1, objectFit: "cover" }} />}
          <Typography sx={{ fontWeight: 700, flex: 1, overflowWrap: "anywhere" }}>{loc(q.textDe, q.textEn)}<MatureBadge mature={q.mature} /></Typography>
        </Stack>
        {q.statusReason && (state === "rejected" || state === "deactivated" || state === "review") && (
          <Typography variant="body2" color="warning.main" sx={{ mt: 1 }} data-testid="suggestion-reason">{reason(q.statusReason)}</Typography>
        )}
        <Stack direction="row" sx={{ alignItems: "center", mt: 1 }}>
          <Typography variant="caption" color="text.secondary" sx={{ flex: 1 }}>{new Date(q.createdAt).toLocaleDateString(locale)}</Typography>
          {state === "converted" ? (
            q.convertedTo && (
              <Button size="small" component={Link} href={`/my-questions?q=${encodeURIComponent(q.convertedTo)}`} data-testid="suggestion-converted-open">
                {t("convertedOpen")}
              </Button>
            )
          ) : (
            <Button size="small" startIcon={<EditRoundedIcon />} onClick={() => setEditing(true)} data-testid="edit-suggestion">{t("edit")}</Button>
          )}
        </Stack>
      </CardContent>
      {editing && <CompanyQuestionEditor key={q.id} q={q} mode="suggest" onClose={() => setEditing(false)} />}
    </Card>
  );
}
