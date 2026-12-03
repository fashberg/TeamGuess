"use client";
// Admin test of the visibility filter for multi-branch families (docs/multifamily.md; active per tenant switch):
// radius slider 1..10 (kinship steps or plain graph hops); for the selected person the tree dims everyone they
// would not see and this panel lists the visible persons by distance plus the "created by"/"invited by" anchors
// (always visible, removable only by admins).
import { useLocale, useTranslations } from "next-intl";
import { Box, Chip, CircularProgress, IconButton, Paper, Slider, Stack, Switch, ToggleButton, ToggleButtonGroup, Tooltip, Typography } from "@mui/material";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import LinkOffRoundedIcon from "@mui/icons-material/LinkOffRounded";
import RestoreRoundedIcon from "@mui/icons-material/RestoreRounded";
import { useSetFamilyAnchorMutation } from "@/lib/familyApi";
import type { FamilyVisibility } from "@/lib/types";
import { kinLabel, nameWithCross } from "./common";

export interface VisibilityTestState { enabled: boolean; radius: number; metric: "kinship" | "hops"; show: "all" | "filtered" }

export default function VisibilityTestPanel({ state, onChange, data, loading, selName, onSelect, onClose }: {
  state: VisibilityTestState; onChange: (s: VisibilityTestState) => void; data?: FamilyVisibility; loading: boolean;
  selName?: string; onSelect: (id: string) => void; onClose: () => void;
}) {
  const t = useTranslations("family.visTest");
  const locale = useLocale();
  const [setAnchor, { isLoading: saving }] = useSetFamilyAnchorMutation();
  // visible persons grouped by distance (null = only visible through an anchor)
  const groups = new Map<number | null, FamilyVisibility["persons"]>();
  for (const p of data?.persons ?? []) groups.set(p.dist, [...(groups.get(p.dist) ?? []), p]);
  return (
    <Paper data-tree-ui elevation={4} data-testid="vis-test"
      sx={{ position: "absolute", left: 8, top: 8, width: 320, maxWidth: "calc(100% - 72px)", maxHeight: "calc(100% - 140px)",
        overflow: "auto", borderRadius: 0.75, p: 1.5, touchAction: "auto", userSelect: "text", cursor: "default" }}>
      <Stack direction="row" sx={{ alignItems: "center" }}>
        <Typography variant="subtitle2" sx={{ fontWeight: 800, flex: 1 }}>{t("title")}</Typography>
        <IconButton size="small" onClick={onClose} aria-label={t("close")} sx={{ mr: -0.5 }}><CloseRoundedIcon fontSize="small" /></IconButton>
      </Stack>
      <Typography variant="caption" color="text.secondary" component="div" sx={{ mb: 0.5 }}>{t("hint")}</Typography>
      <Stack direction="row" sx={{ alignItems: "center" }}>
        <Switch size="small" checked={state.enabled} onChange={(e) => onChange({ ...state, enabled: e.target.checked })}
          slotProps={{ input: { "aria-label": t("enable") } }} data-testid="vis-test-enable" />
        <Typography variant="body2" sx={{ fontWeight: 600 }}>{t("enable")}</Typography>
      </Stack>
      {state.enabled && (
        <>
          <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", px: 1 }}>
            <Slider size="small" min={1} max={10} step={1} marks value={state.radius} valueLabelDisplay="auto"
              onChange={(_, v) => onChange({ ...state, radius: v as number })} aria-label={t("radius")} data-testid="vis-test-radius" />
            <Typography variant="body2" sx={{ fontWeight: 800, minWidth: 18, textAlign: "right" }}>{state.radius}</Typography>
          </Stack>
          <ToggleButtonGroup size="small" exclusive fullWidth value={state.show} sx={{ mb: 0.75 }} data-testid="vis-test-show"
            onChange={(_, v) => v && onChange({ ...state, show: v })}>
            <ToggleButton value="all" sx={{ textTransform: "none", py: 0.25 }} data-testid="vis-test-show-all">{t("showAll")}</ToggleButton>
            <ToggleButton value="filtered" sx={{ textTransform: "none", py: 0.25 }} data-testid="vis-test-show-filtered">{t("showFiltered")}</ToggleButton>
          </ToggleButtonGroup>
          <ToggleButtonGroup size="small" exclusive fullWidth value={state.metric} sx={{ mb: 0.5 }}
            onChange={(_, v) => v && onChange({ ...state, metric: v })}>
            <ToggleButton value="kinship" sx={{ textTransform: "none", py: 0.25 }}>{t("metricKinship")}</ToggleButton>
            <ToggleButton value="hops" sx={{ textTransform: "none", py: 0.25 }}>{t("metricHops")}</ToggleButton>
          </ToggleButtonGroup>
          <Typography variant="caption" color="text.secondary" component="div">
            {state.metric === "kinship" ? t("metricKinshipHint") : t("metricHopsHint")}</Typography>
          {!selName && <Typography variant="body2" color="text.secondary" sx={{ mt: 1 }}>{t("pick")}</Typography>}
          {selName && (
            <Box sx={{ mt: 1 }} data-testid="vis-test-result">
              <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
                <Typography variant="body2" sx={{ fontWeight: 700, flex: 1 }}>
                  {data ? t("sees", { name: selName, count: data.persons.length }) : selName}</Typography>
                {loading && <CircularProgress size={14} />}
              </Stack>
              {data && (
                <>
                  {[...groups.entries()].map(([d, list]) => (
                    <Box key={d ?? "anchor"} sx={{ mt: 0.75 }}>
                      <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 700 }}>
                        {d === null ? t("onlyAnchor") : t("dist", { n: d })}</Typography>
                      {list.map((p) => (
                        <Typography key={p.id} variant="body2" onClick={() => onSelect(p.id)} data-testid="vis-test-person"
                          sx={{ cursor: "pointer", lineHeight: 1.45, "&:hover": { textDecoration: "underline" } }}>
                          {nameWithCross(p.name, p.deceased)}
                          {p.rel && <Box component="span" sx={{ color: "text.secondary" }}> · {kinLabel(p.rel, locale, true)}</Box>}
                          {p.anchored && <Box component="span" title={t("anchoredHint")}> ⚓</Box>}
                        </Typography>
                      ))}
                    </Box>
                  ))}
                  <Typography variant="caption" color="text.secondary" component="div" sx={{ mt: 0.75 }}>{t("hidden", { count: data.hidden })}</Typography>
                  <Typography variant="caption" sx={{ fontWeight: 700, display: "block", mt: 1 }}>{t("anchors")}</Typography>
                  {data.anchors.length === 0 && <Typography variant="caption" color="text.secondary" component="div">{t("noAnchors")}</Typography>}
                  {data.anchors.map((a) => (
                    <Stack key={a.id} direction="row" spacing={0.5} sx={{ alignItems: "center" }} data-testid="vis-test-anchor">
                      <Typography variant="body2" sx={{ flex: 1, minWidth: 0, ...(a.removed ? { textDecoration: "line-through", color: "text.disabled" } : {}) }}>
                        {t(`anchor_${a.kind}_${a.direction}`, { name: a.name || "?" })}
                      </Typography>
                      {a.removed && <Chip size="small" label={t("removed")} />}
                      <Tooltip title={a.removed ? t("restore") : t("remove")}>
                        <span>
                          <IconButton size="small" disabled={saving} onClick={() => setAnchor({ id: a.id, removed: !a.removed })}
                            aria-label={a.removed ? t("restore") : t("remove")}>
                            {a.removed ? <RestoreRoundedIcon fontSize="small" /> : <LinkOffRoundedIcon fontSize="small" />}
                          </IconButton>
                        </span>
                      </Tooltip>
                    </Stack>
                  ))}
                </>
              )}
            </Box>
          )}
        </>
      )}
    </Paper>
  );
}
