"use client";
import Link from "next/link";
import { Fragment, useState, type ReactNode } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Button, Card, CardContent, Chip, LinearProgress, Skeleton, Stack, Typography } from "@mui/material";
import PlayArrowRoundedIcon from "@mui/icons-material/PlayArrowRounded";
import LocalFireDepartmentRoundedIcon from "@mui/icons-material/LocalFireDepartmentRounded";
import TodayRoundedIcon from "@mui/icons-material/TodayRounded";
import QuizRoundedIcon from "@mui/icons-material/QuizRounded";
import CheckCircleRoundedIcon from "@mui/icons-material/CheckCircleRounded";
import CancelRoundedIcon from "@mui/icons-material/CancelRounded";
import { useEligibilityQuery, useLeaderboardQuery, useMeQuery, useQotdQuery } from "@/lib/api";
import WeekTopList from "@/components/WeekTopList";
import OptedOutNotice, { isOptedOut } from "@/components/OptedOutNotice";
import NotReleasedNotice, { isEmployee } from "@/components/NotReleasedNotice";
import TenantSwitcher from "@/components/TenantSwitcher";
import QuestionGateNotice from "@/components/QuestionGateNotice";
import TeamSetupNotice from "@/components/TeamSetupNotice";
import { LimitReachedAlert } from "@/components/DailyLimitNotice";
import { AboutTile, DailyBonusCard, HelpTile, InviteCard } from "@/components/HomeCards";
import { heroSx } from "@/theme";
import FamilyTodoCard from "@/components/family/FamilyTodoCard";
import { FamilyClaimPendingNotice } from "@/components/family/FamilyRadius";
import OrgChartButton from "@/components/OrgChartButton";
import FamilyTodayCard from "@/components/family/FamilyTodayCard";
import { useFamilyTodayQuery } from "@/lib/familyApi";
import ReportMessagesCard from "@/components/ReportMessagesCard";
import QuestionMessagesCard from "@/components/QuestionMessagesCard";
import QuestionsAboutMeCard from "@/components/QuestionsAboutMe";
import DuelHomeCard, { DUEL_HOME_MIN_ANSWERED } from "@/components/duel/DuelHomeCard";
import HomeChatUnread from "@/components/chat/HomeChatUnread";
import { KidsEndedToast, KidsIntroDialog } from "@/components/KidsModeSetting";

export default function HomePage() {
  const t = useTranslations("home");
  const tc = useTranslations("common");
  const tCreate = useTranslations("create");
  const td = useTranslations("daily");
  const locale = useLocale();
  const { data: me, refetch: refetchMe } = useMeQuery();
  const optedOut = isOptedOut(me);
  const employee = isEmployee(me); // closed mode, not yet released → don't call game endpoints
  const { data: qotd } = useQotdQuery(undefined, { skip: !me || optedOut || employee });
  const { data: elig } = useEligibilityQuery(undefined, { skip: !me || optedOut || employee });
  const { data: board } = useLeaderboardQuery("week");
  // family: today's birthdays, wedding anniversaries and death days (card above the hero)
  const { data: today } = useFamilyTodayQuery(undefined, { skip: !me || me.tenant.edition !== "family" || optedOut || employee });
  // one random number per card and visit: the order stays put while the page re-renders
  const [rnd] = useState(() => new Map<string, number>());
  if (!me) return null;
  if (optedOut) return <Stack spacing={2}><TenantSwitcher me={me} /><OptedOutNotice me={me} /></Stack>;

  const weekTop = (
    <Card>
      <CardContent>
        <Stack direction="row" sx={{ justifyContent: "space-between", alignItems: "center", mb: 1 }}>
          <Typography variant="h6">{t("weekTop")}</Typography>
          <Button component={Link} href="/leaderboard" size="small">→</Button>
        </Stack>
        {board && <WeekTopList rows={board.rows.slice(0, 5)} meId={me.user.id} locale={locale} />}
        {board && board.rows.length === 0 && <Typography color="text.secondary">—</Typography>}
      </CardContent>
    </Card>
  );
  if (employee) return <Stack spacing={2}><HomeChatUnread me={me} /><ReportMessagesCard count={me.reportMessages} /><QuestionMessagesCard count={me.questionMessages} /><QuestionsAboutMeCard count={me.questionsAboutMe} /><TenantSwitcher me={me} /><NotReleasedNotice me={me} />{weekTop}<HelpTile /><AboutTile /></Stack>;
  const s = me.stats;
  const accuracy = s.answered ? Math.round((s.correct / s.answered) * 100) : 0;
  const firstName = me.user.givenName || me.user.displayName.split(" ")[0];
  // Below greeting + play the cards come in a weighted random order (help and about always last).
  // Stats and the week's top climb towards the end of the week (Monday–Sunday): Fri, Sat and above all Sun.
  const weekend = [4.5, 1, 1, 1, 1, 2, 3][new Date().getDay()];
  const shuffled = (cards: { key: string; weight: number; node: ReactNode }[]) => cards
    .filter((c) => c.node)
    .map((c) => {
      if (!rnd.has(c.key)) rnd.set(c.key, Math.random());
      return { ...c, order: rnd.get(c.key)! ** (1 / c.weight) }; // Efraimidis–Spirakis: higher weight → likelier first
    })
    .sort((a, b) => b.order - a.order)
    .map((c) => <Fragment key={c.key}>{c.node}</Fragment>);

  return (
    <Stack spacing={2}>
      <KidsEndedToast />
      <KidsIntroDialog />
      {/* family: unread chat messages – above everything else */}
      <HomeChatUnread me={me} />
      {/* staff answers to own question reports and moderation messages on own questions: above everything else */}
      <ReportMessagesCard count={me.reportMessages} />
      <QuestionMessagesCard count={me.questionMessages} />
      {/* family: "about someone else" questions others asked about me – accept or reject */}
      <QuestionsAboutMeCard count={me.questionsAboutMe} />
      <TenantSwitcher me={me} />
      {/* live 1:1 duel: at the top (players who can play only – opted-out/unreleased returned above); new players see
          it only after their first DUEL_HOME_MIN_ANSWERED questions (a running duel still shows) */}
      {!me.teamSetup?.blocked && <DuelHomeCard skip={!!me.adminMode?.on} newPlayer={s.answered < DUEL_HOME_MIN_ANSWERED} />}
      {me.tenant.edition === "family" && <FamilyTodayCard today={today} userId={me.user.id} selfName={firstName} />}
      <Card sx={heroSx} data-testid="hero">
        <CardContent sx={{ p: 3 }}>
          <Stack direction="row" sx={{ justifyContent: "space-between", alignItems: "flex-start" }}>
            <Box>
              <Stack direction="row" spacing={0.5} sx={{ alignItems: "center" }}>
                <Typography variant="h5">{t("greeting", { name: firstName })}</Typography>
                {/* family: own place in the family tree; company: own place in the org chart */}
                {!me.user.guest && <OrgChartButton userId={me.user.id} familyPersonId={me.family?.personId} color="inherit" sx={{ opacity: 0.9 }} />}
              </Stack>
              <Stack direction="row" spacing={0.5} sx={{ alignItems: "center", mt: 0.5, opacity: 0.95 }}>
                <LocalFireDepartmentRoundedIcon fontSize="small" />
                <Typography variant="body2" sx={{ fontWeight: 600 }}>{t("streak", { days: s.streakDays })}</Typography>
              </Stack>
            </Box>
            <Chip label={tc("online", { count: Math.max(me.online, 1) })} size="small"
              sx={{ background: "var(--gw-hero-chip)", color: "var(--gw-hero-fg)" }} />
          </Stack>
          <Typography sx={{ mt: 2, opacity: 0.9 }}>{t("playHint")}</Typography>
          <Button component={Link} href="/play" size="large" variant="contained" startIcon={<PlayArrowRoundedIcon />} disabled={me.teamSetup?.blocked}
            sx={{ mt: 2, background: "var(--gw-hero-btn-bg)", color: "var(--gw-hero-btn-fg)", "&:hover": { background: "var(--gw-hero-btn-bg)", opacity: 0.92 } }}
            fullWidth data-testid="play-button">
            {t("play")}
          </Button>
        </CardContent>
      </Card>

      {me.teamSetup?.blocked && <TeamSetupNotice people={me.teamSetup.people} need={me.teamSetup.need} withInvite={false} />}
      <FamilyClaimPendingNotice />
      {me.questionGate?.locked && <QuestionGateNotice gate={me.questionGate} credits={s.credits} />}
      {!!me.questionsToday?.limit && me.questionsToday.used >= me.questionsToday.limit && (
        <LimitReachedAlert usage={me.questionsToday} onExpired={refetchMe} />
      )}

      {shuffled([
        { key: "todos", weight: 2, node: me.tenant.edition === "family" && !me.user.guest && !!me.family?.todos && <FamilyTodoCard selfId={me.family.personId} compact /> },
        { key: "qotd", weight: qotd?.available && !qotd.played ? 3 : 1, node: (
      <Card>
        <CardContent>
          <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1 }}>
            <TodayRoundedIcon color="secondary" />
            <Typography variant="h6">{qotd?.personal ? t("qotdPersonal") : t("qotd")}</Typography>
          </Stack>
          {!qotd ? <Skeleton height={48} /> : !qotd.available ? (
            <Typography color="text.secondary">{t("qotdNone")}</Typography>
          ) : qotd.played ? (
            <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
              {qotd.correct ? <CheckCircleRoundedIcon color="success" /> : <CancelRoundedIcon color="error" />}
              <Typography>{qotd.correct ? t("qotdDoneCorrect") : t("qotdDoneWrong")}</Typography>
            </Stack>
          ) : (
            <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5} sx={{ alignItems: { sm: "center" }, justifyContent: "space-between" }}>
              <Typography color="text.secondary">{t("qotdHint", { bonus: qotd.bonus })}</Typography>
              <Button component={Link} href="/play?qotd=1" variant="contained" color="secondary">{t("qotdStart")}</Button>
            </Stack>
          )}
          {/* Only show the streak once the question of the day is played and more than 5 questions were answered today */}
          {qotd?.played && me.daily && me.daily.answeredToday > 5 && (
            <Stack direction="row" spacing={0.5} sx={{ alignItems: "center", mt: 1.5, color: "warning.main" }} data-testid="qotd-streak">
              <LocalFireDepartmentRoundedIcon fontSize="small" />
              <Typography variant="body2" sx={{ fontWeight: 700 }}>{td("already", { days: me.daily.streak })}</Typography>
            </Stack>
          )}
        </CardContent>
      </Card>
        ) },
        { key: "credits", weight: s.credits > 0 ? 2 : 1, node: (
      <Card>
        <CardContent>
          <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1 }}>
            <QuizRoundedIcon color="primary" />
            <Typography variant="h6">
              {s.credits === 0 && (elig?.totalQuestions ?? 0) > 0 ? t("creditsUsedUp") : t("credits", { count: s.credits })}
            </Typography>
          </Stack>
          {s.credits === 0 && (elig?.totalQuestions ?? 0) > 0 && (
            <Typography sx={{ mb: 1 }} data-testid="credits-praise">{t("creditsPraise", { count: elig?.totalQuestions ?? 0 })}</Typography>
          )}
          <Typography variant="body2" sx={{ fontWeight: 700, mb: 0.5 }} data-testid="home-credits">{tCreate("credits", { count: s.credits })}</Typography>
          <Typography variant="body2" color="text.secondary" sx={{ mb: 1 }}>
            {t("creditProgress", { left: Math.max(0, (s.creditNeeded ?? 10) - s.creditProgress) })}
          </Typography>
          <Typography variant="body2" color="text.secondary" sx={{ mb: 1 }} data-testid="credits-explain">{t("creditsExplain")}</Typography>
          <LinearProgress variant="determinate" value={Math.min(100, (s.creditProgress / (s.creditNeeded ?? 10)) * 100)} sx={{ height: 10, borderRadius: 5, mb: 1.5 }} />
          <Button component={Link} href="/create" variant={s.credits > 0 ? "contained" : "outlined"} disabled={s.credits === 0}>
            {t("createNow")}
          </Button>
        </CardContent>
      </Card>
        ) },
        { key: "invite", weight: 0.6, node: !me.user.guest && !me.tenant.demo && <InviteCard /> }, // demo tenants: no invitations
        // the longer the streak, the further up
        { key: "daily", weight: 1 + Math.min(me.daily?.streak ?? 0, 10) * 0.4, node: me.daily && <DailyBonusCard daily={me.daily} /> },
        { key: "stats", weight: weekend, node: (
      <Box sx={{ display: "grid", gridTemplateColumns: "repeat(3, 1fr)", gap: 1.5 }}>
        {[
          { label: t("answered"), value: s.answered.toLocaleString(locale) },
          { label: t("accuracy"), value: `${accuracy} %` },
          { label: t("bestCombo"), value: `${s.bestCombo}×` },
        ].map((x) => (
          <Card key={x.label}>
            <CardContent sx={{ textAlign: "center", py: 2, "&:last-child": { pb: 2 } }}>
              <Typography variant="h5">{x.value}</Typography>
              <Typography variant="caption" color="text.secondary">{x.label}</Typography>
            </CardContent>
          </Card>
        ))}
      </Box>
        ) },
        { key: "weekTop", weight: weekend, node: weekTop },
      ])}

      <HelpTile />
      <AboutTile />
    </Stack>
  );
}
