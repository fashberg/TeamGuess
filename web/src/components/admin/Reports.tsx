"use client";
// Admin tab "Reports": questions reported by players, grouped per question. Staff reactivate the question and
// dismiss the reports, or keep it offline and confirm them. Staff can also answer the reporter (thread per report;
// the player sees it at the top of the home page on their next visit and can reply). A justified report (confirm by
// default, dismiss with "bug fixed") refunds each reporter's lost points + the finder's fee.
import { useEffect, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import {
  Alert, Badge, Box, Button, Card, Checkbox, Chip, Dialog, DialogActions, DialogContent, DialogTitle, FormControlLabel, Stack, TextField,
  Typography,
} from "@mui/material";
import PaidRoundedIcon from "@mui/icons-material/PaidRounded";
import ReplyRoundedIcon from "@mui/icons-material/ReplyRounded";
import CloudOffRoundedIcon from "@mui/icons-material/CloudOffRounded";
import PersonSearchRoundedIcon from "@mui/icons-material/PersonSearchRounded";
import CheckRoundedIcon from "@mui/icons-material/CheckRounded";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import { mediaUrl } from "@/lib/hooks";
import { PeekImg } from "@/components/PhotoPeek";
import PersonAvatar from "@/components/PersonAvatar";
import {
  REPORT_FINDER_FEE, REPORT_MESSAGE_MAX, reportsApi, useAdminReportsQuery, useReportThreadQuery, useResolveReportMutation, useSendReportMessageMutation,
  type QuestionReport, type ReportAsked, type ReportGroup,
} from "@/lib/reportsApi";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { useSafe } from "@/lib/useSafe";
import { CompanyEdit, Detail } from "./Questions";
import ThreadMessage from "@/components/ReportThreadMessage";

const REASON_COLOR = { wrong: "warning", offensive: "error", other: "default" } as const;
type Action = "dismiss" | "confirm";

/** Staff side of a report thread: messages so far + reply box to the reporter. */
function ReportThread({ tenant, r, open }: { tenant?: string; r: QuestionReport; open: boolean }) {
  const t = useTranslations("reports.thread");
  const tr = useTranslations("reports");
  const [text, setText] = useState("");
  const dispatch = useAppDispatch();
  const { data: messages } = useReportThreadQuery({ tenant, reportId: r.id }, { skip: !open && !r.thread?.messages });
  // loading the thread marks the reporter's replies as read → refresh the unread markers and tab badges
  const unread = r.thread?.unreadFromPlayer ?? 0;
  useEffect(() => {
    if (messages && unread > 0) dispatch(reportsApi.util.invalidateTags(["Reports", "Overview"]));
  }, [messages, unread, dispatch]);
  const [send, sendState] = useSendReportMessageMutation();
  const safe = useSafe();
  const name = r.reporterName ?? tr("unknownReporter");
  const submit = safe(async () => {
    await send({ tenant, reportId: r.id, body: text.trim() }).unwrap();
    setText("");
    dispatch(pushToast({ message: t("sentToast", { name }), severity: "success" }));
  });
  return (
    <Stack spacing={0.75} sx={{ mt: 1 }} data-testid="report-thread">
      {messages?.map((m) => <ThreadMessage key={m.id} m={m} staffLabel={t("staff")} playerLabel={name} />)}
      {open && (r.reporterId ? (
        <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ alignItems: { sm: "flex-start" } }}>
          <TextField size="small" fullWidth multiline minRows={2} maxRows={8} label={t("replyTo", { name })} value={text}
            onChange={(e) => setText(e.target.value)}
            slotProps={{ htmlInput: { maxLength: REPORT_MESSAGE_MAX, "data-testid": "report-reply-input" } }} />
          <Button variant="contained" size="small" disabled={!text.trim() || sendState.isLoading} onClick={submit}
            data-testid="report-reply-send" sx={{ flexShrink: 0, mt: { sm: 0.5 } }}>
            {t("send")}
          </Button>
        </Stack>
      ) : (
        <Typography variant="caption" color="text.secondary">{t("noReporter")}</Typography>
      ))}
    </Stack>
  );
}

/** The question exactly as the reporter saw it: text, photo and the answers in the shown order – correct answer
 *  green, the reporter's wrong pick red. */
function AskedQuestion({ a }: { a: ReportAsked }) {
  const t = useTranslations("reports.asked");
  const locale = useLocale();
  const pick = (de: string, en: string) => (locale === "en" ? en || de : de || en);
  const img = a.image ? mediaUrl(a.image) : null;
  return (
    <Box data-testid="report-asked" sx={{ mt: 0.75, p: 1, borderRadius: 1, bgcolor: "action.hover" }}>
      <Stack direction="row" spacing={1} sx={{ alignItems: "baseline", mb: 0.5 }}>
        <Typography variant="caption" color="text.secondary" sx={{ flex: 1 }}>{t("title")}</Typography>
        {a.result && <Typography variant="caption" sx={{ fontWeight: 700 }} data-testid="report-asked-result"
          color={a.result === "correct" ? "success.main" : a.result === "wrong" ? "error.main" : "text.secondary"}>
          {t.has(`result.${a.result}`) ? t(`result.${a.result}`) : a.result}
        </Typography>}
      </Stack>
      <Typography variant="body2" sx={{ fontWeight: 700, overflowWrap: "anywhere" }} data-testid="report-asked-text">{pick(a.textDe, a.textEn)}</Typography>
      {img && <PeekImg src={img} alt="" testId="report-asked-image"
        sx={{ mt: 0.75, width: 96, height: 96, objectFit: "cover", borderRadius: 1, display: "block" }} />}
      <Box component="ol" sx={{ m: 0, mt: 0.75, pl: 0, listStyle: "none", display: "grid", gap: 0.5 }}>
        {a.options.map((o, i) => {
          const label = pick(o.de, o.en);
          const wrongPick = o.chosen && !o.correct;
          const color = o.correct ? "success.main" : wrongPick ? "error.main" : "divider";
          return (
            <Stack key={i} component="li" direction="row" spacing={1} data-testid="report-asked-option"
              data-correct={o.correct || undefined} data-chosen={o.chosen || undefined}
              sx={{ alignItems: "center", px: 1, py: 0.5, borderRadius: 1, border: 1, borderColor: color, bgcolor: "background.paper" }}>
              <Typography variant="caption" color="text.secondary" sx={{ width: 16, fontVariantNumeric: "tabular-nums" }}>{i + 1}</Typography>
              {o.image ? (o.person
                ? <PersonAvatar name={label || "?"} photo={o.image} size={36} zoom />
                : <PeekImg src={mediaUrl(o.image) ?? ""} alt={label} sx={{ width: 48, height: 48, objectFit: "cover", borderRadius: 1, display: "block" }} />)
                : o.person ? <PersonAvatar name={label || "?"} size={36} /> : null}
              <Typography variant="body2" sx={{ flex: 1, minWidth: 0, overflowWrap: "anywhere", fontWeight: o.correct || o.chosen ? 700 : 400 }}>
                {label || (o.image ? t("photo", { n: i + 1 }) : "—")}
              </Typography>
              {o.chosen && <Chip size="small" variant="outlined" color={o.correct ? "success" : "error"} label={t("chosen")} />}
              {o.correct ? <CheckRoundedIcon fontSize="small" sx={{ color: "success.main" }} aria-label={t("correct")} />
                : wrongPick ? <CloseRoundedIcon fontSize="small" sx={{ color: "error.main" }} /> : null}
            </Stack>
          );
        })}
      </Box>
    </Box>
  );
}

function ReportRow({ r, tenant }: { r: QuestionReport; tenant?: string }) {
  const t = useTranslations("reports");
  const locale = useLocale();
  const date = (iso: string) => new Date(iso).toLocaleString(locale, { dateStyle: "short", timeStyle: "short" });
  const [replyOpen, setReplyOpen] = useState(false);
  const unread = r.thread?.unreadFromPlayer ?? 0;
  return (
    <Box data-testid="report-row" sx={{ py: 1, borderTop: 1, borderColor: "divider" }}>
      <Stack direction="row" spacing={1} useFlexGap sx={{ alignItems: "center", flexWrap: "wrap", rowGap: 0.5 }}>
        <Chip size="small" color={REASON_COLOR[r.reason] ?? "default"} label={t.has(`reasons.${r.reason}`) ? t(`reasons.${r.reason}`) : r.reason} />
        <Typography variant="body2" sx={{ fontWeight: 600, minWidth: 0, overflowWrap: "anywhere" }}>{r.reporterName ?? t("unknownReporter")}</Typography>
        <Typography variant="caption" color="text.secondary">{date(r.createdAt)}</Typography>
        <Box sx={{ flex: 1 }} />
        {unread > 0 && <Chip size="small" color="info" label={t("thread.unread", { count: unread })} data-testid="report-unread-replies" />}
        {r.reporterId && (
          <Button size="small" startIcon={<Badge color="info" variant="dot" invisible={!unread}><ReplyRoundedIcon /></Badge>}
            onClick={() => setReplyOpen((o) => !o)} aria-expanded={replyOpen} data-testid="report-reply-toggle">
            {t("thread.reply")}
          </Button>
        )}
      </Stack>
      {r.comment && (
        <Typography variant="body2" data-testid="report-comment-text"
          sx={{ mt: 0.75, whiteSpace: "pre-line", overflowWrap: "anywhere", pl: 1.25, borderLeft: 3, borderColor: "divider" }}>
          {r.comment}
        </Typography>
      )}
      {r.asked && <AskedQuestion a={r.asked} />}
      {(replyOpen || !!r.thread?.messages) && <ReportThread tenant={tenant} r={r} open={replyOpen} />}
      {(r.reporterInAnswer || r.tookOffline) && (
        <Stack direction="row" spacing={0.75} sx={{ mt: 0.5, alignItems: "center", color: "warning.main" }}>
          <PersonSearchRoundedIcon sx={{ fontSize: 16 }} />
          <Typography variant="caption">
            {r.reporterInAnswer ? t("inAnswer") : t("tookOffline")}
          </Typography>
        </Stack>
      )}
      {r.status === "open" && !!r.lostPoints && (
        <Typography variant="caption" color="text.secondary" component="div" sx={{ mt: 0.5 }} data-testid="report-lost-points">
          {t(r.lostEstimated ? "lostPointsEstimated" : "lostPoints", { points: r.lostPoints })}
        </Typography>
      )}
      {r.rewardPoints != null && (
        <Stack direction="row" spacing={0.75} sx={{ mt: 0.5, alignItems: "center", color: "success.main" }} data-testid="report-reward">
          <PaidRoundedIcon sx={{ fontSize: 16 }} />
          <Typography variant="caption">
            {(r.rewardRefund ?? 0) > 0
              ? t("reward", { total: r.rewardPoints, refund: r.rewardRefund ?? 0, finder: r.rewardPoints - (r.rewardRefund ?? 0) })
              : t("rewardFinderOnly", { total: r.rewardPoints })}
          </Typography>
        </Stack>
      )}
      {r.status !== "open" && (
        <Typography variant="caption" color="text.secondary" component="div" sx={{ mt: 0.5 }}>
          {t(r.status === "dismissed" ? "statusDismissed" : "statusConfirmed", {
            by: r.resolvedByName ?? "—", date: r.resolvedAt ? date(r.resolvedAt) : "—",
          })}
        </Typography>
      )}
    </Box>
  );
}

function GroupCard({ g, tenant, onOpen, onAction }: {
  g: ReportGroup; tenant?: string; onOpen: (g: ReportGroup) => void; onAction: (g: ReportGroup, a: Action) => void;
}) {
  const t = useTranslations("reports");
  const locale = useLocale();
  const text = (locale === "en" ? g.textEn || g.textDe : g.textDe || g.textEn) || "—";
  const open = g.reports.some((r) => r.status === "open");
  const canOpen = !!g.questionId && (g.kind === "personalized" || g.kind === "company");
  return (
    <Box data-testid="report-group" data-key={g.key} sx={{ p: 1.5, borderBottom: 1, borderColor: "divider" }}>
      <Stack direction="row" spacing={1} useFlexGap sx={{ mb: 1, flexWrap: "wrap", rowGap: 0.5, alignItems: "center" }}>
        <Chip size="small" variant="outlined" label={t(`kinds.${g.kind}`)} />
        {g.offline && <Chip size="small" color="warning" icon={<CloudOffRoundedIcon />} label={t("offline")} data-testid="report-offline-chip" />}
        <Box sx={{ flex: 1 }} />
        <Typography variant="caption" color="text.secondary">{t("count", { count: g.reports.length })}</Typography>
      </Stack>
      <Typography sx={{ fontWeight: 700, overflowWrap: "anywhere", mb: 0.5 }}>{text}</Typography>
      {g.subjectName && <Typography variant="body2" color="text.secondary" sx={{ mb: 0.5 }} data-testid="report-subject">{t("subject", { name: g.subjectName })}</Typography>}
      {g.reports.map((r) => <ReportRow key={r.id} r={r} tenant={tenant} />)}
      {(open || canOpen) && (
        <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ mt: 1, alignItems: { xs: "stretch", sm: "center" } }}>
          {open && <>
            <Button size="small" variant="outlined" color="success" onClick={() => onAction(g, "dismiss")} data-testid="report-dismiss">{t("dismiss")}</Button>
            <Button size="small" variant="outlined" color="error" onClick={() => onAction(g, "confirm")} data-testid="report-confirm">{t("confirm")}</Button>
          </>}
          <Box sx={{ flex: 1, display: { xs: "none", sm: "block" } }} />
          {canOpen && <Button size="small" onClick={() => onOpen(g)} data-testid="report-open-question">{t(g.kind === "company" ? "editQuestion" : "openQuestion")}</Button>}
        </Stack>
      )}
    </Box>
  );
}

export default function Reports({ tenant }: { tenant?: string }) {
  const t = useTranslations("reports");
  const tc = useTranslations("common");
  const [status, setStatus] = useState<"open" | "resolved">("open");
  const { data, isLoading } = useAdminReportsQuery({ tenant, status }, { pollingInterval: 60000, skipPollingIfUnfocused: true, refetchOnFocus: true });
  const [resolve, resolveState] = useResolveReportMutation();
  const [pending, setPending] = useState<{ g: ReportGroup; action: Action } | null>(null);
  // justified: refund lost points + finder's fee – always unticked at first, points are only granted on purpose
  const [justified, setJustified] = useState(false);
  const ask = (g: ReportGroup, action: Action) => { setPending({ g, action }); setJustified(false); };
  const openReports = pending?.g.reports.filter((r) => r.status === "open") ?? [];
  // the backend skips reporters who can't play any more – the preview is the upper bound
  const preview = openReports.reduce((sum, r) => sum + (r.lostPoints ?? 0) + REPORT_FINDER_FEE, 0);
  const [opened, setOpened] = useState<ReportGroup | null>(null);
  const safe = useSafe();
  const dispatch = useAppDispatch();

  const run = safe(async () => {
    if (!pending) return;
    const res = await resolve({ tenant, key: pending.g.key, action: pending.action, justified }).unwrap();
    const msg = t(pending.action === "dismiss" ? "dismissedToast" : "confirmedToast");
    dispatch(pushToast({
      message: res.rewarded ? `${msg} ${t("rewardedToast", { points: res.rewardPoints, count: res.rewarded })}` : msg, severity: "success",
    }));
    setPending(null);
  });

  return (
    <Stack spacing={2}>
      <Alert severity="info">{t("intro")}</Alert>
      <Stack direction="row" spacing={1}>
        {(["open", "resolved"] as const).map((k) => (
          <Chip key={k} clickable data-testid={`reports-filter-${k}`} aria-pressed={status === k}
            color={status === k ? "primary" : "default"} variant={status === k ? "filled" : "outlined"}
            label={k === "open" && data?.openCount ? `${t(k)} (${data.openCount})` : t(k)} onClick={() => setStatus(k)} />
        ))}
      </Stack>
      <Card data-testid="reports-list">
        {!isLoading && data?.groups.length === 0 && (
          <Typography color="text.secondary" sx={{ p: 2 }} data-testid="reports-empty">{t(status === "open" ? "emptyOpen" : "emptyResolved")}</Typography>
        )}
        {data?.groups.map((g) => <GroupCard key={g.key} g={g} tenant={tenant} onOpen={setOpened} onAction={ask} />)}
      </Card>

      <Dialog open={!!pending} onClose={() => setPending(null)} fullWidth maxWidth="xs">
        <DialogTitle>{pending && t(pending.action === "dismiss" ? "dismissTitle" : "confirmTitle")}</DialogTitle>
        <DialogContent>
          <Typography>{pending && t(pending.action === "dismiss" ? "dismissText" : "confirmText")}</Typography>
          {pending && (
            <FormControlLabel sx={{ mt: 1.5, alignItems: "flex-start" }}
              control={<Checkbox checked={justified} onChange={(e) => setJustified(e.target.checked)} sx={{ pt: 0.25 }}
                slotProps={{ input: { "data-testid": "report-justified" } as object }} />}
              label={t(pending.action === "dismiss" ? "justifiedDismiss" : "justifiedConfirm", { fee: REPORT_FINDER_FEE })} />
          )}
          {justified && openReports.length > 0 && (
            <Typography variant="body2" color="success.main" sx={{ mt: 0.5 }} data-testid="report-reward-preview">
              {t("rewardPreview", { count: openReports.length, points: preview })}
            </Typography>
          )}
        </DialogContent>
        <DialogActions>
          <Button color="inherit" onClick={() => setPending(null)}>{tc("cancel")}</Button>
          <Button variant="contained" color={pending?.action === "confirm" ? "error" : "success"} disabled={resolveState.isLoading}
            onClick={run} data-testid="report-resolve-submit">
            {pending && t(pending.action === "dismiss" ? "dismiss" : "confirm")}
          </Button>
        </DialogActions>
      </Dialog>

      {opened?.questionId && (opened.kind === "company"
        ? <CompanyEdit tenant={tenant} id={opened.questionId} onClose={() => setOpened(null)} />
        : <Detail tenant={tenant} id={opened.questionId} onClose={() => setOpened(null)} />)}
    </Stack>
  );
}
