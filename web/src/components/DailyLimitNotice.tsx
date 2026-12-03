"use client";
// Question limit reached: "Enough for now" with a countdown until the next question is available
// (calendar day → next local midnight, rolling window → when the oldest question in the window expires).
import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, Box, Button, Card, CardContent, Typography } from "@mui/material";
import type { DailyUsage } from "@/lib/types";
import { useMeQuery } from "@/lib/api";

/** Remaining milliseconds until `iso` (ticks every second; null without a target). */
export function useCountdown(iso?: string | null): number | null {
  const target = iso ? Date.parse(iso) : NaN;
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (Number.isNaN(target)) return;
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, [target]);
  return Number.isNaN(target) ? null : Math.max(0, target - now);
}

/** h:mm:ss (or m:ss below one hour). */
export function formatCountdown(ms: number): string {
  const s = Math.ceil(ms / 1000);
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), sec = s % 60;
  const pad = (n: number) => String(n).padStart(2, "0");
  return h > 0 ? `${h}:${pad(m)}:${pad(sec)}` : `${m}:${pad(sec)}`;
}

export default function DailyLimitNotice({ usage, onReady }: { usage?: DailyUsage | null; onReady?: () => void }) {
  const t = useTranslations("dailyLimit");
  const left = useCountdown(usage?.resetAt);
  const ready = left === 0;
  const hours = usage?.hours ?? 0;
  const credits = useMeQuery().data?.stats.credits ?? 0; // free question credits → suggest creating questions meanwhile
  return (
    <Card data-testid="daily-limit" sx={{ textAlign: "center", mt: 2 }}>
      <CardContent sx={{ p: 4 }}>
        <Typography variant="h3" sx={{ mb: 1 }}>{ready ? "☀️" : "🌙"}</Typography>
        <Typography variant="h5">{hours > 0 ? t("titleWindow") : t("title")}</Typography>
        <Typography sx={{ mt: 1.5 }}>{t("thanks")}</Typography>
        {usage?.limit ? (
          <Typography color="text.secondary" sx={{ mt: 0.5 }}>
            {hours > 0 ? t("ruleWindow", { limit: usage.limit, hours }) : t("ruleDay", { limit: usage.limit })}
          </Typography>
        ) : null}
        {left !== null && !ready && (
          <>
            <Typography color="text.secondary" sx={{ mt: 2 }}>{t("countdown")}</Typography>
            <Typography variant="h3" sx={{ fontVariantNumeric: "tabular-nums", fontWeight: 800 }} data-testid="limit-countdown">
              {formatCountdown(left)}
            </Typography>
          </>
        )}
        {left === null && <Typography color="text.secondary" sx={{ mt: 0.5 }}>{t("tomorrow")}</Typography>}
        {credits > 0 && !ready && (
          <Box sx={{ mt: 3, p: 2, borderRadius: 2, bgcolor: "action.hover" }} data-testid="limit-create">
            <Typography>{t("createHint", { credits })}</Typography>
            <Button component={Link} href="/create" variant="outlined" sx={{ mt: 1.5 }}>{t("createButton")}</Button>
          </Box>
        )}
        {ready && onReady ? (
          <Button onClick={onReady} variant="contained" size="large" sx={{ mt: 3 }} data-testid="limit-continue">{t("continue")}</Button>
        ) : (
          <Button component={Link} href="/" variant="contained" sx={{ mt: 3 }}>{t("home")}</Button>
        )}
      </CardContent>
    </Card>
  );
}

/** Home page hint while the limit is reached; refreshes /me once the countdown has run out. */
export function LimitReachedAlert({ usage, onExpired }: { usage: DailyUsage; onExpired: () => void }) {
  const t = useTranslations("dailyLimit");
  const left = useCountdown(usage.resetAt);
  const fired = useRef<string | null>(null);
  useEffect(() => { // once per reset time (onExpired may change identity on every render)
    if (left === 0 && fired.current !== usage.resetAt) { fired.current = usage.resetAt ?? null; onExpired(); }
  }, [left, onExpired, usage.resetAt]);
  if (left === 0) return null;
  return (
    <Alert severity="info" icon={<span>🌙</span>} data-testid="home-daily-limit">
      {left === null ? t("reached") : t("reachedCountdown", { time: formatCountdown(left) })}
    </Alert>
  );
}
