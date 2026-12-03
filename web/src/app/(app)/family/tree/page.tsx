"use client";
// Family tree of the player (or ?root=<personId>, kept for old links) incl. socially linked families;
// ?select=<personId> opens it with that person selected and centred (link from the person page).
import { Suspense, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useTranslations } from "next-intl";
import { Alert, Box, CircularProgress, Collapse, IconButton, Portal, Stack, ToggleButton, ToggleButtonGroup, Typography, useMediaQuery, useTheme } from "@mui/material";
import ExpandMoreRoundedIcon from "@mui/icons-material/ExpandMoreRounded";
import ArrowBackRoundedIcon from "@mui/icons-material/ArrowBackRounded";
import ViewListRoundedIcon from "@mui/icons-material/ViewListRounded";
import AccountTreeRoundedIcon from "@mui/icons-material/AccountTreeRounded";
import { useMeQuery, useSettingsQuery } from "@/lib/api";
import { FamilyRangeBar } from "@/components/family/FamilyRadius";
import { useFamilyTreeQuery } from "@/lib/familyApi";
import { useEdition } from "@/lib/useEdition";
import { isAdminRole } from "@/lib/types";
import FamilyTreeView from "@/components/family/FamilyTreeView";
import { GedcomExportIconButton } from "@/components/family/GedcomExport";

function Tree() {
  const t = useTranslations("family");
  const params = useSearchParams();
  const root = params.get("root") ?? undefined;
  const select = params.get("select") ?? undefined;
  const edition = useEdition();
  const { data: me } = useMeQuery();
  const { data, isLoading, isError } = useFamilyTreeQuery(root, { skip: edition !== "family" });
  // visibility filter: the admin test starts at the tenant's default range when the filter is on
  const admin = isAdminRole(me?.user.role);
  const { data: settings } = useSettingsQuery(undefined, { skip: edition !== "family" || !admin });
  const visDefault = settings?.familyVisibility?.enabled ? settings.familyVisibility.default : undefined;
  // phones: zooming in collapses the header (title + range bar) for more room; the handle brings it back
  const phone = useMediaQuery(useTheme().breakpoints.down("sm"));
  const [collapsed, setCollapsed] = useState(false);
  const [egg, setEgg] = useState(false); // the tree's easter egg runs: header slides away (no layout change)
  if (edition !== "family") return <Alert severity="info">{t("onlyFamily")}</Alert>;
  // Full screen: covers the whole browser area incl. app bar and bottom navigation (back arrow → family list).
  // Portal to <body> + background inherited from it: skins with a transparent background.default paint the page on
  // <body> (gradient, ruled paper), so the page itself would let the app bar shine through.
  return (
    <Portal>
    <Box data-testid="family-tree-page" sx={{ position: "fixed", inset: 0, zIndex: 1250, background: "inherit", display: "flex", flexDirection: "column",
      pt: "env(safe-area-inset-top)", pb: "env(safe-area-inset-bottom)" }}>
      <Collapse in={!collapsed} data-testid="tree-header" data-collapsed={collapsed ? "true" : "false"}
        sx={{ transition: "transform .4s ease, opacity .4s ease", ...(egg ? { transform: "translateY(-110%)", opacity: 0, pointerEvents: "none" } : {}) }}>
      <Stack direction="row" spacing={1} sx={{ alignItems: "center", px: 1, py: 1 }}>
        <IconButton component={Link} href="/family" aria-label={t("list")} data-testid="tree-back"><ArrowBackRoundedIcon /></IconButton>
        <Box sx={{ flex: 1, minWidth: 0 }}>
          <Typography variant="h6" sx={{ fontWeight: 800, lineHeight: 1.2 }}>{t("tree")}</Typography>
          <Typography variant="caption" color="text.secondary" component="div" sx={{ lineHeight: 1.3 }}>{t("treeHint")}</Typography>
        </Box>
        <ToggleButtonGroup size="small" exclusive value="tree">
          <ToggleButton value="list" component={Link} href="/family" aria-label={t("list")} data-testid="to-list"><ViewListRoundedIcon fontSize="small" /></ToggleButton>
          <ToggleButton value="tree" aria-label={t("tree")}><AccountTreeRoundedIcon fontSize="small" /></ToggleButton>
        </ToggleButtonGroup>
        <GedcomExportIconButton />
      </Stack>
      {/* persons outside the player's range (visibility filter) */}
      <FamilyRangeBar hiddenCount={data?.hiddenCount ?? 0} hiddenByRadius={data?.hiddenByRadius} sx={{ mx: 1, mb: 1 }} />
      </Collapse>
      {collapsed && (
        <IconButton size="small" onClick={() => setCollapsed(false)} aria-label={t("treeShowHeader")} data-testid="tree-header-expand"
          sx={{ alignSelf: "center", py: 0, borderRadius: 2 }}><ExpandMoreRoundedIcon /></IconButton>
      )}
      {isLoading && <CircularProgress sx={{ alignSelf: "center", mt: 4 }} />}
      {isError && <Alert severity="error" sx={{ mx: 2 }}>{t("loadError")}</Alert>}
      {data && data.nodes.length === 0 && <Alert severity="info" sx={{ mx: 2 }}>{t("emptyFamily")}</Alert>}
      {data && data.nodes.length > 0 && <FamilyTreeView tree={data} meId={me?.family?.personId} root={root} initialSelect={select} fill visibilityTest={admin} visibilityDefault={visDefault}
        onZoomIn={phone ? () => setCollapsed(true) : undefined} onEgg={setEgg}
        storageKey={me ? `${me.tenant.slug}:${me.user.id}:${root ?? "me"}` : undefined} />}
    </Box>
    </Portal>
  );
}

export default function FamilyTreePage() {
  return <Suspense fallback={<CircularProgress />}><Tree /></Suspense>;
}
