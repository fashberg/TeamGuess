"use client";
// Goodbye page after the self-service account deletion (DeleteAccount.tsx): the account is soft-deleted, purged
// after 30 days and restored by signing in / registering again with the same address. No session needed.
import Link from "next/link";
import { useTranslations } from "next-intl";
import { Box, Button, Card, CardContent, Stack, Typography } from "@mui/material";
import WavingHandRoundedIcon from "@mui/icons-material/WavingHandRounded";
import { gradientText } from "@/theme";

export default function GoodbyePage() {
  const t = useTranslations("accountDeletion.goodbye");
  return (
    <Box sx={{ minHeight: "100dvh", display: "grid", placeItems: "center", p: 2, bgcolor: "background.default" }} data-testid="goodbye">
      <Card sx={{ width: "100%", maxWidth: 440 }}>
        <CardContent>
          <Stack spacing={2} sx={{ alignItems: "center", textAlign: "center", py: 2 }}>
            <WavingHandRoundedIcon color="primary" sx={{ fontSize: 56 }} />
            <Typography variant="h5" sx={{ ...gradientText }}>{t("title")}</Typography>
            <Typography color="text.secondary">{t("text")}</Typography>
            <Typography color="text.secondary">{t("thanks")}</Typography>
            <Button variant="contained" component={Link} href="/login">{t("toLogin")}</Button>
          </Stack>
        </CardContent>
      </Card>
    </Box>
  );
}
