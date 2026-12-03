"use client";
// Person card of the family edition (/profile for the own person, /family/[id] for everyone else).
import { useLocale, useTranslations } from "next-intl";
import { Box, Card, CardContent, Chip, Divider, Stack, Tooltip, Typography } from "@mui/material";
import LockRoundedIcon from "@mui/icons-material/LockRounded";
import PetsRoundedIcon from "@mui/icons-material/PetsRounded";
import type { FamilyPerson, FamilyPrivateField } from "@/lib/types";
import PersonAvatar from "@/components/PersonAvatar";
import { gradient } from "@/theme";
import { formatPartialDate, partialDateAge } from "@/lib/partialDate";
import { KinshipChip, nameWithCross } from "./common";
import KidsBadge from "@/components/KidsBadge";

function Field({ label, value, locked }: { label: string; value?: React.ReactNode; locked?: boolean }) {
  const t = useTranslations("family");
  return (
    <Box sx={{ py: 1, minWidth: 0 }}>
      <Typography variant="caption" color="text.secondary" component="div" sx={{ display: "flex", alignItems: "center", gap: 0.5 }}>
        {label}{locked && <Tooltip title={t("privateField")}><LockRoundedIcon sx={{ fontSize: 13 }} data-testid="private-lock" /></Tooltip>}
      </Typography>
      <Typography sx={{ fontWeight: 600, overflowWrap: "break-word", hyphens: "auto" }}>{value || "—"}</Typography>
    </Box>
  );
}

export default function FamilyPersonCard({ person, action, footer, showKinship = true, kids }: {
  person: FamilyPerson; action?: React.ReactNode; footer?: React.ReactNode; showKinship?: boolean;
  /** kids mode active for the linked login (default: person.kids from the payload) */
  kids?: boolean;
}) {
  const t = useTranslations("family");
  const locale = useLocale();
  const pet = person.kind === "pet";
  const priv = (f: FamilyPrivateField) => person.privateFields?.includes(f);
  // dates may be partial ("14. März", "1982"); ages only with known years (year only → January 1, then "ca.")
  const ageNow = person.deceased ? null : partialDateAge(person.birthDate);
  const ageDeath = person.deathDate ? partialDateAge(person.birthDate, person.deathDate) : null;
  const born = person.birthDate ? `${formatPartialDate(person.birthDate, locale)}${ageNow ? ` (${t(ageNow.approx ? "ageApprox" : "age", { age: ageNow.years })})` : ""}` : null;
  const died = person.deathDate ? `${formatPartialDate(person.deathDate, locale)}${ageDeath ? ` (${t(ageDeath.approx ? "ageAtDeathApprox" : "ageAtDeath", { age: ageDeath.years })})` : ""}` : null;
  return (
    <Card sx={{ overflow: "hidden", borderRadius: "12px" }} data-testid="family-person-card">
      <Box sx={{ height: 88, background: gradient, ...(person.deceased ? { filter: "grayscale(.7)" } : {}) }} />
      <CardContent sx={{ mt: -7 }}>
        <Stack direction={{ xs: "column", sm: "row" }} spacing={2} sx={{ alignItems: { xs: "center", sm: "flex-start" } }}>
          <PersonAvatar name={person.displayName} photo={person.photo} size={112} zoom
            sx={{ border: "4px solid", borderColor: "background.paper", ...(person.deceased ? { filter: "grayscale(1)" } : {}) }} />
          <Box sx={{ flex: 1, minWidth: 0, textAlign: { xs: "center", sm: "left" }, pt: { xs: 0, sm: "60px" } }}>
            <Typography variant="h5" data-testid="family-person-name">
              {nameWithCross(person.displayName, person.deceased)}
              <KidsBadge kids={kids ?? person.kids} />
              {pet && <PetsRoundedIcon sx={{ fontSize: 20, ml: 0.75, verticalAlign: "middle" }} />}
            </Typography>
            {person.maidenName && <Typography color="text.secondary">{t("born", { name: person.maidenName })}</Typography>}
            {/* nickname: "genannt Willi"; when it replaces the given name in the displayed name: the real one ("eigentlich Wilhelm") */}
            {!pet && person.nickname && (
              <Typography color="text.secondary" data-testid="family-person-nickname">
                {person.showNickname ? t("realName", { name: person.givenName }) : t("called", { name: person.nickname })}
              </Typography>
            )}
            <Stack direction="row" spacing={1} sx={{ justifyContent: { xs: "center", sm: "flex-start" }, mt: 0.5, flexWrap: "wrap", rowGap: 0.5 }}>
              {showKinship && <KinshipChip kinship={person.kinship} />}
              {pet && person.species && <Chip size="small" label={person.species} sx={{ height: 22 }} />}
              {person.hasLogin && <Chip size="small" variant="outlined" label={t("hasLogin")} sx={{ height: 22 }} />}
              {person.excluded && <Chip size="small" variant="outlined" color="warning" label={t("excludedChip")} sx={{ height: 22 }} />}
            </Stack>
          </Box>
          {action && <Box sx={{ pt: { xs: 0, sm: "64px" }, flexShrink: 0 }}>{action}</Box>}
        </Stack>
        <Divider sx={{ my: 2 }} />
        <Box sx={{ display: "grid", gridTemplateColumns: { xs: "repeat(2, minmax(0, 1fr))", sm: "repeat(3, minmax(0, 1fr))" }, columnGap: 2 }}>
          <Field label={t("fields.birthDate")} value={born} locked={priv("birth_date")} />
          {person.deceased && <Field label={t("fields.deathDate")} value={died ?? "†"} />}
          {!pet && <Field label={person.deceased ? t("fields.lastResidence") : t("fields.residence")} value={person.residence} locked={priv("residence")} />}
          {!pet && <Field label={t("fields.profession")} value={person.profession} locked={priv("profession")} />}
          {!pet && person.middleName && <Field label={t("fields.middleName")} value={person.middleName} />}
          {!pet && person.nickname && <Field label={t("fields.nickname")} value={person.nickname} />}
          {!pet && <Field label={t("gender.label")} value={t(`gender.${person.gender}`)} />}
        </Box>
        {footer}
      </CardContent>
    </Card>
  );
}
