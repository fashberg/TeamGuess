"use client";
// Add relations to an existing person: relation chip + person picker (+ partner details) → POST /family/relations.
// Wording: "<other> is <kind> of <person>". Pets only have owners (no kinship relations).
// The dialog stays open after "Hinzufügen" (multi-add, see RelationAdder): added relations are listed below, the
// selection is cleared, and relations that already exist or follow from the recorded ones are shown with a green
// check instead of being selectable. Opened from a to-do, presetKinds limits the chips to what the to-do asks for.
import { useTranslations } from "next-intl";
import { Button, DialogActions, DialogContent, DialogTitle, useMediaQuery, useTheme } from "@mui/material";
import GuardedDialog from "@/components/GuardedDialog";
import type { FamilyRelationUi } from "@/lib/types";
import { useRelationAdder, type RelationTarget } from "./RelationAdder";

export type { RelationTarget };

export default function AddRelationDialog({ open, onClose, person, presetKind, presetKinds, presetOther, admin, canForce, tenant }: {
  open: boolean; onClose: () => void; person: RelationTarget; presetKind?: FamilyRelationUi;
  /** Only offer these kinds (to-dos: e.g. only the missing parent). */
  presetKinds?: FamilyRelationUi[]; presetOther?: string;
  /** Admin panel (admin routes, no points hint); canForce: admins may save implausible ages. */
  admin?: boolean; canForce?: boolean; tenant?: string;
}) {
  const t = useTranslations("family");
  const tc = useTranslations("common");
  const theme = useTheme();
  const phone = useMediaQuery(theme.breakpoints.down("sm"));
  const { body, saveButton, added, answered } = useRelationAdder({ person, enabled: open, presetKind, presetKinds, presetOther, admin, canForce, tenant });

  return (
    <GuardedDialog open={open} onClose={onClose} cleanKey={added.length} fullScreen={phone} fullWidth maxWidth="sm" data-testid="add-relation-dialog">
      <DialogTitle>{t("addRelation.title", { name: person.name })}</DialogTitle>
      <DialogContent sx={{ pt: "8px !important" }}>{body}</DialogContent>
      <DialogActions sx={{ px: 3, pb: 2 }}>
        <Button onClick={onClose} data-testid="relation-done">{added.length || answered ? tc("close") : tc("cancel")}</Button>
        {saveButton}
      </DialogActions>
    </GuardedDialog>
  );
}
