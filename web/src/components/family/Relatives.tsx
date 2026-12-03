"use client";
// Relatives grouped by kind (parents, siblings, partners, children, … pets) as avatar tiles linking to /family/[id].
import { useState } from "react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { Box, Collapse, Stack, Typography, ButtonBase } from "@mui/material";
import ExpandMoreRoundedIcon from "@mui/icons-material/ExpandMoreRounded";
import type { FamilyRelative, FamilyRelativeGroup } from "@/lib/types";
import PersonAvatar from "@/components/PersonAvatar";

export const CLOSE_GROUPS: FamilyRelativeGroup[] = ["parents", "partners", "siblings", "children", "pets", "owners"];
export const ALL_GROUPS: FamilyRelativeGroup[] = ["parents", "partners", "siblings", "children", "grandparents", "grandchildren",
  "auntsUncles", "niecesNephews", "cousins", "inLaws", "godparents", "godchildren", "pets", "owners",
  "bosses", "employees", "colleagues", "friends", "neighbors", "other"];

export function RelativeTile({ r }: { r: FamilyRelative }) {
  return (
    <Box component={Link} href={`/family/${r.id}`} data-testid="relative"
      sx={{ width: 84, display: "flex", flexDirection: "column", alignItems: "center", textAlign: "center", color: "inherit", textDecoration: "none", gap: 0.5 }}>
      <PersonAvatar name={r.name} photo={r.photo} size={56} sx={r.deceased ? { filter: "grayscale(1)" } : undefined} />
      <Typography variant="body2" sx={{ fontWeight: 600, lineHeight: 1.2, width: "100%", overflowWrap: "anywhere" }}>
        {r.name.split(" ")[0]}{r.deceased ? " †" : ""}</Typography>
      <Typography variant="caption" color="text.secondary" sx={{ lineHeight: 1.15, width: "100%" }}>{r.label}</Typography>
    </Box>
  );
}

export default function Relatives({ relatives, groups = ALL_GROUPS, collapsible }: {
  relatives: Partial<Record<FamilyRelativeGroup, FamilyRelative[]>>; groups?: FamilyRelativeGroup[]; collapsible?: boolean;
}) {
  const t = useTranslations("family.groups");
  const present = groups.filter((g) => (relatives[g]?.length ?? 0) > 0);
  const [closed, setClosed] = useState<Set<string>>(() => new Set(collapsible ? present.filter((g) => !CLOSE_GROUPS.includes(g)) : []));
  if (present.length === 0) return null;
  return (
    <Stack spacing={1.5}>
      {present.map((g) => {
        const open = !closed.has(g);
        const list = relatives[g]!;
        return (
          <Box key={g} data-testid={`group-${g}`}>
            <ButtonBase disabled={!collapsible} onClick={() => setClosed((s) => { const n = new Set(s); if (n.has(g)) n.delete(g); else n.add(g); return n; })}
              sx={{ width: "100%", justifyContent: "flex-start", gap: 0.5, py: 0.25, borderRadius: 1 }}>
              <Typography variant="subtitle2" sx={{ flex: 1, textAlign: "left" }}>{t(g)} · {list.length}</Typography>
              {collapsible && <ExpandMoreRoundedIcon fontSize="small" sx={{ transform: open ? "rotate(180deg)" : "none", transition: "transform .2s" }} />}
            </ButtonBase>
            <Collapse in={open}>
              <Stack direction="row" sx={{ flexWrap: "wrap", gap: 1.5, pt: 1 }}>
                {list.map((r) => <RelativeTile key={`${g}-${r.id}`} r={r} />)}
              </Stack>
            </Collapse>
          </Box>
        );
      })}
    </Stack>
  );
}
