"use client";
// The own-question editor (wizard): players create and edit their questions with it (/create), staff edit a player's
// question with the very same editor from the moderation (staff mode: see QuestionWizardStaff).
import { useEffect, useMemo, useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import {
  Alert, Autocomplete, Box, Button, Card, CardActionArea, CardContent, Chip, CircularProgress,
  LinearProgress, Radio, RadioGroup, Stack, Step, StepButton, StepLabel, Stepper, TextField, ToggleButton, ToggleButtonGroup, Typography,
} from "@mui/material";
import PersonRoundedIcon from "@mui/icons-material/PersonRounded";
import PublicRoundedIcon from "@mui/icons-material/PublicRounded";
import GroupsRoundedIcon from "@mui/icons-material/GroupsRounded";
import BusinessRoundedIcon from "@mui/icons-material/BusinessRounded";
import MonetizationOnRoundedIcon from "@mui/icons-material/MonetizationOnRounded";
import CardGiftcardRoundedIcon from "@mui/icons-material/CardGiftcardRounded";
import { CompanyQuestionEditor } from "@/components/admin/CompanyQuestions";
import LockRoundedIcon from "@mui/icons-material/LockRounded";
import CasinoRoundedIcon from "@mui/icons-material/CasinoRounded";
import { Tooltip } from "@mui/material";
import ImageRoundedIcon from "@mui/icons-material/ImageRounded";
import ShieldRoundedIcon from "@mui/icons-material/ShieldRounded";
import CampaignRoundedIcon from "@mui/icons-material/CampaignRounded";
import {
  type AIQuotaError, type ApiError, type AutoOverlap, autoOverlapOf, errorCode, useCreateQuestionMutation, useQuestionOverlapMutation, useDirectoryDepartmentsQuery, useEligibilityQuery,
  useLazyDirectoryRandomQuery, useMeQuery, useOwnQuestionQuery, useTranslatePreviewMutation, useUpdateQuestionMutation, useUploadMutation,
  useAdminEditQuestionQuery, useAdminUpdateQuestionMutation,
} from "@/lib/api";
import { mediaUrl } from "@/lib/hooks";
import { useQuestionLang, useQuestionLocalized } from "@/lib/questionLang";
import type { Department, DirectoryUser } from "@/lib/types";
import PersonAvatar from "@/components/PersonAvatar";
import UserPicker from "@/components/UserPicker";
import { type ImageEditResult, useImageEditor } from "@/components/ImageEditor";
import EditRoundedIcon from "@mui/icons-material/EditRounded";
import AutoOverlapNotice from "@/components/AutoOverlapNotice";
import FileDrop from "@/components/FileDrop";
import LiveTranslation, { type TranslationState } from "@/components/LiveTranslation";
import NotReleasedNotice, { isEmployee } from "@/components/NotReleasedNotice";
import SuggestCompanyCard from "@/components/SuggestCompanyCard";
import { useIsFamily } from "@/lib/useEdition";
import ConvertToOtherDialog, { type KeptAnswers, type SubjectOffer, useDetectSubject } from "@/components/ConvertToOtherDialog";
import RecordVoiceOverRoundedIcon from "@mui/icons-material/RecordVoiceOverRounded";

const QUOTA_KEY = "tg_ai_quota";

/** "other" = family "about someone else" about a picked family person (the subject): mode "person" – the subject is
 *  the correct answer; mode "text" – a question about the subject with four free-text answers (target freetext). */
type Category = "personal" | "general" | "other";
type OtherMode = "person" | "text";
type Target = "person" | "department";
interface Slot { mode: "random" | "pick"; user?: DirectoryUser | null; dept?: Department | null }

/** Staff mode: a moderator edits the player's question `id` in place (admin endpoints, tenant = platform console).
 *  Same steps as the player's edit; the source language is fixed, the translation is edited by hand (no AI calls),
 *  status and statistics stay. */
export interface QuestionWizardStaff { tenant?: string; id: string; onClose: () => void }

export default function QuestionWizard({ staff }: { staff?: QuestionWizardStaff }) {
  const t = useTranslations("create");
  const tse = useTranslations("admin.questionEdit");
  const tco = useTranslations("company");
  const tc = useTranslations("common");
  const tn = useTranslations("nav");
  const loc = useQuestionLocalized();
  const locale = useLocale();
  const { data: me } = useMeQuery(undefined, { skip: !!staff });
  // tenant with a single question language: fixed source language, no AI translation preview
  const qlang = useQuestionLang();
  const [suggestOpen, setSuggestOpen] = useState(false); // company/family question suggestion (moderated)
  const { data: el, isLoading } = useEligibilityQuery(undefined, { skip: !!staff });
  // family tenants have no departments: personal questions always target the person
  const family = useIsFamily();
  const { data: depts } = useDirectoryDepartmentsQuery(undefined, { skip: family });
  const [upload, uploadState] = useUploadMutation();
  const { editor: imageEditor, edit: editImage, editKey: editImageKey } = useImageEditor(staff?.tenant);
  const [create, createState] = useCreateQuestionMutation();
  const [update, updateState] = useUpdateQuestionMutation();
  const [staffSave, staffSaveState] = useAdminUpdateQuestionMutation();
  const [translate] = useTranslatePreviewMutation();
  const [tr, setTr] = useState<TranslationState>({ status: "idle" });
  const [lastTranslated, setLastTranslated] = useState("");
  const [langManual, setLangManual] = useState(false);
  // Daily AI limit reached (429 ai_quota): no further preview requests until resetAt
  // (stored per person – a shared browser/person switch doesn't inherit the limit)
  const [quotaHit, setQuotaHit] = useState<{ until: number; limit: number; uid?: string } | null>(() => {
    try {
      const v = JSON.parse(localStorage.getItem(QUOTA_KEY) ?? "null") as { until: number; limit: number; uid?: string } | null;
      return v && v.until > Date.now() ? v : null;
    } catch { return null; }
  });
  // Demo tenant: shared AI pool of all guests (or the guest's own share) used up – refilled by the nightly demo reset
  const [poolHit, setPoolHit] = useState(false);
  // The team's monthly AI quota (plan) is used up (429 ai_quota, reason "monthly") – until the 1st of next month
  const [monthlyHit, setMonthlyHit] = useState<number | null>(null);
  const pool = !!me?.ai?.pool;
  const quotaLimit = (() => {
    if (monthlyHit != null) return monthlyHit;
    if (me?.ai?.pool) return poolHit || me.ai.used >= me.ai.limit ? me.ai.limit : null;
    if (quotaHit && quotaHit.until > Date.now() && (!me || quotaHit.uid === me.user.id)) return quotaHit.limit;
    const ai = me?.ai;
    if (ai && ai.limit > 0 && ai.used >= ai.limit && Date.parse(ai.resetAt) > Date.now()) return ai.limit;
    return null;
  })();
  // On leaving the field: detect language + preview translation (only if the text changed)
  const translateNow = async () => {
    const value = text.trim();
    if (staff || qlang || value.length < 8 || value === lastTranslated || quotaLimit != null) return;
    setLastTranslated(value);
    setTr({ status: "loading" });
    try {
      const r = await translate(value).unwrap();
      const changed = !!r.changed && !!r.corrected;
      setTr({ status: "done", detectedLang: r.detectedLang, translation: r.translation, corrected: r.corrected, changed });
      // Apply typo fixes automatically (only if the user hasn't kept typing) – the translation belongs to the corrected version
      if (changed) {
        const c = r.corrected!.slice(0, 300);
        setText((cur) => (cur.trim() === value ? c : cur));
        setLastTranslated(c.trim());
      }
      if (!langManual) setLang(r.detectedLang);
    } catch (e) {
      const err = e as ApiError;
      if (err?.status === 429 && errorCode(e) === "ai_pool_exhausted") {
        setPoolHit(true);
        setTr({ status: "idle" });
      } else if (err?.status === 429 && errorCode(e) === "ai_quota" && (err.data as { reason?: string } | undefined)?.reason === "monthly") {
        setMonthlyHit((err.data as Partial<AIQuotaError> | undefined)?.limit ?? 0);
        setTr({ status: "idle" });
      } else if (err?.status === 429 && errorCode(e) === "ai_quota") {
        const d = err.data as Partial<AIQuotaError> | undefined;
        const until = Date.parse(d?.resetAt ?? "") || Date.now() + 3600_000;
        const hit = { until, limit: d?.limit ?? me?.ai?.limit ?? 0, uid: me?.user.id };
        setQuotaHit(hit);
        try { localStorage.setItem(QUOTA_KEY, JSON.stringify(hit)); } catch { /* don't care */ }
        setTr({ status: "idle" });
        setLastTranslated(""); // retry after midnight
      } else {
        setTr({ status: "unavailable" });
      }
    }
  };
  const queryEditId = useSearchParams().get("edit");
  const editId = staff?.id ?? queryEditId;
  const router = useRouter();
  const { data: ownEditData } = useOwnQuestionQuery(editId ?? "", { skip: !editId || !!staff });
  const { data: staffData } = useAdminEditQuestionQuery({ tenant: staff?.tenant, id: staff?.id ?? "" }, { skip: !staff, refetchOnMountOrArgChange: true });
  const editData = staff ? staffData : ownEditData;
  // staff mode: the other language of the text and of the free-text answers, edited by hand
  const [trText, setTrText] = useState("");
  const [trAnswers, setTrAnswers] = useState(["", "", "", ""]);
  const [prefilled, setPrefilled] = useState(false);

  const [step, setStep] = useState(0);
  const [category, setCategory] = useState<Category>("personal");
  // Demo guests are never part of a question → general questions only
  useEffect(() => { if (el?.guest) setCategory("general"); }, [el?.guest]);
  const [target, setTarget] = useState<Target>("person");
  const [lang, setLang] = useState<"de" | "en">(qlang ?? (locale === "en" ? "en" : "de"));
  useEffect(() => { if (qlang) setLang(qlang); }, [qlang]);
  const [text, setText] = useState("");
  const [imageKey, setImageKey] = useState<string | null>(null);
  const [slots, setSlots] = useState<Slot[]>([{ mode: "random" }, { mode: "random" }, { mode: "random" }]);
  const [answers, setAnswers] = useState(["", "", "", ""]);
  const [correctIndex, setCorrectIndex] = useState(0);
  // "about someone else": the family person the question is about (mode person: also the correct answer)
  const [subject, setSubject] = useState<DirectoryUser | null>(null);
  const [otherMode, setOtherMode] = useState<OtherMode>("person");
  // general question about one family person (AI subject detection on submit) → offer converting it
  const detectSubject = useDetectSubject();
  const [offer, setOffer] = useState<SubjectOffer | null>(null);
  const [detecting, setDetecting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState(false);
  // duplicate of an automatic question type (backend autooverlap.go): checked when leaving the question step and
  // on submit; a soft warning can be confirmed for the current text, a hard one only fixed by rewording
  const [overlap, setOverlap] = useState<AutoOverlap | null>(null);
  const [overlapOk, setOverlapOk] = useState(false);
  const [checkOverlap, overlapState] = useQuestionOverlapMutation();
  const changeText = (v: string) => { setText(v); setOverlap(null); setOverlapOk(false); };
  /** Switch to the "about someone else" editor: text kept, the person preselected; with free-text answers (kept) as a
   *  question about the person (mode text), otherwise with the person as the answer. */
  const convertToOther = (o: SubjectOffer, txt: string, l?: string, kept?: KeptAnswers | null) => {
    setCategory("other");
    setTarget("person");
    setOtherMode(kept ? "text" : "person");
    if (kept) { setAnswers(kept.answers); setCorrectIndex(kept.correctIndex); }
    setSubject({ id: o.personId, name: o.personName, photo: o.personPhoto ?? null, department: null });
    setText(txt);
    if (!qlang && (l === "de" || l === "en")) { setLang(l); setLangManual(true); }
    setSlots([{ mode: "random" }, { mode: "random" }, { mode: "random" }]);
    setOverlap(null);
    setOverlapOk(false);
    setOffer(null);
    setSuggestOpen(false);
    setStep(2);
  };
  // handoff from a converted family question suggestion elsewhere (/create?about=<personId>&aboutName=…&text=…&lang=…)
  const params = useSearchParams();
  const [handoffDone, setHandoffDone] = useState(false);
  useEffect(() => {
    if (handoffDone || editId) return;
    setHandoffDone(true);
    const about = params.get("about"), name = params.get("aboutName");
    let kept: KeptAnswers | null = null;
    try {
      const a = JSON.parse(params.get("answers") ?? "null") as unknown;
      if (Array.isArray(a) && a.length === 4) kept = { answers: a.map((x) => String(x ?? "")), correctIndex: Math.min(3, Math.max(0, Number(params.get("correct")) || 0)) };
    } catch { /* no answers handed over */ }
    if (about && name) convertToOther({ personId: about, personName: name, personPhoto: params.get("aboutPhoto") }, params.get("text") ?? "", params.get("lang") ?? undefined, kept);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [handoffDone, editId, params]);

  // Editing: fill the form once from the stored question (type/target stay fixed)
  useEffect(() => {
    if (!editData || prefilled) return;
    const q = editData.question;
    setCategory(q.category as Category); // own questions are never "company"
    if (q.target === "person" || q.target === "department") setTarget(q.target);
    setLang(staff ? q.sourceLang : qlang ?? q.sourceLang);
    setText((q.sourceLang === "en" ? q.textEn : q.textDe) ?? "");
    setTrText((q.sourceLang === "en" ? q.textDe : q.textEn) ?? "");
    setImageKey(editData.image ?? null);
    if (q.category === "other" && q.target === "freetext" && q.subject?.personId) {
      setSubject({ id: q.subject.personId, name: q.subject.name ?? "?", photo: q.subject.photo ?? null, department: null });
    }
    if (q.target === "freetext") {
      if (q.category === "other") setOtherMode("text");
      setAnswers(editData.options.map((o) => (q.sourceLang === "en" ? o.en || o.de : o.de || o.en) ?? ""));
      setTrAnswers(editData.options.map((o) => (q.sourceLang === "en" ? o.de : o.en) ?? ""));
      setCorrectIndex(0);
    } else {
      if (q.category === "other") {
        const o0 = editData.options[0];
        const sid = q.subject?.personId ?? o0?.ref;
        if (sid) setSubject({ id: sid, name: q.subject?.name ?? o0?.name ?? "?", photo: q.subject?.photo ?? o0?.photo ?? null, department: null });
      }
      setSlots(editData.options.slice(1).map((o): Slot => o.kind === "random" || !o.ref ? { mode: "random" }
        : q.target === "person"
          ? { mode: "pick", user: { id: o.ref, name: o.name ?? "?", department: null, photo: o.photo ?? null } }
          : { mode: "pick", dept: { id: o.ref, name: o.name ?? "?" } }));
    }
    setStep(1);
    setPrefilled(true);
  }, [editData, prefilled, qlang, staff]);

  // Preview like in the game: answers shuffled, "random" slots with sample names (🎲)
  type PreviewOpt = { label: string; ok: boolean; random: boolean };
  const [preview, setPreview] = useState<PreviewOpt[]>([]);
  const [fetchRandom] = useLazyDirectoryRandomQuery();
  const shuffle = <T,>(xs: T[]) => { const a = [...xs]; for (let i = a.length - 1; i > 0; i--) { const j = Math.floor(Math.random() * (i + 1)); [a[i], a[j]] = [a[j], a[i]]; } return a; };
  const rollPreview = async () => {
    if (category === "general" || (category === "other" && otherMode === "text")) {
      setPreview(shuffle(answers.map((a, i) => ({ label: a, ok: i === correctIndex, random: false }))));
      return;
    }
    const randomCount = slots.filter((s) => s.mode === "random").length;
    let samples: string[] = [];
    if (target === "person") {
      const picked = [...slots.map((s) => s.user?.id), category === "other" ? subject?.id : undefined].filter(Boolean) as string[];
      samples = randomCount ? ((await fetchRandom({ n: randomCount, exclude: picked }).unwrap().catch(() => ({ users: [] }))).users.map((u) => u.name)) : [];
    } else {
      const picked = new Set(slots.map((s) => s.dept?.id).filter(Boolean));
      samples = shuffle(otherDepts.filter((d) => !picked.has(d.id))).slice(0, randomCount).map((d) => d.name);
    }
    let k = 0;
    const correct = category === "other" ? subject?.name : target === "person" ? ownName : ownDepartment;
    const opts: PreviewOpt[] = [{ label: correct ?? "", ok: true, random: false },
      ...slots.map((s) => s.mode === "random"
        ? { label: samples[k++] ?? t("random"), ok: false, random: true }
        : { label: (target === "person" ? s.user?.name : s.dept?.name) ?? "", ok: false, random: false })];
    setPreview(shuffle(opts));
  };
  useEffect(() => {
    if (step === 3) void rollPreview();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [step]);

  // the correct answer of a personal question: the creator (staff mode) or oneself
  const creator = staff ? staffData?.creator : undefined;
  const ownName = staff ? creator?.name ?? "" : el?.ownName ?? "";
  const ownDepartment = staff ? creator?.department ?? null : el?.ownDepartment ?? null;
  const ownPhoto = staff ? creator?.photo ?? null : me?.user.photo ?? null;
  const otherDepts = useMemo(() => (depts?.departments ?? []).filter((d) => d.name !== ownDepartment), [depts, ownDepartment]);

  if (!staff && me && isEmployee(me)) return <NotReleasedNotice me={me} />; // POST /questions would be 403 not_released
  if (staff ? !prefilled : isLoading || !el || !me) return <Box sx={{ display: "grid", placeItems: "center", minHeight: "40vh" }}><CircularProgress /></Box>;

  if (done) {
    return (
      <Stack spacing={2} sx={{ alignItems: "center", textAlign: "center", mt: 4 }}>
        <Typography variant="h2">🎉</Typography>
        <Typography variant="h5">{t(`${editId ? "editSubmitted" : "submitted"}${qlang ? "Single" : ""}`)}</Typography>
        {category === "other" && subject && !editId && (
          <Typography color="text.secondary">{t("submittedOther", { name: subject.name })}</Typography>
        )}
        <Stack direction="row" spacing={1}>
          <Button component={Link} href="/my-questions" variant="contained">{tn("myQuestions")}</Button>
          <Button component={Link} href="/play" variant="outlined">{tn("play")}</Button>
        </Stack>
      </Stack>
    );
  }

  if (el && !el.canCreate && !editId) {
    const left = el.creditEvery - el.creditProgress;
    return (
      <Stack spacing={2}>
        <Typography variant="h4">{t("title")}</Typography>
        <Card>
          <CardContent sx={{ textAlign: "center", py: 4 }}>
            <LockRoundedIcon sx={{ fontSize: 56, color: "text.secondary" }} />
            <Typography variant="h6" sx={{ mt: 1 }}>{t("locked")}</Typography>
            <Chip label={t("credits", { count: el.credits })} color={el.credits > 0 ? "secondary" : "default"} sx={{ mt: 1 }} data-testid="question-credits" />
            {el.reason === "opted_out" ? (
              <Typography color="text.secondary" sx={{ mt: 1 }}>{t("optedOut")}</Typography>
            ) : el.reason === "no_credits" ? (
              <>
                <Typography color="text.secondary" sx={{ mt: 1 }}>{t("noCredits", { left })}</Typography>
                <LinearProgress variant="determinate" value={(el.creditProgress / el.creditEvery) * 100} sx={{ height: 10, borderRadius: 5, my: 2 }} />
                <Button component={Link} href="/play" variant="contained">{tn("play")}</Button>
              </>
            ) : (
              <Box data-testid="questions-pending">
                <Typography color="text.secondary" sx={{ mt: 1 }}>{t("questionsPending", { max: el.maxOpen, required: el.requiredPlays })}</Typography>
                <Stack spacing={1.5} sx={{ my: 2, textAlign: "left" }}>
                  {el.openQuestions.map((q) => (
                    <Box key={q.id}>
                      <Stack direction="row" sx={{ justifyContent: "space-between", gap: 1 }}>
                        <Typography variant="body2" noWrap sx={{ fontWeight: 600 }}>{loc(q.textDe, q.textEn)}</Typography>
                        <Typography variant="body2" sx={{ flexShrink: 0 }}>{q.plays}/{el.requiredPlays}</Typography>
                      </Stack>
                      <LinearProgress variant="determinate" value={(q.plays / el.requiredPlays) * 100} sx={{ height: 8, borderRadius: 4, mt: 0.5 }} />
                    </Box>
                  ))}
                </Stack>
                <Alert severity="info" icon={<CampaignRoundedIcon />} sx={{ textAlign: "left" }}>
                  <strong>{t("motivateTitle")}</strong> {t("motivateText")}
                </Alert>
                <Button component={Link} href="/my-questions" variant="outlined" sx={{ mt: 2 }}>{tn("myQuestions")}</Button>
              </Box>
            )}
          </CardContent>
        </Card>
        {!me?.user.userOptOut && <SuggestCompanyCard />}
      </Stack>
    );
  }

  const isGeneral = category === "general";
  const steps = [t("stepType"), t("stepContent"), t("stepAnswers"), t("stepPreview")];
  const isOther = category === "other";
  const isOtherText = isOther && otherMode === "text";
  const textAnswers = isGeneral || isOtherText; // four free-text answers (general, about someone else in mode text)
  const textOk = text.trim().length >= 8 && text.trim().length <= 300 && (!isOther || !!subject);
  const answersOk = textAnswers
    ? answers.every((a) => a.trim().length > 0 && a.trim().length <= 80) && new Set(answers.map((a) => a.trim().toLowerCase())).size === 4
    : slots.every((s) => s.mode === "random" || (target === "person" ? s.user : s.dept));
  const canNext = [true, textOk, answersOk, true][step];
  const pickedUserIds = slots.map((s) => s.user?.id).filter(Boolean) as string[];
  // never offered as a wrong answer: the subject; never offered as the subject: me and the picked wrong answers
  const ownPersonId = me?.family?.personId ?? null;
  const wrongExclude = isOther && subject ? [...pickedUserIds, subject.id] : pickedUserIds;
  const subjectExclude = [...(ownPersonId ? [ownPersonId] : []), ...(isOtherText ? [] : pickedUserIds)];
  const pickedDeptIds = slots.map((s) => s.dept?.id).filter(Boolean) as string[];

  // every image goes through the editor (zoom, crop, rotate) before the upload; "Bearbeiten" starts again from the
  // kept original with the previous crop
  const put = async (r: ImageEditResult | null) => {
    if (!r) return;
    setError(null);
    try {
      setImageKey((await upload({ file: r.file, original: r.original, edit: r.edit, tenant: staff?.tenant }).unwrap()).key);
    } catch (e) {
      setError(errorCode(e) ?? "invalid_image");
    }
  };
  const onFile = async (f?: File | null) => { if (f) await put(await editImage(f)); };
  const editExisting = async () => { if (imageKey) await put(await editImageKey(imageKey)); };

  // leaving the question step: preflight against the automatic question types (a failed check doesn't block)
  const next = async () => {
    if (step === 1 && !overlapOk && !staff) { // staff decide themselves (the card shows a known overlap)
      const res = await checkOverlap({ category, target: isGeneral ? undefined : isOtherText ? "freetext" : target, text, ...(isOther && subject ? { subjectPersonId: subject.id } : {}) })
        .unwrap().catch(() => null);
      if (res?.overlap) {
        setOverlap(res.overlap);
        return;
      }
    }
    setOverlap(null);
    setStep(step + 1);
  };

  const submit = async (skipDetect = false) => {
    setError(null);
    // family: a general question about one family person → offer an "about someone else" question instead (never blocks)
    if (isGeneral && family && !editId && !el?.guest && !skipDetect) {
      setDetecting(true);
      const found = await detectSubject({ text: text.trim(), lang, options: answers.map((a) => a.trim()) });
      setDetecting(false);
      if (found && found.personId !== ownPersonId) { setOffer(found); return; }
    }
    setOffer(null);
    if (staff) { await submitStaff(); return; }
    const body = textAnswers
      ? { category, lang, text, answers, correctIndex, imageKey, confirmOverlap: overlapOk,
          ...(isOtherText ? { target: "freetext", subjectPersonId: subject?.id } : {}) }
      : {
          category, target: isOther ? "person" : target, lang, text, imageKey, confirmOverlap: overlapOk,
          ...(isOther ? { subjectPersonId: subject?.id } : {}),
          distractors: slots.map((s) => s.mode === "random" ? { mode: "random" } : { mode: "pick", ref: target === "person" ? s.user?.id : s.dept?.id }),
        };
    try {
      if (editId) await update({ id: editId, body }).unwrap();
      else await create(body).unwrap();
      setDone(true);
    } catch (e) {
      const ov = autoOverlapOf(e);
      if (ov) { // back to the question text, the notice explains why
        setOverlap(ov);
        setOverlapOk(false);
        setStep(1);
        return;
      }
      setError(errorCode(e) ?? "error");
    }
  };

  // staff mode: both languages at once (source language fixed), the correct free-text answer goes first (stored order)
  const submitStaff = async () => {
    if (!staff) return;
    const both = (src: string, tr: string) => (lang === "en" ? { de: tr, en: src } : { de: src, en: tr });
    const texts = both(text, trText);
    const order = [correctIndex, ...answers.map((_, i) => i).filter((i) => i !== correctIndex)];
    try {
      await staffSave({ tenant: staff.tenant, id: staff.id, body: {
        textDe: texts.de, textEn: texts.en, imageKey,
        ...(textAnswers ? { answers: order.map((i) => both(answers[i], trAnswers[i] ?? "")) } : {
          distractors: slots.map((s) => s.mode === "random" ? { mode: "random" as const }
            : { mode: "pick" as const, ref: target === "person" ? s.user?.id : s.dept?.id }),
        }),
      } }).unwrap();
      staff.onClose();
    } catch (e) {
      setError(errorCode(e) ?? "error");
    }
  };

  const setSlot = (i: number, patch: Partial<Slot>) => setSlots((xs) => xs.map((s, j) => (j === i ? { ...s, ...patch } : s)));
  const correctLabel = isOther ? subject?.name ?? "" : target === "person" ? ownName : ownDepartment;
  const errMsg = error && (t.has(`errors.${error}`) ? t(`errors.${error}`) : tc("error"));

  return (
    <Stack spacing={2}>
      {imageEditor}
      <Stack direction="row" sx={{ alignItems: "center", justifyContent: "space-between", gap: 1 }}>
        <Typography variant={staff ? "h5" : "h4"}>{editId ? t("editTitle") : t("title")}</Typography>
        {!editId && el && <Chip label={t("credits", { count: el.credits })} color="secondary" data-testid="question-credits" />}
      </Stack>
      {!staff && <Typography color="text.secondary">{t("intro")}</Typography>}
      <Stepper activeStep={step} alternativeLabel>
        {/* earlier steps are clickable to go back (editing starts at step 1: the category is fixed) */}
        {steps.map((s, i) => {
          const back = i < step && !(editId && i === 0);
          return (
            <Step key={s} completed={i < step}>
              {back ? <StepButton onClick={() => setStep(i)} data-testid={`wizard-step-${i}`}>{s}</StepButton> : <StepLabel>{s}</StepLabel>}
            </Step>
          );
        })}
      </Stepper>

      {editId && <Alert severity="info" data-testid={staff ? "staff-edit-hint" : undefined}>{staff ? tse("hint") : t(qlang ? "editHintSingle" : "editHint")}</Alert>}
      {step === 0 && !editId && el && me && (
        <Stack spacing={2}>
          {el.guest && <Alert severity="info" data-testid="guest-general-only">{t("guestGeneralOnly")}</Alert>}
          {/* one click on a box selects it and continues to step 2 (disabled boxes do nothing); the company/family
              question box opens the suggestion editor (moderated, doesn't count for the level gate → hidden then) */}
          <Box>
            <Typography variant="h6" sx={{ fontWeight: 800 }}>{t("chooseTitle")}</Typography>
            <Typography variant="body2" color="text.secondary">{t("chooseText")}</Typography>
          </Box>
          <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr", sm: "1fr 1fr" }, gap: 1.5 }}>
            {!el.guest && <Card sx={{ borderColor: category === "personal" && target === "person" ? "primary.main" : "divider", borderWidth: 2 }}>
              <CardActionArea onClick={() => { setCategory("personal"); setTarget("person"); setStep(1); }} sx={{ p: 2, pr: 11, height: "100%", position: "relative" }} data-testid="cat-personal">
                <Chip size="small" icon={<MonetizationOnRoundedIcon  data-testid="cost-credit" />} label={t(el.gateFree ? "costGate" : "costCredit")} color={el.gateFree ? "success" : "warning"} variant="outlined" sx={{ position: "absolute", top: 10, right: 10, fontWeight: 700 }}  data-testid="cost-credit" />
                <PersonRoundedIcon color="primary" />
                <Typography variant="h6">{t("boxPersonal")}</Typography>
                <Typography variant="body2" color="text.secondary">{t("boxPersonalHint", { name: el.ownName })}</Typography>
              </CardActionArea>
            </Card>}
            {/* family: question about another family member – that person is the correct answer */}
            {!el.guest && family && (
              <Card sx={{ borderColor: category === "other" ? "primary.main" : "divider", borderWidth: 2 }}>
                <CardActionArea onClick={() => { setCategory("other"); setTarget("person"); setStep(1); }} sx={{ p: 2, pr: 11, height: "100%", position: "relative" }} data-testid="cat-other">
                  <Chip size="small" icon={<MonetizationOnRoundedIcon />} label={t(el.gateFree ? "costGate" : "costCredit")} color={el.gateFree ? "success" : "warning"} variant="outlined" sx={{ position: "absolute", top: 10, right: 10, fontWeight: 700 }} data-testid="cost-credit" />
                  <RecordVoiceOverRoundedIcon color="primary" />
                  <Typography variant="h6">{t("boxOther")}</Typography>
                  <Typography variant="body2" color="text.secondary">{t("boxOtherHint")}</Typography>
                </CardActionArea>
              </Card>
            )}
            {!el.guest && !family && (
              <Card sx={{ borderColor: category === "personal" && target === "department" ? "primary.main" : "divider", borderWidth: 2, opacity: el.hasDepartment ? 1 : 0.6 }}>
                <CardActionArea disabled={!el.hasDepartment} onClick={() => { if (!el.hasDepartment) return; setCategory("personal"); setTarget("department"); setStep(1); }}
                  sx={{ p: 2, pr: 11, height: "100%", position: "relative" }} data-testid="cat-department">
                <Chip size="small" icon={<MonetizationOnRoundedIcon  data-testid="cost-credit" />} label={t(el.gateFree ? "costGate" : "costCredit")} color={el.gateFree ? "success" : "warning"} variant="outlined" sx={{ position: "absolute", top: 10, right: 10, fontWeight: 700 }}  data-testid="cost-credit" />
                  {el.hasDepartment ? <GroupsRoundedIcon color="primary" /> : <LockRoundedIcon color="disabled" />}
                  <Typography variant="h6">{t("boxDepartment")}</Typography>
                  <Typography variant="body2" color="text.secondary">
                    {el.hasDepartment ? t("boxDepartmentHint", { department: el.ownDepartment ?? "" }) : t("noDepartment")}</Typography>
                </CardActionArea>
              </Card>
            )}
            <Card sx={{ borderColor: category === "general" ? "primary.main" : "divider", borderWidth: 2, opacity: el.generalAllowed ? 1 : 0.6 }}>
              <CardActionArea onClick={() => { if (!el.generalAllowed) return; setCategory("general"); setStep(1); }} disabled={!el.generalAllowed} sx={{ p: 2, pr: 11, height: "100%", position: "relative" }} data-testid="cat-general">
                <Chip size="small" icon={<MonetizationOnRoundedIcon  data-testid="cost-credit" />} label={t(el.gateFree ? "costGate" : "costCredit")} color={el.gateFree ? "success" : "warning"} variant="outlined" sx={{ position: "absolute", top: 10, right: 10, fontWeight: 700 }}  data-testid="cost-credit" />
                {el.generalAllowed ? <PublicRoundedIcon color="secondary" /> : <LockRoundedIcon color="disabled" />}
                <Typography variant="h6">{t("boxGeneral")}</Typography>
                <Typography variant="body2" color="text.secondary">{el.generalAllowed ? t("boxGeneralHint") : t("generalLocked")}</Typography>
              </CardActionArea>
            </Card>
            {!el.guest && !el.gateLocked && !me.user.userOptOut && (
              <Card sx={{ borderColor: "divider", borderWidth: 2 }}>
                <CardActionArea onClick={() => setSuggestOpen(true)} sx={{ p: 2, pr: 11, height: "100%", position: "relative" }} data-testid="cat-company">
                  <Chip size="small" icon={<CardGiftcardRoundedIcon  data-testid="cost-free" />} label={t("costFree")} color="success" variant="outlined" sx={{ position: "absolute", top: 10, right: 10, fontWeight: 700 }}  data-testid="cost-free" />
                  <BusinessRoundedIcon color="primary" />
                  <Typography variant="h6">{t("boxCompany")}</Typography>
                  <Typography variant="body2" color="text.secondary">{t("boxCompanyHint")}</Typography>
                </CardActionArea>
              </Card>
            )}
          </Box>
        </Stack>
      )}

      {suggestOpen && <CompanyQuestionEditor q={null} mode="suggest" onClose={() => setSuggestOpen(false)}
        onConvertToOther={el?.guest ? undefined : (o, txt, l, kept) => convertToOther(o, txt, l, kept)} />}

      {step === 1 && (
        <Stack spacing={2}>
          {isOther && (
            <Box data-testid="subject-section">
              {!editId && (
                <ToggleButtonGroup exclusive size="small" value={otherMode} sx={{ mb: 1.5, flexWrap: "wrap" }} data-testid="other-mode"
                  onChange={(_, v: OtherMode | null) => { if (v) { setOtherMode(v); setOverlap(null); setOverlapOk(false); } }}>
                  <ToggleButton value="person" data-testid="other-mode-person">{t("otherModePerson")}</ToggleButton>
                  <ToggleButton value="text" data-testid="other-mode-text">{t("otherModeText")}</ToggleButton>
                </ToggleButtonGroup>
              )}
              <Typography variant="body2" sx={{ fontWeight: 600, mb: 0.5 }}>{t(isOtherText ? "subjectLabelText" : "subjectLabel")}</Typography>
              {editId ? (
                subject && <Chip color="success" label={`✓ ${subject.name}`} icon={<PersonAvatar name={subject.name} photo={subject.photo} size={24} />} data-testid="subject-fixed" />
              ) : (
                <UserPicker label={t("subjectPick")} value={subject} exclude={subjectExclude} family hideOptedOut testId="subject-person"
                  onChange={(u) => { setSubject(u); setOverlap(null); setOverlapOk(false); }} />
              )}
              <Alert severity="info" sx={{ mt: 1 }} data-testid="other-hint">{t(isOtherText ? "otherHintText" : "otherHint")}</Alert>
            </Box>
          )}
          <TextField label={t("question")} value={text} onChange={(e) => changeText(e.target.value)} onBlur={translateNow} multiline minRows={2} fullWidth autoFocus={!isOther}
            placeholder={isGeneral ? t("questionPlaceholderGeneral") : isOtherText ? t("questionPlaceholderOtherText", { name: subject?.name ?? "…" }) : isOther ? t("questionPlaceholderOther", { name: subject?.name ?? "…" }) : target === "person" ? t("questionPlaceholderPerson") : t("questionPlaceholderDepartment")}
            helperText={`${text.trim().length}/300`} slotProps={{ htmlInput: { maxLength: 300, "data-testid": "question-input" } }} />
          {/* staff: the translation by hand instead of the AI preview */}
          {staff && !qlang && (
            <TextField label={tse("translation", { lang: tco(`langs.${lang === "de" ? "en" : "de"}`) })} value={trText} onChange={(e) => setTrText(e.target.value)}
              multiline fullWidth slotProps={{ htmlInput: { maxLength: 300, "data-testid": "question-translation" } }} />
          )}
          <Box>
            {/* single question language: no notice and no AI counter (no translation happens) */}
            {!qlang && !staff && (
              <LiveTranslation state={tr} lang={lang} onLangChange={(l) => { setLang(l); setLangManual(true); }}
                quotaLimit={quotaLimit} pool={pool} monthly={monthlyHit != null} />
            )}
            {!qlang && !staff && me?.ai && me.ai.limit > 0 && (
              <Typography variant="caption" color={quotaLimit != null ? "warning.main" : "text.secondary"} component="div"
                sx={{ textAlign: "right", mt: 0.5 }} data-testid="ai-quota">
                {t(me.ai.pool ? "aiPoolUsage" : "aiQuotaUsage", { used: Math.min(me.ai.used, me.ai.limit), limit: me.ai.limit })}
              </Typography>
            )}
          </Box>
          <Box>
            <Typography variant="body2" sx={{ fontWeight: 600, mb: 0.5 }}>{t("image")}</Typography>
            {imageKey ? (
              <Stack direction="row" spacing={2} sx={{ alignItems: "center" }}>
                <Box component="img" src={mediaUrl(imageKey)} alt="" sx={{ height: 90, width: "auto", maxWidth: 200, objectFit: "contain", borderRadius: 1 }} />
                <Button startIcon={uploadState.isLoading ? <CircularProgress size={16} /> : <EditRoundedIcon />} onClick={() => void editExisting()}
                  disabled={uploadState.isLoading} data-testid="image-edit">{t("imageEdit")}</Button>
                <Button color="error" onClick={() => setImageKey(null)}>{t("imageRemove")}</Button>
              </Stack>
            ) : (
              <FileDrop onFile={(f) => onFile(f)} testId="image-drop" sx={{ p: 2, border: 1, borderStyle: "dashed", borderColor: "divider", textAlign: "center" }}>
                <Button component="label" variant="outlined" startIcon={uploadState.isLoading ? <CircularProgress size={16} /> : <ImageRoundedIcon />}>
                {t("imageUpload")}
                <input hidden type="file" accept="image/jpeg,image/png,image/webp" data-testid="image-file"
                  onChange={(e) => { void onFile(e.target.files?.[0]); e.target.value = ""; }} />
              </Button>
                <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 1 }}>{tc("dropHint")}</Typography>
              </FileDrop>
            )}
          </Box>
        </Stack>
      )}

      {step === 1 && overlap && (
        <AutoOverlapNotice overlap={overlap} questionLang={lang}
          onUseSuggestion={(s) => changeText(s)}
          onConfirm={() => { setOverlapOk(true); setOverlap(null); setStep(2); }} />
      )}

      {step === 2 && !textAnswers && (
        <Stack spacing={2}>
          <Box>
            <Typography variant="body2" sx={{ fontWeight: 600, mb: 0.5 }}>{t("correctAnswer")}</Typography>
            <Chip color="success" label={`✓ ${correctLabel}`} data-testid="correct-answer"
              icon={isOther ? <PersonAvatar name={subject?.name} photo={subject?.photo} size={24} /> : target === "person" ? <PersonAvatar name={ownName} photo={ownPhoto} size={24} /> : undefined} />
          </Box>
          <Typography variant="body2" sx={{ fontWeight: 600 }}>{t("otherAnswers")}</Typography>
          {slots.map((s, i) => (
            <Stack key={i} direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ alignItems: { sm: "center" } }}>
              <ToggleButtonGroup exclusive size="small" value={s.mode} onChange={(_, v) => v && setSlot(i, { mode: v })}>
                <ToggleButton value="random" data-testid={`slot-${i}-random`}><CasinoRoundedIcon fontSize="small" sx={{ mr: 0.5 }} />{t("random")}</ToggleButton>
                <ToggleButton value="pick" data-testid={`slot-${i}-pick`}>{t("pick")}</ToggleButton>
              </ToggleButtonGroup>
              {s.mode === "pick" && (target === "person" ? (
                <UserPicker label={t("pickPerson")} value={s.user} exclude={wrongExclude} onChange={(u) => setSlot(i, { user: u })} family={family}
                  testId={`slot-${i}-person`} />
              ) : (
                <Autocomplete size="small" fullWidth value={s.dept ?? null} onChange={(_, v) => setSlot(i, { dept: v })}
                  options={otherDepts.filter((d) => !pickedDeptIds.includes(d.id) || d.id === s.dept?.id)}
                  getOptionLabel={(d) => d.name} isOptionEqualToValue={(a, b) => a.id === b.id}
                  renderInput={(p) => <TextField {...p} label={t("pickDepartment")} />} />
              ))}
            </Stack>
          ))}
          {/* family visibility: the question only reaches players who see the creator and every picked person */}
          {family && <Typography variant="caption" color="text.secondary">{t(isOther ? "pickVisibilityHintOther" : "pickVisibilityHint")}</Typography>}
        </Stack>
      )}

      {step === 2 && textAnswers && (
        <RadioGroup value={correctIndex} onChange={(e) => setCorrectIndex(Number(e.target.value))}>
          <Stack spacing={1.5}>
            {answers.map((a, i) => (
              <Stack key={i} direction="row" spacing={1} sx={{ alignItems: "center" }}>
                <Radio value={i} inputProps={{ "aria-label": t("markCorrect") }} color="success" />
                <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ flex: 1, minWidth: 0 }}>
                  <TextField size="small" fullWidth label={t("answer", { n: i + 1 })} value={a}
                    onChange={(e) => setAnswers((xs) => xs.map((x, j) => (j === i ? e.target.value : x)))}
                    slotProps={{ htmlInput: { maxLength: 80, "data-testid": `answer-${i}` } }} color={i === correctIndex ? "success" : undefined} focused={i === correctIndex ? true : undefined} />
                  {staff && !qlang && (
                    <TextField size="small" fullWidth label={tse("translation", { lang: tco(`langs.${lang === "de" ? "en" : "de"}`) })} value={trAnswers[i] ?? ""}
                      onChange={(e) => setTrAnswers((xs) => xs.map((x, j) => (j === i ? e.target.value : x)))}
                      slotProps={{ htmlInput: { maxLength: 80, "data-testid": `answer-translation-${i}` } }} />
                  )}
                </Stack>
              </Stack>
            ))}
          </Stack>
        </RadioGroup>
      )}

      {step === 3 && (
        <Stack spacing={2}>
          <Card>
            <CardContent>
              {imageKey && <Box sx={{ display: "flex", justifyContent: "center", mb: 2 }}><Box component="img" src={mediaUrl(imageKey)} alt="" sx={{ maxWidth: "100%", maxHeight: 240, width: "auto", borderRadius: 1 }} /></Box>}
              <Typography variant="h6" sx={{ textAlign: "center", mb: 2 }}>{text}</Typography>
              <Typography variant="caption" color="text.secondary" component="div" sx={{ textAlign: "center", mb: 1 }}>{t("previewHint")}</Typography>
              <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1 }} data-testid="preview-options">
                {preview.map((o, i) => (
                  <Stack key={i} direction="row" spacing={0.75} data-testid={o.random ? "preview-random" : o.ok ? "preview-correct" : "preview-picked"}
                    sx={{ p: 1.5, borderRadius: 3, border: 2, borderColor: o.ok ? "success.main" : "divider", alignItems: "center", minWidth: 0 }}>
                    {o.ok && <Typography component="span" color="success.main" sx={{ fontWeight: 800 }}>✓</Typography>}
                    <Typography sx={{ fontWeight: 600, overflowWrap: "anywhere" }}>{o.label}</Typography>
                    {o.random && (
                      <Tooltip title={t("randomHint")}>
                        <CasinoRoundedIcon sx={{ fontSize: 16, color: "text.secondary", flexShrink: 0 }} />
                      </Tooltip>
                    )}
                  </Stack>
                ))}
              </Box>
            </CardContent>
          </Card>
          <Button startIcon={<CasinoRoundedIcon />} onClick={() => void rollPreview()} sx={{ alignSelf: "center" }} data-testid="preview-reroll">
            {t("reroll")}
          </Button>
          {!staff && <Alert icon={<ShieldRoundedIcon />} severity="info">{t("moderationHint")}</Alert>}
        </Stack>
      )}

      {errMsg && <Alert severity="error">{errMsg}</Alert>}

      <ConvertToOtherDialog offer={offer} keepsAnswers busy={createState.isLoading}
        onConvert={() => offer && convertToOther(offer, text, lang, { answers, correctIndex })} onKeep={() => void submit(true)} onClose={() => setOffer(null)} />

      <Stack direction="row" spacing={1} sx={{ justifyContent: "space-between" }}>
        {/* first step (editing: the question step): back leaves the wizard like the browser's back button */}
        <Button onClick={() => {
          if (step > (editId ? 1 : 0)) { setStep(step - 1); return; }
          if (staff) { staff.onClose(); return; }
          if (window.history.length > 1) router.back(); else router.push(editId ? "/my-questions" : "/");
        }} data-testid="wizard-back">{tc("back")}</Button>
        {step < 3 ? (
          <Button variant="contained" disabled={!canNext || overlapState.isLoading || (step === 1 && !!overlap?.hard)} onClick={() => void next()} data-testid="wizard-next">{tc("next")}</Button>
        ) : (
          <Button variant="contained" onClick={() => void submit()} disabled={createState.isLoading || updateState.isLoading || staffSaveState.isLoading || detecting} data-testid="wizard-submit"
            startIcon={detecting ? <CircularProgress size={16} /> : undefined}>
            {editId ? t("saveEdit") : t("submit")}
          </Button>
        )}
      </Stack>
    </Stack>
  );
}
