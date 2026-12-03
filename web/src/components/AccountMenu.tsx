"use client";
// Account menu entries shared by the list on /profile (incl. "My questions") and the avatar menu in the app bar
// (starts with "Profile"; "My questions" has its own bottom nav entry). Logout and the install dialog live here.
import { useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { Avatar, Divider, IconButton, List, ListItemButton, ListItemIcon, ListItemText, Menu, MenuItem, Tooltip } from "@mui/material";
import PersonRoundedIcon from "@mui/icons-material/PersonRounded";
import QuizRoundedIcon from "@mui/icons-material/QuizRounded";
import SettingsRoundedIcon from "@mui/icons-material/SettingsRounded";
import AdminPanelSettingsRoundedIcon from "@mui/icons-material/AdminPanelSettingsRounded";
import HelpOutlineRoundedIcon from "@mui/icons-material/HelpOutlineRounded";
import PrivacyTipRoundedIcon from "@mui/icons-material/PrivacyTipRounded";
import InfoOutlinedIcon from "@mui/icons-material/InfoOutlined";
import InstallMobileRoundedIcon from "@mui/icons-material/InstallMobileRounded";
import LogoutRoundedIcon from "@mui/icons-material/LogoutRounded";
import OpenInNewRoundedIcon from "@mui/icons-material/OpenInNewRounded";
import { api, useLogoutMutation, useMeQuery } from "@/lib/api";
import { mediaUrl, useAppDispatch } from "@/lib/hooks";
import { hasAdminAccess } from "@/lib/types";
import { useAdminModeSwitch } from "@/lib/useAdminMode";
import { isStandalone } from "@/lib/pwaInstall";
import InstallAppDialog from "@/components/InstallAppDialog";
import { IMPERSONATION_COLOR } from "@/components/Impersonation";
import { useEndImpersonationMutation } from "@/lib/impersonationApi";
import { useHost } from "@/lib/host";

type Item = { key: string; icon: React.ReactNode; primary: string; secondary?: string; href?: string; onClick?: () => void; divider?: boolean };

/** Entries in display order; `withMyQuestions` (profile page) / `withProfile` (avatar menu). */
function useAccountItems(opts: { withMyQuestions?: boolean; withProfile?: boolean }) {
  const t = useTranslations("profile");
  const tn = useTranslations("nav");
  const ta = useTranslations("about");
  const th = useTranslations("help");
  const ti = useTranslations("install");
  const tp = useTranslations("privacyPage");
  const router = useRouter();
  const dispatch = useAppDispatch();
  const { data: me } = useMeQuery();
  const [logout] = useLogoutMutation();
  const [endImpersonation] = useEndImpersonationMutation();
  const timp = useTranslations("impersonation");
  // "Install as app": hidden when already running as an installed app (checked after mount – no hydration mismatch)
  const [canInstall, setCanInstall] = useState(false);
  const adminMode = useAdminModeSwitch();
  const { host } = useHost();
  const [installOpen, setInstallOpen] = useState(false);
  useEffect(() => { setCanInstall(!isStandalone()); }, []);
  const dialog = <InstallAppDialog open={installOpen} onClose={() => setInstallOpen(false)} />;
  if (!me) return { items: [] as Item[], dialog };
  const doLogout = async () => {
    await logout().unwrap().catch(() => undefined);
    dispatch(api.util.resetApiState());
    router.replace("/login");
  };
  const stopImpersonation = async () => {
    const r = await endImpersonation().unwrap().catch(() => undefined);
    window.location.href = r?.url ?? "/";
  };
  const adminHost = host.mode === "admin";
  const visitor = !!me.visitor; // platform admin visiting a tenant: no profile/settings there
  const platform = adminHost || visitor;
  const items: Item[] = [
    // super admin acting as this person: who is shown, click ends the impersonation
    ...(me.impersonation ? [{ key: "impersonation", divider: true, onClick: stopImpersonation,
      icon: <Avatar src={mediaUrl(me.user.photo)} sx={{ width: 28, height: 28, outline: `2px solid ${IMPERSONATION_COLOR}` }}>{me.user.displayName[0]}</Avatar>,
      primary: timp("actingAs", { name: me.user.displayName }), secondary: timp("endShort", { admin: me.impersonation.name }) }] : []),
    ...(opts.withProfile && !visitor ? [{ key: "profile", icon: <PersonRoundedIcon />, primary: tn("profile"), href: "/profile", divider: true }] : []),
    ...(opts.withMyQuestions && !platform ? [{ key: "my-questions", icon: <QuizRoundedIcon />, primary: tn("myQuestions"), secondary: `${t("credits")}: ${me.stats.credits}`, href: "/my-questions" }] : []),
    ...(!visitor ? [{ key: "settings", icon: <SettingsRoundedIcon />, primary: tn("settings"), href: "/settings" }] : []),
    ...(hasAdminAccess(me.user.role) ? [{ key: "admin", icon: <AdminPanelSettingsRoundedIcon />, primary: tn("admin"), href: "/admin" }] : []),
    // staff: admin mode on/off (off = playing like everybody else)
    // super admins inside a tenant (subdomain mode): back to the platform console on admin.<base>
    ...(me.adminConsoleUrl && !adminHost && !me.impersonation ? [{ key: "console", icon: <OpenInNewRoundedIcon />, primary: tn("platformConsole"), href: me.adminConsoleUrl }] : []),
    ...(me.adminMode?.available && !platform ? [{ key: "admin-mode", icon: <AdminPanelSettingsRoundedIcon color={me.adminMode.on ? "primary" : "disabled"} />,
      primary: me.adminMode.on ? tn("adminModeOn") : tn("adminModeOff"), secondary: me.adminMode.on ? tn("adminModeOnHint") : tn("adminModeOffHint"),
      onClick: () => { void adminMode.toggle(!me.adminMode!.on).then(() => { if (me.adminMode!.on && window.location.pathname.startsWith("/admin")) router.replace("/"); }); } }] : []),
    { key: "help", icon: <HelpOutlineRoundedIcon />, primary: th("tileTitle"), href: "/help" },
    { key: "privacy", icon: <PrivacyTipRoundedIcon />, primary: tp("title"), href: "/privacy" },
    { key: "about", icon: <InfoOutlinedIcon />, primary: ta("tileTitle"), href: "/about" },
    ...(canInstall ? [{ key: "install", icon: <InstallMobileRoundedIcon />, primary: ti("menu"), secondary: ti("menuHint"), onClick: () => setInstallOpen(true) }] : []),
    { key: "logout", icon: <LogoutRoundedIcon />, primary: tn("logout"), secondary: me.tenant.name, onClick: doLogout },
  ];
  return { items, dialog };
}

/** List on /profile (as before, incl. "My questions"). */
export function AccountMenuList() {
  const { items, dialog } = useAccountItems({ withMyQuestions: true });
  return (
    <>
      <List disablePadding>
        {items.map((x) => (
          <ListItemButton key={x.key} data-testid={`profile-${x.key}`} {...(x.href ? { component: Link, href: x.href } : { onClick: x.onClick })}>
            <ListItemIcon>{x.icon}</ListItemIcon>
            <ListItemText primary={x.primary} secondary={x.secondary} />
          </ListItemButton>
        ))}
      </List>
      {dialog}
    </>
  );
}

/** Avatar in the app bar: opens the account menu (Profile first). */
export function AccountMenuButton() {
  const tn = useTranslations("nav");
  const timp = useTranslations("impersonation");
  const { data: me } = useMeQuery();
  const { items, dialog } = useAccountItems({ withProfile: true });
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  if (!me) return null;
  const close = () => setAnchor(null);
  return (
    <>
      <Tooltip title={me.impersonation ? timp("actingAs", { name: me.user.displayName }) : ""}>
        <IconButton onClick={(e) => setAnchor(e.currentTarget)} sx={{ p: 0.5 }} aria-label={tn("profile")} aria-haspopup="menu"
          aria-expanded={!!anchor} data-testid="account-menu-button">
          {/* impersonating: the person acted as, ringed in the frame's green */}
          <Avatar src={mediaUrl(me.user.photo)} sx={{ width: 34, height: 34,
            ...(me.impersonation ? { outline: `2px solid ${IMPERSONATION_COLOR}`, outlineOffset: 1 } : {}) }}>{me.user.displayName[0]}</Avatar>
        </IconButton>
      </Tooltip>
      <Menu anchorEl={anchor} open={!!anchor} onClose={close} anchorOrigin={{ vertical: "bottom", horizontal: "right" }}
        transformOrigin={{ vertical: "top", horizontal: "right" }} slotProps={{ paper: { sx: { minWidth: 240 } } }} data-testid="account-menu">
        {items.flatMap((x) => [
          <MenuItem key={x.key} data-testid={`account-menu-${x.key}`} onClick={() => { close(); x.onClick?.(); }}
            {...(x.href ? { component: Link, href: x.href } : {})}>
            <ListItemIcon>{x.icon}</ListItemIcon>
            <ListItemText primary={x.primary} secondary={x.secondary} />
          </MenuItem>,
          ...(x.divider ? [<Divider key={`${x.key}-d`} />] : []),
        ])}
      </Menu>
      {dialog}
    </>
  );
}
