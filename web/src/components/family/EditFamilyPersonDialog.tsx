"use client";
// Edit a family person in a dialog (same form as on the person page), e.g. right after "Stimmt nicht" on a guess.
import { useEffect } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Button, CircularProgress, DialogContent, DialogTitle } from "@mui/material";
import GuardedDialog from "@/components/GuardedDialog";
import FamilyPersonForm from "@/components/family/FamilyPersonForm";
import { useMeQuery } from "@/lib/api";
import { useFamilyPersonQuery } from "@/lib/familyApi";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";

export default function EditFamilyPersonDialog({ id, onClose }: { id: string; onClose: () => void }) {
  const tc = useTranslations("common");
  const locale = useLocale();
  const dispatch = useAppDispatch();
  const { data: me } = useMeQuery();
  const { data, isLoading } = useFamilyPersonQuery({ id, lang: locale });
  const p = data?.person;
  // nothing to edit for this user (no rights or the person is gone) → close silently
  const unusable = !isLoading && (!p || data?.canEdit === false);
  useEffect(() => { if (unusable) onClose(); }, [unusable, onClose]);
  if (unusable) return null;
  const self = me?.family?.personId === p?.id;
  const isAdmin = me?.user.role === "tenant_admin" || me?.user.role === "super_admin";
  return (
    <GuardedDialog open onClose={onClose} fullWidth maxWidth="sm" data-testid="edit-person-dialog">
      <DialogTitle>{p?.displayName ?? ""}</DialogTitle>
      <DialogContent>
        {!p || !data ? <CircularProgress size={24} sx={{ my: 2 }} /> : (
          <FamilyPersonForm person={p} self={self} canPrivate={data.canPrivacy ?? (self || isAdmin)} canExclude={isAdmin || (!!data.canPrivacy && !self)}
            canPhoto={data.canPhoto ?? data.canEdit} canSetDeath={data.canSetDeath}
            submitLabel={tc("save")} onSaved={() => { onClose(); dispatch(pushToast({ message: tc("saved"), severity: "success" })); }}
            extraActions={<Button onClick={onClose}>{tc("cancel")}</Button>} />
        )}
      </DialogContent>
    </GuardedDialog>
  );
}
