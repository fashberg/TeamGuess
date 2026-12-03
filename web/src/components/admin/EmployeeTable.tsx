"use client";
import { useMemo, useState } from "react";
import { useTranslations } from "next-intl";
import {
  Box, Button, Chip, FormControlLabel, Stack, Switch, Table, TableBody, TableCell, TableContainer, TableHead, TableRow, TableSortLabel,
  TextField, Tooltip, Typography,
} from "@mui/material";
import CheckCircleRoundedIcon from "@mui/icons-material/CheckCircleRounded";
import RemoveCircleOutlineRoundedIcon from "@mui/icons-material/RemoveCircleOutlineRounded";
import type { PreviewRow } from "@/lib/types";

type Col = "surname" | "givenName" | "email" | "shortCode" | "department" | "jobTitle" | "location";
// Always show short codes: helps admins decide whether short-code questions make sense
const cols: Col[] = ["surname", "givenName", "email", "shortCode", "department", "jobTitle", "location"];

const surnameOf = (r: PreviewRow) => r.surname || r.displayName.split(" ").slice(1).join(" ") || r.displayName;
const givenOf = (r: PreviewRow) => r.givenName || r.displayName.split(" ")[0] || "";
const value = (r: PreviewRow, c: Col) =>
  c === "surname" ? surnameOf(r) : c === "givenName" ? givenOf(r) : c === "email" ? r.email : c === "shortCode" ? r.shortCode ?? "" : c === "department" ? r.department : c === "location" ? r.location : r.jobTitle;

/** All employees from the directory with filter, sorting and import status under the current rules.
 *  onReadmit: people an admin deleted permanently (directory tombstone) can be readmitted for the next sync. */
export default function EmployeeTable({ rows, loading, onReadmit }: { rows: PreviewRow[]; loading?: boolean; onReadmit?: (oid: string) => void }) {
  const t = useTranslations("employees");
  const ts = useTranslations("sso");
  const [q, setQ] = useState("");
  const [onlyImported, setOnlyImported] = useState(false);
  const [sort, setSort] = useState<{ col: Col; dir: "asc" | "desc" }>({ col: "surname", dir: "asc" });

  const list = useMemo(() => {
    const needle = q.trim().toLowerCase();
    const filtered = rows.filter((r) => (!onlyImported || r.import)
      && (!needle || r.displayName.toLowerCase().includes(needle) || cols.some((c) => value(r, c).toLowerCase().includes(needle))));
    return [...filtered].sort((a, b) => {
      const cmp = value(a, sort.col).localeCompare(value(b, sort.col), undefined, { sensitivity: "base" });
      return sort.dir === "asc" ? cmp : -cmp;
    });
  }, [rows, q, onlyImported, sort]);

  const toggleSort = (col: Col) => setSort((s) => ({ col, dir: s.col === col && s.dir === "asc" ? "desc" : "asc" }));
  const imported = rows.filter((r) => r.import).length;

  return (
    <Stack spacing={1}>
      <Typography sx={{ fontWeight: 700 }}>{t("title")}</Typography>
      <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ alignItems: { sm: "center" } }}>
        <TextField size="small" placeholder={t("filter")} value={q} onChange={(e) => setQ(e.target.value)} sx={{ flex: 1 }}
          slotProps={{ htmlInput: { "data-testid": "employee-filter" } }} />
        <FormControlLabel control={<Switch checked={onlyImported} onChange={(e) => setOnlyImported(e.target.checked)} />} label={ts("filterImported")} />
      </Stack>
      <Typography variant="caption" color="text.secondary" data-testid="employee-count">
        {t("count", { shown: list.length, total: rows.length, imported })}{loading ? " …" : ""}
      </Typography>
      <TableContainer sx={{ maxHeight: 480, border: 1, borderColor: "divider", borderRadius: 2 }}>
        <Table size="small" stickyHeader>
          <TableHead>
            <TableRow>
              <TableCell padding="checkbox" />
              {cols.map((c) => (
                <TableCell key={c} sx={{ fontWeight: 700, whiteSpace: "nowrap" }} sortDirection={sort.col === c ? sort.dir : false}>
                  <Tooltip title={c === "shortCode" ? t("shortCodeHint") : ""}>
                    <TableSortLabel active={sort.col === c} direction={sort.col === c ? sort.dir : "asc"} onClick={() => toggleSort(c)}>
                      {t(`cols.${c}`)}
                    </TableSortLabel>
                  </Tooltip>
                </TableCell>
              ))}
            </TableRow>
          </TableHead>
          <TableBody>
            {list.map((r) => (
              <TableRow key={r.oid} hover data-testid="employee-row" sx={{ opacity: r.import ? 1 : 0.5 }}>
                <TableCell padding="checkbox">
                  <Tooltip title={r.import ? ts("imported") : `${ts("notImported")}${r.reason ? `: ${ts.has(`reasons.${r.reason}`) ? ts(`reasons.${r.reason}`) : r.reason.replace("excluded:", "")}` : ""}`}>
                    <Box sx={{ display: "flex", justifyContent: "center" }}>
                      {r.import ? <CheckCircleRoundedIcon fontSize="small" color="success" /> : <RemoveCircleOutlineRoundedIcon fontSize="small" color="disabled" />}
                    </Box>
                  </Tooltip>
                </TableCell>
                {cols.map((c) => (
                  <TableCell key={c} data-testid={c === "shortCode" ? "employee-shortcode" : undefined}
                    sx={{ whiteSpace: "nowrap", maxWidth: 240, overflow: "hidden", textOverflow: "ellipsis", ...(c === "shortCode" && { fontFamily: "monospace" }) }}>
                    {value(r, c) || "—"}
                    {c === "surname" && !r.import && r.reason && ts.has(`reasons.${r.reason}`) && (
                      <Typography component="span" variant="caption" color="text.secondary" sx={{ ml: 1 }}>({ts(`reasons.${r.reason}`)})</Typography>
                    )}
                    {c === "surname" && r.deleted && !r.purged && (
                      <Chip size="small" color="error" variant="outlined" label={ts("reasons.deleted")} sx={{ ml: 1, height: 18, fontSize: 11 }} data-testid="employee-deleted" />
                    )}
                    {c === "surname" && r.purged && onReadmit && (
                      <Tooltip title={ts("readmitHint")}>
                        <Button size="small" sx={{ ml: 1, py: 0 }} onClick={() => onReadmit(r.oid)} data-testid="employee-readmit">{ts("readmit")}</Button>
                      </Tooltip>
                    )}
                  </TableCell>
                ))}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </TableContainer>
    </Stack>
  );
}
