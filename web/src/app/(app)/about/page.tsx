"use client";
import { useEffect, useMemo, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import {
  Box, Card, CardActionArea, CardContent, Chip, InputAdornment, Link as MuiLink, Stack, Tab, Tabs, TextField, Typography,
} from "@mui/material";
import SearchRoundedIcon from "@mui/icons-material/SearchRounded";
import MusicNoteRoundedIcon from "@mui/icons-material/MusicNoteRounded";
import PrivacyTipRoundedIcon from "@mui/icons-material/PrivacyTipRounded";
import NextLink from "next/link";
import GitHubIcon from "@mui/icons-material/GitHub";
import { PROJECT_REPO, PROJECT_WEBSITE } from "@/lib/project";
import { gradientText } from "@/theme";
import { audio } from "@/lib/audio";

const BUILD = process.env.NEXT_PUBLIC_BUILD_ID ?? "dev";
const BUILD_DATE = process.env.NEXT_PUBLIC_BUILD_DATE ?? "";

// Background music (public/audio) – composed with Suno (Pro plan: commercial usage rights belong to the creator)
const SONGS = ["Quiz Quest", "Quiz Time 2", "Quiz Time 3", "Die große Herausforderung", "Tick Tack QotD (Frage des Tages)", "Tick Tack 1:1 (Duell)", "Ia di ri don don (8-Bit, About)"];

type Pkg = { name: string; version: string; license: string; url: string };
type Sbom = { generated: string; npm: Pkg[]; go: Pkg[] };

export default function AboutPage() {
  const t = useTranslations("about");
  const locale = useLocale();
  const [sbom, setSbom] = useState<Sbom | null>(null);
  useEffect(() => { fetch("/api/about/sbom").then((r) => r.json()).then(setSbom).catch(() => undefined); }, []);
  // Dedicated 8-bit music on the About page (also with "effects only"); back to the playlist when leaving
  useEffect(() => {
    audio.setTheme("/api/media/audio/about-8bit.mp3");
    return () => audio.setTheme(null);
  }, []);
  const [tab, setTab] = useState<"npm" | "go">("npm");
  const [q, setQ] = useState("");
  const list = useMemo(() => (sbom?.[tab] ?? []).filter((p) => !q || `${p.name} ${p.license}`.toLowerCase().includes(q.toLowerCase())), [sbom, tab, q]);
  const licenses = useMemo(() => {
    const c: Record<string, number> = {};
    for (const p of [...(sbom?.npm ?? []), ...(sbom?.go ?? [])]) c[p.license] = (c[p.license] ?? 0) + 1;
    return Object.entries(c).sort((a, b) => b[1] - a[1]);
  }, [sbom]);
  const version = BUILD_DATE ? new Date(BUILD_DATE).toLocaleString(locale, { dateStyle: "medium", timeStyle: "short" }) : "dev";

  return (
    <Stack spacing={2}>
      <Card>
        <CardContent sx={{ textAlign: "center", py: 4 }}>
          <Box component="img" src="/icon.svg" alt="" sx={{ width: 64, height: 64, mb: 1 }} />
          <Typography variant="h4" sx={{ ...gradientText }}>TeamGuess</Typography>
          <Typography sx={{ mt: 1 }}>{t("byline")}</Typography>
          <Stack direction="row" spacing={2} useFlexGap sx={{ mt: 0.5, justifyContent: "center", flexWrap: "wrap" }}>
            <MuiLink href={PROJECT_WEBSITE} target="_blank" rel="noopener" data-testid="about-website">teamguess.app</MuiLink>
            <MuiLink href={PROJECT_REPO} target="_blank" rel="noopener" data-testid="about-github"
              sx={{ display: "inline-flex", alignItems: "center", gap: 0.5 }}>
              <GitHubIcon sx={{ fontSize: 18 }} />{t("openSource")}
            </MuiLink>
          </Stack>
          <Typography variant="body2" color="text.secondary" sx={{ mt: 1 }} data-testid="about-version">
            {t("version", { version })}{BUILD !== "dev" && ` · ${BUILD}`}
          </Typography>
        </CardContent>
      </Card>

      <Card data-testid="about-privacy">
        <CardActionArea component={NextLink} href="/privacy">
          <CardContent sx={{ display: "flex", alignItems: "center", gap: 1.5 }}>
            <PrivacyTipRoundedIcon color="primary" />
            <Box sx={{ flex: 1 }}>
              <Typography variant="h6">{t("privacy")}</Typography>
              <Typography variant="body2" color="text.secondary">{t("privacyLink")}</Typography>
            </Box>
            <Typography color="text.secondary">→</Typography>
          </CardContent>
        </CardActionArea>
      </Card>

      <Card>
        <CardContent>
          <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1 }}>
            <MusicNoteRoundedIcon color="primary" />
            <Typography variant="h6">{t("music")}</Typography>
          </Stack>
          <Typography>{t("songsBy")}</Typography>
          <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5 }}>{t("songsLicense")}</Typography>
          <Stack direction="row" spacing={1} sx={{ mt: 1.5, flexWrap: "wrap", rowGap: 1 }}>
            {SONGS.map((s) => <Chip key={s} size="small" label={s} />)}
          </Stack>
        </CardContent>
      </Card>

      <Card>
        <CardContent>
          <Typography variant="h6">{t("credits")}</Typography>
          <Typography variant="body2" color="text.secondary" sx={{ mb: 1.5 }}>
            {t("sbomHint", { npm: sbom?.npm.length ?? 0, go: sbom?.go.length ?? 0, date: sbom?.generated ?? "–" })}{" "}
            <MuiLink href="/api/about/sbom" target="_blank">sbom.json</MuiLink>
          </Typography>
          <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1, mb: 1.5 }}>
            {licenses.map(([l, n]) => <Chip key={l} size="small" variant="outlined" label={`${l} · ${n}`} onClick={() => setQ(l)} />)}
          </Stack>
          <Tabs value={tab} onChange={(_, v) => setTab(v)}>
            <Tab value="npm" label={`Frontend (npm) · ${sbom?.npm.length ?? 0}`} />
            <Tab value="go" label={`Backend (Go) · ${sbom?.go.length ?? 0}`} />
          </Tabs>
          <TextField size="small" fullWidth placeholder={t("search")} value={q} onChange={(e) => setQ(e.target.value)} sx={{ my: 1.5 }}
            slotProps={{ input: { startAdornment: <InputAdornment position="start"><SearchRoundedIcon fontSize="small" /></InputAdornment> } }} />
          <Box sx={{ maxHeight: 420, overflow: "auto", pr: 1.5 }} data-testid="sbom-list">
            {list.map((p) => (
              <Stack key={`${p.name}@${p.version}`} direction="row" spacing={1} sx={{ py: 0.5, borderBottom: 1, borderColor: "divider", alignItems: "baseline" }}>
                <Typography variant="body2" sx={{ flex: 1, minWidth: 0, overflowWrap: "anywhere" }}>
                  {p.url ? <MuiLink href={p.url} target="_blank" rel="noopener noreferrer" underline="hover" color="inherit">{p.name}</MuiLink> : p.name}
                  <Typography component="span" variant="caption" color="text.secondary"> {p.version}</Typography>
                </Typography>
                <Typography variant="caption" color="text.secondary" sx={{ flexShrink: 0 }}>{p.license}</Typography>
              </Stack>
            ))}
          </Box>
        </CardContent>
      </Card>
    </Stack>
  );
}
