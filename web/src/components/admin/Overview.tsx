"use client";
import { useTranslations } from "next-intl";
import { Box, ButtonBase, Card, CardContent, Chip, Stack, Typography } from "@mui/material";
import OutlinedFlagRoundedIcon from "@mui/icons-material/OutlinedFlagRounded";
import { useAdminOverviewQuery, useAdminTenantsQuery, useMeQuery } from "@/lib/api";
import { isAdminRole } from "@/lib/types";

/** Admin tab a tile/chip of the overview leads to. */
export type OverviewTarget = "users" | "questions" | "moderation" | "reports";

/** onOpen: switch to the tenant and open the given admin tab (platform console: enter the tenant there);
 *  without it the tiles are plain links to /admin/<tab>. canUsers: false for moderators (no users tab).
 *  onlyTenantId: inside a tenant host (subdomain mode) only that tenant's card. */
export default function Overview({ onOpen, onlyTenantId, canUsers = true }: { onOpen?: (tenantId: string, tab: OverviewTarget) => void; onlyTenantId?: string; canUsers?: boolean } = {}) {
  const t = useTranslations("admin");
  const tr = useTranslations("reports");
  const { data } = useAdminOverviewQuery();
  const { data: me } = useMeQuery();
  // Moderators may read the overview but not the tenant list → own tenant's name from /me
  const { data: tenants } = useAdminTenantsQuery(undefined, { skip: !me || !isAdminRole(me.user.role) });
  const link = (tenantId: string, tab: OverviewTarget) => onOpen
    ? { onClick: () => onOpen(tenantId, tab) } : { component: "a", href: `/admin/${tab}` };
  const name = (id: string) => tenants?.tenants.find((x) => x.id === id)?.name ?? (id === me?.tenant.id ? me.tenant.name : id);
  return (
    <Box sx={{ display: "grid", gap: 2 }}>
      {data?.tenants.filter((c) => !onlyTenantId || c.tenantId === onlyTenantId).map((c) => (
        <Card key={c.tenantId}>
          <CardContent>
            <Stack direction="row" spacing={1} useFlexGap sx={{ mb: 1, alignItems: "center", flexWrap: "wrap", rowGap: 0.5 }}>
              <Typography variant="h6" sx={{ mr: "auto", minWidth: 0, overflowWrap: "anywhere" }}>{name(c.tenantId)}</Typography>
              {!!c.openReports && c.openReports > 0 && (
                <Chip size="small" color="error" icon={<OutlinedFlagRoundedIcon />} clickable data-testid="overview-open-reports"
                  label={tr("openBadge", { count: c.openReports })}
                  {...link(c.tenantId, "reports")} />
              )}
            </Stack>
            <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr 1fr", sm: "repeat(5, 1fr)" }, gap: 1.5 }}>
              {([
                ["users", t("usersCount"), c.users, "users"], ["activeUsers", t("activeUsers"), c.activeUsers, "users"],
                ["questions", t("questionsCount"), c.questions, "questions"], ["activeQuestions", t("activeQuestions"), c.activeQuestions, "questions"],
                ["pendingReview", t("pendingReview"), c.pendingReview, "moderation"],
              ] as const).map(([key, l, v, target]) => {
                const tile = { p: 1.5, borderRadius: 1, bgcolor: "action.hover", textAlign: "center", display: "block", width: "100%" };
                const body = (<>
                  <Typography variant="h5" color={key === "pendingReview" && v > 0 ? "warning.main" : undefined}>{v}</Typography>
                  <Typography variant="caption" color="text.secondary">{l}</Typography>
                </>);
                return target === "users" && !canUsers
                  ? <Box key={key} sx={tile}>{body}</Box>
                  : <ButtonBase key={key} {...link(c.tenantId, target)} data-testid={`overview-tile-${key}`}
                      sx={{ ...tile, "&:hover": { bgcolor: "action.selected" } }}>{body}</ButtonBase>;
              })}
            </Box>
          </CardContent>
        </Card>
      ))}
    </Box>
  );
}
