"use client";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import { Button, Card, Skeleton, Stack, Typography } from "@mui/material";
import EditRoundedIcon from "@mui/icons-material/EditRounded";
import CropRoundedIcon from "@mui/icons-material/CropRounded";
import AdminPanelSettingsRoundedIcon from "@mui/icons-material/AdminPanelSettingsRounded";
import OpenInNewRoundedIcon from "@mui/icons-material/OpenInNewRounded";
import { useMeQuery } from "@/lib/api";
import { hasAdminAccess, isAdminRole } from "@/lib/types";
import ProfileCard, { StatTiles } from "@/components/ProfileCard";
import InvitedList from "@/components/InvitedList";
import LearnProgress from "@/components/LearnProgress";
import { SecurityOffer } from "@/components/SecuritySettings";
import { useEdition } from "@/lib/useEdition";
import { useFamilyPersonQuery } from "@/lib/familyApi";
import FamilyPersonCard from "@/components/family/FamilyPersonCard";
import FamilyTodoCard from "@/components/family/FamilyTodoCard";
import { InvitableRelativesCard } from "@/components/family/InviteRelative";
import MyFamilyCard from "@/components/family/MyFamilyCard";
import { GedcomExportCard } from "@/components/family/GedcomExport";
import OrgChartButton from "@/components/OrgChartButton";
import { AccountMenuList } from "@/components/AccountMenu";
import KidsModeSetting from "@/components/KidsModeSetting";
import { useHost } from "@/lib/host";

export default function ProfilePage() {
  const t = useTranslations("profile");
  const tc = useTranslations("common");
  const tph = useTranslations("photo");
  const locale = useLocale();
  const { data: me } = useMeQuery();
  // Family tenants: the own person replaces the company profile card; to-dos + closest relatives below
  // Platform console (admin host): the account itself only – no game stats, family data or invitations
  const adminHost = useHost().host.mode === "admin";
  const edition = useEdition();
  const family = !adminHost && edition === "family" && !me?.user.guest;
  const personId = me?.family?.personId ?? null;
  const { data: own } = useFamilyPersonQuery({ id: personId ?? "" }, { skip: !family || !personId });
  if (!me) return null;
  const u = me.user;
  const tree = u.guest ? null : <OrgChartButton userId={u.id} familyPersonId={personId} />; // org chart / family tree



  return (
    <Stack spacing={2}>
      {family && own ? (
        <FamilyPersonCard person={own.person} showKinship={false} kids={!!me.kidsMode?.active} action={<Button variant="outlined" startIcon={<EditRoundedIcon />}
          component={Link} href="/profile/edit" data-testid="profile-edit">{t("editProfile")}</Button>} />
      ) : family && personId ? <Skeleton variant="rounded" height={320} /> : u.guest ? (
        <ProfileCard u={{ ...u, manager: u.manager, kids: !!me.kidsMode?.active }}
          footer={<Typography variant="caption" color="text.secondary" data-testid="guest-profile-hint">{t("guestHint")}</Typography>} />
      ) : (me.profileEditable || me.photoUpload) ? (
        <ProfileCard u={{ ...u, manager: u.manager, kids: !!me.kidsMode?.active }} tree={tree} noPhotoHint={t("noPhoto")}
          action={<Button variant="outlined" startIcon={<EditRoundedIcon />} component={Link} href="/profile/edit" data-testid="profile-edit">
            {me.profileEditable ? t("editProfile") : t("editPhoto")}</Button>} />
      ) : <ProfileCard u={{ ...u, manager: u.manager, kids: !!me.kidsMode?.active }} tree={tree} noPhotoHint={t("noPhoto")}
        action={<Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1 }}>
          <Button variant="outlined" startIcon={<EditRoundedIcon />} endIcon={<OpenInNewRoundedIcon fontSize="small" />}
            href={me.profileEditUrl} target="_blank" rel="noopener noreferrer" data-testid="profile-edit">{t("edit")}</Button>
          {u.photo && !me.tenant.demo && ( // imported photo: only the crop can be adjusted here
            <Button variant="outlined" startIcon={<CropRoundedIcon />} component={Link} href="/profile/edit" data-testid="profile-adjust-crop">
              {tph("adjust")}</Button>
          )}
        </Stack>}
        footer={<Typography variant="caption" color="text.secondary">{t("editHint")}</Typography>} />}
      {me.authMode === "manual" && <SecurityOffer />}
      {hasAdminAccess(u.role) && ( // admins + moderators: wide bar to the admin area
        <Button component={Link} href="/admin" variant="contained" size="large" fullWidth startIcon={<AdminPanelSettingsRoundedIcon />}
          sx={{ py: 1.5, fontWeight: 800 }} data-testid="profile-admin-bar">{isAdminRole(u.role) ? t("adminBar") : t("moderationBar")}</Button>
      )}
      {family && <KidsModeSetting />}
      {family && <div id="todos" style={{ scrollMarginTop: 72 }}><FamilyTodoCard selfId={personId} /></div>}
      {family && <InvitableRelativesCard />}
      {family && personId && <MyFamilyCard personId={personId} name={own?.person.displayName ?? u.displayName} canContribute={me.family?.canContribute ?? true} />}
      {family && <GedcomExportCard />}

      {!adminHost && <StatTiles items={[
        { label: tc("level"), value: me.level.level },
        { label: tc("points"), value: me.stats.points.toLocaleString(locale) },
        { label: t("streak"), value: `${me.stats.streakDays} 🔥` },
        { label: t("bestStreak"), value: me.stats.bestStreak },
      ]} />}

      {!adminHost && <LearnProgress />}

      {!adminHost && !u.guest && !me.tenant.demo && <InvitedList />}

      <Card><AccountMenuList /></Card>
    </Stack>
  );
}
