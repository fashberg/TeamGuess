"use client";
// Admin → Moderation in family tenants: persons and relations entered by players that no moderator has looked at
// yet, plus disputed relations ("Stimmt nicht"). One click approves (relation confirmed, the concerned person's
// "Stimmt das?" disappears) or rejects (soft delete, the contributor loses the points booked for it). Rejecting asks
// for a reason (dialog – no accidental rejects); rejected entries are listed below and can be restored (back in the
// queue, points booked again).
import Link from "next/link";
import { useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Box, Button, Card, Chip, DialogActions, DialogContent, DialogTitle, Link as MuiLink, Stack, TextField, Typography } from "@mui/material";
import RestoreRoundedIcon from "@mui/icons-material/RestoreRounded";
import GuardedDialog from "@/components/GuardedDialog";
import CheckRoundedIcon from "@mui/icons-material/CheckRounded";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import DoneAllRoundedIcon from "@mui/icons-material/DoneAllRounded";
import {
  useApproveAllFamilyMutation, useFamilyModerationQuery, useFamilyRejectionsQuery, useModerateFamilyMutation, useRestoreFamilyRejectionMutation,
  type FamilyModItem, type FamilyRejection,
} from "@/lib/familyModerationApi";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { useSafe } from "@/lib/useSafe";

function Row({ it, tenant, busy, onAction }: {
  it: FamilyModItem; tenant?: string; busy: boolean; onAction: (it: FamilyModItem, approve: boolean) => void;
}) {
  const t = useTranslations("familyModeration");
  const locale = useLocale();
  const date = (iso: string) => new Date(iso).toLocaleString(locale, { dateStyle: "short", timeStyle: "short" });
  const text = locale === "en" ? it.textEn || it.text : it.text || it.textEn;
  const typeLabel = it.type === "relation" ? t("typeRelation") : it.type === "claim" ? t("typeClaim") : it.kind === "pet" ? t("typePet") : t("typePerson");
  // claim: "<login> says they are <person>" – the backend sentence when present, else built from the fields
  const claimer = it.user?.name ?? it.createdBy?.name ?? t("unknown");
  const claimText = it.type === "claim" && !(it.text || it.textEn) ? t("claimText", { user: claimer, person: it.persons?.[0]?.name ?? "?" }) : null;
  return (
    <Box data-testid="family-mod-item" data-type={it.type} data-id={it.id} sx={{ p: 1.5, borderBottom: 1, borderColor: "divider" }}>
      <Stack direction="row" spacing={1} useFlexGap sx={{ mb: 0.75, flexWrap: "wrap", rowGap: 0.5, alignItems: "center" }}>
        <Chip size="small" variant="outlined" label={typeLabel} />
        {it.type === "claim" ? <Chip size="small" color="info" label={t("claimPending")} data-testid="family-mod-claim" />
          : it.reason === "disputed"
          ? <Chip size="small" color="warning" label={t("disputed")} data-testid="family-mod-disputed" />
          : <Chip size="small" color="info" label={t("new")} />}
        {it.type === "relation" && it.reason === "new" && !it.confirmed && (
          <Typography variant="caption" color="text.secondary">{t("awaitingConfirmation")}</Typography>
        )}
      </Stack>
      <Typography sx={{ fontWeight: 700, overflowWrap: "anywhere" }} data-testid="family-mod-text">{claimText ?? text}</Typography>
      <Typography variant="caption" color="text.secondary" component="div" sx={{ mt: 0.25 }}>
        {it.type === "claim" ? t("claimedBy", { name: claimer, date: date(it.createdAt) })
          : t("enteredBy", { name: it.createdBy?.name ?? t("unknown"), date: date(it.createdAt) })}
        {it.disputedBy && <> · {t("disputedBy", { name: it.disputedBy.name, date: it.disputedAt ? date(it.disputedAt) : "—" })}</>}
      </Typography>
      <Stack direction={{ xs: "column", sm: "row" }} spacing={1} useFlexGap sx={{ mt: 1, alignItems: { xs: "stretch", sm: "center" }, flexWrap: "wrap" }}>
        <Stack direction="row" spacing={1.5} useFlexGap sx={{ flexWrap: "wrap", rowGap: 0.5, minWidth: 0 }}>
          {(it.persons ?? []).map((p) => tenant
            ? <Typography key={p.id} variant="body2">{p.name}</Typography> // foreign tenant (platform admin): no player page
            : <MuiLink key={p.id} component={Link} href={`/family/${p.id}`} underline="hover" variant="body2"
                data-testid="family-mod-person-link" sx={{ overflowWrap: "anywhere" }}>{p.name} →</MuiLink>)}
        </Stack>
        <Box sx={{ flex: 1, display: { xs: "none", sm: "block" } }} />
        <Button size="small" variant="outlined" color="success" startIcon={<CheckRoundedIcon />} disabled={busy}
          onClick={() => onAction(it, true)} data-testid="family-mod-approve">{t("approve")}</Button>
        {!(it.type === "person" && it.hasLogin) && (
          <Button size="small" variant="outlined" color="error" startIcon={<CloseRoundedIcon />} disabled={busy}
            onClick={() => onAction(it, false)} data-testid="family-mod-reject">{it.type === "claim" ? t("rejectClaim") : t("reject")}</Button>
        )}
      </Stack>
    </Box>
  );
}

/** Max. length of a rejection reason (backend maxRejectReason). */
const MAX_REASON = 500;

function typeLabelOf(t: ReturnType<typeof useTranslations>, type: FamilyModItem["type"]) {
  return type === "relation" ? t("typeRelation") : type === "claim" ? t("typeClaim") : t("typePerson");
}

/** Rejected entries (not restored yet): sentence, reason, who/when, "Restore". */
function Rejected({ tenant }: { tenant?: string }) {
  const t = useTranslations("familyModeration");
  const locale = useLocale();
  const { data } = useFamilyRejectionsQuery({ tenant }, { refetchOnFocus: true });
  const [restore] = useRestoreFamilyRejectionMutation();
  const [busy, setBusy] = useState<string | null>(null);
  const safe = useSafe();
  const dispatch = useAppDispatch();
  const items = data?.items ?? [];
  if (items.length === 0) return null;
  const date = (iso: string) => new Date(iso).toLocaleString(locale, { dateStyle: "short", timeStyle: "short" });
  const doRestore = safe(async (it: FamilyRejection) => {
    setBusy(it.id);
    try {
      await restore({ tenant, id: it.id }).unwrap();
      dispatch(pushToast({ message: t("restoredToast"), severity: "success" }));
    } finally {
      setBusy(null);
    }
  });
  return (
    <Box sx={{ pt: 2 }}>
      <Typography variant="h6">{t("rejectedTitle")} ({items.length})</Typography>
      <Typography variant="body2" color="text.secondary" sx={{ mb: 1 }}>{t("rejectedIntro")}</Typography>
      <Card data-testid="family-mod-rejected">
        {items.map((it) => (
          <Box key={it.id} data-testid="family-mod-rejected-item" sx={{ p: 1.5, borderBottom: 1, borderColor: "divider" }}>
            <Stack direction="row" spacing={1} useFlexGap sx={{ mb: 0.75, flexWrap: "wrap", rowGap: 0.5, alignItems: "center" }}>
              <Chip size="small" variant="outlined" label={typeLabelOf(t, it.type)} />
              <Chip size="small" color="error" variant="outlined" label={t("rejectedChip")} />
            </Stack>
            <Typography sx={{ fontWeight: 700, overflowWrap: "anywhere" }}>{(locale === "en" ? it.textEn || it.text : it.text || it.textEn) || "—"}</Typography>
            <Typography variant="body2" sx={{ mt: 0.5, overflowWrap: "anywhere" }} data-testid="family-mod-rejected-reason">
              {t("reasonLabel")}: {it.reason}
            </Typography>
            <Typography variant="caption" color="text.secondary" component="div" sx={{ mt: 0.25 }}>
              {t("rejectedBy", { name: it.rejectedBy ?? t("unknown"), date: date(it.rejectedAt) })}
            </Typography>
            <Stack direction="row" sx={{ mt: 1, justifyContent: "flex-end" }}>
              {it.restorable
                ? <Button size="small" variant="outlined" startIcon={<RestoreRoundedIcon />} disabled={busy === it.id}
                    onClick={() => doRestore(it)} data-testid="family-mod-restore">{t("restore")}</Button>
                : <Typography variant="caption" color="text.secondary">{t("notRestorable")}</Typography>}
            </Stack>
          </Box>
        ))}
      </Card>
    </Box>
  );
}

export default function FamilyModeration({ tenant }: { tenant?: string }) {
  const t = useTranslations("familyModeration");
  const locale = useLocale();
  const { data, isLoading } = useFamilyModerationQuery({ tenant }, { refetchOnFocus: true });
  const [moderate] = useModerateFamilyMutation();
  const [approveAll, allState] = useApproveAllFamilyMutation();
  const [busy, setBusy] = useState<string | null>(null);
  const safe = useSafe();
  const dispatch = useAppDispatch();
  const items = data?.items ?? [];

  // rejecting asks for a reason first
  const [rejectFor, setRejectFor] = useState<FamilyModItem | null>(null);
  const [reason, setReason] = useState("");
  const closeReject = () => { setRejectFor(null); setReason(""); };
  const act = safe(async (it: FamilyModItem, approve: boolean, why?: string) => {
    setBusy(it.id);
    try {
      await moderate({ tenant, type: it.type, id: it.id, approve, reason: why }).unwrap();
      dispatch(pushToast({ message: t(approve ? "approvedToast" : it.type === "claim" ? "claimRejectedToast" : "rejectedToast"), severity: approve ? "success" : "info" }));
    } finally {
      setBusy(null);
    }
  });
  const all = safe(async () => {
    const r = await approveAll({ tenant, items: items.map(({ type, id }) => ({ type, id })) }).unwrap();
    dispatch(pushToast({ message: t("approvedAllToast", { count: r.approved }), severity: "success" }));
  });

  return (
    <Stack spacing={1} data-testid="family-moderation">
      <Stack direction="row" spacing={1} sx={{ alignItems: "center", justifyContent: "space-between", flexWrap: "wrap", rowGap: 1 }}>
        <Box>
          <Typography variant="h6">{t("title")}{data?.count ? ` (${data.count})` : ""}</Typography>
          <Typography variant="body2" color="text.secondary">{t("intro")}</Typography>
        </Box>
        {items.length > 1 && (
          <Button variant="outlined" color="success" startIcon={<DoneAllRoundedIcon />} disabled={allState.isLoading || !!busy}
            onClick={all} data-testid="family-mod-approve-all">{t("approveAll")}</Button>
        )}
      </Stack>
      <Card data-testid="family-mod-list">
        {!isLoading && items.length === 0 && (
          <Typography color="text.secondary" sx={{ p: 2 }} data-testid="family-mod-empty">{t("empty")}</Typography>
        )}
        {items.map((it) => <Row key={`${it.type}:${it.id}`} it={it} tenant={tenant} busy={busy === it.id || allState.isLoading}
          onAction={(x, approve) => (approve ? act(x, true) : setRejectFor(x))} />)}
      </Card>
      <Rejected tenant={tenant} />
      <GuardedDialog open={!!rejectFor} onClose={closeReject} cleanKey={rejectFor?.id} fullWidth maxWidth="sm" data-testid="family-mod-reject-dialog">
        <DialogTitle>{rejectFor?.type === "claim" ? t("rejectClaimTitle") : t("rejectTitle")}</DialogTitle>
        <DialogContent>
          <Typography sx={{ mb: 2, overflowWrap: "anywhere" }}>
            {rejectFor ? (locale === "en" ? rejectFor.textEn || rejectFor.text : rejectFor.text || rejectFor.textEn) : ""}
          </Typography>
          <TextField autoFocus fullWidth multiline minRows={2} required label={t("reasonLabel")} value={reason}
            onChange={(e) => setReason(e.target.value.slice(0, MAX_REASON))} helperText={t("reasonHint")}
            slotProps={{ htmlInput: { "data-testid": "family-mod-reason" } }} />
        </DialogContent>
        <DialogActions>
          <Button onClick={closeReject}>{t("cancel")}</Button>
          <Button color="error" variant="contained" disabled={!reason.trim() || !!busy} data-testid="family-mod-reject-confirm"
            onClick={() => { const it = rejectFor; if (it) { closeReject(); act(it, false, reason.trim()); } }}>
            {rejectFor?.type === "claim" ? t("rejectClaim") : t("reject")}
          </Button>
        </DialogActions>
      </GuardedDialog>
    </Stack>
  );
}
