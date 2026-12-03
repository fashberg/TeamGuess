"use client";
// Live 1:1 duel: waiting list → ready screen → countdown → 5 questions with one shared server clock → result.
// The state comes from GET /api/duel (+ realtime "duel" pushes written into the cache, see duelApi/realtime);
// the page refetches when a local countdown reaches a server deadline so the server resolves it lazily.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import {
  Alert, Box, Button, Card, CardContent, Chip, CircularProgress, IconButton, LinearProgress, List, ListItem, ListItemAvatar,
  ListItemText, Stack, Typography,
} from "@mui/material";
import { keyframes } from "@mui/material/styles";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import CheckCircleRoundedIcon from "@mui/icons-material/CheckCircleRounded";
import HourglassEmptyRoundedIcon from "@mui/icons-material/HourglassEmptyRounded";
import FlagRoundedIcon from "@mui/icons-material/FlagRounded";
import DuelIcon from "@/components/duel/DuelIcon";
import { errorCode, useMeQuery } from "@/lib/api";
import {
  clockOffset, DUEL_BONUS, duelActive, leaveDuelMatch, type Duel, type DuelPlayer, type DuelQuestion, useChallengeDuelMutation, useDuelAnswerMutation, useDuelCancelMutation,
  useDuelReadyMutation, useDuelStateQuery, useJoinDuelQueueMutation, useLeaveDuelQueueMutation,
} from "@/lib/duelApi";
import { mediaUrl, useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { audio } from "@/lib/audio";
import { useAdminModeSwitch } from "@/lib/useAdminMode";
import PersonAvatar from "@/components/PersonAvatar";
import KidsBadge, { withTeddy } from "@/components/KidsBadge";
import ConfirmDialog from "@/components/ConfirmDialog";
import OptedOutNotice, { isOptedOut } from "@/components/OptedOutNotice";
import NotReleasedNotice, { isEmployee } from "@/components/NotReleasedNotice";
import { PhotoOverlay } from "@/components/PhotoPeek";
import DuelChatPanel from "@/components/chat/DuelChatPanel";
import { useSwipe } from "@/lib/useSwipe";
import DuelScoreTable from "@/components/duel/DuelScoreTable";
import DuelOptions from "@/components/duel/DuelOptions";
import MatureBadge from "@/components/MatureBadge";
import { gradientText } from "@/theme";

const DUEL_SONG = "/api/media/audio/tick-tack-1-1.mp3"; // „Tick Tack 1:1“ (Suno, Folke Ashberg)

const REFETCH_GRACE = 300;    // after a deadline: give the server a moment, then ask for the resolved state
const REFETCH_RETRY = 2_000;  // still the same phase → ask again
const READY_SPAN = 60_000;
const FINAL_REVEAL_MS = 4_000; // reveal of the last question before the result screen

const pop = keyframes`0%{transform:scale(.6);opacity:0}40%{transform:scale(1.15);opacity:1}100%{transform:scale(1);opacity:1}`;
const ms = (iso?: string | null) => (iso ? Date.parse(iso) : NaN);

/** Server time (ms), re-rendered every 100 ms while `active`. */
function useServerNow(offset: number, active: boolean) {
  const [now, setNow] = useState(() => Date.now() + offset);
  useEffect(() => {
    setNow(Date.now() + offset);
    if (!active) return;
    const id = setInterval(() => setNow(Date.now() + offset), 100);
    return () => clearInterval(id);
  }, [offset, active]);
  return now;
}

export default function DuelPage() {
  const t = useTranslations("duel");
  const locale = useLocale();
  const dispatch = useAppDispatch();
  const { data: me } = useMeQuery();
  const optedOut = isOptedOut(me);
  const employee = isEmployee(me);
  const canPlay = !!me && !optedOut && !employee;
  // duels are played as an ordinary player: admin mode goes off (like on /play)
  const adminMode = useAdminModeSwitch();
  const adminOn = !!me?.adminMode?.on;
  useEffect(() => { if (adminOn) void adminMode.toggle(false); }, [adminOn]); // eslint-disable-line react-hooks/exhaustive-deps

  const { data: state, refetch, isLoading, error: loadError } = useDuelStateQuery(undefined, { skip: !canPlay || adminOn, refetchOnMountOrArgChange: true });
  const [join, joinState] = useJoinDuelQueueMutation();
  const [leave, leaveState] = useLeaveDuelQueueMutation();
  const [challenge, challengeState] = useChallengeDuelMutation();
  const [markReady, readyState] = useDuelReadyMutation();
  const [sendAnswer] = useDuelAnswerMutation();
  const [cancel, cancelState] = useDuelCancelMutation();

  const duel = state?.duel ?? null;
  const active = duelActive(duel);
  const joined = !!state?.queue.joined;

  // Final screen / cancel notice: only for duels seen running on this page (a stale finished duel from an
  // earlier visit doesn't come back); kept even if a later GET no longer returns it.
  const seenRef = useRef(new Set<string>());
  const [ended, setEnded] = useState<Duel | null>(null);
  const [dismissed, setDismissed] = useState<string | null>(null);
  // The server goes from the last question straight to "finished" (no reveal phase) → keep the question locally and
  // remember which rounds were already shown in a reveal, so the last one can be revealed before the result
  const lastQRef = useRef<{ id: string; index: number; question: DuelQuestion } | null>(null);
  const revealedRef = useRef(new Set<string>());
  useEffect(() => {
    if (!duel) return;
    if (duelActive(duel)) {
      seenRef.current.add(duel.id);
      if (duel.question) lastQRef.current = { id: duel.id, index: duel.index, question: duel.question };
      if (duel.phase === "reveal") revealedRef.current.add(`${duel.id}:${duel.index}`);
      return;
    }
    if (seenRef.current.has(duel.id) && duel.id !== dismissed) setEnded(duel);
  }, [duel, dismissed]);
  const finished = ended?.status === "finished" && !active ? ended : null;
  // Music: only the duel song – from the ready screen to the result (not on the waiting list); like the game music only
  // with "music & effects" on, the playlist pauses meanwhile
  const duelMusic = active || !!finished;
  useEffect(() => {
    if (!duelMusic) return;
    audio.setSpecial(DUEL_SONG);
    audio.setPlaying(true);
    return () => { audio.setSpecial(null); audio.setPlaying(false); };
  }, [duelMusic]);
  // Final reveal: the last round (from rounds[]) shown like a normal reveal for a few seconds, then the result
  const [finalReveal, setFinalReveal] = useState<Duel | null>(null);
  const offset = clockOffset(state);
  useEffect(() => {
    const lq = lastQRef.current;
    if (!finished || !lq || lq.id !== finished.id) return;
    const key = `${lq.id}:${lq.index}`;
    if (revealedRef.current.has(key) || !finished.rounds?.some((r) => r.index === lq.index)) return;
    revealedRef.current.add(key);
    setFinalReveal({ ...finished, status: "running", phase: "reveal", index: lq.index, question: lq.question,
      revealUntil: new Date(Date.now() + offset + FINAL_REVEAL_MS).toISOString() });
  }, [finished, offset]);
  useEffect(() => {
    if (!finalReveal) return;
    const id = setTimeout(() => setFinalReveal(null), FINAL_REVEAL_MS);
    return () => clearTimeout(id);
  }, [finalReveal]);
  /** duel shown in the game view: the active one, or the synthetic final reveal */
  const view = active ? duel : finalReveal;
  // the frame between "finished" arriving and the final reveal being set: don't flash the result screen
  const lq = lastQRef.current;
  const finalPending = !view && !!finished && !!lq && lq.id === finished.id
    && !revealedRef.current.has(`${lq.id}:${lq.index}`) && !!finished.rounds?.some((r) => r.index === lq.index);
  const now = useServerNow(offset, !!view);
  // cancelled by me (ready screen "Cancel") needs no notice
  const cancelled = ended?.status === "cancelled" && !active && ended.cancelledBy !== ended.me.userId ? ended : null;

  // Leaving the page while a duel runs or its result is shown tells the opponent ("… has left the duel", no rematch
  // offer; POST /api/duel/{id}/leave – not a forfeit): on unmount (navigation, home, ✕) and on pagehide (tab closed).
  // Starting the rematch replaces the result screen by the new duel without leaving (the target just changes).
  const leaveTarget = active && duel.status === "running" ? duel.id : finished ? finished.id : null;
  const leaveRef = useRef<string | null>(null);
  useEffect(() => { leaveRef.current = leaveTarget; }, [leaveTarget]);
  useEffect(() => {
    const onHide = () => { if (leaveRef.current) void leaveDuelMatch(leaveRef.current); };
    window.addEventListener("pagehide", onHide);
    return () => {
      window.removeEventListener("pagehide", onHide);
      const id = leaveRef.current;
      leaveRef.current = null;
      if (id) void leaveDuelMatch(id);
    };
  }, []);

  // Join the waiting list once on open (unless a duel is running or a result is shown)
  const autoJoined = useRef(false);
  useEffect(() => {
    if (!state || autoJoined.current) return;
    autoJoined.current = true;
    if (!duelActive(state.duel) && !state.queue.joined) void join().unwrap().catch(() => undefined);
  }, [state, join]);

  // Heartbeat and the "on the waiting list" banner are app-wide (DuelQueueBanner in AppShell): players may keep
  // playing while they wait, so leaving this page does not leave the list – only the "Leave" button or server expiry do.

  // Refetch when the current phase's server deadline passes (lazy resolution) – and again while it doesn't move on
  const target = !active ? null : duel.phase === "ready" ? duel.readyDeadline : duel.phase === "countdown" ? duel.startsAt
    : duel.phase === "question" ? duel.deadline : duel.phase === "reveal" ? duel.revealUntil : null;
  useEffect(() => {
    const at = ms(target);
    if (Number.isNaN(at)) return;
    let timer = setTimeout(function tick() {
      void refetch();
      timer = setTimeout(tick, REFETCH_RETRY);
    }, Math.max(0, at - (Date.now() + offset)) + REFETCH_GRACE);
    return () => clearTimeout(timer);
  }, [target, offset, refetch, duel?.phase, duel?.index]);

  // Own pick (kept locally until the server state shows it; reset with every question)
  const qKey = view ? `${view.id}:${view.index}` : "";
  const [picked, setPicked] = useState<{ key: string; choice: number } | null>(null);
  const myChoice = active ? duel.myChoice ?? (picked?.key === qKey ? picked.choice : null) : null;

  // Reveal sound once per round
  const round = view && view.phase === "reveal" ? view.rounds?.find((r) => r.index === view.index) ?? null : null;
  const soundRef = useRef("");
  useEffect(() => {
    if (!round || soundRef.current === qKey) return;
    soundRef.current = qKey;
    if (round.me.correct) void audio.play("correct");
    else { void audio.play("wrong"); navigator.vibrate?.(120); }
  }, [round, qKey]);
  // "Bing" when a question starts (once per question)
  const bingRef = useRef("");
  const questionLive = !!view && view.phase === "question";
  useEffect(() => {
    if (!questionLive || bingRef.current === qKey) return;
    bingRef.current = qKey;
    audio.bing();
  }, [questionLive, qKey]);
  // Final result: confetti for the winner
  const confettiRef = useRef("");
  useEffect(() => {
    if (!finished || finalReveal || finalPending || confettiRef.current === finished.id || finished.winner !== finished.me.userId) return;
    confettiRef.current = finished.id;
    void audio.play("levelup");
    void import("canvas-confetti").then(({ default: confetti }) => confetti({ particleCount: 140, spread: 100, origin: { y: 0.5 } }));
  }, [finished, finalReveal, finalPending]);

  const toastError = useCallback((e: unknown) => {
    const code = errorCode(e);
    const msg = code === "duel_unavailable" ? t("unavailable") : code === "duel_no_questions" ? t("noQuestions") : t("error");
    dispatch(pushToast({ message: msg, severity: code === "duel_unavailable" || code === "duel_no_questions" ? "warning" : "error" }));
    void refetch();
  }, [dispatch, t, refetch]);

  const onPick = async (i: number) => {
    if (!active || duel.phase !== "question" || myChoice !== null || duel.answered?.me || now >= ms(duel.deadline)) return;
    const key = qKey;
    setPicked({ key, choice: i });
    try {
      await sendAnswer({ id: duel.id, index: duel.index, choice: i }).unwrap();
    } catch (e) {
      const code = errorCode(e);
      if (code === "duel_already_answered" || code === "duel_closed") { void refetch(); return; }
      setPicked((p) => (p?.key === key ? null : p));
      toastError(e);
    }
  };

  // Reveal phase: swipe left / Enter / Space = "Ready" for the next question (like "next question" on the play page).
  // Never during a question (no accidental answers) nor after the last question / on the result screen.
  const canReadyNext = active && duel.status === "running" && duel.phase === "reveal" && !duel.me.ready && duel.index < duel.total - 1;
  const readyNext = () => {
    if (!canReadyNext || readyState.isLoading) return;
    void markReady(duel.id).unwrap().catch(toastError);
  };
  useSwipe({ left: readyNext }, canReadyNext);
  useEffect(() => {
    if (!canReadyNext) return;
    const h = (e: KeyboardEvent) => {
      if (e.repeat || e.ctrlKey || e.metaKey || e.altKey || (e.key !== "Enter" && e.key !== " ")) return;
      if (document.querySelector('[role="dialog"]')) return; // open popup: keys belong to the popup
      const target = e.target as HTMLElement | null;
      if (target?.closest("input, textarea, [contenteditable=true]")) return;
      const onButton = !!target?.closest("button, a");
      e.preventDefault(); // no scrolling / no extra button click
      if (!onButton || target?.dataset.testid === "duel-next-ready") readyNext();
    };
    window.addEventListener("keydown", h);
    return () => window.removeEventListener("keydown", h);
  });

  const [giveUpOpen, setGiveUpOpen] = useState(false);
  const playAgain = async () => {
    if (ended) setDismissed(ended.id);
    setEnded(null);
    // leave the ended duel first, so the opponent doesn't take my new waiting list entry for a rematch offer
    const left = leaveRef.current;
    leaveRef.current = null;
    if (left) await leaveDuelMatch(left);
    void join().unwrap().catch(toastError);
  };

  // Rematch ("Revanche" for the loser, "Nochmal" for the winner/draw): join the waiting list and challenge the same
  // opponent as soon as they are on it too – whoever clicks second starts the new duel (the result screen stays).
  const [rematchFor, setRematchFor] = useState<string | null>(null); // id of the ended duel I want a rematch of
  const rematchOpponent = finished?.opponent.userId;
  const opponentWaiting = !!rematchOpponent && !!state?.queue.players.some((p) => p.userId === rematchOpponent);
  const challengeOpponent = (userId: string) => challenge(userId).unwrap().catch((e) => {
    if (errorCode(e) === "duel_unavailable") { void refetch(); return; } // both clicked at once: the other duel wins
    toastError(e);
  });
  const rematch = async () => {
    if (!finished) return;
    setRematchFor(finished.id);
    try {
      const st = await join().unwrap();
      if (st.queue.players.some((p) => p.userId === finished.opponent.userId)) await challengeOpponent(finished.opponent.userId);
    } catch (e) { toastError(e); }
  };
  useEffect(() => { // I asked first: the opponent shows up on the waiting list → start the rematch
    if (finished && !finished.opponentLeft && rematchFor === finished.id && opponentWaiting && !challengeState.isLoading) void challengeOpponent(finished.opponent.userId);
  }, [finished?.id, finished?.opponentLeft, rematchFor, opponentWaiting]); // eslint-disable-line react-hooks/exhaustive-deps

  if (me && optedOut) return <OptedOutNotice me={me} />;
  if (me && employee) return <NotReleasedNotice me={me} />;
  if (!state) {
    if (loadError && !isLoading) {
      return (
        <Stack spacing={2} sx={{ alignItems: "center", mt: 6 }}>
          <Alert severity="warning" sx={{ width: "100%" }} data-testid="duel-error">{t("error")}</Alert>
          <Stack direction="row" spacing={1}>
            <Button component={Link} href="/" variant="outlined">←</Button>
            <Button variant="contained" onClick={() => void refetch()}>{t("playAgain")}</Button>
          </Stack>
        </Stack>
      );
    }
    return <Box sx={{ display: "grid", placeItems: "center", minHeight: "50vh" }}><CircularProgress /></Box>;
  }

  // ---------- running / pending duel ----------
  if (view) {
    const duel = view;
    const finalShown = !active; // synthetic last reveal: the duel is already over
    // the opponent left the duel page (not a forfeit: their questions time out)
    const leftNote = duel.opponentLeft ? (
      <Typography variant="body2" color="text.secondary" sx={{ textAlign: "center" }} data-testid="duel-opponent-left">
        {t("opponentLeft", { name: withTeddy(duel.opponent.name, duel.opponent.kids) })}
      </Typography>
    ) : null;
    const giveUp = finalShown ? null : (
      <ConfirmDialog open={giveUpOpen} onClose={() => setGiveUpOpen(false)} title={t("giveUpTitle")}
        text={t("giveUpText", { name: duel.opponent.name, bonus: duel.bonus ?? DUEL_BONUS })} confirmLabel={t("giveUp")}
        onConfirm={() => cancel(duel.id).unwrap().catch(toastError)} />
    );

    if (duel.phase === "ready") {
      const left = Math.max(0, ms(duel.readyDeadline) - now);
      const player = (p: DuelPlayer, testId: string) => (
        <Stack spacing={1} sx={{ alignItems: "center", flex: 1, minWidth: 0 }} data-testid={testId} data-ready={p.ready || undefined}>
          <PersonAvatar name={p.name} photo={p.photo} size={72} />
          <Typography sx={{ fontWeight: 700, textAlign: "center", overflowWrap: "anywhere" }}>{p.name}<KidsBadge kids={p.kids} /></Typography>
          <Chip size="small" color={p.ready ? "success" : "default"} variant={p.ready ? "filled" : "outlined"}
            icon={p.ready ? <CheckCircleRoundedIcon /> : <HourglassEmptyRoundedIcon />} label={p.ready ? t("isReady") : t("notReady")}
            sx={{ maxWidth: "100%", height: "auto", py: 0.25, "& .MuiChip-label": { whiteSpace: "normal", textAlign: "center" } }} />
        </Stack>
      );
      return (
        <Stack spacing={3} sx={{ mt: 2 }} data-testid="duel-ready">
          <Box sx={{ textAlign: "center" }}>
            <Typography variant="h4" sx={{ fontWeight: 800, ...gradientText }}>{t("readyTitle")}</Typography>
            <Typography color="text.secondary">{t("readyText")}</Typography>
          </Box>
          <Card>
            <CardContent>
              <Stack direction="row" spacing={2} sx={{ alignItems: "center" }}>
                {player(duel.me, "duel-ready-me")}
                <Typography sx={{ fontWeight: 800, color: "text.secondary" }}>{t("vs")}</Typography>
                {player(duel.opponent, "duel-ready-opponent")}
              </Stack>
            </CardContent>
          </Card>
          {!Number.isNaN(left) && (
            <Box>
              <LinearProgress variant="determinate" value={Math.min(100, (left / READY_SPAN) * 100)} color={left > 15_000 ? "primary" : "warning"}
                sx={{ height: 6, borderRadius: 1, "& .MuiLinearProgress-bar": { transition: "none" } }} />
              <Typography variant="caption" color="text.secondary" sx={{ display: "block", textAlign: "center", mt: 0.5 }} data-testid="duel-ready-left">
                {t("readyLeft", { seconds: Math.ceil(left / 1000) })}
              </Typography>
            </Box>
          )}
          <Stack spacing={1}>
            <Button variant="contained" size="large" disabled={duel.me.ready || readyState.isLoading} data-testid="duel-ready-button"
              onClick={() => { audio.unlock(); void markReady(duel.id).unwrap().catch(toastError); }}
              startIcon={duel.me.ready ? <CheckCircleRoundedIcon /> : undefined} sx={{ py: 1.5, fontSize: "1.1rem" }}>
              {duel.me.ready ? t("waitingFor", { name: withTeddy(duel.opponent.name, duel.opponent.kids) }) : t("ready")}
            </Button>
            <Button color="inherit" disabled={cancelState.isLoading} onClick={() => void cancel(duel.id).unwrap().catch(toastError)} data-testid="duel-cancel">
              {t("cancel")}
            </Button>
          </Stack>
        </Stack>
      );
    }

    if (duel.phase === "countdown" || !duel.question) {
      const secs = Math.max(0, Math.ceil((ms(duel.startsAt) - now) / 1000));
      return (
        <Stack spacing={3} sx={{ mt: 2 }} data-testid="duel-countdown">
          <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", justifyContent: "center" }}>
            <PersonAvatar name={duel.me.name} photo={duel.me.photo} size={44} />
            <Typography sx={{ fontWeight: 800, color: "text.secondary" }}>{t("vs")}</Typography>
            <PersonAvatar name={duel.opponent.name} photo={duel.opponent.photo} size={44} />
          </Stack>
          <Typography color="text.secondary" sx={{ textAlign: "center" }}>{t("countdownTitle")}</Typography>
          {leftNote}
          <Box sx={{ display: "grid", placeItems: "center", minHeight: 140 }}>
            {Number.isNaN(secs) || secs <= 0 ? <CircularProgress /> : (
              <Typography key={secs} sx={{ fontSize: 96, fontWeight: 900, lineHeight: 1, animation: `${pop} .5s ease-out both`, ...gradientText }}
                data-testid="duel-countdown-number">{secs}</Typography>
            )}
          </Box>
          <DuelScoreTable duel={duel} />
          {giveUp}
        </Stack>
      );
    }

    // question / reveal
    const q = duel.question;
    const revealPhase = duel.phase === "reveal";
    const start = ms(duel.startsAt);
    const deadline = ms(duel.deadline);
    // shared clock: 30 s, 60 s with a kid in the duel (questionSeconds); fallback = server deadline − start
    const span = duel.questionSeconds ? duel.questionSeconds * 1000 : Math.max(1, deadline - start);
    const remaining = Math.max(0, deadline - now);
    const frac = Number.isNaN(remaining) ? 1 : Math.min(1, remaining / span);
    const timeUp = !revealPhase && remaining <= 0;
    const iAnswered = myChoice !== null || !!duel.answered?.me;
    const locked = revealPhase || iAnswered || timeUp;
    const oppFirst = withTeddy(duel.opponent.name.split(" ")[0], duel.opponent.kids);
    const isLast = duel.index >= duel.total - 1;
    const nextSecs = Math.max(0, Math.ceil((ms(duel.revealUntil) - now) / 1000));
    return (
      <Stack spacing={1.5} data-testid="duel-question" data-phase={duel.phase} data-index={duel.index}>
        <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
          <IconButton component={Link} href="/" size="small" aria-label="close" sx={{ ml: -1 }} data-testid="duel-close"><CloseRoundedIcon /></IconButton>
          <Chip size="small" color="primary" variant="outlined" icon={<DuelIcon />}
            label={t("questionOf", { n: duel.index + 1, total: duel.total })} data-testid="duel-progress" />
          <Box sx={{ flex: 1 }} />
          {!finalShown && <Button size="small" color="inherit" startIcon={<FlagRoundedIcon />} onClick={() => setGiveUpOpen(true)} sx={{ opacity: 0.75 }}
            data-testid="duel-give-up">{t("giveUp")}</Button>}
        </Stack>

        <QuestionCard duel={duel} locale={locale} compact={revealPhase}>
          {!revealPhase && (
            <Box sx={{ position: "relative" }} data-testid="duel-timer" data-remaining={Math.ceil(remaining / 1000)}>
              <LinearProgress variant="determinate" value={frac * 100} color={frac > 0.3 ? "primary" : frac > 0.12 ? "warning" : "error"}
                sx={{ height: 6, "& .MuiLinearProgress-bar": { transition: "none" } }} />
            </Box>
          )}
        </QuestionCard>

        <DuelOptions key={qKey} question={q} locale={locale} round={round} myChoice={myChoice} locked={locked} onPick={(i) => void onPick(i)}
          me={duel.me} opponent={duel.opponent} />

        {/* live status line: time, opponent answered, own lock, points of the round */}
        <Box sx={{ minHeight: 32, display: "flex", alignItems: "center", justifyContent: "center", flexWrap: "wrap", gap: 1 }} data-testid="duel-status">
          {revealPhase && round ? (<>
            <Chip color={round.me.correct ? "success" : "error"} data-testid="duel-round-points"
              label={round.me.correct ? t("pointsGained", { points: round.me.points }) : round.me.timedOut ? `${t("timeUp")} · ${t("noPoints")}` : t("noPoints")} />
            <Typography variant="body2" color="text.secondary" data-testid="duel-next-in">
              {isLast ? t("resultIn", { seconds: nextSecs }) : t("nextIn", { seconds: nextSecs })}
            </Typography>
            {!isLast && (duel.me.ready ? (
              <Typography variant="body2" color="text.secondary" data-testid="duel-next-waiting">
                {t("nextWaiting", { name: oppFirst })}
              </Typography>
            ) : (
              /* both ready → the next question starts right away */
              <Button size="small" variant="outlined" startIcon={<CheckCircleRoundedIcon />} disabled={readyState.isLoading}
                onClick={() => void markReady(duel.id).unwrap().catch(toastError)} data-testid="duel-next-ready">
                {duel.opponent.ready ? t("nextReadyOpponent", { name: oppFirst }) : t("nextReady")}
              </Button>
            ))}
          </>) : (<>
            {!timeUp && (
              <Typography variant="body2" sx={{ fontWeight: 700, color: frac > 0.12 ? "text.secondary" : "error.main" }}>{Math.ceil(remaining / 1000)} s</Typography>
            )}
            {timeUp && <Typography variant="body2" color="error.main" sx={{ fontWeight: 700 }}>{t("timeUp")}</Typography>}
            {duel.answered?.opponent ? (
              <Chip size="small" color="secondary" icon={<CheckCircleRoundedIcon />} label={t("opponentAnswered", { name: oppFirst })}
                data-testid="duel-opponent-answered" sx={{ animation: `${pop} .4s ease-out both` }} />
            ) : iAnswered ? (
              <Stack direction="row" spacing={1} sx={{ alignItems: "center" }} data-testid="duel-waiting-opponent">
                <CircularProgress size={14} />
                <Typography variant="body2" color="text.secondary">{t("waitingFor", { name: oppFirst })}</Typography>
              </Stack>
            ) : null}
          </>)}
        </Box>
        {leftNote}

        <DuelScoreTable duel={duel} />
        {giveUp}
      </Stack>
    );
  }

  // ---------- result ----------
  if (finalPending) return null; // the last round's reveal comes with the next render
  if (finished) {
    const won = finished.winner === finished.me.userId;
    const draw = !finished.winner;
    const bonus = finished.bonus ?? DUEL_BONUS;
    const total = finished.me.points + (won ? bonus : 0);
    const oppName = withTeddy(finished.opponent.name, finished.opponent.kids);
    const oppLeft = !!finished.opponentLeft; // no rematch with someone who left (still possible via the waiting list)
    return (
      <Stack spacing={2} sx={{ mt: 1 }} data-testid="duel-finished" data-result={won ? "won" : draw ? "draw" : "lost"}>
        <Box sx={{ textAlign: "center" }}>
          <Typography variant="h4" sx={{ fontWeight: 800, ...(won ? gradientText : {}) }} data-testid="duel-result-title">
            {won ? t("youWon") : draw ? t("draw") : t("youLost", { name: withTeddy(finished.opponent.name, finished.opponent.kids) })}
          </Typography>
          {finished.forfeitBy && (
            <Typography color="text.secondary" sx={{ mt: 0.5 }} data-testid="duel-forfeit">
              {finished.forfeitBy === finished.me.userId ? t("forfeitMe") : t("forfeitOpponent", { name: withTeddy(finished.opponent.name, finished.opponent.kids) })}
            </Typography>
          )}
        </Box>
        <Card>
          <CardContent sx={{ textAlign: "center" }}>
            <Typography color="text.secondary">{t("correctCount", { correct: finished.me.correct, total: finished.total })}</Typography>
            {won && bonus > 0 && <Chip color="success" label={t("bonus", { bonus })} sx={{ mt: 1 }} data-testid="duel-bonus" />}
            <Typography variant="h5" sx={{ mt: 1, fontWeight: 800 }} data-testid="duel-total">{t("totalPoints", { points: total })}</Typography>
          </CardContent>
        </Card>
        <DuelScoreTable duel={finished} />
        <Stack spacing={1}>
          {oppLeft && (
            <Alert severity="info" data-testid="duel-opponent-left">{t("opponentLeft", { name: oppName })}</Alert>
          )}
          {!oppLeft && opponentWaiting && rematchFor !== finished.id && (
            <Alert severity="info" icon={<DuelIcon fontSize="inherit" />} data-testid="duel-rematch-offer">
              {won ? t("rematchOfferLoser", { name: withTeddy(finished.opponent.name, finished.opponent.kids) }) : t("rematchOfferWinner", { name: withTeddy(finished.opponent.name, finished.opponent.kids) })}
            </Alert>
          )}
          {oppLeft ? null : rematchFor === finished.id ? (
            <Button variant="contained" size="large" disabled startIcon={<CircularProgress size={18} color="inherit" />} data-testid="duel-rematch-waiting">
              {t("rematchWaiting", { name: withTeddy(finished.opponent.name, finished.opponent.kids) })}
            </Button>
          ) : (
            <Button variant="contained" size="large" color="secondary" startIcon={<DuelIcon />} onClick={() => void rematch()}
              disabled={joinState.isLoading || challengeState.isLoading} data-testid="duel-rematch" data-kind={won || draw ? "again" : "revenge"}>
              {opponentWaiting ? t("rematchAccept") : won || draw ? t("rematchAgain") : t("rematchRevenge")}
            </Button>
          )}
          <Button variant={oppLeft ? "contained" : "outlined"} size="large" onClick={() => { setRematchFor(null); void playAgain(); }} disabled={joinState.isLoading} data-testid="duel-play-again">{t("newOpponent")}</Button>
          <Button component={Link} href="/" color="inherit" data-testid="duel-home">{t("home")}</Button>
        </Stack>
        {/* chat with the opponent (same 1:1 conversation as in the chat list; company tenants: the only chat entry) */}
        {me && finished.chatAllowed && <DuelChatPanel opponent={finished.opponent} meId={me.user.id} family={me.tenant.edition === "family" && me.chatAvailable !== false && !finished.chatMinor} />}
      </Stack>
    );
  }

  // ---------- waiting list ----------
  const players = state.queue.players;
  return (
    <Stack spacing={2} data-testid="duel-waiting">
      <Box>
        <Typography variant="h4" sx={{ fontWeight: 800, ...gradientText }}>{t("title")}</Typography>
        <Typography color="text.secondary">{t("intro", { bonus: DUEL_BONUS })}</Typography>
      </Box>
      {cancelled && (
        <Alert severity="info" onClose={() => { setDismissed(cancelled.id); setEnded(null); }} data-testid="duel-cancelled">
          <strong>{t("cancelledTitle")}</strong> –{" "}
          {cancelled.cancelledBy && cancelled.cancelledBy === cancelled.opponent.userId
            ? t("cancelledBy", { name: withTeddy(cancelled.opponent.name, cancelled.opponent.kids) }) : t("cancelledTimeout")}
        </Alert>
      )}
      <Card>
        <CardContent>
          <Typography variant="h6" sx={{ mb: 0.5 }}>{t("waitingTitle")}</Typography>
          {!joined ? (
            <Stack spacing={1.5} sx={{ alignItems: "flex-start" }}>
              <Typography color="text.secondary">{t("notJoined")}</Typography>
              <Button variant="contained" onClick={() => void join().unwrap().catch(toastError)} disabled={joinState.isLoading} data-testid="duel-join">
                {t("join")}
              </Button>
            </Stack>
          ) : players.length === 0 ? (
            <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", py: 2 }} data-testid="duel-waiting-empty">
              <CircularProgress size={20} />
              <Typography color="text.secondary">{t("waitingEmpty")}</Typography>
            </Stack>
          ) : (<>
            <Typography variant="body2" color="text.secondary">{t("waitingHint")}</Typography>
            <List disablePadding sx={{ mt: 1 }}>
              {players.map((p) => (
                <ListItem key={p.userId} disableGutters data-testid={`duel-player-${p.userId}`}
                  secondaryAction={
                    <Button variant="contained" size="small" disabled={challengeState.isLoading} data-testid="duel-challenge"
                      onClick={() => { audio.unlock(); void challenge(p.userId).unwrap().catch(toastError); }}>
                      {t("challenge")}
                    </Button>
                  }>
                  <ListItemAvatar><PersonAvatar name={p.name} photo={p.photo} size={40} /></ListItemAvatar>
                  <ListItemText primary={<>{p.name}<KidsBadge kids={p.kids} /></>} secondary={p.level ? t("level", { level: p.level }) : undefined}
                    slotProps={{ primary: { noWrap: true, sx: { fontWeight: 600, pr: 10 } } }} />
                </ListItem>
              ))}
            </List>
          </>)}
        </CardContent>
      </Card>
      {joined && <Typography variant="body2" color="text.secondary" data-testid="duel-keep-playing-hint">{t("keepPlayingHint")}</Typography>}
      <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1 }}>
        <Button component={Link} href="/" variant="outlined">←</Button>
        {joined && <Button component={Link} href="/play" variant="contained" color="primary" data-testid="duel-keep-playing">{t("keepPlaying")}</Button>}
        {joined && (
          <Button color="inherit" disabled={leaveState.isLoading} onClick={() => void leave().unwrap().catch(toastError)} data-testid="duel-leave">
            {t("leaveList")}
          </Button>
        )}
      </Stack>
    </Stack>
  );
}

/** Question text in the UI language plus the optional image (tap to enlarge). */
function QuestionCard({ duel, locale, compact, children }: { duel: Duel; locale: string; compact: boolean; children?: React.ReactNode }) {
  const tp = useTranslations("photoPeek");
  const [zoom, setZoom] = useState(false);
  const q = duel.question!;
  const text = useMemo(() => (locale === "en" ? q.textEn || q.textDe : q.textDe || q.textEn), [q, locale]);
  const img = mediaUrl(q.image || undefined);
  useEffect(() => setZoom(false), [duel.index]);
  return (
    <Card sx={{ overflow: "hidden" }}>
      {children}
      <CardContent sx={{ p: { xs: 1.5, sm: 2.5 }, "&:last-child": { pb: { xs: 1.75, sm: 2.5 } } }}>
        {img && zoom && <PhotoOverlay src={img} alt={tp("questionPhoto")} onClose={() => setZoom(false)} testId="question-image-zoomed" />}
        {img && (
          <Box sx={{ display: "flex", justifyContent: "center", mb: 1.25 }}>
            <Box component="img" src={img} alt={tp("questionPhoto")} data-testid="question-image" role="button" tabIndex={0}
              aria-label={tp("enlarge")} draggable={false} onClick={() => setZoom(true)}
              onKeyDown={(e: React.KeyboardEvent) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); setZoom(true); } }}
              sx={{ cursor: "zoom-in", maxWidth: "100%", maxHeight: compact ? 96 : { xs: "min(180px, 22dvh)", sm: "min(240px, 27dvh)" },
                borderRadius: 1, objectFit: "cover", transition: "max-height .25s" }} />
          </Box>
        )}
        <Typography variant="h5" sx={{ textAlign: "center", fontSize: compact ? "1.05rem" : { xs: "1.2rem", sm: "1.5rem" }, lineHeight: 1.25 }}
          data-testid="question-text">{text}<MatureBadge mature={q.mature} /></Typography>
      </CardContent>
    </Card>
  );
}
