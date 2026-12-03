"use client";
// Profile section "You have successfully invited the following people" (anchor #invited).
import { useEffect } from "react";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import { Card, CardContent, List, ListItemAvatar, ListItemButton, ListItemText, Stack, Typography } from "@mui/material";
import GroupAddRoundedIcon from "@mui/icons-material/GroupAddRounded";
import { useMyReferralsQuery } from "@/lib/api";
import PersonAvatar from "@/components/PersonAvatar";

export default function InvitedList() {
  const t = useTranslations("invite");
  const locale = useLocale();
  const { data } = useMyReferralsQuery();
  const rows = data?.referrals ?? [];
  const total = rows.reduce((n, r) => n + r.points, 0);

  useEffect(() => {
    if (data && window.location.hash === "#invited") document.getElementById("invited")?.scrollIntoView({ behavior: "smooth" });
  }, [data]);

  return (
    <Card id="invited" sx={{ scrollMarginTop: 72 }} data-testid="invited">
      <CardContent>
        <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1 }}>
          <GroupAddRoundedIcon color="primary" />
          <Typography variant="h6" sx={{ flex: 1 }}>{t("invitedTitle")}</Typography>
          {total > 0 && <Typography sx={{ fontWeight: 700 }}>+{total.toLocaleString(locale)}</Typography>}
        </Stack>
        {rows.length === 0 ? (
          <Typography color="text.secondary">
            {t("invitedNone")} <Link href="/#invite" style={{ color: "inherit" }} data-testid="invited-how">{t("invitedHow")}</Link>
          </Typography>
        ) : (
          <>
            <Typography color="text.secondary" sx={{ mb: 1 }}>{t("invitedText")}</Typography>
            <List dense disablePadding>
              {rows.map((r) => (
                <ListItemButton key={r.userId} component={Link} href={`/people/${r.userId}`} sx={{ borderRadius: 2 }} data-testid="invited-row">
                  <ListItemAvatar><PersonAvatar name={r.name} photo={r.photo} size={36} /></ListItemAvatar>
                  <ListItemText primary={r.name}
                    secondary={[r.department, new Date(r.createdAt).toLocaleDateString(locale)].filter(Boolean).join(" · ")} />
                  <Typography variant="body2" sx={{ fontWeight: 700 }}>+{r.points}</Typography>
                </ListItemButton>
              ))}
            </List>
          </>
        )}
      </CardContent>
    </Card>
  );
}
