"use client";
// Moderation messages on the creator's own questions: one card per question at the very top of the home page
// (next to the report message cards, same look). The creator edits the question, deactivates it, writes back or
// marks the messages read.
import Link from "next/link";
import { useState } from "react";
import { useTranslations } from "next-intl";
import {
  Button, Card, CardContent, Dialog, DialogActions, DialogContent, DialogTitle, IconButton, Stack, TextField, Tooltip, Typography,
} from "@mui/material";
import MarkChatUnreadRoundedIcon from "@mui/icons-material/MarkChatUnreadRounded";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import EditRoundedIcon from "@mui/icons-material/EditRounded";
import {
  QUESTION_MESSAGE_MAX, useMyQuestionMessagesQuery, useReadQuestionMessagesMutation, useReplyQuestionMessageMutation,
  type CreatorQuestionThread,
} from "@/lib/questionMessagesApi";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { useSafe } from "@/lib/useSafe";
import QuestionStatusChip from "@/components/QuestionStatusChip";
import ThreadMessage, { type ThreadChip, type ThreadMsg } from "@/components/ReportThreadMessage";

const KIND_COLOR: Record<string, NonNullable<ThreadChip>["color"]> = { approved: "success", rejected: "error", deactivated: "default", edited: "info", subject_rejected: "warning" };

/** Chip for moderation message kinds (approved/rejected/deactivated/edited); plain messages get none. */
export function useQuestionKindChip() {
  const t = useTranslations("questionModeration.kinds");
  return (m: ThreadMsg): ThreadChip => (KIND_COLOR[m.kind] && t.has(m.kind) ? { label: t(m.kind), color: KIND_COLOR[m.kind] } : null);
}

function ThreadCard({ th, onDone }: { th: CreatorQuestionThread; onDone: () => void }) {
  const t = useTranslations("questionMessages");
  const tc = useTranslations("common");
  const chip = useQuestionKindChip();
  const [text, setText] = useState("");
  const [confirm, setConfirm] = useState(false);
  const [reply, replyState] = useReplyQuestionMessageMutation();
  const [markRead, readState] = useReadQuestionMessagesMutation();
  const safe = useSafe();
  const dispatch = useAppDispatch();
  const busy = replyState.isLoading || readState.isLoading;
  const body = text.trim();
  const send = safe(async () => {
    await reply({ id: th.questionId, body }).unwrap();
    dispatch(pushToast({ message: t("sent"), severity: "success" }));
    onDone();
  });
  const deactivate = safe(async () => {
    await reply({ id: th.questionId, action: "deactivate", ...(body ? { body } : {}) }).unwrap();
    setConfirm(false);
    dispatch(pushToast({ message: t("deactivated"), severity: "success" }));
    onDone();
  });
  const dismiss = safe(async () => {
    await markRead(th.questionId).unwrap();
    onDone();
  });
  // else 409 not_deactivatable; suggestions belong to the tenant – the suggester can't edit or deactivate them
  const canDeactivate = !th.suggestion && th.question.status !== "deactivated" && th.question.status !== "rejected";
  return (
    <Card data-testid="question-message-card" data-question={th.questionId} sx={{ borderLeft: 4, borderColor: "info.main" }}>
      <CardContent>
        <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1 }}>
          <MarkChatUnreadRoundedIcon color="info" />
          <Typography variant="h6" sx={{ flex: 1 }}>{t(th.suggestion ? "titleSuggestion" : "title")}</Typography>
          <Tooltip title={t("dismiss")}>
            <span>
              <IconButton size="small" aria-label={t("dismiss")} onClick={dismiss} disabled={busy} data-testid="question-message-dismiss">
                <CloseRoundedIcon fontSize="small" />
              </IconButton>
            </span>
          </Tooltip>
        </Stack>
        <Stack direction="row" spacing={1} sx={{ alignItems: "flex-start" }}>
          <Typography sx={{ fontWeight: 700, overflowWrap: "anywhere", flex: 1 }} data-testid="question-message-question">{th.question.text}</Typography>
          <QuestionStatusChip status={th.question.status} />
        </Stack>
        <Stack spacing={0.75} sx={{ mt: 1.5 }} data-testid="question-message-thread">
          {th.messages.map((m) => <ThreadMessage key={m.id} m={m} staffLabel={t("staff")} playerLabel={t("you")} chip={chip} />)}
        </Stack>
        <TextField size="small" fullWidth multiline minRows={2} maxRows={6} label={t("input")} value={text} sx={{ mt: 1.5 }}
          onChange={(e) => setText(e.target.value)}
          slotProps={{ htmlInput: { maxLength: QUESTION_MESSAGE_MAX, "data-testid": "question-message-input" } }} />
        <Stack direction={{ xs: "column", sm: "row" }} spacing={1} useFlexGap sx={{ mt: 1, flexWrap: "wrap" }}>
          <Button variant="contained" disabled={busy || !body} onClick={send} data-testid="question-message-send">{t("send")}</Button>
          {!th.suggestion && (
            <Button variant="outlined" startIcon={<EditRoundedIcon />} component={Link} href={`/create?edit=${th.questionId}`}
              data-testid="question-message-edit">
              {t("edit")}
            </Button>
          )}
          {canDeactivate && (
            <Button variant="outlined" color="warning" disabled={busy} onClick={() => setConfirm(true)} data-testid="question-message-deactivate">
              {t("deactivate")}
            </Button>
          )}
        </Stack>
      </CardContent>
      <Dialog open={confirm} onClose={() => setConfirm(false)} fullWidth maxWidth="xs">
        <DialogTitle>{t("deactivateTitle")}</DialogTitle>
        <DialogContent><Typography>{t("deactivateText")}</Typography></DialogContent>
        <DialogActions>
          <Button color="inherit" onClick={() => setConfirm(false)}>{tc("cancel")}</Button>
          <Button variant="contained" color="warning" disabled={busy} onClick={deactivate} data-testid="question-message-deactivate-confirm">
            {t("deactivate")}
          </Button>
        </DialogActions>
      </Dialog>
    </Card>
  );
}

/** Renders nothing unless `count` (me.questionMessages) is > 0. */
export default function QuestionMessagesCard({ count }: { count?: number }) {
  const { data } = useMyQuestionMessagesQuery(undefined, { skip: !count });
  const [done, setDone] = useState<Set<string>>(() => new Set());
  const threads = (count ? data ?? [] : []).filter((th) => !done.has(th.questionId));
  if (!threads.length) return null;
  return (
    <Stack spacing={2} data-testid="question-messages">
      {threads.map((th) => (
        <ThreadCard key={th.questionId} th={th} onDone={() => setDone((s) => new Set(s).add(th.questionId))} />
      ))}
    </Stack>
  );
}
