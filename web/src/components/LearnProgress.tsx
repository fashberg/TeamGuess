"use client";
import { useEdition } from "@/lib/useEdition";
import { useTranslations } from "next-intl";
import { Box, Card, CardContent, LinearProgress, Stack, Typography } from "@mui/material";
import SchoolRoundedIcon from "@mui/icons-material/SchoolRounded";
import { useMyKnowledgeQuery } from "@/lib/api";
import type { KnowledgeFacet } from "@/lib/types";

// Order of attributes (tenure/spelling are omitted in the compact view)
const FACETS: KnowledgeFacet[] = ["face", "department", "title", "manager", "code",
  "parents", "partner", "kinship", "dates", "place", "profession", "pets", "name"]; // family facets (only present in family tenants)

/** Learning progress (learning trainer): only visible if the trainer is active for tenant and person. */
export default function LearnProgress() {
  const t = useTranslations("profile.learning");
  const edition = useEdition();
  const { data } = useMyKnowledgeQuery();
  if (!data?.active || !data.facets) return null;
  const face = data.facets.face;
  const rows = FACETS.filter((f) => (data.facets?.[f]?.total ?? 0) > 0);
  if (rows.length === 0) return null;
  return (
    <Card data-testid="learn-progress">
      <CardContent>
        <Stack direction="row" spacing={1} alignItems="center" sx={{ mb: 0.5 }}>
          <SchoolRoundedIcon color="primary" fontSize="small" />
          <Typography variant="h6">{t("title")}</Typography>
        </Stack>
        {face && <Typography variant="body2" sx={{ mb: 1.5 }}>{t("intro", { mastered: face.mastered, total: face.total, edition })}</Typography>}
        <Stack spacing={1.25}>
          {rows.map((f) => {
            const p = data.facets![f]!;
            return (
              <Box key={f} data-testid={`learn-facet-${f}`}>
                <Stack direction="row" justifyContent="space-between">
                  <Typography variant="body2">{t(`facets.${f}`)}</Typography>
                  <Typography variant="body2" color="text.secondary">{t("row", { mastered: p.mastered, total: p.total })}</Typography>
                </Stack>
                {/* dark: mastered, light: already seen */}
                <LinearProgress variant="buffer" value={p.total ? (100 * p.mastered) / p.total : 0}
                  valueBuffer={p.total ? (100 * p.seen) / p.total : 0} aria-label={t(`facets.${f}`)}
                  sx={{ height: 8, borderRadius: 4, mt: 0.5, "& .MuiLinearProgress-dashed": { display: "none" },
                    "& .MuiLinearProgress-bar": { borderRadius: 4 } }} />
              </Box>
            );
          })}
        </Stack>
        <Typography variant="caption" color="text.secondary" component="div" sx={{ mt: 1.5 }}>{t("hint")}</Typography>
      </CardContent>
    </Card>
  );
}
