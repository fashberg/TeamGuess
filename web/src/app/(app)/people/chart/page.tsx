"use client";
// Org chart of the company (full screen, like the family tree); ?select=<userId> selects and centres that person
// (tree icon on profiles and in people lists). Family tenants: their family tree instead. The company (skin logo, else
// its name) sits on top as the virtual root and links to the company page (/people).
import { Suspense, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useTranslations } from "next-intl";
import { Alert, Box, CircularProgress, IconButton, Stack, Typography } from "@mui/material";
import ArrowBackRoundedIcon from "@mui/icons-material/ArrowBackRounded";
import { isRateLimited, useMeQuery } from "@/lib/api";
import { useOrgChartQuery } from "@/lib/orgChartApi";
import { useEdition } from "@/lib/useEdition";
import OrgChartView from "@/components/orgchart/OrgChartView";
import { useSkin } from "@/app/providers";

function Chart() {
  const t = useTranslations("orgchart");
  const tc = useTranslations("common");
  const params = useSearchParams();
  const select = params.get("select") ?? undefined;
  const router = useRouter();
  const edition = useEdition();
  const [egg, setEgg] = useState(false); // the chart's easter egg runs: header slides away
  const { data: me } = useMeQuery();
  const { skin, brand } = useSkin(); // company skin: the brand logo is the root node
  const { data, isLoading, isError, error } = useOrgChartQuery(undefined, { skip: !me || edition !== "company" });
  useEffect(() => { if (me && edition === "family") router.replace("/family/tree"); }, [me, edition, router]);
  return (
    <Box data-testid="org-chart-page" sx={{ position: "fixed", inset: 0, zIndex: 1250, bgcolor: "background.default", display: "flex", flexDirection: "column",
      pt: "env(safe-area-inset-top)", pb: "env(safe-area-inset-bottom)" }}>
      <Stack direction="row" spacing={1} data-testid="org-header" sx={{ alignItems: "center", px: 1, py: 1, transition: "transform .4s ease, opacity .4s ease",
        ...(egg ? { transform: "translateY(-110%)", opacity: 0, pointerEvents: "none" } : {}) }}>
        <IconButton component={Link} href="/people" aria-label={tc("back")} data-testid="org-back"
          onClick={(e: React.MouseEvent) => { if (window.history.length > 1) { e.preventDefault(); window.history.back(); } }}><ArrowBackRoundedIcon /></IconButton>
        <Box sx={{ flex: 1, minWidth: 0 }}>
          <Typography variant="h6" sx={{ fontWeight: 800, lineHeight: 1.2 }}>{t("title")}</Typography>
          <Typography variant="caption" color="text.secondary" component="div" sx={{ lineHeight: 1.3 }}>{t("hint")}</Typography>
        </Box>
      </Stack>
      {isLoading && <CircularProgress sx={{ alignSelf: "center", mt: 4 }} />}
      {isError && <Alert severity={isRateLimited(error) ? "warning" : "error"} sx={{ mx: 2 }}>{isRateLimited(error) ? tc("lookupLimited") : t("loadError")}</Alert>}
      {data && data.people.length === 0 && <Alert severity="info" sx={{ mx: 2 }}>{t("empty")}</Alert>}
      {data && data.people.length > 0 && <OrgChartView people={data.people} meId={me?.user.id} initialSelect={select} fill
        storageKey={me ? `${me.tenant.slug}:${me.user.id}` : undefined}
        onEgg={setEgg}
        company={me ? { name: me.tenant.name, logo: skin === "company" ? brand?.logo : undefined } : undefined} />}
    </Box>
  );
}

export default function OrgChartPage() {
  return <Suspense fallback={<CircularProgress />}><Chart /></Suspense>;
}
