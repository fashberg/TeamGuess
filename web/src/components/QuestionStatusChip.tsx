"use client";
import { Chip } from "@mui/material";
import { useTranslations } from "next-intl";
import type { QuestionStatus } from "@/lib/types";

const colors: Record<QuestionStatus, "default" | "success" | "warning" | "error" | "info"> = {
  pending: "info", review: "warning", active: "success", rejected: "error", deactivated: "default", converted: "default", deleted: "error",
};

export default function QuestionStatusChip({ status }: { status: QuestionStatus }) {
  const t = useTranslations("myQuestions.status");
  return <Chip size="small" color={colors[status]} label={t(status)} />;
}

/** Translates a status reason (code) or shows the AI's free text. */
export function useReason() {
  const t = useTranslations("myQuestions.reasons");
  return (r?: string | null) => (r ? (t.has(r) ? t(r) : r) : "");
}
