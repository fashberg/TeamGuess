"use client";
import { useEffect, useState } from "react";
import { useTranslations } from "next-intl";
import {
  Alert, Autocomplete, Box, Button, Card, CardContent, Chip, CircularProgress, Divider, FormControlLabel, MenuItem, Stack,
  Switch, TextField, ToggleButton, ToggleButtonGroup, Typography,
} from "@mui/material";
import ImageSearchRoundedIcon from "@mui/icons-material/ImageSearchRounded";
import TranslateRoundedIcon from "@mui/icons-material/TranslateRounded";
import CheckCircleRoundedIcon from "@mui/icons-material/CheckCircleRounded";
import CancelRoundedIcon from "@mui/icons-material/CancelRounded";
import HelpRoundedIcon from "@mui/icons-material/HelpRounded";
import { errorCode, useAdminAIQuery, useAdminSaveAIMutation, useAdminTestAIMutation } from "@/lib/api";
import type { AISettings } from "@/lib/types";
import { useErrorMessage, useSafe } from "@/lib/useSafe";

const MAX_HINTS = 1000;
const DEFAULT_LIMIT = 25; // server default when no global daily limit is set

/**
 * AI settings on two levels:
 *  - global (super admins only): provider + API key + default policy for all tenants
 *  - tenant: own policy for the question AI (empty = global) and optionally an own provider (override)
 */
/** fixedScope: no global/tenant toggle (platform console: global; tenant host in subdomain mode: tenant). */
export default function AISettingsPanel({ tenant, tenantName, isSuper, fixedScope }: { tenant?: string; tenantName?: string; isSuper: boolean; fixedScope?: "global" | "tenant" }) {
  const t = useTranslations("admin");
  const tc = useTranslations("common");
  const errMsg = useErrorMessage();
  const [scope, setScope] = useState<"global" | "tenant">(fixedScope ?? (isSuper ? "global" : "tenant"));
  const { data, isFetching } = useAdminAIQuery({ scope, tenant });
  const [save, saveState] = useAdminSaveAIMutation();
  const [test, testState] = useAdminTestAIMutation();
  const [form, setForm] = useState<AISettings | null>(null);
  const [apiKey, setApiKey] = useState("");
  const [clearKey, setClearKey] = useState(false);
  const [saved, setSaved] = useState(false);
  const [fieldError, setFieldError] = useState<{ field: "hints" | "dailyLimit"; msg: string } | null>(null);
  const [testResult, setTestResult] = useState<{ ok: boolean; text: string } | null>(null);
  const safe = useSafe();

  useEffect(() => {
    if (data) {
      const def = data.providers.find((p) => p.key === data.settings.provider)?.defaultEndpoint;
      setForm({ ...data.settings, endpoint: data.settings.endpoint || def || "" }); // prefill default URL
      setApiKey("");
      setClearKey(false);
      setFieldError(null);
    }
  }, [data]);

  if (!data || !form || data.scope !== scope) return <CircularProgress />;
  const isTenant = scope === "tenant";
  const g = data.global;
  const provider = data.providers.find((p) => p.key === form.provider);
  const set = <K extends keyof AISettings>(k: K, v: AISettings[K]) => { setForm({ ...form, [k]: v }); setSaved(false); setFieldError(null); };
  // Only platform admins change provider/override (server: 403 provider_super_only)
  const providerDisabled = (isTenant && !form.override) || !isSuper;
  const globalLimit = g?.dailyLimit || DEFAULT_LIMIT;
  const strictLabel = (v: string) => t(`strictness${v.charAt(0).toUpperCase()}${v.slice(1)}`);
  const imageLabel = (v: string) => (v === "reject" ? t("imagePolicyReject") : t("imagePolicyReview"));
  const fromGlobal = (v: string) => t("aiFromGlobal", { value: v });

  const toggleOverride = (on: boolean) => {
    // Enabling an own provider: prefill empty provider fields with the currently effective provider (without API key)
    const eff = data.effective;
    const fill = on && !form.provider && eff
      ? { provider: eff.provider, model: eff.model, fastModel: eff.fastModel, endpoint: eff.endpoint, azureApiVersion: eff.azureApiVersion, vision: eff.vision, effort: eff.effort }
      : {};
    setForm({ ...form, ...fill, override: on });
    setSaved(false);
  };

  const submit = safe(async () => {
    setFieldError(null);
    const body: Record<string, unknown> = { ...form, hints: (form.hints ?? "").trim(), dailyLimit: Number(form.dailyLimit) || 0 };
    if (apiKey) body.apiKey = apiKey;
    else if (clearKey) body.apiKey = "";
    try {
      await save({ scope, tenant, body }).unwrap();
      setSaved(true);
    } catch (e) {
      const code = errorCode(e);
      if (code === "invalid_ai_hints") return setFieldError({ field: "hints", msg: errMsg(e) });
      if (code === "invalid_ai_limit") return setFieldError({ field: "dailyLimit", msg: errMsg(e) });
      throw e; // other errors as toast
    }
  });

  const runTest = safe(async (kind: "text" | "vision" | "fast") => {
    setTestResult(null);
    const r = await test({ scope, tenant, kind }).unwrap();
    if (!r.ok) setTestResult({ ok: false, text: r.error ?? t("testFailed") });
    else if (kind === "vision") setTestResult({ ok: !!r.visionSupported, text: r.visionSupported ? t("visionSupported") : t("visionNotSupported") });
    else setTestResult({ ok: true, text: (r.model ? `${r.model}\n` : "") + JSON.stringify(r.result, null, 2) });
  });

  const VisionIcon = form.visionSupported ? CheckCircleRoundedIcon : form.visionSource === "unknown" ? HelpRoundedIcon : CancelRoundedIcon;
  const visionLabel = form.visionSupported ? t("visionSupported") : form.visionSource === "unknown" ? t("visionUnknown") : t("visionNotSupported");
  const hintsLen = (form.hints ?? "").length;
  // A select with "" = "inherit from global" needs a permanently shrunk label
  const inheritSelect = isTenant ? { select: { displayEmpty: true }, inputLabel: { shrink: true } } : undefined;

  const policy = (
    <Card data-testid="ai-policy">
      <CardContent>
        <Stack spacing={2.5}>
          <Box>
            <Typography variant="h6">{isTenant ? t("aiPolicyTenant", { tenant: tenantName ?? "" }) : t("aiPolicyGlobal")}</Typography>
            <Typography variant="body2" color="text.secondary">{isTenant ? t("aiPolicyTenantHint") : t("aiPolicyGlobalHint")}</Typography>
          </Box>
          <FormControlLabel control={<Switch checked={form.enabled} onChange={(e) => set("enabled", e.target.checked)} data-testid="ai-enabled" />}
            label={<>
              <Typography>{t("aiEnabled")}</Typography>
              <Typography variant="caption" color="text.secondary" component="div">{t("aiEnabledHint")}</Typography>
              {isTenant && !form.override && (
                <Typography variant="caption" color={g?.enabled ? "text.secondary" : "warning.main"} component="div">
                  {g?.enabled ? t("aiEnabledTenantHint") : t("aiEnabledGlobalOff")}
                </Typography>
              )}
            </>} />
          <TextField select label={t("strictness")} value={form.strictness ?? ""} slotProps={inheritSelect}
            onChange={(e) => set("strictness", e.target.value as AISettings["strictness"])}>
            {isTenant && <MenuItem value="">{fromGlobal(strictLabel(g?.strictness || "medium"))}</MenuItem>}
            <MenuItem value="low">{t("strictnessLow")}</MenuItem>
            <MenuItem value="medium">{t("strictnessMedium")}</MenuItem>
            <MenuItem value="high">{t("strictnessHigh")}</MenuItem>
          </TextField>
          <TextField select label={t("imagePolicy")} value={form.imagePolicy ?? ""} slotProps={inheritSelect}
            onChange={(e) => set("imagePolicy", e.target.value as AISettings["imagePolicy"])}>
            {isTenant && <MenuItem value="">{fromGlobal(imageLabel(g?.imagePolicy || "review"))}</MenuItem>}
            <MenuItem value="review">{t("imagePolicyReview")}</MenuItem>
            <MenuItem value="reject">{t("imagePolicyReject")}</MenuItem>
          </TextField>
          <TextField label={t("extraInstructions")} multiline minRows={2} value={form.extraInstructions ?? ""}
            placeholder={isTenant && g?.extraInstructions ? fromGlobal(g.extraInstructions) : undefined}
            slotProps={isTenant && g?.extraInstructions ? { inputLabel: { shrink: true } } : undefined}
            onChange={(e) => set("extraInstructions", e.target.value)} />
          <TextField label={t("aiHints")} multiline minRows={3} value={form.hints ?? ""}
            placeholder={isTenant && g?.hints ? fromGlobal(g.hints) : t("aiHintsPlaceholder")}
            onChange={(e) => set("hints", e.target.value)} error={fieldError?.field === "hints"}
            helperText={<Stack component="span" direction="row" spacing={1} sx={{ justifyContent: "space-between" }}>
              <span>{fieldError?.field === "hints" ? fieldError.msg : t("aiHintsHelp")}</span>
              <span style={{ flexShrink: 0 }}>{hintsLen}/{MAX_HINTS}</span>
            </Stack>}
            slotProps={{ inputLabel: { shrink: true }, htmlInput: { maxLength: MAX_HINTS, "data-testid": "ai-hints" } }} />
          <TextField label={t("aiDailyLimit")} type="number" value={form.dailyLimit || ""}
            placeholder={isTenant ? fromGlobal(String(globalLimit)) : String(DEFAULT_LIMIT)}
            onChange={(e) => set("dailyLimit", Math.max(0, Math.floor(Number(e.target.value) || 0)))}
            error={fieldError?.field === "dailyLimit"}
            helperText={fieldError?.field === "dailyLimit" ? fieldError.msg
              : isTenant ? t("aiDailyLimitTenantHelp", { limit: globalLimit }) : t("aiDailyLimitGlobalHelp", { limit: DEFAULT_LIMIT })}
            slotProps={{ inputLabel: { shrink: true }, htmlInput: { min: 0, max: 10000, step: 1, "data-testid": "ai-daily-limit" } }} />
        </Stack>
      </CardContent>
    </Card>
  );

  const providerCard = (
    <Card data-testid="ai-provider">
      <CardContent>
        <Stack spacing={2.5}>
          <Box>
            <Typography variant="h6">{isTenant ? t("aiProviderTenant") : t("aiProviderGlobal")}</Typography>
            <Typography variant="body2" color="text.secondary">{isTenant ? t("aiProviderTenantHint") : t("aiProviderGlobalHint")}</Typography>
          </Box>
          {isTenant && (
            <FormControlLabel disabled={!isSuper} control={<Switch checked={!!form.override} onChange={(e) => toggleOverride(e.target.checked)} data-testid="ai-override" />}
              label={t("aiOverride")} />
          )}
          {!isSuper && <Alert severity="info" data-testid="ai-provider-readonly">{t("aiProviderReadOnly")}</Alert>}
          {(!isTenant || form.override) && (
            <>
              <TextField select label={t("provider")} value={form.provider} disabled={providerDisabled}
                onChange={(e) => {
                  const p = data.providers.find((x) => x.key === e.target.value);
                  // Switch the endpoint too if it was empty or matched the old provider's default
                  const keep = form.endpoint && form.endpoint !== provider?.defaultEndpoint;
                  setForm({ ...form, provider: e.target.value as AISettings["provider"], model: p?.presets?.[0]?.model ?? p?.models[0] ?? "",
                    fastModel: p?.presets?.[0]?.fastModel ?? "",
                    endpoint: keep ? form.endpoint : p?.defaultEndpoint ?? "" });
                  setSaved(false);
                }}>
                {data.providers.map((p) => <MenuItem key={p.key} value={p.key}>{p.label}</MenuItem>)}
              </TextField>
              {!!provider?.presets?.length && ( // two suggested model pairs (strong + fast)
                <Stack direction="row" sx={{ flexWrap: "wrap", gap: 1 }} data-testid="ai-presets">
                  {provider.presets.map((ps) => (
                    <Chip key={ps.key} disabled={providerDisabled} data-testid={`ai-preset-${ps.key}`}
                      color={form.model === ps.model && (form.fastModel ?? "") === ps.fastModel ? "primary" : "default"}
                      label={`${t(`preset.${ps.key}`)}: ${ps.model} + ${ps.fastModel}`}
                      onClick={() => { setForm({ ...form, model: ps.model, fastModel: ps.fastModel }); setSaved(false); }} />
                  ))}
                </Stack>
              )}
              <Autocomplete freeSolo disabled={providerDisabled} options={provider?.models ?? []} value={form.model}
                onInputChange={(_, v) => set("model", v)} renderInput={(p) => <TextField {...p} label={t("model")} helperText={t("modelHint")} />} />
              <Autocomplete freeSolo disabled={providerDisabled} options={provider?.models ?? []} value={form.fastModel ?? ""}
                onInputChange={(_, v) => set("fastModel", v)} data-testid="ai-fast-model"
                renderInput={(p) => <TextField {...p} label={t("fastModel")} helperText={t("fastModelHint")} />} />
              {form.provider !== "fake" && (
                <TextField label={t("endpoint")} value={form.endpoint ?? ""} disabled={providerDisabled} onChange={(e) => set("endpoint", e.target.value)}
                  placeholder={provider?.defaultEndpoint ?? provider?.endpointExample} data-testid="ai-endpoint"
                  helperText={provider?.defaultEndpoint ? (
                    <>
                      {t("endpointDefault", { url: provider.defaultEndpoint })}
                      {form.endpoint !== provider.defaultEndpoint && (
                        <Button size="small" sx={{ ml: 1, py: 0, minWidth: 0 }} onClick={() => set("endpoint", provider.defaultEndpoint!)}>{t("endpointReset")}</Button>
                      )}
                    </>
                  ) : t("endpointHintAzure")} />
              )}
              {form.provider === "azure" && (
                <TextField label={t("azureApiVersion")} value={form.azureApiVersion ?? ""} disabled={providerDisabled} placeholder="2024-10-21"
                  onChange={(e) => set("azureApiVersion", e.target.value)} />
              )}
              {form.provider !== "fake" && (
                <Stack direction="row" spacing={1} sx={{ alignItems: "flex-start" }}>
                  <TextField label={t("apiKey")} type="password" fullWidth value={apiKey} disabled={providerDisabled} autoComplete="new-password"
                    placeholder={form.hasApiKey && !clearKey ? "************" : ""}
                    slotProps={{ inputLabel: { shrink: (form.hasApiKey && !clearKey) || apiKey.length > 0 } }}
                    onChange={(e) => { setApiKey(e.target.value); setSaved(false); }} helperText={form.hasApiKey && !clearKey ? t("apiKeySet") : undefined} />
                  {form.hasApiKey && <Button color="error" disabled={providerDisabled} onClick={() => setClearKey(true)}>{t("apiKeyClear")}</Button>}
                </Stack>
              )}
              <Divider />
              <Box>
                <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1 }}>
                  <VisionIcon color={form.visionSupported ? "success" : form.visionSource === "unknown" ? "warning" : "error"} />
                  <Typography sx={{ fontWeight: 700 }} data-testid="vision-status">{visionLabel}</Typography>
                  <Chip size="small" label={t(`visionSource.${form.visionSource}`)} />
                </Stack>
                <TextField select fullWidth label={t("vision")} value={form.vision || "auto"} disabled={providerDisabled}
                  onChange={(e) => set("vision", e.target.value as AISettings["vision"])}>
                  <MenuItem value="auto">{t("visionAuto")}</MenuItem>
                  <MenuItem value="yes">{t("visionYes")}</MenuItem>
                  <MenuItem value="no">{t("visionNo")}</MenuItem>
                </TextField>
              </Box>
              {form.provider === "anthropic" && (
                <TextField select label={t("effort")} value={form.effort || "low"} disabled={providerDisabled} onChange={(e) => set("effort", e.target.value)}>
                  {["low", "medium", "high"].map((x) => <MenuItem key={x} value={x}>{x}</MenuItem>)}
                </TextField>
              )}
            </>
          )}
        </Stack>
      </CardContent>
    </Card>
  );

  return (
    <Stack spacing={2}>
      {isSuper && !fixedScope && (
        <ToggleButtonGroup exclusive size="small" value={scope} onChange={(_, v) => v && setScope(v)} data-testid="ai-scope">
          <ToggleButton value="global" data-testid="ai-scope-global">{t("aiGlobal")}</ToggleButton>
          <ToggleButton value="tenant" data-testid="ai-scope-tenant">{t("aiTenant")}</ToggleButton>
        </ToggleButtonGroup>
      )}
      {isTenant && data.effective && (
        <Alert severity={data.effective.enabled ? "info" : "warning"}>
          {t("effective", { provider: data.effective.provider, model: data.effective.model })}
          {" · "}{data.effective.enabled ? t("aiEffectiveOn", { limit: data.effective.dailyLimit || globalLimit }) : t("aiEffectiveOff")}
        </Alert>
      )}
      {isTenant ? <>{policy}{providerCard}</> : <>{providerCard}{policy}</>}
      <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
        <Button variant="contained" onClick={submit} disabled={saveState.isLoading || isFetching} data-testid="ai-save">{tc("save")}</Button>
        {saved && <Typography color="success.main" variant="body2" data-testid="ai-saved">✓ {tc("saved")}</Typography>}
      </Stack>
      <Card>
        <CardContent>
          <Stack direction={{ xs: "column", sm: "row" }} spacing={1}>
            <Button variant="outlined" startIcon={<TranslateRoundedIcon />} onClick={() => runTest("text")} disabled={testState.isLoading}>{t("testText")}</Button>
            <Button variant="outlined" startIcon={<ImageSearchRoundedIcon />} onClick={() => runTest("vision")} disabled={testState.isLoading}>{t("testVision")}</Button>
            <Button variant="outlined" startIcon={<TranslateRoundedIcon />} onClick={() => runTest("fast")} disabled={testState.isLoading} data-testid="ai-test-fast">{t("testFast")}</Button>
            {testState.isLoading && <CircularProgress size={24} />}
          </Stack>
          {testResult && (
            <Alert severity={testResult.ok ? "success" : "error"} sx={{ mt: 2, whiteSpace: "pre-wrap", wordBreak: "break-word" }}>
              {testResult.text}
            </Alert>
          )}
        </CardContent>
      </Card>
    </Stack>
  );
}
