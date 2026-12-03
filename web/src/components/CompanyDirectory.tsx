"use client";
// "Company" page (/people without filter, company tenants): prominent entry to the org chart + all visible colleagues,
// searchable and grouped by department. Data = the cached org chart (GET /directory/chart, one request), so the page
// adds no per-search directory lookups.
import { useMemo, useState } from "react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { Alert, Box, Button, Card, CardActionArea, Chip, CircularProgress, InputAdornment, List, ListItem, ListItemAvatar, ListItemButton,
  ListItemText, ListSubheader, Stack, TextField, Typography } from "@mui/material";
import AccountTreeRoundedIcon from "@mui/icons-material/AccountTreeRounded";
import ApartmentRoundedIcon from "@mui/icons-material/ApartmentRounded";
import SearchRoundedIcon from "@mui/icons-material/SearchRounded";
import ChevronRightRoundedIcon from "@mui/icons-material/ChevronRightRounded";
import { isRateLimited, useMeQuery } from "@/lib/api";
import { useOrgChartQuery, type ChartPerson } from "@/lib/orgChartApi";
import { groupHref } from "@/lib/peopleApi";
import PersonAvatar from "@/components/PersonAvatar";
import OrgChartButton from "@/components/OrgChartButton";
import { useDesktopFocus } from "@/lib/useDesktopFocus";

const PER_GROUP = 8; // rows per department before "show all" (without a search)

export default function CompanyDirectory() {
  const t = useTranslations("orgchart");
  const tc = useTranslations("common");
  const { data: me } = useMeQuery();
  const { data, isLoading, isError, error } = useOrgChartQuery();
  const [q, setQ] = useState("");
  const searchRef = useDesktopFocus(); // desktop: ready to type right away
  const [dept, setDept] = useState<string | null>(null);
  const [open, setOpen] = useState<Record<string, boolean>>({});

  const depts = useMemo(() => {
    const m = new Map<string, number>();
    for (const p of data?.people ?? []) for (const d of p.departments.length ? p.departments : [""]) m.set(d, (m.get(d) ?? 0) + 1);
    return [...m].sort(([a], [b]) => (a === "" ? 1 : 0) - (b === "" ? 1 : 0) || a.localeCompare(b));
  }, [data]);

  const groups = useMemo(() => {
    const needle = q.trim().toLowerCase();
    const hit = (p: ChartPerson) => !needle || [p.name, p.title, ...p.departments].some((x) => x?.toLowerCase().includes(needle));
    return depts.filter(([d]) => dept === null || d === dept).map(([d]) => ({
      dept: d,
      people: (data?.people ?? []).filter((p) => (d === "" ? p.departments.length === 0 : p.departments.includes(d)) && hit(p)),
    })).filter((g) => g.people.length);
  }, [data, depts, dept, q]);

  return (
    <Stack spacing={2} data-testid="company-page">
      <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
        <ApartmentRoundedIcon color="primary" />
        <Box>
          <Typography variant="h5">{t("companyTitle", { name: me?.tenant.name ?? "" })}</Typography>
          <Typography variant="body2" color="text.secondary">{data ? t("companyCount", { count: data.people.length }) : " "}</Typography>
        </Box>
      </Stack>

      <Card sx={{ background: "linear-gradient(135deg, color-mix(in srgb, var(--mui-palette-primary-main) 14%, var(--mui-palette-background-paper)), var(--mui-palette-background-paper))" }}>
        <CardActionArea component={Link} href="/people/chart" data-testid="company-chart-link" sx={{ p: 2 }}>
          <Stack direction="row" spacing={2} sx={{ alignItems: "center" }}>
            <Box sx={{ width: 52, height: 52, borderRadius: 3, display: "grid", placeItems: "center", bgcolor: "primary.main", color: "primary.contrastText", flexShrink: 0 }}>
              <AccountTreeRoundedIcon fontSize="large" />
            </Box>
            <Box sx={{ flex: 1, minWidth: 0 }}>
              <Typography variant="h6" sx={{ fontWeight: 800 }}>{t("title")}</Typography>
              <Typography variant="body2" color="text.secondary">{t("companyChartText")}</Typography>
            </Box>
            <ChevronRightRoundedIcon color="action" />
          </Stack>
        </CardActionArea>
      </Card>

      <TextField size="small" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("companySearch")} inputRef={searchRef}
        slotProps={{ input: { startAdornment: <InputAdornment position="start"><SearchRoundedIcon fontSize="small" /></InputAdornment> },
          htmlInput: { "data-testid": "company-search" } }} />
      {depts.length > 1 && (
        <Stack direction="row" spacing={0.75} sx={{ overflowX: "auto", pb: 0.5, mx: -0.5, px: 0.5 }} data-testid="company-depts">
          <Chip label={t("allDepartments")} color={dept === null ? "primary" : "default"} onClick={() => setDept(null)} size="small" />
          {depts.map(([d, n]) => (
            <Chip key={d} label={`${d || t("noDepartment")} · ${n}`} color={dept === d ? "primary" : "default"} size="small"
              onClick={() => setDept(dept === d ? null : d)} data-testid="company-dept-chip" />
          ))}
        </Stack>
      )}

      {isLoading && <CircularProgress sx={{ mx: "auto" }} />}
      {isError && (isRateLimited(error) ? <Alert severity="warning" data-testid="lookup-limited">{tc("lookupLimited")}</Alert>
        : <Alert severity="error">{t("loadError")}</Alert>)}
      {data && !groups.length && <Alert severity="info">{t("noResults")}</Alert>}
      {groups.map((g) => {
        const all = !!q.trim() || dept !== null || open[g.dept] || g.people.length <= PER_GROUP + 2;
        const rows = all ? g.people : g.people.slice(0, PER_GROUP);
        return (
          <Card key={g.dept || "-"} data-testid="company-group">
            <List disablePadding subheader={
              <ListSubheader sx={{ display: "flex", alignItems: "center", gap: 1, lineHeight: "40px", bgcolor: "background.paper" }}>
                <Box component={g.dept ? Link : "span"} href={g.dept ? groupHref("department", g.dept) : undefined}
                  sx={{ fontWeight: 800, color: "text.primary", textDecoration: "none", flex: 1, minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                  {g.dept || t("noDepartment")}
                </Box>
                <Typography variant="caption" color="text.secondary">{g.people.length}</Typography>
              </ListSubheader>}>
              {rows.map((p) => (
                <ListItem key={p.id} disablePadding secondaryAction={<OrgChartButton userId={p.id} edge="end" />}>
                  <ListItemButton component={Link} href={`/people/${p.id}`} data-testid="company-row" sx={{ pr: 7 }}>
                    <ListItemAvatar><PersonAvatar name={p.name} photo={p.photo} size={40} /></ListItemAvatar>
                    <ListItemText primary={p.name} secondary={p.title}
                      slotProps={{ primary: { noWrap: true }, secondary: { noWrap: true } }} />
                  </ListItemButton>
                </ListItem>
              ))}
              {!all && (
                <Button fullWidth onClick={() => setOpen((o) => ({ ...o, [g.dept]: true }))} data-testid="company-show-all">
                  {t("showAll", { count: g.people.length })}</Button>
              )}
            </List>
          </Card>
        );
      })}
    </Stack>
  );
}
