"use client";
// "Deine Familien-Aufgaben" on /profile: server-computed to-dos (§5.2). Each item opens the matching dialog.
// The server rotates the pool (pinned first, then shuffled per day, put-off ones last); the card shows a window
// of it, so handled / skipped / not-recorded to-dos make room for the next ones.
import ConfirmDialog from "@/components/ConfirmDialog";
import { useState } from "react";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import { Box, Button, Card, CardContent, Chip, Skeleton, Stack, Typography } from "@mui/material";
import ChecklistRoundedIcon from "@mui/icons-material/ChecklistRounded";
import { useMyReferralQuery } from "@/lib/api";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import EditFamilyPersonDialog from "@/components/family/EditFamilyPersonDialog";
import { useSafe } from "@/lib/useSafe";
import {
  useAcceptFamilySuggestionMutation, useConfirmFamilyPersonMutation, useConfirmFamilyRelationMutation, useCreateFamilyRelationMutation, useRejectFamilySuggestionMutation, useResidenceGuessMutation, useGenderAnswerMutation, useDisputeFamilyRelationMutation, useFamilyTodosQuery,
  useDeleteFamilyRelationMutation, useUpdateFamilyRelationMutation, usePutFamilyPhotoMutation, useSetFamilyNotRecordedMutation, useSkipFamilyTodoMutation, useConfirmFamilyClaimMutation,
} from "@/lib/familyApi";
import { kinLabel, usePointsToast } from "./common";
import type { FamilyCompletePreset, FamilyRelationUi, FamilyTodo } from "@/lib/types";
import PersonAvatar from "@/components/PersonAvatar";
import { useConfirmChildrenComplete } from "./completeness";
import AddPersonDialog, { type AddPersonPreset } from "./AddPersonDialog";
import AddRelationDialog, { type RelationTarget } from "./AddRelationDialog";
import EditRelationDialog from "./EditRelationDialog";
import PhotoCropper from "@/components/PhotoCropper";
import { usePhotoError } from "@/components/ProfileForm";
import { InviteRelativeDialog, useInvitable } from "./InviteRelative";
import type { FamilyInvitable } from "@/lib/familyApi";

const UI_KINDS: FamilyRelationUi[] = ["mother", "father", "child", "daughter", "son", "sister", "brother", "married", "partner", "godmother", "godfather", "pet", "owner"];
const uiKind = (k?: string): FamilyRelationUi | undefined => (UI_KINDS.includes(k as FamilyRelationUi) ? (k as FamilyRelationUi) : undefined);
/** Relation kinds a to-do asks for (preset.kinds) → the relation dialog offers only these. */
const uiKinds = (ks?: string[]): FamilyRelationUi[] | undefined => {
  const out = (ks ?? []).map(uiKind).filter((k): k is FamilyRelationUi => !!k);
  return out.length ? out : undefined;
};
/** Label of the "don't record" option per aspect. */
const notRecordLabel = (aspect: string) =>
  aspect === "pets" ? "pets" : aspect === "invite" ? "invite" : aspect === "birthday" || aspect === "photo" || aspect === "wedding" ? "field" : "relation";
/** Visible to-dos at a time (compact: home page). */
const WINDOW = 5;
const WINDOW_COMPACT = 3;

export default function FamilyTodoCard({ selfId, compact }: { selfId?: string | null; compact?: boolean }) {
  const t = useTranslations("family");
  const dispatch = useAppDispatch();
  const safe = useSafe();
  const { data, isLoading, isError, refetch } = useFamilyTodosQuery();
  const { data: ref } = useMyReferralQuery();
  const [confirmRel] = useConfirmFamilyRelationMutation();
  const [disputeRel] = useDisputeFamilyRelationMutation();
  const [confirmPerson] = useConfirmFamilyPersonMutation();
  const [confirmClaim] = useConfirmFamilyClaimMutation();
  const [addPerson, setAddPerson] = useState<AddPersonPreset | null>(null);
  const [addRel, setAddRel] = useState<{ target: RelationTarget; kind?: FamilyRelationUi; kinds?: FamilyRelationUi[] } | null>(null);
  const [setNotRecorded] = useSetFamilyNotRecordedMutation();
  const [skipTodo] = useSkipFamilyTodoMutation();
  const [windowSize, setWindowSize] = useState(WINDOW);
  const [wedding, setWedding] = useState<{ id: string; name: string; civilDate?: string | null; churchDate?: string | null } | null>(null);
  const [updateRel] = useUpdateFamilyRelationMutation();
  const [createRel] = useCreateFamilyRelationMutation();
  const [acceptSuggestion] = useAcceptFamilySuggestionMutation();
  const [rejectSuggestion] = useRejectFamilySuggestionMutation();
  const [deleteRel] = useDeleteFamilyRelationMutation();
  const [residenceGuess] = useResidenceGuessMutation();
  const [genderAnswer] = useGenderAnswerMutation();
  const tg = useTranslations("family.gender");
  const [editPerson, setEditPerson] = useState<string | null>(null); // "Stimmt nicht" on a residence guess → edit the person right away
  const [photoFor, setPhotoFor] = useState<string | null>(null); // "Hast du ein Foto von …?" → photo dialog right away
  const [putPhoto] = usePutFamilyPhotoMutation();
  const photoErr = usePhotoError();
  const [delAsk, setDelAsk] = useState<{ id: string; text: string } | null>(null); // relation delete: ask first
  const pointsToast = usePointsToast();
  const locale = useLocale();
  const tc = useTranslations("common");
  const tk = useTranslations("family.completeness");
  const confirmComplete = useConfirmChildrenComplete();
  const invitable = useInvitable({ skip: !data?.items.some((x) => (x.action ?? x.kind) === "invite") });
  const [inviteFor, setInviteFor] = useState<FamilyInvitable | null>(null); // relative within reach → email invitation

  if (isError) return null; // endpoint missing (older backend) → no card
  if (isLoading) return <Card><CardContent><Skeleton height={64} /></CardContent></Card>;
  const items = data?.items ?? [];
  const total = data?.count ?? items.length;
  if (compact && items.length === 0) return null;
  const shown = items.slice(0, compact ? WINDOW_COMPACT : windowSize);

  const fieldName = (f: string) => (t.has(`fields.${f}`) ? t(`fields.${f}`) : f);
  const text = (x: FamilyTodo) => (locale === "en" ? x.textEn || x.text : x.text) || (t.has(`todos.${x.kind}`)
    ? t(`todos.${x.kind}`, { name: x.personName ?? "", kinship: kinLabel(x.kinship, locale),
      field: (x.fields ?? (x.field ? [x.field] : [])).map(fieldName).join(", ") })
    : x.kind);

  // the person's name in the text links to their page ("Wann hat [Daniel Vogt] Geburtstag?")
  const linkName = (txt: string, x: FamilyTodo) => {
    const name = x.personName;
    const i = name && x.personId && !name.includes(" & ") ? txt.indexOf(name) : -1;
    if (i < 0) return txt;
    return <>{txt.slice(0, i)}<Box component={Link} href={`/family/${x.personId}`} data-testid="todo-person-link"
      sx={{ color: "inherit", fontWeight: 700, textDecorationColor: "currentColor" }}>{name}</Box>{txt.slice(i + name!.length)}</>;
  };

  const invite = async () => {
    if (!ref) return;
    try {
      if (typeof navigator.share === "function") await navigator.share({ title: "TeamGuess", text: t("inviteShareText"), url: ref.link });
      else { await navigator.clipboard.writeText(ref.link); dispatch(pushToast({ message: t("linkCopied"), severity: "success" })); }
    } catch { /* cancelled */ }
  };

  const action = (x: FamilyTodo) => {
    const target: RelationTarget | null = x.personId ? { id: x.personId, name: x.personName ?? "", kind: "person" } : null;
    const editHref = x.personId && x.personId !== selfId ? `/family/${x.personId}?edit=1` : "/profile/edit";
    if (x.kind === "missing_partner" && x.preset?.personId && x.preset.otherId) {
      const pair = { personId: x.preset.personId, otherId: x.preset.otherId };
      return (
        <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1 }}>
          {([["married", true, "current"], ["partner", false, "current"], ["wasMarried", true, "former"], ["wasPartner", false, "former"]] as const).map(([k, married, status]) => (
            <Button key={k} size="small" variant={status === "current" ? "contained" : "outlined"} data-testid={`todo-pair-${k}`}
              onClick={safe(async () => pointsToast(await createRel({ kind: married ? "married" : "partner", ...pair, married, status }).unwrap(), "relation"))}>
              {t(`pair.${k}`)}</Button>
          ))}
        </Stack>
      );
    }
    if (x.kind === "pet_owner_missing" && x.personId) {
      return <Button size="small" variant="contained" data-testid="todo-pet-owner"
        onClick={() => setAddRel({ target: { id: x.personId!, name: x.personName ?? "", kind: "pet" }, kind: "owner", kinds: ["owner"] })}>{t("addOwner")}</Button>;
    }
    switch (x.action ?? x.kind) {
      case "confirm_complete": { // "Sind das alle Kinder von …?" → Ja, das sind alle / Es fehlt noch jemand (add dialog, child preset)
        const pre = x.preset as FamilyCompletePreset | undefined;
        if (!x.personId || !pre) return null;
        return ( // fragment: the buttons wrap inside the action row, the points chip follows them
          <>
            <Button size="small" variant="contained" data-testid="todo-complete-yes"
              onClick={() => confirmComplete(x.personId!, pre.childIds)}>{tk(pre.childless ? "noChildren" : "yesAll")}</Button>
            <Button size="small" data-testid="todo-complete-missing"
              onClick={() => setAddPerson({ relation: "child", ofPersonId: x.personId, ofPersonName: x.personName })}>
              {pre.childless ? tk(pre.viewer === "self" ? "hasChildrenSelf" : "hasChildren") : tk("missing")}</Button>
          </>
        );
      }
      case "suggestion": { // relation guess: "Stimmt so" creates it, "Falsch" stores the no – both +25
        const pre = x.preset as { kind?: string; personId?: string; otherId?: string; subject?: string } | undefined;
        if (!pre?.kind || !pre.personId || !pre.otherId) return null;
        const arg = { subject: pre.subject ?? pre.otherId, kind: pre.kind, personId: pre.personId, otherId: pre.otherId };
        return (
          <Stack direction="row" spacing={1}>
            <Button size="small" variant="contained" data-testid="todo-suggestion-yes"
              onClick={safe(async () => pointsToast(await acceptSuggestion(arg).unwrap(), "relation"))}>{t("suggest.yes", { points: x.points ?? 25 })}</Button>
            <Button size="small" data-testid="todo-suggestion-no"
              onClick={safe(async () => pointsToast(await rejectSuggestion(arg).unwrap(), "relation"))}>{t("suggest.no", { points: x.points ?? 25 })}</Button>
          </Stack>
        );
      }
      case "residence_guess": { // "Wohnt … auch in Kassel?" → Stimmt so / Stimmt nicht; several places → one button each + "Nichts davon"
        const places = (x.preset as { places?: string[] } | undefined)?.places ?? [];
        if (!x.personId || places.length === 0) return null;
        const pts = x.points ?? 25;
        const yes = (value: string) => safe(async () => pointsToast(await residenceGuess({ id: x.personId!, value }).unwrap(), "person"));
        const no = safe(async () => { pointsToast(await residenceGuess({ id: x.personId!, reject: places }).unwrap(), "person"); setEditPerson(x.personId!); });
        return (
          <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1 }}>
            {places.length === 1
              ? <Button size="small" variant="contained" onClick={yes(places[0])} data-testid="todo-residence-yes">{t("suggest.yes", { points: pts })}</Button>
              : places.map((pl) => <Button key={pl} size="small" variant="contained" onClick={yes(pl)} data-testid="todo-residence-option">{`${pl} (+${pts})`}</Button>)}
            <Button size="small" onClick={no} data-testid="todo-residence-no">
              {t(places.length === 1 ? "suggest.notCorrect" : "suggest.none", { points: pts })}</Button>
          </Stack>
        );
      }
      case "gender_answer": { // "Ist Kim männlich oder weiblich?" → Männlich / Weiblich / Nichts davon (+25 each)
        if (!x.personId) return null;
        const pts = x.points ?? 25;
        const answer = (body: { gender?: "m" | "f"; none?: boolean }) =>
          safe(async () => pointsToast(await genderAnswer({ id: x.personId!, ...body }).unwrap(), "person"));
        const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
        return (
          <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1 }}>
            <Button size="small" variant="contained" onClick={answer({ gender: "m" })} data-testid="todo-gender-m">{`${cap(tg("m"))} (+${pts})`}</Button>
            <Button size="small" variant="contained" onClick={answer({ gender: "f" })} data-testid="todo-gender-f">{`${cap(tg("f"))} (+${pts})`}</Button>
            <Button size="small" onClick={answer({ none: true })} data-testid="todo-gender-none">{t("suggest.none", { points: pts })}</Button>
          </Stack>
        );
      }
      case "review_relation": // admins: disputed fact → keep (confirm) or delete
        return x.relationId ? (
          <Stack direction="row" spacing={1}>
            <Button size="small" variant="contained" onClick={safe(() => confirmRel(x.relationId!).unwrap())} data-testid="todo-review-keep">{t("reviewKeep")}</Button>
            <Button size="small" color="error" onClick={() => setDelAsk({ id: x.relationId!, text: text(x) })} data-testid="todo-review-delete">{tc("delete")}</Button>
          </Stack>
        ) : null;
      case "wedding_yesno": { // "Haben A & B kirchlich geheiratet?" – yes → dates editor, no → noChurch / noCivil
        const church = x.preset?.which === "church";
        return x.relationId ? (
          <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1 }}>
            <Button size="small" variant="contained" data-testid="todo-wedding-yes"
              onClick={() => setWedding({ id: x.relationId!, name: x.personName ?? "", civilDate: x.preset?.civilDate, churchDate: x.preset?.churchDate })}>
              {t("weddingYes")}</Button>
            <Button size="small" variant="outlined" data-testid="todo-wedding-no"
              onClick={safe(() => updateRel({ id: x.relationId!, body: church ? { noChurch: true } : { noCivil: true } }).unwrap())}>{t("weddingNo")}</Button>
          </Stack>
        ) : null;
      }
      case "confirm_relation":
      case "unconfirmed_fact":
        return x.relationId ? (
          <Stack direction="row" spacing={1}>
            <Button size="small" variant="contained" onClick={safe(() => confirmRel(x.relationId!).unwrap())} data-testid="todo-confirm">{t("confirm")}</Button>
            <Button size="small" color="error" onClick={safe(async () => { await disputeRel(x.relationId!).unwrap(); dispatch(pushToast({ message: t("disputed"), severity: "info" })); })}
              data-testid="todo-dispute">{t("dispute")}</Button>
          </Stack>
        ) : null;
      case "confirm_claim": // visibility filter: "Is <login> really <person>?" – only confirm; doubts go to the moderators
        return x.personId ? <Button size="small" variant="contained" data-testid="todo-confirm-claim"
          onClick={safe(async () => { await confirmClaim(x.personId!).unwrap(); dispatch(pushToast({ message: t("claimConfirmed"), severity: "success" })); })}>
          {t("confirmClaim", { name: x.personName ?? "" })}</Button> : null;
      case "confirm_person":
      case "confirm_self":
        return x.personId ? <Button size="small" variant="contained" onClick={safe(() => confirmPerson(x.personId!).unwrap())} data-testid="todo-confirm-self">{t("confirmSelf")}</Button> : null;
      case "add_relation":
      case "missing_parents":
      case "missing_father":
      case "missing_mother":
      case "missing_parent":
      case "missing_partner":
      case "isolated_person":
        return target ? (
          <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1 }}>
            <Button size="small" variant="contained" onClick={() => setAddRel({ target, kind: uiKind(x.preset?.kind), kinds: uiKinds(x.preset?.kinds) })} data-testid="todo-add-relation">
              {t("todoChoose")}</Button>
            {x.kind !== "isolated_person" && x.kind !== "missing_partner" && (
              <Button size="small" onClick={() => setAddPerson({ relation: uiKind(x.preset?.kind), relations: uiKinds(x.preset?.kinds), ofPersonId: x.personId, ofPersonName: x.personName })}
                data-testid="todo-add-person">{t("todoNewPerson")}</Button>
            )}
          </Stack>
        ) : null;
      case "add_person":
      case "add_pets":
        return <Button size="small" variant="contained" onClick={() => setAddPerson({ kind: x.kind === "add_pets" ? "pet" : undefined, relation: uiKind(x.preset?.kind),
          ofPersonId: x.preset?.ofPersonId ?? selfId ?? undefined })} data-testid="todo-add">{x.kind === "add_pets" ? t("addPet") : t("addPersonShort")}</Button>;
      case "upload_photo":
        return x.personId ? <Button size="small" variant="contained" onClick={() => setPhotoFor(x.personId!)} data-testid="todo-photo">{t("addPhoto")}</Button> : null;
      case "invite": { // relative within 2 steps → personal invitation by email; otherwise share the referral link
        const target = invitable.byId(x.personId);
        if (target) return <Button size="small" variant="contained" onClick={() => setInviteFor(target)} data-testid="todo-invite-email">{t("invite")}</Button>;
        return <Button size="small" variant="contained" onClick={invite} disabled={!ref} data-testid="todo-invite">{t("invite")}</Button>;
      }
      default:
        return <Button size="small" variant="outlined" component={Link} href={editHref} data-testid="todo-edit">{t("complete")}</Button>;
    }
  };

  return (
    <Card data-testid="family-todos">
      <CardContent>
        <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1 }}>
          <ChecklistRoundedIcon color="primary" />
          <Typography variant="h6" sx={{ flex: 1 }}>{t("todosTitle")}</Typography>
          {items.length > 0 && <Chip size="small" color="warning" label={total} data-testid="todo-count" />}
        </Stack>
        {items.length === 0 && <Typography color="text.secondary" data-testid="todos-empty">{t("todosEmpty")}</Typography>}
        <Stack spacing={1.5} divider={<Box sx={{ borderTop: 1, borderColor: "divider" }} />}>
          {shown.map((x, i) => (
            <Stack key={x.key ?? `${x.kind}-${x.personId ?? x.relationId ?? i}`} spacing={0.75} data-testid={`todo-${x.kind}`} data-todo-key={x.key}>
              <Stack direction="row" spacing={1} sx={{ alignItems: "flex-start" }}>
                <Typography sx={{ flex: 1, minWidth: 0 }}>{linkName(text(x), x)}</Typography>
              </Stack>
              {x.action === "confirm_complete" && !!(x.preset as FamilyCompletePreset | undefined)?.children?.length && (
                // the known children, so "Ja, das sind alle" is answered against what is actually recorded
                <Stack direction="row" sx={{ flexWrap: "wrap", columnGap: 1.5, rowGap: 0.75 }} data-testid="todo-complete-children">
                  {(x.preset as FamilyCompletePreset).children.map((c) => (
                    <Stack key={c.id} direction="row" spacing={0.75} component={Link} href={`/family/${c.id}`} data-testid="todo-complete-child"
                      sx={{ alignItems: "center", color: "inherit", textDecoration: "none" }}>
                      <PersonAvatar name={c.name} photo={c.photo} size={24} peek={false} />
                      <Typography variant="body2">{c.name}</Typography>
                    </Stack>
                  ))}
                </Stack>
              )}
              <Stack direction="row" sx={{ flexWrap: "wrap", gap: 1, alignItems: "center" }}>
                {/* points belong to the main action only – "nicht erfassen"/"Später" give none, so they sit apart on the right */}
                <Stack direction="row" sx={{ alignItems: "center", flexWrap: "wrap", gap: 0.75 }}>
                  {action(x)}
                  {!!x.points && <Chip size="small" variant="outlined" color="warning" label={`+${x.points}`} data-testid="todo-points" />}
                </Stack>
                <Box sx={{ flex: 1 }} />
                {x.notRecord && x.personId && (
                  <Button size="small" color="inherit" sx={{ color: "text.secondary" }} data-testid="todo-not-record"
                    onClick={safe(async () => {
                      await setNotRecorded({ id: x.personId!, aspect: x.notRecord! }).unwrap();
                      dispatch(pushToast({ message: t(x.notRecord === "pets" ? "notRecorded.toastPets" : "notRecorded.toast"), severity: "success" }));
                    })}>
                    {t(`notRecorded.action.${notRecordLabel(x.notRecord)}`)}</Button>
                )}
                {x.key && !x.pinned && total > shown.length && ( // "Später": only useful when others can move up
                  <Button size="small" color="inherit" sx={{ color: "text.secondary" }} data-testid="todo-skip"
                    onClick={safe(() => skipTodo(x.key!).unwrap())}>{t("todoSkip")}</Button>
                )}
              </Stack>
            </Stack>
          ))}
        </Stack>
        {compact && total > shown.length && (
          <Button component={Link} href="/profile#todos" size="small" sx={{ mt: 1, px: 0 }}>{t("todosAll", { count: total })} →</Button>
        )}
        {!compact && total > shown.length && (
          <Stack direction="row" spacing={1} sx={{ mt: 1.5, alignItems: "center" }}>
            <Typography variant="body2" color="text.secondary" sx={{ flex: 1 }} data-testid="todos-more">{t("todosMore", { count: total - shown.length })}</Typography>
            {items.length > shown.length && (
              <Button size="small" onClick={() => setWindowSize((n) => n + WINDOW)} data-testid="todos-show-more">{t("todosShowMore")}</Button>
            )}
          </Stack>
        )}
      </CardContent>
      {inviteFor && <InviteRelativeDialog person={inviteFor} open onClose={() => setInviteFor(null)} />}
      {editPerson && <EditFamilyPersonDialog id={editPerson} onClose={() => setEditPerson(null)} />}
      {photoFor && <PhotoCropper open onClose={() => setPhotoFor(null)}
        onSave={async (b) => { try { await putPhoto({ id: photoFor, photo: b }).unwrap(); } catch (x) { throw photoErr(x); } pointsToast(undefined, "person"); }} />}
      {addPerson && <AddPersonDialog open onClose={() => { setAddPerson(null); refetch(); }} preset={addPerson} />}
      {wedding && <EditRelationDialog relation={{ id: wedding.id, kind: "partner", married: true, civilDate: wedding.civilDate, churchDate: wedding.churchDate }} datesOnly
        title={t("weddingTitle", { names: wedding.name })} onClose={() => setWedding(null)} />}
      {addRel && <AddRelationDialog open onClose={() => setAddRel(null)} person={addRel.target} presetKind={addRel.kind} presetKinds={addRel.kinds} />}
      <ConfirmDialog open={!!delAsk} title={t("deleteRelationTitle")} text={delAsk?.text} confirmLabel={tc("delete")}
        onConfirm={safe(async () => { if (delAsk) await deleteRel(delAsk.id).unwrap(); })} onClose={() => setDelAsk(null)} />
    </Card>
  );
}
