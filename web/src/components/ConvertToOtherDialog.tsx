"use client";
// Family tenants: before a general question or a family question suggestion is submitted, the AI checks whether it
// really revolves around one family person (POST /questions/detect-subject). If so, this dialog offers turning it into
// an "about someone else" question: with free-text answers as a question about that person (mode text, the answers
// stay), with person answers with that person as the correct answer. The check never blocks: errors, timeouts (4 s),
// AI off or quota → submit as before.
import { useCallback } from "react";
import { useTranslations } from "next-intl";
import { Button, Dialog, DialogActions, DialogContent, DialogTitle, Stack, Typography } from "@mui/material";
import { type DetectSubjectResult, useDetectSubjectMutation } from "@/lib/aboutOtherApi";
import PersonAvatar from "@/components/PersonAvatar";

export interface SubjectOffer { personId: string; personName: string; personPhoto?: string | null }
/** Free-text answers carried over into an "about someone else" question in mode text (4 answers, correct index). */
export interface KeptAnswers { answers: string[]; correctIndex: number }

const DETECT_TIMEOUT_MS = 4000;

/** Returns a function resolving to the detected person, or null (not about one person, failure or timeout). */
export function useDetectSubject() {
  const [detect] = useDetectSubjectMutation();
  return useCallback(async (body: { text: string; lang: string; options?: string[] }): Promise<SubjectOffer | null> => {
    const req = detect(body);
    let timer: ReturnType<typeof setTimeout> | undefined;
    const timeout = new Promise<null>((resolve) => { timer = setTimeout(() => { req.abort(); resolve(null); }, DETECT_TIMEOUT_MS); });
    try {
      const r = await Promise.race([req.unwrap() as Promise<DetectSubjectResult>, timeout]);
      if (!r?.aboutPerson || !r.personId || !r.personName) return null;
      return { personId: r.personId, personName: r.personName, personPhoto: r.personPhoto ?? null };
    } catch {
      return null;
    } finally {
      clearTimeout(timer);
    }
  }, [detect]);
}

/** "This question is about {name} – ask it as a question about someone else?" (keepsAnswers: as a question about
 *  {name}, the free-text answers stay; dropsAnswers: the person becomes the answer, free-text answers are dropped) */
export default function ConvertToOtherDialog({ offer, dropsAnswers, keepsAnswers, busy, onConvert, onKeep, onClose }: {
  offer: SubjectOffer | null; dropsAnswers?: boolean; keepsAnswers?: boolean; busy?: boolean; onConvert: () => void; onKeep: () => void; onClose: () => void;
}) {
  const t = useTranslations("convertOther");
  return (
    <Dialog open={!!offer} onClose={onClose} fullWidth maxWidth="xs" data-testid="convert-other-dialog">
      <DialogTitle>{t("title")}</DialogTitle>
      {offer && (
        <DialogContent>
          <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", mb: 1.5 }}>
            <PersonAvatar name={offer.personName} photo={offer.personPhoto} size={40} />
            <Typography sx={{ fontWeight: 700 }}>{offer.personName}</Typography>
          </Stack>
          <Typography>{t(keepsAnswers ? "textKeep" : "text", { name: offer.personName })}</Typography>
          {dropsAnswers && !keepsAnswers && <Typography variant="body2" color="text.secondary" sx={{ mt: 1 }}>{t("dropsAnswers")}</Typography>}
        </DialogContent>
      )}
      <DialogActions>
        <Button color="inherit" disabled={busy} onClick={onKeep} data-testid="convert-other-keep">{t("keep")}</Button>
        <Button variant="contained" disabled={busy} onClick={onConvert} data-testid="convert-other-convert">{t("convert")}</Button>
      </DialogActions>
    </Dialog>
  );
}

/** Query string handing a conversion over to the create page (/create?about=…). */
export const convertHref = (offer: SubjectOffer, text: string, lang: string, kept?: KeptAnswers | null) => {
  const p = new URLSearchParams({ about: offer.personId, aboutName: offer.personName, text, lang });
  if (offer.personPhoto) p.set("aboutPhoto", offer.personPhoto);
  if (kept) { p.set("answers", JSON.stringify(kept.answers)); p.set("correct", String(kept.correctIndex)); }
  return `/create?${p.toString()}`;
};
