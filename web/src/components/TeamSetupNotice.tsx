"use client";
// Team still being set up (fewer than 5 people): playing is blocked until colleagues are invited.
// Invitations count double for the first players (backend game.ReferralPointsFor).
// Family tenants: "family members" wording, and persons without login count too → "add family member" button.
import { useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, AlertTitle, Button, Stack } from "@mui/material";
import PersonAddAlt1RoundedIcon from "@mui/icons-material/PersonAddAlt1Rounded";
import { useMeQuery } from "@/lib/api";
import { useEdition } from "@/lib/useEdition";
import { InviteCard } from "./HomeCards";
import AddPersonDialog from "./family/AddPersonDialog";

export default function TeamSetupNotice({ people, need, withInvite = true }: { people: number; need: number; withInvite?: boolean }) {
  const t = useTranslations("teamSetup");
  const edition = useEdition();
  const { data: me } = useMeQuery();
  const [add, setAdd] = useState(false);
  const canAdd = edition === "family" && !!me?.family?.canContribute && !me.user.guest;
  return (
    <Stack spacing={2} data-testid="team-setup">
      <Alert severity="info" icon={<span>👋</span>}>
        <AlertTitle>{t("title")}</AlertTitle>
        {t("text", { people, need, edition })}{" "}<strong>{t("boost")}</strong>
        {canAdd && (
          <Stack direction="row" sx={{ mt: 1.5 }}>
            <Button variant="contained" size="small" startIcon={<PersonAddAlt1RoundedIcon />} onClick={() => setAdd(true)} data-testid="team-setup-add-person">
              {t("addFamilyMember")}</Button>
          </Stack>
        )}
      </Alert>
      {withInvite && <InviteCard />}
      {add && <AddPersonDialog open onClose={() => setAdd(false)}
        preset={me?.family?.personId ? { ofPersonId: me.family.personId, ofPersonName: me.user.displayName } : undefined} />}
    </Stack>
  );
}
