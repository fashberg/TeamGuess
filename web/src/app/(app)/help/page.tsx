"use client";
import { useEffect, useState } from "react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { Accordion, AccordionDetails, AccordionSummary, Box, Button, Link as MuiLink, Stack, Typography } from "@mui/material";
import GitHubIcon from "@mui/icons-material/GitHub";
import { PROJECT_REPO, PROJECT_WEBSITE } from "@/lib/project";
import ExpandMoreRoundedIcon from "@mui/icons-material/ExpandMoreRounded";
import TimerRoundedIcon from "@mui/icons-material/TimerRounded";
import EmojiEventsRoundedIcon from "@mui/icons-material/EmojiEventsRounded";
import QuizRoundedIcon from "@mui/icons-material/QuizRounded";
import HubRoundedIcon from "@mui/icons-material/HubRounded";
import EditNoteRoundedIcon from "@mui/icons-material/EditNoteRounded";
import TrendingUpRoundedIcon from "@mui/icons-material/TrendingUpRounded";
import RemoveCircleOutlineRoundedIcon from "@mui/icons-material/RemoveCircleOutlineRounded";
import PrivacyTipRoundedIcon from "@mui/icons-material/PrivacyTipRounded";
import PersonRemoveRoundedIcon from "@mui/icons-material/PersonRemoveRounded";
import RichParagraphs from "@/components/RichParagraphs";
import GavelRoundedIcon from "@mui/icons-material/GavelRounded";
import LightbulbRoundedIcon from "@mui/icons-material/LightbulbRounded";
import { useMeQuery } from "@/lib/api";
import { gradientText } from "@/theme";
import FamilyRestroomRoundedIcon from "@mui/icons-material/FamilyRestroomRounded";
import ShieldRoundedIcon from "@mui/icons-material/ShieldRounded";
import VisibilityRoundedIcon from "@mui/icons-material/VisibilityRounded";
import ChildCareRoundedIcon from "@mui/icons-material/ChildCareRounded";
import SmartToyRoundedIcon from "@mui/icons-material/SmartToyRounded";
import FileDownloadRoundedIcon from "@mui/icons-material/FileDownloadRounded";
import FactCheckRoundedIcon from "@mui/icons-material/FactCheckRounded";
import { useEdition } from "@/lib/useEdition";
import DuelIcon from "@/components/duel/DuelIcon";
import ChatRoundedIcon from "@mui/icons-material/ChatRounded";
import NotificationsRoundedIcon from "@mui/icons-material/NotificationsRounded";

type Section = { id: string; title: string; body: string };

const ICONS: Record<string, React.ReactNode> = {
  timing: <TimerRoundedIcon color="primary" />,
  scoring: <EmojiEventsRoundedIcon color="primary" />,
  levels: <TrendingUpRoundedIcon color="primary" />,
  penalty: <RemoveCircleOutlineRoundedIcon color="primary" />,
  modes: <QuizRoundedIcon color="primary" />,
  duel: <DuelIcon color="primary" />,
  chat: <ChatRoundedIcon color="primary" />,
  notifications: <NotificationsRoundedIcon color="primary" />,
  selection: <HubRoundedIcon color="primary" />,
  own: <EditNoteRoundedIcon color="primary" />,
  fair: <GavelRoundedIcon color="primary" />,
  demo: <LightbulbRoundedIcon color="primary" />,
  privacy: <PrivacyTipRoundedIcon color="primary" />,
  account: <PersonRemoveRoundedIcon color="primary" />,
  family: <FamilyRestroomRoundedIcon color="primary" />,
  familyQuestions: <HubRoundedIcon color="primary" />,
  familyPrivacy: <ShieldRoundedIcon color="primary" />,
  familyVisibility: <VisibilityRoundedIcon color="primary" />,
  familyAi: <SmartToyRoundedIcon color="primary" />,
  familyExport: <FileDownloadRoundedIcon color="primary" />,
  kids: <ChildCareRoundedIcon color="primary" />,
  familyModeration: <FactCheckRoundedIcon color="primary" />,
};

// Game rules (texts in messages/*.json under help.sections – keep them in sync when rules change),
// followed by a link to the privacy page (/privacy holds the notice). Anchors (#privacy, #timing …) open the section.
export default function HelpPage() {
  const t = useTranslations("help");
  const ta = useTranslations("about");
  const tp = useTranslations("privacyPage");
  const { data: me } = useMeQuery();
  const family = useEdition() === "family";
  // Demo tenants: guest accounts and the hint lamp come first
  const sections = [...(me?.tenant.demo ? [{ id: "demo", title: t("demoTitle"), body: t("demoBody") }] : []),
    // Family tenants: family sections first; the company question selection (org distance) is replaced
    ...(family ? (t.raw("familySections") as Section[]) : []),
    ...(t.raw("sections") as Section[]).filter((s) => !family || s.id !== "selection")
      // family wording of company-specific bodies (familyOverrides.help.sectionOverrides, keyed by section id)
      .map((s) => (family && t.has(`sectionOverrides.${s.id}`) ? { ...s, body: t.raw(`sectionOverrides.${s.id}`) as string } : s)),
    // self-service account deletion: manual sign-in only (Settings → Security, DeleteAccount.tsx)
    ...(me?.authMode === "manual" && !me.tenant.demo ? [{ id: "account", title: t("accountTitle"), body: t("accountBody") }] : []),
    { id: "privacy", title: t("privacyTitle"), body: tp("helpBody") }];
  const [open, setOpen] = useState<Set<string>>(() => new Set(["timing"]));
  const [hash, setHash] = useState("");

  useEffect(() => {
    const read = () => setHash(window.location.hash.slice(1));
    read();
    window.addEventListener("hashchange", read);
    return () => window.removeEventListener("hashchange", read);
  }, []);
  // Open the anchor and scroll to it – only once the section is rendered
  const hasTarget = !!hash && sections.some((s) => s.id === hash);
  useEffect(() => {
    if (!hasTarget) return;
    setOpen(new Set([hash])); // only the target open, so nothing above expands and shifts it
    // scroll after the expand animation
    const id = window.setTimeout(() => document.getElementById(hash)?.scrollIntoView({ behavior: "smooth", block: "start" }), 400);
    return () => window.clearTimeout(id);
  }, [hash, hasTarget]);

  const toggle = (id: string) => setOpen((o) => {
    const n = new Set(o);
    if (n.has(id)) n.delete(id); else n.add(id);
    return n;
  });

  return (
    <Stack spacing={2}>
      <Box>
        <Typography variant="h4" sx={{ fontWeight: 800, ...gradientText }}>{t("title")}</Typography>
        <Typography color="text.secondary">{t("intro")}</Typography>
      </Box>
      <Box>
        {sections.map((s) => (
          <Accordion key={s.id} id={s.id} expanded={open.has(s.id)} onChange={() => toggle(s.id)} disableGutters
            data-testid={`help-${s.id}`} sx={{ scrollMarginTop: 80 }}>
            <AccordionSummary expandIcon={<ExpandMoreRoundedIcon />}>
              <Stack direction="row" spacing={1.5} sx={{ alignItems: "center" }}>
                {ICONS[s.id]}
                <Typography sx={{ fontWeight: 700 }}>{s.title}</Typography>
              </Stack>
            </AccordionSummary>
            <AccordionDetails>
              <RichParagraphs text={s.body} />
              {s.id === "privacy" && <Button component={Link} href="/privacy" variant="contained" sx={{ mt: 1 }}
                data-testid="help-privacy-link">{tp("helpLink")}</Button>}
            </AccordionDetails>
          </Accordion>
        ))}
      </Box>
      {/* small credits footer: website + open source repository */}
      <Stack direction="row" spacing={1.5} useFlexGap data-testid="help-credits"
        sx={{ justifyContent: "center", alignItems: "center", flexWrap: "wrap", pt: 1, color: "text.secondary" }}>
        <Typography variant="caption">{ta("byline")}</Typography>
        <MuiLink href={PROJECT_WEBSITE} target="_blank" rel="noopener" variant="caption" color="inherit">teamguess.app</MuiLink>
        <MuiLink href={PROJECT_REPO} target="_blank" rel="noopener" variant="caption" color="inherit" data-testid="help-github"
          sx={{ display: "inline-flex", alignItems: "center", gap: 0.5 }}>
          <GitHubIcon sx={{ fontSize: 14 }} />{ta("openSource")}
        </MuiLink>
      </Stack>
    </Stack>
  );
}
