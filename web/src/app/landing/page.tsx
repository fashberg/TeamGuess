"use client";
// Public product website on the base domain (subdomain mode: <base>/ is rewritten here by the middleware).
// No login, no external resources, no tracking. Language: cookie/browser (next-intl), switchable here.
import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { useLocale, useTranslations } from "next-intl";
import {
  Avatar, Box, Button, Card, CardContent, Chip, Container, IconButton, InputAdornment, Link as MuiLink, Stack, TextField,
  Tooltip, Typography,
} from "@mui/material";
import { useColorScheme } from "@mui/material/styles";
import ArrowForwardRoundedIcon from "@mui/icons-material/ArrowForwardRounded";
import LockRoundedIcon from "@mui/icons-material/LockRounded";
import DarkModeRoundedIcon from "@mui/icons-material/DarkModeRounded";
import LightModeRoundedIcon from "@mui/icons-material/LightModeRounded";
import CloudSyncRoundedIcon from "@mui/icons-material/CloudSyncRounded";
import TranslateRoundedIcon from "@mui/icons-material/TranslateRounded";
import ApartmentRoundedIcon from "@mui/icons-material/ApartmentRounded";
import EmojiEventsRoundedIcon from "@mui/icons-material/EmojiEventsRounded";
import SchoolRoundedIcon from "@mui/icons-material/SchoolRounded";
import WavingHandRoundedIcon from "@mui/icons-material/WavingHandRounded";
import GavelRoundedIcon from "@mui/icons-material/GavelRounded";
import ShieldRoundedIcon from "@mui/icons-material/ShieldRounded";
import PhoneIphoneRoundedIcon from "@mui/icons-material/PhoneIphoneRounded";
import LinkRoundedIcon from "@mui/icons-material/LinkRounded";
import GroupsRoundedIcon from "@mui/icons-material/GroupsRounded";
import FavoriteRoundedIcon from "@mui/icons-material/FavoriteRounded";
import CheckCircleRoundedIcon from "@mui/icons-material/CheckCircleRounded";
import GitHubIcon from "@mui/icons-material/GitHub";
import DnsRoundedIcon from "@mui/icons-material/DnsRounded";
import { useSkin } from "@/app/providers";
import { setLocaleCookie } from "@/lib/hooks";
import { currentBaseDomain, siblingOrigin, useHost } from "@/lib/host";
import { gradient, gradientText } from "@/theme";
import { PROJECT_REPO, PROJECT_SELF_HOSTING } from "@/lib/project";

const FAMILY_EXAMPLES = ["godmother", "grandchildren", "wedding", "cousin", "maiden", "pet"] as const;

const FEATURES = [
  { key: "autoQuestions", icon: <CloudSyncRoundedIcon /> },
  { key: "ownQuestions", icon: <TranslateRoundedIcon /> },
  { key: "companyQuestions", icon: <ApartmentRoundedIcon /> },
  { key: "gamification", icon: <EmojiEventsRoundedIcon /> },
  { key: "trainer", icon: <SchoolRoundedIcon /> },
  { key: "newbies", icon: <WavingHandRoundedIcon /> },
  { key: "fairness", icon: <GavelRoundedIcon /> },
  { key: "privacy", icon: <ShieldRoundedIcon /> },
  { key: "everywhere", icon: <PhoneIphoneRoundedIcon /> },
] as const;

const STEPS = [
  { key: "connect", icon: <LinkRoundedIcon /> },
  { key: "play", icon: <GroupsRoundedIcon /> },
  { key: "know", icon: <FavoriteRoundedIcon /> },
] as const;

/** Normalises a team name to a host label (slug). */
const toSlug = (v: string) => v.trim().toLowerCase().replace(/\s+/g, "-").replace(/[^a-z0-9-]/g, "").replace(/^-+|-+$/g, "");

/** One app screenshot in a phone-like frame. Light and dark variants are both rendered; CSS (.light/.dark on <html>)
 * shows the matching one, so there is no flash before the colour scheme is known. Files: public/screens/<name>-<locale>-<mode>.webp */
function AppShot({ name, alt, eager, sx }: { name: string; alt: string; eager?: boolean; sx?: object }) {
  const locale = useLocale() === "de" ? "de" : "en";
  const frame = { width: "100%", height: "auto", aspectRatio: "520 / 1125", display: "block", borderRadius: "22px",
    border: "6px solid #14122b", bgcolor: "#14122b",
    boxShadow: "0 0 0 1px rgba(255,255,255,.14), 0 24px 60px rgba(20,10,60,.35)" };
  return (
    <Box sx={{ position: "relative", ...sx }}>
      {(["light", "dark"] as const).map((m) => (
        <Box key={m} component="img" src={`/screens/${name}-${locale}-${m}.webp`} alt={m === "light" ? alt : ""} aria-hidden={m === "dark" || undefined}
          loading={eager ? "eager" : "lazy"} decoding="async" className={m === "light" ? "gw-logo-light-only" : "gw-logo-dark-only"} sx={frame} />
      ))}
    </Box>
  );
}

/** Hero: a photo question in front of its result screen. */
function HeroShots() {
  const t = useTranslations("landing.shots");
  return (
    <Box data-testid="landing-hero-shots" sx={{ position: "relative", width: "100%", maxWidth: { xs: 340, md: 440 }, mx: "auto",
      height: { xs: 420, sm: 480, md: 560 } }}>
      <AppShot name="result" alt={t("resultAlt")} eager
        sx={{ position: "absolute", left: 0, top: { xs: 36, md: 44 }, width: { xs: "52%", md: "54%" }, transform: "rotate(-6deg)", opacity: 0.96 }} />
      <AppShot name="photo" alt={t("photoAlt")} eager
        sx={{ position: "absolute", right: 0, top: 0, width: { xs: "56%", md: "58%" }, transform: "rotate(4deg)" }} />
    </Box>
  );
}

/** Three more screenshots with captions. */
function ShotsSection() {
  const t = useTranslations("landing.shots");
  return (
    <Container component="section" id="screenshots" maxWidth="lg" data-testid="landing-screenshots" sx={{ px: { xs: 2, sm: 3 }, py: { xs: 6, md: 9 } }}>
      <Typography component="h2" variant="h4" sx={{ fontWeight: 900, textAlign: "center", mb: 1, ...gradientText, display: "table", mx: "auto" }}>
        {t("title")}
      </Typography>
      <Typography color="text.secondary" sx={{ textAlign: "center", mb: { xs: 4, md: 6 }, maxWidth: 640, mx: "auto" }}>{t("text")}</Typography>
      <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr", sm: "repeat(3, 1fr)" }, gap: { xs: 5, sm: 3, md: 5 } }}>
        {(["home", "leaderboard", "family"] as const).map((k) => (
          <Stack key={k} spacing={2} sx={{ alignItems: "center", textAlign: "center" }}>
            <AppShot name={k} alt={t(`items.${k}.title`)} sx={{ width: "100%", maxWidth: 280 }} />
            <Box>
              <Typography variant="h6" sx={{ fontWeight: 800 }}>{t(`items.${k}.title`)}</Typography>
              <Typography color="text.secondary" variant="body2" sx={{ maxWidth: 300, mx: "auto" }}>{t(`items.${k}.text`)}</Typography>
            </Box>
          </Stack>
        ))}
      </Box>
    </Container>
  );
}

function TeamForm({ base, dense }: { base: string; dense?: boolean }) {
  const t = useTranslations("landing.cta");
  const [team, setTeam] = useState("");
  const slug = toSlug(team);
  const go = (e: React.FormEvent) => {
    e.preventDefault();
    if (slug && base) window.location.href = `${siblingOrigin(base, slug)}/login`;
  };
  return (
    <Stack component="form" onSubmit={go} direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ width: "100%" }}>
      <TextField value={team} onChange={(e) => setTeam(e.target.value)} placeholder={t("placeholder")} fullWidth
        size={dense ? "small" : "medium"} aria-label={t("teamLabel")}
        sx={{ bgcolor: "background.paper", borderRadius: "8px" }}
        slotProps={{
          htmlInput: { "data-testid": "landing-team", autoCapitalize: "none", autoCorrect: "off", spellCheck: false },
          input: { endAdornment: base ? <InputAdornment position="end"><Typography variant="body2" color="text.secondary" noWrap>.{base}</Typography></InputAdornment> : undefined },
        }} />
      <Button type="submit" variant="contained" size="large" disabled={!slug} endIcon={<ArrowForwardRoundedIcon />}
        sx={{ whiteSpace: "nowrap", px: 3 }} data-testid="landing-go">{t("go")}</Button>
    </Stack>
  );
}

export default function LandingPage() {
  const t = useTranslations("landing");
  const locale = useLocale();
  const router = useRouter();
  const { mode, systemMode, setMode } = useColorScheme();
  const { setSkin } = useSkin();
  const { host } = useHost();
  const [base, setBase] = useState("");
  useEffect(() => { setSkin("default"); }, [setSkin]);
  useEffect(() => { setBase(currentBaseDomain(host)); }, [host]);
  const dark = (mode === "system" ? systemMode : mode) === "dark";
  const adminHref = base ? siblingOrigin(base, "admin") : "#";
  const switchLocale = () => { setLocaleCookie(locale === "de" ? "en" : "de"); router.refresh(); };

  return (
    // Product website: flatter corners than the app (theme radius 16 px, buttons 14 px)
    <Box sx={{ minHeight: "100dvh", bgcolor: "background.default", color: "text.primary",
      "& .MuiButton-root, & .MuiOutlinedInput-root": { borderRadius: "8px" }, "& .MuiChip-root": { borderRadius: "6px" } }}>
      {/* Header */}
      <Box component="header" sx={{ position: "sticky", top: 0, zIndex: 10, bgcolor: "background.paper", borderBottom: 1, borderColor: "divider" }}>
        <Container maxWidth="lg" sx={{ display: "flex", alignItems: "center", gap: 1, py: 1, px: { xs: 2, sm: 3 } }}>
          <Box component="img" src="/icon.svg" alt="" sx={{ width: 32, height: 32 }} />
          <Typography variant="h6" sx={{ fontWeight: 800, flex: 1 }}>TeamGuess</Typography>
          <Tooltip title={t("nav.language")}>
            <Button size="small" color="inherit" onClick={switchLocale} sx={{ minWidth: 0, fontWeight: 700 }} data-testid="landing-lang">
              {locale === "de" ? "EN" : "DE"}
            </Button>
          </Tooltip>
          <Tooltip title={t("nav.theme")}>
            <IconButton size="small" onClick={() => setMode(dark ? "light" : "dark")} aria-label={t("nav.theme")}>
              {dark ? <LightModeRoundedIcon fontSize="small" /> : <DarkModeRoundedIcon fontSize="small" />}
            </IconButton>
          </Tooltip>
          <Button size="small" variant="outlined" href={adminHref} startIcon={<LockRoundedIcon />} sx={{ display: { xs: "none", sm: "inline-flex" } }}>
            {t("nav.admin")}
          </Button>
        </Container>
      </Box>

      {/* Hero */}
      <Box component="section" sx={{ background: gradient, color: "#fff", overflow: "hidden" }}>
        <Container maxWidth="lg" sx={{ px: { xs: 2, sm: 3 }, py: { xs: 5, md: 9 } }}>
          <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr", md: "1.15fr 1fr" }, gap: { xs: 5, md: 6 }, alignItems: "center" }}>
            <Stack spacing={2.5}>
              <Stack direction="row" spacing={1} useFlexGap sx={{ flexWrap: "wrap" }}>
                <Chip label={t("hero.badge")} sx={{ bgcolor: "rgba(255,255,255,.2)", color: "#fff", fontWeight: 700 }} />
                <Chip component="a" href={PROJECT_REPO} target="_blank" rel="noopener" clickable icon={<GitHubIcon />} label={t("hero.openSource")}
                  data-testid="landing-oss-badge"
                  sx={{ bgcolor: "rgba(255,255,255,.95)", color: "#1f2328", fontWeight: 800, "& .MuiChip-icon": { color: "#1f2328" },
                    "&:hover": { bgcolor: "#fff" } }} />
              </Stack>
              <Typography component="h1" sx={{ fontWeight: 900, lineHeight: 1.08, fontSize: { xs: "2.25rem", sm: "3rem", md: "3.5rem" } }}>
                {t("hero.title")}
              </Typography>
              <Typography sx={{ fontSize: { xs: "1.05rem", md: "1.2rem" }, opacity: 0.92, maxWidth: 560 }}>{t("hero.text")}</Typography>
              <Card sx={{ p: { xs: 1.5, sm: 2 }, borderRadius: "12px", maxWidth: 560 }} data-testid="landing-cta">
                <Typography variant="subtitle2" color="text.secondary" sx={{ mb: 1, fontWeight: 700 }}>{t("cta.title")}</Typography>
                <TeamForm base={base} />
              </Card>
              {/* public demo tenants (DEMO_TENANTS): company and family edition */}
              <Stack direction="row" spacing={1} useFlexGap sx={{ flexWrap: "wrap", alignItems: "center" }} data-testid="landing-demos">
                <Typography sx={{ fontWeight: 700, opacity: 0.92 }}>{t("cta.demos")}</Typography>
                {(["demo", "familydemo"] as const).map((d) => (
                  <Button key={d} variant="outlined" color="inherit" href={base ? siblingOrigin(base, d) : "#"} data-testid={`landing-demo-${d}`}
                    sx={{ textTransform: "none", fontWeight: 800, borderColor: "rgba(255,255,255,.6)" }}>
                    TeamGuess
                    {d === "familydemo" && <Box component="sup" sx={{ fontSize: "0.65em", fontWeight: 700, ml: 0.4, verticalAlign: "super" }}>family</Box>}
                  </Button>
                ))}
              </Stack>
              <MuiLink href={adminHref} color="inherit" underline="always" sx={{ alignSelf: "flex-start", opacity: 0.9, fontWeight: 600 }}>
                {t("cta.adminHint")}
              </MuiLink>
            </Stack>
            <HeroShots />
          </Box>
        </Container>
      </Box>

      {/* Features */}
      <Container component="section" id="features" maxWidth="lg" sx={{ px: { xs: 2, sm: 3 }, py: { xs: 6, md: 9 } }}>
        <Typography component="h2" variant="h4" sx={{ fontWeight: 900, textAlign: "center", mb: 1, ...gradientText, display: "table", mx: "auto" }}>
          {t("features.title")}
        </Typography>
        <Typography color="text.secondary" sx={{ textAlign: "center", mb: { xs: 4, md: 6 }, maxWidth: 640, mx: "auto" }}>{t("features.text")}</Typography>
        <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr", sm: "1fr 1fr", md: "repeat(3, 1fr)" }, gap: 2 }}>
          {FEATURES.map((f) => (
            <Card key={f.key} variant="outlined" sx={{ borderRadius: "10px", height: "100%" }}>
              <CardContent>
                <Box sx={{ width: 44, height: 44, borderRadius: "8px", display: "grid", placeItems: "center", background: gradient, color: "#fff", mb: 1.5 }}>
                  {f.icon}
                </Box>
                <Typography variant="h6" sx={{ fontWeight: 800, mb: 0.5 }}>{t(`features.items.${f.key}.title`)}</Typography>
                <Typography color="text.secondary" variant="body2">{t(`features.items.${f.key}.text`)}</Typography>
              </CardContent>
            </Card>
          ))}
        </Box>
      </Container>

      {/* How it works */}
      <Box component="section" id="how" sx={{ bgcolor: "background.paper", borderTop: 1, borderBottom: 1, borderColor: "divider" }}>
        <Container maxWidth="lg" sx={{ px: { xs: 2, sm: 3 }, py: { xs: 6, md: 9 } }}>
          <Typography component="h2" variant="h4" sx={{ fontWeight: 900, textAlign: "center", mb: { xs: 4, md: 6 } }}>{t("how.title")}</Typography>
          <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr", md: "repeat(3, 1fr)" }, gap: { xs: 3, md: 4 } }}>
            {STEPS.map((s, i) => (
              <Stack key={s.key} direction={{ xs: "row", md: "column" }} spacing={2} sx={{ alignItems: { xs: "flex-start", md: "center" }, textAlign: { md: "center" } }}>
                <Box sx={{ position: "relative", flexShrink: 0 }}>
                  <Avatar sx={{ width: 56, height: 56, background: gradient, color: "#fff" }}>{s.icon}</Avatar>
                  <Box sx={{ position: "absolute", top: -6, right: -6, width: 24, height: 24, borderRadius: "50%", bgcolor: "background.paper",
                    border: 2, borderColor: "primary.main", display: "grid", placeItems: "center", fontSize: 12, fontWeight: 800 }}>{i + 1}</Box>
                </Box>
                <Box>
                  <Typography variant="h6" sx={{ fontWeight: 800 }}>{t(`how.steps.${s.key}.title`)}</Typography>
                  <Typography color="text.secondary">{t(`how.steps.${s.key}.text`)}</Typography>
                </Box>
              </Stack>
            ))}
          </Box>
        </Container>
      </Box>

      {/* App screenshots (demo data, AI-generated portraits) */}
      <ShotsSection />

      {/* Family edition: examples of relationship questions */}
      <Container component="section" id="family" maxWidth="lg" data-testid="landing-family" sx={{ px: { xs: 2, sm: 3 }, py: { xs: 6, md: 9 } }}>
        <Stack spacing={1} sx={{ alignItems: "center", textAlign: "center", mb: { xs: 4, md: 5 } }}>
          <Typography component="h2" variant="h4" sx={{ fontWeight: 900, ...gradientText }}>{t("family.title")}</Typography>
          <Typography color="text.secondary" sx={{ maxWidth: 680 }}>{t("family.text")}</Typography>
        </Stack>
        <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr", sm: "1fr 1fr", md: "repeat(3, 1fr)" }, gap: 1.5, mb: 3 }}>
          {FAMILY_EXAMPLES.map((k) => (
            <Card key={k} variant="outlined" sx={{ borderRadius: "10px" }}>
              <CardContent sx={{ display: "flex", gap: 1.5, alignItems: "flex-start", "&:last-child": { pb: 2 } }}>
                <Box sx={{ width: 32, height: 32, borderRadius: "8px", flexShrink: 0, display: "grid", placeItems: "center", background: gradient,
                  color: "#fff", fontWeight: 900 }}>?</Box>
                <Typography sx={{ fontWeight: 600 }}>{t(`family.examples.${k}`)}</Typography>
              </CardContent>
            </Card>
          ))}
        </Box>
        <Stack spacing={1} sx={{ maxWidth: 680, mx: "auto" }}>
          {(["tree", "relations", "points", "login"] as const).map((k) => (
            <Stack key={k} direction="row" spacing={1.5} sx={{ alignItems: "flex-start" }}>
              <CheckCircleRoundedIcon color="success" fontSize="small" sx={{ mt: "3px" }} />
              <Typography>{t(`family.points.${k}`)}</Typography>
            </Stack>
          ))}
        </Stack>
      </Container>

      {/* Open source + self-hosting (teamguess.app itself has no sign-up) */}
      <Box component="section" id="open-source" data-testid="landing-opensource" sx={{ bgcolor: "background.paper", borderTop: 1, borderBottom: 1, borderColor: "divider" }}>
        <Container maxWidth="md" sx={{ px: { xs: 2, sm: 3 }, py: { xs: 6, md: 9 } }}>
          <Stack spacing={2} sx={{ alignItems: "center", textAlign: "center" }}>
            <GitHubIcon sx={{ fontSize: 48 }} />
            <Typography component="h2" variant="h4" sx={{ fontWeight: 900, ...gradientText }}>{t("openSource.title")}</Typography>
            <Typography color="text.secondary" sx={{ maxWidth: 640 }}>{t("openSource.text")}</Typography>
            <Stack spacing={1} sx={{ alignItems: "flex-start", textAlign: "left", width: "100%", maxWidth: 560 }}>
              {(["code", "selfHost", "data"] as const).map((k) => (
                <Stack key={k} direction="row" spacing={1.5} sx={{ alignItems: "flex-start" }}>
                  <CheckCircleRoundedIcon color="success" fontSize="small" sx={{ mt: "3px" }} />
                  <Typography>{t(`openSource.points.${k}`)}</Typography>
                </Stack>
              ))}
            </Stack>
            <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5} sx={{ pt: 1, width: { xs: "100%", sm: "auto" } }}>
              <Button variant="contained" size="large" href={PROJECT_REPO} target="_blank" rel="noopener" startIcon={<GitHubIcon />}
                data-testid="landing-github">{t("openSource.github")}</Button>
              <Button variant="outlined" size="large" href={PROJECT_SELF_HOSTING} target="_blank" rel="noopener" startIcon={<DnsRoundedIcon />}
                data-testid="landing-selfhost">{t("openSource.selfHost")}</Button>
            </Stack>
          </Stack>
        </Container>
      </Box>

      {/* Privacy */}
      <Container component="section" id="privacy" maxWidth="md" sx={{ px: { xs: 2, sm: 3 }, py: { xs: 6, md: 9 } }}>
        <Stack spacing={2} sx={{ alignItems: "center", textAlign: "center" }}>
          <ShieldRoundedIcon color="primary" sx={{ fontSize: 48 }} />
          <Typography component="h2" variant="h4" sx={{ fontWeight: 900 }}>{t("privacy.title")}</Typography>
          <Typography color="text.secondary">{t("privacy.text")}</Typography>
          <Stack spacing={1} sx={{ alignItems: "flex-start", textAlign: "left", width: "100%", maxWidth: 560 }}>
            {(["optOut", "retention", "isolation", "site"] as const).map((k) => (
              <Stack key={k} direction="row" spacing={1.5} sx={{ alignItems: "flex-start" }}>
                <CheckCircleRoundedIcon color="success" fontSize="small" sx={{ mt: "3px" }} />
                <Typography>{t(`privacy.points.${k}`)}</Typography>
              </Stack>
            ))}
          </Stack>
        </Stack>
      </Container>

      {/* Final CTA */}
      <Container maxWidth="md" sx={{ px: { xs: 2, sm: 3 }, pb: { xs: 6, md: 9 } }}>
        <Card sx={{ background: gradient, color: "#fff", borderRadius: "14px" }} data-testid="landing-hosting">
          <CardContent sx={{ p: { xs: 3, md: 5 } }}>
            <Stack spacing={2} sx={{ alignItems: "center", textAlign: "center" }}>
              <Typography component="h2" variant="h4" sx={{ fontWeight: 900 }}>{t("hosting.title")}</Typography>
              <Typography sx={{ opacity: 0.92, maxWidth: 600 }}>{t("hosting.text")}</Typography>
              <Button variant="contained" href={PROJECT_SELF_HOSTING} target="_blank" rel="noopener" startIcon={<GitHubIcon />}
                sx={{ bgcolor: "#fff", color: "#1f2328", "&:hover": { bgcolor: "rgba(255,255,255,.88)" } }} data-testid="landing-hosting-selfhost">
                {t("hosting.selfHost")}
              </Button>
              <Typography sx={{ opacity: 0.92, pt: 1, fontWeight: 700 }}>{t("hosting.already")}</Typography>
              <Box sx={{ width: "100%", maxWidth: 520, bgcolor: "background.paper", p: 1.5, borderRadius: "10px" }}><TeamForm base={base} dense /></Box>
              <Button href={adminHref} startIcon={<LockRoundedIcon />} sx={{ color: "#fff" }} data-testid="landing-admin">{t("nav.admin")}</Button>
            </Stack>
          </CardContent>
        </Card>
      </Container>

      {/* Footer */}
      <Box component="footer" sx={{ borderTop: 1, borderColor: "divider", bgcolor: "background.paper" }}>
        <Container maxWidth="lg" sx={{ px: { xs: 2, sm: 3 }, py: 3, display: "flex", flexDirection: { xs: "column", sm: "row" }, gap: 2,
          alignItems: { sm: "center" }, justifyContent: "space-between" }}>
          <Typography variant="body2" color="text.secondary">© {new Date().getFullYear()} TeamGuess</Typography>
          <Stack direction="row" spacing={2.5} sx={{ flexWrap: "wrap", rowGap: 1 }}>
            <MuiLink href="#how" color="text.secondary" underline="hover" variant="body2">{t("footer.how")}</MuiLink>
            <MuiLink href="#open-source" color="text.secondary" underline="hover" variant="body2">{t("openSource.title")}</MuiLink>
            <MuiLink href="#privacy" color="text.secondary" underline="hover" variant="body2">{t("footer.privacy")}</MuiLink>
            <MuiLink href={PROJECT_REPO} target="_blank" rel="noopener" color="text.secondary" underline="hover" variant="body2">GitHub</MuiLink>
            <MuiLink href={adminHref} color="text.secondary" underline="hover" variant="body2">{t("nav.admin")}</MuiLink>
            <MuiLink href="/privacy-impress.html" color="text.secondary" underline="hover" variant="body2" data-testid="landing-legal-link">{t("footer.legal")}</MuiLink>
          </Stack>
        </Container>
      </Box>
    </Box>
  );
}
