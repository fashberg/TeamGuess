"use client";
import { Suspense } from "react";
import { DialogContent, IconButton, useMediaQuery, useTheme } from "@mui/material";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import { useTranslations } from "next-intl";
import GuardedDialog from "@/components/GuardedDialog";
import QuestionWizard from "@/components/QuestionWizard";
import type { Question } from "@/lib/types";

/** Staff edit a player's own question in place with the player's own editor (QuestionWizard in staff mode: question
 *  image, answers, wrong persons/departments; plus the translation by hand). Category, subject, status and statistics
 *  stay; approve/reject etc. remain on the moderation card. */
export default function QuestionEditDialog({ tenant, q, onClose }: { tenant?: string; q: Question; onClose: () => void }) {
  const tc = useTranslations("common");
  const theme = useTheme();
  const small = useMediaQuery(theme.breakpoints.down("sm"));
  return (
    <GuardedDialog open onClose={onClose} fullWidth maxWidth="md" fullScreen={small} data-testid="question-edit-dialog">
      <IconButton onClick={onClose} aria-label={tc("cancel")} sx={{ position: "absolute", top: 8, right: 8, zIndex: 1 }}>
        <CloseRoundedIcon />
      </IconButton>
      <DialogContent sx={{ pt: 2.5 }}>
        <Suspense><QuestionWizard staff={{ tenant, id: q.id, onClose }} /></Suspense>
      </DialogContent>
    </GuardedDialog>
  );
}
