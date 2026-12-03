"use client";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Button, Card, CardContent, Chip, LinearProgress, Skeleton, Stack, Typography } from "@mui/material";
import PersonPinRoundedIcon from "@mui/icons-material/PersonPinRounded";
import { useDeleteQuestionMutation, useEligibilityQuery, useMeQuery, useMyQuestionsQuery } from "@/lib/api";
import NotReleasedNotice, { isEmployee } from "@/components/NotReleasedNotice";
import { Suspense, useEffect, useState } from "react";
import { useSearchParams } from "next/navigation";
import EditRoundedIcon from "@mui/icons-material/EditRounded";
import DeleteOutlineRoundedIcon from "@mui/icons-material/DeleteOutlineRounded";
import { Dialog, DialogActions, DialogContent, DialogTitle } from "@mui/material";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { useSafe } from "@/lib/useSafe";
import type { Question } from "@/lib/types";
import { mediaUrl } from "@/lib/hooks";
import { useQuestionLocalized } from "@/lib/questionLang";
import QuestionStatusChip, { useReason } from "@/components/QuestionStatusChip";
import SuggestCompanyCard from "@/components/SuggestCompanyCard";
import MatureBadge from "@/components/MatureBadge";
import { useIsFamily } from "@/lib/useEdition";
import { useQuestionsAboutMeQuery } from "@/lib/aboutOtherApi";
import { QuestionAboutMeRow } from "@/components/QuestionsAboutMe";
import { SuggestionRow } from "@/components/MySuggestions";
import { useMyCompanySuggestionsQuery } from "@/lib/manualApi";

/** Family filter groups: own personal / about someone else / general questions, own family question suggestions and
 *  questions others asked about me ("all" = everything of my own, i.e. without "about me"). */
type Group = "all" | "personal" | "other" | "general" | "family" | "aboutMe";
const GROUPS: Group[] = ["all", "personal", "other", "general", "family", "aboutMe"];
const groupOf = (q: Question): Group => (q.category === "other" ? "other" : q.category === "general" ? "general" : "personal");

export default function MyQuestionsPage() {
  return <Suspense><MyQuestionsInner /></Suspense>;
}

function MyQuestionsInner() {
  const t = useTranslations("myQuestions");
  const tn = useTranslations("nav");
  const locale = useLocale();
  const loc = useQuestionLocalized(); // question texts: tenant question language if it has only one
  const reason = useReason();
  const { data, isLoading } = useMyQuestionsQuery();
  const { data: el } = useEligibilityQuery();
  const { data: me } = useMeQuery();
  const employee = isEmployee(me);
  const family = useIsFamily();
  const { data: aboutMe } = useQuestionsAboutMeQuery(undefined, { skip: !family || !me });
  const { data: sugg } = useMyCompanySuggestionsQuery(undefined, { skip: !family || !me });
  const suggestions = sugg?.questions ?? [];
  const [group, setGroup] = useState<Group>("all");
  // ?q=<id> (e.g. from the "question played" toast): switch to its group, scroll it into view, highlight briefly
  const focusId = useSearchParams().get("q");
  const [highlight, setHighlight] = useState<string | null>(null);
  const [focused, setFocused] = useState<string | null>(null);
  useEffect(() => {
    if (!focusId || focused === focusId || !data) return;
    const q = data.questions.find((x) => x.id === focusId);
    const inSuggestions = !q && suggestions.some((x) => x.id === focusId);
    const inAboutMe = !q && !inSuggestions && aboutMe?.some((x) => x.id === focusId);
    if (!q && !inSuggestions && !inAboutMe) return;
    setFocused(focusId);
    setGroup((g) => (g === "all" && !inAboutMe ? g : inAboutMe ? "aboutMe" : inSuggestions ? "family" : groupOf(q!)));
    setHighlight(focusId);
    const raf = requestAnimationFrame(() => document.getElementById(`q-${focusId}`)?.scrollIntoView({ behavior: "smooth", block: "center" }));
    const timer = setTimeout(() => setHighlight(null), 2200);
    return () => { cancelAnimationFrame(raf); clearTimeout(timer); };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusId, focused, data, aboutMe, sugg]);
  const highlightSx = (id: string) => ({
    outline: "2px solid", outlineOffset: 2, borderRadius: 1,
    outlineColor: highlight === id ? "primary.main" : "transparent", transition: "outline-color 0.8s ease",
  });
  const counts: Record<Group, number> = {
    all: (data?.questions.length ?? 0) + suggestions.length,
    personal: data?.questions.filter((q) => groupOf(q) === "personal").length ?? 0,
    other: data?.questions.filter((q) => groupOf(q) === "other").length ?? 0,
    general: data?.questions.filter((q) => groupOf(q) === "general").length ?? 0,
    family: suggestions.length,
    aboutMe: aboutMe?.length ?? 0,
  };
  const openAboutMe = aboutMe?.filter((q) => q.status === "open").length ?? 0;
  const shown = (data?.questions ?? []).filter((q) => group === "all" || groupOf(q) === group);
  const shownSuggestions = group === "all" || group === "family" ? suggestions : [];
  const tc = useTranslations("create");
  const tcom = useTranslations("common");
  const dispatch = useAppDispatch();
  const [toDelete, setToDelete] = useState<Question | null>(null);
  const [del, delState] = useDeleteQuestionMutation();
  const safe = useSafe();
  const confirmDelete = safe(async () => {
    if (!toDelete) return;
    const r = await del(toDelete.id).unwrap();
    setToDelete(null);
    dispatch(pushToast({ message: r.creditRefunded ? t("deletedRefund") : t("deleted"), severity: "success" }));
  });

  return (
    <Stack spacing={2}>
      <Stack direction="row" sx={{ justifyContent: "space-between", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
        <Typography variant="h4">{t("title")}</Typography>
        <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
          {el && <Chip label={tc("credits", { count: el.credits })} color={el.credits > 0 ? "secondary" : "default"} data-testid="question-credits" />}
          {!employee && <Button component={Link} href="/create" variant="contained" size="small" data-testid="new-question">+ {t("newQuestion")}</Button>}
        </Stack>
      </Stack>
      {me && employee && <NotReleasedNotice me={me} />}
      {me && !employee && !me.user.userOptOut && <SuggestCompanyCard />}
      {el && !el.canCreate && el.reason === "questions_pending" && (
        <Alert severity="info">{tc("motivateTitle")} {tc("motivateText")}</Alert>
      )}
      {family && (
        <Stack direction="row" spacing={1} useFlexGap sx={{ flexWrap: "wrap" }} data-testid="question-groups">
          {GROUPS.map((g) => (
            <Chip key={g} clickable color={group === g ? "primary" : "default"} variant={group === g ? "filled" : "outlined"}
              label={`${t(`groups.${g}`)} (${counts[g]})${g === "aboutMe" && openAboutMe ? " •" : ""}`}
              onClick={() => setGroup(g)} data-testid={`group-${g}`} />
          ))}
        </Stack>
      )}
      {isLoading && <Skeleton variant="rounded" height={160} />}
      {group === "aboutMe" && (aboutMe?.length ? aboutMe.map((q) => (
        <Box key={q.id} id={`q-${q.id}`} sx={highlightSx(q.id)}><QuestionAboutMeRow q={q} /></Box>
      )) : (
        <Card><CardContent><Typography color="text.secondary">{t("aboutMeEmpty")}</Typography></CardContent></Card>
      ))}
      {group !== "aboutMe" && group !== "all" && !isLoading && counts[group] === 0 && (
        <Card><CardContent><Typography color="text.secondary">{t("groupEmpty")}</Typography></CardContent></Card>
      )}
      {group === "all" && data?.questions.length === 0 && (
        <Card><CardContent>
          <Typography color="text.secondary">{t("empty")}</Typography>
          {!employee && el?.canCreate && (
            <Button component={Link} href="/create" variant="contained" sx={{ mt: 1.5 }} data-testid="first-question">{t("emptyCta")}</Button>
          )}
        </CardContent></Card>
      )}
      {group !== "aboutMe" && shown.map((q) => {
        const rate = Math.round(q.accuracy * 100);
        const skip = Math.round(q.skipRate * 100);
        return (
          <Card key={q.id} id={`q-${q.id}`} data-testid="my-question" sx={highlightSx(q.id)}>
            <CardContent>
              <Stack direction="row" spacing={1} sx={{ mb: 1, flexWrap: "wrap", rowGap: 1 }}>
                <Chip size="small" icon={<PersonPinRoundedIcon />} label={t("personalized")} color="primary" variant="outlined" />
                <Chip size="small" variant="outlined" data-testid="question-category"
                  label={q.category === "other" ? t("aboutOther", { name: q.subject?.name ?? "?" }) : q.category === "personal" ? t("personal") : t("general")} />
                {q.category === "other" && q.subjectStatus && q.subjectStatus !== "open" && (
                  <Chip size="small" variant="outlined" color={q.subjectStatus === "accepted" ? "success" : "default"}
                    label={t(`subjectStatus.${q.subjectStatus}`, { name: q.subject?.name ?? "?" })} data-testid="subject-status" />
                )}
                <Box sx={{ flex: 1 }} />
                <QuestionStatusChip status={q.status} />
              </Stack>
              <Stack direction="row" spacing={2}>
                {q.image && <Box component="img" src={mediaUrl(q.image)} alt="" sx={{ width: 64, height: 64, borderRadius: 2, objectFit: "cover" }} />}
                <Typography sx={{ fontWeight: 700, flex: 1 }}>{loc(q.textDe, q.textEn)}<MatureBadge mature={q.mature} /></Typography>
              </Stack>
              <Typography variant="body2" color="text.secondary" sx={{ mt: 1.5 }} data-testid="question-stats">
                {t("played", { count: q.plays })} · {t("rate", { value: rate })} · {t("skipRate", { value: skip })}
              </Typography>
              {q.status === "active" && q.plays < 10 && (
                <LinearProgress variant="determinate" value={q.plays * 10} sx={{ mt: 1, height: 6, borderRadius: 3 }} />
              )}
              {q.statusReason && <Typography variant="body2" color="warning.main" sx={{ mt: 1 }}>{reason(q.statusReason)}</Typography>}
              <Stack direction="row" sx={{ alignItems: "center", mt: 1 }}>
                <Typography variant="caption" color="text.secondary" sx={{ flex: 1 }}>
                  {new Date(q.createdAt).toLocaleDateString(locale)}
                </Typography>
                <Button size="small" startIcon={<EditRoundedIcon />} component={Link} href={`/create?edit=${q.id}`} data-testid="edit-question">{t("edit")}</Button>
                <Button size="small" color="error" startIcon={<DeleteOutlineRoundedIcon />} onClick={() => setToDelete(q)} data-testid="delete-question">{t("delete")}</Button>
              </Stack>
            </CardContent>
          </Card>
        );
      })}
      {shownSuggestions.map((q) => <SuggestionRow key={q.id} id={`q-${q.id}`} q={q} sx={highlightSx(q.id)} />)}
      <Dialog open={!!toDelete} onClose={() => setToDelete(null)}>
        <DialogTitle>{t("deleteTitle")}</DialogTitle>
        <DialogContent>
          <Typography sx={{ fontWeight: 700, mb: 1 }}>{toDelete && loc(toDelete.textDe, toDelete.textEn)}</Typography>
          <Typography color="text.secondary">
            {toDelete && toDelete.plays === 0 && toDelete.skips === 0 && toDelete.status !== "rejected" ? t("deleteRefundHint") : t("deleteHint")}
          </Typography>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setToDelete(null)}>{tcom("cancel")}</Button>
          <Button color="error" variant="contained" onClick={confirmDelete} disabled={delState.isLoading} data-testid="confirm-delete">{t("delete")}</Button>
        </DialogActions>
      </Dialog>
    </Stack>
  );
}
