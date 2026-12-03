"use client";
import GuardedDialog from "@/components/GuardedDialog";
import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { Alert, Box, Button, ButtonBase, DialogActions, DialogContent, DialogTitle, Card, CardContent, Divider, FormControlLabel, MenuItem, Stack, Switch, TextField, Typography } from "@mui/material";
import { useColorScheme } from "@mui/material/styles";
import { useMeQuery, usePutSettingsMutation, useSettingsQuery } from "@/lib/api";
import { familyApi } from "@/lib/familyApi";
import { useAppDispatch } from "@/lib/hooks";
import { FamilyRadiusSlider } from "@/components/family/FamilyRadius";
import { setLocaleCookie } from "@/lib/hooks";
import type { UserSettings } from "@/lib/types";
import { useSafe } from "@/lib/useSafe";
import SecuritySettings from "@/components/SecuritySettings";
import OptOutSetting from "@/components/OptOutSetting";
import AiConnections from "@/components/AiConnections";
import { mcpAvailable } from "@/lib/mcp";
import NotificationSettings from "@/components/NotificationSettings";
import SkinPreview from "@/components/SkinPreview";
import { useSkin } from "@/app/providers";
import type { Skin } from "@/theme";
import { useHost } from "@/lib/host";

export default function SettingsPage() {
  const t = useTranslations("settings");
  const ta = useTranslations("audio");
  const tc = useTranslations("common");
  const [trainerConfirm, setTrainerConfirm] = useState(false); // turning it off deletes learning progress
  const router = useRouter();
  const { data: me } = useMeQuery();
  const adminHost = useHost().host.mode === "admin"; // platform console: no game settings (learning trainer, opt-out …)
  const [save] = usePutSettingsMutation();
  const dispatch = useAppDispatch();
  // Family visibility filter (null = off / company tenant); radius = effective value (own choice or tenant default)
  const { data: full } = useSettingsQuery(undefined, { skip: me?.tenant.edition !== "family" || adminHost });
  const fv = full?.familyVisibility ?? null;
  const [radius, setRadius] = useState<number | null>(null); // while dragging / saving
  useEffect(() => setRadius(null), [fv?.radius]);
  // deep link from the tree/list/game hints (/settings#family-radius): the card renders only once the settings are loaded
  const fvLoaded = !!fv;
  useEffect(() => {
    if (fvLoaded && window.location.hash === "#family-radius") document.getElementById("family-radius")?.scrollIntoView({ behavior: "smooth", block: "start" });
  }, [fvLoaded]);
  const { setMode } = useColorScheme();
  const tsk = useTranslations("admin.skins");
  const { setSkin } = useSkin();
  // Optimistic display: changes visible immediately, server state wins after the refetch.
  const safe = useSafe();
  const [local, setLocal] = useState<(Partial<UserSettings> & { userOptOut?: boolean }) | null>(null);
  useEffect(() => setLocal(null), [me]);
  if (!me) return null;
  const s = { ...me.settings, ...local };

  const update = (patch: Partial<UserSettings> & { userOptOut?: boolean }) => safe(async () => {
    setLocal((l) => ({ ...l, ...patch }));
    const next = { ...me.settings, ...patch };
    if (patch.theme) setMode(patch.theme);
    if (patch.skin !== undefined && me.skins) setSkin(patch.skin || me.skins.tenantDefault); // apply instantly
    await save(next).unwrap();
    if (patch.familyRadius !== undefined) {
      // a different range changes what the player sees everywhere: family lists, tree, to-dos, questions, leaderboards
      dispatch(familyApi.util.invalidateTags(["Family", "FamilyTodos", "Leaderboard", "Qotd", "Eligibility", "Me"]));
    }
    if (patch.locale) {
      setLocaleCookie(patch.locale);
      router.refresh(); // server renders in the new language (or browser language for "auto")
    }
  })().catch(() => setLocal(null));

  return (
    <Stack spacing={2}>
      <Typography variant="h4">{t("title")}</Typography>
      <Card>
        <CardContent>
          <Stack spacing={2.5}>
            <TextField select label={t("language")} value={s.locale} onChange={(e) => update({ locale: e.target.value as UserSettings["locale"] })}
              slotProps={{ select: { inputProps: { "data-testid": "locale-select" } } }}>
              <MenuItem value="auto">{t("languageAuto")}</MenuItem>
              <MenuItem value="de">Deutsch</MenuItem>
              <MenuItem value="en">English</MenuItem>
            </TextField>
            <TextField select label={t("theme")} value={s.theme} onChange={(e) => update({ theme: e.target.value as UserSettings["theme"] })}>
              <MenuItem value="system">{t("themeSystem")}</MenuItem>
              <MenuItem value="light">{t("themeLight")}</MenuItem>
              <MenuItem value="dark">{t("themeDark")}</MenuItem>
            </TextField>
            {/* Skin picker: only when the tenant allows more than one skin */}
            {me.skins && me.skins.allowed.length > 1 && (
              <Box data-testid="skin-picker">
                <Typography variant="subtitle2" sx={{ mb: 1 }}>{t("skin")}</Typography>
                <Box sx={{ display: "grid", gridTemplateColumns: "repeat(auto-fill, minmax(96px, 1fr))", gap: 1 }}>
                  {(["", ...me.skins.allowed] as (Skin | "")[]).map((id) => {
                    const selected = (s.skin ?? "") === id;
                    return (
                      <ButtonBase key={id || "team"} onClick={() => !selected && update({ skin: id })} aria-pressed={selected}
                        data-testid={`skin-option-${id || "team"}`}
                        sx={{ flexDirection: "column", gap: 0.75, p: 1, borderRadius: 1, border: 2, alignItems: "center",
                          borderColor: selected ? "primary.main" : "divider", bgcolor: selected ? "action.selected" : "transparent" }}>
                        <SkinPreview skin={id || me.skins!.tenantDefault} brand={me.tenant.brand ?? null} />
                        <Typography variant="caption" sx={{ fontWeight: selected ? 800 : 500, lineHeight: 1.2, textAlign: "center" }}>
                          {id === "company" && me.tenant.brand ? me.tenant.brand.name : id ? tsk(id) : t("skinTeam")}
                        </Typography>
                      </ButtonBase>
                    );
                  })}
                </Box>
              </Box>
            )}
            <Divider />
            <FormControlLabel control={<Switch checked={s.notifications} onChange={(e) => update({ notifications: e.target.checked })} />}
              label={<><Typography>{t("notifications")}</Typography><Typography variant="caption" color="text.secondary">{t("notificationsHint")}</Typography></>} />
            <TextField select label={t("sound")} value={s.audio} onChange={(e) => update({ audio: e.target.value as UserSettings["audio"] })}>
              <MenuItem value="all">{ta("all")}</MenuItem>
              <MenuItem value="sfx">{ta("sfx")}</MenuItem>
              <MenuItem value="off">{ta("off")}</MenuItem>
            </TextField>
            {!adminHost && <><Divider />
            {/* Learning trainer: greyed out if the tenant disabled it; turning it off deletes all data after confirmation */}
            <FormControlLabel data-testid="learn-trainer" id="learn-trainer" sx={{ scrollMarginTop: 80 }}
              disabled={me.learnTrainer?.tenant === false}
              control={<Switch checked={me.learnTrainer?.tenant !== false && s.learnTrainer !== false} data-testid="learn-trainer-switch"
                onChange={(e) => (e.target.checked ? update({ learnTrainer: true }) : setTrainerConfirm(true))} />}
              label={<><Typography>{t("learnTrainer")}</Typography><Typography variant="caption" color="text.secondary" component="div">
                {me.learnTrainer?.tenant === false ? t("learnTrainerTenantOff") : t("learnTrainerHint")}</Typography></>} /></>}
            <GuardedDialog open={trainerConfirm} onClose={() => setTrainerConfirm(false)}>
              <DialogTitle>{t("learnTrainerConfirmTitle")}</DialogTitle>
              <DialogContent><Typography>{t("learnTrainerConfirmText")}</Typography></DialogContent>
              <DialogActions>
                <Button onClick={() => setTrainerConfirm(false)}>{tc("cancel")}</Button>
                <Button color="error" variant="contained" data-testid="learn-trainer-confirm"
                  onClick={() => { setTrainerConfirm(false); update({ learnTrainer: false }); }}>{t("learnTrainerConfirm")}</Button>
              </DialogActions>
            </GuardedDialog>
          </Stack>
        </CardContent>
      </Card>
      {/* chat notifications: Web Push on this device + daily email about unread messages */}
      {!adminHost && <NotificationSettings settings={s} onChange={update} />}
      {/* Family visibility filter: own range 1..max (0 = back to the tenant default) */}
      {fv && (
        <Card id="family-radius" sx={{ scrollMarginTop: 80 }} data-testid="family-radius">
          <CardContent>
            <Stack spacing={1.5}>
              <Typography variant="h6">{t("familyRadius")}</Typography>
              <Typography variant="body2" color="text.secondary">{t("familyRadiusHint")}</Typography>
              <FamilyRadiusSlider value={radius ?? fv.radius} max={fv.max} testId="family-radius-slider"
                onChange={setRadius} onCommit={(v) => v !== fv.radius && update({ familyRadius: v })} />
              <Stack direction="row" spacing={1} sx={{ alignItems: "center", flexWrap: "wrap", rowGap: 0.5 }}>
                <Typography variant="caption" color="text.secondary" sx={{ flex: 1 }}>{t("familyRadiusDefault", { n: fv.default })}</Typography>
                {me.settings.familyRadius != null && (
                  <Button size="small" data-testid="family-radius-reset" onClick={() => { setRadius(fv.default); update({ familyRadius: 0 }); }}>
                    {t("familyRadiusReset")}</Button>
                )}
              </Stack>
            </Stack>
          </CardContent>
        </Card>
      )}
      {/* MCP server: connected AI assistants (family members, company staff – lib/mcp.ts; the card also hides itself
          when the API says it isn't available) */}
      {!adminHost && mcpAvailable(me) && <AiConnections />}
      {!adminHost && <Card>
        <CardContent>
          <Typography variant="h6" sx={{ mb: 1 }}>{t("privacy")}</Typography>
          <OptOutSetting />
        </CardContent>
      </Card>}
      {/* manual tenants and all accounts with a local password (admins) – SecuritySettings hides itself otherwise */}
      <SecuritySettings />
    </Stack>
  );
}
