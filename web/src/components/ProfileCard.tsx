"use client";
// Profile card for /profile (own data + actions) and /people/[id] (public, without actions).
import { useTenantName } from "@/lib/tenantName";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import { Box, Card, CardContent, Divider, Link as MuiLink, Stack, Typography } from "@mui/material";
import PersonAvatar from "@/components/PersonAvatar";
import NewbieChip from "@/components/NewbieChip";
import CodeChip from "@/components/CodeChip";
import { groupHref } from "@/lib/peopleApi";
import DepartmentLinks, { departmentList } from "@/components/DepartmentLinks";
import { gradient } from "@/theme";
import { useIsFamily } from "@/lib/useEdition";
import KidsBadge from "@/components/KidsBadge";

export interface ProfileData {
  displayName: string; givenName: string | null; surname: string | null; jobTitle: string | null; department: string | null;
  departments?: string[]; // all departments, primary first
  manager: string | null; managerId?: string | null; email: string; location: string | null; since: string | null; photo: string | null;
  newbie?: boolean; code?: string;
  guest?: boolean; // demo guest: no directory data → only name, photo placeholder and stats
  kids?: boolean; // kids mode active (family tenants) → teddy next to the name
}

function Field({ label, value }: { label: string; value?: React.ReactNode }) {
  return (
    <Box sx={{ py: 1, minWidth: 0 }}>
      <Typography variant="caption" color="text.secondary">{label}</Typography>
      <Typography sx={{ fontWeight: 600, overflowWrap: "break-word", hyphens: "auto" }}>{value || "—"}</Typography>
    </Box>
  );
}

/** Email with a line break before the @ ("max.mustermann" | "@acme.com"); if a part is too long, after a dot. */
function Email({ value }: { value: string }) {
  const at = value.indexOf("@");
  if (at < 0) return <>{value}</>;
  const part = { display: "inline-block", maxWidth: "100%", overflowWrap: "break-word" } as const;
  const dots = (txt: string) => txt.split(".").flatMap((p, i, a) => (i < a.length - 1 ? [p, ".", <wbr key={i} />] : [p]));
  return <><span style={part}>{dots(value.slice(0, at))}</span><span style={part}>@{dots(value.slice(at + 1))}</span></>;
}

/** tree: small icon button next to the name (org chart / family tree of the person). */
export default function ProfileCard({ u, action, footer, noPhotoHint, tree }: {
  u: ProfileData; action?: React.ReactNode; footer?: React.ReactNode; noPhotoHint?: string; tree?: React.ReactNode;
}) {
  const t = useTranslations("profile");
  const locale = useLocale();
  // Family tenants: no directory data (job title, department, manager, location, start date) – the person's
  // details live in the family tree
  const company = !useIsFamily();
  const tenantName = useTenantName();
  const [given, ...rest] = u.displayName.split(" ");
  const depts = departmentList(u.departments, u.department);
  const manager = u.manager && u.managerId
    ? <MuiLink component={Link} href={`/people/${u.managerId}`} underline="hover" color="inherit">{u.manager}</MuiLink> : u.manager;
  return (
    <Card sx={{ overflow: "hidden", borderRadius: "12px" }}>
      <Box sx={{ height: 88, background: gradient }} />
      <CardContent sx={{ mt: -7 }}>
        <Stack direction={{ xs: "column", sm: "row" }} spacing={2} sx={{ alignItems: { xs: "center", sm: "flex-start" } }}>
          <PersonAvatar name={u.displayName} photo={u.photo} size={112} zoom sx={{ border: "4px solid", borderColor: "background.paper" }} />
          {/* Start the text below the color band (only the photo overlaps) */}
          <Box sx={{ flex: 1, minWidth: 0, textAlign: { xs: "center", sm: "left" }, pt: { xs: 0, sm: "60px" } }}>
            <Stack direction="row" spacing={1} sx={{ alignItems: "center", justifyContent: { xs: "center", sm: "flex-start" }, flexWrap: "wrap", rowGap: 0.5 }}>
              <Typography variant="h5" data-testid="profile-name">{u.displayName}<KidsBadge kids={u.kids} /></Typography>
              <CodeChip code={u.code} />
              {u.newbie && <NewbieChip />}
              {tree}
            </Stack>
            <Typography color="text.secondary">{[u.jobTitle, depts.join(", ")].filter(Boolean).join(" · ")}</Typography>
            {!u.photo && noPhotoHint && <Typography variant="caption" color="text.secondary">{noPhotoHint}</Typography>}
          </Box>
          {action && <Box sx={{ pt: { xs: 0, sm: "64px" }, flexShrink: 0 }}>{action}</Box>}
        </Stack>
        {!u.guest && <Divider sx={{ my: 2 }} />}
        {!u.guest && <Box sx={{ display: "grid", gridTemplateColumns: { xs: "repeat(2, minmax(0, 1fr))", sm: "repeat(3, minmax(0, 1fr))" }, columnGap: 2 }}>
          <Field label={t("givenName")} value={u.givenName ?? given} />
          <Field label={t("surname")} value={u.surname ?? rest.join(" ")} />
          {company && <Field label={t("jobTitle")} value={u.jobTitle} />}
          {company && <Field label={t(depts.length > 1 ? "departments" : "department")} value={depts.length > 0 && <DepartmentLinks departments={depts} />} />}
          {company && <Field label={t("manager")} value={manager} />}
          <Field label={t("email")} value={<Email value={u.email} />} />
          {company && <Field label={t("location")} value={u.location &&
            <MuiLink component={Link} href={groupHref("location", u.location)} underline="hover" color="inherit" data-testid="location-link">{u.location}</MuiLink>} />}
          {u.code && <Field label={t("code")} value={u.code} />}
          {company && <Field label={t("since", { company: tenantName })} value={u.since ? new Date(u.since + "-01").toLocaleDateString(locale, { month: "2-digit", year: "numeric" }) : null} />}
        </Box>}
        {u.guest && footer && <Box sx={{ mt: 2 }} />}
        {footer}
      </CardContent>
    </Card>
  );
}

export function StatTiles({ items }: { items: { label: string; value: React.ReactNode }[] }) {
  return (
    <Box sx={{ display: "grid", gridTemplateColumns: "repeat(2, 1fr)", gap: 1.5 }}>
      {items.map((x) => (
        <Card key={x.label}><CardContent sx={{ textAlign: "center" }}>
          <Typography variant="h5">{x.value}</Typography>
          <Typography variant="caption" color="text.secondary">{x.label}</Typography>
        </CardContent></Card>
      ))}
    </Box>
  );
}
