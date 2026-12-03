"use client";
// Tenant host (<slug>.<base>) whose slug matches no team: friendly notice with a link to the product page.
import { useTranslations } from "next-intl";
import { Box, Button, Card, CardContent, Stack, Typography } from "@mui/material";
import SearchOffRoundedIcon from "@mui/icons-material/SearchOffRounded";
import { gradientText } from "@/theme";
import { currentBaseDomain, siblingOrigin, SINGLE_HOST } from "@/lib/host";

export default function UnknownTenant({ baseDomain }: { baseDomain: string }) {
  const t = useTranslations("unknownTenant");
  const base = baseDomain || currentBaseDomain(SINGLE_HOST).split(".").slice(1).join(".");
  const slug = typeof window === "undefined" ? "" : window.location.hostname.split(".")[0];
  return (
    <Box sx={{ minHeight: "100dvh", display: "grid", placeItems: "center", p: 2, bgcolor: "background.default" }} data-testid="unknown-tenant">
      <Card sx={{ width: "100%", maxWidth: 440 }}>
        <CardContent>
          <Stack spacing={2} sx={{ alignItems: "center", textAlign: "center", py: 2 }}>
            <SearchOffRoundedIcon color="primary" sx={{ fontSize: 56 }} />
            <Typography variant="h5" sx={{ ...gradientText }}>{t("title")}</Typography>
            <Typography color="text.secondary">{t("text", { team: slug })}</Typography>
            {base && <Button variant="contained" size="large" href={siblingOrigin(base)}>{t("toLanding")}</Button>}
          </Stack>
        </CardContent>
      </Card>
    </Box>
  );
}
