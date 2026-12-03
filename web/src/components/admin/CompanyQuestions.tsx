"use client";
// Company questions: admin-maintained questions about the company (answer type per question: people, departments, locations, images, free text).
import GuardedDialog from "@/components/GuardedDialog";
import { useEffect, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import {
  Alert, Avatar, Box, Button, Card, CardActions, CardContent, Chip, CircularProgress, DialogActions, DialogContent, DialogTitle, FormControlLabel,
  IconButton, InputAdornment, MenuItem, Pagination, Stack, Switch, TextField, Tooltip, Typography,
} from "@mui/material";
import BusinessRoundedIcon from "@mui/icons-material/BusinessRounded";
import EditRoundedIcon from "@mui/icons-material/EditRounded";
import DeleteOutlineRoundedIcon from "@mui/icons-material/DeleteOutlineRounded";
import ShuffleRoundedIcon from "@mui/icons-material/ShuffleRounded";
import WarningAmberRoundedIcon from "@mui/icons-material/WarningAmberRounded";
import RestoreRoundedIcon from "@mui/icons-material/RestoreRounded";
import DeleteForeverRoundedIcon from "@mui/icons-material/DeleteForeverRounded";
import SearchRoundedIcon from "@mui/icons-material/SearchRounded";
import ArrowUpwardRoundedIcon from "@mui/icons-material/ArrowUpwardRounded";
import ArrowDownwardRoundedIcon from "@mui/icons-material/ArrowDownwardRounded";
import {
  type CompanyQuestion, type CompanyQuestionFilter, type CompanyQuestionSort, COMPANY_QUESTION_FILTERS, COMPANY_QUESTION_SORTS, COMPANY_QUESTIONS_PAGE,
  companySortDefaultDir, useCompanyQuestionsQuery, useApproveCompanySuggestionMutation, useDeleteCompanyQuestionMutation,
  useRestoreCompanyQuestionMutation, usePurgeCompanyQuestionMutation, useToggleCompanyQuestionMutation, useCompanyEditorOptionsQuery,
  useConvertCompanyQuestionMutation, usePreviewConvertCompanyQuestionMutation, type CompanyPerson, type ConvertPreview,
} from "@/lib/manualApi";
import { errorCode } from "@/lib/api";
import { useDetectSubject } from "@/components/ConvertToOtherDialog";
import { mediaUrl, useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { useIsFamily } from "@/lib/useEdition";
import PersonPinRoundedIcon from "@mui/icons-material/PersonPinRounded";
import { useSafe } from "@/lib/useSafe";
import PersonAvatar from "@/components/PersonAvatar";
import { ANSWER_TYPE_ICONS, CompanyQuestionEditor, PersonPicker } from "./CompanyQuestionEditor";
import { QuestionMessageDialog, QuestionThread } from "./QuestionMessages";
import { Detail as QuestionDetail } from "./Questions";
import OpenInNewRoundedIcon from "@mui/icons-material/OpenInNewRounded";
import { AutoOverlapAdminBox } from "@/components/AutoOverlapNotice";
import MatureBadge from "@/components/MatureBadge";
import MatureSwitch from "./MatureSwitch";

export { CompanyQuestionEditor, detectLang } from "./CompanyQuestionEditor";

/** Soft-deleted questions are purged automatically after this many days (backend retention). */
const DELETED_RETENTION_DAYS = 30;

/** Status reasons (company_suggestion, ai_disabled, image_needs_review, …) for admins. */
export function useCompanyReason() {
  const t = useTranslations("company.reasons");
  const tr = useTranslations("myQuestions.reasons");
  return (r: string) => (t.has(r) ? t(r) : tr.has(r) ? tr(r) : r);
}

/** Family staff: convert a family question into an own question of the suggester (else oneself). The answers and the
 *  correct one stay; the server preview shows the result before anything is written. Person answers decide the
 *  category themselves (the correct person is the subject); other answers can be a question about a person (picked
 *  here, suggested from a name in the text or the AI subject detection) or a general question. */
function ConvertDialog({ q, tenant, onClose }: { q: CompanyQuestion; tenant?: string; onClose: () => void }) {
  const t = useTranslations("company.convert");
  const tc = useTranslations("common");
  const locale = useLocale();
  const o0 = q.options[0];
  const personAnswers = q.answerType === "person_name" || q.answerType === "person_photo" ||
    (q.answerType === "mixed" && !!o0 && (o0.kind === "person" || o0.kind === "user"));
  // undefined = not decided yet (the first preview brings a suggestion), null = no person (general)
  const [about, setAbout] = useState<CompanyPerson | null | undefined>(personAnswers ? null : undefined);
  const [preview, previewState] = usePreviewConvertCompanyQuestionMutation();
  const [plan, setPlan] = useState<ConvertPreview | null>(null);
  const [planErr, setPlanErr] = useState<string | null>(null);
  const [convert, state] = useConvertCompanyQuestionMutation();
  const detect = useDetectSubject();
  const safe = useSafe();
  const dispatch = useAppDispatch();
  const errText = (e: unknown) => { const c = errorCode(e); return c && t.has(`errors.${c}`) ? t(`errors.${c}`) : tc("error"); };
  useEffect(() => {
    let live = true;
    void (async () => {
      setPlanErr(null);
      try {
        const r = await preview({ tenant, id: q.id, subjectPersonId: about?.id ?? null }).unwrap();
        if (!live) return;
        if (about === undefined) { // first run: suggest the person it is about (name in the text, else the AI)
          let sug: CompanyPerson | null = r.suggestedSubject ? { id: r.suggestedSubject.personId, name: r.suggestedSubject.name, photo: r.suggestedSubject.photo ?? null } : null;
          if (!sug && !tenant) {
            const labels = q.options.map((o) => o.name || o.de || o.en || "").filter(Boolean);
            const found = await detect({ text: (q.sourceLang === "en" ? q.textEn : q.textDe) ?? q.textDe ?? q.textEn ?? "", lang: q.sourceLang, options: labels });
            if (found && found.personId !== r.ownerId) sug = { id: found.personId, name: found.personName, photo: found.personPhoto ?? null };
          }
          if (!live) return;
          setAbout(sug); // re-runs the preview with the suggestion (or as general)
          if (!sug) setPlan(r);
          return;
        }
        setPlan(r);
      } catch (e) {
        if (live) { setPlan(null); setPlanErr(errText(e)); }
      }
    })();
    return () => { live = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [about?.id, about === undefined]);
  const categoryLabel = (p: ConvertPreview) => p.category === "other" && p.target === "freetext"
    ? t("categoryOtherText", { name: p.subjectName ?? "?" }) : t(`category.${p.category}`);
  const submit = safe(async () => {
    if (!plan) return;
    try {
      await convert({ tenant, id: q.id, subjectPersonId: about?.id ?? null }).unwrap();
      dispatch(pushToast({ message: t("done", { category: categoryLabel(plan) }), severity: "success" }));
      onClose();
    } catch (e) {
      setPlanErr(errText(e));
    }
  });
  const answerLabel = (a: ConvertPreview["answers"][number]) => a.kind === "random" ? t("random")
    : (locale === "en" ? a.en || a.de : a.de || a.en) || (a.kind === "image" ? t("image") : "—");
  const busy = previewState.isLoading || about === undefined;
  return (
    <GuardedDialog open onClose={onClose} fullWidth maxWidth="sm" data-testid="company-convert-dialog">
      <DialogTitle>{t("title")}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ pt: 1 }}>
          <Typography sx={{ fontWeight: 700 }}>{q.textDe ?? q.textEn}</Typography>
          <Alert severity="info">{t(q.suggestedBy ? "hintSuggestion" : "hintAdmin", { name: q.suggestedBy?.name ?? "?" })}</Alert>
          {personAnswers ? (
            <Typography variant="body2" color="text.secondary">{t("personAnswersHint")}</Typography>
          ) : (
            <Box>
              <Typography variant="body2" sx={{ fontWeight: 600, mb: 0.5 }}>{t("aboutLabel")}</Typography>
              <PersonPicker tenant={tenant} suggest={false} answerType="person_name" value={about ?? null} onChange={(p) => setAbout(p)} exclude={[]} testId="company-convert-person" />
              <Typography variant="caption" color="text.secondary" component="div" sx={{ mt: 0.5 }}>{t("aboutHint")}</Typography>
            </Box>
          )}
          <Box data-testid="company-convert-preview">
            <Typography variant="body2" sx={{ fontWeight: 600, mb: 1 }}>{t("previewTitle")}</Typography>
            {busy && !plan && <CircularProgress size={24} />}
            {planErr && <Alert severity="error" data-testid="company-convert-error">{planErr}</Alert>}
            {plan && !planErr && (
              <Box sx={{ p: 1.5, border: 1, borderColor: "divider", borderRadius: 1, opacity: busy ? 0.6 : 1 }}>
                <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", gap: 1, mb: 1 }}>
                  <Chip size="small" color="primary" label={categoryLabel(plan)} data-testid="company-convert-category" />
                  <Chip size="small" variant="outlined" label={t("owner", { name: plan.ownerName })} />
                  {plan.category === "other" && plan.target === "person" && plan.subjectName && <Chip size="small" variant="outlined" label={t("subject", { name: plan.subjectName })} />}
                </Stack>
                <Typography sx={{ fontWeight: 600, mb: 1 }}>{(locale === "en" ? plan.textEn || plan.textDe : plan.textDe || plan.textEn) ?? ""}</Typography>
                <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr", sm: "1fr 1fr" }, gap: 1 }}>
                  {plan.answers.map((a, i) => (
                    <Stack key={i} direction="row" spacing={1} data-testid={a.correct ? "company-convert-correct" : "company-convert-answer"}
                      sx={{ p: 1, borderRadius: 1, border: 1, borderColor: a.correct ? "success.main" : "divider", alignItems: "center", minWidth: 0 }}>
                      {a.correct && <Typography component="span" color="success.main" sx={{ fontWeight: 800 }}>✓</Typography>}
                      {a.personId && <PersonAvatar name={a.de} photo={a.photo ?? null} size={22} />}
                      {a.kind === "image" && a.media && <Avatar src={mediaUrl(a.media)} variant="rounded" alt="" sx={{ width: 28, height: 28 }} />}
                      {a.kind === "random" && <ShuffleRoundedIcon fontSize="small" color="disabled" />}
                      <Typography variant="body2" sx={{ overflowWrap: "anywhere" }}>{answerLabel(a)}</Typography>
                    </Stack>
                  ))}
                </Box>
              </Box>
            )}
          </Box>
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>{tc("cancel")}</Button>
        <Button variant="contained" disabled={!plan || !!planErr || busy || state.isLoading} onClick={submit} data-testid="company-convert-submit">{t("submit")}</Button>
      </DialogActions>
    </GuardedDialog>
  );
}

function QuestionCard({ q, tenant, qlang, onEdit, onDelete, onPurge }: {
  q: CompanyQuestion; tenant?: string; qlang: "de" | "en" | null; onEdit: () => void; onDelete: () => void; onPurge: () => void;
}) {
  const t = useTranslations("company");
  const locale = useLocale();
  const [toggle] = useToggleCompanyQuestionMutation();
  const [restore, restoreState] = useRestoreCompanyQuestionMutation();
  const deleted = q.status === "deleted";
  // converted into an own question by staff: read-only, link to the new question
  const converted = q.status === "converted";
  const [showConverted, setShowConverted] = useState(false);
  const [approve, approveState] = useApproveCompanySuggestionMutation();
  const [rejecting, setRejecting] = useState(false); // reject dialog: a reason for the suggester is required
  const family = useIsFamily();
  const [converting, setConverting] = useState(false);
  const reasonText = useCompanyReason();
  const safe = useSafe();
  const suggestionOpen = q.suggestionStatus === "pending";
  const unplayable = q.options[0] && !q.options[0].available;
  const at = q.answerType;
  const TypeIcon = ANSWER_TYPE_ICONS[at] ?? BusinessRoundedIcon;
  const shown = qlang ?? locale; // single question language: that language, otherwise the UI language
  const text = (o: CompanyQuestion["options"][number]) => (shown === "en" ? o.en || o.de : o.de || o.en) ?? "";
  // Display as in the game; for title/short code also the person behind it (admins only)
  const label = (o: CompanyQuestion["options"][number]) => {
    if (o.mode === "random") return t("modeRandom");
    switch (o.kind) {
      case "user":
      case "person": // family tenants: family person
        if (at === "person_title") return o.title ? `${o.title} (${o.name})` : (o.name ?? "?");
        if (at === "person_code") return o.code ? `${o.code} (${o.name})` : (o.name ?? "?");
        return o.name ?? "?";
      case "department": return o.department ?? "?";
      case "image": return text(o) || t("types.image");
      default: return text(o);
    }
  };
  const statusColor = q.status === "active" ? "success" : q.status === "pending" ? "info" : q.status === "review" || q.status === "ai_error" ? "warning"
    : q.status === "rejected" || q.status === "deleted" ? "error" : q.status === "converted" ? "secondary" : "default";
  return (
    <Card data-testid="company-question" data-status={q.status}>
      <CardContent>
        <Stack direction="row" spacing={1} sx={{ mb: 1, alignItems: "center", flexWrap: "wrap", rowGap: 1 }}>
          <Chip size="small" icon={<BusinessRoundedIcon />} label={t("chip")} color="primary" variant="outlined" />
          <Chip size="small" variant="outlined" icon={<TypeIcon />} label={t(`types.${at}`)} data-testid="company-answer-type" />
          {q.suggestionStatus && (
            <Chip size="small" color="secondary" variant={suggestionOpen ? "filled" : "outlined"} data-testid="company-suggested"
              label={q.suggestedBy?.name ? t("suggestedBy", { name: q.suggestedBy.name }) : t("suggested")} />
          )}
          {unplayable && (
            <Tooltip title={t("unplayableHint")}>
              <Chip size="small" color="warning" icon={<WarningAmberRoundedIcon />} label={t("unplayable")} data-testid="company-unplayable" />
            </Tooltip>
          )}
          <Box sx={{ flex: 1 }} />
          <Chip size="small" color={statusColor} label={t(`status.${q.status}`)}
            icon={q.status === "pending" ? <CircularProgress size={12} color="inherit" /> : undefined} data-testid="company-status" />
        </Stack>
        <Stack direction="row" spacing={2}>
          {q.image && <Box component="img" src={mediaUrl(q.image)} alt="" sx={{ width: 96, height: 96, borderRadius: 1, objectFit: "cover", flexShrink: 0 }} />}
          <Box sx={{ flex: 1, minWidth: 0 }}>
            {qlang ? ( // single question language: no translation line
              <Typography sx={{ fontWeight: 700 }}>{(qlang === "en" ? q.textEn ?? q.textDe : q.textDe ?? q.textEn) ?? "…"}<MatureBadge mature={q.mature} /></Typography>
            ) : (<>
              <Typography sx={{ fontWeight: 700 }}>🇩🇪 {q.textDe ?? "…"}<MatureBadge mature={q.mature} /></Typography>
              <Typography variant="body2" color="text.secondary">🇬🇧 {q.textEn ?? (q.status === "pending" ? t("translating") : "—")}</Typography>
            </>)}
            <Stack direction="row" spacing={0.75} sx={{ mt: 1, flexWrap: "wrap", rowGap: 0.75 }}>
              {q.options.map((o, i) => (
                <Chip key={i} size="small" variant={i === 0 ? "filled" : "outlined"} color={i === 0 ? (o.available ? "success" : "warning") : "default"}
                  avatar={(o.kind === "user" || o.kind === "person") && o.mode === "fixed" ? <PersonAvatar name={o.name} photo={o.photo ?? null} size={20} />
                    : o.kind === "image" && o.media ? <Avatar src={mediaUrl(o.media)} variant="rounded" alt="" /> : undefined}
                  icon={o.mode === "random" ? <ShuffleRoundedIcon /> : undefined}
                  label={`${i === 0 ? "✓ " : ""}${label(o)}${!o.available ? ` (${t("unavailable")})` : ""}`}
                  sx={!o.available ? { textDecoration: "line-through" } : undefined} />
              ))}
            </Stack>
            <Typography variant="caption" color="text.secondary" component="div" sx={{ mt: 1 }} data-testid="company-stats">
              {t("stats", { plays: q.plays, rate: Math.round(q.accuracy * 100), skip: Math.round(q.skipRate * 100) })}
              {" · "}{t("createdAt")}: {new Date(q.createdAt).toLocaleDateString(locale)}
              {!q.suggestedBy && q.createdBy?.name && <span data-testid="company-created-by">{" "}{t("createdByName", { name: q.createdBy.name })}</span>}
            </Typography>
            {deleted && (
              <Typography variant="body2" color="error.main" data-testid="company-purge-at">
                {t("purgeAt", { date: q.purgeAt ? new Date(q.purgeAt).toLocaleDateString(locale) : "—" })}
              </Typography>
            )}
            {!deleted && q.statusReason && q.statusReason !== "admin" && q.status !== "pending" && q.status !== "active" && (
              <Typography variant="body2" color="warning.main">{reasonText(q.statusReason)}</Typography>
            )}
            {q.autoOverlap && <AutoOverlapAdminBox overlap={q.autoOverlap} tenant={tenant} questionId={q.id} />}
            {q.suggestedBy && <QuestionThread tenant={tenant} q={{ ...q, creatorName: q.suggestedBy.name }} />}
          </Box>
        </Stack>
      </CardContent>
      <CardActions sx={{ flexWrap: "wrap" }}>
        {converted ? (<>
          <Box sx={{ flex: 1 }} />
          {q.convertedTo && (
            <Button size="small" startIcon={<OpenInNewRoundedIcon />} onClick={() => setShowConverted(true)} data-testid="company-converted-open">
              {t("convert.openNew")}
            </Button>
          )}
        </>) : deleted ? (<>
          <Box sx={{ flex: 1 }} />
          <Button size="small" variant="outlined" startIcon={<RestoreRoundedIcon />} disabled={restoreState.isLoading} data-testid="company-restore"
            onClick={safe(async () => { await restore({ tenant, id: q.id }).unwrap(); })}>{t("restore")}</Button>
          <Button size="small" color="error" startIcon={<DeleteForeverRoundedIcon />} onClick={onPurge} data-testid="company-purge">{t("purge")}</Button>
        </>) : (<>
        {suggestionOpen ? (<>
          <Button color="success" variant="contained" size="small" disabled={approveState.isLoading || q.status === "pending"} data-testid="company-approve"
            onClick={safe(async () => { await approve({ tenant, id: q.id }).unwrap(); })}>{t("approve")}</Button>
          <Button color="error" size="small" data-testid="company-reject" onClick={() => setRejecting(true)}>{t("reject")}</Button>
        </>) : (
          <FormControlLabel sx={{ ml: 0.5 }} label={t("active")}
            control={<Switch checked={q.status === "active"} disabled={q.status === "pending"} data-testid="company-toggle"
              onChange={safe(async (e: React.ChangeEvent<HTMLInputElement>) => { await toggle({ tenant, id: q.id, active: e.target.checked }).unwrap(); })} />} />
        )}
        <Box sx={{ flex: 1 }} />
        <MatureSwitch tenant={tenant} id={q.id} mature={q.mature} />
        {family && (
          <Tooltip title={t("convert.action")}>
            <IconButton onClick={() => setConverting(true)} data-testid="company-convert"><PersonPinRoundedIcon /></IconButton>
          </Tooltip>
        )}
        <Tooltip title={t("edit")}><IconButton onClick={onEdit} data-testid="company-edit"><EditRoundedIcon /></IconButton></Tooltip>
        <Tooltip title={t("delete")}><IconButton color="error" onClick={onDelete} data-testid="company-delete"><DeleteOutlineRoundedIcon /></IconButton></Tooltip>
        </>)}
      </CardActions>
      {showConverted && q.convertedTo && <QuestionDetail tenant={tenant} id={q.convertedTo} onClose={() => setShowConverted(false)} />}
      {converting && <ConvertDialog q={q} tenant={tenant} onClose={() => setConverting(false)} />}
      {rejecting && <QuestionMessageDialog tenant={tenant} q={{ ...q, creatorName: q.suggestedBy?.name }} action="reject" onClose={() => setRejecting(false)} />}
    </Card>
  );
}

export default function CompanyQuestions({ tenant }: { tenant?: string }) {
  const t = useTranslations("company");
  const tc = useTranslations("common");
  const [filter, setFilter] = useState<CompanyQuestionFilter>("all");
  const [sort, setSort] = useState<CompanyQuestionSort>("status");
  const [dir, setDir] = useState<"asc" | "desc" | undefined>(undefined); // undefined = backend default per sort
  const [search, setSearch] = useState(""); // input value
  const [q, setQ] = useState(""); // debounced search term sent to the API
  const [page, setPage] = useState(1);
  useEffect(() => {
    const h = setTimeout(() => { const v = search.trim(); if (v !== q) { setQ(v); setPage(1); } }, 300);
    return () => clearTimeout(h);
  }, [search, q]);
  const [busy, setBusy] = useState(false);
  const { data, isLoading, isFetching } = useCompanyQuestionsQuery(
    { tenant, status: filter, q, sort, dir, offset: (page - 1) * COMPANY_QUESTIONS_PAGE, limit: COMPANY_QUESTIONS_PAGE },
    { pollingInterval: busy ? 4000 : 30000, skipPollingIfUnfocused: true, refetchOnFocus: true },
  );
  useEffect(() => { setBusy(!!data?.questions.some((x) => x.status === "pending")); }, [data]);
  const pages = data ? Math.max(1, Math.ceil(data.total / COMPANY_QUESTIONS_PAGE)) : 1;
  // e.g. the last question of the last page was deleted → go back to the last existing page
  useEffect(() => { if (data && page > pages) setPage(pages); }, [data, page, pages]);
  const [editing, setEditing] = useState<CompanyQuestion | "new" | null>(null);
  const [deleting, setDeleting] = useState<CompanyQuestion | null>(null);
  const [purging, setPurging] = useState<CompanyQuestion | null>(null);
  const [del, delState] = useDeleteCompanyQuestionMutation();
  const [purge, purgeState] = usePurgeCompanyQuestionMutation();
  const safe = useSafe();
  const { data: opts } = useCompanyEditorOptionsQuery({ tenant, suggest: false });
  const qlang = opts?.questionLang === "de" || opts?.questionLang === "en" ? opts.questionLang : null;
  const effDir = dir ?? companySortDefaultDir(sort);
  const qText = (x: CompanyQuestion | null) => (x ? (qlang === "en" ? x.textEn ?? x.textDe : x.textDe ?? x.textEn) ?? "" : "");
  const deletedView = filter === "deleted";
  const noneAtAll = data && data.counts.all === 0 && !q; // counts.all includes deleted questions
  return (
    <Stack spacing={2}>
      <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ alignItems: { sm: "center" } }}>
        <Typography color="text.secondary" sx={{ flex: 1 }}>
          {qlang ? t("introSingle", { lang: t(`langs.${qlang}`) }) : t("intro")}
        </Typography>
        <Button variant="contained" onClick={() => setEditing("new")} data-testid="company-new">+ {t("new")}</Button>
      </Stack>
      <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ alignItems: { sm: "center" } }}>
        <TextField size="small" placeholder={t("searchPlaceholder")} value={search} onChange={(e) => setSearch(e.target.value)}
          sx={{ flex: 1, minWidth: 0 }} aria-label={tc("search")}
          slotProps={{
            htmlInput: { "data-testid": "company-search" },
            input: { startAdornment: <InputAdornment position="start"><SearchRoundedIcon fontSize="small" /></InputAdornment> },
          }} />
        <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
          <TextField select size="small" label={t("sortLabel")} value={sort} sx={{ flex: 1, minWidth: 170 }}
            onChange={(e) => { setSort(e.target.value as CompanyQuestionSort); setDir(undefined); setPage(1); }}
            slotProps={{ htmlInput: { "data-testid": "company-sort" } }}>
            {COMPANY_QUESTION_SORTS.map((k) => <MenuItem key={k} value={k} data-testid={`company-sort-${k}`}>{t(`sort.${k}`)}</MenuItem>)}
          </TextField>
          <Tooltip title={sort === "status" ? t("sortFixed") : t(effDir === "asc" ? "sortAsc" : "sortDesc")}>
            <span>
              <IconButton size="small" disabled={sort === "status"} data-testid="company-sort-dir" data-dir={effDir}
                aria-label={t(effDir === "asc" ? "sortAsc" : "sortDesc")}
                onClick={() => { setDir(effDir === "asc" ? "desc" : "asc"); setPage(1); }}>
                {effDir === "asc" ? <ArrowUpwardRoundedIcon /> : <ArrowDownwardRoundedIcon />}
              </IconButton>
            </span>
          </Tooltip>
        </Stack>
      </Stack>
      <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1 }} data-testid="company-filter">
        {COMPANY_QUESTION_FILTERS.map((k) => {
          const n = data?.counts?.[k];
          return (
            <Chip key={k} data-testid={`company-filter-${k}`} clickable aria-pressed={filter === k}
              color={filter === k ? (k === "deleted" ? "error" : "primary") : "default"} variant={filter === k ? "filled" : "outlined"}
              label={<>{t(`filter.${k}`)}{n !== undefined && <> (<b data-testid={`company-count-${k}`}>{n}</b>)</>}</>}
              onClick={() => { setFilter(k); setPage(1); }} />
          );
        })}
      </Stack>
      {deletedView && <Alert severity="info" data-testid="company-deleted-info">{t("deletedInfo", { days: DELETED_RETENTION_DAYS })}</Alert>}
      {data && (
        <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
          <Typography variant="body2" color="text.secondary" data-testid="company-total">{t("count", { count: data.total })}</Typography>
          {isFetching && !isLoading && <CircularProgress size={14} />}
        </Stack>
      )}
      {isLoading && <CircularProgress />}
      {data?.questions.length === 0 && <Alert severity="info">{noneAtAll ? t("empty") : t("emptyFilter")}</Alert>}
      {data?.questions.map((x) => (
        <QuestionCard key={x.id} q={x} tenant={tenant} qlang={qlang} onEdit={() => setEditing(x)} onDelete={() => setDeleting(x)} onPurge={() => setPurging(x)} />
      ))}
      {data && data.total > COMPANY_QUESTIONS_PAGE && (
        <Pagination count={pages} page={Math.min(page, pages)} onChange={(_, p) => setPage(p)} siblingCount={0} sx={{ alignSelf: "center" }}
          data-testid="company-pagination" />
      )}
      {editing && <CompanyQuestionEditor key={editing === "new" ? "new" : editing.id} tenant={tenant} q={editing === "new" ? null : editing} onClose={() => setEditing(null)} />}
      <GuardedDialog open={!!deleting} onClose={() => setDeleting(null)}>
        <DialogTitle>{t("deleteTitle")}</DialogTitle>
        <DialogContent>
          <Stack spacing={1.5}>
            <Typography>{t("deleteConfirm", { text: qText(deleting) })}</Typography>
            <Typography color="text.secondary">{t("deleteRestoreHint", { days: DELETED_RETENTION_DAYS })}</Typography>
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setDeleting(null)}>{tc("cancel")}</Button>
          <Button color="error" variant="contained" disabled={delState.isLoading} data-testid="company-delete-confirm"
            onClick={safe(async () => { if (deleting) await del({ tenant, id: deleting.id }).unwrap(); setDeleting(null); })}>{t("delete")}</Button>
        </DialogActions>
      </GuardedDialog>
      <GuardedDialog open={!!purging} onClose={() => setPurging(null)}>
        <DialogTitle>{t("purgeTitle")}</DialogTitle>
        <DialogContent><Alert severity="error">{t("purgeConfirm", { text: qText(purging) })}</Alert></DialogContent>
        <DialogActions>
          <Button onClick={() => setPurging(null)}>{tc("cancel")}</Button>
          <Button color="error" variant="contained" disabled={purgeState.isLoading} data-testid="company-purge-confirm"
            onClick={safe(async () => { if (purging) await purge({ tenant, id: purging.id }).unwrap(); setPurging(null); })}>{t("purge")}</Button>
        </DialogActions>
      </GuardedDialog>
    </Stack>
  );
}
