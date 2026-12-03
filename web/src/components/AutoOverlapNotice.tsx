"use client";
import { useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Alert, AlertTitle, Box, Button, CircularProgress, Stack, Tooltip, Typography } from "@mui/material";
import ExpandMoreRoundedIcon from "@mui/icons-material/ExpandMoreRounded";
import ExpandLessRoundedIcon from "@mui/icons-material/ExpandLessRounded";
import AutoAwesomeRoundedIcon from "@mui/icons-material/AutoAwesomeRounded";
import FactCheckRoundedIcon from "@mui/icons-material/FactCheckRounded";
import { useAdminQuestionOverlapCheckMutation, type AutoOverlap } from "@/lib/api";

// Notice of the question editor: the own question duplicates an automatic question type. Names the concrete
// automatic question (a real example), where its data comes from and suggests own questions on the same topic.
// hard = refused; otherwise a warning the creator may confirm (onConfirm).
export default function AutoOverlapNotice({ overlap, questionLang, onConfirm, onUseSuggestion, suggestion }: {
  overlap: AutoOverlap;
  questionLang: "de" | "en";
  suggestion?: boolean; // company/family question suggestion instead of an own question
  onConfirm?: () => void;
  onUseSuggestion?: (text: string) => void;
}) {
  const t = useTranslations("create.autoOverlap");
  const locale = useLocale();
  const example = locale === "en" ? overlap.exampleEn : overlap.exampleDe;
  const suggestions = questionLang === "en" ? overlap.suggestionsEn : overlap.suggestionsDe;
  return (
    <Alert severity={overlap.hard ? "error" : "warning"} icon={<AutoAwesomeRoundedIcon />} sx={{ borderRadius: 1 }}
      data-testid="auto-overlap" data-hard={overlap.hard ? "true" : "false"} data-template={overlap.template}>
      <AlertTitle>{t(overlap.hard ? "titleHard" : "titleSoft")}</AlertTitle>
      <Stack spacing={1}>
        <Typography variant="body2">{t(overlap.hard ? (suggestion ? "hardSuggestion" : "hard") : overlap.reason === "missing_data" ? "missingData" : "uncertain")}</Typography>
        {example && (
          <Typography variant="body2" sx={{ fontWeight: 600 }} data-testid="auto-overlap-example">
            {t(overlap.hard ? "exampleHard" : "exampleSoft", { example })}
          </Typography>
        )}
        <Typography variant="body2">
          {t(`source.${overlap.source}`)}
          {overlap.reason === "missing_data" && <> {t(`missingHint.${overlap.source}`)}</>}
        </Typography>
        {suggestions.length > 0 && (
          <Box>
            <Typography variant="body2" sx={{ mb: 0.5 }}>{t("suggestTitle")}</Typography>
            <Stack spacing={0.75}>
              {suggestions.map((s) => (
                <Stack key={s} direction="row" spacing={1} data-testid="auto-overlap-suggestion"
                  sx={{ alignItems: "center", p: 1, borderRadius: 1, border: 1, borderColor: "divider", bgcolor: "background.paper" }}>
                  <Typography variant="body2" sx={{ flex: 1, minWidth: 0, overflowWrap: "anywhere" }}>{s}</Typography>
                  {onUseSuggestion && (
                    <Button size="small" onClick={() => onUseSuggestion(s)} sx={{ flexShrink: 0 }}>{t("useSuggestion")}</Button>
                  )}
                </Stack>
              ))}
            </Stack>
          </Box>
        )}
        {!overlap.hard && onConfirm && (
          <Box>
            <Button size="small" variant="outlined" color="warning" onClick={onConfirm} data-testid="auto-overlap-confirm">{t("confirm")}</Button>
          </Box>
        )}
      </Stack>
    </Alert>
  );
}

/** Moderation lists: the question / suggestion repeats an automatic question type (with the real example). With a
 *  question id, soft warnings get a "check" button: is the asked information really recorded (overlap-check)? */
export function AutoOverlapAdminBox({ overlap, tenant, questionId }: { overlap: AutoOverlap; tenant?: string; questionId?: string }) {
  const t = useTranslations("questionModeration.autoOverlap");
  const locale = useLocale();
  const [check, { data, isLoading, isError, reset }] = useAdminQuestionOverlapCheckMutation();
  const where = t(`where.${overlap.source}`);
  const facts = data ? (locale === "en" ? data.factsEn : data.facts) : [];
  const [showFacts, setShowFacts] = useState(false); // the recorded data can be long → collapsed
  return (
    <Alert severity="warning" icon={<AutoAwesomeRoundedIcon />} sx={{ borderRadius: 1, mt: 1, "& .MuiAlert-message": { flex: 1, minWidth: 0 } }}
      data-testid="admin-auto-overlap" data-hard={overlap.hard ? "true" : "false"}>
      <AlertTitle sx={{ mb: 0 }}>{t(overlap.hard ? "titleHard" : "titleSoft")}</AlertTitle>
      <Typography variant="body2">
        {t("text", { example: locale === "en" ? overlap.exampleEn : overlap.exampleDe, source: t(`source.${overlap.source}`) })}
      </Typography>
      {questionId && !overlap.hard && !data && (
        <Box sx={{ mt: 1 }}>
          <Tooltip title={t("checkHint")}>
            <span>
              <Button size="small" variant="outlined" color="warning" disabled={isLoading} data-testid="admin-auto-overlap-check"
                startIcon={isLoading ? <CircularProgress size={14} color="inherit" /> : <FactCheckRoundedIcon />}
                onClick={() => { reset(); check({ tenant, id: questionId }); }}>
                {t("check")}
              </Button>
            </span>
          </Tooltip>
          {isError && <Typography variant="body2" color="error" sx={{ mt: 0.5 }}>{t("checkFailed")}</Typography>}
        </Box>
      )}
      {data && (
        <Alert severity={data.verdict === "duplicate" ? "error" : data.verdict === "not_recorded" ? "success" : data.verdict === "partly" ? "warning" : "info"}
          variant="outlined" sx={{ borderRadius: 1, mt: 1, bgcolor: "background.paper", "& .MuiAlert-message": { flex: 1, minWidth: 0 } }}
          data-testid="admin-auto-overlap-result" data-verdict={data.verdict}>
          <AlertTitle sx={{ mb: 0.5 }}>{t(`verdict.${data.verdict}`, { where })}</AlertTitle>
          {(locale === "en" ? data.explanationEn : data.explanationDe) && (
            <Typography variant="body2" sx={{ overflowWrap: "anywhere" }}>{locale === "en" ? data.explanationEn : data.explanationDe}</Typography>
          )}
          {facts.length === 0 ? <Typography variant="body2" sx={{ mt: 1, fontWeight: 600 }}>{t("noFacts")}</Typography> : (
            <Button size="small" sx={{ mt: 0.5, ml: -0.5, px: 0.5 }} onClick={() => setShowFacts((v) => !v)} data-testid="admin-auto-overlap-facts"
              endIcon={showFacts ? <ExpandLessRoundedIcon /> : <ExpandMoreRoundedIcon />}>{t("factsToggle", { count: facts.length })}</Button>
          )}
          {facts.length > 0 && showFacts && (
            <Box component="ul" sx={{ m: 0, pl: 2.5 }}>
              {facts.map((f, i) => <Typography key={i} component="li" variant="body2" sx={{ overflowWrap: "anywhere" }}>{f}</Typography>)}
            </Box>
          )}
          <Typography variant="caption" color="text.secondary" component="div" sx={{ mt: 0.5 }}>
            {data.aiUsed ? t("aiUsed") : data.aiNote ? t(`aiNote.${data.aiNote}`) : null}
          </Typography>
        </Alert>
      )}
    </Alert>
  );
}
