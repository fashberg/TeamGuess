"use client";
import Link from "next/link";
import { useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Button, Card, Chip, Stack, Tooltip, Typography } from "@mui/material";
import VisibilityOffRoundedIcon from "@mui/icons-material/VisibilityOffRounded";
import { useAdminFlagsQuery, useResolveFlagMutation, useSetLeaderboardHiddenMutation, type PlayerFlag } from "@/lib/flagsApi";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { useSafe } from "@/lib/useSafe";
import PersonAvatar from "@/components/PersonAvatar";
import AdminUserPicker, { type PickedUser } from "./AdminUserPicker";

/** Format a metric: rates in %, times in s or ms. */
function formatDetail(key: string, v: number, locale: string) {
  if (key === "accuracy" || key === "rate") return `${Math.round(v * 100)} %`;
  if (key.endsWith("Ms")) return v >= 1000 ? `${(v / 1000).toLocaleString(locale, { maximumFractionDigits: 2 })} s` : `${v} ms`;
  return v.toLocaleString(locale);
}

function FlagRow({ f, tenant }: { f: PlayerFlag; tenant?: string }) {
  const t = useTranslations("flags");
  const locale = useLocale();
  const safe = useSafe();
  const dispatch = useAppDispatch();
  const [resolve, state] = useResolveFlagMutation();
  const done = (unhide: boolean) => safe(async () => {
    await resolve({ tenant, id: f.id, unhide }).unwrap();
    dispatch(pushToast({ message: t(unhide ? "resolvedUnhidden" : "resolvedToast"), severity: "success" }));
  })();
  const known = t.has(`rules.${f.rule}.label`);
  return (
    <Stack data-testid="flag-row" data-rule={f.rule} spacing={1} sx={{ p: 1.5, borderBottom: 1, borderColor: "divider" }}>
      <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", minWidth: 0 }}>
        <PersonAvatar name={f.userName} photo={f.photo} size={36} />
        <Box sx={{ minWidth: 0, flex: 1 }}>
          <Typography sx={{ fontWeight: 700 }} noWrap>
            {tenant ? f.userName
              : <Link href={`/people/${f.userId}`} style={{ color: "inherit", textDecoration: "none" }} data-testid="flag-user-link">{f.userName}</Link>}
          </Typography>
          <Typography variant="caption" color="text.secondary" component="div">
            {new Date(f.createdAt).toLocaleString(locale, { dateStyle: "short", timeStyle: "short" })}
            {f.resolvedAt && <> · {t("resolvedAt", { date: new Date(f.resolvedAt).toLocaleDateString(locale), by: f.resolvedBy ?? "—" })}</>}
          </Typography>
        </Box>
        {f.leaderboardHidden && (
          <Tooltip title={t("hiddenHint")}>
            <Chip size="small" color="warning" variant="outlined" icon={<VisibilityOffRoundedIcon />} label={t("hidden")} data-testid="flag-hidden-chip" />
          </Tooltip>
        )}
      </Stack>
      <Box>
        <Chip size="small" color="secondary" label={known ? t(`rules.${f.rule}.label`) : f.rule} sx={{ mr: 1, mb: 0.5 }} />
        {known && <Typography variant="body2" color="text.secondary" component="span">{t(`rules.${f.rule}.hint`)}</Typography>}
      </Box>
      <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 0.5 }}>
        {Object.entries(f.details ?? {}).map(([k, v]) => (
          <Chip key={k} size="small" variant="outlined" label={`${t.has(`detail.${k}`) ? t(`detail.${k}`) : k}: ${formatDetail(k, v, locale)}`} />
        ))}
      </Stack>
      {!f.resolvedAt && (
        <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1 }}>
          <Button size="small" variant="outlined" disabled={state.isLoading} onClick={() => done(false)} data-testid="flag-resolve">{t("resolve")}</Button>
          {f.leaderboardHidden && (
            <Button size="small" disabled={state.isLoading} onClick={() => done(true)} data-testid="flag-resolve-unhide">{t("resolveUnhide")}</Button>
          )}
        </Stack>
      )}
    </Stack>
  );
}

/** Admin tab "Flags": results of the nightly bot detection and people hidden from leaderboards. */
export default function Flags({ tenant }: { tenant?: string }) {
  const t = useTranslations("flags");
  const [status, setStatus] = useState<"open" | "resolved">("open");
  const { data, isLoading } = useAdminFlagsQuery({ tenant, status });
  const [setHidden, hideState] = useSetLeaderboardHiddenMutation();
  const safe = useSafe();
  const [pick, setPick] = useState<PickedUser | null>(null);
  const hidden = data?.hidden ?? [];
  return (
    <Stack spacing={2}>
      <Alert severity="info">{t("intro")}</Alert>
      <Stack direction="row" spacing={1}>
        {(["open", "resolved"] as const).map((k) => (
          <Chip key={k} clickable data-testid={`flags-filter-${k}`} aria-pressed={status === k}
            color={status === k ? "primary" : "default"} variant={status === k ? "filled" : "outlined"}
            label={t(k)} onClick={() => setStatus(k)} />
        ))}
      </Stack>
      <Card data-testid="flags-list">
        {!isLoading && data?.flags.length === 0 && (
          <Typography color="text.secondary" sx={{ p: 2 }} data-testid="flags-empty">{t(status === "open" ? "emptyOpen" : "emptyResolved")}</Typography>
        )}
        {data?.flags.map((f) => <FlagRow key={f.id} f={f} tenant={tenant} />)}
      </Card>

      <Typography variant="h6">{t("hiddenTitle")}</Typography>
      <Typography variant="body2" color="text.secondary">{t("hiddenIntro")}</Typography>
      <Card data-testid="hidden-list">
        {hidden.length === 0 && <Typography color="text.secondary" sx={{ p: 2 }}>{t("noHidden")}</Typography>}
        {hidden.map((u) => (
          <Stack key={u.userId} direction="row" spacing={1.5} data-testid="hidden-row" sx={{ p: 1.5, borderBottom: 1, borderColor: "divider", alignItems: "center" }}>
            <PersonAvatar name={u.name} photo={u.photo} size={32} />
            <Box sx={{ flex: 1, minWidth: 0 }}>
              <Typography noWrap sx={{ fontWeight: 600 }}>{u.name}</Typography>
              <Typography variant="caption" color="text.secondary">{t("openFlags", { count: u.openFlags })}</Typography>
            </Box>
            <Button size="small" disabled={hideState.isLoading} data-testid="unhide-user"
              onClick={safe(async () => { await setHidden({ tenant, id: u.userId, hidden: false }).unwrap(); })}>{t("unhide")}</Button>
          </Stack>
        ))}
        <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ p: 1.5, alignItems: { sm: "center" } }}>
          <AdminUserPicker tenant={tenant} value={pick} onChange={setPick} label={t("pickUser")} exclude={hidden.map((u) => u.userId)} testId="hide-user-picker" />
          <Button variant="outlined" disabled={!pick || hideState.isLoading} sx={{ flexShrink: 0 }} data-testid="hide-user"
            onClick={safe(async () => { if (pick) { await setHidden({ tenant, id: pick.id, hidden: true }).unwrap(); setPick(null); } })}>{t("hide")}</Button>
        </Stack>
      </Card>
    </Stack>
  );
}
