"use client";
// Special questions (numbers & commonalities): built-in, AI-generated and custom templates.
import GuardedDialog from "@/components/GuardedDialog";
import { useEffect, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Button, Card, CardContent, Chip, DialogActions, DialogContent, DialogTitle, IconButton, LinearProgress, MenuItem, Stack, Switch, TextField, Tooltip, Typography } from "@mui/material";
import AddRoundedIcon from "@mui/icons-material/AddRounded";
import AutoAwesomeRoundedIcon from "@mui/icons-material/AutoAwesomeRounded";
import DeleteOutlineRoundedIcon from "@mui/icons-material/DeleteOutlineRounded";
import {
  useAdminCreateSpecialMutation, useAdminDeleteSpecialMutation, useAdminGenerateSpecialsMutation, useAdminPreviewSpecialMutation,
  useAdminSpecialsQuery, useAdminToggleSpecialMutation,
} from "@/lib/api";
import { useCompanyEditorOptionsQuery } from "@/lib/manualApi";
import { useSafe } from "@/lib/useSafe";
import type { Special, SpecialInput } from "@/lib/types";

const pct = (n: number, d: number) => (d ? Math.round((n / d) * 100) : 0);

const EMPTY: SpecialInput = {
  kind: "count", field: "given_name", op: "equals", valueMode: "sample", value: "", minCount: 3, minLevel: 2,
  textDe: "Wie viele Kolleg:innen mit dem Vornamen {value} arbeiten bei {company}?",
  textEn: "How many colleagues named {value} work at {company}?",
};

function Condition({ s }: { s: SpecialInput }) {
  const t = useTranslations("specials");
  const parts: string[] = [];
  if (s.kind !== "total") parts.push(t(`fields.${s.field}`));
  if (s.kind === "count") {
    parts.push(t(`ops.${s.op}`));
    parts.push(s.valueMode === "fixed" ? `„${s.value}“` : t("sampled", { min: s.minCount }));
  }
  return <>{t(`kinds.${s.kind}`)}{parts.length > 0 && `: ${parts.join(" ")}`} · {t("fromLevel", { level: s.minLevel })}</>;
}

function SpecialRow({ s, tenant, qlang }: { s: Special; tenant?: string; qlang: "de" | "en" | null }) {
  const t = useTranslations("specials");
  const locale = useLocale();
  const safe = useSafe();
  const [toggle] = useAdminToggleSpecialMutation();
  const [del] = useAdminDeleteSpecialMutation();
  const text = (qlang ?? locale) === "en" ? s.exampleEn || s.textEn : s.exampleDe || s.textDe;
  return (
    <Box sx={{ p: 1.5, borderBottom: 1, borderColor: "divider", opacity: s.enabled ? 1 : 0.6 }} data-testid="special-row">
      <Stack direction="row" spacing={1} sx={{ alignItems: "flex-start" }}>
        <Box sx={{ flex: 1, minWidth: 0 }}>
          <Stack direction="row" spacing={0.75} sx={{ alignItems: "center", flexWrap: "wrap", rowGap: 0.5, mb: 0.5 }}>
            <Chip size="small" label={t(`sources.${s.source}`)} color={s.source === "ai" ? "secondary" : s.source === "admin" ? "primary" : "default"}
              icon={s.source === "ai" ? <AutoAwesomeRoundedIcon /> : undefined} sx={{ height: 22 }} />
            <Typography variant="caption" color="text.secondary"><Condition s={s} /></Typography>
          </Stack>
          <Typography sx={{ fontWeight: 600 }}>{text}</Typography>
          {s.playable ? (
            <Typography variant="body2" color="text.secondary">
              {t("answer")}: <strong>{s.answer}</strong> · {t("options")}: {s.options?.join(" / ")}
            </Typography>
          ) : <Typography variant="body2" color="warning.main">{t("notPlayable")}</Typography>}
          <Typography variant="caption" color="text.secondary">
            {t("stats", { plays: s.plays, accuracy: pct(s.correct, s.plays), skips: pct(s.skips, s.plays + s.skips) })}
          </Typography>
        </Box>
        <Switch checked={s.enabled} onChange={safe(async (e: React.ChangeEvent<HTMLInputElement>) => {
          await toggle({ tenant, id: s.id, enabled: e.target.checked }).unwrap();
        })} inputProps={{ "aria-label": t("enabled") }} data-testid="special-toggle" />
        {s.source !== "builtin" && (
          <Tooltip title={t("delete")}>
            <IconButton size="small" onClick={safe(async () => { await del({ tenant, id: s.id }).unwrap(); })}><DeleteOutlineRoundedIcon /></IconButton>
          </Tooltip>
        )}
      </Stack>
    </Box>
  );
}

function AddDialog({ open, onClose, tenant, fields, ops, qlang }: {
  open: boolean; onClose: () => void; tenant?: string; fields: string[]; ops: string[];
  /** single question language: only that text field (the server mirrors it into the other one) */
  qlang: "de" | "en" | null;
}) {
  const t = useTranslations("specials");
  const safe = useSafe();
  const [form, setForm] = useState<SpecialInput>(EMPTY);
  const [preview, previewState] = useAdminPreviewSpecialMutation();
  const [create, createState] = useAdminCreateSpecialMutation();
  const set = <K extends keyof SpecialInput>(k: K, v: SpecialInput[K]) => setForm((f) => ({ ...f, [k]: v }));

  // Live preview: result is computed server-side from the directory
  useEffect(() => {
    if (!open) return;
    const id = setTimeout(() => void preview({ tenant, body: form }), 400);
    return () => clearTimeout(id);
  }, [form, open, preview, tenant]);
  const p = previewState.data;

  return (
    <GuardedDialog open={open} onClose={onClose} fullWidth maxWidth="sm">
      <DialogTitle>{t("addTitle")}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ mt: 1 }}>
          <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5}>
            <TextField select label={t("kind")} value={form.kind} onChange={(e) => set("kind", e.target.value as SpecialInput["kind"])} fullWidth>
              {(["count", "most", "total"] as const).map((k) => <MenuItem key={k} value={k}>{t(`kinds.${k}`)}</MenuItem>)}
            </TextField>
            {form.kind !== "total" && (
              <TextField select label={t("field")} value={form.field} onChange={(e) => set("field", e.target.value)} fullWidth>
                {fields.map((f) => <MenuItem key={f} value={f}>{t(`fields.${f}`)}</MenuItem>)}
              </TextField>
            )}
          </Stack>
          {form.kind === "count" && (
            <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5}>
              <TextField select label={t("op")} value={form.field === "surname_initial" ? "startsWith" : form.op}
                disabled={form.field === "surname_initial"} onChange={(e) => set("op", e.target.value)} fullWidth>
                {ops.map((o) => <MenuItem key={o} value={o}>{t(`ops.${o}`)}</MenuItem>)}
              </TextField>
              <TextField select label={t("valueMode")} value={form.valueMode} onChange={(e) => set("valueMode", e.target.value as SpecialInput["valueMode"])} fullWidth>
                <MenuItem value="sample">{t("modeSample")}</MenuItem>
                <MenuItem value="fixed">{t("modeFixed")}</MenuItem>
              </TextField>
            </Stack>
          )}
          <Stack direction="row" spacing={1.5}>
            {form.kind === "count" && form.valueMode === "fixed" && (
              <TextField label={t("value")} value={form.value} onChange={(e) => set("value", e.target.value)} fullWidth />
            )}
            {form.kind === "count" && (
              <TextField type="number" label={t("minCount")} value={form.minCount} onChange={(e) => set("minCount", Number(e.target.value))}
                sx={{ width: 160 }} helperText={t("minCountHint")} />
            )}
            <TextField type="number" label={t("minLevel")} value={form.minLevel} onChange={(e) => set("minLevel", Number(e.target.value))} sx={{ width: 140 }} />
          </Stack>
          {qlang !== "en" && <TextField label={t("textDe")} value={form.textDe} onChange={(e) => set("textDe", e.target.value)} multiline fullWidth
            inputProps={{ maxLength: 200 }} helperText={qlang ? t("placeholders") : undefined} />}
          {qlang !== "de" && <TextField label={t("textEn")} value={form.textEn} onChange={(e) => set("textEn", e.target.value)} multiline fullWidth
            inputProps={{ maxLength: 200 }} helperText={t("placeholders")} />}
          {p && !p.valid && <Alert severity="warning">{t("invalid")}{p.error ? ` (${p.error})` : ""}</Alert>}
          {p?.valid && !p.playable && <Alert severity="warning">{t("notPlayable")}</Alert>}
          {p?.playable && (
            <Alert severity="success" data-testid="special-preview">
              <strong>{qlang === "en" ? p.exampleEn : p.exampleDe}</strong><br />{t("answer")}: <strong>{p.answer}</strong> · {t("options")}: {p.options?.join(" / ")}
            </Alert>
          )}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>{t("cancel")}</Button>
        <Button variant="contained" disabled={!p?.valid || createState.isLoading} data-testid="special-save"
          onClick={safe(async () => { await create({ tenant, body: form }).unwrap(); setForm(EMPTY); onClose(); })}>
          {t("save")}
        </Button>
      </DialogActions>
    </GuardedDialog>
  );
}

export default function Specials({ tenant }: { tenant?: string }) {
  const t = useTranslations("specials");
  const locale = useLocale();
  const safe = useSafe();
  const { data } = useAdminSpecialsQuery({ tenant });
  const { data: opts } = useCompanyEditorOptionsQuery({ tenant, suggest: false });
  const qlang = opts?.questionLang === "de" || opts?.questionLang === "en" ? opts.questionLang : null;
  const [generate, genState] = useAdminGenerateSpecialsMutation();
  const [adding, setAdding] = useState(false);
  const [msg, setMsg] = useState<string | null>(null);
  if (!data) return <LinearProgress />;
  const groups = (["ai", "admin", "builtin"] as const).map((src) => ({ src, rows: data.specials.filter((s) => s.source === src) }));

  return (
    <Stack spacing={2} data-testid="specials">
      <Card>
        <CardContent>
          <Typography variant="h6">{t("title")}</Typography>
          <Typography variant="body2" color="text.secondary" sx={{ mb: 1.5 }}>{t("intro")}</Typography>
          <Typography variant="body2" sx={{ mb: 1.5 }}>
            {data.generatedAt
              ? t("generatedAt", { date: new Date(data.generatedAt).toLocaleString(locale, { dateStyle: "medium", timeStyle: "short" }) })
              : t("neverGenerated")}{" "}
            · {data.upToDate ? t("upToDate") : t("outdated")}
          </Typography>
          {!data.aiEnabled && <Alert severity="info" sx={{ mb: 1.5 }}>{t("aiDisabled")}</Alert>}
          {msg && <Alert severity="success" sx={{ mb: 1.5 }} onClose={() => setMsg(null)}>{msg}</Alert>}
          {genState.isLoading && <LinearProgress sx={{ mb: 1.5 }} />}
          <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1 }}>
            <Button variant="contained" startIcon={<AutoAwesomeRoundedIcon />} disabled={!data.aiEnabled || genState.isLoading} data-testid="specials-generate"
              onClick={safe(async () => { const r = await generate({ tenant }).unwrap(); setMsg(t(`results.${r.result}`)); })}>
              {t("generate")}
            </Button>
            <Button variant="outlined" startIcon={<AddRoundedIcon />} onClick={() => setAdding(true)} data-testid="specials-add">{t("add")}</Button>
          </Stack>
        </CardContent>
      </Card>
      {groups.filter((g) => g.rows.length > 0).map((g) => (
        <Card key={g.src}>
          <Typography variant="subtitle2" sx={{ px: 1.5, pt: 1.5 }}>{t(`groups.${g.src}`)} · {g.rows.length}</Typography>
          {g.rows.map((s) => <SpecialRow key={s.id} s={s} tenant={tenant} qlang={qlang} />)}
        </Card>
      ))}
      <AddDialog open={adding} onClose={() => setAdding(false)} tenant={tenant} fields={data.fields} ops={data.ops} qlang={qlang} />
    </Stack>
  );
}
