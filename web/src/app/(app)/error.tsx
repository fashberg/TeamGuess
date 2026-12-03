"use client";
// Error boundary of the app pages: a render crash shows a retry instead of a blank page and is reported to the
// server log (lib/errorReport).
import { useEffect } from "react";
import { useTranslations } from "next-intl";
import { Alert, Button, Stack } from "@mui/material";
import { reportClientError } from "@/lib/errorReport";

export default function AppError({ error, reset }: { error: Error & { digest?: string }; reset: () => void }) {
  const t = useTranslations("common");
  useEffect(() => {
    reportClientError("render", error.message || "render error", { stack: [error.digest && `digest ${error.digest}`, error.stack].filter(Boolean).join("\n") });
  }, [error]);
  return (
    <Stack spacing={2} sx={{ alignItems: "flex-start", py: 4 }} data-testid="app-error">
      <Alert severity="error" sx={{ alignSelf: "stretch" }}>{t("error")} {t("errorReported")}</Alert>
      <Button variant="contained" onClick={reset}>{t("retry")}</Button>
    </Stack>
  );
}
