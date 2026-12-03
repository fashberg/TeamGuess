"use client";
// Admin → User data (company tenants): all people of a tenant with all data fields – searchable, sortable, paginated;
// per person "Override". Overridden values are green. Toolbar: XLSX export, template, import of overrides
// (dry run → preview dialog → apply).
import GuardedDialog from "@/components/GuardedDialog";
import { useDeferredValue, useMemo, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import {
  Alert, Box, Button, Card, CardContent, Chip, CircularProgress, DialogActions, DialogContent, DialogTitle, IconButton, InputAdornment,
  MenuItem, Stack, Table, TableBody, TableCell, TableContainer, TableHead, TablePagination, TableRow, TableSortLabel, TextField, Tooltip,
  Typography, useMediaQuery, useTheme,
} from "@mui/material";
import SearchRoundedIcon from "@mui/icons-material/SearchRounded";
import EditNoteRoundedIcon from "@mui/icons-material/EditNoteRounded";
import ArrowUpwardRoundedIcon from "@mui/icons-material/ArrowUpwardRounded";
import ArrowDownwardRoundedIcon from "@mui/icons-material/ArrowDownwardRounded";
import DownloadRoundedIcon from "@mui/icons-material/DownloadRounded";
import UploadFileRoundedIcon from "@mui/icons-material/UploadFileRounded";
import DescriptionRoundedIcon from "@mui/icons-material/DescriptionRounded";
import {
  type OverrideField, type UserDataImportChange, type UserDataImportResult, type UserDataRow, useImportUserDataMutation, useUserDataQuery,
  userDataTemplateUrl, userDataXlsxUrl,
} from "@/lib/userDataApi";
import { errorCode } from "@/lib/api";
import { useErrorMessage } from "@/lib/useSafe";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import FileDrop from "@/components/FileDrop";
import PersonAvatar from "@/components/PersonAvatar";
import UserOverrideDialog from "@/components/admin/UserOverrideDialog";
import GenderChip, { useGenderText } from "@/components/admin/GenderChip";

type ColKey = "displayName" | "givenName" | "surname" | "email" | "upn" | "departments" | "jobTitle" | "manager" | "location" | "hireDate"
  | "shortCode" | "gender" | "role" | "accountEnabled" | "optOut" | "newbie" | "lastActiveAt" | "photo" | "source";

/** Column → override field that marks the cell as overridden. */
const OVERRIDE_OF: Partial<Record<ColKey, OverrideField>> = {
  displayName: "displayName", givenName: "givenName", surname: "surname", departments: "departments", jobTitle: "jobTitle",
  manager: "managerId", location: "location", hireDate: "hireDate", shortCode: "shortCode", photo: "photo", gender: "gender",
};

const MAX_IMPORT_BYTES = 5 << 20;

export default function UserData({ tenantId, tenantName }: { tenantId: string; tenantName: string }) {
  const t = useTranslations("userData");
  const tc = useTranslations("common");
  const locale = useLocale();
  const lang = locale === "en" ? "en" : "de";
  const errMsg = useErrorMessage();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const mobile = useMediaQuery(theme.breakpoints.down("md"));
  const { data, error, isLoading } = useUserDataQuery(tenantId);
  const [query, setQuery] = useState("");
  const q = useDeferredValue(query.trim().toLowerCase());
  const [sort, setSort] = useState<{ key: ColKey; dir: "asc" | "desc" }>({ key: "displayName", dir: "asc" });
  const [page, setPage] = useState(0);
  const [perPage, setPerPage] = useState(50);
  const [edit, setEdit] = useState<UserDataRow | null>(null);
  const gtxt = useGenderText();
  // company tenants only (the API sends genderInfo only there)
  const hasGender = !!data?.users.some((u) => u.genderInfo);

  // XLSX import: file → dry run → preview dialog → apply
  const [importFile, setImportFile] = useState<File | null>(null);
  const [preview, setPreview] = useState<UserDataImportResult | null>(null);
  const [importErr, setImportErr] = useState<string | null>(null);
  const [runImport, importState] = useImportUserDataMutation();
  const importMessage = (e: unknown) => {
    const c = errorCode(e) ?? ((e as { status?: number }).status === 413 ? "file_too_large" : undefined);
    return c && t.has(`import.codes.${c}`) ? t(`import.codes.${c}`) : errMsg(e);
  };
  const checkImport = async (f: File) => {
    setImportErr(null);
    setImportFile(f);
    if (f.size > MAX_IMPORT_BYTES) { setImportErr(t("import.codes.file_too_large")); return; }
    try {
      setPreview(await runImport({ tenantId, file: f, dryRun: true }).unwrap());
    } catch (e) {
      setImportErr(importMessage(e));
    }
  };
  const applyImport = async () => {
    if (!importFile) return;
    try {
      const res = await runImport({ tenantId, file: importFile, dryRun: false }).unwrap();
      setPreview(null);
      setImportFile(null);
      dispatch(pushToast({ message: t("import.applied", { n: res.changes.length }), severity: "success" }));
    } catch (e) {
      setImportErr(importMessage(e));
      setPreview(null);
    }
  };

  const cols: ColKey[] = ["photo", "displayName", "givenName", "surname", "email", "upn", "departments", "jobTitle", "manager", "location", "hireDate",
    ...(data?.shortcodes ? ["shortCode" as ColKey] : []), ...(hasGender ? ["gender" as ColKey] : []), "role", "accountEnabled", "optOut", "newbie", "lastActiveAt", "source"];

  const fmtDate = (d: string | null) => (d ? new Date(d.length === 10 ? `${d}T00:00:00` : d).toLocaleDateString(locale) : "");
  const yes = (b: boolean) => (b ? tc("yes") : tc("no"));
  /** Display text of a cell (also used for search). */
  const text = (u: UserDataRow, k: ColKey): string => {
    switch (k) {
      case "departments": return u.departments.join(", ");
      case "manager": return u.managerName ?? "";
      case "hireDate": return fmtDate(u.hireDate);
      case "lastActiveAt": return u.lastActiveAt ? new Date(u.lastActiveAt).toLocaleString(locale) : "";
      case "role": return t.has(`roles.${u.role}`) ? t(`roles.${u.role}`) : u.role;
      case "accountEnabled": return yes(u.accountEnabled);
      case "optOut": return [u.userOptOut && t("optOutUser"), u.adminOptOut && t("optOutAdmin")].filter(Boolean).join(", ");
      case "newbie": return u.newbie ? tc("yes") : "";
      case "photo": return u.photo ? tc("yes") : tc("no");
      case "source": return t(`sources.${u.source}`);
      case "gender": return u.genderInfo ? `${gtxt.value(u.genderInfo.gender)} (${gtxt.source(u.genderInfo.genderSource)})` : "";
      default: return (u[k] as string | null | undefined) ?? "";
    }
  };
  /** Sort key: raw values for dates/booleans, otherwise the display text. */
  const sortVal = (u: UserDataRow, k: ColKey): string | number => {
    switch (k) {
      case "hireDate": return u.hireDate ?? "";
      case "lastActiveAt": return u.lastActiveAt ?? "";
      case "accountEnabled": return u.accountEnabled ? 1 : 0;
      case "optOut": return (u.userOptOut ? 2 : 0) + (u.adminOptOut ? 1 : 0);
      case "newbie": return u.newbie ? 1 : 0;
      case "photo": return u.photo ? 1 : 0;
      default: return text(u, k).toLowerCase();
    }
  };

  const collator = useMemo(() => new Intl.Collator(locale, { sensitivity: "base", numeric: true }), [locale]);
  const rows = useMemo(() => {
    const all = data?.users ?? [];
    const hit = q ? all.filter((u) => cols.some((k) => text(u, k).toLowerCase().includes(q)) || u.overridden.some((f) => f.toLowerCase().includes(q))) : all;
    const m = sort.dir === "asc" ? 1 : -1;
    return [...hit].sort((a, b) => {
      const x = sortVal(a, sort.key), y = sortVal(b, sort.key);
      if (x === "" && y !== "") return 1; // empty values last
      if (y === "" && x !== "") return -1;
      const c = typeof x === "string" && typeof y === "string" ? collator.compare(x, y) : x < y ? -1 : x > y ? 1 : 0;
      return c * m || collator.compare(a.displayName, b.displayName);
    });
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [data, q, sort, collator]);
  const pageRows = rows.slice(page * perPage, page * perPage + perPage);
  const toggleSort = (key: ColKey) => { setSort((s) => ({ key, dir: s.key === key && s.dir === "asc" ? "desc" : "asc" })); setPage(0); };
  const isOv = (u: UserDataRow, k: ColKey) => !!OVERRIDE_OF[k] && u.overridden.includes(OVERRIDE_OF[k]!);

  const cell = (u: UserDataRow, k: ColKey) => {
    if (k === "photo") return <PersonAvatar name={u.displayName} photo={u.photo} size={32} zoom />;
    if (k === "accountEnabled") return <Chip size="small" label={yes(u.accountEnabled)} color={u.accountEnabled ? "success" : "default"} variant="outlined" />;
    if (k === "gender" && u.genderInfo) return <><GenderChip info={u.genderInfo} testId="userdata-gender-chip" /> {text(u, k)}</>;
    if (k === "newbie") return u.newbie ? <Chip size="small" color="secondary" label={t("newbie")} /> : null;
    return text(u, k);
  };
  const ovMark = <Tooltip title={t("overriddenHint")}><EditNoteRoundedIcon color="success" sx={{ fontSize: 16, verticalAlign: "text-bottom", ml: 0.5 }} /></Tooltip>;

  const pagination = (
    <TablePagination component="div" count={rows.length} page={Math.min(page, Math.max(0, Math.ceil(rows.length / perPage) - 1))}
      onPageChange={(_, p) => setPage(p)} rowsPerPage={perPage} rowsPerPageOptions={[25, 50, 100]}
      onRowsPerPageChange={(e) => { setPerPage(Number(e.target.value)); setPage(0); }} labelRowsPerPage={mobile ? "" : t("perPage")}
      labelDisplayedRows={({ from, to, count }) => t("range", { from, to, count })} />
  );

  return (
    <Stack spacing={1.5} sx={{ minWidth: 0 }} data-testid="userdata">
      <Typography variant="h6">{t("title", { tenant: tenantName })}</Typography>
      {/* XLSX toolbar: export (effective values, overrides green), template (ID + email, empty fields), import of overrides */}
      <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ alignItems: { sm: "center" }, flexWrap: "wrap", rowGap: 1 }}>
        <Button variant="outlined" startIcon={<DownloadRoundedIcon />} href={userDataXlsxUrl(tenantId, lang)} download data-testid="userdata-export">
          {t("xlsx.export")}
        </Button>
        <Button variant="outlined" startIcon={<DescriptionRoundedIcon />} href={userDataTemplateUrl(tenantId, lang)} download data-testid="userdata-template">
          {t("xlsx.template")}
        </Button>
        <FileDrop accept=".xlsx" onFile={(f) => void checkImport(f)} testId="userdata-import-drop" sx={{ display: "inline-block" }}>
          <Button component="label" variant="contained" disabled={importState.isLoading} sx={{ width: { xs: "100%", sm: "auto" } }}
            startIcon={importState.isLoading ? <CircularProgress size={16} color="inherit" /> : <UploadFileRoundedIcon />}>
            {t("xlsx.import")}
            <input hidden type="file" data-testid="userdata-import-file" accept=".xlsx,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
              onChange={(e) => { const f = e.target.files?.[0]; e.target.value = ""; if (f) void checkImport(f); }} />
          </Button>
        </FileDrop>
      </Stack>
      {importErr && <Alert severity="error" onClose={() => setImportErr(null)} data-testid="userdata-import-error">{importErr}</Alert>}

      <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ alignItems: { sm: "center" } }}>
        <TextField size="small" placeholder={t("search")} value={query} onChange={(e) => { setQuery(e.target.value); setPage(0); }}
          sx={{ flex: 1, maxWidth: { sm: 420 } }} slotProps={{ htmlInput: { "data-testid": "userdata-search" },
            input: { startAdornment: <InputAdornment position="start"><SearchRoundedIcon fontSize="small" /></InputAdornment> } }} />
        {mobile && (
          <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
            <TextField select size="small" label={t("sortBy")} value={sort.key} sx={{ flex: 1 }} data-testid="userdata-sort"
              onChange={(e) => { setSort((s) => ({ ...s, key: e.target.value as ColKey })); setPage(0); }}>
              {cols.map((k) => <MenuItem key={k} value={k}>{t(`cols.${k}`, { company: tenantName })}</MenuItem>)}
            </TextField>
            <IconButton aria-label={t("sortDir")} onClick={() => setSort((s) => ({ ...s, dir: s.dir === "asc" ? "desc" : "asc" }))}>
              {sort.dir === "asc" ? <ArrowUpwardRoundedIcon /> : <ArrowDownwardRoundedIcon />}
            </IconButton>
          </Stack>
        )}
        <Typography variant="body2" color="text.secondary" data-testid="userdata-count">{t("count", { n: rows.length, total: data?.users.length ?? 0 })}</Typography>
      </Stack>
      <Typography variant="caption" color="text.secondary" sx={{ display: "flex", alignItems: "center", gap: 0.5 }} data-testid="userdata-legend">
        <EditNoteRoundedIcon color="success" sx={{ fontSize: 16 }} />
        <Box component="span" sx={{ color: "success.main", fontWeight: 600 }}>{t("legendGreen")}</Box> {t("legendText")}
      </Typography>

      {isLoading && <CircularProgress />}
      {error && <Alert severity="error">{errMsg(error)}</Alert>}
      {data && mobile && (
        <Stack spacing={1}>
          {pageRows.map((u) => (
            <Card key={u.id} variant="outlined" data-testid="userdata-row">
              <CardContent sx={{ pb: "12px !important" }}>
                <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", mb: 1 }}>
                  <PersonAvatar name={u.displayName} photo={u.photo} size={44} zoom />
                  <Box sx={{ flex: 1, minWidth: 0 }}>
                    <Typography sx={{ fontWeight: 600, color: isOv(u, "displayName") ? "success.main" : undefined }} noWrap>
                      {u.displayName}{isOv(u, "displayName") && ovMark}
                    </Typography>
                    <Typography variant="caption" color="text.secondary" component="div" noWrap>{u.email}</Typography>
                  </Box>
                  <Button size="small" variant="outlined" startIcon={<EditNoteRoundedIcon />} onClick={() => setEdit(u)} data-testid="userdata-override">
                    {t("override")}
                  </Button>
                </Stack>
                <Box sx={{ display: "grid", gridTemplateColumns: "auto 1fr", columnGap: 1.5, rowGap: 0.25 }}>
                  {cols.filter((k) => !["photo", "displayName", "email"].includes(k)).map((k) => {
                    const v = cell(u, k);
                    if (v === "" || v === null) return null;
                    return [
                      <Typography key={`${k}-l`} variant="caption" color="text.secondary">{t(`cols.${k}`, { company: tenantName })}</Typography>,
                      <Typography key={`${k}-v`} variant="caption" component="div" sx={{ minWidth: 0, overflowWrap: "anywhere", color: isOv(u, k) ? "success.main" : undefined }}
                        data-testid={`userdata-${k}`}>{v}{isOv(u, k) && ovMark}</Typography>,
                    ];
                  })}
                </Box>
              </CardContent>
            </Card>
          ))}
          {pageRows.length === 0 && <Typography color="text.secondary">{t("empty")}</Typography>}
        </Stack>
      )}
      {data && !mobile && (
        // fits the viewport below the admin header + toolbar; scrolls both ways inside (sticky header, sticky action column)
        <TableContainer sx={{ maxHeight: "max(360px, calc(100dvh - 400px))", maxWidth: "100%", overflow: "auto", border: 1, borderColor: "divider", borderRadius: 1 }}>
          <Table size="small" stickyHeader>
            <TableHead>
              <TableRow>
                {cols.map((k) => (
                  <TableCell key={k} sx={{ whiteSpace: "nowrap", fontWeight: 600 }} sortDirection={sort.key === k ? sort.dir : false}>
                    <TableSortLabel active={sort.key === k} direction={sort.key === k ? sort.dir : "asc"} onClick={() => toggleSort(k)}
                      data-testid={`userdata-sort-${k}`}>{t(`cols.${k}`, { company: tenantName })}</TableSortLabel>
                  </TableCell>
                ))}
                <TableCell sx={{ position: "sticky", right: 0, zIndex: 3 }} />
              </TableRow>
            </TableHead>
            <TableBody>
              {pageRows.map((u) => (
                <TableRow key={u.id} hover data-testid="userdata-row" sx={{ opacity: u.accountEnabled ? 1 : 0.6 }}>
                  {cols.map((k) => (
                    <TableCell key={k} data-testid={`userdata-${k}`} data-overridden={isOv(u, k) ? "true" : undefined}
                      sx={{ whiteSpace: k === "departments" ? "normal" : "nowrap", minWidth: k === "departments" ? 160 : undefined,
                        color: isOv(u, k) ? "success.main" : undefined, fontWeight: isOv(u, k) ? 600 : undefined }}>
                      {cell(u, k)}{isOv(u, k) && ovMark}
                    </TableCell>
                  ))}
                  <TableCell sx={{ position: "sticky", right: 0, bgcolor: "background.paper" }}>
                    <Button size="small" variant="outlined" startIcon={<EditNoteRoundedIcon />} onClick={() => setEdit(u)} data-testid="userdata-override">
                      {t("override")}
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
              {pageRows.length === 0 && <TableRow><TableCell colSpan={cols.length + 1}>{t("empty")}</TableCell></TableRow>}
            </TableBody>
          </Table>
        </TableContainer>
      )}
      {data && pagination}
      {edit && <UserOverrideDialog tenantId={tenantId} tenantName={tenantName} user={edit} onClose={() => setEdit(null)} />}
      {preview && (
        <ImportPreviewDialog result={preview} fileName={importFile?.name ?? ""} tenantName={tenantName} busy={importState.isLoading}
          onApply={() => void applyImport()} onClose={() => { setPreview(null); setImportFile(null); }} />
      )}
    </Stack>
  );
}

/** Dry-run result: changes grouped per user (field, from → to, set/clear) and row errors; "Apply" runs the import. */
function ImportPreviewDialog({ result, fileName, tenantName, busy, onApply, onClose }: {
  result: UserDataImportResult; fileName: string; tenantName: string; busy: boolean; onApply: () => void; onClose: () => void;
}) {
  const t = useTranslations("userData");
  const tc = useTranslations("common");
  const theme = useTheme();
  const mobile = useMediaQuery(theme.breakpoints.down("sm"));
  // import fields use the override field names (managerId → the "manager" column label)
  const fieldLabel = (f?: string) => {
    if (!f) return "";
    const k = f === "managerId" ? "manager" : f;
    return t.has(`cols.${k}`) ? t(`cols.${k}`, { company: tenantName }) : f;
  };
  // import codes first, then the override dialog's validation codes (invalid_date, invalid_gender …), else the raw code
  const codeText = (c: string, value?: string) => (t.has(`import.codes.${c}`) ? t(`import.codes.${c}`, { value: value ?? "" })
    : t.has(`errors.${c}`) ? t(`errors.${c}`) : c);
  const groups = useMemo(() => {
    const m = new Map<string, { name: string; email: string; row: number; changes: UserDataImportChange[] }>();
    for (const c of result.changes) {
      const g = m.get(c.userId) ?? { name: c.name, email: c.email, row: c.row, changes: [] };
      g.changes.push(c);
      m.set(c.userId, g);
    }
    return [...m.values()];
  }, [result]);
  const empty = <Box component="span" sx={{ color: "text.disabled" }}>{t("import.empty")}</Box>;

  return (
    <GuardedDialog open onClose={onClose} fullWidth maxWidth="md" fullScreen={mobile} data-testid="userdata-import-dialog">
      <DialogTitle>{t("import.title")}</DialogTitle>
      <DialogContent dividers>
        <Stack spacing={2}>
          <Typography variant="body2" color="text.secondary">
            {fileName && <><strong>{fileName}</strong> · </>}{t("import.summary", { users: result.users, changes: result.changes.length, people: groups.length, errors: result.errors.length })}
          </Typography>
          <Alert severity="info" icon={false} data-testid="userdata-import-rules">
            <Typography variant="body2" sx={{ fontWeight: 600 }}>{t("import.rulesTitle")}</Typography>
            <Box component="ul" sx={{ m: 0, pl: 2.5 }}>
              <li><Typography variant="body2">{t("import.ruleEmpty")}</Typography></li>
              <li><Typography variant="body2">{t("import.ruleSame")}</Typography></li>
              <li><Typography variant="body2">{t("import.ruleDash")}</Typography></li>
              <li><Typography variant="body2">{t("import.ruleOther")}</Typography></li>
            </Box>
          </Alert>
          {result.errors.length > 0 && (
            <Box data-testid="userdata-import-errors">
              <Typography variant="subtitle2" color="error" sx={{ mb: 0.5 }}>{t("import.errorsTitle", { n: result.errors.length })}</Typography>
              <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, maxHeight: 200, overflow: "auto" }}>
                {result.errors.map((e, i) => (
                  <Typography key={i} variant="body2" sx={{ px: 1.5, py: 0.5, borderTop: i ? 1 : 0, borderColor: "divider", overflowWrap: "anywhere" }}
                    data-testid="userdata-import-error-row">
                    {t("import.row", { row: e.row })}{e.field ? ` · ${fieldLabel(e.field)}` : ""}: <Box component="span" sx={{ color: "error.main" }}>{codeText(e.code, e.value)}</Box>
                    {e.value && e.code !== "duplicate_user" ? <Box component="span" sx={{ color: "text.secondary" }}> („{e.value}“)</Box> : null}
                  </Typography>
                ))}
              </Box>
            </Box>
          )}
          {groups.length === 0 ? (
            <Alert severity={result.errors.length ? "warning" : "success"} data-testid="userdata-import-nochanges">{t("import.noChanges")}</Alert>
          ) : (
            <Stack spacing={1} data-testid="userdata-import-changes">
              {groups.map((g) => (
                <Box key={`${g.row}-${g.email}`} sx={{ border: 1, borderColor: "divider", borderRadius: 1, p: 1.5 }} data-testid="userdata-import-user">
                  <Typography variant="body2" sx={{ fontWeight: 600 }}>
                    {g.name} <Box component="span" sx={{ fontWeight: 400, color: "text.secondary" }}>· {g.email} · {t("import.row", { row: g.row })}</Box>
                  </Typography>
                  {g.changes.map((c, i) => (
                    <Stack key={i} direction="row" spacing={1} sx={{ alignItems: "baseline", flexWrap: "wrap", mt: 0.5 }} data-testid="userdata-import-change">
                      <Chip size="small" variant="outlined" color={c.action === "set" ? "success" : "default"} label={t(`import.action.${c.action}`)} />
                      <Typography variant="body2" sx={{ fontWeight: 500 }}>{fieldLabel(c.field)}:</Typography>
                      <Typography variant="body2" sx={{ overflowWrap: "anywhere", minWidth: 0 }}>
                        <Box component="span" sx={{ color: "text.secondary" }}>{c.from || empty}</Box>
                        {" → "}
                        <Box component="span" sx={{ color: c.action === "set" ? "success.main" : undefined, fontWeight: 600 }}>{c.to || empty}</Box>
                      </Typography>
                    </Stack>
                  ))}
                </Box>
              ))}
            </Stack>
          )}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={busy}>{tc("cancel")}</Button>
        <Button variant="contained" color="success" onClick={onApply} disabled={busy || result.changes.length === 0} data-testid="userdata-import-apply"
          startIcon={busy ? <CircularProgress size={16} color="inherit" /> : undefined}>
          {t("import.apply", { n: result.changes.length })}
        </Button>
      </DialogActions>
    </GuardedDialog>
  );
}
