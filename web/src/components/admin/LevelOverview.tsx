"use client";
// Automatic questions by level: question types, shares, conditions and overall stats.
import { useLocale, useTranslations } from "next-intl";
import { Box, Card, CardContent, Chip, LinearProgress, Stack, Tooltip, Typography } from "@mui/material";
import { useAdminAutogenOverviewQuery } from "@/lib/api";
import type { TemplateStats } from "@/lib/types";

const pct = (n: number, d: number) => (d ? Math.round((n / d) * 100) : 0);

function StatsLine({ s }: { s: TemplateStats }) {
  const t = useTranslations("admin");
  const locale = useLocale();
  return (
    <Typography variant="caption" color="text.secondary">
      {t("statPlays", { count: s.plays.toLocaleString(locale) })} · {t("statAccuracy", { value: pct(s.correct, s.plays) })} ·{" "}
      {t("statSkips", { value: pct(s.skips, s.plays + s.skips) })}{s.disabled > 0 && ` · ${t("statDisabled", { count: s.disabled })}`}
    </Typography>
  );
}

export default function LevelOverview({ tenant }: { tenant?: string }) {
  const t = useTranslations("admin");
  const locale = useLocale();
  const { data } = useAdminAutogenOverviewQuery({ tenant });
  if (!data) return <LinearProgress />;
  const total = data.total;
  return (
    <Stack spacing={2} data-testid="level-overview">
      <Card>
        <CardContent>
          <Typography variant="h6">{t("autogenTotal")}</Typography>
          <Box sx={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(120px, 1fr))", gap: 1.5, mt: 1 }}>
            {[
              { label: t("autogenPeople"), value: data.people.toLocaleString(locale) },
              { label: t("autogenPlays"), value: total.plays.toLocaleString(locale) },
              { label: t("autogenAccuracy"), value: `${pct(total.correct, total.plays)} %` },
              { label: t("autogenSkipRate"), value: `${pct(total.skips, total.plays + total.skips)} %` },
              { label: t("autogenSpecialPlays"), value: data.special.plays.toLocaleString(locale) },
            ].map((x) => (
              <Box key={x.label}>
                <Typography variant="h5">{x.value}</Typography>
                <Typography variant="caption" color="text.secondary">{x.label}</Typography>
              </Box>
            ))}
          </Box>
          <Typography variant="body2" color="text.secondary" sx={{ mt: 1.5 }}>
            {t("autogenMixHint", { easier: Math.round(data.easierShare * 100), special: Math.round(data.specialShare * 100), specials: data.specialsActive })}
          </Typography>
        </CardContent>
      </Card>

      {data.tiers.map((tier) => (
        <Card key={tier.tier} data-testid={`tier-${tier.tier}`}>
          <CardContent>
            <Stack direction="row" spacing={1} sx={{ alignItems: "baseline", mb: 1 }}>
              <Typography variant="h6">
                {tier.toLevel ? t("levelRange", { from: tier.fromLevel, to: tier.toLevel }) : t("levelFrom", { from: tier.fromLevel })}
              </Typography>
              <Typography variant="caption" color="text.secondary">{t("tierLabel", { tier: tier.tier })}</Typography>
            </Stack>
            <Typography variant="body2" color="text.secondary" sx={{ mb: 1 }} data-testid={`tier-distance-${tier.tier}`}>
              {tier.distance.hi
                ? t("distanceBand", { lo: tier.distance.lo.toLocaleString(locale), hi: tier.distance.hi.toLocaleString(locale), share: Math.round(tier.distance.share * 100) })
                : t("distanceBandOpen", { lo: tier.distance.lo.toLocaleString(locale), share: Math.round(tier.distance.share * 100) })}
            </Typography>
            <Stack spacing={1}>
              {tier.templates.map((x) => {
                const isNew = x.minTier === tier.tier;
                return (
                  <Box key={x.key} data-testid={`tpl-${x.key}`}
                    sx={{ p: 1.25, borderRadius: 2, border: 1, borderColor: isNew ? "primary.main" : "divider", opacity: x.inactive ? 0.6 : 1 }}>
                    <Stack direction="row" spacing={1} sx={{ alignItems: "center", flexWrap: "wrap", rowGap: 0.5 }}>
                      <Typography sx={{ fontWeight: 700, flex: 1, minWidth: 180 }}>{t.has(`templates.${x.key}`) ? t(`templates.${x.key}`) : x.key}</Typography>
                      {isNew && tier.tier > 1 && <Chip size="small" color="primary" label={t("tierNew")} />}
                      {x.minLevel && <Chip size="small" variant="outlined" color="primary" label={t("fromLevel", { level: x.minLevel })} />}
                      {x.inactive && <Tooltip title={t("templateInactiveHint")}><Chip size="small" label={t("templateInactive")} /></Tooltip>}
                      <Tooltip title={t("shareHint")}>
                        <Chip size="small" variant="outlined" label={`${Math.round(x.share * 100)} %`} />
                      </Tooltip>
                    </Stack>
                    <LinearProgress variant="determinate" value={x.share * 100} sx={{ height: 4, borderRadius: 2, my: 0.75 }} />
                    <Stack direction="row" spacing={0.5} sx={{ flexWrap: "wrap", rowGap: 0.5, mb: 0.5 }}>
                      {x.condition.split(",").filter(Boolean).map((c) => (
                        <Chip key={c} size="small" label={t.has(`conditions.${c}`) ? t(`conditions.${c}`) : c} sx={{ height: 20, fontSize: 11 }} />
                      ))}
                      <Chip size="small" label={t("eligible", { count: x.eligible })} sx={{ height: 20, fontSize: 11 }} />
                    </Stack>
                    <StatsLine s={x} />
                  </Box>
                );
              })}
            </Stack>
          </CardContent>
        </Card>
      ))}
    </Stack>
  );
}
