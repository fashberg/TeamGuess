"use client";
// Person page (family tenants): card, relatives grouped, stored relations with creator + confirm/dispute,
// add relation / add a missing relative, edit/delete per authorization matrix (canEdit/canDelete from the API); every relation between two
// persons opens EditRelationDialog (change the type; partner wedding dates, sibling half flag).
import ConfirmDialog from "@/components/ConfirmDialog";
import { use, useState } from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useLocale, useTranslations } from "next-intl";
import {
  Alert, Box, Button, Card, CardContent, Chip, CircularProgress, Dialog, DialogActions, DialogContent, DialogTitle, IconButton, Stack, Tooltip, Typography,
} from "@mui/material";
import ArrowBackRoundedIcon from "@mui/icons-material/ArrowBackRounded";
import EditRoundedIcon from "@mui/icons-material/EditRounded";
import LinkRoundedIcon from "@mui/icons-material/LinkRounded";
import DeleteOutlineRoundedIcon from "@mui/icons-material/DeleteOutlineRounded";
import CheckRoundedIcon from "@mui/icons-material/CheckRounded";
import ReportGmailerrorredRoundedIcon from "@mui/icons-material/ReportGmailerrorredRounded";
import AccountTreeRoundedIcon from "@mui/icons-material/AccountTreeRounded";
import SportsEsportsRoundedIcon from "@mui/icons-material/SportsEsportsRounded";
import UndoRoundedIcon from "@mui/icons-material/UndoRounded";
import PersonAddAlt1RoundedIcon from "@mui/icons-material/PersonAddAlt1Rounded";
import { useMeQuery } from "@/lib/api";
import {
  useConfirmFamilyRelationMutation, useDeleteFamilyNotRecordedMutation, useDeleteFamilyPersonMutation, useDeleteFamilyRelationMutation,
  useDeleteFamilyCompleteMutation, useDisputeFamilyRelationMutation, useFamilyPersonQuery,
} from "@/lib/familyApi";
import { useSafe } from "@/lib/useSafe";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import type { FamilyRelation } from "@/lib/types";
import PersonAvatar from "@/components/PersonAvatar";
import ChatWithButton from "@/components/chat/ChatWithButton";
import FamilyPersonCard from "@/components/family/FamilyPersonCard";
import FamilyPersonForm from "@/components/family/FamilyPersonForm";
import Relatives from "@/components/family/Relatives";
import AddRelationDialog from "@/components/family/AddRelationDialog";
import AddPersonDialog from "@/components/family/AddPersonDialog";
import RelationSuggestions from "@/components/family/RelationSuggestions";
import FamilyPersonAudit from "@/components/family/FamilyPersonAudit";
import EditRelationDialog, { relationEditable, relationKindEditable } from "@/components/family/EditRelationDialog";
import { useConfirmChildrenComplete } from "@/components/family/completeness";
import { InviteRelativeButton } from "@/components/family/InviteRelative";

export default function FamilyPersonPage({ params }: { params: Promise<{ id: string }> }) {
  const { id } = use(params);
  const t = useTranslations("family");
  const tc = useTranslations("common");
  const td = useTranslations("deletion");
  const locale = useLocale();
  const router = useRouter();
  const search = useSearchParams();
  const dispatch = useAppDispatch();
  const safe = useSafe();
  const { data: me } = useMeQuery();
  const { data, isLoading, isError } = useFamilyPersonQuery({ id, lang: locale });
  const [editing, setEditing] = useState(search.get("edit") === "1");
  const [addRel, setAddRel] = useState(false);
  const [addPerson, setAddPerson] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [delPerson] = useDeleteFamilyPersonMutation();
  const [delRel] = useDeleteFamilyRelationMutation();
  const [delAsk, setDelAsk] = useState<{ id: string; text: string } | null>(null); // relation delete: ask first
  const [confirmRel] = useConfirmFamilyRelationMutation();
  const [disputeRel] = useDisputeFamilyRelationMutation();
  const [undoNotRecorded] = useDeleteFamilyNotRecordedMutation();
  const [editRel, setEditRel] = useState<FamilyRelation | null>(null);
  const tk = useTranslations("family.completeness");
  const confirmComplete = useConfirmChildrenComplete();
  const [undoComplete] = useDeleteFamilyCompleteMutation();

  if (isLoading) return <CircularProgress sx={{ mx: "auto", display: "block", mt: 6 }} />;
  if (isError || !data) return <Alert severity="info">{t("notFound")}</Alert>;
  const p = data.person;
  const self = me?.family?.personId === p.id;
  const isAdmin = me?.user.role === "tenant_admin" || me?.user.role === "super_admin";
  const canContribute = !!me?.family?.canContribute && !me.user.guest;

  // "Sind das alle Kinder?": status line (minors are implicitly complete → no line) + "Das sind alle" / undo
  const kids = p.kind === "person" && !data.completeness?.children.implicit ? data.completeness?.children : undefined;
  const kidsLine = !kids ? "" : kids.stale ? tk("childrenStale") : !kids.complete ? tk("childrenOpen")
    : tk(`${kids.childIds.length ? "childrenComplete" : "childrenNone"}${kids.by ? "By" : ""}`, { name: kids.by?.name ?? "" });

  const relText = (r: FamilyRelation) => {
    const label = r.label ? (locale === "en" ? r.label.en : r.label.de) : t(`relKind.${r.kind}`);
    const fmt = (d: string) => new Date(`${d}T12:00:00`).toLocaleDateString(locale, { day: "numeric", month: "short", year: "numeric" });
    const dates = [r.civilDate && t("civilShort", { date: fmt(r.civilDate) }), r.churchDate && t("churchShort", { date: fmt(r.churchDate) })].filter(Boolean).join(", ");
    return { label, dates };
  };

  return (
    <Stack spacing={2} data-testid="family-person">
      <Button component={Link} href="/family" startIcon={<ArrowBackRoundedIcon />} sx={{ alignSelf: "flex-start" }} color="inherit"
        onClick={(e) => { if (window.history.length > 1) { e.preventDefault(); window.history.back(); } }}>{tc("back")}</Button>

      {editing && data.canEdit ? (
        <Card><CardContent>
          <Typography variant="h6" sx={{ mb: 2 }}>{t("editPerson", { name: p.displayName })}</Typography>
          <FamilyPersonForm person={p} self={self} canPrivate={data.canPrivacy ?? (self || isAdmin)} canExclude={isAdmin || (!!data.canPrivacy && !self)} canPhoto={data.canPhoto ?? data.canEdit} canSetDeath={data.canSetDeath}
            submitLabel={tc("save")} onSaved={() => { setEditing(false); dispatch(pushToast({ message: tc("saved"), severity: "success" })); }}
            extraActions={<Button onClick={() => setEditing(false)}>{tc("cancel")}</Button>} />
        </CardContent></Card>
      ) : (
        <FamilyPersonCard person={p} showKinship={!self}
          action={data.canEdit ? (self
            ? <Button variant="outlined" startIcon={<EditRoundedIcon />} component={Link} href="/profile/edit">{tc("edit")}</Button>
            : <Button variant="outlined" startIcon={<EditRoundedIcon />} onClick={() => setEditing(true)} data-testid="person-edit">{tc("edit")}</Button>) : undefined}
          footer={p.createdBy ? <Typography variant="caption" color="text.secondary" component="div" sx={{ mt: 1 }}>{t("createdBy", { name: p.createdBy.name })}</Typography> : undefined} />
      )}

      {/* players with a login: chat in TeamGuess */}
      <ChatWithButton userId={p.userId} self={self} sx={{ alignSelf: "flex-start" }} />
      {/* relatives within reach without a used login: invite by email (renders nothing unless /family/invitable lists
          the person – a pending invitation already links an unused login, so don't check p.userId here) */}
      {!self && <InviteRelativeButton personId={p.id} variant="contained"
        staffFallback={!p.userId && !p.deceased && p.kind !== "pet" ? { personId: p.id, name: p.displayName } : null} />}
      <Card>
        <CardContent>
          <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1.5 }}>
            <Typography variant="h6" sx={{ flex: 1 }}>{t("relatives")}</Typography>
            {p.userId && <Button size="small" component={Link} href={`/people/${p.userId}`} data-testid="person-player-link" startIcon={<SportsEsportsRoundedIcon />}>{t("showPlayerProfile")}</Button>}
            {p.kind === "person" && <Button size="small" component={Link} href={`/family/tree?select=${p.id}`} data-testid="person-tree-link" startIcon={<AccountTreeRoundedIcon />}>{t("tree")}</Button>}
          </Stack>
          <Relatives relatives={data.relatives} collapsible />
          {Object.values(data.relatives).every((l) => !l?.length) && <Typography color="text.secondary">{t("noRelatives")}</Typography>}
          {!!p.notRecorded?.length && (
            <Stack direction="row" sx={{ flexWrap: "wrap", gap: 0.75, mt: 1.5 }} data-testid="not-recorded">
              {p.notRecorded.map((n) => (
                <Tooltip key={n.aspect} title={n.by ? t("notRecorded.by", { name: n.by.name }) : ""}>
                  <Chip size="small" variant="outlined" data-testid="not-recorded-note"
                    label={n.aspect === "pets" ? t("notRecorded.noPets") : t("notRecorded.line", { aspect: t(`notRecorded.aspects.${n.aspect}`) })}
                    onDelete={n.canUndo ? safe(async () => {
                      await undoNotRecorded({ id: p.id, aspect: n.aspect }).unwrap();
                      dispatch(pushToast({ message: t("notRecorded.undone"), severity: "success" }));
                    }) : undefined}
                    deleteIcon={<UndoRoundedIcon aria-label={t("notRecorded.undo")} data-testid="not-recorded-undo" />} />
                </Tooltip>
              ))}
            </Stack>
          )}
          {kids && (
            <Stack spacing={0.75} sx={{ mt: 1.5, alignItems: "flex-start" }} data-testid="children-complete">
              <Stack direction="row" spacing={0.5} sx={{ alignItems: "center", width: "100%" }}>
                <Typography variant="body2" sx={{ flex: 1, minWidth: 0 }} color={kids.complete && !kids.stale ? "success.main" : "text.secondary"}
                  data-testid="children-complete-status">{kidsLine}</Typography>
                {kids.canUndo && (
                  <Tooltip title={tk("undo")}><IconButton size="small" aria-label={tk("undo")} data-testid="children-complete-undo"
                    onClick={safe(async () => { await undoComplete({ id: p.id, aspect: "children" }).unwrap(); dispatch(pushToast({ message: tk("undone"), severity: "success" })); })}>
                    <UndoRoundedIcon fontSize="small" /></IconButton></Tooltip>
                )}
              </Stack>
              {kids.canSet && (!kids.complete || kids.stale) && (
                <Button size="small" variant="outlined" startIcon={<CheckRoundedIcon />} data-testid="children-complete-set"
                  onClick={() => confirmComplete(p.id, kids.childIds)}>{tk(kids.childIds.length ? "setAll" : "setNone")}</Button>
              )}
            </Stack>
          )}
          {canContribute && (
            <Stack spacing={1} sx={{ mt: 2, width: "fit-content", maxWidth: "100%" }}>{/* stretch: both buttons as wide as the wider one */}
              <Button variant="contained" startIcon={<LinkRoundedIcon />} onClick={() => setAddRel(true)} data-testid="add-relation">
                {p.kind === "pet" ? t("addOwner") : t("addRelationShort")}</Button>
              {/* a relative not in the tree yet: create them right away, already linked to this person */}
              {p.kind === "person" && <Button variant="outlined" startIcon={<PersonAddAlt1RoundedIcon />} onClick={() => setAddPerson(true)}
                data-testid="person-add-missing">{t("addMissing")}</Button>}
            </Stack>
          )}
        </CardContent>
      </Card>

      {data.relations.length > 0 && (
        <Card data-testid="relations">
          <CardContent>
            <Typography variant="h6" sx={{ mb: 1 }}>{t("storedRelations")}</Typography>
            <Stack spacing={1.25}>
              {data.relations.map((r) => {
                const { label, dates } = relText(r);
                return (
                  <Stack key={r.id} direction="row" spacing={1.25} sx={{ alignItems: "center" }} data-testid="relation-row">
                    {r.other && <PersonAvatar name={r.other.name} photo={r.other.photo} size={36} />}
                    <Box sx={{ flex: 1, minWidth: 0 }}>
                      <Typography sx={{ lineHeight: 1.3 }}>
                        {label}{" "}
                        {r.other && <Box component={Link} href={`/family/${r.other.id}`} sx={{ fontWeight: 700, color: "inherit" }}>{r.other.name}</Box>}
                        {dates && <Typography component="span" color="text.secondary"> · {dates}</Typography>}
                      </Typography>
                      <Typography variant="caption" color="text.secondary" component="div">
                        {[r.witnesses?.length && t("witnessesLine", { names: r.witnesses.map((w) => w.name).join(", ") }),
                          r.createdBy && t("enteredBy", { name: r.createdBy.name }), r.confirmed === false && t("unconfirmed")].filter(Boolean).join(" · ")}
                      </Typography>
                    </Box>
                    {r.canConfirm && r.confirmed === false && (<>
                      <Tooltip title={t("confirm")}><IconButton size="small" color="success" onClick={safe(() => confirmRel(r.id).unwrap())} data-testid="relation-confirm">
                        <CheckRoundedIcon fontSize="small" /></IconButton></Tooltip>
                      <Tooltip title={t("dispute")}><IconButton size="small" color="warning" data-testid="relation-dispute"
                        onClick={safe(async () => { await disputeRel(r.id).unwrap(); dispatch(pushToast({ message: t("disputed"), severity: "info" })); })}>
                        <ReportGmailerrorredRoundedIcon fontSize="small" /></IconButton></Tooltip>
                    </>)}
                    {r.canEdit && (relationEditable(r) || relationKindEditable(r, p.kind)) && (
                      <Tooltip title={t("editRelation.button")}><IconButton size="small" onClick={() => setEditRel(r)} data-testid="relation-edit"
                        aria-label={t("editRelation.button")}><EditRoundedIcon fontSize="small" /></IconButton></Tooltip>
                    )}
                    {r.canDelete && (
                      <Tooltip title={tc("delete")}><IconButton size="small" onClick={() => setDelAsk({ id: r.id, text: `${label} ${r.other?.name ?? ""}`.trim() })} data-testid="relation-delete">
                        <DeleteOutlineRoundedIcon fontSize="small" /></IconButton></Tooltip>
                    )}
                  </Stack>
                );
              })}
            </Stack>
            {/* "Passt das auch?": likely missing relations with quick answers, right below the stored ones */}
            {canContribute && p.kind !== "pet" && <Box sx={{ mt: 2 }}><RelationSuggestions personId={p.id} /></Box>}
          </CardContent>
        </Card>
      )}

      {/* admins only (tenant_admin / super admin): who changed what about this person */}
      {isAdmin && <Card><CardContent sx={{ "&:last-child": { pb: 2 } }}><FamilyPersonAudit key={p.id} id={p.id} defaultOpen={search.get("history") === "1"} /></CardContent></Card>}

      {data.canDelete && !self && (
        <Button color="error" startIcon={<DeleteOutlineRoundedIcon />} sx={{ alignSelf: "flex-start" }} onClick={() => setConfirmDelete(true)} data-testid="person-delete">
          {t("deletePerson")}</Button>
      )}
      <Dialog open={confirmDelete} onClose={() => setConfirmDelete(false)}>
        <DialogTitle>{t("deletePerson")}</DialogTitle>
        <DialogContent>
          <Stack spacing={1.5}>
            <Typography>{td("familyDeleteText", { name: p.displayName })}</Typography>
            {isAdmin && p.hasLogin && <Typography data-testid="person-delete-login">{td("familyDeleteLogin")}</Typography>}
            <Typography color="text.secondary">{td("familyRestoreHint", { days: 30 })}</Typography>
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setConfirmDelete(false)}>{tc("cancel")}</Button>
          <Button color="error" variant="contained" data-testid="person-delete-confirm"
            onClick={safe(async () => { await delPerson({ id: p.id }).unwrap(); router.replace("/family"); })}>{tc("delete")}</Button>
        </DialogActions>
      </Dialog>
      {addPerson && <AddPersonDialog open onClose={() => setAddPerson(false)} preset={{ ofPersonId: p.id, ofPersonName: p.displayName }} />}
      {addRel && <AddRelationDialog open onClose={() => setAddRel(false)} person={{ id: p.id, name: p.displayName, kind: p.kind }} canForce={isAdmin} />}
      {editRel && <EditRelationDialog relation={editRel} subjectId={p.id} subjectName={p.displayName} title={((x) => x.charAt(0).toUpperCase() + x.slice(1))(`${relText(editRel).label} ${editRel.other?.name ?? ""}`.trim())} onClose={() => setEditRel(null)}
        onSaved={() => dispatch(pushToast({ message: t("editRelation.saved"), severity: "success" }))} />}
      <ConfirmDialog open={!!delAsk} title={t("deleteRelationTitle")} text={delAsk?.text} confirmLabel={tc("delete")}
        onConfirm={safe(async () => { if (delAsk) await delRel(delAsk.id).unwrap(); })} onClose={() => setDelAsk(null)} />
    </Stack>
  );
}
