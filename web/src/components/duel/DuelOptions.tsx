"use client";
// Answer options of a duel question – same look as the play page (photos, initials for person answers, photoOnly
// grid). After the reveal the correct answer turns green, the own wrong choice red, and small avatar badges mark
// which option each player picked.
import { Box, ButtonBase, Stack, Tooltip, Typography } from "@mui/material";
import { useTranslations } from "next-intl";
import { mediaUrl, optionLabel } from "@/lib/hooks";
import PersonAvatar from "@/components/PersonAvatar";
import PhotoOptionButton from "@/components/PhotoOptionButton";
import { REVEAL_CORRECT, REVEAL_WRONG } from "@/components/RevealSheet";
import type { DuelPlayer, DuelQuestion, DuelRound } from "@/lib/duelApi";

function PickBadges({ me, opponent, mine, theirs, onPhoto }: {
  me: DuelPlayer; opponent: DuelPlayer; mine: boolean; theirs: boolean; onPhoto?: boolean;
}) {
  const t = useTranslations("duel");
  if (!mine && !theirs) return null;
  const badge = (p: DuelPlayer, label: string, testId: string) => (
    <Tooltip title={label} key={testId}>
      <Stack direction="row" spacing={0.5} data-testid={testId} sx={{ alignItems: "center", bgcolor: "rgba(0,0,0,0.6)", color: "#fff",
        borderRadius: 1, pl: 0.25, pr: 0.75, py: 0.25, maxWidth: 120 }}>
        <PersonAvatar name={p.name} photo={p.photo} size={20} peek={false} sx={{ border: "1px solid #fff" }} />
        <Typography noWrap sx={{ fontSize: 11, fontWeight: 700, lineHeight: 1.2 }}>{label}</Typography>
      </Stack>
    </Tooltip>
  );
  return (
    <Stack direction="row" spacing={0.5} sx={{ position: "absolute", top: onPhoto ? 4 : -10, right: onPhoto ? 4 : 8, pointerEvents: "none",
      flexWrap: "wrap", justifyContent: "flex-end", rowGap: 0.5 }}>
      {mine && badge(me, t("you"), "pick-me")}
      {theirs && badge(opponent, opponent.name.split(" ")[0], "pick-opponent")}
    </Stack>
  );
}

export default function DuelOptions({ question, locale, round, myChoice, locked, onPick, me, opponent }: {
  question: DuelQuestion; locale: string;
  /** set once the round is revealed */
  round?: DuelRound | null;
  /** own (not yet revealed) pick */
  myChoice: number | null;
  locked: boolean;
  onPick: (i: number) => void;
  me: DuelPlayer; opponent: DuelPlayer;
}) {
  const photoOnly = !!question.photoOnly;
  const hasOptionImages = question.options.some((o) => o.image || o.person);
  const revealed = !!round;
  return (
    <Box sx={{ display: "grid", gridTemplateColumns: photoOnly ? "1fr 1fr" : { xs: "1fr", sm: "1fr 1fr" }, gap: 1, width: "100%",
      maxWidth: photoOnly ? "min(100%, 46dvh)" : undefined, mx: photoOnly ? "auto" : undefined, alignSelf: photoOnly ? "center" : undefined, pt: revealed && !photoOnly ? 1 : 0, rowGap: revealed && !photoOnly ? 1.75 : 1 }}>
      {question.options.map((o, i) => {
        const label = optionLabel(o, locale);
        const isCorrect = revealed && round!.correctIndex === i;
        const mine = revealed ? round!.me.choice === i : myChoice === i;
        const theirs = revealed && round!.opponent.choice === i;
        const isWrongChoice = revealed && mine && !isCorrect;
        const dim = revealed ? !isCorrect && !mine && !theirs : locked && myChoice !== null && !mine;
        const border = isCorrect ? REVEAL_CORRECT : isWrongChoice ? REVEAL_WRONG : mine ? "primary.main" : "divider";
        const state = isCorrect ? "correct" : isWrongChoice ? "wrong" : mine ? "chosen" : undefined;
        if (photoOnly) {
          return (
            <PhotoOptionButton key={i} image={o.image ?? ""} label={label} onClick={() => onPick(i)} disabled={locked}
              data-testid={`option-${i}`} data-state={state} aria-label={label || `${i + 1}`}
              sx={{ p: 0, position: "relative", borderRadius: 1, overflow: "hidden", border: 3, aspectRatio: "1 / 1", borderColor: border,
                opacity: dim ? 0.45 : 1, transition: "all .15s", "@media (hover: hover)": { "&:hover": locked ? {} : { borderColor: "primary.main", transform: "translateY(-1px)" } } }}>
              <Box component="img" src={mediaUrl(o.image ?? "")} alt="" sx={{ width: "100%", height: "100%", objectFit: "cover", display: "block" }} />
              {label && (
                <Typography sx={{ position: "absolute", left: 0, right: 0, bottom: 0, px: 0.75, py: 0.5, bgcolor: "rgba(0,0,0,0.6)", color: "#fff",
                  fontWeight: 600, fontSize: "0.8rem", lineHeight: 1.25, textAlign: "center", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                  {label}
                </Typography>
              )}
              <PickBadges me={me} opponent={opponent} mine={revealed && mine} theirs={theirs} onPhoto />
            </PhotoOptionButton>
          );
        }
        const filled = isCorrect || isWrongChoice;
        return (
          <ButtonBase key={i} onClick={() => onPick(i)} disabled={locked} data-testid={`option-${i}`} data-state={state}
            sx={{ position: "relative", justifyContent: "flex-start", textAlign: "left", p: 1.25, borderRadius: 1, border: 2, minHeight: 52, minWidth: 0,
              borderColor: border, bgcolor: isCorrect ? REVEAL_CORRECT : isWrongChoice ? REVEAL_WRONG : "background.paper",
              color: filled ? "#fff" : "text.primary", opacity: dim ? 0.5 : 1, transition: "all .15s",
              "@media (hover: hover)": { "&:hover": locked ? {} : { borderColor: "primary.main", transform: "translateY(-1px)" } } }}>
            <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", width: "100%" }}>
              {hasOptionImages ? <PersonAvatar name={label} photo={o.image} size={56} />
                : <Box sx={{ width: 28, height: 28, borderRadius: "50%", bgcolor: filled ? "rgba(255,255,255,0.25)" : "action.hover", display: "grid",
                  placeItems: "center", fontWeight: 800, fontSize: 14, flexShrink: 0 }}>{i + 1}</Box>}
              <Typography sx={{ fontWeight: 600, flex: 1, overflowWrap: "anywhere" }}>{label}</Typography>
            </Stack>
            <PickBadges me={me} opponent={opponent} mine={revealed && mine} theirs={theirs} />
          </ButtonBase>
        );
      })}
    </Box>
  );
}
