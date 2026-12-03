"use client";
import { useEffect, useState } from "react";
import { useTranslations } from "next-intl";
import { Box, Chip, Stack, ToggleButton, ToggleButtonGroup, Typography } from "@mui/material";
import { keyframes } from "@mui/material/styles";
import AutoAwesomeRoundedIcon from "@mui/icons-material/AutoAwesomeRounded";
import SpellcheckRoundedIcon from "@mui/icons-material/SpellcheckRounded";
import HourglassBottomRoundedIcon from "@mui/icons-material/HourglassBottomRounded";
import { gradient } from "@/theme";

export interface TranslationState {
  status: "idle" | "loading" | "done" | "unavailable";
  detectedLang?: "de" | "en";
  translation?: string;
  /** AI-corrected version of the original (translation refers to it). */
  corrected?: string;
  /** corrected differs from the entered text → was applied automatically. */
  changed?: boolean;
}

const shimmer = keyframes`0%{background-position:-200% 0}100%{background-position:200% 0}`;
const pulse = keyframes`0%,100%{transform:scale(1);opacity:.8}50%{transform:scale(1.25);opacity:1}`;

/** AI translation preview with typewriter effect; language detected but switchable.
 *  quotaLimit set = daily AI limit reached (notice instead of preview). */
export default function LiveTranslation({ state, lang, onLangChange, quotaLimit, pool, monthly }: {
  state: TranslationState; lang: "de" | "en"; onLangChange: (l: "de" | "en") => void;
  quotaLimit?: number | null;
  /** Demo tenant: quotaLimit is the shared AI pool of all guests (no daily reset). */
  pool?: boolean;
  /** The team's monthly AI quota (plan) is used up – the question goes to manual review after saving. */
  monthly?: boolean;
}) {
  const t = useTranslations("create");
  const [typed, setTyped] = useState("");

  useEffect(() => {
    if (state.status !== "done" || !state.translation) return;
    const full = state.translation;
    let i = 0;
    setTyped("");
    const id = setInterval(() => {
      i += Math.max(1, Math.round(full.length / 60));
      setTyped(full.slice(0, i));
      if (i >= full.length) clearInterval(id);
    }, 18);
    return () => clearInterval(id);
  }, [state.status, state.translation]);

  const target = lang === "de" ? "en" : "de";
  // Quota exhausted: an existing preview stays visible, otherwise show a notice
  const quota = quotaLimit != null && state.status !== "done" && state.status !== "loading";
  const flag = (l: string) => (l === "de" ? "🇩🇪" : "🇬🇧");

  return (
    <Box sx={{ p: "2px", borderRadius: "14px", background: state.status === "unavailable" || quota ? "transparent" : gradient }} data-testid="live-translation">
      <Box sx={{ borderRadius: "12px", bgcolor: "background.paper", p: 1.5 }}>
        <Stack direction="row" spacing={1} sx={{ alignItems: "center", flexWrap: "wrap", rowGap: 1 }}>
          <AutoAwesomeRoundedIcon fontSize="small" color="secondary"
            sx={{ animation: state.status === "loading" ? `${pulse} 1s ease-in-out infinite` : undefined }} />
          <Typography variant="body2" sx={{ fontWeight: 700, flex: 1 }}>{t("aiTranslation")}</Typography>
          {state.detectedLang && state.status === "done" && (
            <Chip size="small" label={t("detected", { lang: t(`lang.${state.detectedLang}`) })} variant="outlined" />
          )}
          <ToggleButtonGroup exclusive size="small" value={lang} onChange={(_, v) => v && onLangChange(v)} aria-label={t("language")}>
            <ToggleButton value="de" sx={{ py: 0.25 }}>🇩🇪</ToggleButton>
            <ToggleButton value="en" sx={{ py: 0.25 }}>🇬🇧</ToggleButton>
          </ToggleButtonGroup>
        </Stack>
        <Box sx={{ mt: 1, minHeight: 24 }}>
          {quota && (
            <Stack direction="row" spacing={1} sx={{ alignItems: "flex-start" }} data-testid="ai-quota-hint">
              <HourglassBottomRoundedIcon fontSize="small" color="warning" sx={{ mt: "2px" }} />
              <Typography variant="body2" color="text.secondary">{monthly ? t("aiMonthlyHint") : pool ? t("aiPoolHint") : t("aiQuotaHint", { limit: quotaLimit })}</Typography>
            </Stack>
          )}
          {!quota && state.status === "idle" && <Typography variant="body2" color="text.secondary">{t("translateHint")}</Typography>}
          {state.status === "loading" && (
            <Box sx={{ height: 20, borderRadius: 1, background: "linear-gradient(90deg, transparent, rgba(155,135,255,.35), transparent)",
              backgroundSize: "200% 100%", animation: `${shimmer} 1.2s linear infinite` }} />
          )}
          {state.status === "done" && (
            <Typography data-testid="translation-text">
              <span style={{ marginRight: 6 }}>{flag(target)}</span>{typed}
              {typed.length < (state.translation?.length ?? 0) && <span style={{ opacity: .6 }}>▍</span>}
            </Typography>
          )}
          {state.status === "done" && state.changed && (
            <Stack direction="row" spacing={0.5} data-testid="auto-corrected" sx={{ mt: 0.75, alignItems: "center", color: "text.secondary" }}>
              <SpellcheckRoundedIcon sx={{ fontSize: 16 }} color="success" />
              <Typography variant="caption">{t("autoCorrected")}</Typography>
            </Stack>
          )}
          {!quota && state.status === "unavailable" && <Typography variant="body2" color="text.secondary">{t("translateLater")}</Typography>}
        </Box>
      </Box>
    </Box>
  );
}
