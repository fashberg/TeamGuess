"use client";
// "Stimmt?" – up to 3 likely missing relations around a person (couples: the other parent of a common child, answered
// with how they were/are linked) (GET /family/persons/{id}/suggestions: the father's
// partner as mother, the other parent of the siblings, the partner as the children's other parent), accepted with
// one click – or dismissed with "Stimmt nicht" (stored until a relation between the two is added explicitly). Every
// family change invalidates the "Family" tag, so the list is recomputed after each change.
import { useTranslations } from "next-intl";
import { Box, Button, Stack, Typography } from "@mui/material";
import TipsAndUpdatesRoundedIcon from "@mui/icons-material/TipsAndUpdatesRounded";
import { useAcceptFamilySuggestionMutation, useFamilySuggestionsQuery, useRejectFamilySuggestionMutation } from "@/lib/familyApi";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import PersonAvatar from "@/components/PersonAvatar";
import { useFamilyError, usePointsToast } from "./common";

/** onAnswered: a suggestion was accepted or rejected (the dialog's cancel button becomes "Schließen"). */
export default function RelationSuggestions({ personId, onAnswered }: { personId: string; onAnswered?: () => void }) {
  const t = useTranslations("family");
  const { data } = useFamilySuggestionsQuery(personId);
  const [accept, state] = useAcceptFamilySuggestionMutation();
  const [reject, rejectState] = useRejectFamilySuggestionMutation();
  const toast = usePointsToast();
  const famErr = useFamilyError();
  const dispatch = useAppDispatch();
  const list = data?.suggestions ?? [];
  if (!list.length) return null;
  return (
    <Box data-testid="relation-suggestions" sx={{ borderTop: 1, borderColor: "divider", pt: 1.5 }}>
      <Stack direction="row" spacing={0.75} sx={{ alignItems: "center", mb: 1 }}>
        <TipsAndUpdatesRoundedIcon fontSize="small" color="primary" />
        <Typography variant="subtitle2">{t("suggest.title")}</Typography>
      </Stack>
      <Stack spacing={1}>
        {list.map((sg) => {
          const couple = sg.kind === "partner"; // other parent of a common child: answered with how they were/are linked
          const acceptAs = (kind: string) => async () => {
            try {
              toast(await accept({ subject: personId, kind, personId: sg.personId, otherId: sg.otherId }).unwrap(), "relation");
              onAnswered?.();
            } catch (e) {
              dispatch(pushToast({ message: famErr(e), severity: "error" }));
            }
          };
          return (
          <Stack key={`${sg.personId}-${sg.kind}-${sg.otherId}`} direction="row" spacing={1.25} sx={{ alignItems: "center", flexWrap: couple ? "wrap" : "nowrap", rowGap: 0.75 }}
            data-testid="relation-suggestion">
            <PersonAvatar name={sg.person.name} photo={sg.person.photo} size={32} />
            <Typography variant="body2" sx={{ flex: 1, minWidth: 0 }}>
              {couple ? t("suggest.couple", { name: sg.person.name, of: sg.other.name })
                : t("suggest.text", { name: sg.person.name, rel: t(`rel.${sg.kind}`), of: sg.other.name })}
            </Typography>
            <Button size="small" color="inherit" disabled={state.isLoading || rejectState.isLoading} data-testid="relation-suggestion-reject"
              sx={{ color: "text.secondary", whiteSpace: "nowrap" }}
              onClick={async () => { try { toast(await reject({ subject: personId, kind: sg.kind, personId: sg.personId, otherId: sg.otherId }).unwrap(), "relation"); onAnswered?.(); } catch (e) { dispatch(pushToast({ message: famErr(e), severity: "error" })); } }}>
              {t("suggest.reject")}</Button>
            {couple ? (
              <Stack direction="row" spacing={0.75} sx={{ flexWrap: "wrap", rowGap: 0.75, width: "100%", pl: 5.25 }}>
                {([["married", "married"], ["partner", "partner"], ["was_married", "wasMarried"], ["was_partner", "wasPartner"]] as const).map(([kind, label]) => (
                  <Button key={kind} size="small" variant="outlined" disabled={state.isLoading || rejectState.isLoading}
                    data-testid={`relation-suggestion-${label}`} onClick={acceptAs(kind)}>{t(`pair.${label}`)}</Button>
                ))}
              </Stack>
            ) : (
              <Button size="small" variant="outlined" disabled={state.isLoading || rejectState.isLoading} data-testid="relation-suggestion-accept"
                onClick={acceptAs(sg.kind)}>{t("suggest.accept")}</Button>
            )}
          </Stack>
          );
        })}
      </Stack>
    </Box>
  );
}
