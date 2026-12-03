"use client";
// Admin → Familie (family tenants; replaces "User data" + SSO/import): persons table with source, login, confirmation,
// creator and relation count; actions edit, link login, merge, delete; "isolated persons" filter; XLSX import (persons only).
// Entries made here earn no points (user decision 4).
import GuardedDialog from "@/components/GuardedDialog";
import { useMemo, useState } from "react";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Button, Card, Chip, CircularProgress, DialogActions, DialogContent, Divider, DialogTitle, IconButton, InputAdornment, Menu, MenuItem, Stack, Table, TableBody, TableCell, TableContainer, TableHead, TableRow, TextField, ToggleButton, ToggleButtonGroup, Tooltip, Typography } from "@mui/material";
import MoreVertRoundedIcon from "@mui/icons-material/MoreVertRounded";
import SearchRoundedIcon from "@mui/icons-material/SearchRounded";
import PersonAddAlt1RoundedIcon from "@mui/icons-material/PersonAddAlt1Rounded";
import PetsRoundedIcon from "@mui/icons-material/PetsRounded";
import CheckCircleRoundedIcon from "@mui/icons-material/CheckCircleRounded";
import RestoreRoundedIcon from "@mui/icons-material/RestoreRounded";
import DeleteForeverRoundedIcon from "@mui/icons-material/DeleteForeverRounded";
import { useErrorMessage, useSafe } from "@/lib/useSafe";
import {
  useDeleteFamilyPersonMutation, useDeletedFamilyPersonsQuery, useFamilyPersonQuery, useFamilyPersonsQuery, useLinkFamilyPersonMutation,
  useMergeFamilyPersonMutation, usePurgeFamilyPersonMutation, useRestoreFamilyPersonMutation, type DeletedFamilyPerson,
} from "@/lib/familyApi";
import type { FamilyPersonRow } from "@/lib/types";
import PersonAvatar from "@/components/PersonAvatar";
import AddPersonDialog from "@/components/family/AddPersonDialog";
import AddRelationDialog from "@/components/family/AddRelationDialog";
import FamilyPersonForm from "@/components/family/FamilyPersonForm";
import FamilyPersonAudit from "@/components/family/FamilyPersonAudit";
import { PersonPicker, lifeSpan, nameWithCross } from "@/components/family/common";
import XlsxImport from "./XlsxImport";

type Filter = "all" | "isolated" | "login" | "nologin" | "pets";

function EditDialog({ id, tenant, onClose }: { id: string; tenant?: string; onClose: () => void }) {
  const t = useTranslations("family");
  const tc = useTranslations("common");
  const { data } = useFamilyPersonQuery({ tenant, admin: true, id });
  return (
    <GuardedDialog open onClose={onClose} fullWidth maxWidth="sm">
      <DialogTitle>{data ? t("editPerson", { name: data.person.displayName }) : "…"}</DialogTitle>
      <DialogContent>
        {!data ? <CircularProgress /> : (
          <Box sx={{ pt: 1 }}>
            <FamilyPersonForm person={data.person} tenant={tenant} admin canPrivate canExclude submitLabel={tc("save")} onSaved={onClose}
              extraActions={<Button onClick={onClose}>{tc("cancel")}</Button>} />
            <Divider sx={{ my: 2 }} />
            <FamilyPersonAudit id={id} tenant={tenant} />
          </Box>
        )}
      </DialogContent>
    </GuardedDialog>
  );
}

/** Change history of one person (menu "Verlauf"; same section as at the bottom of the edit dialog, opened). */
function HistoryDialog({ row, tenant, onClose }: { row: FamilyPersonRow; tenant?: string; onClose: () => void }) {
  const tc = useTranslations("common");
  return (
    <GuardedDialog open onClose={onClose} fullWidth maxWidth="sm" data-testid="family-history-dialog">
      <DialogTitle>{row.displayName}</DialogTitle>
      <DialogContent><FamilyPersonAudit id={row.id} tenant={tenant} defaultOpen /></DialogContent>
      <DialogActions><Button onClick={onClose}>{tc("close")}</Button></DialogActions>
    </GuardedDialog>
  );
}

/** Admin → Users in family tenants: edit the person linked to this login, or link the login to a person first. */
export function FamilyUserDialog({ tenant, user, onClose }: { tenant?: string; user: { id: string; name: string }; onClose: () => void }) {
  const t = useTranslations("family");
  const tc = useTranslations("common");
  const { data, isLoading } = useFamilyPersonsQuery({ tenant, admin: true });
  const person = data?.persons.find((p) => p.userId === user.id);
  const [pick, setPick] = useState<string | null>(null);
  const [link, linkState] = useLinkFamilyPersonMutation();
  const safe = useSafe();
  if (person) return <EditDialog id={person.id} tenant={tenant} onClose={onClose} />;
  return (
    <GuardedDialog open onClose={onClose} fullWidth maxWidth="sm" data-testid="family-user-dialog">
      <DialogTitle>{user.name}</DialogTitle>
      <DialogContent>
        {isLoading ? <CircularProgress /> : (
          <Stack spacing={2} sx={{ pt: 1 }}>
            <Alert severity="info">{t("admin.userNotLinked")}</Alert>
            <PersonPicker label={t("admin.linkToPerson")} value={pick} onChange={(id) => setPick(id)} kind="person" tenant={tenant} admin
              exclude={(data?.persons ?? []).filter((p) => p.userId).map((p) => p.id)} testId="family-user-link-pick" />
            <Stack direction="row" spacing={1} sx={{ justifyContent: "flex-end" }}>
              <Button onClick={onClose}>{tc("cancel")}</Button>
              <Button variant="contained" disabled={!pick || linkState.isLoading} data-testid="family-user-link"
                onClick={safe(async () => { if (pick) await link({ tenant, id: pick, userId: user.id }).unwrap(); })}>
                {t("admin.linkButton")}
              </Button>
            </Stack>
          </Stack>
        )}
      </DialogContent>
    </GuardedDialog>
  );
}

function LinkDialog({ row, tenant, onClose }: { row: FamilyPersonRow; tenant?: string; onClose: () => void }) {
  const t = useTranslations("family.admin");
  const tc = useTranslations("common");
  const [email, setEmail] = useState(row.email ?? "");
  const [err, setErr] = useState<string | null>(null);
  const [link, setLink] = useState<string | null>(null);
  const [run, state] = useLinkFamilyPersonMutation();
  const errMsg = useErrorMessage();
  return (
    <GuardedDialog open onClose={onClose} fullWidth maxWidth="sm">
      <DialogTitle>{t("linkTitle", { name: row.displayName })}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ pt: 1 }}>
          <Typography variant="body2" color="text.secondary">{t("linkHint")}</Typography>
          <TextField type="email" label={t("email")} value={email} onChange={(e) => setEmail(e.target.value)} slotProps={{ htmlInput: { "data-testid": "link-email" } }} />
          {err && <Alert severity="error">{err}</Alert>}
          {link && <Alert severity="success">{t("linkDone")}<Typography sx={{ fontFamily: "monospace", fontSize: 12, wordBreak: "break-all", mt: 1 }}>{link}</Typography></Alert>}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>{tc("close")}</Button>
        <Button variant="contained" disabled={!email.includes("@") || state.isLoading} data-testid="link-save" onClick={async () => {
          setErr(null);
          try { const r = await run({ tenant, id: row.id, email: email.trim() }).unwrap(); if (r.link) setLink(r.link); else onClose(); } catch (e) { setErr(errMsg(e)); }
        }}>{t("link")}</Button>
      </DialogActions>
    </GuardedDialog>
  );
}

function MergeDialog({ row, tenant, onClose }: { row: FamilyPersonRow; tenant?: string; onClose: () => void }) {
  const t = useTranslations("family.admin");
  const tc = useTranslations("common");
  const [into, setInto] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [run, state] = useMergeFamilyPersonMutation();
  const errMsg = useErrorMessage();
  return (
    <GuardedDialog open onClose={onClose} fullWidth maxWidth="sm">
      <DialogTitle>{t("mergeTitle", { name: row.displayName })}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ pt: 1 }}>
          <Typography variant="body2" color="text.secondary">{t("mergeHint", { name: row.displayName })}</Typography>
          <PersonPicker label={t("mergeInto")} value={into} onChange={(id) => setInto(id)} kind={row.kind} exclude={[row.id]} tenant={tenant} admin testId="merge-into" />
          {err && <Alert severity="error">{err}</Alert>}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>{tc("cancel")}</Button>
        <Button variant="contained" color="warning" disabled={!into || state.isLoading} data-testid="merge-save" onClick={async () => {
          setErr(null);
          try { await run({ tenant, id: row.id, into: into! }).unwrap(); onClose(); } catch (e) { setErr(errMsg(e)); }
        }}>{t("merge")}</Button>
      </DialogActions>
    </GuardedDialog>
  );
}

/** "Deleted persons": soft-deleted persons with restore and permanent deletion (typed-name confirmation). */
function DeletedPersons({ tenant }: { tenant?: string }) {
  const td = useTranslations("deletion");
  const tc = useTranslations("common");
  const locale = useLocale();
  const safe = useSafe();
  const { data } = useDeletedFamilyPersonsQuery({ tenant });
  const [restore] = useRestoreFamilyPersonMutation();
  const [purge, purgeState] = usePurgeFamilyPersonMutation();
  const [purgeRow, setPurgeRow] = useState<DeletedFamilyPerson | null>(null);
  const [typed, setTyped] = useState("");
  const close = () => { setPurgeRow(null); setTyped(""); };
  const days = data?.retentionDays ?? 30;
  const fmt = (d: string) => new Date(d).toLocaleDateString(locale);
  return (
    <Box data-testid="family-deleted">
      <Typography variant="h6" sx={{ mb: 1 }}>{td("familyTitle")} {data && <Typography component="span" color="text.secondary">· {data.persons.length}</Typography>}</Typography>
      <Typography variant="body2" color="text.secondary" sx={{ mb: 1.5 }}>{td("deletedInfo", { days })}</Typography>
      <Card>
        {data?.persons.length === 0 && <Typography sx={{ p: 2 }} color="text.secondary">{td("noDeleted")}</Typography>}
        {data?.persons.map((p) => (
          <Stack key={p.id} data-testid="family-deleted-row" direction={{ xs: "column", sm: "row" }} spacing={1.5}
            sx={{ p: 1.5, borderBottom: 1, borderColor: "divider", alignItems: { sm: "center" } }}>
            <Stack direction="row" spacing={1.25} sx={{ alignItems: "center", flex: 1, minWidth: 0 }}>
              <PersonAvatar name={p.name} photo={p.photo} size={32} />
              <Box sx={{ minWidth: 0 }}>
                <Typography sx={{ fontWeight: 600 }} noWrap>
                  {p.name}{p.kind === "pet" && <PetsRoundedIcon sx={{ fontSize: 14, ml: 0.5 }} />}
                  {p.hasLogin && <Chip size="small" variant="outlined" label={td("hasLogin")} sx={{ ml: 0.75, height: 18, fontSize: 11 }} />}
                </Typography>
                <Typography variant="caption" color="text.secondary" component="div">
                  {td("deletedAt", { date: fmt(p.deletedAt) })}{p.deletedBy && <> {td("deletedBy", { name: p.deletedBy })}</>} · {td("purgeAt", { date: fmt(p.purgeAt) })}
                </Typography>
              </Box>
            </Stack>
            <Stack direction="row" spacing={1}>
              <Button size="small" variant="outlined" startIcon={<RestoreRoundedIcon />} data-testid="family-restore"
                onClick={safe(async () => { await restore({ tenant, id: p.id }).unwrap(); })}>{td("restore")}</Button>
              <Button size="small" color="error" startIcon={<DeleteForeverRoundedIcon />} data-testid="family-purge"
                onClick={() => setPurgeRow(p)}>{td("purge")}</Button>
            </Stack>
          </Stack>
        ))}
      </Card>
      <GuardedDialog open={!!purgeRow} onClose={close} fullWidth maxWidth="sm" data-testid="family-purge-dialog">
        <DialogTitle>{td("purgeTitle", { name: purgeRow?.name ?? "" })}</DialogTitle>
        <DialogContent>
          <Stack spacing={2}>
            <Alert severity="error">{td("familyPurgeText")}</Alert>
            <TextField size="small" label={td("purgeTypeName", { name: purgeRow?.name ?? "" })} value={typed} onChange={(e) => setTyped(e.target.value)}
              autoComplete="off" slotProps={{ htmlInput: { "data-testid": "family-purge-name" } }} />
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={close}>{tc("cancel")}</Button>
          <Button color="error" variant="contained" disabled={purgeState.isLoading || !purgeRow || typed.trim() !== purgeRow.name.trim()} data-testid="family-purge-confirm"
            onClick={safe(async () => { if (purgeRow) await purge({ tenant, id: purgeRow.id }).unwrap(); close(); })}>{td("purge")}</Button>
        </DialogActions>
      </GuardedDialog>
    </Box>
  );
}

export default function FamilyAdmin({ tenant }: { tenant?: string }) {
  const t = useTranslations("family.admin");
  const tf = useTranslations("family");
  const tc = useTranslations("common");
  const td = useTranslations("deletion");
  const safe = useSafe();
  const { data, isLoading, isError } = useFamilyPersonsQuery({ tenant, admin: true });
  const [del] = useDeleteFamilyPersonMutation();
  const [q, setQ] = useState("");
  const [filter, setFilter] = useState<Filter>("all");
  const [menu, setMenu] = useState<{ el: HTMLElement; row: FamilyPersonRow } | null>(null);
  const [edit, setEdit] = useState<string | null>(null);
  const [linkRow, setLinkRow] = useState<FamilyPersonRow | null>(null);
  const [mergeRow, setMergeRow] = useState<FamilyPersonRow | null>(null);
  const [relRow, setRelRow] = useState<FamilyPersonRow | null>(null);
  const [historyRow, setHistoryRow] = useState<FamilyPersonRow | null>(null);
  const [delRow, setDelRow] = useState<FamilyPersonRow | null>(null);
  const [add, setAdd] = useState(false);

  const rows = useMemo(() => {
    const nq = q.trim().toLowerCase();
    return (data?.persons ?? []).filter((p) => (!nq || p.displayName.toLowerCase().includes(nq) || (p.email ?? "").toLowerCase().includes(nq))
      && (filter === "all" || (filter === "isolated" && (p.relationCount ?? 1) === 0) || (filter === "login" && p.hasLogin)
        || (filter === "nologin" && !p.hasLogin && p.kind === "person") || (filter === "pets" && p.kind === "pet")))
      .sort((a, b) => a.displayName.localeCompare(b.displayName));
  }, [data, q, filter]);
  const isolated = (data?.persons ?? []).filter((p) => (p.relationCount ?? 1) === 0).length;

  return (
    <Stack spacing={2} data-testid="family-admin">
      <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ alignItems: { sm: "center" } }}>
        <Typography variant="h6" sx={{ flex: 1 }}>{t("title")} {data && <Typography component="span" color="text.secondary">· {data.persons.length}</Typography>}</Typography>
        <Button variant="contained" startIcon={<PersonAddAlt1RoundedIcon />} onClick={() => setAdd(true)} data-testid="admin-add-person">{tf("addPersonShort")}</Button>
      </Stack>
      <Typography variant="body2" color="text.secondary">{t("intro")}</Typography>
      {isolated > 0 && <Alert severity="warning" action={<Button color="inherit" size="small" onClick={() => setFilter("isolated")}>{t("showIsolated")}</Button>}>
        {t("isolatedHint", { count: isolated })}</Alert>}
      <Stack direction={{ xs: "column", md: "row" }} spacing={1}>
        <TextField size="small" placeholder={tf("search")} value={q} onChange={(e) => setQ(e.target.value)} sx={{ flex: 1 }}
          slotProps={{ input: { startAdornment: <InputAdornment position="start"><SearchRoundedIcon fontSize="small" /></InputAdornment> } }} />
        <ToggleButtonGroup size="small" exclusive value={filter} onChange={(_, v) => v && setFilter(v)} sx={{ flexWrap: "wrap" }}>
          {(["all", "isolated", "login", "nologin", "pets"] as Filter[]).map((f) => <ToggleButton key={f} value={f} data-testid={`family-filter-${f}`}>{t(`filters.${f}`)}</ToggleButton>)}
        </ToggleButtonGroup>
      </Stack>
      {isLoading && <CircularProgress />}
      {isError && <Alert severity="error">{tf("loadError")}</Alert>}
      {data && (
        <Card>
          <TableContainer>
            <Table size="small">
              <TableHead>
                <TableRow>
                  <TableCell>{t("cols.name")}</TableCell>
                  <TableCell sx={{ display: { xs: "none", sm: "table-cell" } }}>{t("cols.life")}</TableCell>
                  <TableCell sx={{ display: { xs: "none", md: "table-cell" } }}>{t("cols.login")}</TableCell>
                  <TableCell sx={{ display: { xs: "none", md: "table-cell" } }}>{t("cols.source")}</TableCell>
                  <TableCell sx={{ display: { xs: "none", lg: "table-cell" } }}>{t("cols.createdBy")}</TableCell>
                  <TableCell align="right" sx={{ display: { xs: "none", sm: "table-cell" } }}>{t("cols.relations")}</TableCell>
                  <TableCell />
                </TableRow>
              </TableHead>
              <TableBody>
                {rows.map((p) => (
                  <TableRow key={p.id} hover data-testid="family-admin-row">
                    <TableCell>
                      <Stack direction="row" spacing={1.25} sx={{ alignItems: "center", minWidth: 0 }}>
                        <PersonAvatar name={p.displayName} photo={p.photo} size={32} />
                        <Box sx={{ minWidth: 0 }}>
                          <Typography component={Link} href={`/family/${p.id}`} sx={{ fontWeight: 600, color: "inherit", textDecoration: "none" }}>
                            {nameWithCross(p.displayName, p.deceased)}{p.kind === "pet" && <PetsRoundedIcon sx={{ fontSize: 14, ml: 0.5 }} />}
                          </Typography>
                          <Stack direction="row" spacing={0.5} sx={{ mt: 0.25 }}>
                            {p.confirmed && <Tooltip title={t("confirmed")}><CheckCircleRoundedIcon color="success" sx={{ fontSize: 14 }} /></Tooltip>}
                            {p.excluded && <Chip size="small" color="warning" variant="outlined" label={tf("excludedChip")} sx={{ height: 18, fontSize: 11 }} />}
                            {(p.relationCount ?? 1) === 0 && <Chip size="small" color="warning" label={t("isolated")} sx={{ height: 18, fontSize: 11 }} />}
                          </Stack>
                        </Box>
                      </Stack>
                    </TableCell>
                    <TableCell sx={{ display: { xs: "none", sm: "table-cell" }, whiteSpace: "nowrap" }}>{lifeSpan(p) || "—"}</TableCell>
                    <TableCell sx={{ display: { xs: "none", md: "table-cell" } }}>{p.hasLogin ? (p.email ?? "✓") : "—"}</TableCell>
                    <TableCell sx={{ display: { xs: "none", md: "table-cell" } }}>{p.source ? (t.has(`sources.${p.source}`) ? t(`sources.${p.source}`) : p.source) : "—"}</TableCell>
                    <TableCell sx={{ display: { xs: "none", lg: "table-cell" } }}>{p.createdBy?.name ?? "—"}</TableCell>
                    <TableCell align="right" sx={{ display: { xs: "none", sm: "table-cell" } }}>{p.relationCount ?? "—"}</TableCell>
                    <TableCell align="right" padding="checkbox">
                      <IconButton size="small" onClick={(e) => setMenu({ el: e.currentTarget, row: p })} aria-label={t("actions")} data-testid="family-admin-actions">
                        <MoreVertRoundedIcon fontSize="small" /></IconButton>
                    </TableCell>
                  </TableRow>
                ))}
                {rows.length === 0 && <TableRow><TableCell colSpan={7}><Typography color="text.secondary">{tf("noMatch")}</Typography></TableCell></TableRow>}
              </TableBody>
            </Table>
          </TableContainer>
        </Card>
      )}
      <Menu open={!!menu} anchorEl={menu?.el} onClose={() => setMenu(null)}>
        <MenuItem onClick={() => { setEdit(menu!.row.id); setMenu(null); }} data-testid="family-admin-edit">{tc("edit")}</MenuItem>
        <MenuItem onClick={() => { setRelRow(menu!.row); setMenu(null); }}>{menu?.row.kind === "pet" ? tf("addOwner") : tf("addRelationShort")}</MenuItem>
        {menu?.row.kind === "person" && !menu.row.hasLogin && !menu.row.deceased && (
          <MenuItem onClick={() => { setLinkRow(menu!.row); setMenu(null); }} data-testid="family-admin-link">{t("link")}</MenuItem>
        )}
        <MenuItem onClick={() => { setMergeRow(menu!.row); setMenu(null); }} data-testid="family-admin-merge">{t("merge")}</MenuItem>
        <MenuItem onClick={() => { setHistoryRow(menu!.row); setMenu(null); }} data-testid="family-admin-history">{tf("audit.show")}</MenuItem>
        <MenuItem onClick={() => { setDelRow(menu!.row); setMenu(null); }} sx={{ color: "error.main" }} data-testid="family-admin-delete">{tc("delete")}</MenuItem>
      </Menu>

      <DeletedPersons tenant={tenant} />

      <Box>
        <Typography variant="h6" sx={{ mb: 1 }}>{t("importTitle")}</Typography>
        <Typography variant="body2" color="text.secondary" sx={{ mb: 1.5 }}>{t("importHint")}</Typography>
        <XlsxImport tenant={tenant} />
      </Box>

      {edit && <EditDialog id={edit} tenant={tenant} onClose={() => setEdit(null)} />}
      {linkRow && <LinkDialog row={linkRow} tenant={tenant} onClose={() => setLinkRow(null)} />}
      {historyRow && <HistoryDialog row={historyRow} tenant={tenant} onClose={() => setHistoryRow(null)} />}
      {mergeRow && <MergeDialog row={mergeRow} tenant={tenant} onClose={() => setMergeRow(null)} />}
      {relRow && <AddRelationDialog open admin tenant={tenant} onClose={() => setRelRow(null)} person={{ id: relRow.id, name: relRow.displayName, kind: relRow.kind }} />}
      {add && <AddPersonDialog open admin tenant={tenant} onClose={() => setAdd(false)} />}
      <GuardedDialog open={!!delRow} onClose={() => setDelRow(null)}>
        <DialogTitle>{tf("deletePerson")}</DialogTitle>
        <DialogContent>
          <Stack spacing={1.5}>
            <Typography>{td("familyDeleteText", { name: delRow?.displayName ?? "" })}</Typography>
            {delRow?.hasLogin && <Typography data-testid="family-delete-login">{td("familyDeleteLogin")}</Typography>}
            <Typography color="text.secondary">{td("familyRestoreHint", { days: 30 })}</Typography>
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setDelRow(null)}>{tc("cancel")}</Button>
          <Button color="error" variant="contained" data-testid="family-admin-delete-confirm"
            onClick={safe(async () => { await del({ tenant, admin: true, id: delRow!.id }).unwrap(); setDelRow(null); })}>{tc("delete")}</Button>
        </DialogActions>
      </GuardedDialog>
    </Stack>
  );
}
