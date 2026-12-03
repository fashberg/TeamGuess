"use client";
// Moderation messages to the creator of a personal question: dialog for approve / reject / plain message with an
// optional (reject: recommended) text, and the thread with the creator's replies.
import { useEffect, useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, Button, Dialog, DialogActions, DialogContent, DialogTitle, Stack, TextField, Typography } from "@mui/material";
import { useAdminQuestionStatusMutation } from "@/lib/api";
import {
  QUESTION_MESSAGE_MAX, questionMessagesApi, useAdminQuestionMessagesQuery, useSendQuestionMessageMutation, type QuestionModAction,
} from "@/lib/questionMessagesApi";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { useSafe } from "@/lib/useSafe";
import type { Question } from "@/lib/types";
import ThreadMessage from "@/components/ReportThreadMessage";
import { useQuestionKindChip } from "@/components/QuestionMessagesCard";

/** What the moderation dialogs need of an own question or a company/family question suggestion. */
export type ModQuestion = Pick<Question, "id" | "textDe" | "textEn" | "thread"> & { creatorName?: string | null };

/** Thread with the creator or suggester (loaded when the list says there are messages, or `force`). */
export function QuestionThread({ tenant, q, force }: { tenant?: string; q: ModQuestion; force?: boolean }) {
  const t = useTranslations("questionModeration");
  const chip = useQuestionKindChip();
  const dispatch = useAppDispatch();
  const { data } = useAdminQuestionMessagesQuery({ tenant, id: q.id }, { skip: !force && !q.thread?.messages });
  // opening the thread marks the creator's replies read → refresh the list's unread markers / badges
  const unread = q.thread?.unreadFromPlayer ?? 0;
  useEffect(() => {
    if (data && unread > 0) dispatch(questionMessagesApi.util.invalidateTags(["AdminQuestions", "Overview"]));
  }, [data, unread, dispatch]);
  if (!data?.length) return null;
  return (
    <Stack spacing={0.75} sx={{ mt: 1.5 }} data-testid="question-thread">
      {data.map((m) => <ThreadMessage key={m.id} m={m} staffLabel={t("staff")} playerLabel={q.creatorName ?? t("creator")} chip={chip} />)}
    </Stack>
  );
}

/** Approve / reject / message dialog. Approve without text uses the plain status endpoint; reject always needs a
 *  reason (backend: 400 reason_required), which reaches the creator/suggester as a message. */
export function QuestionMessageDialog({ tenant, q, action, onClose }: {
  tenant?: string; q: ModQuestion; action: QuestionModAction; onClose: () => void;
}) {
  const t = useTranslations("questionModeration");
  const tc = useTranslations("common");
  const [text, setText] = useState("");
  const [send, sendState] = useSendQuestionMessageMutation();
  const [setStatus, statusState] = useAdminQuestionStatusMutation();
  const safe = useSafe();
  const dispatch = useAppDispatch();
  const body = text.trim();
  const busy = sendState.isLoading || statusState.isLoading;
  const submit = safe(async () => {
    if (body) await send({ tenant, id: q.id, body, action }).unwrap();
    else if (action !== "comment") await setStatus({ tenant, id: q.id, status: action === "approve" ? "active" : "rejected" }).unwrap();
    if (body) dispatch(pushToast({ message: t("sentToast"), severity: "success" }));
    onClose();
  });
  return (
    <Dialog open onClose={onClose} fullWidth maxWidth="sm">
      <DialogTitle>{t(`titles.${action}`)}</DialogTitle>
      <DialogContent>
        <Stack spacing={1.5} sx={{ pt: 0.5 }}>
          <Typography sx={{ fontWeight: 700, overflowWrap: "anywhere" }}>{q.textDe ?? q.textEn}</Typography>
          {action === "reject" && <Alert severity="info" sx={{ borderRadius: 1 }}>{t("rejectHint")}</Alert>}
          <TextField fullWidth multiline minRows={3} maxRows={10} autoFocus value={text} onChange={(e) => setText(e.target.value)}
            label={t(action === "comment" ? "messageTo" : action === "reject" ? "reasonLabel" : "messageToOptional")}
            required={action === "reject"}
            slotProps={{ htmlInput: { maxLength: QUESTION_MESSAGE_MAX, "data-testid": "question-mod-input" } }} />
          <QuestionThread tenant={tenant} q={q} />
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button color="inherit" onClick={onClose}>{tc("cancel")}</Button>
        <Button variant="contained" color={action === "approve" ? "success" : action === "reject" ? "error" : "primary"}
          disabled={busy || (action !== "approve" && !body)} onClick={submit} data-testid="question-mod-submit">
          {t(`submit.${action}`)}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
