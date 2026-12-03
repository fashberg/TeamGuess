"use client";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { Button, Card, CardContent, Stack, Typography } from "@mui/material";
import MarkEmailUnreadRoundedIcon from "@mui/icons-material/MarkEmailUnreadRounded";
import GroupsRoundedIcon from "@mui/icons-material/GroupsRounded";
import type { Me } from "@/lib/types";

export { isEmployee } from "@/lib/types";

/** Notice for employees without release: closed mode (playing only after an invitation) or – when the plan's
 *  player limit is reached – "team is full, ask your admin". */
export default function NotReleasedNotice({ me }: { me: Me }) {
  const t = useTranslations("notReleased");
  const full = !!me.teamFull;
  const Icon = full ? GroupsRoundedIcon : MarkEmailUnreadRoundedIcon;
  return (
    <Card data-testid={full ? "team-full" : "not-released"}>
      <CardContent sx={{ textAlign: "center", py: 4 }}>
        <Icon sx={{ fontSize: 56, color: "text.secondary" }} />
        <Typography variant="h6" sx={{ mt: 1 }}>{t(full ? "teamFullTitle" : "title")}</Typography>
        <Typography color="text.secondary" sx={{ mt: 1 }}>{t(full ? "teamFullText" : "text", { tenant: me.tenant.name })}</Typography>
        <Stack direction="row" spacing={1} sx={{ justifyContent: "center", mt: 2 }}>
          <Button component={Link} href="/leaderboard" variant="outlined">{t("toLeaderboard")}</Button>
        </Stack>
      </CardContent>
    </Card>
  );
}
