"use client";
import { Suspense } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useTranslations } from "next-intl";
import { Alert, Button, Card, CircularProgress, List, ListItem, ListItemAvatar, ListItemButton, ListItemText, Stack, Typography } from "@mui/material";
import ArrowBackRoundedIcon from "@mui/icons-material/ArrowBackRounded";
import ApartmentRoundedIcon from "@mui/icons-material/ApartmentRounded";
import PlaceRoundedIcon from "@mui/icons-material/PlaceRounded";
import { isRateLimited } from "@/lib/api";
import { usePeopleListQuery } from "@/lib/peopleApi";
import PersonAvatar from "@/components/PersonAvatar";
import NewbieChip from "@/components/NewbieChip";
import CodeChip from "@/components/CodeChip";
import OrgChartButton from "@/components/OrgChartButton";
import CompanyDirectory from "@/components/CompanyDirectory";
import { useEdition } from "@/lib/useEdition";

/** /people?department=… or ?location=… – all colleagues of a department / location; without a filter the company page
 *  (all colleagues + org chart entry; family tenants have their family list instead). */
function PeopleList() {
  const t = useTranslations("profile");
  const tc = useTranslations("common");
  const params = useSearchParams();
  const department = params.get("department") ?? "";
  const location = params.get("location") ?? "";
  const { data, isLoading, isError, error } = usePeopleListQuery({ department, location }, { skip: !department && !location });
  const title = department || location;
  const edition = useEdition();
  if (!department && !location) return edition === "family" ? <Alert severity="info">{t("notFound")}</Alert> : <CompanyDirectory />;
  return (
    <Stack spacing={2} data-testid="people-list">
      <Button component={Link} href="/" startIcon={<ArrowBackRoundedIcon />} sx={{ alignSelf: "flex-start" }} color="inherit"
        onClick={(e) => { if (window.history.length > 1) { e.preventDefault(); window.history.back(); } }}>
        {tc("back")}
      </Button>
      <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
        {department ? <ApartmentRoundedIcon color="primary" /> : <PlaceRoundedIcon color="primary" />}
        <Stack>
          <Typography variant="h5">{title}</Typography>
          <Typography variant="body2" color="text.secondary">
            {department ? t("department") : t("location")}{data ? ` · ${data.people.length}` : ""}
          </Typography>
        </Stack>
      </Stack>
      {isLoading && <CircularProgress sx={{ mx: "auto" }} />}
      {isError && (isRateLimited(error)
        ? <Alert severity="warning" data-testid="lookup-limited">{tc("lookupLimited")}</Alert>
        : <Alert severity="error">{t("notFound")}</Alert>)}
      {data && (
        <Card>
          <List disablePadding>
            {data.people.map((p) => (
              <ListItem key={p.id} disablePadding secondaryAction={<OrgChartButton userId={p.id} edge="end" />}>
                <ListItemButton component={Link} href={`/people/${p.id}`} data-testid="people-row" sx={{ pr: 7 }}>
                  <ListItemAvatar><PersonAvatar name={p.name} photo={p.photo} size={40} /></ListItemAvatar>
                  <ListItemText primary={<>{p.name} <CodeChip code={p.code} /> {p.newbie && <NewbieChip />}</>}
                    secondary={[p.jobTitle, department ? p.location : (p.departments?.length ? p.departments.join(", ") : p.department)].filter(Boolean).join(" · ")} />
                </ListItemButton>
              </ListItem>
            ))}
          </List>
        </Card>
      )}
    </Stack>
  );
}

export default function PeoplePage() {
  return <Suspense><PeopleList /></Suspense>;
}
