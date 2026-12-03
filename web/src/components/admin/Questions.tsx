"use client";
import GuardedDialog from "@/components/GuardedDialog";
import { useEffect, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import {
  Alert, Badge, Box, Button, Card, CardActions, CardContent, Chip, CircularProgress, DialogActions, DialogContent, DialogTitle, IconButton, InputAdornment, MenuItem,
  Pagination, Stack, TextField, Tooltip, Typography,
} from "@mui/material";
import SearchRoundedIcon from "@mui/icons-material/SearchRounded";
import ArrowUpwardRoundedIcon from "@mui/icons-material/ArrowUpwardRounded";
import ArrowDownwardRoundedIcon from "@mui/icons-material/ArrowDownwardRounded";
import PersonPinRoundedIcon from "@mui/icons-material/PersonPinRounded";
import ChatRoundedIcon from "@mui/icons-material/ChatRounded";
import BusinessRoundedIcon from "@mui/icons-material/BusinessRounded";
import { CompanyQuestionEditor, useCompanyReason } from "./CompanyQuestions";
import { useCompanyQuestionQuery } from "@/lib/manualApi";
import QuestionEditDialog from "./QuestionEditDialog";
import EditRoundedIcon from "@mui/icons-material/EditRounded";
import DeleteRoundedIcon from "@mui/icons-material/DeleteRounded";

const DELETED_RETENTION_DAYS = 30; // store.DeletedRetention
import {
  ADMIN_QUESTION_FILTERS, ADMIN_QUESTION_SORTS, type AdminQuestionFilter, type AdminQuestionSort, adminQuestionSortDefaultDir,
  useAdminQuestionQuery, useAdminQuestionRetryMutation, useAdminQuestionStatusMutation, useAdminQuestionsQuery, useAdminRunLifecycleMutation,
  useAdminDeleteQuestionMutation, useAdminRestoreQuestionMutation,
} from "@/lib/api";
import { mediaUrl } from "@/lib/hooks";
import type { Question } from "@/lib/types";
import QuestionStatusChip, { useReason } from "@/components/QuestionStatusChip";
import { useSafe } from "@/lib/useSafe";
import { QuestionMessageDialog, QuestionThread } from "./QuestionMessages";
import { AutoOverlapAdminBox } from "@/components/AutoOverlapNotice";
import type { QuestionModAction } from "@/lib/questionMessagesApi";
import MatureBadge from "@/components/MatureBadge";
import MatureSwitch from "./MatureSwitch";

export function Detail({ tenant, id, onClose }: { tenant?: string; id: string; onClose: () => void }) {
  const t = useTranslations("admin");
  const locale = useLocale();
  const { data } = useAdminQuestionQuery({ tenant, id }, { pollingInterval: 4000, skipPollingIfUnfocused: true });
  return (
    <GuardedDialog open onClose={onClose} fullWidth maxWidth="sm">
      <DialogTitle>{t("moderationLog")}</DialogTitle>
      <DialogContent>
        {data && (
          <Stack spacing={1.5}>
            <Typography sx={{ fontWeight: 700 }}>🇩🇪 {data.question.textDe ?? "—"}<MatureBadge mature={data.question.mature} /></Typography>
            <Typography sx={{ fontWeight: 700 }}>🇬🇧 {data.question.textEn ?? "—"}</Typography>
            <MatureSwitch tenant={tenant} id={id} mature={data.question.mature} />
            {data.question.image && (
              <Box component="img" src={mediaUrl(data.question.image)} alt="" data-testid="moderation-image"
                sx={{ maxWidth: "100%", maxHeight: 280, objectFit: "contain", borderRadius: 1, alignSelf: "flex-start" }} />
            )}
            {/* answer options readable (index 0 = correct), random slots as such */}
            <Stack component="ol" spacing={0.5} sx={{ m: 0, pl: 3 }} data-testid="moderation-options">
              {data.question.options.map((o, i) => {
                const label = data.optionLabels?.[i] || (o.kind === "random" ? t("optionRandom") : o.de || o.en || "—");
                return (
                  <Typography key={i} component="li" variant="body2" sx={{ fontWeight: i === 0 ? 700 : 400 }}>
                    {label}{i === 0 && <Chip size="small" color="success" variant="outlined" label={t("optionCorrect")} sx={{ ml: 1 }} />}
                  </Typography>
                );
              })}
            </Stack>
            {data.moderation.length === 0 && <Typography color="text.secondary">—</Typography>}
            {data.moderation.map((m) => (
              <Alert key={m.id} severity={m.verdict === "approved" ? "success" : m.verdict === "rejected" || m.verdict === "review" ? "warning" : "error"}>
                <strong>{m.verdict}</strong> · {m.provider}/{m.model} · {new Date(m.createdAt).toLocaleString(locale)}
                {m.reasons && <div>{m.reasons}</div>}
              </Alert>
            ))}
          </Stack>
        )}
      </DialogContent>
    </GuardedDialog>
  );
}

/** Company question editor: the editor needs the full object → load the single question. */
export function CompanyEdit({ tenant, id, onClose }: { tenant?: string; id: string; onClose: () => void }) {
  const { data, isLoading } = useCompanyQuestionQuery({ tenant, id });
  const q = data?.question;
  if (isLoading) return null;
  if (!q || q.status === "deleted") return <Detail tenant={tenant} id={id} onClose={onClose} />;
  return <CompanyQuestionEditor tenant={tenant} q={q} onClose={onClose} />;
}

function QuestionCard({ q, tenant, onDetail }: { q: Question; tenant?: string; onDetail: () => void }) {
  const t = useTranslations("admin");
  const tm = useTranslations("myQuestions");
  const reason = useReason();
  const [setStatus] = useAdminQuestionStatusMutation();
  const [retry] = useAdminQuestionRetryMutation();
  // Creator's daily AI limit reached: waiting for AI, admin can decide right away or request a review
  const aiQuota = q.status === "pending" && q.statusReason === "ai_quota";
  const company = q.category === "company";
  const tc = useTranslations("company");
  const tq = useTranslations("questionModeration");
  const companyReason = useCompanyReason();
  const tc2 = useTranslations("common");
  // personal/general questions: approve/reject/message go through the dialog with a message to the creator
  const [msgAction, setMsgAction] = useState<QuestionModAction | null>(null);
  const unread = q.thread?.unreadFromPlayer ?? 0;
  const [editing, setEditing] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [del, delState] = useAdminDeleteQuestionMutation();
  const [restore, restoreState] = useAdminRestoreQuestionMutation();
  const locale = useLocale();
  const deleted = q.status === "deleted", converted = q.status === "converted";
  return (
    <Card data-testid="admin-question-card" data-id={q.id}>
      <CardContent>
        <Stack direction="row" spacing={1} sx={{ mb: 1, flexWrap: "wrap", rowGap: 1 }}>
          {company ? (
            <Chip size="small" icon={<BusinessRoundedIcon />} label={tc("suggestionChip")} color="secondary" variant="outlined" data-testid="company-suggestion-chip" />
          ) : (<>
            <Chip size="small" icon={<PersonPinRoundedIcon />} label={tm("personalized")} color="primary" variant="outlined" />
            <Chip size="small" variant="outlined"
              label={q.category === "other" ? tm("aboutOther", { name: q.subject?.name ?? "?" }) : q.category === "personal" ? tm("personal") : tm("general")} />
          </>)}
          <Chip size="small" label={q.target} variant="outlined" />
          <Box sx={{ flex: 1 }} />
          {aiQuota && <Chip size="small" color="warning" variant="outlined" label={t("aiQuotaChip")} data-testid="ai-quota-chip" />}
          <QuestionStatusChip status={q.status} />
        </Stack>
        <Stack direction="row" spacing={2}>
          {q.image && <Box component="img" src={mediaUrl(q.image)} alt="" sx={{ width: 96, height: 96, borderRadius: 2, objectFit: "cover" }} />}
          <Box sx={{ flex: 1 }}>
            <Typography sx={{ fontWeight: 700 }}>{q.textDe ?? q.textEn}<MatureBadge mature={q.mature} /></Typography>
            {q.textEn && q.textDe && <Typography variant="body2" color="text.secondary">{q.textEn}</Typography>}
            <Typography variant="caption" color="text.secondary" component="div" sx={{ mt: 0.5 }}>
              {company ? tc("suggestedBy", { name: q.suggestedBy?.name ?? "—" }) : `${t("creator")}: ${q.creatorName ?? "—"}`} · {tm("played", { count: q.plays })} · {tm("rate", { value: Math.round(q.accuracy * 100) })} · {tm("skipRate", { value: Math.round(q.skipRate * 100) })} · Rank {q.rankScore.toFixed(2)}
            </Typography>
            {q.statusReason && <Typography variant="body2" color="warning.main">{company ? companyReason(q.statusReason) : reason(q.statusReason)}</Typography>}
          </Box>
        </Stack>
        {q.autoOverlap && <AutoOverlapAdminBox overlap={q.autoOverlap} tenant={tenant} questionId={q.id} />}
        <QuestionThread tenant={tenant} q={company ? { ...q, creatorName: q.suggestedBy?.name } : q} />
      </CardContent>
      <CardActions sx={{ flexWrap: "wrap" }}>
        {deleted ? (<>
          <Button color="success" disabled={restoreState.isLoading} onClick={() => restore({ tenant, id: q.id })} data-testid="question-restore">{tc("restore")}</Button>
          {q.deletedAt && (
            <Typography variant="caption" color="text.secondary" data-testid="question-purge-at">
              {tc("purgeAt", { date: new Date(new Date(q.deletedAt).getTime() + DELETED_RETENTION_DAYS * 864e5).toLocaleDateString(locale) })}
            </Typography>
          )}
        </>) : (<>
        {q.status !== "active" && !converted && <Button color="success" data-testid="question-approve"
          onClick={() => (company ? setStatus({ tenant, id: q.id, status: "active" }) : setMsgAction("approve"))}>{q.status === "review" || aiQuota ? t("approve") : t("activate")}</Button>}
        {(q.status === "review" || aiQuota) && <Button color="error" data-testid="question-reject"
          onClick={() => setMsgAction("reject")}>{t("reject")}</Button>}
        {q.status === "active" && <Button color="warning" onClick={() => setStatus({ tenant, id: q.id, status: "deactivated" })}>{t("deactivate")}</Button>}
        {(q.status === "review" || q.status === "rejected" || q.status === "pending" || aiQuota) && (
          <Tooltip title={t("retryHint")}>
            <Button onClick={() => retry({ tenant, id: q.id })} data-testid="question-retry">{t("retry")}</Button>
          </Tooltip>
        )}
        {(!company || q.suggestedBy) && (
          <Button startIcon={<Badge color="info" variant="dot" invisible={!unread}><ChatRoundedIcon /></Badge>}
            onClick={() => setMsgAction("comment")} data-testid="question-message">
            {tq("messageButton")}
          </Button>
        )}
        {!converted && <Button startIcon={<EditRoundedIcon />} onClick={() => setEditing(true)} data-testid="question-edit">{tc2("edit")}</Button>}
        <Button color="error" startIcon={<DeleteRoundedIcon />} onClick={() => setDeleting(true)} data-testid="question-delete">{tc2("delete")}</Button>
        </>)}
        <Box sx={{ flex: 1 }} />
        <MatureSwitch tenant={tenant} id={q.id} mature={q.mature} />
        <Button size="small" onClick={onDetail}>{t("moderationLog")}</Button>
      </CardActions>
      {editing && (company ? <CompanyEdit tenant={tenant} id={q.id} onClose={() => setEditing(false)} />
        : <QuestionEditDialog tenant={tenant} q={q} onClose={() => setEditing(false)} />)}
      <GuardedDialog open={deleting} onClose={() => setDeleting(false)}>
        <DialogTitle>{t("questionDeleteTitle")}</DialogTitle>
        <DialogContent>
          <Stack spacing={1.5}>
            <Typography>{tc("deleteConfirm", { text: q.textDe ?? q.textEn ?? "" })}</Typography>
            <Typography color="text.secondary">{tc("deleteRestoreHint", { days: DELETED_RETENTION_DAYS })}</Typography>
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setDeleting(false)}>{tc2("cancel")}</Button>
          <Button color="error" variant="contained" disabled={delState.isLoading} data-testid="question-delete-confirm"
            onClick={() => void del({ tenant, id: q.id }).unwrap().then(() => setDeleting(false), () => undefined)}>{tc2("delete")}</Button>
        </DialogActions>
      </GuardedDialog>
      {msgAction && <QuestionMessageDialog tenant={tenant} q={company ? { ...q, creatorName: q.suggestedBy?.name } : q} action={msgAction}
        onClose={() => setMsgAction(null)} />}
    </Card>
  );
}

export default function Questions({ tenant, moderation, canRunLifecycle = true }: { tenant?: string; moderation?: boolean; canRunLifecycle?: boolean }) {
  const t = useTranslations("admin");
  const tm = useTranslations("myQuestions");
  const tc = useTranslations("common");
  const [status, setStatus] = useState<AdminQuestionFilter>(moderation ? "review" : "all");
  const [sort, setSort] = useState<AdminQuestionSort>("created");
  const [dir, setDir] = useState<"asc" | "desc" | undefined>(undefined); // undefined = backend default per sort
  const [search, setSearch] = useState(""); // input value
  const [q, setQ] = useState(""); // debounced search term sent to the API
  const [page, setPage] = useState(1);
  useEffect(() => {
    const h = setTimeout(() => { const v = search.trim(); if (v !== q) { setQ(v); setPage(1); } }, 300);
    return () => clearTimeout(h);
  }, [search, q]);
  const [detail, setDetail] = useState<string | null>(null);
  const [lifecycleMsg, setLifecycleMsg] = useState<string | null>(null);
  const effective = moderation ? "review" : status === "all" ? "" : status;
  const effDir = dir ?? adminQuestionSortDefaultDir(sort);
  // Live: refresh every 4 s while something is in progress (AI running / waiting), otherwise every 30 s
  const [busy, setBusy] = useState(false);
  const { data, isFetching, isLoading } = useAdminQuestionsQuery(
    { tenant, status: effective, q, offset: (page - 1) * 25, sort: moderation ? undefined : sort, dir: moderation ? undefined : dir },
    { pollingInterval: busy ? 4000 : 30000, skipPollingIfUnfocused: true, refetchOnFocus: true });
  useEffect(() => { setBusy(!!data?.questions.some((x) => x.status === "pending")); }, [data]);
  const [runLifecycle] = useAdminRunLifecycleMutation();
  const safe = useSafe();
  const tco = useTranslations("company");

  return (
    <Stack spacing={2}>
      {!moderation && (<>
        <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ alignItems: { sm: "center" } }}>
          <TextField size="small" placeholder={tc("search")} value={search} onChange={(e) => setSearch(e.target.value)} sx={{ flex: 1, minWidth: 0 }}
            aria-label={tc("search")}
            slotProps={{
              htmlInput: { "data-testid": "questions-search" },
              input: { startAdornment: <InputAdornment position="start"><SearchRoundedIcon fontSize="small" /></InputAdornment> },
            }} />
          <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
            <TextField select size="small" label={tco("sortLabel")} value={sort} sx={{ flex: 1, minWidth: 170 }}
              onChange={(e) => { setSort(e.target.value as AdminQuestionSort); setDir(undefined); setPage(1); }}
              slotProps={{ htmlInput: { "data-testid": "questions-sort" } }}>
              {ADMIN_QUESTION_SORTS.map((k) => <MenuItem key={k} value={k} data-testid={`questions-sort-${k}`}>{t(`questionSort.${k}`)}</MenuItem>)}
            </TextField>
            <Tooltip title={sort === "status" ? t("questionSortFixed") : tco(effDir === "asc" ? "sortAsc" : "sortDesc")}>
              <span>
                <IconButton size="small" disabled={sort === "status"} data-testid="questions-sort-dir" data-dir={effDir}
                  aria-label={tco(effDir === "asc" ? "sortAsc" : "sortDesc")}
                  onClick={() => { setDir(effDir === "asc" ? "desc" : "asc"); setPage(1); }}>
                  {effDir === "asc" ? <ArrowUpwardRoundedIcon /> : <ArrowDownwardRoundedIcon />}
                </IconButton>
              </span>
            </Tooltip>
            {canRunLifecycle && <Button variant="outlined" onClick={safe(async () => {
              const r = await runLifecycle({ tenant }).unwrap();
              setLifecycleMsg(t("lifecycleDone", { deactivated: r.deactivated, rescored: r.rescored }));
            })}>{t("runLifecycle")}</Button>}
          </Stack>
        </Stack>
        <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1 }} data-testid="questions-filter">
          {ADMIN_QUESTION_FILTERS.map((k) => {
            const n = data?.counts?.[k];
            return (
              <Chip key={k} data-testid={`questions-filter-${k}`} clickable aria-pressed={status === k}
                color={status === k ? "primary" : "default"} variant={status === k ? "filled" : "outlined"}
                label={<>{k === "all" ? tc("all") : tm(`status.${k}`)}{n !== undefined && <> (<b data-testid={`questions-count-${k}`}>{n}</b>)</>}</>}
                onClick={() => { setStatus(k); setPage(1); }} />
            );
          })}
        </Stack>
        {data && (
          <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
            <Typography variant="body2" color="text.secondary" data-testid="questions-total">{tco("count", { count: data.total })}</Typography>
            {isFetching && !isLoading && <CircularProgress size={14} />}
          </Stack>
        )}
        {data?.questions.length === 0 && <Alert severity="info">{tco("emptyFilter")}</Alert>}
      </>)}
      {lifecycleMsg && <Alert severity="info" onClose={() => setLifecycleMsg(null)}>{lifecycleMsg}</Alert>}
      {moderation && data?.questions.length === 0 && <Alert severity="success">{t("noReview")}</Alert>}
      {data?.questions.map((x) => <QuestionCard key={x.id} q={x} tenant={tenant} onDetail={() => setDetail(x.id)} />)}
      {data && data.total > 25 && <Pagination count={Math.ceil(data.total / 25)} page={page} onChange={(_, p) => setPage(p)} sx={{ alignSelf: "center" }} />}
      {detail && <Detail tenant={tenant} id={detail} onClose={() => setDetail(null)} />}
    </Stack>
  );
}
