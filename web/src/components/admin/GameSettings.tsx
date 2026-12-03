"use client";
// Platform game defaults: question limit per person (per calendar day or rolling window; overridable per tenant)
// and the Gesichts-Match default (local age/gender model; tenants can inherit it or set their own value).
import { useEffect, useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, Button, Card, CardContent, MenuItem, Stack, TextField, Typography } from "@mui/material";
import { api, errorCode } from "@/lib/api";
import type { FaceMatchMode } from "@/lib/types";
import { FaceMatchOffDialog, FaceMatchPrivacyHint, FaceMatchUnavailable } from "./FaceMatchField";
import LimitFields, { fromLimitForm, limitFormValid, toLimitForm, type LimitForm } from "./LimitFields";

const gameApi = api.enhanceEndpoints({ addTagTypes: ["GameSettings", "FaceMatch"] }).injectEndpoints({
  endpoints: (b) => ({
    gameSettings: b.query<{ dailyQuestionLimit: number; dailyLimitHours: number; default: number; faceMatch?: FaceMatchMode; faceAvailable?: boolean }, void>({ query: () => "/admin/game-settings", providesTags: ["GameSettings"] }),
    saveGameSettings: b.mutation<unknown, { dailyQuestionLimit: number | null; dailyLimitHours: number | null; faceMatch?: FaceMatchMode }>({
      query: (body) => ({ url: "/admin/game-settings", method: "PUT", body }), invalidatesTags: ["GameSettings", "FaceMatch"],
    }),
  }),
});

export default function GameSettings() {
  const t = useTranslations("gameSettings");
  const { data } = gameApi.useGameSettingsQuery();
  const [save, saveState] = gameApi.useSaveGameSettingsMutation();
  const [limit, setLimit] = useState<LimitForm | null>(null);
  const tf = useTranslations("faceMatch");
  const [face, setFace] = useState<FaceMatchMode>("local");
  const [confirmOff, setConfirmOff] = useState(false); // switching off deletes the estimates of all inheriting tenants
  const [msg, setMsg] = useState<{ sev: "success" | "error"; text: string } | null>(null);
  useEffect(() => {
    if (!data) return;
    setLimit(toLimitForm(data.dailyQuestionLimit, data.dailyLimitHours, false, data.default));
    setFace(data.faceMatch ?? "local");
  }, [data]);
  const submit = async () => {
    try {
      if (!limit) return;
      await save({ ...fromLimitForm(limit), ...(data?.faceMatch ? { faceMatch: face } : {}) }).unwrap();
      setMsg({ sev: "success", text: t("saved") });
    } catch (e) {
      setMsg({ sev: "error", text: errorCode(e) === "invalid_daily_limit" ? t("invalid") : errorCode(e) === "invalid_face_match" ? tf("invalid") : (errorCode(e) ?? "error") });
    }
  };
  return (
    <Card data-testid="game-settings">
      <CardContent>
        <Stack spacing={2}>
          <Typography variant="h6">{t("title")}</Typography>
          <Typography variant="body2" color="text.secondary">{t("dailyLimitHint", { def: data?.default ?? 200 })}</Typography>
          {limit && <LimitFields value={limit} onChange={setLimit} testId="platform-limit" />}
          {data?.faceMatch && (
            <Stack spacing={1} data-testid="platform-face-match">
              <TextField select label={tf("globalLabel")} value={face} sx={{ maxWidth: 360 }} data-testid="platform-face-match-select"
                onChange={(e) => { const v = e.target.value as FaceMatchMode; if (v === "off" && data.faceMatch === "local") setConfirmOff(true); else setFace(v); }}>
                <MenuItem value="off" data-testid="face-match-option-off">{tf("modes.off")}</MenuItem>
                <MenuItem value="local" data-testid="face-match-option-local">{tf("modes.local")}</MenuItem>
              </TextField>
              <Typography variant="caption" color="text.secondary">{tf("globalHint")}</Typography>
              {data.faceAvailable === false && <FaceMatchUnavailable />}
              <FaceMatchPrivacyHint />
              <FaceMatchOffDialog open={confirmOff} onCancel={() => setConfirmOff(false)} onConfirm={() => { setFace("off"); setConfirmOff(false); }} />
            </Stack>
          )}
          {msg && <Alert severity={msg.sev} onClose={() => setMsg(null)}>{msg.text}</Alert>}
          <Button variant="contained" sx={{ alignSelf: "flex-start" }} disabled={saveState.isLoading || !limit || !limitFormValid(limit)} onClick={() => void submit()}>{t("save")}</Button>
        </Stack>
      </CardContent>
    </Card>
  );
}
