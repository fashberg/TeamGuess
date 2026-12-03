"use client";
// Demo tenants: one big "Enter demo" button instead of SSO/email – creates an anonymous guest and signs them in.
import { useState } from "react";
import { useRouter } from "next/navigation";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Button, Stack, Typography } from "@mui/material";
import RocketLaunchIcon from "@mui/icons-material/RocketLaunch";
import { api, errorCode } from "@/lib/api";
import { useDemoEnterMutation } from "@/lib/demoApi";
import { useAppDispatch } from "@/lib/hooks";

export default function DemoEnterButton({ tenant, family }: { tenant: string; family?: boolean }) {
  const t = useTranslations("login");
  const locale = useLocale();
  const router = useRouter();
  const dispatch = useAppDispatch();
  const [enter, { isLoading }] = useDemoEnterMutation();
  const [err, setErr] = useState<string | null>(null);

  const go = async () => {
    setErr(null);
    try {
      await enter({ tenant, lang: locale.startsWith("de") ? "de" : "en" }).unwrap();
      dispatch(api.util.resetApiState());
      router.replace("/");
    } catch (e) {
      setErr(errorCode(e) ?? "login_failed");
    }
  };

  return (
    <Stack spacing={1.5} sx={{ width: "100%" }}>
      <Button variant="contained" size="large" fullWidth startIcon={<RocketLaunchIcon />} onClick={go} disabled={isLoading}
        data-testid="demo-enter" sx={{ py: 1.5, fontSize: "1.05rem" }}>
        {t("demoEnter")}
      </Button>
      <Typography variant="body2" color="text.secondary" sx={{ textAlign: "center" }}>{t(family ? "familyDemoHint" : "demoHint")}</Typography>
      {err && <Alert severity="error">{t.has(`errors.${err}`) ? t(`errors.${err}`) : err}</Alert>}
    </Stack>
  );
}
