"use client";
// Platform log viewer (super admins only): filter bar, list view and grouped view.
// All filter/view state lives in the URL query string so views are shareable and reload-safe.
import { useCallback, useEffect, useMemo, useState } from "react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { useLocale, useTranslations } from "next-intl";
import {
  Accordion, AccordionDetails, AccordionSummary, Alert, Autocomplete, Box, Button, Chip, CircularProgress, Collapse, FormControlLabel,
  IconButton, LinearProgress, Paper, Stack, Switch, Table, TableBody, TableCell, TableContainer, TableHead, TablePagination, TableRow,
  TableSortLabel, TextField, ToggleButton, ToggleButtonGroup, Tooltip, Typography, useMediaQuery, useTheme,
} from "@mui/material";
import ExpandMoreRoundedIcon from "@mui/icons-material/ExpandMoreRounded";
import KeyboardArrowDownRoundedIcon from "@mui/icons-material/KeyboardArrowDownRounded";
import KeyboardArrowRightRoundedIcon from "@mui/icons-material/KeyboardArrowRightRounded";
import RefreshRoundedIcon from "@mui/icons-material/RefreshRounded";
import ContentCopyRoundedIcon from "@mui/icons-material/ContentCopyRounded";
import PriorityHighRoundedIcon from "@mui/icons-material/PriorityHighRounded";
import FilterListRoundedIcon from "@mui/icons-material/FilterListRounded";
import {
  LOG_CATEGORIES, LOG_GROUP_DIMS, LOG_LEVELS, LOG_TENANT_NONE, useAdminLogFacetsQuery, useAdminLogGroupsQuery, useAdminLogsQuery,
  invalidateLogs, type LogEntry, type LogFilters, type LogGroup, type LogGroupDim, type LogLevel, type LogSort,
} from "@/lib/logsApi";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";

const PRESETS = { "1h": 3600e3, "24h": 86400e3, "7d": 7 * 86400e3, "30d": 30 * 86400e3, all: 0 } as const;
type Preset = keyof typeof PRESETS;
const DEFAULT_PRESET: Preset = "24h";
const PAGE_SIZES = [25, 100, 250, 500];
const SORTS: LogSort[] = ["ts", "level", "category", "tenant", "action", "user", "ip"];
const AUTO_REFRESH_MS = 15_000;
const DEBOUNCE_MS = 400;
/** URL keys that count as "filters" (reset button, active-filter badge); time range is handled separately. */
const FILTER_KEYS = ["tenant", "level", "category", "action", "critical", "user", "ip", "q"] as const;
const LIST_KEYS = ["tenant", "level", "category", "action"] as const;
type ListKey = (typeof LIST_KEYS)[number];

const LEVEL_COLOR: Record<LogLevel, "error" | "warning" | "default"> = { error: "error", warn: "warning", info: "default", debug: "default" };

const splitList = (v: string | null) => (v ? v.split(",").filter(Boolean) : []);
/** ISO → value of a datetime-local input (browser time zone). */
const toLocalInput = (iso?: string) => {
  if (!iso) return "";
  const d = new Date(iso);
  if (isNaN(d.getTime())) return "";
  return new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
};
/** datetime-local value (browser time zone) → ISO/RFC3339 (UTC). */
const fromLocalInput = (v: string) => {
  if (!v) return null;
  const d = new Date(v);
  return isNaN(d.getTime()) ? null : d.toISOString();
};

/** Reads and writes the query string of the current page. */
function useQueryState() {
  const sp = useSearchParams();
  const router = useRouter();
  const pathname = usePathname();
  const set = useCallback((patch: Record<string, string | null>, keepPage = false) => {
    // read the live URL (not the render snapshot) so debounced writes don't drop each other's changes
    const p = new URLSearchParams(window.location.search);
    for (const [k, v] of Object.entries(patch)) {
      if (v === null || v === "") p.delete(k); else p.set(k, v);
    }
    if (!keepPage && !("page" in patch)) p.delete("page");
    const qs = p.toString();
    router.replace(`${pathname}${qs ? `?${qs}` : ""}`, { scroll: false });
  }, [router, pathname]);
  return [sp, set] as const;
}

/** Text field that writes into the URL after a short pause (and follows external URL changes). */
function DebouncedField({ value, onCommit, ...props }: { value: string; onCommit: (v: string) => void } & Omit<React.ComponentProps<typeof TextField>, "value" | "onChange">) {
  const [local, setLocal] = useState(value);
  useEffect(() => { setLocal(value); }, [value]);
  useEffect(() => {
    if (local === value) return;
    const id = setTimeout(() => onCommit(local.trim()), DEBOUNCE_MS);
    return () => clearTimeout(id);
  }, [local, value, onCommit]);
  return <TextField size="small" {...props} value={local} onChange={(e) => setLocal(e.target.value)} />;
}

interface Option { value: string; label: string; count: number }

function MultiSelect({ label, options, selected, onChange, testId }: {
  label: string; options: Option[]; selected: string[]; onChange: (v: string[]) => void; testId: string;
}) {
  // keep selected values visible even if the facet currently has no entries for them
  const all = useMemo(() => {
    const known = new Set(options.map((o) => o.value));
    return [...options, ...selected.filter((s) => !known.has(s)).map((s) => ({ value: s, label: s, count: 0 }))];
  }, [options, selected]);
  const value = all.filter((o) => selected.includes(o.value));
  return (
    <Autocomplete multiple size="small" limitTags={2} disableCloseOnSelect options={all} value={value} data-testid={testId}
      isOptionEqualToValue={(a, b) => a.value === b.value} getOptionLabel={(o) => o.label}
      onChange={(_, v) => onChange(v.map((o) => o.value))}
      renderOption={({ key, ...props }, o) => (
        <li key={key} {...props}>
          <Box sx={{ flex: 1, minWidth: 0, overflow: "hidden", textOverflow: "ellipsis" }}>{o.label}</Box>
          <Typography variant="caption" color="text.secondary" sx={{ ml: 1 }}>{o.count.toLocaleString()}</Typography>
        </li>
      )}
      renderInput={(params) => <TextField {...params} label={label} />}
      sx={{ minWidth: 200, flex: "1 1 200px" }} />
  );
}

function LevelChip({ level }: { level: LogLevel }) {
  const t = useTranslations("adminLogs");
  return <Chip size="small" label={t.has(`levels.${level}`) ? t(`levels.${level}`) : level} color={LEVEL_COLOR[level] ?? "default"}
    variant={level === "debug" ? "outlined" : "filled"} sx={level === "debug" ? { color: "text.disabled" } : undefined} />;
}

/** Time in the browser's local time zone, full ISO time as tooltip. */
function Time({ iso }: { iso: string }) {
  const locale = useLocale();
  const d = new Date(iso);
  return (
    <Tooltip title={iso}>
      <Box component="span" sx={{ whiteSpace: "nowrap" }}>{isNaN(d.getTime()) ? iso : d.toLocaleString(locale, { dateStyle: "short", timeStyle: "medium" })}</Box>
    </Tooltip>
  );
}

/** Cell content that adds itself as a filter when clicked. */
function FilterLink({ title, onClick, children }: { title: string; onClick: () => void; children: React.ReactNode }) {
  return (
    <Tooltip title={title}>
      <Box component="button" type="button" onClick={(e: React.MouseEvent) => { e.stopPropagation(); onClick(); }}
        sx={{ all: "unset", cursor: "pointer", "&:hover": { textDecoration: "underline" }, "&:focus-visible": { outline: 2, outlineColor: "primary.main" } }}>
        {children}
      </Box>
    </Tooltip>
  );
}

function LogRow({ e, onFilter }: { e: LogEntry; onFilter: (patch: Record<string, string>, list?: boolean) => void }) {
  const t = useTranslations("adminLogs");
  const dispatch = useAppDispatch();
  const [open, setOpen] = useState(false);
  const tenantLabel = e.tenantId ? (e.tenantName ?? e.tenantSlug ?? e.tenantId) : t("platform");
  const copy = async (id: string) => {
    try {
      await navigator.clipboard.writeText(id);
      dispatch(pushToast({ message: t("copied"), severity: "success" }));
    } catch { /* clipboard not available */ }
  };
  const hasDetails = !!(e.method || e.path || e.requestId || (e.attrs && Object.keys(e.attrs).length));
  return (
    <>
      <TableRow hover data-testid="log-row" data-level={e.level} onClick={() => setOpen(!open)} sx={{ cursor: "pointer", "& > td": { borderBottom: open ? "unset" : undefined } }}>
        <TableCell padding="checkbox">
          <IconButton size="small" aria-label={t("details")} disabled={!hasDetails}>
            {open ? <KeyboardArrowDownRoundedIcon fontSize="small" /> : <KeyboardArrowRightRoundedIcon fontSize="small" />}
          </IconButton>
        </TableCell>
        <TableCell><Time iso={e.ts} /></TableCell>
        <TableCell>
          <Stack direction="row" spacing={0.5} sx={{ alignItems: "center" }}>
            <FilterLink title={t("addFilter")} onClick={() => onFilter({ level: e.level }, true)}><LevelChip level={e.level} /></FilterLink>
            {e.critical && (
              <Tooltip title={t("critical")}><PriorityHighRoundedIcon color="error" fontSize="small" data-testid="log-critical" /></Tooltip>
            )}
          </Stack>
        </TableCell>
        <TableCell>
          <FilterLink title={t("addFilter")} onClick={() => onFilter({ category: e.category }, true)}>
            <Chip size="small" variant="outlined" label={t.has(`categories.${e.category}`) ? t(`categories.${e.category}`) : e.category} />
          </FilterLink>
        </TableCell>
        <TableCell sx={{ maxWidth: 180 }}>
          <FilterLink title={t("addFilter")} onClick={() => onFilter({ tenant: e.tenantId ?? LOG_TENANT_NONE }, true)}>
            <Typography variant="body2" noWrap color={e.tenantId ? undefined : "text.secondary"}>{tenantLabel}</Typography>
          </FilterLink>
        </TableCell>
        <TableCell>
          <FilterLink title={t("addFilter")} onClick={() => onFilter({ action: e.action }, true)}>
            {/* long actions are truncated; the full text is in the native tooltip and the expanded row */}
            <Typography variant="body2" noWrap title={e.action} sx={{ fontFamily: "monospace", maxWidth: { xs: 180, lg: 200 } }}>{e.action}</Typography>
          </FilterLink>
        </TableCell>
        <TableCell sx={{ maxWidth: 200 }}>
          {e.userId ? (
            <Stack direction="row" spacing={0.25} sx={{ alignItems: "center", minWidth: 0 }}>
              <FilterLink title={`${t("addFilter")} · ${e.userId}`} onClick={() => onFilter({ user: e.userId! })}>
                <Box sx={{ minWidth: 0 }}>
                  <Typography variant="body2" noWrap>{e.userName ?? e.userEmail ?? e.userId}</Typography>
                  {e.userName && e.userEmail && <Typography variant="caption" color="text.secondary" noWrap component="div">{e.userEmail}</Typography>}
                </Box>
              </FilterLink>
              <Tooltip title={t("copyId")}>
                <IconButton size="small" onClick={(ev) => { ev.stopPropagation(); copy(e.userId!); }} aria-label={t("copyId")}>
                  <ContentCopyRoundedIcon sx={{ fontSize: 14 }} />
                </IconButton>
              </Tooltip>
            </Stack>
          ) : <Typography variant="body2" color="text.disabled">—</Typography>}
        </TableCell>
        <TableCell>
          {e.ip ? (
            <FilterLink title={t("addFilter")} onClick={() => onFilter({ ip: e.ip! })}>
              <Typography variant="body2" sx={{ fontFamily: "monospace", whiteSpace: "nowrap" }}>{e.ip}</Typography>
            </FilterLink>
          ) : <Typography variant="body2" color="text.disabled">—</Typography>}
        </TableCell>
      </TableRow>
      <TableRow>
        <TableCell colSpan={8} sx={{ py: 0, ...(open ? {} : { borderBottom: "none" }) }}>
          <Collapse in={open} timeout="auto" unmountOnExit>
            <Stack spacing={1} sx={{ py: 1.5 }} data-testid="log-details">
              <Typography variant="body2" sx={{ fontFamily: "monospace", wordBreak: "break-word" }}>{e.action}</Typography>
              <Stack direction={{ xs: "column", sm: "row" }} spacing={{ xs: 0.5, sm: 3 }} sx={{ flexWrap: "wrap" }}>
                <Detail label={t("method")} value={e.method} />
                <Detail label={t("path")} value={e.path} />
                <Detail label={t("requestId")} value={e.requestId} />
                {e.userId && <Detail label={t("userId")} value={e.userId} />}
                <Detail label={t("logId")} value={String(e.id)} />
              </Stack>
              {e.attrs && Object.keys(e.attrs).length > 0 && (
                <Box component="pre" sx={{ m: 0, p: 1, borderRadius: 1, bgcolor: "action.hover", fontSize: "0.8rem", overflowX: "auto", maxWidth: "100%" }}>
                  {JSON.stringify(e.attrs, null, 2)}
                </Box>
              )}
            </Stack>
          </Collapse>
        </TableCell>
      </TableRow>
    </>
  );
}

function Detail({ label, value }: { label: string; value: string | null }) {
  if (!value) return null;
  return (
    <Typography variant="body2" sx={{ wordBreak: "break-all" }}>
      <Box component="span" sx={{ color: "text.secondary", mr: 0.5 }}>{label}:</Box>
      <Box component="span" sx={{ fontFamily: "monospace" }}>{value}</Box>
    </Typography>
  );
}

export default function Logs() {
  const t = useTranslations("adminLogs");
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const desktop = useMediaQuery(theme.breakpoints.up("md"));
  const [filtersOpen, setFiltersOpen] = useState<boolean | null>(null);
  const [sp, set] = useQueryState();
  const [now, setNow] = useState(() => Date.now());
  const [auto, setAuto] = useState(false);

  // --- state from the URL ---
  const customFrom = sp.get("from") ?? undefined;
  const customTo = sp.get("to") ?? undefined;
  const rangeParam = sp.get("range");
  const preset: Preset | null = rangeParam && rangeParam in PRESETS ? (rangeParam as Preset)
    : customFrom || customTo ? null : DEFAULT_PRESET;
  const lists = Object.fromEntries(LIST_KEYS.map((k) => [k, splitList(sp.get(k))])) as Record<ListKey, string[]>;
  const critical = sp.get("critical") === "true";
  const user = sp.get("user") ?? "";
  const ip = sp.get("ip") ?? "";
  const q = sp.get("q") ?? "";
  const view = sp.get("view") === "grouped" ? "grouped" : "list";
  const byRaw = splitList(sp.get("by")).filter((d): d is LogGroupDim => (LOG_GROUP_DIMS as string[]).includes(d));
  const by: LogGroupDim[] = sp.has("by") ? [...new Set(byRaw)].slice(0, 3) : ["tenant", "level"];
  const sortParam = sp.get("sort") as LogSort | null;
  const sort: LogSort = sortParam && SORTS.includes(sortParam) ? sortParam : "ts";
  const dir = sp.get("dir") === "asc" ? "asc" : "desc";
  const limitNum = Number(sp.get("limit"));
  const limit = PAGE_SIZES.includes(limitNum) ? limitNum : 100;
  const page = Math.max(0, Number(sp.get("page")) || 0);

  const from = preset ? (PRESETS[preset] ? new Date(now - PRESETS[preset]).toISOString() : undefined) : customFrom;
  const to = preset ? undefined : customTo;
  const filters: LogFilters = useMemo(() => ({
    from, to, ...lists, critical: critical || undefined, user: user || undefined, ip: ip || undefined, q: q || undefined,
  }), [from, to, sp.get("tenant"), sp.get("level"), sp.get("category"), sp.get("action"), critical, user, ip, q]);

  const list = useAdminLogsQuery({ ...filters, sort, dir, limit, offset: page * limit }, { skip: view !== "list" });
  const groups = useAdminLogGroupsQuery({ ...filters, by }, { skip: view !== "grouped" || by.length === 0 });
  const facets = useAdminLogFacetsQuery(filters);

  const refresh = useCallback(() => {
    if (preset && PRESETS[preset]) setNow(Date.now()); // relative range: moving window → new args → new fetch
    else dispatch(invalidateLogs());
  }, [preset, dispatch]);
  useEffect(() => {
    if (!auto) return;
    const id = setInterval(refresh, AUTO_REFRESH_MS);
    return () => clearInterval(id);
  }, [auto, refresh]);

  // --- facet options ---
  const tenantOptions: Option[] = (facets.data?.tenants ?? []).map((x) => ({
    value: x.id ?? LOG_TENANT_NONE, label: x.id ? (x.name ?? x.slug ?? x.id) : t("platform"), count: x.count,
  }));
  const withCounts = (values: string[], facet: { value: string; count: number }[] | undefined, label: (v: string) => string): Option[] => {
    const counts = new Map((facet ?? []).map((f) => [f.value, f.count]));
    const extra = (facet ?? []).map((f) => f.value).filter((v) => !values.includes(v));
    return [...values, ...extra].map((v) => ({ value: v, label: label(v), count: counts.get(v) ?? 0 }));
  };
  const levelOptions = withCounts([...LOG_LEVELS].reverse(), facets.data?.levels, (v) => t.has(`levels.${v}`) ? t(`levels.${v}`) : v);
  const categoryOptions = withCounts(LOG_CATEGORIES, facets.data?.categories, (v) => t.has(`categories.${v}`) ? t(`categories.${v}`) : v);
  const actionOptions: Option[] = (facets.data?.actions ?? []).map((a) => ({ value: a.value, label: a.value, count: a.count }));
  if (tenantOptions.length === 0 && lists.tenant.includes(LOG_TENANT_NONE)) tenantOptions.push({ value: LOG_TENANT_NONE, label: t("platform"), count: 0 });

  const activeCount = FILTER_KEYS.filter((k) => sp.get(k)).length;
  const effectiveFrom = from;
  const resetFilters = () => set(Object.fromEntries([...FILTER_KEYS, "from", "to", "range"].map((k) => [k, null])));

  /** Adds values to the filters (list keys: appended; scalar keys: replaced). */
  const addFilter = (patch: Record<string, string>, toList = false) => {
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(patch)) {
      if (toList && (LIST_KEYS as readonly string[]).includes(k)) {
        const cur = lists[k as ListKey];
        out[k] = (cur.includes(v) ? cur : [...cur, v]).join(",");
      } else out[k] = v;
    }
    set(out);
  };
  const openGroup = (g: LogGroup) => {
    const patch: Record<string, string> = { view: "list" };
    for (const d of by) {
      if (d === "tenant") patch.tenant = g.tenantId ?? LOG_TENANT_NONE;
      else if (g[d]) patch[d] = g[d]!;
    }
    set(patch);
  };
  const toggleDim = (d: LogGroupDim) => {
    const next = by.includes(d) ? by.filter((x) => x !== d) : by.length < 3 ? [...by, d] : by;
    set({ by: next.join(",") || "-" }, true); // "-" keeps an explicitly empty selection (instead of the default)
  };
  const onSort = (s: LogSort) => {
    if (s === sort) set({ dir: dir === "asc" ? "desc" : "asc" });
    else set({ sort: s, dir: s === "ts" ? "desc" : "asc" });
  };

  const commitQ = useCallback((v: string) => set({ q: v }), [set]);
  const commitUser = useCallback((v: string) => set({ user: v }), [set]);
  const commitIp = useCallback((v: string) => set({ ip: v }), [set]);
  const expanded = filtersOpen ?? desktop;
  const active = view === "list" ? list : groups;
  const err = active.error as { status?: number | string; originalStatus?: number } | undefined;

  return (
    <Stack spacing={2} data-testid="admin-logs">
      <Accordion expanded={expanded} onChange={(_, v) => setFiltersOpen(v)} disableGutters variant="outlined">
        <AccordionSummary expandIcon={<ExpandMoreRoundedIcon />}>
          <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
            <FilterListRoundedIcon fontSize="small" />
            <Typography sx={{ fontWeight: 600 }}>{t("filters")}</Typography>
            {activeCount > 0 && <Chip size="small" color="primary" label={t("activeFilters", { count: activeCount })} />}
          </Stack>
        </AccordionSummary>
        <AccordionDetails>
          <Stack spacing={2}>
            {/* time range */}
            <Stack direction={{ xs: "column", md: "row" }} spacing={1.5} sx={{ alignItems: { md: "center" } }}>
              <ToggleButtonGroup size="small" exclusive value={preset} sx={{ flexWrap: "wrap" }}
                onChange={(_, v: Preset | null) => { if (v) { setNow(Date.now()); set({ range: v, from: null, to: null }); } }}>
                {(Object.keys(PRESETS) as Preset[]).map((p) => <ToggleButton key={p} value={p} data-testid={`logs-preset-${p}`}>{t(`presets.${p}`)}</ToggleButton>)}
              </ToggleButtonGroup>
              <Stack direction="row" spacing={1.5} sx={{ flex: 1 }}>
                <TextField size="small" type="datetime-local" label={t("from")} value={toLocalInput(effectiveFrom)} slotProps={{ inputLabel: { shrink: true } }}
                  onChange={(e) => set({ from: fromLocalInput(e.target.value), to: to ?? null, range: null })} sx={{ flex: 1, minWidth: 0 }} />
                <TextField size="small" type="datetime-local" label={t("to")} value={toLocalInput(to)} slotProps={{ inputLabel: { shrink: true } }}
                  onChange={(e) => set({ to: fromLocalInput(e.target.value), from: effectiveFrom ?? null, range: null })} sx={{ flex: 1, minWidth: 0 }} />
              </Stack>
            </Stack>
            {/* multi-selects */}
            <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5} useFlexGap sx={{ flexWrap: "wrap" }}>
              <MultiSelect label={t("tenant")} options={tenantOptions} selected={lists.tenant} testId="logs-filter-tenant" onChange={(v) => set({ tenant: v.join(",") })} />
              <MultiSelect label={t("level")} options={levelOptions} selected={lists.level} testId="logs-filter-level" onChange={(v) => set({ level: v.join(",") })} />
              <MultiSelect label={t("category")} options={categoryOptions} selected={lists.category} testId="logs-filter-category" onChange={(v) => set({ category: v.join(",") })} />
              <MultiSelect label={t("action")} options={actionOptions} selected={lists.action} testId="logs-filter-action" onChange={(v) => set({ action: v.join(",") })} />
            </Stack>
            {/* text filters */}
            <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5} useFlexGap sx={{ flexWrap: "wrap", alignItems: { sm: "center" } }}>
              <DebouncedField label={t("search")} placeholder={t("searchPlaceholder")} value={q} onCommit={commitQ}
                sx={{ flex: "2 1 240px" }} slotProps={{ htmlInput: { "data-testid": "logs-search" } }} />
              <DebouncedField label={t("userId")} value={user} onCommit={commitUser}
                sx={{ flex: "1 1 200px" }} slotProps={{ htmlInput: { "data-testid": "logs-user" } }} />
              <DebouncedField label={t("ip")} placeholder={t("ipPlaceholder")} value={ip} onCommit={commitIp}
                sx={{ flex: "1 1 160px" }} slotProps={{ htmlInput: { "data-testid": "logs-ip" } }} />
              <FormControlLabel control={<Switch checked={critical} onChange={(e) => set({ critical: e.target.checked ? "true" : null })} data-testid="logs-critical" />}
                label={t("criticalOnly")} sx={{ mr: 0 }} />
              <Button onClick={resetFilters} disabled={activeCount === 0 && preset === DEFAULT_PRESET} data-testid="logs-reset">{t("reset")}</Button>
            </Stack>
          </Stack>
        </AccordionDetails>
      </Accordion>

      {/* toolbar: view toggle, group dimensions, refresh */}
      <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5} sx={{ alignItems: { sm: "center" }, justifyContent: "space-between" }}>
        <Stack direction="row" spacing={1.5} useFlexGap sx={{ alignItems: "center", flexWrap: "wrap" }}>
          <ToggleButtonGroup size="small" exclusive value={view} onChange={(_, v) => { if (v) set({ view: v === "list" ? null : v }); }}>
            <ToggleButton value="list" data-testid="logs-view-list">{t("viewList")}</ToggleButton>
            <ToggleButton value="grouped" data-testid="logs-view-grouped">{t("viewGrouped")}</ToggleButton>
          </ToggleButtonGroup>
          {view === "grouped" && (
            <Stack direction="row" spacing={0.75} useFlexGap sx={{ alignItems: "center", flexWrap: "wrap" }}>
              <Typography variant="body2" color="text.secondary">{t("groupBy")}</Typography>
              {LOG_GROUP_DIMS.map((d) => {
                const i = by.indexOf(d);
                return <Chip key={d} size="small" clickable color={i >= 0 ? "primary" : "default"} variant={i >= 0 ? "filled" : "outlined"}
                  label={i >= 0 ? `${i + 1}. ${t(`dims.${d}`)}` : t(`dims.${d}`)} onClick={() => toggleDim(d)} data-testid={`logs-dim-${d}`}
                  disabled={i < 0 && by.length >= 3} />;
              })}
            </Stack>
          )}
        </Stack>
        <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
          {view === "list" && list.data && (
            <Typography variant="body2" color="text.secondary" data-testid="logs-total">{t("total", { count: list.data.total })}</Typography>
          )}
          <Tooltip title={t("autoRefreshHint")}>
            <FormControlLabel control={<Switch size="small" checked={auto} onChange={(e) => setAuto(e.target.checked)} />} label={t("autoRefresh")} sx={{ mr: 0 }} />
          </Tooltip>
          <Tooltip title={t("refresh")}>
            <span>
              <IconButton onClick={refresh} disabled={active.isFetching} aria-label={t("refresh")} data-testid="logs-refresh">
                {active.isFetching ? <CircularProgress size={20} /> : <RefreshRoundedIcon />}
              </IconButton>
            </span>
          </Tooltip>
        </Stack>
      </Stack>

      {err && (
        <Alert severity="error" data-testid="logs-error">{t("loadError", { status: String(err.originalStatus ?? err.status ?? "?") })}</Alert>
      )}

      {view === "list" && !err && (
        <Paper variant="outlined" sx={{ overflow: "hidden" }}>
          {list.isFetching && <LinearProgress />}
          <TableContainer sx={{ overflowX: "auto" }}>
            <Table size="small" sx={{ minWidth: 960 }}>
              <TableHead>
                <TableRow>
                  <TableCell padding="checkbox" />
                  {SORTS.map((s) => (
                    <TableCell key={s} sortDirection={sort === s ? dir : false}>
                      <TableSortLabel active={sort === s} direction={sort === s ? dir : s === "ts" ? "desc" : "asc"} onClick={() => onSort(s)} data-testid={`logs-sort-${s}`}>
                        {t(`columns.${s}`)}
                      </TableSortLabel>
                    </TableCell>
                  ))}
                </TableRow>
              </TableHead>
              <TableBody>
                {list.data?.items.map((e) => <LogRow key={e.id} e={e} onFilter={addFilter} />)}
                {list.data && list.data.items.length === 0 && (
                  <TableRow><TableCell colSpan={8}><Typography color="text.secondary" sx={{ py: 2, textAlign: "center" }} data-testid="logs-empty">{t("empty")}</Typography></TableCell></TableRow>
                )}
                {!list.data && list.isLoading && (
                  <TableRow><TableCell colSpan={8} sx={{ py: 3, textAlign: "center" }}><CircularProgress size={24} /></TableCell></TableRow>
                )}
              </TableBody>
            </Table>
          </TableContainer>
          <TablePagination component="div" count={list.data?.total ?? 0} page={list.data && page * limit < Math.max(list.data.total, 1) ? page : 0}
            rowsPerPage={limit} rowsPerPageOptions={PAGE_SIZES}
            onPageChange={(_, p) => set({ page: p ? String(p) : null })}
            onRowsPerPageChange={(e) => set({ limit: e.target.value === "100" ? null : e.target.value })}
            labelRowsPerPage={t("rowsPerPage")}
            labelDisplayedRows={({ from: a, to: b, count }) => t("displayedRows", { from: a, to: b, count })} />
        </Paper>
      )}

      {view === "grouped" && !err && (
        by.length === 0 ? <Alert severity="info">{t("noDims")}</Alert> : (
          <Paper variant="outlined" sx={{ overflow: "hidden" }}>
            {groups.isFetching && <LinearProgress />}
            <Typography variant="caption" color="text.secondary" component="div" sx={{ px: 2, pt: 1 }}>{t("groupHint")}</Typography>
            <TableContainer sx={{ overflowX: "auto" }}>
              <Table size="small" sx={{ minWidth: 640 }}>
                <TableHead>
                  <TableRow>
                    {by.map((d) => <TableCell key={d}>{t(`dims.${d}`)}</TableCell>)}
                    <TableCell align="right">{t("columns.count")}</TableCell>
                    <TableCell>{t("columns.first")}</TableCell>
                    <TableCell>{t("columns.last")}</TableCell>
                  </TableRow>
                </TableHead>
                <TableBody>
                  {groups.data?.groups.map((g, i) => (
                      <TableRow key={i} hover sx={{ cursor: "pointer" }} onClick={() => openGroup(g)} data-testid="log-group-row">
                        {by.map((d) => (
                          <TableCell key={d}>
                            {d === "tenant" ? (
                              <Typography variant="body2" color={g.tenantId ? undefined : "text.secondary"}>
                                {g.tenantId ? (g.tenantName ?? g.tenantSlug ?? g.tenantId) : t("platform")}
                              </Typography>
                            ) : d === "level" && g.level ? <LevelChip level={g.level} />
                              : d === "category" && g.category ? <Chip size="small" variant="outlined" label={t.has(`categories.${g.category}`) ? t(`categories.${g.category}`) : g.category} />
                              : <Typography variant="body2" sx={{ fontFamily: "monospace" }}>{g[d] ?? "—"}</Typography>}
                          </TableCell>
                        ))}
                        <TableCell align="right" sx={{ fontWeight: 700 }}>{g.count.toLocaleString()}</TableCell>
                        <TableCell><Time iso={g.first} /></TableCell>
                        <TableCell><Time iso={g.last} /></TableCell>
                      </TableRow>
                  ))}
                  {groups.data && groups.data.groups.length === 0 && (
                    <TableRow><TableCell colSpan={by.length + 3}><Typography color="text.secondary" sx={{ py: 2, textAlign: "center" }}>{t("empty")}</Typography></TableCell></TableRow>
                  )}
                  {!groups.data && groups.isLoading && (
                    <TableRow><TableCell colSpan={by.length + 3} sx={{ py: 3, textAlign: "center" }}><CircularProgress size={24} /></TableCell></TableRow>
                  )}
                </TableBody>
              </Table>
            </TableContainer>
          </Paper>
        )
      )}
    </Stack>
  );
}

