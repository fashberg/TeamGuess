"use client";
import { useEffect, useMemo, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import {
  Alert, Autocomplete, Box, Button, Card, CardContent, Checkbox, Chip, CircularProgress, Divider, FormControlLabel, IconButton,
  MenuItem, Radio, RadioGroup, Stack, Step, StepButton, Stepper, Switch, TextField, Tooltip, Typography,
} from "@mui/material";
import ContentCopyRoundedIcon from "@mui/icons-material/ContentCopyRounded";
import DeleteOutlineRoundedIcon from "@mui/icons-material/DeleteOutlineRounded";
import OpenInNewRoundedIcon from "@mui/icons-material/OpenInNewRounded";
import CheckCircleRoundedIcon from "@mui/icons-material/CheckCircleRounded";
import CancelRoundedIcon from "@mui/icons-material/CancelRounded";
import {
  useAdminSyncTenantMutation, useAdminTenantsQuery, useImportGroupsQuery, useImportOverrideMutation, useImportPreviewMutation, useImportRulesQuery, useSaveImportRulesMutation,
  useSsoInfoQuery, useSsoResolveMutation, useSsoSaveMutation, useSsoTestMutation,
} from "@/lib/api";
import { useSafe } from "@/lib/useSafe";
import EmployeeTable from "./EmployeeTable";
import XlsxImport from "./XlsxImport";
import type { ConnectionInfo, PermissionCheck, ImportPreview, ImportRule, ImportRules, RuleCondition, RuleField, RuleOp } from "@/lib/types";

const fields: RuleField[] = ["group", "location", "department", "jobTitle", "name", "email"];
const ops: RuleOp[] = ["equals", "startsWith", "endsWith", "contains"];

function CopyField({ label, value }: { label?: string; value: string }) {
  const t = useTranslations("admin");
  const [copied, setCopied] = useState(false);
  return (
    <Stack direction="row" spacing={1} sx={{ alignItems: "center", bgcolor: "action.hover", borderRadius: 2, px: 1.5, py: 0.75 }}>
      <Box sx={{ flex: 1, minWidth: 0 }}>
        {label && <Typography variant="caption" color="text.secondary">{label}</Typography>}
        <Typography sx={{ fontFamily: "monospace", fontSize: 13, wordBreak: "break-all" }}>{value || "—"}</Typography>
      </Box>
      <Tooltip title={copied ? t("copied") : t("copy")}>
        <IconButton size="small" onClick={() => { void navigator.clipboard.writeText(value); setCopied(true); setTimeout(() => setCopied(false), 1500); }}>
          <ContentCopyRoundedIcon fontSize="small" />
        </IconButton>
      </Tooltip>
    </Stack>
  );
}

/** Value input with suggestions; for groups, live directory search (debounced). */
function ValuesInput({ field, values, onChange, facets, tenantId, placeholder }: {
  field: RuleField; values: string[]; onChange: (v: string[]) => void; facets: ImportPreview["facets"] | undefined;
  tenantId: string; placeholder: string;
}) {
  const [input, setInput] = useState("");
  const [q, setQ] = useState("");
  useEffect(() => {
    const id = setTimeout(() => setQ(input), 250);
    return () => clearTimeout(id);
  }, [input]);
  const { data: groupData, isFetching } = useImportGroupsQuery({ tenantId, q }, { skip: field !== "group" });
  const options = useMemo(() => {
    const base = field === "group" ? [...(groupData?.groups ?? []), ...(facets?.groups ?? [])]
      : field === "location" ? facets?.locations ?? []
      : field === "department" ? facets?.departments ?? []
      : field === "jobTitle" ? facets?.jobTitles ?? [] : [];
    return Array.from(new Set(base)).filter((o) => !values.includes(o));
  }, [field, groupData, facets, values]);
  return (
    <Autocomplete multiple freeSolo autoSelect size="small" fullWidth options={options} value={values} loading={isFetching}
      inputValue={input} onInputChange={(_, v, reason) => { if (reason !== "reset") setInput(v); else setInput(""); }}
      onChange={(_, v) => onChange((v as string[]).map((x) => x.trim()).filter(Boolean))}
      renderTags={(v, getTagProps) => v.map((x, k) => <Chip size="small" label={x} {...getTagProps({ index: k })} key={x} />)}
      renderInput={(p) => <TextField {...p} placeholder={placeholder}
        slotProps={{ htmlInput: { ...p.inputProps, "data-testid": `values-${field}` } }} />} />
  );
}

function RuleEditor({ rule, facets, onChange, onDelete, tenantId }: {
  rule: ImportRule; facets: ImportPreview["facets"] | undefined; onChange: (r: ImportRule) => void; onDelete: () => void; tenantId: string;
}) {
  const t = useTranslations("sso");
  const setCond = (i: number, c: Partial<RuleCondition>) =>
    onChange({ ...rule, conditions: rule.conditions.map((x, j) => (j === i ? { ...x, ...c } : x)) });
  return (
    <Card variant="outlined" sx={{ p: 1.5 }}>
      <Stack spacing={1.5}>
        <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
          <TextField size="small" label={t("ruleName")} value={rule.name ?? ""} onChange={(e) => onChange({ ...rule, name: e.target.value })} sx={{ flex: 1 }} />
          <IconButton onClick={onDelete} aria-label="delete"><DeleteOutlineRoundedIcon /></IconButton>
        </Stack>
        {rule.conditions.map((c, i) => (
          <Box key={i}>
            {i > 0 && <Chip size="small" label={t("and")} sx={{ mb: 1 }} />}
            <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ alignItems: { sm: "flex-start" } }}>
              <TextField select size="small" value={c.field} onChange={(e) => setCond(i, { field: e.target.value as RuleField, values: [] })} sx={{ minWidth: 140 }}>
                {fields.map((f) => <MenuItem key={f} value={f}>{t(`fields.${f}`)}</MenuItem>)}
              </TextField>
              <FormControlLabel sx={{ mx: 0 }} control={<Checkbox size="small" checked={!!c.negate} onChange={(e) => setCond(i, { negate: e.target.checked })} />} label={t("not")} />
              <TextField select size="small" value={c.op} onChange={(e) => setCond(i, { op: e.target.value as RuleOp })} sx={{ minWidth: 140 }}>
                {ops.map((o) => <MenuItem key={o} value={o}>{t(`ops.${o}`)}</MenuItem>)}
              </TextField>
              <ValuesInput field={c.field} values={c.values} onChange={(v) => setCond(i, { values: v })} facets={facets}
                tenantId={tenantId} placeholder={c.values.length ? t("or") : t("values")} />
              {rule.conditions.length > 1 && (
                <IconButton size="small" onClick={() => onChange({ ...rule, conditions: rule.conditions.filter((_, j) => j !== i) })}><DeleteOutlineRoundedIcon fontSize="small" /></IconButton>
              )}
            </Stack>
          </Box>
        ))}
        <Button size="small" sx={{ alignSelf: "flex-start" }}
          onClick={() => onChange({ ...rule, conditions: [...rule.conditions, { field: "location", op: "equals", values: [] }] })}>
          + {t("addCondition")}
        </Button>
      </Stack>
    </Card>
  );
}

/** Small copy button for permission names etc. */
function CopyButton({ value, testId }: { value: string; testId?: string }) {
  const t = useTranslations("admin");
  const [copied, setCopied] = useState(false);
  return (
    <Tooltip title={copied ? t("copied") : t("copy")}>
      <IconButton size="small" sx={{ p: 0.25, ml: 0.5 }} aria-label={t("copy")} data-testid={`copy-${testId ?? value}`}
        onClick={() => { void navigator.clipboard.writeText(value); setCopied(true); setTimeout(() => setCopied(false), 1500); }}>
        {copied ? <CheckCircleRoundedIcon sx={{ fontSize: 16 }} color="success" /> : <ContentCopyRoundedIcon sx={{ fontSize: 16 }} />}
      </IconButton>
    </Tooltip>
  );
}

function PermissionList({ perms, result }: { perms: PermissionCheck[]; result?: boolean }) {
  const t = useTranslations("sso");
  return (
    <Stack spacing={1} sx={{ mt: 1 }}>
      {perms.map((p) => {
        const failed = result && !p.ok;
        return (
          <Box key={p.permission} data-testid={`perm-${p.permission}`}
            sx={{ p: 1.25, borderRadius: "10px", border: 1, bgcolor: "background.paper",
              borderColor: failed ? (p.required ? "error.main" : "warning.main") : result ? "success.main" : "divider" }}>
            <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
              {result && (p.ok ? <CheckCircleRoundedIcon fontSize="small" color="success" />
                : <CancelRoundedIcon fontSize="small" color={p.required ? "error" : "warning"} />)}
              <Typography sx={{ fontFamily: "monospace", fontWeight: 700, fontSize: 14 }}>{p.permission}</Typography>
              <CopyButton value={p.permission} />
              <Box sx={{ flex: 1 }} />
              <Chip size="small" label={p.required ? t("required") : t("optional")}
                color={p.required ? "primary" : "default"} variant={p.required ? "filled" : "outlined"} />
            </Stack>
            <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5 }}>{t(`perm.${p.purpose}`)}</Typography>
            {failed && p.error && (
              <Typography variant="caption" color={p.required ? "error.main" : "warning.main"} component="div" sx={{ mt: 0.5, wordBreak: "break-word" }}>
                {p.error}
              </Typography>
            )}
          </Box>
        );
      })}
    </Stack>
  );
}

export default function SSOWizard(props: {
  tenantId: string; tenantParam?: string; tenantName: string; onFinished?: () => void; manual?: boolean; isSuper?: boolean;
}) {
  if (props.manual) return <ManualImport tenantParam={props.tenantParam} tenantName={props.tenantName} />;
  return <EntraWithPlanHint {...props} />;
}

/** Entra SSO/Graph sync is not part of free/basic: upgrade hint above the wizard (the API refuses with plan_limit). */
function EntraWithPlanHint(props: { tenantId: string; tenantParam?: string; tenantName: string; onFinished?: () => void; isSuper?: boolean }) {
  const t = useTranslations("admin.plan");
  const { data } = useAdminTenantsQuery();
  const limits = data?.tenants.find((x) => x.id === props.tenantId)?.limits;
  return (
    <Stack spacing={2}>
      {limits && !limits.sso && <Alert severity="warning" data-testid="sso-plan-hint">{t("ssoNotIncluded")}</Alert>}
      <EntraWizard {...props} />
    </Stack>
  );
}

/** Manual mode: no SSO, employees come via XLSX import or self-registration. */
function ManualImport({ tenantParam, tenantName }: { tenantParam?: string; tenantName: string }) {
  const t = useTranslations("xlsxImport");
  return (
    <Stack spacing={2}>
      <Alert severity="info" data-testid="manual-no-sso"><strong>{t("manualTitle")}</strong> – {t("manualText", { tenant: tenantName })}</Alert>
      <XlsxImport tenant={tenantParam} />
    </Stack>
  );
}

function EntraWizard({ tenantId, tenantParam, tenantName, onFinished, isSuper = false }: {
  tenantId: string; tenantParam?: string; tenantName: string; onFinished?: () => void; isSuper?: boolean;
}) {
  const locked = !isSuper; // only platform admins change Entra connection + self-registration (otherwise 403 super_admin_only)
  const t = useTranslations("sso");
  const ta = useTranslations("admin");
  const tc = useTranslations("common");
  const locale = useLocale();
  const [polling, setPolling] = useState<string | null>(null); // lastSyncAt before start; null = no polling
  const [importStarted, setImportStarted] = useState(false);
  const { data: info } = useSsoInfoQuery({ tenant: tenantParam }, { pollingInterval: polling !== null ? 2000 : 0 });
  // Import runs in the background → poll status until a new timestamp appears (max. ~3 min)
  useEffect(() => {
    if (polling === null || !info) return;
    if ((info.tenant.lastSyncAt ?? "") !== polling) setPolling(null);
  }, [info, polling]);
  useEffect(() => {
    if (polling === null) return;
    const id = setTimeout(() => setPolling(null), 180_000);
    return () => clearTimeout(id);
  }, [polling]);
  const { data: saved } = useImportRulesQuery(tenantId);
  const [resolve, resolveState] = useSsoResolveMutation();
  const [saveSso, saveSsoState] = useSsoSaveMutation();
  const [testSso, testState] = useSsoTestMutation();
  const [saveRules] = useSaveImportRulesMutation();
  const [preview, previewState] = useImportPreviewMutation();
  const [override] = useImportOverrideMutation();
  const [sync] = useAdminSyncTenantMutation();
  const safe = useSafe();

  const [step, setStep] = useState(0);
  const [useOwn, setUseOwn] = useState(false);
  const [domain, setDomain] = useState("");
  const [tid, setTid] = useState("");
  const [clientId, setClientId] = useState("");
  const [secret, setSecret] = useState("");
  const [selfSignup, setSelfSignup] = useState(false);
  const [conn, setConn] = useState<ConnectionInfo | null>(null);
  const [resolveErr, setResolveErr] = useState<string | null>(null);
  const [rules, setRules] = useState<ImportRules>({ mode: "all", include: [], exclude: [] });
  const [pv, setPv] = useState<ImportPreview | null>(null);
  const [onlyImported, setOnlyImported] = useState(false);
  const [q, setQ] = useState("");
  const [msg, setMsg] = useState<string | null>(null);

  useEffect(() => {
    if (!info) return;
    setTid(info.tenant.entraTenantId ?? "");
    setDomain((d) => d || info.tenant.emailDomains[0] || "");
    setClientId(info.tenant.graphClientId ?? "");
    setUseOwn(!!info.tenant.graphClientId || !info.globalAppConfigured);
    setSelfSignup(info.tenant.allowSelfSignup);
  }, [info]);
  useEffect(() => {
    if (saved) setRules({ ...saved.rules, include: saved.rules.include ?? [], exclude: saved.rules.exclude ?? [] });
  }, [saved]);

  const runPreview = safe(async (r: ImportRules = rules) => setPv(await preview({ tenantId, rules: r }).unwrap()));
  useEffect(() => {
    if (step !== 2) return;
    const id = setTimeout(() => void runPreview(rules), 600); // rules changed → refresh preview automatically
    return () => clearTimeout(id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [rules]);
  useEffect(() => {
    if (step === 2 || step === 3) void runPreview(rules);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [step]);

  const rows = useMemo(() => (pv?.rows ?? []).filter((r) =>
    (!onlyImported || r.import) && (!q || `${r.displayName} ${r.email} ${r.department} ${r.location}`.toLowerCase().includes(q.toLowerCase()))), [pv, onlyImported, q]);

  if (!info) return <CircularProgress />;

  const doResolve = safe(async () => {
    setResolveErr(null);
    const r = await resolve(domain).unwrap();
    if (r.ok && r.tenantId) setTid(r.tenantId);
    else setResolveErr(r.error ?? "error");
  });
  const doSaveTest = safe(async () => {
    setConn(null);
    if (!locked) await saveSso({ tenantId, entraTenantId: tid, graphClientId: useOwn ? clientId : "", graphClientSecret: useOwn && secret ? secret : undefined, allowSelfSignup: selfSignup }).unwrap();
    if (!locked) setSecret("");
    setConn(await testSso(tenantId).unwrap());
  });
  const newRule = (): ImportRule => ({ conditions: [{ field: "group", op: "equals", values: [] }] });
  const setList = (key: "include" | "exclude", list: ImportRule[]) => setRules({ ...rules, [key]: list });
  const consentUrl = tid && (useOwn ? clientId : info.globalClientId)
    ? `https://login.microsoftonline.com/${tid}/adminconsent?client_id=${encodeURIComponent(useOwn ? clientId : info.globalClientId)}&redirect_uri=${encodeURIComponent(info.redirectUri)}&state=consent`
    : "";

  return (
    <Stack spacing={2}>
      <Box>
        <Typography variant="h6" data-testid="sso-title">{t("title")} – {tenantName}</Typography>
        <Typography variant="body2" color="text.secondary">{t("providerHint")}</Typography>
      </Box>
      <Stepper nonLinear activeStep={step} alternativeLabel>
        {[t("step1"), t("step2"), t("step3"), t("step4"), t("step5")].map((l, i) => (
          <Step key={l}><StepButton onClick={() => setStep(i)}>{l}</StepButton></Step>
        ))}
      </Stepper>

      {step === 0 && (
        <Card><CardContent><Stack spacing={1.5}>
          <Typography>{t("s1intro")}</Typography>
          <RadioGroup value={useOwn ? "own" : "global"} onChange={(e) => { if (!locked) setUseOwn(e.target.value === "own"); }}>
            <FormControlLabel value="global" control={<Radio />} label={t("useGlobal")} disabled={!info.globalAppConfigured} />
            <FormControlLabel value="own" control={<Radio />} label={t("useOwn")} />
          </RadioGroup>
          {!info.globalAppConfigured && <Alert severity="info">{t("globalMissing")}</Alert>}
          {useOwn && <Typography variant="body2">• {t("s1a")}</Typography>}
          <Typography variant="body2">• {t("s1b")}</Typography>
          <CopyField value={info.redirectUri} />
          <Typography variant="body2">• {t("s1c")}</Typography>
          <CopyField value={info.frontChannelLogout} />
          <Typography variant="body2">• {t("s1d")}</Typography>
          <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1 }}>{info.delegated.map((p) => (
            <Stack key={p} direction="row" sx={{ alignItems: "center" }}><Chip label={p} size="small" /><CopyButton value={p} /></Stack>
          ))}</Stack>
          <Typography variant="body2">• {t("s1e")}</Typography>
          <PermissionList perms={info.application} />
          <Typography variant="body2">• {t("s1f")}</Typography>
          <Stack direction="row" spacing={1}>{info.optionalClaims.map((p) => <Chip key={p} label={p} size="small" variant="outlined" />)}</Stack>
          {useOwn && <Typography variant="body2">• {t("s1g")}</Typography>}
          <Button variant="contained" sx={{ alignSelf: "flex-end" }} onClick={() => setStep(1)}>{t("toAppSetup")} →</Button>
        </Stack></CardContent></Card>
      )}

      {step === 1 && (
        <Card><CardContent><Stack spacing={2}>
          {info.tenant.emailDomains.length === 0 ? (
            <Alert severity="warning">{t("noDomains")}</Alert>
          ) : (
            <Stack direction="row" spacing={1}>
              <TextField select size="small" label={t("domain")} value={domain} onChange={(e) => setDomain(e.target.value)} sx={{ flex: 1 }}
                helperText={t("domainHint")}>
                {info.tenant.emailDomains.map((d) => <MenuItem key={d} value={d}>{d}</MenuItem>)}
              </TextField>
              <Button onClick={doResolve} disabled={locked || !domain || resolveState.isLoading}>{t("resolve")}</Button>
            </Stack>
          )}
          {resolveErr && <Alert severity="warning">{resolveErr}</Alert>}
          {locked && <Alert severity="info" data-testid="sso-readonly">{t("readOnlyTenantAdmin")}</Alert>}
          <TextField label={t("tenantId")} value={tid} onChange={(e) => setTid(e.target.value)} disabled={locked} placeholder="00000000-0000-0000-0000-000000000000" />
          {useOwn && (
            <>
              <TextField label={t("clientId")} value={clientId} onChange={(e) => setClientId(e.target.value)} disabled={locked} />
              <Stack direction="row" spacing={1} sx={{ alignItems: "flex-start" }}>
                <TextField label={t("clientSecret")} type="password" value={secret} onChange={(e) => setSecret(e.target.value)} fullWidth disabled={locked}
                  placeholder={info.tenant.hasGraphSecret ? "************" : ""}
                  slotProps={{ inputLabel: { shrink: info.tenant.hasGraphSecret || secret.length > 0 } }}
                  helperText={info.tenant.hasGraphSecret ? t("secretSet") : t("secretMissing")} autoComplete="new-password"
                  color={info.tenant.hasGraphSecret ? "success" : undefined} focused={info.tenant.hasGraphSecret && !secret ? true : undefined} />
              </Stack>
            </>
          )}
          <FormControlLabel disabled={locked} control={<Switch checked={selfSignup} onChange={(e) => setSelfSignup(e.target.checked)} />}
            label={<><Typography>{t("selfSignup")}</Typography><Typography variant="caption" color="text.secondary">{t("selfSignupHint")}</Typography></>} />
          <Stack direction={{ xs: "column", sm: "row" }} spacing={1}>
            {consentUrl && (
              <Stack direction="row" sx={{ alignItems: "center" }}>
                <Tooltip title={t("consentHint")}>
                  <Button variant="outlined" href={consentUrl} target="_blank" rel="noopener" endIcon={<OpenInNewRoundedIcon />}
                    data-testid="consent-open">{t("adminConsent")}</Button>
                </Tooltip>
                <CopyButton value={consentUrl} testId="consent-url" />
              </Stack>
            )}
            <Button variant="contained" onClick={doSaveTest} disabled={!tid || saveSsoState.isLoading || testState.isLoading}>
              {testState.isLoading ? <CircularProgress size={20} /> : locked ? t("testOnly") : t("saveAndTest")}
            </Button>
          </Stack>
          {conn && !conn.tokenOk && (
            <Alert severity="error" data-testid="sso-token-error">
              <strong>{t("tokenFailed")}</strong>
              <div>{conn.errorCode && t.has(`aadsts.${conn.errorCode}`) ? t(`aadsts.${conn.errorCode}`) : conn.error}</div>
            </Alert>
          )}
          {conn && conn.tokenOk && (
            <Alert severity={conn.ok ? (conn.checks.every((c) => c.ok) ? "success" : "warning") : "error"} data-testid="sso-checks">
              <strong>{conn.ok ? t("testOk", { org: conn.organization ?? "" }) : t("missingPerms")}</strong>
              <PermissionList perms={conn.checks} result />
              {conn.checks.some((c) => !c.ok) && (
                <Box sx={{ mt: 1 }}>
                  <Typography variant="body2">{t("howToGrant")}</Typography>
                  {consentUrl && (
                    <Stack direction="row" sx={{ alignItems: "center", mt: 0.5 }}>
                      <Button size="small" href={consentUrl} target="_blank" rel="noopener" endIcon={<OpenInNewRoundedIcon />}>{t("adminConsent")}</Button>
                      <CopyButton value={consentUrl} testId="consent-url-result" />
                    </Stack>
                  )}
                  <Typography variant="caption" component="div" sx={{ mt: 0.5 }}>{t("propagation")}</Typography>
                </Box>
              )}
              {conn.verifiedDomains && conn.verifiedDomains.length > 0 && <div style={{ marginTop: 8 }}>{t("domains")}: {conn.verifiedDomains.join(", ")}</div>}
              {(conn.unverifiedDomains?.length ?? 0) > 0 && (
                <Alert severity="warning" sx={{ mt: 1 }}>{t("unverified", { domains: conn.unverifiedDomains!.join(", ") })}</Alert>
              )}
            </Alert>
          )}
          {conn?.ok && (
            <Button variant="contained" sx={{ alignSelf: "flex-end" }} onClick={() => setStep(2)} data-testid="sso-next">
              {tc("next")} →
            </Button>
          )}
        </Stack></CardContent></Card>
      )}

      {step === 2 && (
        <Card><CardContent><Stack spacing={2}>
          <Box>
            <Typography sx={{ fontWeight: 700 }}>{t("defaultFilters")}</Typography>
            <Typography variant="caption" color="text.secondary">{t("defaultFiltersHint")}</Typography>
            <Stack>
              {(["includeDisabled", "includeUnlicensed", "includeWithoutName"] as const).map((k) => (
                <FormControlLabel key={k} data-testid={`filter-${k}`}
                  control={<Switch checked={!!rules[k]} onChange={(e) => setRules({ ...rules, [k]: e.target.checked })} />}
                  label={<><Typography variant="body2">{t(`filters.${k}`)}</Typography>
                    <Typography variant="caption" color="text.secondary">{t(`filters.${k}Hint`)}</Typography></>} />
              ))}
            </Stack>
          </Box>
          <Divider />
          <RadioGroup value={rules.mode} onChange={(e) => setRules({ ...rules, mode: e.target.value as ImportRules["mode"] })}>
            <FormControlLabel value="all" control={<Radio />} label={t("modeAll")} />
            <FormControlLabel value="rules" control={<Radio />} label={t("modeRules")} />
          </RadioGroup>
          {rules.mode === "rules" && (
            <Box data-testid="rules-include" sx={{ border: 1, borderColor: "rgba(var(--mui-palette-success-mainChannel) / 0.45)", bgcolor: "rgba(var(--mui-palette-success-mainChannel) / 0.04)", borderRadius: 2, p: 1.5, display: "flex", flexDirection: "column", gap: 1.5 }}>
              <Typography sx={{ fontWeight: 700, color: "success.main" }}>{t("include")}</Typography>
              {rules.include.map((r, i) => (
                <Box key={i}>
                  {i > 0 && <Chip size="small" color="primary" label={t("or")} sx={{ mb: 1 }} />}
                  <RuleEditor tenantId={tenantId} rule={r} facets={pv?.facets} onChange={(x) => setList("include", rules.include.map((y, j) => (j === i ? x : y)))}
                    onDelete={() => setList("include", rules.include.filter((_, j) => j !== i))} />
                </Box>
              ))}
              <Button sx={{ alignSelf: "flex-start" }} color="success" onClick={() => setList("include", [...rules.include, newRule()])}>+ {t("addRule")}</Button>
            </Box>
          )}
          <Box data-testid="rules-exclude" sx={{ border: 1, borderColor: "rgba(var(--mui-palette-error-mainChannel) / 0.45)", bgcolor: "rgba(var(--mui-palette-error-mainChannel) / 0.04)", borderRadius: 2, p: 1.5, display: "flex", flexDirection: "column", gap: 1.5 }}>
          <Typography sx={{ fontWeight: 700, color: "error.main" }}>{t("exclude")}</Typography>
          {rules.exclude.map((r, i) => (
            <Box key={i}>
              {i > 0 && <Chip size="small" color="error" label={t("or")} sx={{ mb: 1 }} />}
              <RuleEditor tenantId={tenantId} rule={r} facets={pv?.facets} onChange={(x) => setList("exclude", rules.exclude.map((y, j) => (j === i ? x : y)))}
                onDelete={() => setList("exclude", rules.exclude.filter((_, j) => j !== i))} />
            </Box>
          ))}
          <Button sx={{ alignSelf: "flex-start" }} color="error" onClick={() => setList("exclude", [...rules.exclude, newRule()])}>+ {t("addRule")}</Button>
          </Box>
          <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
            <Button variant="outlined" onClick={() => runPreview(rules)}>{t("preview")}</Button>
            {previewState.isLoading ? <CircularProgress size={20} /> : pv && <Typography variant="body2" data-testid="preview-count">{t("previewCount", { import: pv.import, total: pv.total })}</Typography>}
            <Box sx={{ flex: 1 }} />
            <Button variant="contained" onClick={safe(async () => { await saveRules({ tenantId, rules }).unwrap(); setStep(3); })}>{t("saveRules")} →</Button>
          </Stack>
          <Divider />
          <EmployeeTable rows={pv?.rows ?? []} loading={previewState.isLoading}
            onReadmit={safe(async (oid: string) => { await override({ tenantId, oid, readmit: true }).unwrap(); await runPreview(rules); })} />
        </Stack></CardContent></Card>
      )}

      {step === 3 && (
        <Card><CardContent><Stack spacing={1.5}>
          {pv?.error && <Alert severity="error">{pv.error}</Alert>}
          {pv && <Alert severity="info">{t(`source.${pv.source}`)} · {t("previewCount", { import: pv.import, total: pv.total })}</Alert>}
          <Stack direction={{ xs: "column", sm: "row" }} spacing={1}>
            <TextField size="small" placeholder="🔍" value={q} onChange={(e) => setQ(e.target.value)} sx={{ flex: 1 }} />
            <FormControlLabel control={<Switch checked={onlyImported} onChange={(e) => setOnlyImported(e.target.checked)} />} label={t("filterImported")} />
          </Stack>
          {previewState.isLoading && <CircularProgress />}
          <Box sx={{ maxHeight: 520, overflow: "auto", border: 1, borderColor: "divider", borderRadius: 2 }}>
            {rows.map((r) => (
              <Stack key={r.oid} direction={{ xs: "column", sm: "row" }} spacing={1} data-testid="preview-row"
                sx={{ p: 1.25, borderBottom: 1, borderColor: "divider", opacity: r.import ? 1 : 0.55, alignItems: { sm: "center" } }}>
                <Box sx={{ flex: 1, minWidth: 0 }}>
                  <Typography sx={{ fontWeight: 700 }} noWrap>{r.displayName}</Typography>
                  <Typography variant="caption" color="text.secondary" component="div" noWrap>
                    {[r.jobTitle, r.department, r.location].filter(Boolean).join(" · ")} · {r.email}
                  </Typography>
                  <Stack direction="row" spacing={0.5} sx={{ mt: 0.5, flexWrap: "wrap", rowGap: 0.5 }}>
                    <Chip size="small" color={r.import ? "success" : "default"} label={r.import ? t("imported") : `${t("notImported")}: ${r.reason && t.has(`reasons.${r.reason}`) ? t(`reasons.${r.reason}`) : r.reason?.replace("excluded:", "")}`} />
                    {r.existing && <Chip size="small" variant="outlined" label={t("existing")} />}
                    {r.userOptOut && <Chip size="small" color="warning" label={ta("userOptOut")} />}
                    {(r.groups ?? []).slice(0, 3).map((g) => <Chip key={g} size="small" variant="outlined" label={g} />)}
                  </Stack>
                </Box>
                <FormControlLabel control={<Switch size="small" checked={r.adminOptOut} disabled={!r.import}
                  onChange={(e) => {
                    const v = e.target.checked;
                    void safe(async () => {
                      await override({ tenantId, oid: r.oid, adminOptOut: v }).unwrap();
                      setPv((p) => p && { ...p, rows: p.rows.map((x) => (x.oid === r.oid ? { ...x, adminOptOut: v } : x)) });
                    })();
                  }} />} label={<Typography variant="caption">{ta("adminOptOut")}</Typography>} />
              </Stack>
            ))}
          </Box>
          {pv?.truncated && <Typography variant="caption" color="text.secondary">{t("truncated")}</Typography>}
          <Button variant="contained" sx={{ alignSelf: "flex-end" }} onClick={() => setStep(4)}>{t("step5")} →</Button>
        </Stack></CardContent></Card>
      )}

      {step === 4 && (
        <Card><CardContent><Stack spacing={2}>
          {pv && <Typography>{t("previewCount", { import: pv.import, total: pv.total })}</Typography>}
          <Box>
            <Typography variant="body2" sx={{ fontWeight: 700 }}>{t("loginLink")}</Typography>
            <Typography variant="caption" color="text.secondary">{t("loginLinkHint")}</Typography>
            <CopyField value={info.loginUrl} />
          </Box>
          <Button variant="contained" size="large" onClick={safe(async () => {
            await saveRules({ tenantId, rules }).unwrap();
            setPolling(info.tenant.lastSyncAt ?? "");
            setImportStarted(true);
            await sync(tenantId).unwrap();
            setMsg(null);
          })} data-testid="run-import">{t("runImport")}</Button>
          {msg && <Alert severity="success">{msg}</Alert>}
          {polling !== null ? (
            <Alert severity="info" icon={<CircularProgress size={18} />} data-testid="import-running">{t("importRunning")}</Alert>
          ) : info.tenant.lastSyncAt ? (
            <Alert severity={info.tenant.lastSyncStatus?.startsWith("error") ? "error" : "success"} data-testid="import-status">
              <strong>{t("lastSync")}: {new Date(info.tenant.lastSyncAt).toLocaleString(locale)}</strong>
              <div>{info.tenant.lastSyncStatus}</div>
            </Alert>
          ) : (
            <Typography variant="body2" color="text.secondary">{t("lastSync")}: {ta("never")}</Typography>
          )}
          {importStarted && polling === null && info.tenant.lastSyncStatus && !info.tenant.lastSyncStatus.startsWith("error") && onFinished && (
            <Button variant="contained" sx={{ alignSelf: "flex-end" }} onClick={onFinished} data-testid="sso-finish">
              {tc("next")} →
            </Button>
          )}
        </Stack></CardContent></Card>
      )}
    </Stack>
  );
}
