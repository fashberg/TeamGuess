"use client";
import { useTenantName } from "@/lib/tenantName";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import { Box, Paper, Stack, Typography, type SxProps, type Theme } from "@mui/material";
import { keyframes } from "@mui/material/styles";
import WorkRoundedIcon from "@mui/icons-material/WorkRounded";
import ApartmentRoundedIcon from "@mui/icons-material/ApartmentRounded";
import PlaceRoundedIcon from "@mui/icons-material/PlaceRounded";
import EventRoundedIcon from "@mui/icons-material/EventRounded";
import type { Reveal } from "@/lib/types";
import PersonAvatar from "./PersonAvatar";
import NewbieChip from "./NewbieChip";
import OrgChartButton from "./OrgChartButton";
import CodeChip from "./CodeChip";
import { groupHref } from "@/lib/peopleApi";
import DepartmentLinks, { departmentList } from "./DepartmentLinks";
import { gradient } from "@/theme";

const flip = keyframes`from{transform:perspective(800px) rotateY(-70deg);opacity:0}to{transform:perspective(800px) rotateY(0);opacity:1}`;

export type PersonFact = "title" | "department" | "location" | "since";

/** Formats a reveal's "since" (YYYY-MM) as mm/yyyy in the given locale. */
export const formatSince = (since: string | undefined, locale: string) =>
  since ? new Date(`${since}-01T00:00:00`).toLocaleDateString(locale, { month: "2-digit", year: "numeric" }) : null;

/** Compact fact rows with icons (position, department(s), location, since); `omit` hides facts shown elsewhere. */
export function PersonFacts({ person, omit = [], sx, large }: { person: Reveal; omit?: PersonFact[]; sx?: SxProps<Theme>; large?: boolean }) {
  const t = useTranslations("card");
  const locale = useLocale();
  const company = useTenantName();
  const since = formatSince(person.since, locale);
  const depts = departmentList(person.departments, person.department);
  const rows: { key: PersonFact; icon: React.ReactNode; text: React.ReactNode; href?: string | false | null }[] = [
    { key: "title", icon: <WorkRoundedIcon fontSize="small" />, text: person.title },
    // All departments (primary first), each linking to its people list
    { key: "department", icon: <ApartmentRoundedIcon fontSize="small" />, text: depts.length > 0 && <DepartmentLinks departments={depts} testId="card-dept-link" /> },
    { key: "location", icon: <PlaceRoundedIcon fontSize="small" />, text: person.location, href: person.location && groupHref("location", person.location) },
    { key: "since", icon: <EventRoundedIcon fontSize="small" />, text: since && t("since", { date: since, company }) },
  ].filter((r) => r.text && !omit.includes(r.key as PersonFact)) as typeof rows;
  if (rows.length === 0) return null;
  return (
    <Stack spacing={large ? 1 : 0.75} sx={[{ "& .MuiTypography-root": large ? { fontSize: "1.05rem" } : {}, "& .MuiSvgIcon-root": large ? { fontSize: 22 } : {} },
      ...(Array.isArray(sx) ? sx : [sx])]}>
      {rows.map((r) => (
        <Stack key={r.key} direction="row" spacing={1} sx={{ alignItems: "center", color: "text.secondary" }}>
          {r.icon}
          {r.href
            ? <Typography variant="body2" component={Link} href={r.href} sx={{ color: "inherit", textDecoration: "none", "&:hover": { textDecoration: "underline" } }}>{r.text}</Typography>
            : <Typography variant="body2">{r.text}</Typography>}
        </Stack>
      ))}
    </Stack>
  );
}

/** A person's business card: photo, name, position, department(s), location, at the company since mm/yyyy. */
export default function BusinessCard({ person, highlight }: { person: Reveal; highlight?: boolean }) {
  return (
    <Paper elevation={highlight ? 8 : 0} data-testid="business-card"
      sx={{ overflow: "hidden", borderRadius: "12px", border: 1, borderColor: "divider", backgroundImage: "none", animation: `${flip} .45s ease-out` }}>
      <Box sx={{ height: 56, background: gradient }} />
      <Stack direction="row" spacing={2} sx={{ px: 2, pb: 2, mt: -4, alignItems: "flex-end" }}>
        {/* Photo → view large; without a photo the avatar links to the profile (like the name) */}
        <Box component={person.userId && !person.image ? Link : "div"} href={person.userId && !person.image ? `/people/${person.userId}` : undefined} sx={{ flexShrink: 0 }}>
          <PersonAvatar name={person.name} photo={person.image} code={person.code} size={88} zoom sx={{ border: "4px solid", borderColor: "background.paper" }} />
        </Box>
        <Box sx={{ minWidth: 0, pb: 0.5 }}>
          {person.newbie && <NewbieChip />}
          <Stack direction="row" spacing={1} sx={{ alignItems: "center", flexWrap: "wrap", rowGap: 0.5, mt: person.newbie ? 0.5 : 0 }}>
            <Typography variant="h6" sx={{ lineHeight: 1.2, textDecoration: "none", color: "inherit" }}
              {...(person.userId ? { component: Link, href: `/people/${person.userId}`, "data-testid": "card-profile-link" } : {})}>{person.name}</Typography>
            <CodeChip code={person.code} />
            {person.userId && <OrgChartButton userId={person.userId} sx={{ ml: -0.5 }} />}
          </Stack>
        </Box>
      </Stack>
      <PersonFacts person={person} sx={{ px: 2, pb: 2 }} />
    </Paper>
  );
}
