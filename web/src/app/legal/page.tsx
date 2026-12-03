"use client";
// Product website: privacy notices (platform default/global text + family edition default) + legal notice. Served as /privacy-impress.html
// on the landing host (middleware rewrite); public, no login. Imprint and operator come from the API (env IMPRINT /
// IMPRINT_EMAIL, GET /api/public/privacy) – nothing personal is hard-coded; without an imprint the block is hidden.
import { useEffect, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Box, Button, Container, Link as MuiLink, Skeleton, Stack, Typography } from "@mui/material";
import ArrowBackRoundedIcon from "@mui/icons-material/ArrowBackRounded";
import RichParagraphs from "@/components/RichParagraphs";
import { useSkin } from "@/app/providers";

export default function LegalPage() {
  const t = useTranslations("landing.legal");
  const locale = useLocale();
  const { setSkin } = useSkin();
  const [text, setText] = useState<string | null>(null);
  const [family, setFamily] = useState<string | null>(null);
  const [imprint, setImprint] = useState<string[]>([]);
  const [email, setEmail] = useState("");
  const [operator, setOperator] = useState("");
  useEffect(() => { setSkin("default"); }, [setSkin]);
  useEffect(() => {
    fetch("/api/public/privacy").then((r) => r.json()).then((d: {
      textDe?: string; textEn?: string; familyDe?: string; familyEn?: string; operatorDe?: string; operatorEn?: string;
      imprint?: string[]; imprintEmail?: string;
    }) => {
      setText((locale === "en" ? d.textEn || d.textDe : d.textDe || d.textEn) ?? "");
      setFamily((locale === "en" ? d.familyEn || d.familyDe : d.familyDe || d.familyEn) ?? "");
      setOperator((locale === "en" ? d.operatorEn : d.operatorDe) ?? "");
      setImprint(d.imprint ?? []);
      setEmail(d.imprintEmail ?? "");
    }).catch(() => { setText(""); setFamily(""); });
  }, [locale]);

  return (
    <Box sx={{ minHeight: "100dvh", bgcolor: "background.default", color: "text.primary" }}>
      <Container maxWidth="md" sx={{ px: { xs: 2, sm: 3 }, py: { xs: 3, md: 5 } }}>
        <Button href="/" startIcon={<ArrowBackRoundedIcon />} sx={{ mb: 2 }}>{t("back")}</Button>
        <Typography component="h1" variant="h4" sx={{ fontWeight: 900, mb: 3 }}>{t("title")}</Typography>

        {(imprint.length > 0 || email) && (
          <Box component="section" id="impressum" data-testid="legal-imprint" sx={{ mb: 5 }}>
            <Typography component="h2" variant="h5" sx={{ fontWeight: 800, mb: 1 }}>{t("imprint")}</Typography>
            <Typography component="address" sx={{ fontStyle: "normal" }}>
              {imprint.map((line, i) => <span key={i}>{line}<br /></span>)}
              {email && <>{t("email")}: <MuiLink href={`mailto:${email}`}>{email}</MuiLink></>}
            </Typography>
          </Box>
        )}

        <Box component="section" id="datenschutz-webseite" data-testid="legal-privacy-website" sx={{ mb: 5 }}>
          <Typography component="h2" variant="h5" sx={{ fontWeight: 800, mb: 1 }}>{t("privacyWebsite")}</Typography>
          {text === null ? <Skeleton height={24} /> : (
            <RichParagraphs text={t("privacyWebsiteText", { operator }) + (email ? `\n\n${t("privacyWebsiteRights", { email })}` : "")} />
          )}
        </Box>

        <Box component="section" id="datenschutz" data-testid="legal-privacy">
          <Typography component="h2" variant="h5" sx={{ fontWeight: 800, mb: 1 }}>{t("privacyGame")}</Typography>
          {text === null ? (
            <Stack spacing={1}>{[0, 1, 2, 3].map((i) => <Skeleton key={i} height={24} />)}</Stack>
          ) : (
            <RichParagraphs text={text} />
          )}
        </Box>

        {family && (
          <Box component="section" id="datenschutz-family" data-testid="legal-privacy-family" sx={{ mt: 5 }}>
            <Typography component="h2" variant="h5" sx={{ fontWeight: 800, mb: 1 }}>{t("privacyFamily")}</Typography>
            <RichParagraphs text={family} />
          </Box>
        )}
      </Container>
    </Box>
  );
}
