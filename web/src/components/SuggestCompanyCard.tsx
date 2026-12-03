"use client";
// Players can suggest company questions at any time (no credits) – card with summary and editor.
import { useState } from "react";
import { useTranslations } from "next-intl";
import { Button, Card, CardContent, Stack, Typography } from "@mui/material";
import BusinessRoundedIcon from "@mui/icons-material/BusinessRounded";
import { useMyCompanySuggestionsQuery } from "@/lib/manualApi";
import { useEligibilityQuery } from "@/lib/api";
import { CompanyQuestionEditor } from "@/components/admin/CompanyQuestions";

export default function SuggestCompanyCard({ compact }: { compact?: boolean }) {
  const t = useTranslations("company");
  const [open, setOpen] = useState(false);
  const { data } = useMyCompanySuggestionsQuery();
  // While the level gate requires own questions, suggestions don't count → don't offer them (no detour)
  const { data: el } = useEligibilityQuery();
  if (el?.gateLocked) return null;
  return (
    <Card variant="outlined" data-testid="suggest-company-card">
      <CardContent>
        <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5} sx={{ alignItems: { sm: "center" } }}>
          <BusinessRoundedIcon color="primary" sx={{ fontSize: 36, display: { xs: "none", sm: "block" } }} />
          <Stack sx={{ flex: 1, minWidth: 0 }} spacing={0.25}>
            <Typography sx={{ fontWeight: 700 }}>{t("suggestCardTitle")}</Typography>
            {!compact && <Typography variant="body2" color="text.secondary">{t("suggestCardText")}</Typography>}
            {data && data.submitted > 0 && (
              <Typography variant="body2" data-testid="suggest-summary">
                {t("suggestSummary", { submitted: data.submitted, accepted: data.accepted })}
                {data.points > 0 && <> {t("suggestSummaryPoints", { points: data.points })}</>}
              </Typography>
            )}
          </Stack>
          <Button variant="outlined" onClick={() => setOpen(true)} sx={{ flexShrink: 0 }} data-testid="suggest-company">
            {t("suggestButton")}
          </Button>
        </Stack>
      </CardContent>
      {open && <CompanyQuestionEditor q={null} mode="suggest" onClose={() => setOpen(false)} />}
    </Card>
  );
}
