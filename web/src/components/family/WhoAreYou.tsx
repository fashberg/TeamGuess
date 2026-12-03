"use client";
// First login in a family tenant: "Wer bist du?" – pick an existing person without login (claim) or create yourself.
// Before creating (and right away when the login already carries a name) the entered name is checked against
// existing, claimable persons: "Bist du Anja Brandt?" – yes claims the entry (merging an unused imported login),
// no continues; a declined name is not asked again in this browser session.
// Creating yourself also asks "Wie bist du mit … verwandt?" (optional): relation chip + person picker, preselected with
// whoever invited this login (/me family.inviter); the relation is sent with the create request (validated like
// AddPersonDialog, relation errors are shown inline).
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { errorCode, useMeQuery } from "@/lib/api";
import {
  Alert, Box, Button, Card, CardContent, Chip, LinearProgress, List, ListItemAvatar, ListItemButton, ListItemText, Stack, TextField, Typography,
} from "@mui/material";
import CheckRoundedIcon from "@mui/icons-material/CheckRounded";
import {
  apiKind, useClaimFamilyPersonMutation, useCreateFamilyPersonMutation, useFamilyPersonsQuery, useLazyFamilyClaimCandidatesQuery,
  type FamilyClaimCandidate,
} from "@/lib/familyApi";
import type { FamilyGender, FamilyRelationUi } from "@/lib/types";
import PartialDateField from "@/components/common/PartialDateField";
import PersonAvatar from "@/components/PersonAvatar";
import {
  GENDER_TWIN, GenderToggle, impliedGender, lifeSpan, partnerFields, PersonPicker, RelationChips, relationFitsGender, SOFT_CODES, useFamilyError,
} from "./common";

// errors of the relation part of the create request (shown in the relation section)
const RELATION_ERRORS = ["use_parents", "too_many_parents", "cycle", "close_kin", "parent_too_young", "parent_died", "too_young_to_marry",
  "already_married", "relation_exists", "invalid_relation_kind", "invalid_kind", "person_not_found", "not_found", ...SOFT_CODES];

const norm = (s?: string | null) => (s ?? "").trim().toLowerCase();
const nameKey = (given: string, surname: string) => `${norm(given)}|${norm(surname)}`;

// names answered with "no" in this browser session (sessionStorage may be unavailable → in-memory only)
const DECLINED_KEY = "tg_claim_declined";
function loadDeclined(): string[] {
  try { return JSON.parse(sessionStorage.getItem(DECLINED_KEY) ?? "[]") as string[]; } catch { return []; }
}
function saveDeclined(list: string[]) {
  try { sessionStorage.setItem(DECLINED_KEY, JSON.stringify(list)); } catch { /* ignore */ }
}

/** "Bist du Anja Brandt?" card: photo, birth year, residence, kinship hint. */
function ClaimAsk({ c, n, total, busy, onYes, onNo }: {
  c: FamilyClaimCandidate; n: number; total: number; busy: boolean; onYes: () => void; onNo: () => void;
}) {
  const t = useTranslations("family.who");
  const facts = [c.birthYear ? t("askBorn", { year: c.birthYear }) : "", c.residence].filter(Boolean).join(" · ");
  return (
    <Stack spacing={2} data-testid="claim-ask" sx={{ alignItems: "center", textAlign: "center" }}>
      {total > 1 && <Chip size="small" label={t("askCount", { n, total })} />}
      <PersonAvatar name={c.displayName} photo={c.photo} size={96} zoom sx={{ border: 3, borderColor: "primary.main" }} />
      <Box>
        <Typography variant="h5" component="p" data-testid="claim-ask-title">{t("askTitle", { name: c.displayName })}</Typography>
        {facts && <Typography color="text.secondary" data-testid="claim-ask-facts">{facts}</Typography>}
        {c.hint && <Typography sx={{ mt: 0.5, fontWeight: 500 }} data-testid="claim-ask-hint">{c.hint}</Typography>}
      </Box>
      <Typography variant="body2" color="text.secondary">{t("askIntro")}</Typography>
      {c.hasLogin && <Alert severity="info" sx={{ textAlign: "left", width: "100%" }}>{t("askLogin")}</Alert>}
      <Stack direction={{ xs: "column", sm: "row-reverse" }} spacing={1} sx={{ width: "100%", justifyContent: "center" }}>
        <Button variant="contained" size="large" disabled={busy} onClick={onYes} data-testid="claim-yes" startIcon={<CheckRoundedIcon />}>
          {t("askYes")}</Button>
        <Button size="large" disabled={busy} onClick={onNo} data-testid="claim-no">{t("askNo")}</Button>
      </Stack>
    </Stack>
  );
}

export default function WhoAreYou({ givenName, surname, onDone, extraActions }: {
  givenName?: string | null; surname?: string | null; onDone: () => void; extraActions?: React.ReactNode;
}) {
  const t = useTranslations("family.who");
  const tf = useTranslations("family");
  const { data, isLoading } = useFamilyPersonsQuery({ withoutLogin: true, kind: "person" });
  const [claim, claimState] = useClaimFamilyPersonMutation();
  const [create, createState] = useCreateFamilyPersonMutation();
  const famErr = useFamilyError();
  const [picked, setPicked] = useState<string | null>(null);
  const [mode, setMode] = useState<"pick" | "new">("pick");
  const [v, setV] = useState({ givenName: givenName ?? "", surname: surname ?? "", gender: "x" as FamilyGender, birthDate: "" });
  const [birthValid, setBirthValid] = useState(true); // PartialDateField: incomplete/impossible input
  const [err, setErr] = useState<string | null>(null);
  const [q, setQ] = useState("");
  // "Wie bist du mit … verwandt?": what the NEW person (you) is of `other`; the inviter is preselected
  const { data: me } = useMeQuery();
  const inviter = me?.family?.inviter;
  const [rel, setRel] = useState<FamilyRelationUi | null>(null);
  const [other, setOther] = useState<string | null>(null);
  const [otherName, setOtherName] = useState("");
  const [relSkipped, setRelSkipped] = useState(false);
  const [relErr, setRelErr] = useState<{ text: string; soft: boolean } | null>(null);
  const presetDone = useRef(false);
  useEffect(() => {
    if (presetDone.current || !inviter) return;
    presetDone.current = true;
    setOther(inviter.personId);
    setOtherName(inviter.name);
  }, [inviter]);
  const pickOther = useCallback((id: string | null, row?: { displayName: string }) => { setOther(id); setOtherName(row?.displayName ?? ""); }, []);
  const pickRel = (k: FamilyRelationUi | null) => {
    setRel(k);
    setRelErr(null);
    const g = impliedGender(k); // "Tochter" while the gender is open → female
    if (g && v.gender === "x") setV({ ...v, gender: g });
  };
  // gender changed after picking a chip: its counterpart (Tochter ↔ Sohn …)
  useEffect(() => {
    if (rel && !relationFitsGender(rel, v.gender)) setRel(GENDER_TWIN[rel] ?? null);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [v.gender]);
  const skipRel = () => { setRel(null); setOther(null); setOtherName(""); setRelErr(null); setRelSkipped(true); };
  const withRel = !relSkipped && !!rel && !!other;
  const locale = useLocale();
  const [lookup, lookupState] = useLazyFamilyClaimCandidatesQuery();
  // open question: candidates for a name; then = create the new person after all candidates were declined
  const [ask, setAsk] = useState<{ key: string; list: FamilyClaimCandidate[]; idx: number; then: "create" | "none" } | null>(null);
  const declined = useRef<string[]>([]);
  useEffect(() => { declined.current = loadDeclined(); }, []);

  // claimable persons for a name (empty on errors, e.g. rate limit – never blocks creating yourself)
  const candidatesFor = useCallback(async (given: string, sur: string) => {
    if (!given.trim() || sur.trim().length < 2 || declined.current.includes(nameKey(given, sur))) return [];
    try {
      return (await lookup({ given: given.trim(), surname: sur.trim(), lang: locale }, true).unwrap()).candidates;
    } catch { return []; }
  }, [lookup, locale]);

  // the login already carries a name (invitation/sign-up): ask right away
  const asked = useRef(false);
  useEffect(() => {
    if (asked.current || !givenName?.trim() || !surname?.trim()) return;
    asked.current = true;
    void candidatesFor(givenName, surname).then((list) => {
      if (list.length) setAsk((a) => a ?? { key: nameKey(givenName, surname), list, idx: 0, then: "none" });
    });
  }, [givenName, surname, candidatesFor]);

  // Candidates without login (alive persons), best name matches first
  const candidates = useMemo(() => {
    const list = (data?.persons ?? []).filter((p) => !p.hasLogin && !p.deceased && p.kind === "person");
    const score = (p: (typeof list)[number]) => (norm(p.surname) === norm(surname) ? 2 : 0) + (norm(p.givenName) === norm(givenName) ? 3 : 0);
    const nq = norm(q);
    return list.filter((p) => !nq || norm(p.displayName).includes(nq)).sort((a, b) => score(b) - score(a) || a.displayName.localeCompare(b.displayName));
  }, [data, givenName, surname, q]);

  const doClaim = async () => {
    if (!picked) return;
    setErr(null);
    try { await claim(picked).unwrap(); onDone(); } catch (e) { setErr(famErr(e)); }
  };
  const doClaimCandidate = async (id: string) => {
    setErr(null);
    try { await claim(id).unwrap(); onDone(); } catch (e) { setErr(famErr(e)); }
  };
  const decline = () => {
    if (!ask) return;
    if (ask.idx + 1 < ask.list.length) { setAsk({ ...ask, idx: ask.idx + 1 }); return; }
    declined.current = [...declined.current, ask.key];
    saveDeclined(declined.current);
    setAsk(null);
    if (ask.then === "create") void doCreate(true);
  };
  const doCreate = async (skipCheck = false, force = false) => {
    setErr(null);
    setRelErr(null);
    if (!skipCheck) {
      const list = await candidatesFor(v.givenName, v.surname);
      if (list.length) { setAsk({ key: nameKey(v.givenName, v.surname), list, idx: 0, then: "create" }); return; }
    }
    try {
      await create({ body: { kind: "person", givenName: v.givenName.trim(), surname: v.surname.trim(), gender: v.gender, birthDate: v.birthDate || null, self: true,
        ...(withRel && rel && other ? { relation: { kind: apiKind(rel), otherId: other, ...partnerFields(rel) } } : {}),
        ...(force ? { force: true } : {}) } }).unwrap();
      onDone();
    } catch (e) {
      const c = errorCode(e) ?? "";
      if (withRel && RELATION_ERRORS.includes(c)) setRelErr({ text: famErr(e), soft: SOFT_CODES.includes(c) });
      else setErr(famErr(e));
    }
  };

  return (
    <Card data-testid="who-are-you">
      <CardContent>
        <Stack spacing={2}>
          {ask ? (
            <ClaimAsk c={ask.list[ask.idx]} n={ask.idx + 1} total={ask.list.length} busy={claimState.isLoading || createState.isLoading}
              onYes={() => doClaimCandidate(ask.list[ask.idx].id)} onNo={decline} />
          ) : (
          <Box>
            <Typography variant="h6">{t("title")}</Typography>
            <Typography color="text.secondary">{mode === "pick" ? t("intro") : t("newIntro")}</Typography>
          </Box>
          )}
          {!ask && mode === "pick" && (<>
            {(data?.persons.length ?? 0) > 8 && <TextField size="small" label={t("search")} value={q} onChange={(e) => setQ(e.target.value)} />}
            {!isLoading && candidates.length === 0 && <Alert severity="info">{t("none")}</Alert>}
            <List disablePadding sx={{ maxHeight: 360, overflowY: "auto" }}>
              {candidates.map((p) => (
                <ListItemButton key={p.id} selected={picked === p.id} onClick={() => setPicked(p.id)} data-testid="who-candidate" sx={{ borderRadius: 2 }}>
                  <ListItemAvatar><PersonAvatar name={p.displayName} photo={p.photo} size={40} /></ListItemAvatar>
                  <ListItemText primary={p.displayName} secondary={lifeSpan(p) || undefined} />
                  {picked === p.id && <CheckRoundedIcon color="primary" />}
                </ListItemButton>
              ))}
            </List>
            <Stack direction={{ xs: "column-reverse", sm: "row" }} spacing={1} sx={{ justifyContent: "flex-end" }}>
              {extraActions}
              <Button onClick={() => setMode("new")} data-testid="who-new">{t("notListed")}</Button>
              <Button variant="contained" disabled={!picked || claimState.isLoading} onClick={doClaim} data-testid="who-claim">{t("thatsMe")}</Button>
            </Stack>
          </>)}
          {!ask && mode === "new" && (<>
            <TextField label={tf("fields.givenName")} value={v.givenName} onChange={(e) => setV({ ...v, givenName: e.target.value })} required
              slotProps={{ htmlInput: { maxLength: 80, "data-testid": "who-given" } }} />
            <TextField label={tf("fields.surname")} value={v.surname} onChange={(e) => setV({ ...v, surname: e.target.value })} required
              slotProps={{ htmlInput: { maxLength: 80, "data-testid": "who-surname" } }} />
            <GenderToggle value={v.gender} onChange={(g) => setV({ ...v, gender: g })} />
            <PartialDateField label={tf("fields.birthDate")} value={v.birthDate} onChange={(b) => setV((o) => ({ ...o, birthDate: b }))} testId="who-birth" onValidChange={setBirthValid} />
            <Box sx={{ borderTop: 1, borderColor: "divider", pt: 2 }} data-testid="who-relation">
              {relSkipped ? (
                <Button size="small" onClick={() => setRelSkipped(false)} data-testid="who-rel-add">{t("relAdd")}</Button>
              ) : (
                <Stack spacing={1.5}>
                  <Box>
                    <Typography variant="subtitle1" sx={{ fontWeight: 600 }} data-testid="who-rel-title">
                      {other && otherName ? t("relTitle", { name: otherName }) : t("relTitleNone")}</Typography>
                    <Typography variant="body2" color="text.secondary">{t("relHint")}</Typography>
                  </Box>
                  <RelationChips value={rel} onChange={pickRel} gender={v.gender} deselectable />
                  <PersonPicker label={tf("addPerson.ofWhom")} value={other} kind="person" testId="who-rel-other"
                    relation={rel ? { kind: rel, subject: "new", gender: v.gender } : null} onChange={pickOther} />
                  {rel && other && (
                    <Alert severity="info" icon={false} data-testid="who-rel-sentence">{t(`youAre.${rel}`, { name: otherName || "…" })}</Alert>
                  )}
                  {relErr && <Alert severity="error" data-testid="who-rel-error"
                    action={relErr.soft ? <Button color="inherit" size="small" onClick={() => doCreate(true, true)} data-testid="who-rel-force">{tf("forceSave")}</Button> : undefined}>
                    {relErr.text}</Alert>}
                  <Box><Button size="small" onClick={skipRel} data-testid="who-rel-skip">{t("relSkip")}</Button></Box>
                </Stack>
              )}
            </Box>
            {lookupState.isFetching && <Box><LinearProgress /><Typography variant="caption" color="text.secondary">{t("checking")}</Typography></Box>}
            <Stack direction={{ xs: "column-reverse", sm: "row" }} spacing={1} sx={{ justifyContent: "flex-end" }}>
              {extraActions}
              <Button onClick={() => setMode("pick")}>{t("back")}</Button>
              <Button variant="contained" disabled={!v.givenName.trim() || !v.surname.trim() || !birthValid || createState.isLoading || lookupState.isFetching} onClick={() => doCreate()} data-testid="who-create">
                {t("create")}</Button>
            </Stack>
          </>)}
          {err && <Alert severity="error" data-testid="who-error">{err}</Alert>}
        </Stack>
      </CardContent>
    </Card>
  );
}
