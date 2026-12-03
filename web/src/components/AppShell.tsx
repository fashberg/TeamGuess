"use client";
import EditionMessages from "./EditionMessages";
import { useEffect } from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { useLocale, useTranslations } from "next-intl";
import {
  Alert, AppBar, Badge, BottomNavigation, BottomNavigationAction, Box, Button, Chip, CircularProgress,
  IconButton, LinearProgress, Paper, Snackbar, Stack, SvgIcon, Toolbar, Tooltip, Typography,
} from "@mui/material";
import { useColorScheme } from "@mui/material/styles";
import EmojiEventsRoundedIcon from "@mui/icons-material/EmojiEventsRounded";
import HomeRoundedIcon from "@mui/icons-material/HomeRounded";
import SportsEsportsRoundedIcon from "@mui/icons-material/SportsEsportsRounded";
import ChatRoundedIcon from "@mui/icons-material/ChatRounded";
import PersonRoundedIcon from "@mui/icons-material/PersonRounded";
import AdminPanelSettingsRoundedIcon from "@mui/icons-material/AdminPanelSettingsRounded";
import BoltRoundedIcon from "@mui/icons-material/BoltRounded";
import FamilyRestroomRoundedIcon from "@mui/icons-material/FamilyRestroomRounded";
import ApartmentRoundedIcon from "@mui/icons-material/ApartmentRounded";
import InsightsRoundedIcon from "@mui/icons-material/InsightsRounded";
import { api, DEMO_REFUSED_EVENT, errorCode, setDemoUploadMax, useLogoutMutation, useMeQuery } from "@/lib/api";
import { useAdminModeSwitch, useAdminTodosQuery } from "@/lib/useAdminMode";
import { setLocaleCookie, useAppDispatch, useAppSelector } from "@/lib/hooks";
import { dropToast, pushToast } from "@/lib/store";
import { useRealtime } from "@/lib/realtime";
import { useSkin } from "@/app/providers";
import { audio } from "@/lib/audio";
import { useFamilyTodayQuery } from "@/lib/familyApi";
import AudioToggle from "./AudioToggle";
import PersonSearchDialog from "./PersonSearchDialog";
import { AccountMenuButton } from "./AccountMenu";
import { EndImpersonationButton, ImpersonationFrame } from "./Impersonation";
import AnimatedPoints from "./AnimatedPoints";
import { trackRoute } from "@/lib/playSession";
import { useVersionCheck } from "@/lib/useVersionCheck";
import { useTenantManifest } from "@/lib/pwaInstall";
import { usePushSync } from "@/lib/push";
import { hasAdminAccess } from "@/lib/types";
import { takeOAuthReturn } from "@/lib/oauthReturn";
import { useHost } from "@/lib/host";
import { PasskeyOffer } from "./PasskeySettings";
import DuelInviteToast from "./duel/DuelInviteToast";
import DuelQueueBanner from "./duel/DuelQueueBanner";
import { isOptedOut } from "./OptedOutNotice";
import { isEmployee } from "@/lib/types";

const nav = [
  { href: "/", key: "home", icon: <HomeRoundedIcon /> },
  // game hub (/game): play, 1:1 duel, leaderboard, own questions, moderation – active on all of those pages
  { href: "/game", key: "game", icon: <SportsEsportsRoundedIcon />, also: ["/play", "/duel", "/leaderboard", "/my-questions", "/create"] },
  { href: "/profile", key: "profile", icon: <PersonRoundedIcon /> },
] as const;
// Family tenants: Start | Spiel | Familie | Chat | Profil; company tenants: Start | Spiel | Rangliste | Firma | Profil
// (the chat of company tenants lives on the 1:1 duel result screen only; there the leaderboard has its own item)
const familyNav = [nav[0], nav[1], { href: "/family", key: "family", icon: <FamilyRestroomRoundedIcon /> },
  { href: "/chat", key: "chat", icon: <ChatRoundedIcon /> }, nav[2]] as const;
const companyNav = [nav[0], { ...nav[1], also: nav[1].also.filter((a) => a !== "/leaderboard") },
  { href: "/leaderboard", key: "leaderboard", icon: <EmojiEventsRoundedIcon /> },
  { href: "/people", key: "company", icon: <ApartmentRoundedIcon /> }, nav[2]] as const;
// Admin host (subdomain mode) = platform console: no game, just the platform tabs, the cross-tenant statistics and the profile
const adminHostNav = [
  { href: "/admin", key: "admin", icon: <AdminPanelSettingsRoundedIcon /> },
  { href: "/admin/overview", key: "statistics", icon: <InsightsRoundedIcon /> },
  nav[2],
] as const;
type NavItem = { href: string; key: string; icon: React.ReactNode; also?: readonly string[] };

/** Game/player pages: not available on the platform console nor for visiting platform admins (→ /admin). */
const GAME_ROUTES = ["/game", "/chat", "/play", "/duel", "/create", "/my-questions", "/people", "/family", "/leaderboard", "/learn"];
/** Visiting platform admins (no account in the tenant) only reach the admin area and static pages. */
const VISITOR_ROUTES = ["/admin", "/help", "/privacy", "/about"];
const under = (path: string, prefix: string) => path === prefix || path.startsWith(`${prefix}/`);

export default function AppShell({ children }: { children: React.ReactNode }) {
  const t = useTranslations();
  const router = useRouter();
  const pathname = usePathname();
  useVersionCheck();
  const locale = useLocale();
  const { data: me, error, isLoading, isFetching: meFetching } = useMeQuery();
  const { setMode } = useColorScheme();
  const dispatch = useAppDispatch();
  const toasts = useAppSelector((s) => s.ui.toasts);
  const tenantInactive = useAppSelector((s) => s.ui.tenantInactive) || errorCode(error) === "tenant_inactive";
  const [logout] = useLogoutMutation();
  const { host, loading: hostLoading } = useHost();
  const adminHost = host.mode === "admin";
  const visitor = !!me?.visitor;
  const platform = adminHost || visitor; // no game UI, no player data calls
  const blocked = !!me && ((platform && (pathname === "/" || GAME_ROUTES.some((r) => under(pathname, r))))
    || (visitor && !VISITOR_ROUTES.some((r) => under(pathname, r))));
  useEffect(() => { if (blocked) router.replace("/admin"); }, [blocked, router]);
  useTenantManifest(me?.tenant); // tenant-specific "install as app" manifest + iOS home screen title
  usePushSync(me?.user.id, !!me?.impersonation || !!me?.visitor); // keep this device's chat push subscription current

  useEffect(() => { trackRoute(pathname); }, [pathname]); // game session music/"Ready?"

  // demo tenants: upload pre-check (api.ts) and one friendly toast for every demo refusal (too large, not available)
  const demoUploadMax = me?.demoLimits?.uploadMaxBytes ?? null;
  useEffect(() => { setDemoUploadMax(demoUploadMax); }, [demoUploadMax]);
  useEffect(() => {
    const onRefused = (e: Event) => {
      const { code, maxBytes } = (e as CustomEvent<{ code: string; maxBytes?: number }>).detail;
      const mb = Math.round(((maxBytes ?? demoUploadMax ?? 1 << 20) / (1 << 20)) * 10) / 10;
      dispatch(pushToast({ message: code === "demo_upload_too_large" ? t("common.demoUploadTooLarge", { mb }) : t("common.demoForbidden"),
        severity: "warning" }));
    };
    window.addEventListener(DEMO_REFUSED_EVENT, onRefused);
    return () => window.removeEventListener(DEMO_REFUSED_EVENT, onRefused);
  }, [dispatch, t, demoUploadMax]);

  const unauthorized = (error as { status?: number } | undefined)?.status === 401 || errorCode(error) === "unauthorized";
  useEffect(() => {
    if (unauthorized) router.replace("/login");
  }, [unauthorized, router]);

  // Apply settings from the DB (theme immediately, language via cookie + server refresh)
  useEffect(() => {
    if (!me?.settings) return; // visiting platform admins may come without player settings
    setMode(me.settings.theme);
    setLocaleCookie(me.settings.locale);
    if (me.settings.locale !== "auto" && me.settings.locale !== locale) router.refresh();
  }, [me, setMode, locale, router]);

  // Manual tenants: complete an incomplete profile first (before playing)
  const family = !platform && me?.tenant.edition === "family" && !me.user.guest;
  // Family tenants: "Who are you?" (no linked person yet) is mandatory as well
  // Family: on one's own birthday the birthday song plays once per app start (first gesture), on every page
  const { data: today } = useFamilyTodayQuery(undefined, { skip: !family });
  // staff: open to-dos of this tenant for the header badge (moderation, reports, anomalies, suggestions, family queue);
  // kept live by the realtime "admin_todo" event (invalidates "Overview")
  // staff = real role (admin mode on or off): the shield is always shown, dashed while admin mode is off
  const staff = !!me && (!!me.adminMode?.available || hasAdminAccess(me.user.role)) && !me.impersonation;
  const { data: todoData } = useAdminTodosQuery(undefined, { skip: !staff });
  const adminTodos = todoData?.todos ?? 0;
  const adminModeSwitch = useAdminModeSwitch();
  const myBirthday = !!today?.events.some((e) => e.kind === "birthday" && e.self);
  useEffect(() => { if (myBirthday) audio.playOnce("/api/media/audio/happy-birthday.mp3"); }, [myBirthday]);
  const mustComplete = !platform && ((!!me?.profileEditable && me.profileComplete === false) || (family && !!me?.family && !me.family.personId));
  useEffect(() => {
    // not while /me is being refetched (e.g. right after completing the profile – the stale answer would bounce back)
    if (mustComplete && !meFetching && pathname !== "/profile/edit") router.replace("/profile/edit");
  }, [mustComplete, meFetching, pathname, router]);

  // Pending MCP consent (an AI assistant sent the user to /oauth/authorize before they were signed in): back to it
  useEffect(() => {
    if (!me || mustComplete) return;
    const back = takeOAuthReturn();
    if (back) window.location.replace(back);
  }, [me, mustComplete]);

  useRealtime(!!me && !platform, me?.settings?.notifications ?? true, me?.tenant.id);

  // Apply the effective skin (the player's choice if the tenant allows it, else the tenant default)
  const { skin, brand, setSkin } = useSkin();
  useEffect(() => { if (me) setSkin(me.skins?.effective ?? me.tenant.skin ?? "default", me.tenant.brand ?? null); }, [me, setSkin]);

  // Unlock audio on user gestures (autoplay rules). Not just once: after a reload the browser may refuse the first
  // attempt (on touch devices pointerdown isn't an activation event) – audio.unlock() retries until the music runs
  // and is a no-op afterwards. Pause in a background tab.
  useEffect(() => {
    const unlock = () => audio.unlock();
    const events = ["pointerdown", "pointerup", "touchend", "click", "keydown"] as const;
    events.forEach((ev) => window.addEventListener(ev, unlock, { passive: true }));
    document.addEventListener("visibilitychange", audio.onVisibilityChange);
    return () => {
      events.forEach((ev) => window.removeEventListener(ev, unlock));
      document.removeEventListener("visibilitychange", audio.onVisibilityChange);
    };
  }, []);

  if (tenantInactive) {
    // Organization deactivated: clear full-screen notice instead of error toasts
    const doLogout = async () => {
      await logout().unwrap().catch(() => undefined);
      dispatch(api.util.resetApiState());
      router.replace("/login");
    };
    return (
      <Box sx={{ minHeight: "100dvh", display: "grid", placeItems: "center", p: 2, bgcolor: "background.default" }} data-testid="tenant-inactive">
        <Paper sx={{ p: 4, maxWidth: 420, textAlign: "center" }}>
          <Typography variant="h5">{t("tenantInactive.title")}</Typography>
          <Typography color="text.secondary" sx={{ mt: 1 }}>{t("tenantInactive.text")}</Typography>
          <Button variant="contained" sx={{ mt: 3 }} onClick={doLogout}>{t("nav.logout")}</Button>
        </Paper>
      </Box>
    );
  }

  if (isLoading || hostLoading || unauthorized || !me || blocked || (mustComplete && pathname !== "/profile/edit")) {
    return (
      <Box sx={{ minHeight: "100dvh", display: "grid", placeItems: "center" }}>
        {error && !unauthorized ? <Alert severity="error">{t("common.error")}</Alert> : <CircularProgress />}
      </Box>
    );
  }

  // family demo guests too (family list/tree are read-only for them); visitors: no bottom nav (admin entry in the app bar)
  // demo tenants: no chat for guests/players (nobody to write to, writes are refused – demo_guard.go)
  const demoNoChat = !!me.tenant.demo && !me.adminMode?.available;
  const items: readonly NavItem[] = visitor ? [] : adminHost ? adminHostNav
    : me.tenant.edition === "family" ? familyNav.filter((n) => !(demoNoChat && n.href === "/chat")) : companyNav;
  // active entry: the longest matching href (/admin/overview beats /admin)
  const matches = (n: NavItem) => (n.href === "/" ? pathname === "/" : under(pathname, n.href) || !!n.also?.some((a) => under(pathname, a)));
  const active = items.reduce((best, n, i) => (matches(n) && (best < 0 || n.href.length > items[best].href.length) ? i : best), -1);
  const lvl = me.level;
  const adminOn = hasAdminAccess(me.user.role); // admin mode on (effective role): admins + moderators
  const toast = toasts[0];
  const wide = pathname.startsWith("/admin"); // Admin: tables need space; game stays narrow (mobile-first)
  const chatView = /^\/chat\/[^/]+/.test(pathname); // conversation: fills the screen down to the keyboard, composer at the bottom
  const focus = pathname.startsWith("/play") || chatView;  // Playing/chatting: no bottom navigation → all answers / the composer visible
  const chatUnread = me.tenant.edition === "family" && me.chatAvailable !== false ? me.chatUnread ?? 0 : 0;
  const maxW = wide ? 1200 : 760;

  return (
    <EditionMessages family={!adminHost && me.tenant.edition === "family"}>{/* wording also for demo guests (nav/to-dos stay company-like) */}
    {!platform && <PersonSearchDialog family={me.tenant.edition === "family"} />}
    {me.impersonation && <ImpersonationFrame />}
    <Box sx={{ minHeight: "100dvh", pb: chatView ? 0 : focus || items.length === 0 ? "env(safe-area-inset-bottom)" : "calc(72px + env(safe-area-inset-bottom))", bgcolor: "background.default" }}>
      <AppBar position="sticky" color="inherit" elevation={0}
        sx={{ borderBottom: 1, borderColor: "divider", bgcolor: "background.paper", backdropFilter: "blur(8px)" }}>
        <Toolbar sx={{ gap: { xs: 0.5, sm: 1.5 }, maxWidth: maxW, width: "100%", mx: "auto", px: { xs: 1.5, sm: 3 } }}>
          <Link href={platform ? "/admin" : "/"} style={{ display: "flex", alignItems: "center", gap: 8, textDecoration: "none", color: "inherit" }}>
            {skin === "company" && brand?.logo ? (
              <>
                <Box component="img" src={brand.logo.light} alt={brand.name} className="gw-logo-light-only" sx={{ height: { xs: 28, sm: 32 }, maxWidth: 160 }} />
                <Box component="img" src={brand.logo.dark} alt={brand.name} className="gw-logo-dark-only" sx={{ height: { xs: 28, sm: 32 }, maxWidth: 160 }} />
              </>
            ) : (
              <Box component="img" src="/icon.svg" alt="" sx={{ width: { xs: 28, sm: 32 }, height: { xs: 28, sm: 32 } }} />
            )}
            <Typography variant="h6" sx={{ fontWeight: 800, display: { xs: "none", sm: "block" } }}>
              TeamGuess
              {/* family edition: small lowercase superscript "family" behind the name (tablet/desktop) */}
              {family && <Box component="sup" data-testid="edition-family" sx={{ fontSize: "0.55em", fontWeight: 700, ml: 0.4, color: "secondary.main", verticalAlign: "super" }}>family</Box>}
            </Typography>
          </Link>
          <Box sx={{ flex: 1 }} />
          {/* chat conversation: only logo + profile (the conversation header below has the title) */}
          {!platform && lvl && !chatView && <Tooltip title={`${lvl.xpInLevel} / ${lvl.xpForNext} XP`}>
            <Stack sx={{ minWidth: { xs: 100, sm: 120 }, mr: { xs: 0.5, sm: 0 } }} spacing={0.5}>
              <Stack direction="row" sx={{ justifyContent: "space-between", alignItems: "center" }}>
                <Chip size="small" label={`${t("common.level")} ${lvl.level}`}
                  sx={{ background: "var(--gw-chip-bg)", color: "var(--gw-chip-fg)", height: 22 }} />
                <Stack direction="row" sx={{ alignItems: "center" }}>
                  <BoltRoundedIcon fontSize="small" color="warning" />
                  <AnimatedPoints value={me.stats.points} locale={locale} />
                </Stack>
              </Stack>
              <LinearProgress variant="determinate" value={(lvl.xpInLevel / lvl.xpForNext) * 100}
                sx={{ height: 6, borderRadius: 3 }} />
            </Stack>
          </Tooltip>}
          {!platform && !chatView && <AudioToggle settings={me.settings} />}
          {me.impersonation ? <EndImpersonationButton impersonation={me.impersonation} userName={me.user.displayName} /> : staff && !adminHost && (adminOn ? (
            <IconButton component={Link} href="/admin" aria-label={t("nav.admin")} color={pathname.startsWith("/admin") ? "primary" : "default"}
              data-testid="header-admin" data-admin-mode="on">
              {/* always visible for staff, pale outside the admin area; red badge = open to-dos of this tenant */}
              <Badge badgeContent={adminTodos} color="error" max={99} data-testid="header-admin-badge">
                <AdminPanelSettingsRoundedIcon sx={{ opacity: pathname.startsWith("/admin") ? 1 : 0.45 }} />
              </Badge>
            </IconButton>
          ) : (
            // admin mode off: dashed shield (+ to-dos); a click switches admin mode on and opens the admin area
            <IconButton aria-label={t("nav.adminModeEnter")} disabled={adminModeSwitch.busy} data-testid="header-admin" data-admin-mode="off"
              onClick={() => { void adminModeSwitch.toggle(true).then(() => router.push("/admin")); }}>
              <Badge badgeContent={adminTodos} color="error" max={99} data-testid="header-admin-badge">
                <SvgIcon sx={{ opacity: 0.6 }}>
                  <path d="M12 2.6 4.6 5.4v5.7c0 4.7 3.1 9.1 7.4 10.4 4.3-1.3 7.4-5.7 7.4-10.4V5.4z" fill="none" stroke="currentColor"
                    strokeWidth="1.8" strokeDasharray="2.6 2" strokeLinejoin="round" />
                </SvgIcon>
              </Badge>
            </IconButton>
          ))}
          <AccountMenuButton />
        </Toolbar>
      </AppBar>

      <Box component="main" sx={{ maxWidth: maxW, mx: "auto", px: { xs: 2, sm: 3 }, py: chatView ? 0 : { xs: 2, sm: 3 } }}>
        {/* platform admin without an own account in this tenant (entered from the platform console) */}
        {visitor && (
          <Alert severity="info" sx={{ mb: 2 }} data-testid="visitor-banner"
            action={me.adminConsoleUrl ? <Button color="inherit" size="small" href={me.adminConsoleUrl} data-testid="visitor-console-link">{t("platform.backToConsole")}</Button> : undefined}>
            {t("platform.visiting", { tenant: me.tenant.name })}
          </Alert>
        )}
        {/* 1:1 duel waiting list: heartbeat + banner on every page (players keep playing while they wait) */}
        <DuelQueueBanner enabled={!platform && !isOptedOut(me) && !isEmployee(me) && !me.adminMode?.on} />
        {/* few players online and somebody waits for a 1:1 → invite the others */}
        <DuelInviteToast enabled={!platform && !isOptedOut(me) && !isEmployee(me) && !me.adminMode?.on} />
        {(pathname === "/" || pathname === "/admin" || pathname === "/profile") && <Box sx={{ mb: 2, "&:empty": { display: "none" } }}><PasskeyOffer /></Box>}
        {children}
      </Box>

      {!focus && !mustComplete && items.length > 0 && <Paper elevation={0} sx={{ position: "fixed", bottom: 0, left: 0, right: 0, borderTop: 1, borderColor: "divider",
        pb: "env(safe-area-inset-bottom)", zIndex: (th) => th.zIndex.appBar, borderRadius: 0 }}>
        <BottomNavigation value={active} showLabels sx={{ maxWidth: 760, mx: "auto", bgcolor: "transparent" }}>
          {items.map((n) => (
            <BottomNavigationAction key={n.href} component={Link} href={n.href} label={t(`nav.${n.key}`)} data-testid={`nav-${n.key}`}
              icon={n.key === "chat" && chatUnread > 0
                ? <Badge badgeContent={chatUnread} color="error" max={99} data-testid="nav-chat-badge">{n.icon}</Badge> : n.icon}
              sx={items.length > 5 ? {
                // 6 items: ~60 px per item on a 360 px phone → smaller icon and label, no label growth when selected
                minWidth: 0, px: 0.25, flex: 1,
                "& .MuiSvgIcon-root": { fontSize: { xs: 22, sm: 24 } },
                "& .MuiBottomNavigationAction-label, & .MuiBottomNavigationAction-label.Mui-selected": {
                  fontSize: { xs: "0.66rem", sm: "0.75rem" }, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis", maxWidth: "100%",
                },
              } : { minWidth: 0, px: 0.5 }} />
          ))}
        </BottomNavigation>
      </Paper>}

      <Snackbar key={toast?.id} open={!!toast} autoHideDuration={5000} onClose={() => toast && dispatch(dropToast(toast.id))}
        anchorOrigin={{ vertical: "top", horizontal: "center" }}>
        {toast ? (
          <Alert severity={toast.severity} variant="filled" onClose={() => dispatch(dropToast(toast.id))}
            action={toast.action ? <Button color="inherit" size="small" component={Link} href={toast.action.href}
              onClick={() => dispatch(dropToast(toast.id))}>{toast.action.label}</Button> : undefined}>
            {toast.message}
          </Alert>
        ) : undefined}
      </Snackbar>
    </Box>
    </EditionMessages>
  );
}
