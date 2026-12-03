"use client";
import GuardedDialog from "@/components/GuardedDialog";
import Link from "next/link";
import { useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Button, Card, Chip, DialogActions, DialogContent, DialogTitle, FormControlLabel, IconButton, MenuItem, Pagination, Stack, Switch, TextField, Tooltip, Typography } from "@mui/material";
import HowToRegRoundedIcon from "@mui/icons-material/HowToRegRounded";
import LockResetRoundedIcon from "@mui/icons-material/LockResetRounded";
import ContentCopyRoundedIcon from "@mui/icons-material/ContentCopyRounded";
import EditRoundedIcon from "@mui/icons-material/EditRounded";
import PersonAddAlt1RoundedIcon from "@mui/icons-material/PersonAddAlt1Rounded";
import ForwardToInboxRoundedIcon from "@mui/icons-material/ForwardToInboxRounded";
import DeleteOutlineRoundedIcon from "@mui/icons-material/DeleteOutlineRounded";
import RestoreRoundedIcon from "@mui/icons-material/RestoreRounded";
import DeleteForeverRoundedIcon from "@mui/icons-material/DeleteForeverRounded";
import SwitchAccountRoundedIcon from "@mui/icons-material/SwitchAccountRounded";
import UserProfileDialog from "./UserProfileDialog";
import { FamilyUserDialog } from "./FamilyAdmin";
import AddPersonDialog from "./AddPersonDialog";
import GenderChip from "./GenderChip";
import {
  useAdminDeleteUserMutation, useAdminPatchUserMutation, useAdminPurgeUserMutation, useAdminResetLoginMutation, useAdminRestoreUserMutation,
  useAdminUsersQuery,
} from "@/lib/api";
import { useAdminInviteUserMutation } from "@/lib/manualApi";
import { useAdminInviteLinkMutation } from "@/lib/inviteLinkApi";
import { useAdminImpersonateMutation } from "@/lib/impersonationApi";
import { useSafe } from "@/lib/useSafe";
import PersonAvatar from "@/components/PersonAvatar";
import { isAdminRole, type PlanLimits, type PlanUsage, type Role, type TenantStatus } from "@/lib/types";

type RoleFilter = "all" | "employee" | "player" | "moderator" | "admin" | "deleted";
const FILTERS: RoleFilter[] = ["all", "employee", "player", "moderator", "admin", "deleted"];
/** Soft-deleted people are purged automatically after this many days (backend store.DeletedRetention). */
export const DELETED_RETENTION_DAYS = 30;
const ROLES: Role[] = ["employee", "player", "moderator", "tenant_admin", "super_admin"];

export default function Users({ tenant, isSuper, meId, canImpersonate, tenantStatus, manual, canAdd, limits, usage, family }: {
  tenant?: string; isSuper: boolean; meId: string;
  /** Roles the current admin may impersonate (/api/me canImpersonate; missing = older backend: super admins only). */
  canImpersonate?: Role[]; tenantStatus?: TenantStatus; manual?: boolean;
  /** Family tenants: the edit button opens the family person editor of the linked person instead of the company profile. */
  family?: boolean;
  /** Add people by hand + send invitations (manual tenants, admins only); limits/usage: plan seats for the role select. */
  canAdd?: boolean; limits?: PlanLimits; usage?: PlanUsage;
}) {
  const tp = useTranslations("addPerson");
  const t = useTranslations("admin");
  const tc = useTranslations("common");
  const tf = useTranslations("flags");
  const td = useTranslations("deletion");
  const locale = useLocale();
  const [q, setQ] = useState("");
  const [filter, setFilter] = useState<RoleFilter>("all");
  const [page, setPage] = useState(1);
  const deletedView = filter === "deleted";
  const { data } = useAdminUsersQuery({ tenant, q, offset: (page - 1) * 25, role: filter === "all" || deletedView ? undefined : filter, deleted: deletedView });
  const [patchUser] = useAdminPatchUserMutation();
  const safe = useSafe();
  const patch = (arg: Parameters<typeof patchUser>[0]) => safe(async () => { await patchUser(arg).unwrap(); })();
  const counts = data?.counts;
  const countOf = (k: RoleFilter) => !counts ? undefined : k === "all" ? counts.employee + counts.player + (counts.moderator ?? 0) + counts.admin
    : k === "deleted" ? counts.deleted ?? 0 : counts[k];
  const [deleteUser, deleteState] = useAdminDeleteUserMutation();
  const [restoreUser] = useAdminRestoreUserMutation();
  const [purgeUser, purgeState] = useAdminPurgeUserMutation();
  const [deleteFor, setDeleteFor] = useState<{ id: string; name: string } | null>(null);
  const [purgeFor, setPurgeFor] = useState<{ id: string; name: string } | null>(null);
  const [purgeName, setPurgeName] = useState("");
  const closePurge = () => { setPurgeFor(null); setPurgeName(""); };
  const fmtDate = (d?: string) => (d ? new Date(d).toLocaleDateString(locale) : "—");
  const [resetLogin, resetState] = useAdminResetLoginMutation();
  const [impersonate, impersonateState] = useAdminImpersonateMutation();
  const timp = useTranslations("impersonation");
  const [resetFor, setResetFor] = useState<{ id: string; name: string } | null>(null);
  // Admins: link for re-setup; manual tenants (non-admins): reset email was sent
  const [resetLink, setResetLink] = useState<{ link?: string; expiresAt?: string; sent?: boolean; email?: string; expiresIn?: number } | null>(null);
  const [editFor, setEditFor] = useState<{ id: string; name: string } | null>(null);
  const closeReset = () => { setResetFor(null); setResetLink(null); };
  const [adding, setAdding] = useState(false);
  const [inviteFor, setInviteFor] = useState<{ id: string; name: string; email: string } | null>(null);
  const [inviteRes, setInviteRes] = useState<{ invited: boolean; inviteError?: string; loginUrl?: string } | null>(null);
  const [inviteUser, inviteState] = useAdminInviteUserMutation();
  // personal invite link to copy (when the mail doesn't arrive) – one-time, replaces the previous link
  const [inviteLink, setInviteLink] = useState<string | null>(null);
  const [createLink, linkState] = useAdminInviteLinkMutation();
  const closeInvite = () => { setInviteFor(null); setInviteRes(null); setInviteLink(null); };

  return (
    <Stack spacing={2}>
      <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", flexWrap: "wrap", rowGap: 1 }}>
        <TextField size="small" placeholder={tc("search")} value={q} onChange={(e) => { setQ(e.target.value); setPage(1); }} sx={{ flex: 1, minWidth: 200 }} />
        {canAdd && (
          <Button variant="contained" startIcon={<PersonAddAlt1RoundedIcon />} onClick={() => setAdding(true)} data-testid="add-person">
            {tp("button")}
          </Button>
        )}
      </Stack>
      <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1 }} data-testid="role-filter">
        {FILTERS.map((k) => {
          const n = countOf(k);
          return (
            <Chip key={k} data-testid={`role-filter-${k}`} clickable aria-pressed={filter === k}
              color={filter === k ? (k === "deleted" ? "error" : "primary") : "default"} variant={filter === k ? "filled" : "outlined"}
              label={<>{k === "deleted" ? td("filter") : t(`roleFilter.${k}`)}{n !== undefined && <> (<b data-testid={`role-count-${k}`}>{n}</b>)</>}</>}
              onClick={() => { setFilter(k); setPage(1); }} />
          );
        })}
      </Stack>
      {(tenantStatus === "invite" || tenantStatus === "beta") && !deletedView && (
        <Alert severity="info" data-testid="closed-mode-info">{t(tenantStatus === "beta" ? "closedBetaInfo" : "closedModeInfo")}</Alert>
      )}
      {deletedView && <Alert severity="info" data-testid="deleted-info">{td("deletedInfo", { days: DELETED_RETENTION_DAYS })}</Alert>}
      <Typography variant="body2" color="text.secondary">{data?.total ?? 0} {t("usersCount")}</Typography>
      <Card>
        {deletedView && data?.users.length === 0 && <Typography sx={{ p: 2 }} color="text.secondary">{td("noDeleted")}</Typography>}
        {deletedView && data?.users.map((u) => {
          const locked = u.id === meId || (isAdminRole(u.role) && !isSuper); // only platform admins handle admin accounts
          return (
            <Stack key={u.id} data-testid="deleted-user-row" direction={{ xs: "column", sm: "row" }} spacing={1.5}
              sx={{ p: 1.5, borderBottom: 1, borderColor: "divider", alignItems: { sm: "center" } }}>
              <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", flex: 1, minWidth: 0 }}>
                <PersonAvatar name={u.displayName} photo={u.photo} size={40} />
                <Box sx={{ minWidth: 0 }}>
                  <Typography sx={{ fontWeight: 700 }} noWrap>
                    {u.displayName} <Chip size="small" color="error" variant="outlined" label={td("deletedChip")} sx={{ ml: 0.5 }} />
                  </Typography>
                  <Typography variant="caption" color="text.secondary" noWrap component="div">
                    {[t(`roles.${u.role}`), u.email].filter(Boolean).join(" · ")}
                  </Typography>
                  <Typography variant="caption" color="text.secondary" component="div" data-testid="deleted-dates">
                    {td("deletedAt", { date: fmtDate(u.deletedAt) })} · {td("purgeAt", { date: fmtDate(u.purgeAt) })}
                  </Typography>
                </Box>
              </Stack>
              <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
                <Button size="small" variant="outlined" startIcon={<RestoreRoundedIcon />} disabled={locked} data-testid="restore-user"
                  onClick={safe(async () => { await restoreUser({ tenant, id: u.id }).unwrap(); })}>{td("restore")}</Button>
                <Button size="small" color="error" startIcon={<DeleteForeverRoundedIcon />} disabled={locked} data-testid="purge-user"
                  onClick={() => setPurgeFor({ id: u.id, name: u.displayName })}>{td("purge")}</Button>
              </Stack>
            </Stack>
          );
        })}
        {!deletedView && data?.users.map((u) => {
          const admin = isAdminRole(u.role);
          const roleLocked = u.id === meId || (admin && !isSuper); // only platform admins change admin roles
          return (
          <Stack key={u.id} data-testid="user-row" data-role={u.role} direction={{ xs: "column", sm: "row" }} spacing={1.5} sx={{ p: 1.5, borderBottom: 1, borderColor: "divider", alignItems: { sm: "center" } }}>
            <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", flex: 1, minWidth: 0 }}>
              <PersonAvatar name={u.displayName} photo={u.photo} size={40} />
              <Box sx={{ minWidth: 0 }}>
                <Typography sx={{ fontWeight: 700 }} noWrap>
                  {!tenant && u.accountEnabled && !u.userOptOut && !u.adminOptOut
                    ? <Link href={`/people/${u.id}`} style={{ color: "inherit", textDecoration: "none" }} data-testid="user-profile-link">{u.displayName}</Link>
                    : u.displayName}{" "}
                  {!u.accountEnabled && <Chip size="small" label="disabled" sx={{ ml: 0.5 }} />}
                  {u.leaderboardHidden && <Chip size="small" color="warning" variant="outlined" label={tf("hidden")} sx={{ ml: 0.5 }}
                    component={Link} href="/admin/flags" clickable data-testid="user-hidden-chip" />}
                  {u.genderInfo && <span style={{ marginLeft: 4 }}><GenderChip info={u.genderInfo} /></span>}
                </Typography>
                <Typography variant="caption" color="text.secondary" noWrap component="div">
                  {[u.jobTitle, u.departments?.length ? u.departments.join(", ") : u.departmentName, u.email].filter(Boolean).join(" · ")}
                </Typography>
                {family && (
                  <Typography variant="caption" color={u.familyPerson ? "text.secondary" : "warning.main"} noWrap component="div" data-testid="user-family-person">
                    {u.familyPerson
                      ? (tenant ? tp("family.linkedTo", { name: u.familyPerson.name })
                        : <Link href={`/family/${u.familyPerson.id}`} style={{ color: "inherit" }}>{tp("family.linkedTo", { name: u.familyPerson.name })}</Link>)
                      : tp("family.notLinked")}
                  </Typography>
                )}
                <Typography variant="caption" color="text.secondary" component="div">
                  {tc("level")} {u.level} · {u.points} {tc("points")} · {t("lastActive")}: {u.lastActiveAt ? new Date(u.lastActiveAt).toLocaleDateString(locale) : "—"}
                </Typography>
              </Box>
            </Stack>
            <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
              {u.userOptOut && <Chip size="small" color="warning" label={t("userOptOut")} />}
              <Tooltip title={t("adminOptOut")}>
                <FormControlLabel sx={{ mr: 0 }} control={<Switch size="small" checked={u.adminOptOut}
                  onChange={(e) => patch({ tenant, id: u.id, body: { adminOptOut: e.target.checked } })} />}
                  label={<Typography variant="caption">{t("adminOptOut")}</Typography>} />
              </Tooltip>
              {u.role === "employee" && (
                <Tooltip title={t("releaseHint")}>
                  <Button size="small" variant="outlined" startIcon={<HowToRegRoundedIcon />} data-testid="release-user"
                    onClick={() => patch({ tenant, id: u.id, body: { role: "player" } })}>{t("release")}</Button>
                </Tooltip>
              )}
              {manual && (
                <Tooltip title={t("editProfile")}>
                  <IconButton size="small" onClick={() => setEditFor({ id: u.id, name: u.displayName })} data-testid="edit-profile">
                    <EditRoundedIcon fontSize="small" />
                  </IconButton>
                </Tooltip>
              )}
              {canAdd && u.email && u.accountEnabled && u.role !== "employee" && (u.role !== "super_admin" || isSuper) && (
                <Tooltip title={tp("resend")}>
                  <IconButton size="small" onClick={() => setInviteFor({ id: u.id, name: u.displayName, email: u.email })} data-testid="invite-user">
                    <ForwardToInboxRoundedIcon fontSize="small" />
                  </IconButton>
                </Tooltip>
              )}
              {u.id !== meId && u.accountEnabled && (canImpersonate ? canImpersonate.includes(u.role) : isSuper && u.role !== "super_admin") && (
                <Tooltip title={timp("start", { name: u.displayName })}>
                  <IconButton size="small" disabled={impersonateState.isLoading} data-testid="impersonate-user"
                    onClick={safe(async () => { window.location.href = (await impersonate({ tenant, id: u.id }).unwrap()).url; })}>
                    <SwitchAccountRoundedIcon fontSize="small" />
                  </IconButton>
                </Tooltip>
              )}
              {u.id !== meId && ((isSuper && admin) || (manual && !admin)) && (
                <Tooltip title={t("resetLogin")}>
                  <IconButton size="small" onClick={() => setResetFor({ id: u.id, name: u.displayName })} data-testid="reset-login">
                    <LockResetRoundedIcon fontSize="small" />
                  </IconButton>
                </Tooltip>
              )}
              <TextField select size="small" value={u.role} disabled={roleLocked} sx={{ minWidth: 160 }} data-testid="role-select"
                title={admin && !isSuper ? t("onlySuperAdminRole") : undefined}
                onChange={(e) => patch({ tenant, id: u.id, body: { role: e.target.value } })}>
                {(ROLES.includes(u.role) ? ROLES : [...ROLES, u.role]).map((r) => (
                  <MenuItem key={r} value={r} disabled={isAdminRole(r) && !isSuper}>{t(`roles.${r}`)}</MenuItem>
                ))}
              </TextField>
              {u.id !== meId && (!admin || isSuper) && (
                <Tooltip title={td("delete")}>
                  <IconButton size="small" color="error" onClick={() => setDeleteFor({ id: u.id, name: u.displayName })} data-testid="delete-user"
                    aria-label={td("delete")}>
                    <DeleteOutlineRoundedIcon fontSize="small" />
                  </IconButton>
                </Tooltip>
              )}
            </Stack>
          </Stack>
          );
        })}
      </Card>
      <GuardedDialog open={resetFor !== null} onClose={closeReset} fullWidth maxWidth="sm" data-testid="reset-dialog">
        <DialogTitle>{t("resetLoginTitle", { name: resetFor?.name ?? "" })}</DialogTitle>
        <DialogContent>
          {!resetLink ? (
            <Typography>{manual && resetFor && !isAdminRole(data?.users.find((x) => x.id === resetFor.id)?.role) ? t("resetLoginConfirmManual") : t("resetLoginConfirm")}</Typography>
          ) : resetLink.sent ? (
            <Alert severity="success" data-testid="reset-sent">{t("resetLoginSent", { email: resetLink.email ?? "", min: Math.round((resetLink.expiresIn ?? 900) / 60) })}</Alert>
          ) : (
            <Stack spacing={1.5}>
              <Alert severity="success">{t("resetLoginDone", { date: resetLink.expiresAt ? new Date(resetLink.expiresAt).toLocaleDateString(locale) : "—" })}</Alert>
              <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
                <Typography variant="body2" sx={{ fontFamily: "monospace", overflowWrap: "anywhere", flex: 1 }} data-testid="reset-link">{resetLink.link}</Typography>
                <IconButton onClick={() => navigator.clipboard.writeText(resetLink.link ?? "")}><ContentCopyRoundedIcon fontSize="small" /></IconButton>
              </Stack>
            </Stack>
          )}
        </DialogContent>
        <DialogActions>
          {!resetLink ? (
            <>
              <Button onClick={closeReset}>{t("cancel")}</Button>
              <Button color="error" variant="contained" disabled={resetState.isLoading} data-testid="reset-confirm"
                onClick={safe(async () => { if (resetFor) setResetLink(await resetLogin({ tenant, id: resetFor.id }).unwrap()); })}>
                {t("resetLoginButton")}
              </Button>
            </>
          ) : <Button onClick={closeReset}>OK</Button>}
        </DialogActions>
      </GuardedDialog>
      <GuardedDialog open={inviteFor !== null} onClose={closeInvite} fullWidth maxWidth="sm" data-testid="invite-dialog">
        <DialogTitle>{tp("resendTitle", { name: inviteFor?.name ?? "" })}</DialogTitle>
        <DialogContent>
          {inviteLink ? (
            <Stack spacing={1.5} data-testid="invite-link-result">
              <Alert severity="success">{tp("linkCopied")}</Alert>
              <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
                <Typography variant="body2" sx={{ fontFamily: "monospace", overflowWrap: "anywhere", flex: 1 }} data-testid="invite-link">{inviteLink}</Typography>
                <IconButton aria-label={tp("copyLink")} onClick={() => void navigator.clipboard?.writeText(inviteLink).catch(() => undefined)}>
                  <ContentCopyRoundedIcon fontSize="small" />
                </IconButton>
              </Stack>
              <Typography variant="body2" color="text.secondary">{tp("linkHint")}</Typography>
            </Stack>
          ) : !inviteRes ? <Typography>{tp("resendConfirm", { email: inviteFor?.email ?? "" })}</Typography>
            : inviteRes.invited ? <Alert severity="success" data-testid="invite-sent">{tp("resent", { email: inviteFor?.email ?? "" })}</Alert>
              : (
                <Stack spacing={1.5}>
                  <Alert severity="warning">{tp.has(inviteRes.inviteError ?? "") ? tp(inviteRes.inviteError as "mail_failed") : inviteRes.inviteError}</Alert>
                  <Typography variant="body2">{tp("shareLink", { email: inviteFor?.email ?? "" })}</Typography>
                  <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
                    <Typography variant="body2" sx={{ fontFamily: "monospace", overflowWrap: "anywhere", flex: 1 }}>{inviteRes.loginUrl}</Typography>
                    <IconButton onClick={() => navigator.clipboard.writeText(inviteRes.loginUrl ?? "")}><ContentCopyRoundedIcon fontSize="small" /></IconButton>
                  </Stack>
                </Stack>
              )}
        </DialogContent>
        <DialogActions>
          {!inviteRes && !inviteLink ? (
            <>
              <Button onClick={closeInvite}>{t("cancel")}</Button>
              <Button startIcon={<ContentCopyRoundedIcon />} disabled={linkState.isLoading} data-testid="invite-copy-link"
                onClick={safe(async () => {
                  if (!inviteFor) return;
                  const { link } = await createLink({ tenant, id: inviteFor.id }).unwrap();
                  setInviteLink(link);
                  void navigator.clipboard?.writeText(link).catch(() => undefined);
                })}>
                {tp("copyLink")}
              </Button>
              <Button variant="contained" disabled={inviteState.isLoading} data-testid="invite-confirm"
                onClick={safe(async () => { if (inviteFor) setInviteRes(await inviteUser({ tenant, id: inviteFor.id, lang: locale }).unwrap()); })}>
                {tp("resendButton")}
              </Button>
            </>
          ) : <Button onClick={closeInvite}>OK</Button>}
        </DialogActions>
      </GuardedDialog>
      <GuardedDialog open={deleteFor !== null} onClose={() => setDeleteFor(null)} fullWidth maxWidth="sm" data-testid="delete-dialog">
        <DialogTitle>{td("deleteTitle", { name: deleteFor?.name ?? "" })}</DialogTitle>
        <DialogContent>
          <Stack spacing={1.5}>
            <Typography>{td("deleteText", { name: deleteFor?.name ?? "" })}</Typography>
            <Typography color="text.secondary">{td("deleteRestoreHint", { days: DELETED_RETENTION_DAYS })}</Typography>
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setDeleteFor(null)}>{t("cancel")}</Button>
          <Button color="error" variant="contained" disabled={deleteState.isLoading} data-testid="delete-confirm"
            onClick={safe(async () => { if (deleteFor) await deleteUser({ tenant, id: deleteFor.id }).unwrap(); setDeleteFor(null); })}>
            {td("delete")}
          </Button>
        </DialogActions>
      </GuardedDialog>
      <GuardedDialog open={purgeFor !== null} onClose={closePurge} fullWidth maxWidth="sm" data-testid="purge-dialog">
        <DialogTitle>{td("purgeTitle", { name: purgeFor?.name ?? "" })}</DialogTitle>
        <DialogContent>
          <Stack spacing={2}>
            <Alert severity="error">{td("purgeText")}</Alert>
            <TextField size="small" label={td("purgeTypeName", { name: purgeFor?.name ?? "" })} value={purgeName} onChange={(e) => setPurgeName(e.target.value)}
              autoComplete="off" slotProps={{ htmlInput: { "data-testid": "purge-name" } }} />
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={closePurge}>{t("cancel")}</Button>
          <Button color="error" variant="contained" disabled={purgeState.isLoading || !purgeFor || purgeName.trim() !== purgeFor.name.trim()} data-testid="purge-confirm"
            onClick={safe(async () => { if (purgeFor) await purgeUser({ tenant, id: purgeFor.id }).unwrap(); closePurge(); })}>
            {td("purge")}
          </Button>
        </DialogActions>
      </GuardedDialog>
      {adding && <AddPersonDialog tenant={tenant} isSuper={isSuper} limits={limits} usage={usage} onClose={() => setAdding(false)} />}
      {editFor && (family
        ? <FamilyUserDialog tenant={tenant} user={editFor} onClose={() => setEditFor(null)} />
        : <UserProfileDialog tenant={tenant} user={editFor} onClose={() => setEditFor(null)} />)}
      {data && data.total > 25 && <Pagination count={Math.ceil(data.total / 25)} page={page} onChange={(_, p) => setPage(p)} sx={{ alignSelf: "center" }} />}
    </Stack>
  );
}
