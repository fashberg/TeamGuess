"use client";
import { use, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Button, CircularProgress, Stack } from "@mui/material";
import ArrowBackRoundedIcon from "@mui/icons-material/ArrowBackRounded";
import { isRateLimited, usePersonQuery } from "@/lib/api";
import ProfileCard, { StatTiles } from "@/components/ProfileCard";
import MessageDialog from "@/components/MessageDialog";
import ChatWithButton from "@/components/chat/ChatWithButton";
import OrgChartButton from "@/components/OrgChartButton";
import FamilyRestroomRoundedIcon from "@mui/icons-material/FamilyRestroomRounded";
import { useSwipe } from "@/lib/useSwipe";

/** Public profile of a colleague – like /profile, just without actions. */
export default function PersonPage({ params }: { params: Promise<{ id: string }> }) {
  const { id } = use(params);
  const t = useTranslations("profile");
  const tc = useTranslations("common");
  const tf = useTranslations("family");
  const locale = useLocale();
  const { data, isLoading, isError, error } = usePersonQuery(id);
  const router = useRouter();
  // Mobile: swipe left = back to home, right or up = send a message (not on one's own profile)
  const [messageOpen, setMessageOpen] = useState(false);
  const canMessage = !!data && !data.self && !!data.user.email; // demo guests have no email
  useSwipe({
    left: () => router.push("/"),
    right: () => { if (canMessage) setMessageOpen(true); },
    up: () => { if (canMessage) setMessageOpen(true); },
  });
  if (isLoading) return <CircularProgress sx={{ mx: "auto", display: "block", mt: 6 }} />;
  if (isRateLimited(error)) return <Alert severity="warning" data-testid="lookup-limited">{tc("lookupLimited")}</Alert>;
  if (isError || !data) return <Alert severity="info">{t("notFound")}</Alert>;
  return (
    <Stack spacing={2} data-testid="public-profile">
      <Button component={Link} href="/" startIcon={<ArrowBackRoundedIcon />} sx={{ alignSelf: "flex-start" }} color="inherit"
        onClick={(e) => { if (window.history.length > 1) { e.preventDefault(); window.history.back(); } }}>
        {tc("back")}
      </Button>
      <ProfileCard u={data.user} tree={!data.user.guest && <OrgChartButton userId={data.user.id} familyPersonId={data.user.familyPersonId} />} />
      <StatTiles items={[
        { label: tc("level"), value: data.level.level },
        { label: tc("points"), value: data.stats.points.toLocaleString(locale) },
        { label: t("streak"), value: `${data.stats.streakDays} 🔥` },
        { label: t("bestStreak"), value: data.stats.bestStreak },
      ]} />
      {/* family tenants: chat in TeamGuess (players with a login – every profile here belongs to one) */}
      <ChatWithButton userId={data.user.id} self={data.self || !!data.user.guest} size="large" fullWidth sx={{ py: 1.5, fontWeight: 800 }} />
      {canMessage && <MessageDialog open={messageOpen} onClose={() => setMessageOpen(false)} userId={data.user.id}
        name={data.user.displayName} email={data.user.email} />}
      {data.user.familyPersonId && ( // family tenants: wide bar at the bottom → the person's family page
        <Button component={Link} href={`/family/${data.user.familyPersonId}`} variant="contained" size="large" fullWidth
          startIcon={<FamilyRestroomRoundedIcon />} sx={{ py: 1.5, fontWeight: 800 }} data-testid="profile-family-link">{tf("showInFamily")}</Button>
      )}
    </Stack>
  );
}
