"use client";
// Tenant appearance: the brand package behind the private "company" skin (lib/brand.ts, backend internal/brand).
// Super admins upload (replace), download and remove it; tenant admins only see which package is set up.
import { useRef, useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, Box, Button, Dialog, DialogActions, DialogContent, Stack, Typography } from "@mui/material";
import UploadFileRoundedIcon from "@mui/icons-material/UploadFileRounded";
import DownloadRoundedIcon from "@mui/icons-material/DownloadRounded";
import DeleteOutlineRoundedIcon from "@mui/icons-material/DeleteOutlineRounded";
import { brandDownloadUrl, useDeleteBrandMutation, useUploadBrandMutation } from "@/lib/brandApi";
import { useErrorMessage } from "@/lib/useSafe";
import type { Brand } from "@/lib/brand";
import SkinPreview from "@/components/SkinPreview";

export default function BrandPackageFields({ tenantId, brand, isSuper }: { tenantId?: string; brand?: Brand | null; isSuper: boolean }) {
  const t = useTranslations("admin.brand");
  const tc = useTranslations("common");
  const errMsg = useErrorMessage();
  const input = useRef<HTMLInputElement>(null);
  const [upload, up] = useUploadBrandMutation();
  const [remove, rm] = useDeleteBrandMutation();
  const [err, setErr] = useState<{ msg: string; detail?: string } | null>(null);
  const [ok, setOk] = useState<string | null>(null);
  const [confirm, setConfirm] = useState(false);

  if (!isSuper) {
    return brand ? <Typography variant="caption" color="text.secondary" data-testid="brand-readonly">{t("readOnly", { name: brand.name })}</Typography> : null;
  }

  const onFile = async (file: File | undefined) => {
    if (!file || !tenantId) return;
    setErr(null); setOk(null);
    try {
      const r = await upload({ id: tenantId, file }).unwrap();
      setOk(t("uploaded", { name: r.brand.name }));
    } catch (e) {
      setErr({ msg: errMsg(e), detail: (e as { data?: { detail?: string } })?.data?.detail });
    } finally {
      if (input.current) input.current.value = "";
    }
  };

  const doRemove = async () => {
    if (!tenantId) return;
    setConfirm(false); setErr(null); setOk(null);
    try { await remove(tenantId).unwrap(); } catch (e) { setErr({ msg: errMsg(e) }); }
  };

  return (
    <Box data-testid="brand-package" sx={{ border: 1, borderColor: "divider", borderRadius: 1, p: 1.5 }}>
      <Typography variant="subtitle2">{t("title")}</Typography>
      <Typography variant="caption" color="text.secondary" component="div" sx={{ mb: 1 }}>{t("hint")}</Typography>
      {brand ? (
        <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", mb: 1 }}>
          <SkinPreview skin="company" brand={brand} width={48} />
          {brand.logo && <Box component="img" src={brand.logo.light} alt={brand.name} className="gw-logo-light-only" sx={{ height: 28, maxWidth: 120 }} />}
          {brand.logo && <Box component="img" src={brand.logo.dark} alt={brand.name} className="gw-logo-dark-only" sx={{ height: 28, maxWidth: 120 }} />}
          <Typography variant="body2" data-testid="brand-current">{t("current", { name: brand.name, version: brand.version })}</Typography>
        </Stack>
      ) : (
        <Typography variant="body2" color="text.secondary" sx={{ mb: 1 }} data-testid="brand-none">{tenantId ? t("none") : t("saveFirst")}</Typography>
      )}
      {tenantId && (
        <Stack direction="row" spacing={1} useFlexGap sx={{ flexWrap: "wrap" }}>
          <input ref={input} type="file" accept=".zip,application/zip" hidden data-testid="brand-file"
            onChange={(e) => void onFile(e.target.files?.[0])} />
          <Button size="small" variant="outlined" startIcon={<UploadFileRoundedIcon />} disabled={up.isLoading}
            onClick={() => input.current?.click()} data-testid="brand-upload">
            {brand ? t("replace") : t("upload")}
          </Button>
          {brand && <>
            <Button size="small" variant="outlined" startIcon={<DownloadRoundedIcon />} component="a" href={brandDownloadUrl(tenantId)} download
              data-testid="brand-download">{t("download")}</Button>
            <Button size="small" variant="outlined" color="error" startIcon={<DeleteOutlineRoundedIcon />} disabled={rm.isLoading}
              onClick={() => setConfirm(true)} data-testid="brand-remove">{t("remove")}</Button>
          </>}
        </Stack>
      )}
      {ok && <Alert severity="success" sx={{ mt: 1 }} data-testid="brand-ok">{ok}</Alert>}
      {err && <Alert severity="error" sx={{ mt: 1 }} data-testid="brand-error">{err.msg}{err.detail && <Box component="div" sx={{ fontFamily: "monospace", fontSize: 12, mt: 0.5 }}>{err.detail}</Box>}</Alert>}
      <Dialog open={confirm} onClose={() => setConfirm(false)}>
        <DialogContent><Typography>{t("removeConfirm")}</Typography></DialogContent>
        <DialogActions>
          <Button onClick={() => setConfirm(false)}>{tc("cancel")}</Button>
          <Button color="error" variant="contained" onClick={() => void doRemove()} data-testid="brand-remove-confirm">{t("remove")}</Button>
        </DialogActions>
      </Dialog>
    </Box>
  );
}
