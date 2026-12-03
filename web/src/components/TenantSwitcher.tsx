"use client";
import { useState } from "react";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { Button, Card, CardActionArea, ListItemText, Menu, MenuItem, Stack, Typography } from "@mui/material";
import ApartmentRoundedIcon from "@mui/icons-material/ApartmentRounded";
import UnfoldMoreRoundedIcon from "@mui/icons-material/UnfoldMoreRounded";
import CheckRoundedIcon from "@mui/icons-material/CheckRounded";
import { api, useMyAccountsQuery, useSwitchAccountMutation } from "@/lib/api";
import { useAppDispatch } from "@/lib/hooks";
import { useSafe } from "@/lib/useSafe";
import type { Me } from "@/lib/types";

/** Shows clearly which tenant is being played in and allows switching (if there are multiple accounts). */
export default function TenantSwitcher({ me }: { me: Me }) {
  const t = useTranslations("tenantSwitch");
  const router = useRouter();
  const dispatch = useAppDispatch();
  const safe = useSafe();
  const { data } = useMyAccountsQuery();
  const [doSwitch, state] = useSwitchAccountMutation();
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  const accounts = data?.accounts ?? [];
  const canSwitch = accounts.length > 1;

  const pick = safe(async (tenantId: string) => {
    setAnchor(null);
    if (tenantId === me.tenant.id) return;
    const r = await doSwitch(tenantId).unwrap();
    // Subdomain mode: each tenant has its own host + session → sign in there (no session switch)
    if (r.url) { window.location.href = r.url; return; }
    if (r.redirect) { window.location.href = r.redirect; return; } // sign in to the target tenant
    dispatch(api.util.resetApiState());
    router.replace("/");
  });

  // Only useful if the person has accounts in multiple tenants (single-tenant → never)
  if (!canSwitch) return null;

  return (
    <>
      <Card data-testid="tenant-switcher">
        <CardActionArea disabled={!canSwitch || state.isLoading} onClick={(e) => setAnchor(e.currentTarget)} sx={{ px: 2, py: 1.25 }}>
          <Stack direction="row" spacing={1.5} sx={{ alignItems: "center" }}>
            <ApartmentRoundedIcon color="primary" />
            <Stack sx={{ flex: 1, minWidth: 0 }}>
              <Typography variant="caption" color="text.secondary">{t("playingIn")}</Typography>
              <Typography sx={{ fontWeight: 800 }} noWrap data-testid="current-tenant">{me.tenant.name}</Typography>
            </Stack>
            {canSwitch && <Button size="small" endIcon={<UnfoldMoreRoundedIcon />} component="span">{t("switch")}</Button>}
          </Stack>
        </CardActionArea>
      </Card>
      <Menu anchorEl={anchor} open={!!anchor} onClose={() => setAnchor(null)}>
        {accounts.map((a) => (
          <MenuItem key={a.tenantId} onClick={() => pick(a.tenantId)} selected={a.current} data-testid={`tenant-option-${a.tenantSlug}`}>
            <ListItemText primary={a.tenantName} secondary={t(`roles.${a.role}`)} />
            {a.current && <CheckRoundedIcon fontSize="small" sx={{ ml: 2 }} color="primary" />}
          </MenuItem>
        ))}
      </Menu>
    </>
  );
}
