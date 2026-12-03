"use client";
// Family tenants, report dialog with reason "wrong": shows what the answer was computed from (the question's subject
// and their recorded relatives for this question type, otherwise a compact tree around them) and asks whether
// someone is missing – most "wrong" family questions are complete answers for incomplete data.
import { useTranslations } from "next-intl";
import { Alert, AlertTitle, Box, Button, CircularProgress, Stack, Typography } from "@mui/material";
import PersonAddAlt1RoundedIcon from "@mui/icons-material/PersonAddAlt1Rounded";
import EditRoundedIcon from "@mui/icons-material/EditRounded";
import { useMeQuery } from "@/lib/api";
import { useFamilyPersonQuery, useFamilyTreeQuery } from "@/lib/familyApi";
import type { FamilyRelationUi, FamilyRelativeGroup } from "@/lib/types";
import PersonAvatar from "@/components/PersonAvatar";
import Relatives from "./Relatives";
import FamilyTreeView from "./FamilyTreeView";

/** Relative groups the answer of a question type was computed from (none = compact tree instead). */
const TEMPLATE_GROUPS: Record<string, FamilyRelativeGroup[]> = {
  fam_count_children: ["children"], fam_child_of: ["children"],
  fam_count_grandchildren: ["grandchildren"], fam_count_siblings: ["parents", "siblings"], fam_count_cousins: ["cousins"],
  fam_mother_of: ["parents"], fam_father_of: ["parents"],
  fam_partner_of: ["partners"], fam_ex_partner_of: ["partners"],
  fam_godparent_of: ["godparents"], fam_godchild_of: ["godchildren"],
};

/** Relation the missing person most likely has to the subject (preset of "Person ergänzen"; gender-neutral
 *  kinds where possible, so the sentence stays right whatever gender is entered). */
export const MISSING_RELATIONS: Record<string, FamilyRelationUi[]> = {
  fam_count_children: ["child"], fam_child_of: ["child"], fam_count_siblings: ["sibling"], fam_mother_of: ["mother"], fam_father_of: ["father"],
};

export default function MissingPersonCheck({ personId, name, template, onAdd, involved }: {
  personId: string; name: string; template?: string; onAdd: () => void; involved?: { id: string; name: string }[];
}) {
  const t = useTranslations("report.check");
  const groups = template ? TEMPLATE_GROUPS[template] : undefined;
  const { data: me } = useMeQuery();
  const { data: detail, isLoading } = useFamilyPersonQuery({ id: personId });
  const { data: tree } = useFamilyTreeQuery(undefined, { skip: !!groups });
  const display = detail?.person.displayName || name;
  const recorded = groups ? groups.some((g) => (detail?.relatives[g]?.length ?? 0) > 0) : false;

  return (
    <Stack spacing={1.5} sx={{ mt: 1.5 }} data-testid="report-check">
      <Alert severity="info" icon={false} data-testid="report-check-hint">
        <AlertTitle sx={{ fontWeight: 700 }}>{t("title")}</AlertTitle>
        {t("text")}
        <Stack direction="row" sx={{ mt: 1.25, flexWrap: "wrap", gap: 1 }}>
          <Button variant="contained" size="small" onClick={onAdd} startIcon={<PersonAddAlt1RoundedIcon />} data-testid="report-add-person">
            {t("addPerson")}</Button>
          {/* correct a person's data: their page in edit mode, in a new tab (the report dialog stays) */}
          {(involved?.length ? involved : [{ id: personId, name: display }]).map((p) => (
            <Button key={p.id} variant="outlined" size="small" startIcon={<EditRoundedIcon />} data-testid="report-correct-person"
              href={`/family/${p.id}?edit=1`} target="_blank" rel="noopener">{t("correctPerson", { name: p.name })}</Button>
          ))}
        </Stack>
      </Alert>
      <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, p: 1.5 }} data-testid="report-check-facts">
        <Stack direction="row" spacing={1.25} sx={{ alignItems: "center", mb: 1.25 }}>
          <PersonAvatar name={display} photo={detail?.person.photo} size={40} />
          <Box sx={{ minWidth: 0 }}>
            <Typography sx={{ fontWeight: 700, lineHeight: 1.2 }} data-testid="report-check-person">{display}</Typography>
            <Typography variant="caption" color="text.secondary">{t("recorded")}</Typography>
          </Box>
        </Stack>
        {isLoading && <Box sx={{ display: "flex", justifyContent: "center", py: 2 }}><CircularProgress size={28} /></Box>}
        {groups && detail && (recorded
          ? <Relatives relatives={detail.relatives} groups={groups} />
          : <Typography variant="body2" color="text.secondary" data-testid="report-check-none">{t("none")}</Typography>)}
        {!groups && tree && tree.nodes.length > 0 && (
          <Box sx={{ "& [data-testid='family-tree']": { height: { xs: 340, sm: 380 }, minHeight: 0 } }}>
            <FamilyTreeView tree={tree} meId={me?.family?.personId} initialSelect={personId} fixed />
          </Box>
        )}
      </Box>
    </Stack>
  );
}
