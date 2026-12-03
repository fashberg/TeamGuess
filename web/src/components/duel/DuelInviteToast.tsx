"use client";
// "Up for a duel?" toast at the top for players who are NOT on the waiting list: shown while somebody waits for a
// 1:1 and only few players are online (< INVITE_MAX_ONLINE) – then the waiting person needs every possible opponent.
// "Join now" joins the waiting list and challenges the waiting person directly (several waiting → /duel to pick);
// "Hide" dismisses it until somebody else starts waiting (dismissed people per browser session).
import { useEffect, useRef, useState } from "react";
import { usePathname, useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { Button, Paper, Slide, Stack, Typography } from "@mui/material";
import DuelIcon from "@/components/duel/DuelIcon";
import PersonAvatar from "@/components/PersonAvatar";
import { audio } from "@/lib/audio";
import { errorCode, useMeQuery } from "@/lib/api";
import { duelActive, useChallengeDuelMutation, useDuelStateQuery, useJoinDuelQueueMutation } from "@/lib/duelApi";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { withTeddy } from "@/components/KidsBadge";

const INVITE_MAX_ONLINE = 5;
const DISMISSED_KEY = "tg_duel_invite_dismissed";

function readDismissed(): string[] {
  try { return JSON.parse(sessionStorage.getItem(DISMISSED_KEY) ?? "[]") as string[]; } catch { return []; }
}

export default function DuelInviteToast({ enabled }: { enabled: boolean }) {
  const t = useTranslations("duel");
  const router = useRouter();
  const pathname = usePathname();
  const dispatch = useAppDispatch();
  const { data: me } = useMeQuery();
  const { data } = useDuelStateQuery(undefined, { skip: !enabled });
  const [join] = useJoinDuelQueueMutation();
  const [challenge] = useChallengeDuelMutation();
  const [dismissed, setDismissed] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  useEffect(() => setDismissed(readDismissed()), []);

  const others = data?.queue.players ?? [];
  const fresh = others.filter((p) => !dismissed.includes(p.userId));
  const show = enabled && !!data && !data.queue.joined && !duelActive(data.duel) && fresh.length > 0
    && (me?.online ?? 0) < INVITE_MAX_ONLINE && !pathname.startsWith("/duel");

  // Chime when the toast appears or another person shows up in it
  const chimedRef = useRef(new Set<string>());
  const freshIds = fresh.map((p) => p.userId).join(",");
  useEffect(() => {
    if (!show) return;
    const ids = freshIds.split(",");
    if (ids.some((id) => !chimedRef.current.has(id))) audio.chime();
    ids.forEach((id) => chimedRef.current.add(id));
  }, [show, freshIds]);

  const hide = () => {
    const next = Array.from(new Set([...dismissed, ...others.map((p) => p.userId)]));
    setDismissed(next);
    try { sessionStorage.setItem(DISMISSED_KEY, JSON.stringify(next)); } catch { /* private mode: only for this page */ }
  };

  const play = async () => {
    setBusy(true);
    try {
      await join().unwrap();
      if (others.length === 1) {
        try {
          await challenge(others[0].userId).unwrap();
        } catch (e) {
          const code = errorCode(e);
          if (code !== "duel_unavailable") {
            dispatch(pushToast({ message: code === "duel_no_questions" ? t("noQuestions") : t("error"), severity: "warning" }));
          }
        }
      }
      router.push("/duel");
    } catch {
      dispatch(pushToast({ message: t("error"), severity: "warning" }));
    } finally {
      setBusy(false);
    }
  };

  const first = fresh[0];
  return (
    <Slide direction="down" in={show} mountOnEnter unmountOnExit>
      <Paper elevation={8} data-testid="duel-invite-toast" sx={{ position: "fixed", top: "calc(env(safe-area-inset-top) + 12px)",
        left: "50%", transform: "translateX(-50%) !important", width: "min(calc(100% - 32px), 480px)", zIndex: (th) => th.zIndex.snackbar,
        p: 1.5, borderRadius: 1, borderLeft: 4, borderColor: "secondary.main" }}>
        <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", mb: 1 }}>
          {first ? <PersonAvatar name={first.name} photo={first.photo} size={40} peek={false} /> : <DuelIcon color="secondary" />}
          <Stack sx={{ minWidth: 0 }}>
            <Typography sx={{ fontWeight: 700 }}>{t("inviteTitle")}</Typography>
            {first && (
              <Typography variant="body2" color="text.secondary">
                {fresh.length === 1 ? t("inviteOne", { name: withTeddy(first.name, first.kids) }) : t("inviteMany", { name: withTeddy(first.name, first.kids), count: fresh.length - 1 })}
              </Typography>
            )}
          </Stack>
        </Stack>
        <Stack direction="row" spacing={1} sx={{ justifyContent: "flex-end" }}>
          <Button size="small" color="inherit" onClick={hide} data-testid="duel-invite-hide">{t("inviteHide")}</Button>
          <Button size="small" variant="contained" color="secondary" startIcon={<DuelIcon />} disabled={busy} onClick={() => void play()}
            data-testid="duel-invite-play">{t("invitePlay")}</Button>
        </Stack>
      </Paper>
    </Slide>
  );
}
