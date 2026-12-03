"use client";
// Staff answers to the player's own question reports: one card per thread at the very top of the home page
// (shown while /me reports unread messages). The player replies with an outcome ("resolved" / "still broken",
// optional text) or marks the thread read with ×. A justified report ends with a "reward" system message (points
// credited); if that is the latest message, the card only offers an acknowledgement (marks the thread read).
import { useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Button, Card, CardContent, IconButton, Stack, TextField, Tooltip, Typography } from "@mui/material";
import MarkChatUnreadRoundedIcon from "@mui/icons-material/MarkChatUnreadRounded";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import {
  REPORT_MESSAGE_MAX, useMyReportMessagesQuery, useReadReportMessagesMutation, useReplyReportMessageMutation,
  type PlayerReportThread,
} from "@/lib/reportsApi";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { useSafe } from "@/lib/useSafe";
import ThreadMessage from "@/components/ReportThreadMessage";

function ThreadCard({ th, onDone }: { th: PlayerReportThread; onDone: () => void }) {
  const t = useTranslations("reportMessages");
  const tReasons = useTranslations("report.reasons");
  const locale = useLocale();
  const [text, setText] = useState("");
  const [reply, replyState] = useReplyReportMessageMutation();
  const [markRead, readState] = useReadReportMessagesMutation();
  const safe = useSafe();
  const dispatch = useAppDispatch();
  const busy = replyState.isLoading || readState.isLoading;
  const answer = (outcome: "resolved" | "still_broken") => safe(async () => {
    const body = text.trim();
    await reply({ reportId: th.reportId, outcome, ...(body ? { body } : {}) }).unwrap();
    dispatch(pushToast({ message: t("thanks"), severity: "success" }));
    onDone();
  });
  const dismiss = safe(async () => {
    await markRead(th.reportId).unwrap();
    onDone();
  });
  const reason = tReasons.has(th.reason) ? tReasons(th.reason) : th.reason;
  const rw = th.reward;
  const rewardText = rw ? (rw.refund > 0 ? t("reward", { points: rw.points, refund: rw.refund, finder: rw.finder }) : t("rewardFinderOnly", { finder: rw.finder })) : undefined;
  const rewardLast = th.messages[th.messages.length - 1]?.kind === "reward";
  return (
    <Card data-testid="report-message-card" data-report={th.reportId} sx={{ borderLeft: 4, borderColor: rewardLast ? "success.main" : "info.main" }}>
      <CardContent>
        <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1 }}>
          <MarkChatUnreadRoundedIcon color="info" />
          <Typography variant="h6" sx={{ flex: 1 }}>{t("title")}</Typography>
          <Tooltip title={t("dismiss")}>
            <span>
              <IconButton size="small" aria-label={t("dismiss")} onClick={dismiss} disabled={busy} data-testid="report-message-dismiss">
                <CloseRoundedIcon fontSize="small" />
              </IconButton>
            </span>
          </Tooltip>
        </Stack>
        <Typography sx={{ fontWeight: 700, overflowWrap: "anywhere" }} data-testid="report-message-question">{th.question.text}</Typography>
        <Typography variant="caption" color="text.secondary" component="div">
          {t("reported", { date: new Date(th.reportedAt).toLocaleDateString(locale, { dateStyle: "medium" }), reason })}
        </Typography>
        {th.comment && (
          <Typography variant="body2" color="text.secondary"
            sx={{ mt: 0.5, whiteSpace: "pre-line", overflowWrap: "anywhere", pl: 1.25, borderLeft: 3, borderColor: "divider" }}>
            {th.comment}
          </Typography>
        )}
        <Stack spacing={0.75} sx={{ mt: 1.5 }} data-testid="report-message-thread">
          {th.messages.map((m) => (
            <ThreadMessage key={m.id} m={m} staffLabel={t("staff")} playerLabel={t("you")} body={m.kind === "reward" ? rewardText : undefined} />
          ))}
        </Stack>
        {rewardLast ? (
          <Button variant="contained" color="success" disabled={busy} onClick={dismiss} sx={{ mt: 1.5 }} data-testid="report-message-reward-ok">
            {t("rewardOk")}
          </Button>
        ) : <>
          <TextField size="small" fullWidth multiline minRows={2} maxRows={6} label={t("input")} value={text} sx={{ mt: 1.5 }}
            onChange={(e) => setText(e.target.value)}
            slotProps={{ htmlInput: { maxLength: REPORT_MESSAGE_MAX, "data-testid": "report-message-input" } }} />
          <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ mt: 1 }}>
            <Button variant="contained" color="success" disabled={busy} onClick={answer("resolved")} data-testid="report-message-resolved">
              {t("resolved")}
            </Button>
            <Button variant="outlined" color="warning" disabled={busy} onClick={answer("still_broken")} data-testid="report-message-still-broken">
              {t("stillBroken")}
            </Button>
          </Stack>
        </>}
      </CardContent>
    </Card>
  );
}

/** Renders nothing unless `count` (me.reportMessages) is > 0. */
export default function ReportMessagesCard({ count }: { count?: number }) {
  const { data } = useMyReportMessagesQuery(undefined, { skip: !count });
  // answered/dismissed threads disappear at once (the refetch after the mutation confirms it)
  const [done, setDone] = useState<Set<string>>(() => new Set());
  const threads = (count ? data ?? [] : []).filter((th) => !done.has(th.reportId));
  if (!threads.length) return null;
  return (
    <Stack spacing={2} data-testid="report-messages">
      {threads.map((th) => (
        <ThreadCard key={th.reportId} th={th} onDone={() => setDone((s) => new Set(s).add(th.reportId))} />
      ))}
    </Stack>
  );
}
