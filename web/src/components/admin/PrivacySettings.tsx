"use client";
// Privacy notice for /about: global (platform admin) and per tenant; missing language translated by AI.
import { useEffect, useImperativeHandle, useState, type Ref } from "react";
import { useTranslations } from "next-intl";
import { Accordion, AccordionDetails, AccordionSummary, Alert, Box, Button, Card, CardContent, CircularProgress, FormControlLabel, Stack, Switch, TextField, Typography } from "@mui/material";
import ExpandMoreRoundedIcon from "@mui/icons-material/ExpandMoreRounded";
import TranslateRoundedIcon from "@mui/icons-material/TranslateRounded";
import { errorCode } from "@/lib/api";
import { useAdminPrivacyQuery, useSaveAdminPrivacyMutation, useTranslatePrivacyMutation } from "@/lib/privacyApi";
import { useSafe } from "@/lib/useSafe";

const MAX = 8000;

/** Embedded in the tenant settings: no own save button – the tenant form's save calls `save()` (only if changed). */
export interface PrivacySettingsHandle { save: () => Promise<void> }

export default function PrivacySettings({ tenant, fixedScope, embeddedRef }: {
  tenant?: string; fixedScope?: "global"; embeddedRef?: Ref<PrivacySettingsHandle>;
}) {
  const t = useTranslations("privacy");
  const safe = useSafe();
  const scope: "tenant" | "global" = fixedScope ?? "tenant"; // global under Admin → Settings
  const { data } = useAdminPrivacyQuery({ scope, tenant });
  const [save, saveState] = useSaveAdminPrivacyMutation();
  const [translate, trState] = useTranslatePrivacyMutation();
  const [de, setDe] = useState("");
  const [en, setEn] = useState("");
  const [operator, setOperator] = useState("");
  const [msg, setMsg] = useState<{ sev: "success" | "error"; text: string } | null>(null);
  // tenant: own privacy notice on/off (off = the platform default applies; texts are cleared on save); the texts sit
  // in a collapsed panel that has to be opened every time
  const [own, setOwn] = useState(false);
  const [open, setOpen] = useState(false);
  useEffect(() => {
    if (data) { setDe(data.textDe); setEn(data.textEn); setOperator(data.operator ?? ""); setOwn(!!(data.textDe || data.textEn)); setOpen(false); }
  }, [data]);
  const tenantScope = scope === "tenant";
  const outDe = tenantScope && !own ? "" : de;
  const outEn = tenantScope && !own ? "" : en;
  const doSave = () => save({ scope, tenant, body: { textDe: outDe, textEn: outEn, ...(scope === "global" ? { operator } : {}) } }).unwrap();
  useImperativeHandle(embeddedRef, () => ({
    save: async () => { if (data && (outDe !== data.textDe || outEn !== data.textEn)) await doSave(); },
  }), [data, outDe, outEn]); // eslint-disable-line react-hooks/exhaustive-deps

  const doTranslate = async (from: "de" | "en") => {
    setMsg(null);
    try {
      const r = await translate({ scope, tenant, text: from === "de" ? de : en, from }).unwrap();
      if (r.lang === "en") setEn(r.translation); else setDe(r.translation);
    } catch (e) {
      const c = errorCode(e) ?? "error";
      setMsg({ sev: "error", text: t.has(`errors.${c}`) ? t(`errors.${c}`) : c });
    }
  };

  const field = (lang: "de" | "en", value: string, set: (v: string) => void, placeholder?: string) => (
    <Box>
      <TextField label={t(lang === "de" ? "textDe" : "textEn")} value={value} onChange={(e) => set(e.target.value)} multiline minRows={6} fullWidth
        placeholder={placeholder} inputProps={{ maxLength: MAX, "data-testid": `privacy-${lang}` }}
        helperText={`${value.length}/${MAX}`} />
      <Button size="small" startIcon={<TranslateRoundedIcon />} disabled={!value.trim() || trState.isLoading} sx={{ mt: 0.5 }}
        onClick={() => void doTranslate(lang)} data-testid={`privacy-translate-${lang}`}>
        {t(lang === "de" ? "translateToEn" : "translateToDe")}
      </Button>
    </Box>
  );

  return (
    <Card variant={scope === "tenant" ? "outlined" : undefined}>
      <CardContent>
        <Stack spacing={2}>
          <Typography variant="h6">{scope === "global" ? t("titleGlobal") : t("title")}</Typography>
          <Typography variant="body2" color="text.secondary">{t("intro")}</Typography>
          {scope === "tenant" && <Typography variant="caption" color="text.secondary">{t("tenantHint")}</Typography>}
          {scope === "global" && (
            <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5} sx={{ alignItems: { sm: "center" } }}>
              <TextField label={t("operator")} value={operator} onChange={(e) => setOperator(e.target.value)} helperText={t("operatorHint")} sx={{ flex: 1 }} />
              {data?.defaultDe && <Button variant="outlined" onClick={() => { setDe(data.defaultDe ?? ""); setEn(data.defaultEn ?? ""); }} data-testid="privacy-default">{t("useDefault")}</Button>}
            </Stack>
          )}
          {scope === "global" && <Typography variant="caption" color="text.secondary">{t("placeholders")}</Typography>}
          {tenantScope && (
            <FormControlLabel label={<><Typography>{t("useOwn")}</Typography>
              <Typography variant="caption" color="text.secondary">{own ? t("useOwnOn") : t("useOwnOff")}</Typography></>}
              control={<Switch checked={own} data-testid="privacy-own"
                onChange={(e) => { setOwn(e.target.checked); setOpen(e.target.checked); }} />} />
          )}
          {tenantScope ? own && (
            <Accordion expanded={open} onChange={(_, x) => setOpen(x)} disableGutters variant="outlined" data-testid="privacy-texts">
              <AccordionSummary expandIcon={<ExpandMoreRoundedIcon />}>
                <Typography sx={{ fontWeight: 600 }}>{t("ownTexts")}</Typography>
              </AccordionSummary>
              <AccordionDetails>
                <Stack spacing={2}>
                  {field("de", de, setDe, data?.global?.textDe || undefined)}
                  {field("en", en, setEn, data?.global?.textEn || undefined)}
                </Stack>
              </AccordionDetails>
            </Accordion>
          ) : (
            <>
              {field("de", de, setDe)}
              {field("en", en, setEn)}
            </>
          )}
          {trState.isLoading && <Alert severity="info" icon={<CircularProgress size={18} />}>{t("translating")}</Alert>}
          {msg && <Alert severity={msg.sev} onClose={() => setMsg(null)}>{msg.text}</Alert>}
          {!embeddedRef && (
            <Button variant="contained" sx={{ alignSelf: "flex-start" }} disabled={saveState.isLoading} data-testid="privacy-save"
              onClick={safe(async () => { await doSave(); setMsg({ sev: "success", text: t("saved") }); })}>
              {t("save")}
            </Button>
          )}
        </Stack>
      </CardContent>
    </Card>
  );
}
