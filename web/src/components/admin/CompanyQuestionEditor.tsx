"use client";
// Editor for company questions (admins: create/edit, players: suggest).
// Three steps: question → answer type (applies to all 4 answers) → answers (each fixed/random, one correct),
// alongside a live preview styled like the game page.
import GuardedDialog from "@/components/GuardedDialog";
import { useEffect, useMemo, useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, Autocomplete, Box, Button, ButtonBase, Chip, CircularProgress, DialogActions, DialogContent, DialogTitle, IconButton, MenuItem, Paper, Radio, Stack, TextField, ToggleButton, ToggleButtonGroup, Tooltip, Typography, useMediaQuery, useTheme } from "@mui/material";
import BadgeRoundedIcon from "@mui/icons-material/BadgeRounded";
import AccountBoxRoundedIcon from "@mui/icons-material/AccountBoxRounded";
import WorkRoundedIcon from "@mui/icons-material/WorkRounded";
import TagRoundedIcon from "@mui/icons-material/TagRounded";
import ApartmentRoundedIcon from "@mui/icons-material/ApartmentRounded";
import PlaceRoundedIcon from "@mui/icons-material/PlaceRounded";
import ImageRoundedIcon from "@mui/icons-material/ImageRounded";
import NotesRoundedIcon from "@mui/icons-material/NotesRounded";
import ShuffleRoundedIcon from "@mui/icons-material/ShuffleRounded";
import CheckCircleRoundedIcon from "@mui/icons-material/CheckCircleRounded";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import BusinessRoundedIcon from "@mui/icons-material/BusinessRounded";
import { type AutoOverlap, autoOverlapOf, errorCode, isRateLimited, useEligibilityQuery, useMeQuery, useQuestionOverlapMutation, useUploadMutation } from "@/lib/api";
import AutoOverlapNotice from "@/components/AutoOverlapNotice";
import {
  COMPANY_ANSWER_TYPES, type CompanyAnswerInput, type CompanyAnswerType, type CompanyPerson, type CompanyQuestion,
  isPersonType, useCompanyEditorOptionsQuery, useCompanyPeopleQuery, useCreateCompanyQuestionMutation, useSuggestCompanyQuestionMutation,
  useUpdateCompanyQuestionMutation, useUpdateMyCompanySuggestionMutation,
} from "@/lib/manualApi";
import { mediaUrl, useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { useErrorMessage } from "@/lib/useSafe";
import { useIsFamily } from "@/lib/useEdition";
import PersonAvatar from "@/components/PersonAvatar";
import { type ImageEditResult, useImageEditor } from "@/components/ImageEditor";
import EditRoundedIcon from "@mui/icons-material/EditRounded";
import FileDrop from "@/components/FileDrop";
import ConvertToOtherDialog, { convertHref, type KeptAnswers, type SubjectOffer, useDetectSubject } from "@/components/ConvertToOtherDialog";
import { useRouter } from "next/navigation";

/** Icon per answer type (editor, list). */
export const ANSWER_TYPE_ICONS: Record<CompanyAnswerType | "mixed", React.ElementType> = {
  person_name: BadgeRoundedIcon, person_photo: AccountBoxRoundedIcon, person_title: WorkRoundedIcon, person_code: TagRoundedIcon,
  department: ApartmentRoundedIcon, location: PlaceRoundedIcon, image: ImageRoundedIcon, text: NotesRoundedIcon, mixed: NotesRoundedIcon,
};

const DE = /\b(der|die|das|und|wer|wie|was|welche[rsmn]?|ist|hat|mit|im|ein|eine|von|zu|wo|wann|bei|unser[eanrs]?|nicht|für)\b|[äöüß]/gi;
const EN = /\b(the|who|is|has|with|in|a|an|of|to|which|what|where|when|our|at|for|does|did|was)\b/gi;
/** Rough language detection for "Automatic" (the server translates into the other language). */
export const detectLang = (s: string): "de" | "en" => ((s.match(EN)?.length ?? 0) > (s.match(DE)?.length ?? 0) ? "en" : "de");

/** An answer in the editor – holds values for all types so switching the answer type loses nothing. */
interface Row {
  mode: "fixed" | "random";
  person: CompanyPerson | null;
  deptId: string | null;
  location: string;
  media: string | null;
  src: string; // free text or caption in the source language
  alt: string; // optional in the other language (otherwise the AI translates)
  altTouched: boolean; // alt edited manually → kept when the source text changes
}
const emptyRow = (): Row => ({ mode: "fixed", person: null, deptId: null, location: "", media: null, src: "", alt: "", altTouched: false });
const noRandom = (t: CompanyAnswerType) => t === "image" || t === "text";

export function useCompanyCodeMessage() {
  const t = useTranslations("company.errors");
  // too_many_suggestions, ai_quota … are also in company.errors
  const errMsg = useErrorMessage();
  return (e: unknown) => {
    const c = errorCode(e);
    return c && t.has(c) ? t(c) : errMsg(e);
  };
}

/** Rows from a stored question (legacy "mixed" → free text, people by their name). */
function rowsFromQuestion(q: CompanyQuestion): Row[] {
  const other = q.sourceLang === "en" ? "de" : "en";
  return q.options.map((o) => {
    const r = emptyRow();
    if (o.mode === "random") return { ...r, mode: q.answerType === "mixed" ? "fixed" : "random" };
    const src = (q.sourceLang === "en" ? o.en : o.de) ?? "";
    const alt = (other === "en" ? o.en : o.de) ?? "";
    switch (o.kind) {
      case "user":
      case "person": // family tenants: family person (incl. persons without login)
        if (q.answerType === "mixed") return { ...r, src: o.name ?? "" };
        return { ...r, person: o.ref ? { id: o.ref, name: o.name ?? "?", photo: o.photo ?? null, title: o.title, code: o.code } : null };
      case "department": return { ...r, deptId: o.ref ?? null };
      case "location": return { ...r, location: o.de || o.en || "" };
      case "image": return { ...r, media: o.media ?? null, src, alt };
      default: return { ...r, src: src || alt, alt: src ? alt : "" };
    }
  });
}

/** Person search via the editor endpoint (only people with the answer type's attribute). */
export function PersonPicker({ tenant, suggest, answerType, value, onChange, exclude, testId }: {
  tenant?: string; suggest: boolean; answerType: CompanyAnswerType; value: CompanyPerson | null; onChange: (p: CompanyPerson | null) => void;
  exclude: string[]; testId: string;
}) {
  const t = useTranslations("company");
  const [input, setInput] = useState("");
  const [q, setQ] = useState("");
  useEffect(() => { const id = setTimeout(() => setQ(input), 200); return () => clearTimeout(id); }, [input]);
  const tc = useTranslations("common");
  // Suggestion (players): search only from 2 characters and limited per hour; admins see a list immediately
  const tooShort = suggest && q.trim().length < 2;
  const { data, isFetching, error } = useCompanyPeopleQuery({ tenant, suggest, q, answerType }, { skip: tooShort });
  const options = tooShort ? [] : (data?.people ?? []).filter((p) => !exclude.includes(p.id) || p.id === value?.id);
  const detail = (p: CompanyPerson) => answerType === "person_title" ? p.title : answerType === "person_code" ? [p.code, p.department].filter(Boolean).join(" · ")
    : [p.title, p.department].filter(Boolean).join(" · ");
  return (
    <Autocomplete size="small" fullWidth value={value} options={options} loading={isFetching} filterOptions={(x) => x}
      noOptionsText={tooShort ? tc("minChars") : isRateLimited(error) ? tc("lookupLimited") : undefined}
      onChange={(_, v) => onChange(v)} onInputChange={(_, v, reason) => { if (reason === "input") setInput(v); }}
      getOptionLabel={(p) => p.name} isOptionEqualToValue={(a, b) => a.id === b.id}
      renderOption={(props, p) => (
        <li {...props} key={p.id}>
          <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
            <PersonAvatar name={p.name} photo={p.photo} size={answerType === "person_photo" ? 40 : 28} />
            <Box sx={{ minWidth: 0 }}>
              <Typography variant="body2">{p.name}</Typography>
              <Typography variant="caption" color="text.secondary">{detail(p)}</Typography>
            </Box>
          </Stack>
        </li>
      )}
      renderInput={(p) => <TextField {...p} label={t("pickPerson")}
        slotProps={{ input: { ...p.InputProps, startAdornment: value ? <PersonAvatar name={value.name} photo={value.photo} size={24} sx={{ ml: 0.5 }} /> : p.InputProps.startAdornment },
          htmlInput: { ...p.inputProps, "data-testid": testId } }} />} />
  );
}

/** Small image upload with preview (drag & drop / paste via FileDrop). */
/** square: answer image (square tiles in the game) → fixed 1:1 crop; otherwise the free crop is shown as is. */
function ImageField({ value, onChange, upload, busy, label, testId, size = 96, square, tenant }: {
  value: string | null; onChange: (key: string | null) => void; upload: (r: ImageEditResult) => Promise<string | null>; busy: boolean; label: string;
  testId: string; size?: number; square?: boolean; tenant?: string;
}) {
  const t = useTranslations("company");
  const tc = useTranslations("common");
  const { editor, edit, editKey } = useImageEditor(tenant);
  // every image goes through the editor (zoom, crop, rotate) before the upload; "Bearbeiten" starts again from the
  // kept original with the previous crop
  const eo = square ? { ratio: "1:1" as const } : {};
  const put = async (r: ImageEditResult | null) => { if (r) { const k = await upload(r); if (k) onChange(k); } };
  const onFile = async (f?: File) => { if (f) await put(await edit(f, eo)); };
  const onEdit = async () => { if (value) await put(await editKey(value, eo)); };
  return (
    <>
    {editor}
    <FileDrop onFile={(f) => void onFile(f)} testId={`${testId}-drop`} sx={{ width: "100%" }}>
      <Stack direction="row" spacing={1.5} sx={{ alignItems: "center" }}>
        {value ? (
          <Box sx={{ position: "relative", flexShrink: 0 }}>
            <Box component="img" src={mediaUrl(value)} alt="" data-testid={`${testId}-preview`}
              sx={{ height: size, width: square ? size : "auto", maxWidth: square ? size : size * 2, objectFit: "contain", borderRadius: 1, display: "block",
                border: 1, borderColor: "divider" }} />
            <IconButton size="small" onClick={() => onChange(null)} aria-label={t("imageRemove")}
              sx={{ position: "absolute", top: -10, right: -10, bgcolor: "background.paper", boxShadow: 1, "&:hover": { bgcolor: "background.paper" } }}>
              <CloseRoundedIcon fontSize="small" />
            </IconButton>
          </Box>
        ) : (
          <Box sx={{ width: size, height: size, borderRadius: 2, border: 2, borderStyle: "dashed", borderColor: "divider", display: "grid", placeItems: "center",
            color: "text.disabled", flexShrink: 0 }}>
            {busy ? <CircularProgress size={20} /> : <ImageRoundedIcon />}
          </Box>
        )}
        <Stack spacing={0.5} sx={{ minWidth: 0 }}>
          <Button component="label" variant="outlined" size="small" startIcon={<ImageRoundedIcon />} sx={{ alignSelf: "flex-start" }}>
            {label}
            <input hidden type="file" accept="image/jpeg,image/png,image/webp" data-testid={testId}
              onChange={(e) => { void onFile(e.target.files?.[0]); e.target.value = ""; }} />
          </Button>
          {value && (
            <Button size="small" startIcon={<EditRoundedIcon />} onClick={() => void onEdit()} disabled={busy} sx={{ alignSelf: "flex-start" }}
              data-testid={`${testId}-edit`}>
              {t("imageEdit")}
            </Button>
          )}
          <Typography variant="caption" color="text.secondary">{tc("dropHint")}</Typography>
        </Stack>
      </Stack>
    </FileDrop>
    </>
  );
}

function StepHeader({ n, title, hint }: { n: number; title: string; hint?: string }) {
  return (
    <Stack direction="row" spacing={1.25} sx={{ alignItems: "center", mb: 1.5 }}>
      <Box sx={{ width: 28, height: 28, borderRadius: "50%", bgcolor: "primary.main", color: "primary.contrastText", display: "grid", placeItems: "center",
        fontWeight: 800, fontSize: 14, flexShrink: 0 }}>{n}</Box>
      <Box>
        <Typography sx={{ fontWeight: 700, lineHeight: 1.2 }}>{title}</Typography>
        {hint && <Typography variant="caption" color="text.secondary">{hint}</Typography>}
      </Box>
    </Stack>
  );
}

/** Display of an answer in the preview (null = still empty). */
interface PreviewOption { label?: string; image?: string | null; random: boolean; correct: boolean; missing: boolean }

function Preview({ text, image, answerType, options }: { text: string; image: string | null; answerType: CompanyAnswerType; options: PreviewOption[] }) {
  const t = useTranslations("company");
  const tp = useTranslations("play");
  const tiles = answerType === "person_photo" || answerType === "image";
  const withAvatar = answerType === "person_name";
  return (
    <Stack spacing={1.5} data-testid="company-preview">
      <Chip icon={<BusinessRoundedIcon />} size="small" color="primary" variant="outlined" label={tp("company")} sx={{ alignSelf: "flex-start" }} />
      <Paper variant="outlined" sx={{ p: 2, borderRadius: "18px" }}>
        {image && (
          <Box sx={{ display: "flex", justifyContent: "center", mb: 1.5 }}>
            <Box component="img" src={mediaUrl(image)} alt="" sx={{ maxWidth: "100%", maxHeight: 140, borderRadius: "12px", objectFit: "cover" }} />
          </Box>
        )}
        <Typography variant="h6" sx={{ textAlign: "center", fontSize: "1.1rem", color: text ? "text.primary" : "text.disabled", overflowWrap: "anywhere" }}>
          {text || t("previewQuestion")}
        </Typography>
      </Paper>
      <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1, maxWidth: tiles ? 320 : undefined, mx: tiles ? "auto" : undefined, width: "100%" }}>
        {options.map((o, i) => {
          const border = { border: 2, borderColor: o.correct ? "success.main" : "divider", borderRadius: "14px" };
          const placeholder = o.random ? <ShuffleRoundedIcon /> : <Typography variant="caption">{t("previewMissing")}</Typography>;
          if (tiles) {
            return (
              <Box key={i} sx={{ ...border, overflow: "hidden", position: "relative", bgcolor: "background.paper" }}>
                <Box sx={{ aspectRatio: "1 / 1", display: "grid", placeItems: "center", color: "text.disabled", bgcolor: o.image ? undefined : "action.hover" }}>
                  {o.image ? <Box component="img" src={mediaUrl(o.image)} alt="" sx={{ width: "100%", height: "100%", objectFit: "cover", display: "block" }} />
                    : <Stack sx={{ alignItems: "center" }}>{placeholder}{o.random && <Typography variant="caption">{t("previewRandom")}</Typography>}</Stack>}
                </Box>
                {o.label && <Typography variant="caption" sx={{ display: "block", px: 0.75, py: 0.5, fontWeight: 600, textAlign: "center" }} noWrap>{o.label}</Typography>}
                {o.correct && <CheckCircleRoundedIcon color="success" sx={{ position: "absolute", top: 4, right: 4, bgcolor: "background.paper", borderRadius: "50%" }} />}
              </Box>
            );
          }
          return (
            <Stack key={i} direction="row" spacing={1} sx={{ ...border, alignItems: "center", p: 1, minHeight: 48, bgcolor: "background.paper", minWidth: 0 }}>
              {withAvatar && !o.random ? <PersonAvatar name={o.label} photo={o.image} size={28} />
                : <Box sx={{ width: 24, height: 24, borderRadius: "50%", bgcolor: "action.hover", display: "grid", placeItems: "center", fontWeight: 800, fontSize: 12,
                  flexShrink: 0, color: "text.secondary" }}>{o.random ? <ShuffleRoundedIcon sx={{ fontSize: 14 }} /> : i + 1}</Box>}
              <Typography variant="body2" sx={{ fontWeight: 600, flex: 1, minWidth: 0, overflowWrap: "anywhere",
                color: o.random || o.missing ? "text.disabled" : "text.primary", fontStyle: o.random ? "italic" : undefined }}>
                {o.random ? t("previewRandom") : o.missing ? t("previewMissing") : o.label}
              </Typography>
              {o.correct && <CheckCircleRoundedIcon color="success" fontSize="small" />}
            </Stack>
          );
        })}
      </Box>
      <Typography variant="caption" color="text.secondary">{t("previewHint")}</Typography>
    </Stack>
  );
}

/**
 * Editor for company questions. mode="admin": create/edit in the admin area; mode="suggest": suggestion by a player
 * (endpoints without admin rights, then a thank-you instead of closing).
 */
export function CompanyQuestionEditor({ tenant, q, onClose, mode = "admin", onConvertToOther }: {
  tenant?: string; q: CompanyQuestion | null; onClose: () => void; mode?: "admin" | "suggest";
  /** Family suggestions about one person: convert in place (create page); without it the editor navigates to /create. */
  onConvertToOther?: (offer: SubjectOffer, text: string, lang: string, kept?: KeptAnswers | null) => void;
}) {
  const suggest = mode === "suggest";
  const t = useTranslations("company");
  const tc = useTranslations("common");
  const theme = useTheme();
  const small = useMediaQuery(theme.breakpoints.down("md"));
  const codeMsg = useCompanyCodeMessage();
  const { data: opts } = useCompanyEditorOptionsQuery({ tenant, suggest });
  const family = useIsFamily();
  const [suggestQuestion, suggestState] = useSuggestCompanyQuestionMutation();
  const [updateSuggestion, updateSuggestionState] = useUpdateMyCompanySuggestionMutation();
  const editSuggestion = suggest && !!q; // the player edits an own suggestion (my-questions page)
  const dispatch = useAppDispatch();
  const [create, createState] = useCreateCompanyQuestionMutation();
  const [update, updateState] = useUpdateCompanyQuestionMutation();
  const [upload, uploadState] = useUploadMutation();
  const [thanks, setThanks] = useState(false);
  // family suggestions: AI subject detection before submitting → offer an "about someone else" question instead
  // (only for players who can create an own question right now; the check never blocks)
  const router = useRouter();
  const detectSubject = useDetectSubject();
  const canDetect = suggest && family;
  const { data: me } = useMeQuery(undefined, { skip: !canDetect });
  const { data: elig } = useEligibilityQuery(undefined, { skip: !canDetect });
  const convertible = canDetect && !q && !!elig?.canCreate && !elig.guest && !me?.user.userOptOut;
  const [offer, setOffer] = useState<SubjectOffer | null>(null);
  const [detecting, setDetecting] = useState(false);
  const legacy = q?.answerType === "mixed";

  const [text, setText] = useState(q ? ((q.sourceLang === "en" ? q.textEn : q.textDe) ?? q.textDe ?? q.textEn ?? "") : "");
  const [langMode, setLangMode] = useState<"auto" | "de" | "en">(q ? q.sourceLang : "auto");
  const [imageKey, setImageKey] = useState<string | null>(q?.image ?? null);
  const [answerType, setAnswerType] = useState<CompanyAnswerType>(q ? (q.answerType === "mixed" ? "text" : q.answerType) : "person_name");
  const [rows, setRows] = useState<Row[]>(() => (q ? rowsFromQuestion(q) : [emptyRow(), emptyRow(), emptyRow(), emptyRow()]));
  const [correct, setCorrect] = useState(0);
  const [err, setErr] = useState<string | null>(null);
  // suggestions: duplicate of an automatic question type (backend autooverlap.go) – preflight when leaving the text
  // field, 422 auto_overlap on submit; a soft warning can be confirmed for the current text
  const [overlap, setOverlap] = useState<AutoOverlap | null>(null);
  const [overlapOk, setOverlapOk] = useState(false);
  const [checkOverlap] = useQuestionOverlapMutation();
  const changeText = (v: string) => { setText(v); setOverlap(null); setOverlapOk(false); };
  const preflight = async () => {
    if (!suggest || overlapOk || text.trim().length < 8) return;
    const res = await checkOverlap({ category: "company", text: text.trim() }).unwrap().catch(() => null);
    setOverlap(res?.overlap ?? null);
  };
  // tenant with a single question language: fixed language, no translation fields (the server never translates)
  const qlang = opts?.questionLang === "de" || opts?.questionLang === "en" ? opts.questionLang : null;
  const lang = qlang ?? (langMode === "auto" ? detectLang(text) : langMode);
  const other = lang === "de" ? "en" : "de";
  const setRow = (i: number, patch: Partial<Row>) => setRows((r) => r.map((x, j) => (j === i ? { ...x, ...patch } : x)));

  // answer types come from the server (family tenants: no departments/short codes) – fallback while loading
  const types = (opts?.answerTypes ?? COMPANY_ANSWER_TYPES.filter((x) => x !== "person_code" && (!family || x !== "department")))
    .concat(answerType === "person_code" && opts && !opts.shortcodes ? ["person_code"] : []);
  const depts = opts?.departments ?? [];
  const deptName = (id: string | null) => depts.find((d) => d.id === id)?.name;

  const chooseType = (at: CompanyAnswerType) => {
    // Free text and caption are different things → clear when switching between image and other types
    const resetText = (at === "image") !== (answerType === "image");
    setAnswerType(at);
    setRows((r) => r.map((x) => ({ ...x, ...(noRandom(at) ? { mode: "fixed" as const } : {}), ...(resetText ? { src: "", alt: "", altTouched: false } : {}) })));
  };

  /** Display value of a fixed answer for preview and duplicate check ("" = missing). */
  const display = (r: Row): { label: string; image?: string | null; key: string } => {
    switch (answerType) {
      case "person_name": return { label: r.person?.name ?? "", image: r.person?.photo, key: r.person ? `p:${r.person.name.trim().toLowerCase()}` : "" };
      case "person_photo": return { label: "", image: r.person?.photo, key: r.person?.photo ? `p:${r.person.photo}` : "" };
      case "person_title": return { label: r.person?.title ?? "", key: r.person?.title ? `t:${r.person.title.trim().toLowerCase()}` : "" };
      case "person_code": return { label: r.person?.code ?? "", key: r.person?.code ? `c:${r.person.code}` : "" };
      case "department": { const n = deptName(r.deptId) ?? ""; return { label: n, key: n ? `d:${n.toLowerCase()}` : "" }; }
      case "location": return { label: r.location.trim(), key: r.location.trim() ? `l:${r.location.trim().toLowerCase()}` : "" };
      case "image": return { label: r.src.trim(), image: r.media, key: r.media ? `i:${r.media}` : "" };
      default: return { label: r.src.trim(), key: r.src.trim() ? `x:${r.src.trim().toLowerCase()}` : "" };
    }
  };

  const problems = useMemo(() => {
    const p: string[] = [];
    const len = text.trim().length;
    if (len < 8 || len > 300) p.push("text_length");
    if (answerType === "person_code" && opts && !opts.shortcodes) p.push("shortcodes_disabled");
    const keys: string[] = [];
    rows.forEach((r, i) => {
      if (r.mode === "random") {
        if (i === correct) p.push("correct_must_be_fixed");
        if (noRandom(answerType)) p.push("random_not_allowed");
        return;
      }
      if (isPersonType(answerType)) {
        if (!r.person) p.push("answer_user");
        else if (answerType === "person_photo" && !r.person.photo) p.push("no_photo");
        else if (answerType === "person_title" && !r.person.title) p.push("no_title");
        else if (answerType === "person_code" && !r.person.code) p.push("no_code");
      } else if (answerType === "department" && !r.deptId) p.push("answer_department");
      else if (answerType === "location" && (!r.location.trim() || r.location.trim().length > 80)) p.push("answer_length");
      else if (answerType === "image" && !r.media) p.push("answer_image");
      else if (answerType === "text" && (!r.src.trim() || r.src.trim().length > 80)) p.push("answer_length");
      const k = display(r).key;
      if (k) keys.push(k);
    });
    if (new Set(keys).size !== keys.length) p.push("duplicate_option");
    return Array.from(new Set(p));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text, rows, correct, answerType, opts]);

  const doUpload = async (r: ImageEditResult): Promise<string | null> => {
    setErr(null);
    try {
      return (await upload({ file: r.file, original: r.original, edit: r.edit, tenant: suggest ? undefined : tenant }).unwrap()).key;
    } catch (e) {
      setErr(codeMsg(e));
      return null;
    }
  };

  const submit = async (confirmOverlap = overlapOk, skipDetect = false) => {
    setErr(null);
    if (convertible && !skipDetect) {
      setDetecting(true);
      const options = rows.map((r) => display(r).label).filter(Boolean);
      const found = await detectSubject({ text: text.trim(), lang, options });
      setDetecting(false);
      if (found && found.personId !== me?.family?.personId) { setOffer(found); return; }
    }
    setOffer(null);
    const answers: CompanyAnswerInput[] = rows.map((r) => {
      if (r.mode === "random") return { mode: "random" };
      const withLang = (src: string, alt: string) => ({ [lang]: src.trim(), [other]: qlang ? "" : alt.trim() }) as { de: string; en: string };
      if (isPersonType(answerType)) return { mode: "fixed", ref: r.person!.id };
      if (answerType === "department") return { mode: "fixed", ref: r.deptId! };
      if (answerType === "location") return { mode: "fixed", location: r.location.trim() };
      if (answerType === "image") return { mode: "fixed", media: r.media!, ...withLang(r.src, r.alt) };
      return { mode: "fixed", ...withLang(r.src, r.alt) };
    });
    const body = { lang, text: text.trim(), imageKey, answerType, answers, correctIndex: correct };
    try {
      if (editSuggestion) {
        await updateSuggestion({ id: q.id, body: { ...body, confirmOverlap } }).unwrap();
        dispatch(pushToast({ message: t("suggestEditSaved"), severity: "success" }));
        onClose();
        return;
      }
      if (suggest) { await suggestQuestion({ ...body, confirmOverlap }).unwrap(); setThanks(true); return; }
      if (q) await update({ tenant, id: q.id, body }).unwrap();
      else await create({ tenant, body }).unwrap();
      onClose();
    } catch (e) {
      const ov = autoOverlapOf(e);
      if (ov) {
        setOverlap(ov);
        return;
      }
      setErr(codeMsg(e));
    }
  };

  const preview: PreviewOption[] = rows.map((r, i) => {
    const d = display(r);
    return { label: d.label, image: d.image, random: r.mode === "random", correct: i === correct, missing: r.mode === "fixed" && !d.key };
  });
  const pickedIds = rows.map((r) => r.person?.id).filter(Boolean) as string[];
  const langName = (l: string) => t(`langs.${l}`);
  const busy = createState.isLoading || updateState.isLoading || uploadState.isLoading || suggestState.isLoading || updateSuggestionState.isLoading || detecting;
  // non-person, non-image answers (text, residence, profession) stay as the free-text answers of a question about the
  // person (mode text); person answers become the wrong answers' pool of a question with the person as the answer
  const kept: KeptAnswers | null = (isPersonType(answerType) && answerType !== "person_title") || answerType === "image" ? null
    : { answers: rows.map((r) => (r.mode === "random" ? "" : display(r).label)), correctIndex: correct };
  const convert = () => {
    if (!offer) return;
    if (onConvertToOther) onConvertToOther(offer, text.trim(), lang, kept);
    else { onClose(); router.push(convertHref(offer, text.trim(), lang, kept)); }
  };
  // image captions are dropped when converting into a question with the person as the answer
  const dropsAnswers = !kept && rows.some((r) => !!(r.src.trim() || r.location.trim()));
  const touched = !!text.trim() || rows.some((r) => r.person || r.deptId || r.location || r.media || r.src);

  if (thanks) {
    return (
      <GuardedDialog open onClose={onClose} fullWidth maxWidth="xs" data-testid="suggest-thanks">
        <DialogTitle>{t("suggestThanksTitle")}</DialogTitle>
        <DialogContent><Typography>{t("suggestThanks")}</Typography></DialogContent>
        <DialogActions><Button variant="contained" onClick={onClose}>OK</Button></DialogActions>
      </GuardedDialog>
    );
  }

  const valueEditor = (r: Row, i: number) => {
    if (r.mode === "random") {
      return (
        <Stack direction="row" spacing={1} sx={{ alignItems: "center", color: "text.secondary", minHeight: 40 }}>
          <ShuffleRoundedIcon fontSize="small" />
          <Typography variant="body2">{t(`randomHints.${answerType}`)}</Typography>
        </Stack>
      );
    }
    if (isPersonType(answerType)) {
      const p = r.person;
      const hint = !p ? null : answerType === "person_title" ? (p.title ? t("showsTitle", { value: p.title }) : t("errors.no_title"))
        : answerType === "person_code" ? (p.code ? t("showsCode", { value: p.code }) : t("errors.no_code"))
          : answerType === "person_photo" ? (p.photo ? t("showsPhoto") : t("errors.no_photo")) : null;
      const bad = !!p && ((answerType === "person_title" && !p.title) || (answerType === "person_code" && !p.code) || (answerType === "person_photo" && !p.photo));
      return (
        <Stack spacing={0.5}>
          <PersonPicker tenant={tenant} suggest={suggest} answerType={answerType} value={p} onChange={(v) => setRow(i, { person: v })}
            exclude={pickedIds} testId={`company-person-${i}`} />
          {hint && <Typography variant="caption" color={bad ? "error" : "text.secondary"} sx={{ pl: 1.5 }}>{hint}</Typography>}
        </Stack>
      );
    }
    if (answerType === "department") {
      const value = depts.find((d) => d.id === r.deptId) ?? null;
      return (
        <Autocomplete size="small" fullWidth options={depts} value={value} onChange={(_, v) => setRow(i, { deptId: v?.id ?? null })}
          getOptionLabel={(d) => d.name} isOptionEqualToValue={(a, b) => a.id === b.id}
          getOptionDisabled={(d) => rows.some((x, j) => j !== i && x.mode === "fixed" && x.deptId === d.id)}
          renderOption={(props, d) => (
            <li {...props} key={d.id}>
              <Stack direction="row" sx={{ width: "100%", justifyContent: "space-between", gap: 1 }}>
                <span>{d.name}</span><Typography variant="caption" color="text.secondary">{t("people", { count: d.people })}</Typography>
              </Stack>
            </li>
          )}
          renderInput={(p) => <TextField {...p} label={t("pickDepartment")} slotProps={{ htmlInput: { ...p.inputProps, "data-testid": `company-dept-${i}` } }} />} />
      );
    }
    if (answerType === "location") {
      return (
        <Autocomplete size="small" fullWidth freeSolo options={(opts?.locations ?? []).map((l) => l.name)} value={r.location || null}
          onChange={(_, v) => setRow(i, { location: v ?? "" })} onInputChange={(_, v, reason) => { if (reason === "input") setRow(i, { location: v }); }}
          renderInput={(p) => <TextField {...p} label={t("pickLocation")}
            slotProps={{ htmlInput: { ...p.inputProps, maxLength: 80, "data-testid": `company-location-${i}` } }} />} />
      );
    }
    const langFields = (labelSrc: string, labelAlt: string, testId: string) => (
      <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ flex: 1, width: "100%" }}>
        <TextField size="small" fullWidth label={labelSrc} value={r.src}
          onChange={(e) => setRow(i, { src: e.target.value, ...(r.altTouched ? {} : { alt: "" }) })}
          slotProps={{ htmlInput: { maxLength: 80, "data-testid": testId } }} />
        {!qlang && <TextField size="small" fullWidth label={labelAlt} value={r.alt} disabled={answerType === "image" && !r.src.trim()}
          onChange={(e) => setRow(i, { alt: e.target.value, altTouched: true })}
          slotProps={{ htmlInput: { maxLength: 80, "data-testid": `${testId}-alt` } }} />}
      </Stack>
    );
    if (answerType === "image") {
      return (
        <Stack spacing={1}>
          <ImageField value={r.media} onChange={(k) => setRow(i, { media: k })} upload={doUpload} busy={uploadState.isLoading} square
            tenant={suggest ? undefined : tenant}
            label={t("imageAnswerUpload")} testId={`company-image-${i}`} size={84} />
          {langFields(t("caption", { lang: langName(lang) }), t("translationOptional", { lang: langName(other) }), `company-caption-${i}`)}
        </Stack>
      );
    }
    return langFields(t("answerLang", { lang: langName(lang) }), t("translationOptional", { lang: langName(other) }), `company-answer-${i}`);
  };

  return (
    <GuardedDialog open onClose={onClose} fullWidth maxWidth="lg" fullScreen={small} data-testid="company-editor">
      <DialogTitle sx={{ display: "flex", alignItems: "center", gap: 1 }}>
        <BusinessRoundedIcon color="primary" />
        <Box sx={{ flex: 1 }}>{suggest ? t("suggestTitle") : q ? t("editTitle") : t("newTitle")}</Box>
        <IconButton onClick={onClose} aria-label={tc("cancel")}><CloseRoundedIcon /></IconButton>
      </DialogTitle>
      <DialogContent dividers>
        <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr", md: "minmax(0, 1fr) 340px" }, gap: 3, alignItems: "start" }}>
          <Stack spacing={3} sx={{ minWidth: 0 }}>
            {suggest && <Alert severity="info" variant="outlined">{t("suggestIntro")}</Alert>}
            {legacy && <Alert severity="warning" variant="outlined" data-testid="company-legacy">{t("legacyMixed")}</Alert>}

            {/* 1 · Question */}
            <Box>
              <StepHeader n={1} title={t("step1")} />
              <Stack spacing={1.5}>
                <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5}>
                  <TextField label={t("text")} value={text} onChange={(e) => changeText(e.target.value)} onBlur={() => void preflight()} multiline minRows={2} fullWidth
                    helperText={`${text.trim().length}/300 · ${t("textHint")}`} error={text.length > 0 && problems.includes("text_length")}
                    slotProps={{ htmlInput: { maxLength: 300, "data-testid": "company-text" } }} />
                  {qlang ? (
                    <TextField label={t("lang")} value={langName(qlang)} disabled sx={{ minWidth: 170 }} helperText={t("langFixed")}
                      slotProps={{ htmlInput: { "data-testid": "company-lang-fixed" } }} />
                  ) : (
                  <TextField select label={t("lang")} value={langMode} onChange={(e) => setLangMode(e.target.value as typeof langMode)} sx={{ minWidth: 170 }}
                    helperText={langMode === "auto" && text.trim() ? t("langDetected", { lang: langName(lang) }) : t("langHint")}>
                    <MenuItem value="auto">{t("langAuto")}</MenuItem>
                    <MenuItem value="de">{t("langs.de")}</MenuItem>
                    <MenuItem value="en">{t("langs.en")}</MenuItem>
                  </TextField>)}
                </Stack>
                <Box>
                  <Typography variant="body2" sx={{ fontWeight: 600, mb: 0.75 }}>{t("image")}</Typography>
                  <ImageField value={imageKey} onChange={setImageKey} upload={doUpload} busy={uploadState.isLoading} label={t("imageUpload")} testId="company-question-image"
                    tenant={suggest ? undefined : tenant} />
                </Box>
              </Stack>
            </Box>

            {/* 2 · Answer type */}
            <Box>
              <StepHeader n={2} title={t("step2")} hint={t("step2Hint")} />
              <Box role="radiogroup" aria-label={t("step2")} sx={{ display: "grid", gridTemplateColumns: { xs: "repeat(2, minmax(0, 1fr))", sm: "repeat(4, minmax(0, 1fr))" }, gap: 1 }}>
                {types.map((at) => {
                  const Icon = ANSWER_TYPE_ICONS[at];
                  const on = at === answerType;
                  return (
                    <ButtonBase key={at} role="radio" aria-checked={on} onClick={() => chooseType(at)} data-testid={`company-type-${at}`}
                      sx={{ flexDirection: "column", alignItems: "flex-start", textAlign: "left", p: 1.25, borderRadius: "14px", border: 2, gap: 0.5,
                        borderColor: on ? "primary.main" : "divider", bgcolor: on ? "rgba(var(--mui-palette-primary-mainChannel) / 0.08)" : "background.paper",
                        transition: "all .15s", "&:hover": { borderColor: on ? "primary.main" : "text.secondary" } }}>
                      <Icon color={on ? "primary" : "action"} />
                      <Typography variant="body2" sx={{ fontWeight: 700, lineHeight: 1.2 }}>{t(`types.${at}`)}</Typography>
                      <Typography variant="caption" color="text.secondary" sx={{ lineHeight: 1.25 }}>{t(`typeHints.${at}`)}</Typography>
                    </ButtonBase>
                  );
                })}
              </Box>
            </Box>

            {/* 3 · Answers */}
            <Box>
              <StepHeader n={3} title={t("step3")} hint={noRandom(answerType) ? t("answersHintFixed") : t("answersHint")} />
              <Stack spacing={1.25}>
                {rows.map((r, i) => {
                  const isCorrect = correct === i;
                  return (
                    <Paper key={i} variant="outlined" data-testid={`company-row-${i}`}
                      sx={{ p: 1.25, borderRadius: "16px", borderWidth: 2, borderColor: isCorrect ? "success.main" : "divider",
                        bgcolor: isCorrect ? "rgba(var(--mui-palette-success-mainChannel) / 0.06)" : undefined }}>
                      <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1, flexWrap: "wrap", rowGap: 0.5 }}>
                        <Tooltip title={r.mode === "random" ? t("randomNotCorrect") : t("markCorrect")}>
                          <span>
                            <Radio size="small" checked={isCorrect} disabled={r.mode === "random"} color="success" onChange={() => setCorrect(i)} sx={{ p: 0.5 }}
                              slotProps={{ input: { "aria-label": t("markCorrect") } }} data-testid={`company-correct-${i}`} />
                          </span>
                        </Tooltip>
                        <Typography variant="body2" sx={{ fontWeight: 700 }}>{t("answerN", { n: i + 1 })}</Typography>
                        {isCorrect
                          ? <Chip size="small" color="success" icon={<CheckCircleRoundedIcon />} label={t("correct")} />
                          : <Chip size="small" variant="outlined" label={t("wrong")} onClick={r.mode === "fixed" ? () => setCorrect(i) : undefined} />}
                        <Box sx={{ flex: 1 }} />
                        <Tooltip title={noRandom(answerType) ? t("randomNotAvailable") : isCorrect ? t("randomNotCorrect") : ""}>
                          <span>
                            <ToggleButtonGroup size="small" exclusive value={r.mode} onChange={(_, v) => { if (v) setRow(i, { mode: v }); }}
                              disabled={noRandom(answerType) || isCorrect} data-testid={`company-mode-${i}`}>
                              <ToggleButton value="fixed" sx={{ px: 1.25, py: 0.25 }}>{t("modeFixed")}</ToggleButton>
                              <ToggleButton value="random" sx={{ px: 1.25, py: 0.25 }} data-testid={`company-random-${i}`}>
                                <ShuffleRoundedIcon sx={{ fontSize: 16, mr: 0.5 }} />{t("modeRandom")}
                              </ToggleButton>
                            </ToggleButtonGroup>
                          </span>
                        </Tooltip>
                      </Stack>
                      {valueEditor(r, i)}
                    </Paper>
                  );
                })}
              </Stack>
            </Box>
            {problems.length > 0 && touched && (
              <Alert severity="info" data-testid="company-problems">{problems.map((p) => t(`errors.${p}`)).join(" · ")}</Alert>
            )}
            {q && !suggest && <Alert severity="info" variant="outlined">{t("editHint")}</Alert>}
            {editSuggestion && <Alert severity="info" variant="outlined" data-testid="suggest-edit-hint">{t("suggestEditHint")}</Alert>}
            {suggest && overlap && (
              <AutoOverlapNotice overlap={overlap} questionLang={lang} suggestion onUseSuggestion={changeText}
                onConfirm={() => { setOverlapOk(true); setOverlap(null); void submit(true); }} />
            )}
            {err && <Alert severity="error" data-testid="company-error">{err}</Alert>}
          </Stack>

          {/* Preview (desktop: sticky on the right, mobile: below) */}
          <Box sx={{ position: { md: "sticky" }, top: { md: 0 } }}>
            <Typography variant="overline" color="text.secondary">{t("preview")}</Typography>
            <Preview text={text.trim()} image={imageKey} answerType={answerType} options={preview} />
          </Box>
        </Box>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>{tc("cancel")}</Button>
        <Button variant="contained" disabled={problems.length > 0 || busy || !!overlap?.hard} onClick={() => void submit()} data-testid="company-save">
          {suggest ? t("suggestSubmit") : tc("save")}
        </Button>
      </DialogActions>
      {convertible && (
        <ConvertToOtherDialog offer={offer} dropsAnswers={dropsAnswers} keepsAnswers={!!kept} busy={suggestState.isLoading}
          onConvert={convert} onKeep={() => void submit(overlapOk, true)} onClose={() => setOffer(null)} />
      )}
    </GuardedDialog>
  );
}
