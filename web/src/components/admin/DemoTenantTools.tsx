"use client";
// Demo tenants on the tenant card: shared AI pool info and the super admin actions "Generate demo data" and
// "Reset AI pool".
import { useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, Button, CircularProgress, Dialog, DialogActions, DialogContent, DialogTitle, Typography } from "@mui/material";
import GroupAddRoundedIcon from "@mui/icons-material/GroupAddRounded";
import RestartAltRoundedIcon from "@mui/icons-material/RestartAltRounded";
import { useGenerateDemoDataMutation, useResetDemoAIMutation } from "@/lib/demoApi";
import { useErrorMessage } from "@/lib/useSafe";
import type { Tenant } from "@/lib/types";

/** "Demo tenant · AI pool 3/25 used" line on the card. */
export function DemoTenantInfo({ tenant }: { tenant: Tenant }) {
  const t = useTranslations("admin");
  if (!tenant.settings.demo) return null;
  const ai = tenant.demoAi;
  return (
    <Typography variant="body2" color="text.secondary" data-testid={`tenant-demo-info-${tenant.slug}`}>
      {t("demoTenant")}{ai ? ` · ${t("demoAiPool", { used: ai.used, limit: ai.limit })}` : ""}
    </Typography>
  );
}

/** Card buttons (super admins, demo tenants only). onDone shows a success message in the tenant list. */
export function DemoTenantActions({ tenant, onDone }: { tenant: Tenant; onDone: (msg: string) => void }) {
  const t = useTranslations("admin");
  const tc = useTranslations("common");
  const errMsg = useErrorMessage();
  const [generate, genState] = useGenerateDemoDataMutation();
  const [resetAI, resetState] = useResetDemoAIMutation();
  const [confirm, setConfirm] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  if (!tenant.settings.demo) return null;

  const run = async () => {
    setErr(null);
    try {
      const res = await generate(tenant.id).unwrap();
      setConfirm(false);
      onDone(t("demoDataDone", { count: res.people }));
    } catch (e) {
      setErr(errMsg(e));
    }
  };

  return (
    <>
      <Button variant="outlined" startIcon={<GroupAddRoundedIcon />} onClick={() => setConfirm(true)} data-testid={`demo-data-${tenant.slug}`}>
        {t("demoData")}
      </Button>
      <Button variant="outlined" startIcon={<RestartAltRoundedIcon />} disabled={resetState.isLoading} data-testid={`demo-ai-reset-${tenant.slug}`}
        onClick={async () => {
          try { await resetAI(tenant.id).unwrap(); onDone(t("demoAiResetDone")); } catch (e) { setErr(errMsg(e)); }
        }}>
        {t("demoAiReset")}
      </Button>
      {err && !confirm && <Alert severity="error" sx={{ gridColumn: "1 / -1" }} onClose={() => setErr(null)}>{err}</Alert>}
      <Dialog open={confirm} onClose={() => !genState.isLoading && setConfirm(false)}>
        <DialogTitle>{t("demoDataTitle")}</DialogTitle>
        <DialogContent>
          <Typography>{t(tenant.edition === "family" ? "demoDataConfirmFamily" : "demoDataConfirm")}</Typography>
          {genState.isLoading && <Typography variant="body2" color="text.secondary" sx={{ mt: 2 }}>{t("demoDataRunning")}</Typography>}
          {err && <Alert severity="error" sx={{ mt: 2 }}>{err}</Alert>}
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setConfirm(false)} disabled={genState.isLoading}>{tc("cancel")}</Button>
          <Button variant="contained" onClick={run} disabled={genState.isLoading} data-testid="demo-data-confirm"
            startIcon={genState.isLoading ? <CircularProgress size={16} color="inherit" /> : undefined}>
            {t("demoDataStart")}
          </Button>
        </DialogActions>
      </Dialog>
    </>
  );
}
