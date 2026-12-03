"use client";
// XLSX import of employees for manual tenants: download template → check file (dry run) → run import.
import { useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import FileDrop from "@/components/FileDrop";
import {
  Alert, Box, Button, Card, CardContent, Chip, CircularProgress, FormControlLabel, Stack, Switch, Table, TableBody, TableCell,
  TableContainer, TableHead, TableRow, ToggleButton, ToggleButtonGroup, Typography,
} from "@mui/material";
import DownloadRoundedIcon from "@mui/icons-material/DownloadRounded";
import UploadFileRoundedIcon from "@mui/icons-material/UploadFileRounded";
import PlayArrowRoundedIcon from "@mui/icons-material/PlayArrowRounded";
import { errorCode, withTenant } from "@/lib/api";
import { type ImportResult, type ImportRow, useImportXlsxMutation } from "@/lib/manualApi";
import { useErrorMessage } from "@/lib/useSafe";

const MAX_BYTES = 5 << 20;
type Filter = "all" | "error" | "warning" | "changes";

const statusColor = (s: ImportRow["status"]) => (s === "new" ? "success" : s === "updated" ? "info" : s === "error" ? "error" : s === "skipped_plan" || s === "deleted" ? "warning" : "default") as
  "success" | "info" | "error" | "default";

export default function XlsxImport({ tenant }: { tenant?: string }) {
  const t = useTranslations("xlsxImport");
  const locale = useLocale();
  const errMsg = useErrorMessage();
  const [file, setFile] = useState<File | null>(null);
  const [deactivate, setDeactivate] = useState(false);
  const [preview, setPreview] = useState<ImportResult | null>(null);
  const [done, setDone] = useState<ImportResult | null>(null);
  const [filter, setFilter] = useState<Filter>("all");
  const [err, setErr] = useState<string | null>(null);
  const [run, state] = useImportXlsxMutation();

  const message = (e: unknown) => {
    const c = errorCode(e) ?? ((e as { status?: number }).status === 413 ? "file_too_large" : undefined);
    return c && t.has(`errors.${c}`) ? t(`errors.${c}`) : errMsg(e);
  };
  const code = (c: string) => (t.has(`codes.${c}`) ? t(`codes.${c}`) : c);

  const check = async (f: File | null = file, deact = deactivate) => {
    if (!f) return;
    setErr(null);
    setDone(null);
    if (f.size > MAX_BYTES) { setErr(t("errors.file_too_large")); return; }
    try {
      setPreview(await run({ tenant, file: f, dryRun: true, deactivateMissing: deact }).unwrap());
    } catch (e) {
      setPreview(null);
      setErr(message(e));
    }
  };

  const execute = async () => {
    if (!file) return;
    setErr(null);
    try {
      setDone(await run({ tenant, file, dryRun: false, deactivateMissing: deactivate }).unwrap());
      setPreview(null);
    } catch (e) {
      setErr(message(e));
    }
  };

  const shown = (done ?? preview)?.rows.filter((r) => filter === "all" || (filter === "error" && r.status === "error")
    || (filter === "warning" && (r.warnings?.length ?? 0) > 0) || (filter === "changes" && (r.status === "new" || r.status === "updated"))) ?? [];
  const sum = (done ?? preview)?.summary;
  const lang = locale === "en" ? "en" : "de";

  return (
    <Card data-testid="xlsx-import">
      <CardContent>
        <Typography variant="h6">{t("title")}</Typography>
        <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>{t("intro")}</Typography>
        <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ mb: 2 }}>
          <Button variant="outlined" startIcon={<DownloadRoundedIcon />} href={`/api${withTenant(`/admin/import/template.xlsx?lang=${lang}`, tenant)}`}
            download data-testid="xlsx-template">{t("template")}</Button>
          <FileDrop accept=".xlsx" onFile={(f) => { setFile(f); void check(f); }} testId="xlsx-drop" sx={{ display: "inline-block" }}>
          <Button component="label" variant="contained" startIcon={state.isLoading ? <CircularProgress size={16} color="inherit" /> : <UploadFileRoundedIcon />}
            disabled={state.isLoading}>
            {file ? t("otherFile") : t("chooseFile")}
            <input hidden type="file" data-testid="xlsx-file"
              accept=".xlsx,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
              onChange={(e) => { const f = e.target.files?.[0] ?? null; e.target.value = ""; setFile(f); void check(f); }} />
          </Button>
          </FileDrop>
        </Stack>
        {file && <Typography variant="body2" sx={{ mb: 1 }}>{t("file")}: <strong>{file.name}</strong> ({Math.ceil(file.size / 1024)} KB)</Typography>}
        <FormControlLabel control={<Switch checked={deactivate} data-testid="xlsx-deactivate"
          onChange={(e) => { setDeactivate(e.target.checked); if (file) void check(file, e.target.checked); }} />}
          label={<><Typography>{t("deactivateMissing")}</Typography>
            <Typography variant="caption" color="text.secondary" component="div">{t("deactivateMissingHint")}</Typography></>} />
        {err && <Alert severity="error" sx={{ mt: 2 }} data-testid="xlsx-error">{err}</Alert>}
        {done && <Alert severity="success" sx={{ mt: 2 }} data-testid="xlsx-done">{t("done", done.summary)}</Alert>}
        {done && !!done.summary.skippedPlan && <Alert severity="warning" sx={{ mt: 1 }}>{t("skippedPlan", { n: done.summary.skippedPlan })}</Alert>}

        {sum && (
          <Box sx={{ mt: 2 }}>
            {preview && <Alert severity={sum.errors > 0 ? "warning" : "info"} sx={{ mb: 2 }} data-testid="xlsx-summary">
              {t("summary", sum)}{sum.errors > 0 && <><br />{t("errorsSkipped")}</>}
              {!!sum.skippedPlan && <><br /><strong data-testid="xlsx-skipped-plan">{t("skippedPlan", { n: sum.skippedPlan })}</strong></>}
            </Alert>}
            <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ alignItems: { sm: "center" }, mb: 1 }}>
              <ToggleButtonGroup size="small" exclusive value={filter} onChange={(_, v) => v && setFilter(v)}>
                <ToggleButton value="all">{t("filter.all")} ({sum.rows})</ToggleButton>
                <ToggleButton value="changes">{t("filter.changes")} ({sum.created + sum.updated})</ToggleButton>
                <ToggleButton value="error" data-testid="xlsx-filter-error">{t("filter.error")} ({sum.errors})</ToggleButton>
                <ToggleButton value="warning">{t("filter.warning")} ({sum.warnings})</ToggleButton>
              </ToggleButtonGroup>
              <Box sx={{ flex: 1 }} />
              {preview && (
                <Button variant="contained" color="success" startIcon={<PlayArrowRoundedIcon />} onClick={execute} data-testid="xlsx-run"
                  disabled={state.isLoading || sum.valid === 0}>{t("run")}</Button>
              )}
            </Stack>
            <TableContainer sx={{ maxHeight: 480, border: 1, borderColor: "divider", borderRadius: 2 }}>
              <Table size="small" stickyHeader>
                <TableHead>
                  <TableRow>
                    <TableCell>{t("col.row")}</TableCell>
                    <TableCell>{t("col.name")}</TableCell>
                    <TableCell>{t("col.email")}</TableCell>
                    <TableCell>{t("col.status")}</TableCell>
                    <TableCell>{t("col.notes")}</TableCell>
                  </TableRow>
                </TableHead>
                <TableBody>
                  {shown.map((r) => (
                    <TableRow key={r.row} data-testid="xlsx-row" data-status={r.status}>
                      <TableCell>{r.row}</TableCell>
                      <TableCell>{r.displayName || "—"}</TableCell>
                      <TableCell sx={{ wordBreak: "break-all" }}>{r.email || "—"}</TableCell>
                      <TableCell><Chip size="small" color={statusColor(r.status)} label={t(`status.${r.status}`)} /></TableCell>
                      <TableCell>
                        {r.errors?.map((c) => <Typography key={c} variant="caption" color="error" component="div">{code(c)}</Typography>)}
                        {r.warnings?.map((c) => <Typography key={c} variant="caption" color="warning.main" component="div">{code(c)}</Typography>)}
                      </TableCell>
                    </TableRow>
                  ))}
                  {shown.length === 0 && <TableRow><TableCell colSpan={5}><Typography color="text.secondary">—</Typography></TableCell></TableRow>}
                </TableBody>
              </Table>
            </TableContainer>
          </Box>
        )}
      </CardContent>
    </Card>
  );
}
