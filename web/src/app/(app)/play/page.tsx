"use client";
import { Suspense, useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useLocale, useTranslations } from "next-intl";
import {
  Alert, AlertTitle, Box, Button, ButtonBase, Card, CardContent, Chip, CircularProgress, Dialog, DialogContent,
  IconButton, LinearProgress, Stack, Tooltip, Typography, Zoom,
} from "@mui/material";
import { keyframes } from "@mui/material/styles";
import SkipNextRoundedIcon from "@mui/icons-material/SkipNextRounded";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import AutoAwesomeRoundedIcon from "@mui/icons-material/AutoAwesomeRounded";
import PersonPinRoundedIcon from "@mui/icons-material/PersonPinRounded";
import BusinessRoundedIcon from "@mui/icons-material/BusinessRounded";
import TagRoundedIcon from "@mui/icons-material/TagRounded";
import LocalFireDepartmentRoundedIcon from "@mui/icons-material/LocalFireDepartmentRounded";
import LightbulbRoundedIcon from "@mui/icons-material/LightbulbRounded";
import { useAdminModeSwitch } from "@/lib/useAdminMode";
import { type ApiError, errorCode, useAnswerMutation, useInstanceResultMutation, useMeQuery, useNextQuestionMutation, useQotdStartMutation, useShownMutation, useSkipMutation } from "@/lib/api";
import { mediaUrl, optionLabel, useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { audio } from "@/lib/audio";
import type { AnswerResult, DailyUsage, QuestionGate, QuestionView } from "@/lib/types";
import QuestionGateNotice from "@/components/QuestionGateNotice";
import TeamSetupNotice from "@/components/TeamSetupNotice";
import DailyLimitNotice from "@/components/DailyLimitNotice";
import { returningToPlay, setBlocked } from "@/lib/playSession";
import PersonAvatar from "@/components/PersonAvatar";
import { PhotoOverlay } from "@/components/PhotoPeek";
import PhotoOptionButton from "@/components/PhotoOptionButton";
import { DuelOfferButton, useDuelOffer } from "@/components/duel/DuelOffer";
import MatureBadge from "@/components/MatureBadge";
import RevealSheet, { REVEAL_CORRECT, REVEAL_WRONG } from "@/components/RevealSheet";
import MessageDialog from "@/components/MessageDialog";
import { useSwipe } from "@/lib/useSwipe";
import OptedOutNotice, { isOptedOut } from "@/components/OptedOutNotice";
import NotReleasedNotice, { isEmployee } from "@/components/NotReleasedNotice";
import { gradientText } from "@/theme";

const QOTD_SONG = "/api/media/audio/qotd-tick-tack.mp3"; // „Tick Tack QotD“ (Suno, Folke Ashberg)
const POPUP_LOCK_MS = 900; // level-up/reward popups ignore input this long after opening
const SPEED_WINDOW = 10_000; // Speed-Bonus
const ANSWER_TIME = 60_000;  // after that the question counts as answered wrong (deadline from issue, server-side; kids mode: 120 s)
const SHOWN_FALLBACK = 2_000; // images take too long → confirm display at the latest then
const RETRY_DELAYS = [1_000, 2_000, 4_000]; // resend answer/question on network/server errors

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
const httpStatus = (e: unknown) => (e as { status?: number | string } | undefined)?.status;
/** Network error, timeout or 5xx → retry (same instance, the server is idempotent). */
const retryable = (e: unknown) => {
  const st = httpStatus(e);
  return st === "FETCH_ERROR" || st === "TIMEOUT_ERROR" || st === "PARSING_ERROR" || (typeof st === "number" && st >= 500);
};
async function withRetry<T>(fn: () => Promise<T>, onRetry?: () => void): Promise<T> {
  for (let i = 0; ; i++) {
    try {
      return await fn();
    } catch (e) {
      if (i >= RETRY_DELAYS.length || !retryable(e)) throw e;
      onRetry?.();
      await sleep(RETRY_DELAYS[i]);
    }
  }
}
/** Preload and decode an image (errors count as loaded – the page then just shows no image). */
const preload = (src: string) => new Promise<void>((resolve) => {
  const img = new Image();
  img.onload = () => { img.decode().catch(() => undefined).finally(() => resolve()); };
  img.onerror = () => resolve();
  img.src = src;
});
const shake = keyframes`0%,100%{transform:translateX(0)}25%{transform:translateX(-6px)}75%{transform:translateX(6px)}`;
const lampOn = keyframes`0%{opacity:0;transform:scale(.4)}60%{opacity:1;transform:scale(1.2)}100%{opacity:1;transform:scale(1)}`;
const lampGlow = keyframes`0%,100%{filter:drop-shadow(0 0 2px rgba(255,193,7,.6))}50%{filter:drop-shadow(0 0 8px rgba(255,193,7,1))}`;

/** Demo tenants: small lamp lighting up on the correct answer (server sends hint.index only there). */
function HintLamp({ onPhoto }: { onPhoto?: boolean }) {
  const t = useTranslations("play");
  return (<>
    {/* small flag: the hint only exists in demo tenants */}
    <Box data-testid="hint-demo-flag" aria-hidden sx={{ position: "absolute", ...(onPhoto ? { top: 38, right: 4 } : { top: -9, right: 10 }),
      px: 0.75, py: 0.1, borderRadius: "6px", bgcolor: "#FFC107", color: "#3d2e00", fontSize: 9.5, fontWeight: 800, lineHeight: 1.5,
      letterSpacing: 0.2, whiteSpace: "nowrap", pointerEvents: "none", boxShadow: "0 1px 3px rgba(0,0,0,.25)", animation: `${lampOn} .45s ease-out both` }}>
      {t("hintDemoOnly")}
    </Box>
    <Box data-testid="hint-lamp" aria-hidden sx={{ position: "absolute", width: 28, height: 28, borderRadius: "50%",
      // photo answers: top-right corner; text answers: vertically centered at the right edge
      ...(onPhoto ? { top: 6, right: 6 } : { top: "calc(50% - 14px)", right: 12 }),
      display: "grid", placeItems: "center", bgcolor: onPhoto ? "rgba(0,0,0,0.55)" : "transparent", pointerEvents: "none",
      animation: `${lampOn} .45s ease-out both` }}>
      <LightbulbRoundedIcon sx={{ fontSize: 22, color: "#FFC107", animation: `${lampGlow} 1.6s ease-in-out infinite` }} />
    </Box>
  </>);
}

function PlayInner() {
  const t = useTranslations("play");
  const tp = useTranslations("photoPeek");
  const th = useTranslations("home");
  const tCreate = useTranslations("create");
  const tNav = useTranslations("nav");
  const locale = useLocale();
  const router = useRouter();
  const params = useSearchParams();
  const isQotd = params.get("qotd") === "1";
  const dispatch = useAppDispatch();
  const { data: me } = useMeQuery();
  // playing is always as an ordinary player: admin mode goes off (the server does the same on /game/next)
  const adminMode = useAdminModeSwitch();
  const adminOn = !!me?.adminMode?.on;
  useEffect(() => { if (adminOn) void adminMode.toggle(false); }, [adminOn]); // eslint-disable-line react-hooks/exhaustive-deps
  const [fetchNext, nextState] = useNextQuestionMutation();
  const [startQotd, qotdState] = useQotdStartMutation();
  const [answer] = useAnswerMutation();
  const [skip] = useSkipMutation();
  const [ackShown] = useShownMutation();
  const [fetchResult] = useInstanceResultMutation();
  const [question, setQuestion] = useState<QuestionView | null>(null);
  // Question photo enlarged (tap/click/Enter opens, tap anywhere/Escape closes); closes with every new question
  const [photoOpen, setPhotoOpen] = useState(false);
  const closePhoto = useCallback(() => setPhotoOpen(false), []);
  useEffect(() => setPhotoOpen(false), [question?.id]);
  // Timing (performance.now()): question received, deadline (issue + 60 s per server), display confirmed
  const [timing, setTiming] = useState<{ received: number; deadline: number; shown: number | null }>({ received: 0, deadline: 0, shown: null });
  const rttRef = useRef<number | undefined>(undefined); // round-trip time of the display confirmation
  const [sending, setSending] = useState(false);       // answer in flight (incl. retries)
  const sendingRef = useRef(false);
  const [sendFailed, setSendFailed] = useState(false); // all retries failed → "Try again" button
  const pendingRef = useRef<{ id: string; choice: number | null; clientElapsedMs?: number; rttMs?: number } | null>(null);
  const [loading, setLoading] = useState(false);
  const [result, setResult] = useState<AnswerResult | null>(null);
  const [chosen, setChosen] = useState<number | null>(null);
  const [levelUp, setLevelUp] = useState<number | null>(null);
  type Reward = { correct: number; first: boolean; blocked: boolean; credits: number };
  const [reward, setReward] = useState<Reward | null>(null); // new own question unlocked
  const [rewardQueued, setRewardQueued] = useState<Reward | null>(null);
  // Level-up/reward popups: ignore input briefly after opening, so taps meant for the answer/next button
  // don't hit the popup (or its backdrop) by accident
  const [popupLocked, setPopupLocked] = useState(false);
  useEffect(() => {
    if (levelUp === null && reward === null) return;
    setPopupLocked(true);
    const id = setTimeout(() => setPopupLocked(false), POPUP_LOCK_MS);
    return () => clearTimeout(id);
  }, [levelUp, reward]);
  const lockProps = {
    disableEscapeKeyDown: popupLocked,
    onKeyDownCapture: (e: React.KeyboardEvent) => { if (popupLocked) { e.preventDefault(); e.stopPropagation(); } },
    slotProps: { paper: { sx: { pointerEvents: popupLocked ? "none" : undefined } } },
  } as const;
  const showReward = async (r: Reward) => {
    setReward(r);
    void audio.play("levelup");
    const confetti = (await import("canvas-confetti")).default;
    confetti({ particleCount: 120, spread: 100, origin: { y: 0.5 }, colors: ["#6c4dff", "#ff4d8d", "#ffd166"] });
  };
  const [error, setError] = useState<string | null>(null);
  const [now, setNow] = useState(() => performance.now());
  const [gate, setGate] = useState<QuestionGate | null>(null);
  const [limitInfo, setLimitInfo] = useState<DailyUsage | null>(null);
  const loadedRef = useRef(false);
  // After answering, the result sheet slides up from the bottom: scroll to the top so the (dimmed) question stays visible above it
  useEffect(() => {
    if (result) window.scrollTo({ top: 0, behavior: "smooth" });
  }, [result]);

  const showQuestion = useCallback((q: QuestionView | null) => {
    const received = performance.now();
    rttRef.current = undefined;
    // Already shown before reload: clock keeps running from the earlier confirmation
    const shown = q?.shownElapsedMs != null ? received - q.shownElapsedMs : null;
    setTiming({ received, deadline: received + (q?.remainingMs ?? (q?.answerSeconds ? q.answerSeconds * 1000 : ANSWER_TIME)), shown });
    setQuestion(q);
  }, []);

  const load = useCallback(async () => {
    setResult(null);
    setChosen(null);
    setError(null);
    setSendFailed(false);
    pendingRef.current = null;
    setLoading(true);
    try {
      if (isQotd) {
        const st = await withRetry(() => startQotd().unwrap());
        showQuestion(st.question ?? null);
      } else {
        // 429 too_fast (per-person rate limit): wait briefly and retry
        let q: QuestionView | null = null;
        for (let i = 0; !q; i++) {
          try {
            q = await withRetry(() => fetchNext().unwrap());
          } catch (e) {
            if (errorCode(e) !== "too_fast" || i >= 5) throw e;
            const wait = ((e as ApiError).data as { retryAfterMs?: number } | undefined)?.retryAfterMs ?? 1_200;
            await sleep(Math.min(Math.max(wait, 200), 5_000));
          }
        }
        showQuestion(q);
      }
    } catch (e) {
      setQuestion(null);
      const code = retryable(e) ? "network" : errorCode(e) ?? "error";
      if (code === "questions_required") setGate(((e as ApiError).data as { gate?: QuestionGate } | undefined)?.gate ?? null);
      if (code === "daily_limit") setLimitInfo(((e as ApiError).data as DailyUsage | undefined) ?? null);
      setError(code);
    } finally {
      setLoading(false);
    }
  }, [fetchNext, startQotd, isQotd, showQuestion]);

  // Confirm display once question and all images are loaded (after 2 s at the latest) – the clock starts here
  useEffect(() => {
    if (!question) return;
    const id = question.id;
    const ack = () => {
      const t0 = performance.now();
      ackShown({ id }).unwrap().then(() => { rttRef.current = Math.round(performance.now() - t0); }).catch(() => undefined);
    };
    if (timing.shown !== null) { ack(); return; } // already confirmed before reload: server changes nothing, only measures RTT
    let done = false;
    const markShown = () => {
      if (done) return;
      done = true;
      setTiming((tm) => (tm.shown === null ? { ...tm, shown: performance.now() } : tm));
      ack();
    };
    const urls = [question.image, ...question.options.map((o) => o.image)].filter((u): u is string => !!u).map((u) => mediaUrl(u)!);
    const fallback = setTimeout(markShown, SHOWN_FALLBACK);
    void Promise.all(urls.map(preload)).then(markShown);
    return () => { done = true; clearTimeout(fallback); };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [question?.id]);

  // Background music: controlled by playSession (keeps playing during profile detours); off on daily limit/question lock
  const blocked = error === "daily_limit" || error === "questions_required";
  useEffect(() => { setBlocked(blocked); }, [blocked]);
  // Question of the day: dedicated song (also on the result), then back to the playlist
  useEffect(() => {
    if (!isQotd) return;
    audio.setSpecial(QOTD_SONG);
    return () => audio.setSpecial(null);
  }, [isQotd]);
  // Back from a profile detour → first "Ready? Go!", so the timer doesn't start immediately
  const [ready, setReady] = useState(() => !returningToPlay() || isQotd);

  const optedOut = isOptedOut(me);
  const employee = isEmployee(me); // not yet released → /game/* would return 403 not_released
  // 1:1 duel: on the waiting list with someone else waiting (or challenged meanwhile) → offered on the result card
  const duelOffer = useDuelOffer(!me || optedOut || employee || adminOn);
  useEffect(() => {
    if (loadedRef.current || !me || optedOut || employee || !ready) return;
    loadedRef.current = true;
    void load();
  }, [load, me, optedOut, employee, ready]);

  // Tick for speed bonus and remaining time bars
  useEffect(() => {
    if (!question || result) return;
    const id = setInterval(() => setNow(performance.now()), 100);
    return () => clearInterval(id);
  }, [question, result]);
  // Time's up (deadline from issue) → automatically count as wrong (server checks this too)
  useEffect(() => {
    if (!question || result || sendingRef.current || chosen !== null || timing.shown === null) return;
    if (now >= timing.deadline) void onAnswer(-1);
  });


  const showResult = async (res: AnswerResult) => {
    setResult(res);
    if (res.skipped) return;
    if (res.correct) void audio.play("correct");
    else { void audio.play("wrong"); navigator.vibrate?.(120); }
    if (res.levelUp) {
      setLevelUp(res.level.level);
      setTimeout(() => void audio.play("levelup"), 500);
      const confetti = (await import("canvas-confetti")).default;
      confetti({ particleCount: 160, spread: 90, origin: { y: 0.6 } });
    }
    if (res.dailyBonus > 0) {
      dispatch(pushToast({ message: t("dailyApplied", { points: res.dailyBonus }), severity: "success" }));
      const confetti = (await import("canvas-confetti")).default;
      confetti({ particleCount: 90, spread: 70, origin: { y: 0.7 } });
    }
    if (res.creditEarned) {
      const r = { correct: res.correctTotal, first: res.ownQuestions === 0, blocked: res.createBlocked, credits: res.credits };
      if (res.levelUp) setRewardQueued(r); // show level-up first, then the reward
      else setTimeout(() => void showReward(r), 600);
    }
  };

  // Send answer or skip: on network/server errors retry up to 3× (1/2/4 s); on
  // 409 already_answered (first attempt did arrive) load the stored result.
  const submit = async () => {
    const p = pendingRef.current;
    if (!p || sendingRef.current) return;
    sendingRef.current = true;
    setSendFailed(false);
    const visible = () => setSending(true);
    const slow = setTimeout(visible, 400);
    try {
      let res: AnswerResult;
      try {
        res = await withRetry(() => (p.choice === null ? skip({ id: p.id })
          : answer({ id: p.id, choice: p.choice, clientElapsedMs: p.clientElapsedMs, rttMs: p.rttMs })).unwrap(), visible);
      } catch (e) {
        if (errorCode(e) !== "already_answered") throw e;
        res = await withRetry(() => fetchResult(p.id).unwrap(), visible);
      }
      pendingRef.current = null;
      await showResult(res);
    } catch (e) {
      if (retryable(e)) setSendFailed(true);
      else { pendingRef.current = null; setError(errorCode(e) ?? "error"); }
    } finally {
      clearTimeout(slow);
      sendingRef.current = false;
      setSending(false);
    }
  };

  const onAnswer = async (idx: number) => {
    if (!question || result || pendingRef.current || timing.shown === null) return;
    setChosen(idx);
    pendingRef.current = { id: question.id, choice: idx, rttMs: rttRef.current,
      clientElapsedMs: Math.max(0, Math.round(performance.now() - timing.shown)) };
    await submit();
  };

  const closeLevelUp = () => {
    setLevelUp(null);
    if (rewardQueued) { void showReward(rewardQueued); setRewardQueued(null); }
  };

  const onSkip = async () => {
    if (!question || result || pendingRef.current) return;
    pendingRef.current = { id: question.id, choice: null };
    await submit();
  };

  const onNext = () => {
    if (isQotd) router.push("/");
    else void load();
  };

  // Keyboard: 1–4 answer, Enter/Space = next, S = skip (popups close with Escape via MUI)
  useEffect(() => {
    const h = (e: KeyboardEvent) => {
      if (!question || e.repeat || e.ctrlKey || e.metaKey || e.altKey) return;
      if (document.querySelector('[role="dialog"]')) return; // open popup: keys belong to the popup
      const target = e.target as HTMLElement | null;
      if (target?.closest("input, textarea, [contenteditable=true]")) return;
      const onButton = !!target?.closest("button, a");
      if (!result && ["1", "2", "3", "4"].includes(e.key)) void onAnswer(Number(e.key) - 1);
      else if (result && (e.key === "Enter" || e.key === " ")) {
        e.preventDefault(); // no scrolling / no extra button click
        if (!onButton || target?.dataset.testid === "next") onNext();
      } else if (!result && e.key.toLowerCase() === "s") void onSkip();
    };
    window.addEventListener("keydown", h);
    return () => window.removeEventListener("keydown", h);
  });

  // Mobile: swipe left = skip (open question) or next question (after the result), right = home,
  // up (on a result with a revealed person) = message the person
  const [messageOpen, setMessageOpen] = useState(false);
  const revealId = result && !result.skipped ? result.reveal?.userId : undefined;
  // family: a revealed person without a login still gets the dialog ("not signed up yet")
  const familyTenant = me?.tenant.edition === "family";
  const revealNoLogin = familyTenant && !!result && !result.skipped && !revealId && !!result.reveal?.personId && !result.reveal.pet;
  const canMessage = !!revealId || revealNoLogin;
  useSwipe({
    left: () => { if (!question) return; if (result) onNext(); else void onSkip(); },
    right: () => router.push("/"),
    up: () => { if (canMessage) setMessageOpen(true); },
  });

  if (me && optedOut) return <OptedOutNotice me={me} />;
  if (me && (employee || error === "not_released")) return <NotReleasedNotice me={me} />;
  if (!ready) {
    return (
      <Stack spacing={3} sx={{ alignItems: "center", justifyContent: "center", minHeight: "55vh", textAlign: "center" }} data-testid="play-ready">
        <Typography variant="h4" sx={{ fontWeight: 800, ...gradientText }}>{t("readyTitle")}</Typography>
        <Typography color="text.secondary">{t("readyText")}</Typography>
        <Button variant="contained" size="large" autoFocus onClick={() => { audio.unlock(); setReady(true); }}
          sx={{ px: 6, py: 1.5, fontSize: "1.2rem", borderRadius: 99 }} data-testid="play-go">{t("readyGo")}</Button>
      </Stack>
    );
  }
  if (loading || nextState.isLoading || qotdState.isLoading) {
    return <Box sx={{ display: "grid", placeItems: "center", minHeight: "50vh" }}><CircularProgress /></Box>;
  }
  if (error === "questions_required" && gate && me) return <QuestionGateNotice gate={gate} credits={me.stats.credits} />;
  if (error === "daily_limit") return <DailyLimitNotice usage={limitInfo} onReady={() => void load()} />;
  if (error === "family_view_too_small") return (
    // visibility filter: too few relatives within the player's range for any question
    <Stack spacing={2} sx={{ mt: 4 }} data-testid="family-view-too-small">
      <Alert severity="info" icon={<span>🌳</span>}>
        <AlertTitle>{t("familyViewTooSmallTitle")}</AlertTitle>
        {t("familyViewTooSmallText")}
        <Stack direction="row" spacing={1} sx={{ mt: 1.5, flexWrap: "wrap", rowGap: 1 }}>
          <Button component={Link} href="/family" variant="contained" size="small" data-testid="family-view-to-family">{t("familyViewTooSmallFamily")}</Button>
          <Button component={Link} href="/settings#family-radius" variant="outlined" size="small" data-testid="family-view-to-settings">{t("familyViewTooSmallSettings")}</Button>
        </Stack>
      </Alert>
      <Box><Button component={Link} href="/" variant="outlined">←</Button></Box>
    </Stack>
  );
  if (error === "too_few_people") return <TeamSetupNotice people={me?.teamSetup?.people ?? 0} need={me?.teamSetup?.need ?? 5} />;
  if (error && !question) {
    const msg = error === "no_question" || error === "qotd_unavailable" ? t("noQuestion") : error === "expired" ? t("expired")
      : error === "network" || error === "too_fast" || error === "internal" ? t("loadFailed") : error;
    const canRetry = error === "network" || error === "too_fast" || error === "internal";
    return (
      <Stack spacing={2} sx={{ alignItems: "center", mt: 6 }}>
        <Alert severity={canRetry ? "warning" : "info"} sx={{ width: "100%" }} data-testid="play-error">{msg}</Alert>
        <Stack direction="row" spacing={1}>
          <Button component={Link} href="/" variant="outlined">←</Button>
          {canRetry && <Button variant="contained" onClick={() => void load()} data-testid="play-retry">{t("retry")}</Button>}
        </Stack>
      </Stack>
    );
  }
  if (!question) return null;

  // Clock from display confirmation; the deadline (issue + 60 s) stays server-side → remaining time never longer than allowed
  const shown = timing.shown;
  const elapsed = shown === null ? 0 : Math.max(0, now - shown);
  const remaining = Math.max(0, timing.deadline - (shown === null ? timing.received : now));
  const speedLeft = Math.max(0, 1 - elapsed / SPEED_WINDOW);
  // After the speed bonus: remaining time bar (until the deadline, points drop to 10 %), red at 0 → question counts as wrong
  const restSpan = Math.max(1, timing.deadline - ((shown ?? timing.received) + SPEED_WINDOW));
  const restLeft = Math.min(1, remaining / restSpan);
  const inSpeed = elapsed < SPEED_WINDOW && remaining > 0;
  // Kids mode (2 min, slow answers never cost points): the rest bar runs down calmly – no red, no "points dropping".
  // The instance's answer time wins (a setting change mid-question doesn't change the running question).
  const kids = question.answerSeconds != null ? question.answerSeconds > 60 : !!me?.kidsMode?.active;
  const restSecs = Math.ceil(remaining / 1000);
  const restLabel = kids ? `${Math.floor(restSecs / 60)}:${String(restSecs % 60).padStart(2, "0")}` : `${restSecs} s`;
  const restAlarm = !kids && restLeft <= 0.2;
  const text = locale === "en" ? question.textEn || question.textDe : question.textDe || question.textEn;
  // photo of a person (company photo_* and family fam_photo_*): always a square crop, whatever the upload format
  const personPhoto = /^(fam_)?photo/.test(question.template ?? "");
  // person answers: avatar (photo, else initials) instead of the number
  const hasOptionImages = question.options.some((o) => o.image || o.person);
  // Demo tenants: hint lamp on the correct answer once afterMs have passed since the question was displayed
  const hintIndex = question.hint && !result && shown !== null && elapsed >= question.hint.afterMs ? question.hint.index : -1;
  // Reveal grid: 4 side by side if all answers are short, else 2×2, very long answers one per row
  const labels = question.options.map((o) => optionLabel(o, locale));
  const longest = Math.max(...labels.map((l) => l.length));
  const longestWord = Math.max(...labels.flatMap((l) => l.split(/\s+/).map((w) => w.length)));
  const numericOptions = labels.every((l) => /^\d+$/.test(l.trim())); // count questions: big numbers
  // phones (~80 px per column at 4 columns) only fit ~6 characters per word at 1.05rem, wider screens ~8
  const cols = (word: number, total: number) =>
    longest <= total && longestWord <= word ? "repeat(4, minmax(0, 1fr))" : longest <= 26 && longestWord <= 15 ? "1fr 1fr" : "1fr";
  const revealColumns = { xs: cols(6, 9), sm: cols(8, 11) };
  const photoOnly = !!question.photoOnly;
  const daily = me?.daily;
  const dailyOpen = daily && daily.bonus > 0 && !daily.claimed && !question.isQotd;

  return (
    <Stack spacing={2}>
      {!result && <Stack direction="row" spacing={1} sx={{ alignItems: "center", flexWrap: "wrap", rowGap: 1 }}>
        <IconButton component={Link} href="/" size="small" aria-label="close" data-testid="play-close" sx={{ ml: -1 }}>
          <CloseRoundedIcon />
        </IconButton>
        {question.isQotd && <Chip color="secondary" label={`⭐ ${qotdState.data?.personal ? th("qotdPersonal") : th("qotd")}`} size="small" />}
        {question.category === "company" ? (
          <Chip icon={<BusinessRoundedIcon />} size="small" color="primary" variant="outlined" label={t("company")} data-testid="chip-company" />
        ) : question.category === "special" ? (
          <Tooltip title={t("specialHint")}>
            <Chip icon={<TagRoundedIcon />} size="small" color="secondary" variant="outlined" label={t("special")} data-testid="chip-special" />
          </Tooltip>
        ) : question.kind === "personalized" ? (
          <Chip icon={<PersonPinRoundedIcon />} size="small" color="primary" variant="outlined"
            label={question.creatorName ? t("personalizedBy", { name: question.creatorName }) : t("personalized")} />
        ) : (
          <Tooltip title={t("autogeneratedHint")}>
            <Chip icon={<AutoAwesomeRoundedIcon />} size="small" variant="outlined" label={t("autogenerated")} />
          </Tooltip>
        )}
        <Box sx={{ flex: 1 }} />
        {dailyOpen && (
          <Tooltip title={t("dailyProgressHint", { points: daily.bonus, needed: daily.needed })}>
            <Chip size="small" icon={<LocalFireDepartmentRoundedIcon />} color="warning" variant="outlined" data-testid="daily-progress"
              label={`${Math.min(daily.answeredToday, daily.needed)}/${daily.needed} · +${daily.bonus}`} />
          </Tooltip>
        )}
        {me && me.stats.combo > 1 && <Chip size="small" color="warning" label={t("combo", { combo: me.stats.combo })} />}
      </Stack>}

      {shown === null && !result && (
        <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", justifyContent: "center", py: 1 }} data-testid="play-preparing">
          <CircularProgress size={18} />
          <Typography variant="body2" color="text.secondary">{t("preparing")}</Typography>
        </Stack>
      )}
      {/* After answering: question + answers stay visible as dimmed context above the result sheet */}
      {/* compact so that the question incl. photo and all four answers fit on a phone screen without scrolling */}
      <Stack spacing={1.25} sx={{ visibility: shown === null && !result ? "hidden" : undefined,
        ...(result ? { opacity: 0.35, filter: "saturate(.6)", transition: "opacity .3s, filter .3s" } : {}) }}>
        <Card sx={{ overflow: "hidden" }}>
          {!result && (inSpeed ? (
            <LinearProgress variant="determinate" value={speedLeft * 100} color={kids || speedLeft > 0.3 ? "primary" : "warning"} data-testid="speed-bar"
              style={{ "--gw-progress": speedLeft * 100 } as React.CSSProperties} // used by skins that draw the bar themselves (rocket)
              sx={{ height: 4, "& .MuiLinearProgress-bar": { transition: "none" } }} />
          ) : (
            <Box data-testid="rest-bar" sx={{ position: "relative" }}>
              <LinearProgress variant="determinate" value={restLeft * 100} color={restAlarm ? "error" : "inherit"} data-kids={kids || undefined}
                style={{ "--gw-progress": restLeft * 100 } as React.CSSProperties}
                sx={{ height: 4, color: restAlarm ? undefined : "text.secondary", "& .MuiLinearProgress-bar": { transition: "none" } }} />
              <Typography variant="caption" color={restAlarm ? "error.main" : "text.secondary"} data-testid="rest-label"
                sx={{ position: "absolute", left: 0, right: 0, top: 6, textAlign: "center", fontSize: 11, lineHeight: 1.2, pointerEvents: "none" }}>
                {kids ? t("kidsNoRush") : t("pointsDropping")} · {restLabel}
              </Typography>
            </Box>
          ))}
          <CardContent sx={{ p: result ? 1.5 : { xs: 1.5, sm: 2.5 }, ...(!result && !inSpeed ? { pt: { xs: 3.25, sm: 3.5 } } : {}), // room for "Punkte sinken"
            "&:last-child": { pb: result ? 1.5 : { xs: 1.75, sm: 2.5 } } }}>
            {question.image && photoOpen && (
              <PhotoOverlay src={mediaUrl(question.image) ?? ""} alt={tp("questionPhoto")} onClose={closePhoto} testId="question-image-zoomed" />
            )}
            {question.image && (
              <Box sx={{ display: "flex", justifyContent: "center", mb: result ? 1 : 1.25 }}>
                <Box component="img" src={mediaUrl(question.image)} alt={tp("questionPhoto")} data-testid="question-image" className="gw-question-image"
                  role="button" tabIndex={0} aria-label={tp("enlarge")} aria-haspopup="dialog" draggable={false}
                  onClick={() => setPhotoOpen(true)}
                  onKeyDown={(e: React.KeyboardEvent) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); e.stopPropagation(); setPhotoOpen(true); } }}
                  onContextMenu={(e: React.MouseEvent) => e.preventDefault()}
                  sx={{ cursor: "zoom-in", WebkitTouchCallout: "none", userSelect: "none", WebkitUserSelect: "none", WebkitUserDrag: "none", maxWidth: "100%", maxHeight: result ? 96 : { xs: "min(190px, 22dvh)", sm: "min(260px, 27dvh)" }, borderRadius: result ? 2 : 4, objectFit: "cover",
                    aspectRatio: personPhoto ? "1 / 1" : undefined, objectPosition: personPhoto ? "50% 30%" : undefined, // faces sit in the upper third of portrait photos
                    width: personPhoto ? (result ? 96 : { xs: "min(190px, 22dvh)", sm: "min(260px, 27dvh)" }) : "auto", transition: "all .25s" }} />
              </Box>
            )}
            <Typography variant="h5" sx={{ textAlign: "center", fontSize: result ? "1rem" : { xs: "1.2rem", sm: "1.5rem" }, lineHeight: 1.25, transition: "font-size .25s" }} data-testid="question-text">
              {text}<MatureBadge mature={question.mature} />
            </Typography>
          </CardContent>
        </Card>

        {/* After answering: answers compact so the result stays visible – photos in one row, text answers in
            4, 2 or 1 column(s) depending on the longest answer (readable size, no words broken apart) */}
        <Box sx={{ display: "grid", gridTemplateColumns: result ? (photoOnly ? "repeat(4, minmax(0, 1fr))" : revealColumns) : photoOnly ? "1fr 1fr" : { xs: "1fr", sm: "1fr 1fr" },
          gap: result ? 0.5 : 1, maxWidth: photoOnly && !result ? "min(100%, 52dvh)" : undefined, mx: photoOnly ? "auto" : undefined, alignSelf: photoOnly ? "center" : undefined, width: "100%" }}>
          {question.options.map((o, i) => {
            const isCorrect = result && result.correctIndex === i && !result.skipped;
            const isWrongChoice = result && chosen === i && !result.correct;
            if (photoOnly) {
              return (
                <PhotoOptionButton key={i} image={o.image ?? ""} label={optionLabel(o, locale)}
                  onClick={() => onAnswer(i)} disabled={!!result} data-testid={`option-${i}`} aria-label={`${i + 1}`}
                  className={isCorrect || isWrongChoice ? "gw-option gw-option-photo gw-option-revealed" : "gw-option gw-option-photo"}
                  sx={{ p: 0, position: "relative", borderRadius: result ? "10px" : 4, overflow: "hidden", border: result ? 2 : 3, aspectRatio: "1 / 1",
                    borderColor: isCorrect ? REVEAL_CORRECT : isWrongChoice ? REVEAL_WRONG : "divider",
                    opacity: result && !isCorrect && !isWrongChoice ? 0.45 : 1, transition: "all .15s",
                    animation: isWrongChoice ? `${shake} .3s` : undefined,
                    "@media (hover: hover)": { "&:hover": result ? {} : { borderColor: "primary.main", transform: "translateY(-1px)" } } }}>
                  <Box component="img" src={mediaUrl(o.image ?? "")} alt="" sx={{ width: "100%", height: "100%", objectFit: "cover", display: "block" }} />
                  {hintIndex === i && <HintLamp onPhoto />}
                  {/* Image answers of company questions: optional caption */}
                  {optionLabel(o, locale) && (
                    <Typography data-testid={`option-caption-${i}`} sx={{ position: "absolute", left: 0, right: 0, bottom: 0, px: 0.75, py: result ? 0.25 : 0.75,
                      bgcolor: "rgba(0,0,0,0.6)", color: "#fff", fontWeight: 600, fontSize: result ? "0.6rem" : "0.85rem", lineHeight: 1.25, textAlign: "center",
                      overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                      {optionLabel(o, locale)}
                    </Typography>
                  )}
                </PhotoOptionButton>
              );
            }
            return (
              <ButtonBase key={i} onClick={() => onAnswer(i)} disabled={!!result} data-testid={`option-${i}`}
                className={isCorrect || isWrongChoice ? "gw-option gw-option-revealed" : "gw-option"}
                sx={{
                  justifyContent: result ? "center" : "flex-start", textAlign: result ? "center" : "left", p: result ? 0.75 : hasOptionImages ? 1 : 1.25,
                  borderRadius: result ? "10px" : 4, border: 2, minHeight: result ? 48 : 52, minWidth: 0,
                  borderColor: isCorrect ? REVEAL_CORRECT : isWrongChoice ? REVEAL_WRONG : "divider",
                  bgcolor: isCorrect ? REVEAL_CORRECT : isWrongChoice ? REVEAL_WRONG : "background.paper",
                  color: isCorrect || isWrongChoice ? "#fff" : "text.primary",
                  opacity: result && !isCorrect && !isWrongChoice ? 0.55 : 1,
                  transition: "all .15s", animation: isWrongChoice ? `${shake} .3s` : undefined,
                  "@media (hover: hover)": { "&:hover": result ? {} : { borderColor: "primary.main", transform: "translateY(-1px)" } }, // no sticky hover on touch
                }}>
                {result ? (
                  <Typography sx={{ fontWeight: 700, fontSize: numericOptions ? "1.6rem" : "1.05rem", lineHeight: 1.2, width: "100%", overflow: "hidden",
                    display: "-webkit-box", WebkitLineClamp: 2, WebkitBoxOrient: "vertical", hyphens: "auto", overflowWrap: "break-word" }}>
                    {optionLabel(o, locale)}
                  </Typography>
                ) : (
                <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", width: "100%" }}>
                  {hasOptionImages ? <PersonAvatar name={optionLabel(o, locale)} photo={o.image} size={56} />
                    : <Box sx={{ width: 28, height: 28, borderRadius: "50%", bgcolor: "action.hover", display: "grid", placeItems: "center",
                      fontWeight: 800, fontSize: 14, flexShrink: 0 }}>{i + 1}</Box>}
                  <Typography sx={{ fontWeight: 600, flex: 1, pr: hintIndex === i ? 3 : 0 }}>{optionLabel(o, locale)}</Typography>
                  {hintIndex === i && <HintLamp />}
                </Stack>
                )}
              </ButtonBase>
            );
          })}
        </Box>
      </Stack>

      {!result ? (
        sendFailed ? (
          <Alert severity="warning" data-testid="answer-failed"
            action={<Button color="inherit" size="small" onClick={() => void submit()} data-testid="answer-retry">{t("retry")}</Button>}>
            {t("sendFailed")}
          </Alert>
        ) : sending ? (
          <Stack direction="row" spacing={1} sx={{ alignItems: "center", justifyContent: "center", py: 0.75 }} data-testid="answer-sending">
            <CircularProgress size={16} />
            <Typography variant="body2" color="text.secondary">{t("sending")}</Typography>
          </Stack>
        ) : (
          <Button onClick={onSkip} startIcon={<SkipNextRoundedIcon />} color="inherit" disabled={chosen !== null}
            sx={{ alignSelf: "center", opacity: 0.7, mt: 1.5 }} data-testid="skip">
            {t("skip")}
          </Button>
        )
      ) : (
        <RevealSheet result={result} template={question.template} isQotd={isQotd} canMessage={canMessage} onNext={onNext} instanceId={question.id} kids={kids}
          correctLabel={question.options[result.correctIndex] ? optionLabel(question.options[result.correctIndex], locale) || undefined : undefined}
          correctImage={question.options[result.correctIndex]?.image}
          primaryAction={duelOffer && !isQotd ? <DuelOfferButton offer={duelOffer} /> : undefined} />
      )}

      <Dialog open={reward !== null} onClose={() => { if (!popupLocked) setReward(null); }} slots={{ transition: Zoom }}
        {...lockProps} data-testid="reward-dialog" data-locked={popupLocked || undefined}>
        <DialogContent sx={{ textAlign: "center", p: 4 }}>
          <Typography variant="h3" sx={{ mb: 1 }}>🎁</Typography>
          <Typography variant="h5" sx={{ ...gradientText }}>{t("rewardTitle")}</Typography>
          <Typography sx={{ mt: 1.5 }}>
            {t("rewardText", { count: reward?.correct ?? 0 })}{" "}
            {!reward?.blocked && <strong>{reward?.first ? t("rewardFirst") : t("rewardAnother")}</strong>}
          </Typography>
          <Chip label={tCreate("credits", { count: reward?.credits ?? 0 })} color="secondary" sx={{ mt: 1.5 }} />
          {reward?.blocked ? (
            <>
              <Typography sx={{ mt: 1.5 }}>{t("rewardBlocked")}</Typography>
              <Typography sx={{ mt: 1, fontWeight: 700 }}>{tCreate("motivateTitle")}</Typography>
              <Stack spacing={1} sx={{ mt: 3 }}>
                <Button variant="contained" size="large" onClick={() => router.push("/my-questions")} data-testid="reward-my-questions">{tNav("myQuestions")}</Button>
                <Button onClick={() => setReward(null)}>{t("rewardLater")}</Button>
              </Stack>
            </>
          ) : (
            <>
              <Typography color="text.secondary" sx={{ mt: 1.5 }}>{t("rewardQuestion")}</Typography>
              <Stack spacing={1} sx={{ mt: 3 }}>
                <Button variant="contained" size="large" onClick={() => router.push("/create")} data-testid="reward-create">{t("rewardYes")}</Button>
                <Button onClick={() => setReward(null)}>{t("rewardLater")}</Button>
              </Stack>
            </>
          )}
        </DialogContent>
      </Dialog>

      <Dialog open={levelUp !== null} onClose={() => { if (!popupLocked) closeLevelUp(); }} slots={{ transition: Zoom }}
        {...lockProps} data-testid="levelup-dialog" data-locked={popupLocked || undefined}>
        <DialogContent sx={{ textAlign: "center", p: 4 }}>
          <Typography variant="h3" sx={{ mb: 1 }}>🚀</Typography>
          <Typography variant="h5" sx={{ ...gradientText }}>
            {t("levelUp", { level: levelUp ?? 0 })}
          </Typography>
          {result?.gate?.locked ? (
            <>
              <Typography sx={{ mt: 1.5, fontWeight: 700 }} data-testid="gate-levelup">{t("gateLevelUp")}</Typography>
              <Typography color="text.secondary" sx={{ mt: 1 }}>{t("gateLevelUpText", { needed: result.gate.needed, have: result.gate.have })}</Typography>
              <Button variant="contained" sx={{ mt: 3 }} onClick={() => { closeLevelUp(); router.push("/create"); }}> {/* gate questions need no credit */}
                {t("gateLevelUpButton")}
              </Button>
            </>
          ) : (
            <>
              <Typography color="text.secondary" sx={{ mt: 1 }}>{t("levelUpHint")}</Typography>
              <Button variant="contained" sx={{ mt: 3 }} onClick={closeLevelUp}>OK</Button>
            </>
          )}
        </DialogContent>
      </Dialog>
      <MessageDialog open={messageOpen && canMessage} onClose={() => setMessageOpen(false)} userId={revealId} personId={revealNoLogin ? result?.reveal?.personId : undefined} name={result?.reveal?.name} />
    </Stack>
  );
}

export default function PlayPage() {
  return (
    <Suspense>
      <PlayInner />
    </Suspense>
  );
}
