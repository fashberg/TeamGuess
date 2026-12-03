"use client";
// Tree icon on a person: company → org chart with the person selected; family → family tree with the linked person.
import Link from "next/link";
import { useTranslations } from "next-intl";
import { IconButton, Tooltip, type IconButtonProps } from "@mui/material";
import AccountTreeRoundedIcon from "@mui/icons-material/AccountTreeRounded";
import { useEdition } from "@/lib/useEdition";
import { chartHref } from "@/lib/orgChartApi";

/** userId: company user; familyPersonId: linked family person (family tenants; without one nothing is rendered). */
export default function OrgChartButton({ userId, familyPersonId, size = "small", ...rest }: { userId?: string | null; familyPersonId?: string | null } & IconButtonProps) {
  const t = useTranslations("orgchart");
  const family = useEdition() === "family";
  const href = family ? (familyPersonId ? `/family/tree?select=${encodeURIComponent(familyPersonId)}` : null) : userId ? chartHref(userId) : null;
  if (!href) return null;
  return (
    <Tooltip title={t("showInChart")}>
      <IconButton component={Link} href={href} size={size} aria-label={t("showInChart")} data-testid="org-chart-link" color="primary"
        onClick={(e: React.MouseEvent) => e.stopPropagation()} {...rest}>
        <AccountTreeRoundedIcon fontSize={size === "small" ? "small" : "medium"} />
      </IconButton>
    </Tooltip>
  );
}
