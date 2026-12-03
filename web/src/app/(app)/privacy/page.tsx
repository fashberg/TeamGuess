"use client";
// Privacy: the player's own choices first (opt-out, learning coach in the settings), then the tenant's privacy notice.
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import { Box, Card, CardActionArea, CardContent, CircularProgress, Stack, Typography } from "@mui/material";
import SchoolRoundedIcon from "@mui/icons-material/SchoolRounded";
import RichParagraphs from "@/components/RichParagraphs";
import OptOutSetting from "@/components/OptOutSetting";
import { usePrivacyQuery } from "@/lib/privacyApi";
import { useMeQuery } from "@/lib/api";
import { gradientText } from "@/theme";

export default function PrivacyPage() {
  const t = useTranslations("privacyPage");
  const ts = useTranslations("settings");
  const locale = useLocale();
  const { data: me } = useMeQuery();
  const { data: privacy, isLoading } = usePrivacyQuery();
  // preferred language, otherwise the other one (if only one version is maintained)
  const text = privacy ? (locale === "en" ? privacy.textEn || privacy.textDe : privacy.textDe || privacy.textEn) : "";

  return (
    <Stack spacing={2} data-testid="privacy-page">
      <Box>
        <Typography variant="h4" sx={{ fontWeight: 800, ...gradientText }}>{t("title")}</Typography>
        <Typography color="text.secondary">{t("intro")}</Typography>
      </Box>
      {me && !me.user.guest && (
        <Card data-testid="privacy-optout">
          <CardContent>
            <Typography variant="h6" sx={{ mb: 1 }}>{t("optOutTitle")}</Typography>
            <OptOutSetting />
          </CardContent>
        </Card>
      )}
      {me && !me.user.guest && me.learnTrainer?.tenant !== false && (
        <Card data-testid="privacy-learn-trainer">
          <CardActionArea component={Link} href="/settings#learn-trainer">
            <CardContent sx={{ display: "flex", alignItems: "center", gap: 1.5 }}>
              <SchoolRoundedIcon color="primary" />
              <Box sx={{ flex: 1 }}>
                <Typography variant="h6">{ts("learnTrainer")}</Typography>
                <Typography variant="body2" color="text.secondary">{t("learnTrainerLink")}</Typography>
              </Box>
              <Typography color="text.secondary">→</Typography>
            </CardContent>
          </CardActionArea>
        </Card>
      )}
      <Card>
        <CardContent data-testid="privacy-text">
          {isLoading ? <CircularProgress /> : <RichParagraphs text={text} skipHeading={t("title")} />}
        </CardContent>
      </Card>
    </Stack>
  );
}
