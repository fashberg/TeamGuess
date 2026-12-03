"use client";
// Family variant of the result card facts: kinship chip ("deine Großtante") + 2–4 fact lines (born/died, residence,
// profession, maiden name, partner, parents). Fields come ready-formatted from the API (store.Reveal family fields).
import { formatPartialDate } from "@/lib/partialDate";
import { useLocale, useTranslations } from "next-intl";
import { Box, Chip, Stack, Typography } from "@mui/material";
import CakeRoundedIcon from "@mui/icons-material/CakeRounded";
import PlaceRoundedIcon from "@mui/icons-material/PlaceRounded";
import WorkRoundedIcon from "@mui/icons-material/WorkRounded";
import HomeRoundedIcon from "@mui/icons-material/HomeRounded";
import FavoriteRoundedIcon from "@mui/icons-material/FavoriteRounded";
import BadgeRoundedIcon from "@mui/icons-material/BadgeRounded";
import FamilyRestroomRoundedIcon from "@mui/icons-material/FamilyRestroomRounded";
import PetsRoundedIcon from "@mui/icons-material/PetsRounded";
import HubRoundedIcon from "@mui/icons-material/HubRounded";
import RouteRoundedIcon from "@mui/icons-material/RouteRounded";
import BadgeOutlinedIcon from "@mui/icons-material/BadgeOutlined";
import LayersRoundedIcon from "@mui/icons-material/LayersRounded";
import type { Reveal } from "@/lib/types";
import { revealHlSx } from "../revealStyles";

/** Sentence about the wrongly chosen person (family): the API's explain text with the name in bold; fallback = name
 *  plus the kinship to the player or the profession (e.g. family questions without a subject). */
export function familyExplain(c: Reveal, locale: string): React.ReactNode {
  const text = (locale === "en" ? c.explainEn || c.explain || c.explainDe : c.explainDe || c.explain || c.explainEn) ?? "";
  const name = c.name ?? "";
  const about = (locale === "en" ? c.kinshipEn || c.kinship : c.kinship) || c.profession; // who the picked person is
  if (!text) return about ? <><strong>{name}</strong> – {about}</> : <strong>{name}</strong>;
  const i = name ? text.indexOf(name) : -1;
  if (i < 0) return text;
  return <>{text.slice(0, i)}<strong>{name}</strong>{text.slice(i + name.length)}</>;
}

/** Family fact lines that can be highlighted (Reveal.highlight); "name" is highlighted by the sheet itself. */
const LINE_HIGHLIGHT: Record<string, string> = { relation: "relation", born: "life", age: "life", died: "life", residence: "residence",
  profession: "profession", maiden: "maiden", nickname: "nickname", givenName: "realName", middle: "middle", partner: "partner", species: "pet", generation: "generation",
  household: "household" };

export default function FamilyRevealFacts({ person }: { person: Reveal }) {
  const t = useTranslations("family.reveal");
  const locale = useLocale();
  const en = locale === "en";
  const kinship = en ? person.kinshipEn || person.kinship : person.kinship;
  const relation = en ? person.relationEn || person.relation : person.relation; // relative to the question's subject
  const path = en ? person.pathEn || person.path : person.path;
  const species = en ? person.speciesEn || person.species : person.species;
  const generation = en ? person.generationEn || person.generation : person.generation;
  const household = en ? person.householdEn || person.household : person.household;
  const hlLine = person.highlight ? LINE_HIGHLIGHT[person.highlight] : undefined;
  // "geboren 10. März 1952 (73)" – full date (answer to birthday questions), age highlighted (answer to "Wie alt ist …?")
  // (birthDate may be partial: "14. März" or "1982")
  const birth = formatPartialDate(person.birthDate, locale, "long") ?? person.born ?? "";
  const life: React.ReactNode = (person.born || person.died) && (<>
    {person.born && t("born", { year: birth })}
    {person.born && person.age != null && <> <Box component="strong" data-testid="reveal-age" sx={{ fontWeight: 900, color: "primary.main" }}>({person.age})</Box></>}
    {person.born && person.died && " · "}
    {person.died && <Box component="span" sx={{ whiteSpace: "nowrap" }}>{person.died}</Box>}
  </>);
  const lines: { icon: React.ReactNode; text: React.ReactNode; key: string }[] = [
    ...(relation && relation !== kinship ? [{ key: "relation", icon: <HubRoundedIcon fontSize="small" />, text: relation }] : []),
    // complex relationships (Schwippschwager, 2nd-degree cousin …): how the two are connected, step by step
    ...(path ? [{ key: "path", icon: <RouteRoundedIcon fontSize="small" />, text: <Box component="span" data-testid="reveal-path">{path}</Box> }] : []),
    ...(person.pet && (species || person.owners?.length) ? [{ key: "pet", icon: <PetsRoundedIcon fontSize="small" />,
      text: [species, person.owners?.length ? t("owners", { names: person.owners.join(" & ") }) : ""].filter(Boolean).join(" · ") }] : []),
    ...(life ? [{ key: "life", icon: <CakeRoundedIcon fontSize="small" />, text: life }] : []),
    ...(person.maidenName ? [{ key: "maiden", icon: <BadgeRoundedIcon fontSize="small" />, text: t("maiden", { name: person.maidenName }) }] : []),
    ...(person.givenName ? [{ key: "realName", icon: <BadgeOutlinedIcon fontSize="small" />, text: t("realName", { name: person.givenName }) }] : []),
    ...(person.nickname && !person.givenName ? [{ key: "nickname", icon: <BadgeOutlinedIcon fontSize="small" />, text: t("nickname", { name: person.nickname }) }] : []),
    ...(person.middleName ? [{ key: "middle", icon: <BadgeOutlinedIcon fontSize="small" />, text: t("middle", { name: person.middleName }) }] : []),
    ...(generation ? [{ key: "generation", icon: <LayersRoundedIcon fontSize="small" />, text: generation }] : []),
    ...(household ? [{ key: "household", icon: <HomeRoundedIcon fontSize="small" />, text: household }] : []),
    ...(person.residence ? [{ key: "residence", icon: <PlaceRoundedIcon fontSize="small" />, text: person.residence }] : []),
    ...(person.profession ? [{ key: "profession", icon: <WorkRoundedIcon fontSize="small" />, text: person.profession }] : []),
    // "⚭ Klaus Hoffmann, 1978" / "♡ Felix Neumann": the leading symbol becomes the icon
    ...(person.partner ? [(() => { const m = person.partner.match(/^([⚭♡])\s*(.*)$/u);
      // wedding questions: which wedding the year belongs to / how long they've been married
      const extra = [person.wedding ? t(person.wedding === "church" ? "weddingChurch" : person.wedding === "both" ? "weddingBoth" : "weddingCivil") : "",
        person.marriedYears ? t("marriedYears", { years: person.marriedYears }) : ""].filter(Boolean).join(" · ");
      return { key: "partner", icon: m ? <Box component="span" sx={{ width: 20, textAlign: "center", fontSize: "1.1rem", lineHeight: 1 }}>{m[1]}</Box>
        : <FavoriteRoundedIcon fontSize="small" />, text: <>{m ? m[2] : person.partner!}{extra && ` · ${extra}`}</> }; })()] : []),
    ...(person.parents?.length ? [{ key: "parents", icon: <FamilyRestroomRoundedIcon fontSize="small" />, text: t("parents", { names: person.parents.join(" & ") }) }] : []),
  ];
  return (
    <Stack spacing={1} sx={{ alignItems: "center" }} data-testid="family-reveal">
      {kinship && (
        <Chip label={kinship} data-testid="reveal-kinship"
          sx={{ fontWeight: 800, fontSize: "1rem", height: 32, px: 0.5, background: "var(--gw-chip-bg)", color: "var(--gw-chip-fg)" }} />
      )}
      {lines.length > 0 && (
        <Box sx={{ display: "grid", gridTemplateColumns: "auto 1fr", columnGap: 1, rowGap: 0.5, alignItems: "center", maxWidth: 420, width: "100%", px: 1 }}>
          {lines.map((l) => {
            // the fact the question asked about: yellow marker (icon stays aligned in the grid)
            const hl = l.key === hlLine;
            return [
              <Box key={`${l.key}-i`} sx={{ color: hl ? "#b58900" : "text.secondary", display: "flex" }}>{l.icon}</Box>,
              <Typography key={`${l.key}-t`} {...(hl ? { "data-testid": "reveal-highlight", "data-highlight": person.highlight } : {})}
                sx={[{ fontSize: "1.05rem", lineHeight: 1.3, overflowWrap: "anywhere", justifySelf: "start" },
                  ...(hl ? [{ fontWeight: 800, px: 1, py: 0.25, borderRadius: "8px", mx: -0.5 }, ...(revealHlSx as object[])] : [])]}>
                {l.text}
              </Typography>,
            ];
          })}
        </Box>
      )}
    </Stack>
  );
}
