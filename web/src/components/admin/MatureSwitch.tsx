"use client";
// Family tenants: staff switch for the "from 14" flag (E) of a question. The AI sets it during the check; moderators
// and admins can correct it here. Renders nothing in company tenants.
import { useTranslations } from "next-intl";
import { FormControlLabel, Switch, Tooltip } from "@mui/material";
import { useAdminQuestionMatureMutation } from "@/lib/api";
import { useIsFamily } from "@/lib/useEdition";
import { useSafe } from "@/lib/useSafe";

export default function MatureSwitch({ tenant, id, mature }: { tenant?: string; id: string; mature?: boolean }) {
  const t = useTranslations("mature");
  const family = useIsFamily();
  const [setMature, state] = useAdminQuestionMatureMutation();
  const safe = useSafe();
  if (!family) return null;
  return (
    <Tooltip title={t("switchHint")}>
      <FormControlLabel sx={{ ml: 0.5, mr: 1 }} label={t("switch")}
        control={<Switch size="small" checked={!!mature} disabled={state.isLoading} data-testid="question-mature-toggle"
          onChange={safe(async (e: React.ChangeEvent<HTMLInputElement>) => { await setMature({ tenant, id, mature: e.target.checked }).unwrap(); })} />} />
    </Tooltip>
  );
}
