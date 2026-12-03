"use client";
// Family "about someone else" questions, seen by the subject: one card per open question at the top of the home page
// ("{name} asked a question about you") with accept/reject, plus the list rows on the my-questions page.
import { useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import {
  Box, Button, Card, CardContent, Chip, Dialog, DialogActions, DialogContent, DialogTitle, Stack, TextField, Typography,
} from "@mui/material";
import HowToRegRoundedIcon from "@mui/icons-material/HowToRegRounded";
import {
  ABOUT_ME_REASON_MAX, type QuestionAboutMe, type SubjectStatus, useDecideQuestionAboutMeMutation, useQuestionsAboutMeQuery,
} from "@/lib/aboutOtherApi";
import { mediaUrl, useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { useSafe } from "@/lib/useSafe";
import { useQuestionLocalized } from "@/lib/questionLang";
import PersonAvatar from "@/components/PersonAvatar";
import MatureBadge from "@/components/MatureBadge";

const STATUS_COLOR: Record<SubjectStatus, "warning" | "success" | "default"> = { open: "warning", accepted: "success", rejected: "default" };

/** Chip with the subject's decision (open / accepted / rejected). */
export function SubjectStatusChip({ status }: { status: SubjectStatus }) {
  const t = useTranslations("aboutMe.status");
  return <Chip size="small" label={t(status)} color={STATUS_COLOR[status] ?? "default"} variant={status === "open" ? "filled" : "outlined"}
    data-testid="about-me-status" data-status={status} />;
}

/** Accept / reject buttons (reject asks for an optional reason). */
export function AboutMeActions({ q, onDone }: { q: QuestionAboutMe; onDone?: () => void }) {
  const t = useTranslations("aboutMe");
  const tc = useTranslations("common");
  const [decide, state] = useDecideQuestionAboutMeMutation();
  const [rejecting, setRejecting] = useState(false);
  const [reason, setReason] = useState("");
  const safe = useSafe();
  const dispatch = useAppDispatch();
  const accept = safe(async () => {
    await decide({ id: q.id, action: "accept" }).unwrap();
    dispatch(pushToast({ message: t("accepted"), severity: "success" }));
    onDone?.();
  });
  const reject = safe(async () => {
    await decide({ id: q.id, action: "reject", reason: reason.trim() || undefined }).unwrap();
    setRejecting(false);
    dispatch(pushToast({ message: t("rejected"), severity: "info" }));
    onDone?.();
  });
  return (
    <>
      <Stack direction="row" spacing={1} useFlexGap sx={{ flexWrap: "wrap" }}>
        <Button variant="contained" disabled={state.isLoading} onClick={accept} data-testid="about-me-accept">{t("accept")}</Button>
        <Button variant="outlined" color="error" disabled={state.isLoading} onClick={() => setRejecting(true)} data-testid="about-me-reject">
          {t("reject")}
        </Button>
      </Stack>
      <Dialog open={rejecting} onClose={() => setRejecting(false)} fullWidth maxWidth="xs">
        <DialogTitle>{t("rejectTitle")}</DialogTitle>
        <DialogContent>
          <Typography sx={{ mb: 2 }}>{t("rejectText", { name: q.creator.name })}</Typography>
          <TextField size="small" fullWidth multiline minRows={2} maxRows={5} label={t("reasonLabel")} value={reason}
            onChange={(e) => setReason(e.target.value)}
            slotProps={{ htmlInput: { maxLength: ABOUT_ME_REASON_MAX, "data-testid": "about-me-reason" } }} />
        </DialogContent>
        <DialogActions>
          <Button color="inherit" onClick={() => setRejecting(false)}>{tc("cancel")}</Button>
          <Button variant="contained" color="error" disabled={state.isLoading} onClick={reject} data-testid="about-me-reject-confirm">
            {t("reject")}
          </Button>
        </DialogActions>
      </Dialog>
    </>
  );
}

/** Question text with image and "E" badge; a question about me with text answers also shows the answers. */
function QuestionBody({ q }: { q: QuestionAboutMe }) {
  const loc = useQuestionLocalized();
  const texts = q.target === "freetext" ? (q.options ?? []).filter((o) => o.kind === "text") : [];
  return (
    <>
      <Stack direction="row" spacing={2} sx={{ alignItems: "flex-start" }}>
        {q.image && <Box component="img" src={mediaUrl(q.image)} alt="" sx={{ width: 64, height: 64, borderRadius: 1, objectFit: "cover", flexShrink: 0 }} />}
        <Typography sx={{ fontWeight: 700, overflowWrap: "anywhere", flex: 1 }} data-testid="about-me-question">
          „{loc(q.textDe, q.textEn)}“<MatureBadge mature={q.mature} />
        </Typography>
      </Stack>
      {texts.length > 0 && (
        <Stack direction="row" useFlexGap spacing={1} sx={{ flexWrap: "wrap", mt: 1 }} data-testid="about-me-answers">
          {texts.map((o, i) => (
            <Chip key={i} size="small" variant={o.correct ? "filled" : "outlined"} color={o.correct ? "success" : "default"}
              label={`${o.correct ? "✓ " : ""}${loc(o.de ?? null, o.en ?? null)}`} data-testid={o.correct ? "about-me-answer-correct" : "about-me-answer"} />
          ))}
        </Stack>
      )}
    </>
  );
}

/** Row on the my-questions page ("About me" group). */
export function QuestionAboutMeRow({ q }: { q: QuestionAboutMe }) {
  const t = useTranslations("aboutMe");
  const locale = useLocale();
  return (
    <Card data-testid="about-me-row" data-question={q.id}>
      <CardContent>
        <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1 }}>
          <PersonAvatar name={q.creator.name} photo={q.creator.photo} size={28} />
          <Typography variant="body2" sx={{ flex: 1, minWidth: 0 }}>{t("askedBy", { name: q.creator.name })}</Typography>
          <SubjectStatusChip status={q.status} />
        </Stack>
        <QuestionBody q={q} />
        {q.status === "rejected" && q.reason && (
          <Typography variant="body2" color="text.secondary" sx={{ mt: 1 }}>{t("yourReason", { reason: q.reason })}</Typography>
        )}
        <Stack direction="row" sx={{ alignItems: "center", mt: 1.5, gap: 1, flexWrap: "wrap" }}>
          <Typography variant="caption" color="text.secondary" sx={{ flex: 1 }}>{new Date(q.createdAt).toLocaleDateString(locale)}</Typography>
          {q.status === "open" && <AboutMeActions q={q} />}
        </Stack>
      </CardContent>
    </Card>
  );
}

function AboutMeCard({ q, onDone }: { q: QuestionAboutMe; onDone: () => void }) {
  const t = useTranslations("aboutMe");
  return (
    <Card data-testid="about-me-card" data-question={q.id} sx={{ borderLeft: 4, borderColor: "secondary.main" }}>
      <CardContent>
        <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1 }}>
          <PersonAvatar name={q.creator.name} photo={q.creator.photo} size={32} />
          <Typography variant="h6" sx={{ flex: 1, minWidth: 0 }}>{t("title", { name: q.creator.name })}</Typography>
          <HowToRegRoundedIcon color="secondary" />
        </Stack>
        <QuestionBody q={q} />
        <Typography variant="body2" color="text.secondary" sx={{ mt: 1, mb: 1.5 }}>{t(q.target === "freetext" ? "hintText" : "hint")}</Typography>
        <AboutMeActions q={q} onDone={onDone} />
      </CardContent>
    </Card>
  );
}

/** Home page: renders nothing unless `count` (me.questionsAboutMe) is > 0. */
export default function QuestionsAboutMeCard({ count }: { count?: number }) {
  const { data } = useQuestionsAboutMeQuery(undefined, { skip: !count });
  const [done, setDone] = useState<Set<string>>(() => new Set());
  const open = (count ? data ?? [] : []).filter((q) => q.status === "open" && !done.has(q.id));
  if (!open.length) return null;
  return (
    <Stack spacing={2} data-testid="questions-about-me">
      {open.map((q) => <AboutMeCard key={q.id} q={q} onDone={() => setDone((s) => new Set(s).add(q.id))} />)}
    </Stack>
  );
}
