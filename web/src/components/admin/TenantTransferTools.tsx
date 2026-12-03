"use client";
// Tenant card (super admins): "Export (ZIP)" downloads all people and game data incl. photos; "Import" replaces
// all of that with an export (same edition, possibly from another installation) after a typed confirmation;
// "Delete" removes the tenant with all its data (typed confirmation as well).
import { useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, Box, Button, CircularProgress, Dialog, DialogActions, DialogContent, DialogTitle, Stack, TextField, Typography } from "@mui/material";
import DownloadRoundedIcon from "@mui/icons-material/DownloadRounded";
import UploadFileRoundedIcon from "@mui/icons-material/UploadFileRounded";
import DeleteForeverRoundedIcon from "@mui/icons-material/DeleteForeverRounded";
import { errorCode } from "@/lib/api";
import { tenantExportUrl, useDeleteTenantMutation, useImportTenantMutation, type TenantImportResult } from "@/lib/tenantTransferApi";
import { useMeQuery } from "@/lib/api";
import { useErrorMessage } from "@/lib/useSafe";
import type { Tenant } from "@/lib/types";

export function TenantTransferActions({ tenant }: { tenant: Tenant }) {
  const t = useTranslations("admin.transfer");
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button variant="outlined" startIcon={<DownloadRoundedIcon />} component="a" href={tenantExportUrl(tenant.id)} download
        data-testid={`tenant-export-${tenant.slug}`}>
        {t("export")}
      </Button>
      <Button variant="outlined" color="warning" startIcon={<UploadFileRoundedIcon />} onClick={() => setOpen(true)}
        data-testid={`tenant-import-${tenant.slug}`}>
        {t("import")}
      </Button>
      {open && <ImportDialog tenant={tenant} onClose={() => setOpen(false)} />}
      <TenantDeleteAction tenant={tenant} />
    </>
  );
}

/** "Delete" (not for the super admin's own tenant): typed slug confirmation like the restore. */
function TenantDeleteAction({ tenant }: { tenant: Tenant }) {
  const t = useTranslations("admin.transfer");
  const { data: me } = useMeQuery();
  const [open, setOpen] = useState(false);
  if (me?.tenant.id === tenant.id) return null;
  return (
    <>
      <Button variant="outlined" color="error" startIcon={<DeleteForeverRoundedIcon />} onClick={() => setOpen(true)}
        data-testid={`tenant-delete-${tenant.slug}`}>
        {t("delete")}
      </Button>
      {open && <DeleteDialog tenant={tenant} onClose={() => setOpen(false)} />}
    </>
  );
}

function DeleteDialog({ tenant, onClose }: { tenant: Tenant; onClose: () => void }) {
  const t = useTranslations("admin.transfer");
  const tc = useTranslations("common");
  const errMsg = useErrorMessage();
  const [confirm, setConfirm] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const [run, state] = useDeleteTenantMutation();
  const confirmed = confirm.trim().toLowerCase() === tenant.slug.toLowerCase();
  const busy = state.isLoading;

  const start = async () => {
    if (!confirmed) return;
    setErr(null);
    try {
      await run({ id: tenant.id, slug: tenant.slug }).unwrap();
      onClose(); // the tenant disappears from the list
    } catch (e) {
      const code = errorCode(e);
      setErr(code && t.has(`errors.${code}`) ? t(`errors.${code}`) : errMsg(e));
    }
  };

  return (
    <Dialog open onClose={() => !busy && onClose()} fullWidth maxWidth="sm" data-testid="tenant-delete-dialog">
      <DialogTitle>{t("deleteTitle", { name: tenant.name })}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ mt: 1 }}>
          <Alert severity="error">{t("deleteWarning")}</Alert>
          <Button variant="outlined" startIcon={<DownloadRoundedIcon />} component="a" href={tenantExportUrl(tenant.id)} download sx={{ alignSelf: "flex-start" }}>
            {t("deleteBackupFirst")}
          </Button>
          <TextField label={t("confirmLabel", { slug: tenant.slug })} value={confirm} onChange={(e) => setConfirm(e.target.value)}
            disabled={busy} autoComplete="off" slotProps={{ htmlInput: { "data-testid": "tenant-delete-confirm" } }}
            error={!!confirm.trim() && !confirmed} />
          {busy && <CircularProgress size={16} />}
          {err && <Alert severity="error" data-testid="tenant-delete-error">{err}</Alert>}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={busy}>{tc("cancel")}</Button>
        <Button variant="contained" color="error" onClick={start} disabled={!confirmed || busy} data-testid="tenant-delete-start">
          {t("deleteStart")}
        </Button>
      </DialogActions>
    </Dialog>
  );
}

function ImportDialog({ tenant, onClose }: { tenant: Tenant; onClose: () => void }) {
  const t = useTranslations("admin.transfer");
  const ta = useTranslations("admin");
  const tc = useTranslations("common");
  const errMsg = useErrorMessage();
  const [file, setFile] = useState<File | null>(null);
  const [confirm, setConfirm] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const [result, setResult] = useState<TenantImportResult | null>(null);
  const [run, state] = useImportTenantMutation();
  const confirmed = confirm.trim().toLowerCase() === tenant.slug.toLowerCase();
  const busy = state.isLoading;

  const start = async () => {
    if (!file || !confirmed) return;
    setErr(null);
    try {
      setResult(await run({ id: tenant.id, slug: tenant.slug, file }).unwrap());
    } catch (e) {
      const code = errorCode(e);
      setErr(code && t.has(`errors.${code}`) ? t(`errors.${code}`) : errMsg(e));
    }
  };

  const c = (k: string) => result?.counts[k] ?? 0;
  return (
    <Dialog open onClose={() => !busy && onClose()} fullWidth maxWidth="sm" data-testid="tenant-import-dialog">
      <DialogTitle>{t("importTitle", { name: tenant.name })}</DialogTitle>
      <DialogContent>
        {result ? (
          <Alert severity="success" data-testid="tenant-import-result">
            <Typography variant="body2" sx={{ fontWeight: 600 }}>{t("done", { source: result.source.slug })}</Typography>
            <Typography variant="body2">
              {t("resultCounts", { users: c("users"), persons: c("family_persons"), relations: c("family_relations"), questions: c("questions"),
                answers: c("question_instances"), points: c("points_ledger"), media: result.media })}
            </Typography>
            {result.keptUsers > 0 && <Typography variant="body2">{t("keptUsers", { count: result.keptUsers })}</Typography>}
          </Alert>
        ) : (
          <Stack spacing={2} sx={{ mt: 1 }}>
            <Alert severity="error" data-testid="tenant-import-warning">{t("warning")}</Alert>
            <Typography variant="body2" color="text.secondary">
              {t("hint", { edition: ta(`plan.editions.${tenant.edition ?? "company"}`) })}
            </Typography>
            <Box>
              <Button variant="outlined" component="label" startIcon={<UploadFileRoundedIcon />} disabled={busy}>
                {t("chooseFile")}
                <input hidden type="file" accept=".zip,application/zip" data-testid="tenant-import-file"
                  onChange={(e) => { setFile(e.target.files?.[0] ?? null); setErr(null); }} />
              </Button>
              {file && (
                <Typography variant="body2" sx={{ mt: 1, wordBreak: "break-all" }} data-testid="tenant-import-filename">
                  {file.name} · {(file.size / 1024 / 1024).toFixed(1)} MB
                </Typography>
              )}
            </Box>
            <TextField label={t("confirmLabel", { slug: tenant.slug })} value={confirm} onChange={(e) => setConfirm(e.target.value)}
              disabled={busy} autoComplete="off" slotProps={{ htmlInput: { "data-testid": "tenant-import-confirm" } }}
              error={!!confirm.trim() && !confirmed} />
            {busy && (
              <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
                <CircularProgress size={16} />
                <Typography variant="body2" color="text.secondary">{t("running")}</Typography>
              </Stack>
            )}
            {err && <Alert severity="error" data-testid="tenant-import-error">{err}</Alert>}
          </Stack>
        )}
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={busy}>{result ? tc("close") : tc("cancel")}</Button>
        {!result && (
          <Button variant="contained" color="error" onClick={start} disabled={!file || !confirmed || busy} data-testid="tenant-import-start">
            {t("start")}
          </Button>
        )}
      </DialogActions>
    </Dialog>
  );
}
