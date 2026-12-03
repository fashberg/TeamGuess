"use client";
// GEDCOM export of the family tree (GET /api/family/export.zip – ZIP with the GEDCOM file + media/ photos): the
// persons the player currently sees (their range), private fields and private photos of others removed. Profile page: card with button + hint; tree header: icon button.
import { useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Button, Card, CardContent, CircularProgress, IconButton, Snackbar, Alert, Stack, Tooltip, Typography } from "@mui/material";
import FileDownloadRoundedIcon from "@mui/icons-material/FileDownloadRounded";

function useGedcomDownload() {
  const t = useTranslations("family");
  const locale = useLocale();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const download = async () => {
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      const res = await fetch(`/api/family/export.zip?lang=${locale === "en" ? "en" : "de"}`, { credentials: "include", cache: "no-store" });
      if (!res.ok) {
        setError(res.status === 429 ? t("gedcomRateLimited") : t("gedcomError"));
        return;
      }
      const name = /filename="([^"]+)"/.exec(res.headers.get("Content-Disposition") ?? "")?.[1] ?? "stammbaum.zip";
      const url = URL.createObjectURL(await res.blob());
      const a = document.createElement("a");
      a.href = url;
      a.download = name;
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 10_000);
    } catch {
      setError(t("gedcomError"));
    } finally {
      setBusy(false);
    }
  };
  const snackbar = (
    <Snackbar open={!!error} autoHideDuration={6000} onClose={() => setError(null)} anchorOrigin={{ vertical: "bottom", horizontal: "center" }}>
      <Alert severity="error" variant="filled" onClose={() => setError(null)} data-testid="gedcom-error">{error}</Alert>
    </Snackbar>
  );
  return { busy, download, snackbar };
}

/** Icon button for the family tree header (tooltip = button text). */
export function GedcomExportIconButton() {
  const t = useTranslations("family");
  const { busy, download, snackbar } = useGedcomDownload();
  return (
    <>
      <Tooltip title={t("gedcomExport")}>
        <span>
          <IconButton onClick={download} disabled={busy} aria-label={t("gedcomExport")} data-testid="tree-gedcom-export">
            {busy ? <CircularProgress size={20} /> : <FileDownloadRoundedIcon />}
          </IconButton>
        </span>
      </Tooltip>
      {snackbar}
    </>
  );
}

/** Profile card: button + hint that the export contains the persons the player currently sees. */
export function GedcomExportCard() {
  const t = useTranslations("family");
  const { busy, download, snackbar } = useGedcomDownload();
  return (
    <Card data-testid="profile-gedcom-card">
      <CardContent>
        <Stack spacing={1}>
          <Button variant="outlined" fullWidth onClick={download} disabled={busy} data-testid="profile-gedcom-export"
            startIcon={busy ? <CircularProgress size={18} /> : <FileDownloadRoundedIcon />}>{t("gedcomExport")}</Button>
          <Typography variant="caption" color="text.secondary">{t("gedcomHint")}</Typography>
        </Stack>
      </CardContent>
      {snackbar}
    </Card>
  );
}
