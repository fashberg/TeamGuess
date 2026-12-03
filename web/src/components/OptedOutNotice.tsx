"use client";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { Button, Card, CardContent, Typography } from "@mui/material";
import VisibilityOffRoundedIcon from "@mui/icons-material/VisibilityOffRounded";
import type { Me } from "@/lib/types";

export const isOptedOut = (me?: Me) => !!me && (me.user.userOptOut || me.user.adminOptOut);

/** Notice for opted-out accounts: not visible → don't take part in the game either. */
export default function OptedOutNotice({ me }: { me: Me }) {
  const t = useTranslations("optOut");
  return (
    <Card data-testid="opted-out">
      <CardContent sx={{ textAlign: "center", py: 4 }}>
        <VisibilityOffRoundedIcon sx={{ fontSize: 56, color: "text.secondary" }} />
        <Typography variant="h6" sx={{ mt: 1 }}>{t("title")}</Typography>
        <Typography color="text.secondary" sx={{ mt: 1 }}>
          {me.user.adminOptOut ? t("byAdmin") : t("byUser")}
        </Typography>
        {me.user.userOptOut && !me.user.adminOptOut && (
          <Button component={Link} href="/settings" variant="contained" sx={{ mt: 2 }}>{t("toSettings")}</Button>
        )}
      </CardContent>
    </Card>
  );
}
