"use client";
// Family list (family tenants; replaces the company directory screens): search, grouped by generation, by household
// ("Familie <surname>") or by kinship distance (steps from the viewer; choice persisted per user), pets attached to their owners, FAB "+" → add person.
import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import {
  Alert, Box, Button, Card, Chip, CircularProgress, Fab, InputAdornment, List, ListItemAvatar, ListItemButton, ListItemText, ListSubheader, Stack,
  TextField, ToggleButton, ToggleButtonGroup, Typography,
} from "@mui/material";
import AddRoundedIcon from "@mui/icons-material/AddRounded";
import SearchRoundedIcon from "@mui/icons-material/SearchRounded";
import ViewListRoundedIcon from "@mui/icons-material/ViewListRounded";
import AccountTreeRoundedIcon from "@mui/icons-material/AccountTreeRounded";
import PetsRoundedIcon from "@mui/icons-material/PetsRounded";
import { useMeQuery, useSettingsQuery } from "@/lib/api";
import { useFamilyPersonsQuery, useFamilyTreeQuery } from "@/lib/familyApi";
import { FamilyClaimPendingNotice, FamilyRangeBar } from "@/components/family/FamilyRadius";
import { useEdition } from "@/lib/useEdition";
import type { FamilyPersonRow } from "@/lib/types";
import PersonAvatar from "@/components/PersonAvatar";
import AddPersonDialog from "@/components/family/AddPersonDialog";
import { Dots, KinshipChip, lifeSpan, nameWithCross } from "@/components/family/common";
import { useDesktopFocus } from "@/lib/useDesktopFocus";
import { InvitableRelativesCard } from "@/components/family/InviteRelative";

const norm = (s: string) => s.toLowerCase().normalize("NFD").replace(/[̀-ͯ]/g, "");

type GroupBy = "generation" | "household" | "distance";
const GROUP_KEY = "tg_family_group:";
function loadGroupBy(userId: string): GroupBy | null {
  try { const v = localStorage.getItem(GROUP_KEY + userId); return v === "generation" || v === "household" || v === "distance" ? v : null; } catch { return null; }
}
function saveGroupBy(userId: string, v: GroupBy) {
  try { localStorage.setItem(GROUP_KEY + userId, v); } catch { /* storage unavailable: choice lasts for this visit */ }
}
const byBirth = (a: FamilyPersonRow, b: FamilyPersonRow) => (a.birthYear ?? 9999) - (b.birthYear ?? 9999) || a.displayName.localeCompare(b.displayName);

/** Household sections: the viewer's own household first, then alphabetically; members head, partner (same generation
 *  as the head), then by birth year. Persons without a household come last (id ""). Duplicate surnames get the heads'
 *  first names as a hint so the sections stay distinguishable. */
function householdGroups(persons: FamilyPersonRow[], myId: string | null | undefined) {
  const map = new Map<string, FamilyPersonRow[]>();
  persons.forEach((p) => { const k = p.household?.id ?? ""; map.set(k, [...(map.get(k) ?? []), p]); });
  const all = [...map.entries()].map(([id, list]) => {
    const head = list.find((p) => p.household?.head);
    const hg = head?.generation;
    const rank = (p: FamilyPersonRow) => (p === head ? 0 : hg != null && p.generation === hg ? 1 : 2);
    list.sort((a, b) => rank(a) - rank(b) || byBirth(a, b));
    return { id, surname: list.find((p) => p.household)?.household?.surname.trim() ?? "", head, list, mine: !!myId && list.some((p) => p.id === myId) };
  });
  const dup = new Map<string, number>();
  all.forEach((g) => { if (g.id) dup.set(g.surname, (dup.get(g.surname) ?? 0) + 1); });
  return all.map((g) => ({ ...g, hint: g.id && (dup.get(g.surname) ?? 0) > 1 ? (g.head ?? g.list[0]).displayName.split(" ")[0] : "" }))
    .sort((a, b) => Number(!a.id) - Number(!b.id) || Number(b.mine) - Number(a.mine) || Number(!a.surname) - Number(!b.surname)
      || a.surname.localeCompare(b.surname) || a.hint.localeCompare(b.hint));
}

export default function FamilyPage() {
  const t = useTranslations("family");
  const edition = useEdition();
  const router = useRouter();
  const { data: me } = useMeQuery();
  const { data, isLoading, isError } = useFamilyPersonsQuery(undefined, { skip: edition !== "family" });
  const [q, setQ] = useState("");
  const searchRef = useDesktopFocus(); // desktop: ready to type right away
  const [add, setAdd] = useState(false);
  const [groupBy, setGroupBy] = useState<GroupBy>("generation");
  const userId = me?.user.id;
  useEffect(() => { if (userId) { const v = loadGroupBy(userId); if (v) setGroupBy(v); } }, [userId]);
  const changeGroupBy = (v: GroupBy | null) => { if (!v) return; setGroupBy(v); if (userId) saveGroupBy(userId, v); };
  const canAdd = !!me?.family?.canContribute && !me.user.guest;
  // visibility filter on: players see their range (admins always see everyone)
  const { data: settings } = useSettingsQuery(undefined, { skip: edition !== "family" || !me || !!me.user.guest });
  const fv = me ? settings?.familyVisibility ?? null : null; // admins play within their range too
  const { data: tree } = useFamilyTreeQuery(undefined, { skip: !fv }); // hidden persons per range step (slider)

  const myPersonId = me?.family?.personId;
  const { groups, households, distances, petsByOwner, petHits } = useMemo(() => {
    const all = data?.persons ?? [];
    const nq = norm(q.trim());
    const match = (p: FamilyPersonRow) => !nq || norm(p.displayName).includes(nq);
    const pets = all.filter((p) => p.kind === "pet");
    const byOwner = new Map<string, FamilyPersonRow[]>();
    pets.forEach((p) => p.owners?.forEach((o) => byOwner.set(o.id, [...(byOwner.get(o.id) ?? []), p])));
    const persons = all.filter((p) => p.kind === "person" && match(p));
    const gens = new Map<number, FamilyPersonRow[]>();
    persons.forEach((p) => { const g = p.generation ?? -1; gens.set(g, [...(gens.get(g) ?? []), p]); });
    const sorted = [...gens.entries()].sort(([a], [b]) => (a < 0 ? 1 : b < 0 ? -1 : a - b))
      .map(([g, list]) => [g, [...list].sort(byBirth)] as const);
    // kinship distance: the viewer (0) first, then by steps; unrelated / unknown last; inside by generation and birth
    const steps = (p: FamilyPersonRow) => (p.id === myPersonId ? 0 : p.kinship?.steps ?? -1);
    const dist = new Map<number, FamilyPersonRow[]>();
    persons.forEach((p) => { const k = steps(p); dist.set(k, [...(dist.get(k) ?? []), p]); });
    const distances = [...dist.entries()].sort(([a], [b]) => (a < 0 ? 1 : b < 0 ? -1 : a - b))
      .map(([k, list]) => [k, [...list].sort((a, b) => (a.generation ?? 99) - (b.generation ?? 99) || byBirth(a, b))] as const);
    return { groups: sorted, households: householdGroups(persons, myPersonId), distances, petsByOwner: byOwner, petHits: nq ? pets.filter(match) : [] };
  }, [data, q, myPersonId]);

  if (edition !== "family") return <Alert severity="info">{t("onlyFamily")}</Alert>;

  const row = (p: FamilyPersonRow) => (
    <ListItemButton key={p.id} onClick={() => router.push(`/family/${p.id}`)} data-testid="family-row" sx={{ gap: 0.5, alignItems: "flex-start" }}>
      <ListItemAvatar sx={{ mt: 0.5 }}><PersonAvatar name={p.displayName} photo={p.photo} size={44} sx={p.deceased ? { filter: "grayscale(1)" } : undefined} /></ListItemAvatar>
      <ListItemText disableTypography
        primary={<Stack direction="row" spacing={1} sx={{ alignItems: "center", flexWrap: "wrap", rowGap: 0.5 }}>
          <Typography sx={{ fontWeight: p.id === me?.family?.personId ? 800 : 600 }}>
            {nameWithCross(p.displayName, p.deceased)}{p.kind === "pet" && <PetsRoundedIcon sx={{ fontSize: 15, ml: 0.5, verticalAlign: "-2px" }} />}
          </Typography>
          {p.id === me?.family?.personId ? <Chip size="small" label={t("you")} sx={{ height: 20 }} /> : <KinshipChip kinship={p.kinship} />}
          <Dots count={p.missing?.length ?? 0} />
        </Stack>}
        secondary={<Box>
          <Typography variant="caption" color="text.secondary" component="div">
            {p.kind === "pet" ? [p.species, p.owners?.length ? t("petOf", { names: p.owners.map((o) => o.name.split(" ")[0]).join(", ") }) : ""].filter(Boolean).join(" · ") : lifeSpan(p)}
          </Typography>
          {(petsByOwner.get(p.id)?.length ?? 0) > 0 && (
            <Stack direction="row" spacing={0.5} sx={{ mt: 0.5, flexWrap: "wrap", rowGap: 0.5 }}>
              {petsByOwner.get(p.id)!.map((pet) => (
                <Chip key={pet.id} size="small" icon={<PetsRoundedIcon />} label={pet.displayName} component={Link} href={`/family/${pet.id}`} clickable
                  onClick={(e: React.MouseEvent) => e.stopPropagation()} sx={{ height: 22 }} data-testid="pet-chip" />
              ))}
            </Stack>
          )}
        </Box>} />
    </ListItemButton>
  );

  return (
    <Stack spacing={2} data-testid="family-list" sx={{ pb: 8 }}>
      <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
        <Typography variant="h4" sx={{ flex: 1 }}>{t("title")}</Typography>
        <ToggleButtonGroup size="small" exclusive value="list">
          <ToggleButton value="list" aria-label={t("list")}><ViewListRoundedIcon fontSize="small" /></ToggleButton>
          <ToggleButton value="tree" component={Link} href="/family/tree" aria-label={t("tree")} data-testid="to-tree"><AccountTreeRoundedIcon fontSize="small" /></ToggleButton>
        </ToggleButtonGroup>
      </Stack>
      <Card variant="outlined" sx={{ p: 1.5 }} data-testid="family-actions">
        <Stack direction={{ xs: "column", sm: "row" }} spacing={1}>
          <Button component={Link} href="/family/tree" variant="contained" fullWidth startIcon={<AccountTreeRoundedIcon />}
            data-testid="family-show-tree">{t("showTree")}</Button>
          {canAdd && <Button variant="outlined" fullWidth startIcon={<AddRoundedIcon />} onClick={() => setAdd(true)}
            data-testid="family-add-missing">{t("addMissing")}</Button>}
        </Stack>
      </Card>
      <FamilyClaimPendingNotice />
      {/* range slider (visibility filter) with what it means for the game */}
      {fv && tree && <FamilyRangeBar hiddenCount={tree.hiddenCount ?? 0} hiddenByRadius={tree.hiddenByRadius}
        playHint={tree.nodes.filter((n) => n.kind !== "pet").length} inPlay={tree.nodes.filter((n) => n.kind !== "pet").length} />}
      <TextField size="small" placeholder={t("search")} value={q} onChange={(e) => setQ(e.target.value)} inputRef={searchRef}
        slotProps={{ input: { startAdornment: <InputAdornment position="start"><SearchRoundedIcon fontSize="small" /></InputAdornment> },
          htmlInput: { "data-testid": "family-search" } }} />
      <ToggleButtonGroup size="small" exclusive color="primary" value={groupBy} onChange={(_, v: GroupBy | null) => changeGroupBy(v)}
        aria-label={t("groupByLabel")} data-testid="family-group-by" sx={{ alignSelf: "flex-start" }}>
        <ToggleButton value="generation" data-testid="group-by-generation" sx={{ textTransform: "none", fontWeight: 700, px: 1.5 }}>{t("groupByGeneration")}</ToggleButton>
        <ToggleButton value="household" data-testid="group-by-household" sx={{ textTransform: "none", fontWeight: 700, px: 1.5 }}>{t("groupByHousehold")}</ToggleButton>
        <ToggleButton value="distance" data-testid="group-by-distance" sx={{ textTransform: "none", fontWeight: 700, px: 1.5 }}>{t("groupByDistance")}</ToggleButton>
      </ToggleButtonGroup>
      {isLoading && <CircularProgress sx={{ alignSelf: "center" }} />}
      {isError && <Alert severity="error">{t("loadError")}</Alert>}
      {data && (
        <Card>
          <List disablePadding>
            {groupBy === "generation" ? groups.flatMap(([g, list]) => [
              <ListSubheader key={`h${g}`} sx={{ lineHeight: "36px", bgcolor: "background.paper" }} data-testid="family-group-header">
                {g < 0 ? t("generationUnknown") : t("generation", { n: g + 1 })} · {list.length}
              </ListSubheader>,
              ...list.map(row),
            ]) : groupBy === "distance" ? distances.flatMap(([k, list]) => [
              <ListSubheader key={`d${k}`} sx={{ lineHeight: "36px", bgcolor: "background.paper" }} data-testid="family-group-header">
                {k < 0 ? t("distanceUnknown") : k === 0 ? t("you") : t("distance", { n: k })} · {list.length}
              </ListSubheader>,
              ...list.map(row),
            ]) : households.flatMap((h) => [
              <ListSubheader key={`hh${h.id}`} sx={{ lineHeight: "36px", bgcolor: "background.paper" }} data-testid="family-group-header">
                {!h.id ? t("householdNone") : h.surname ? t("householdName", { name: h.surname }) : t("householdUnnamed")}
                {h.hint ? ` (${h.hint})` : ""} · {h.list.length}
              </ListSubheader>,
              ...h.list.map(row),
            ])}
            {petHits.length > 0 && <ListSubheader sx={{ lineHeight: "36px" }}>{t("groups.pets")}</ListSubheader>}
            {petHits.map(row)}
            {groups.length === 0 && petHits.length === 0 && <Typography sx={{ p: 2 }} color="text.secondary">{q ? t("noMatch") : t("emptyFamily")}</Typography>}
          </List>
        </Card>
      )}
      {/* "Wen kannst du einladen?" – relatives within 2 steps without a login (hidden when there is nobody) */}
      {!q && <InvitableRelativesCard  />}
      {canAdd && (
        <Fab color="primary" aria-label={t("addPersonShort")} onClick={() => setAdd(true)} data-testid="family-fab"
          sx={{ position: "fixed", right: 20, bottom: "calc(88px + env(safe-area-inset-bottom))", zIndex: (th) => th.zIndex.appBar }}>
          <AddRoundedIcon />
        </Fab>
      )}
      {add && <AddPersonDialog open onClose={() => setAdd(false)}
        preset={me?.family?.personId ? { ofPersonId: me.family.personId, ofPersonName: me.user.displayName } : undefined} />}
    </Stack>
  );
}
