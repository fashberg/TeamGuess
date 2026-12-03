"use client";
// Platform default skin: for login/invitation and tenants without their own skin (platform admins only).
import { useEffect, useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, Button, Card, CardContent, MenuItem, Stack, TextField, Typography } from "@mui/material";
import { api } from "@/lib/api";
import { useSafe } from "@/lib/useSafe";
import { SKIN_DEFS, type Skin } from "@/theme";

const appearanceApi = api.enhanceEndpoints({ addTagTypes: ["Appearance"] }).injectEndpoints({
  endpoints: (b) => ({
    appearance: b.query<{ defaultSkin: Skin }, void>({ query: () => "/admin/appearance", providesTags: ["Appearance"] }),
    saveAppearance: b.mutation<{ defaultSkin: string }, { defaultSkin: string }>({
      query: (body) => ({ url: "/admin/appearance", method: "PUT", body }), invalidatesTags: ["Appearance"],
    }),
  }),
});

export default function AppearanceSettings() {
  const t = useTranslations("appearance");
  const ta = useTranslations("admin");
  const safe = useSafe();
  const { data } = appearanceApi.useAppearanceQuery();
  const [save, saveState] = appearanceApi.useSaveAppearanceMutation();
  const [skin, setSkin] = useState("default");
  const [saved, setSaved] = useState(false);
  useEffect(() => { if (data) setSkin(data.defaultSkin); }, [data]);
  return (
    <Card data-testid="appearance-settings">
      <CardContent>
        <Stack spacing={2}>
          <Typography variant="h6">{t("title")}</Typography>
          <Typography variant="body2" color="text.secondary">{t("intro")}</Typography>
          <TextField select label={ta("skin")} value={skin} onChange={(e) => { setSkin(e.target.value); setSaved(false); }} sx={{ maxWidth: 320 }}>
            {/* private skins belong to one tenant (the custom skin needs its brand package) – never the platform default */}
            {SKIN_DEFS.filter((d) => !d.private).map((d) => <MenuItem key={d.id} value={d.id}>{ta(`skins.${d.id}`)}</MenuItem>)}
          </TextField>
          {saved && <Alert severity="success">{t("saved")}</Alert>}
          <Button variant="contained" sx={{ alignSelf: "flex-start" }} disabled={saveState.isLoading}
            onClick={safe(async () => { await save({ defaultSkin: skin }).unwrap(); setSaved(true); })}>{t("save")}</Button>
        </Stack>
      </CardContent>
    </Card>
  );
}
