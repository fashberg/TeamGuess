"use client";
// Play page result card: while I'm on the duel waiting list and someone else waits too (or someone already
// challenged me), the main button leads to the 1:1 duel instead of the next question.
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { Button } from "@mui/material";
import DuelIcon from "@/components/duel/DuelIcon";
import { errorCode } from "@/lib/api";
import { duelActive, type DuelQueuePlayer, useChallengeDuelMutation, useDuelStateQuery } from "@/lib/duelApi";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import PersonAvatar from "@/components/PersonAvatar";
import { withTeddy } from "@/components/KidsBadge";

export type DuelOffer =
  | { kind: "pending"; name: string; kids?: boolean; ready: boolean } // a duel is waiting for me (challenged meanwhile / running)
  | { kind: "one"; player: DuelQueuePlayer }
  | { kind: "many"; count: number };

/** Current duel offer from the cached duel state (AppShell keeps it subscribed), null = nothing to offer. */
export function useDuelOffer(skip?: boolean): DuelOffer | null {
  const { data } = useDuelStateQuery(undefined, { skip });
  if (!data) return null;
  if (duelActive(data.duel)) return { kind: "pending", name: data.duel.opponent.name, kids: data.duel.opponent.kids, ready: data.duel.phase === "ready" };
  if (!data.queue.joined) return null;
  const others = data.queue.players;
  if (others.length === 1) return { kind: "one", player: others[0] };
  if (others.length > 1) return { kind: "many", count: others.length };
  return null;
}

export function DuelOfferButton({ offer }: { offer: DuelOffer }) {
  const t = useTranslations("duel");
  const router = useRouter();
  const dispatch = useAppDispatch();
  const [challenge, state] = useChallengeDuelMutation();
  const common = { variant: "contained", color: "secondary", size: "large", fullWidth: true, autoFocus: true, "data-testid": "duel-offer" } as const;
  if (offer.kind === "pending") {
    return (
      <Button {...common} component={Link} href="/duel" startIcon={<DuelIcon />} data-kind="pending">
        {offer.ready ? t("offerChallenged", { name: withTeddy(offer.name.split(" ")[0], offer.kids) }) : t("homeContinue")}
      </Button>
    );
  }
  if (offer.kind === "many") {
    return <Button {...common} component={Link} href="/duel" startIcon={<DuelIcon />} data-kind="many">{t("offerMany")}</Button>;
  }
  const p = offer.player;
  return (
    <Button {...common} disabled={state.isLoading} data-kind="one"
      startIcon={<PersonAvatar name={p.name} photo={p.photo} size={28} peek={false} />}
      onClick={async () => {
        try {
          await challenge(p.userId).unwrap();
        } catch (e) {
          const code = errorCode(e);
          dispatch(pushToast({ message: code === "duel_no_questions" ? t("noQuestions") : code === "duel_unavailable" ? t("unavailable") : t("error"), severity: "warning" }));
          if (code !== "duel_unavailable") return; // gone: still open the waiting list to pick someone else
        }
        router.push("/duel");
      }}>
      {t("offerOne", { name: withTeddy(p.name.split(" ")[0], p.kids) })}
    </Button>
  );
}
