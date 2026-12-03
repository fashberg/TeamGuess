"use client";
import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import { useTranslations } from "next-intl";
import { Box, Card, CardContent, Stack, SvgIcon, Typography, type SvgIconProps } from "@mui/material";
import CakeRoundedIcon from "@mui/icons-material/CakeRounded";
import CelebrationRoundedIcon from "@mui/icons-material/CelebrationRounded";
import PersonAvatar from "@/components/PersonAvatar";
import type { FamilyToday, FamilyTodayEvent, FamilyTodayPerson } from "@/lib/familyApi";

// Family home page: today's birthdays, wedding anniversaries and death days ("Heute" card above the hero).
// Birthdays are cheerful, weddings festive (champagne/gold), death days sombre (dark row, candle, muted text).
// The first visit of the day with a birthday or wedding launches fireworks (bigger on one's own birthday).

/** Two interlocked rings (MUI has no rings icon). */
function RingsIcon(props: SvgIconProps) {
  return (
    <SvgIcon {...props} viewBox="0 0 24 24">
      <path fill="none" stroke="currentColor" strokeWidth="2" d="M9 8.5a5.5 5.5 0 1 0 0 11a5.5 5.5 0 1 0 0-11zM15 8.5a5.5 5.5 0 1 0 0 11a5.5 5.5 0 1 0 0-11z" />
      <path fill="currentColor" d="M7.2 4.6 9 2.5l1.8 2.1L9 6.6z" />
    </SvgIcon>
  );
}

/** Memorial candle. */
function CandleIcon(props: SvgIconProps) {
  return (
    <SvgIcon {...props} viewBox="0 0 24 24">
      <path fill="currentColor" d="M12 2.2c1.4 1.6 2.1 2.9 2.1 4a2.1 2.1 0 0 1-4.2 0c0-1.1.7-2.4 2.1-4z" opacity=".85" />
      <rect x="8.5" y="10" width="7" height="11.5" rx="1.2" fill="currentColor" />
      <path fill="currentColor" d="M11.5 8.5h1V10h-1z" />
    </SvgIcon>
  );
}

const FIREWORK_COLORS = {
  birthday: ["#ff4d8d", "#6c4dff", "#ffd166", "#06d6a0", "#4dabff"],
  wedding: ["#d4af37", "#f7e7ce", "#fff8e7", "#e6c87a", "#ffffff"],
};

const prefersReducedMotion = () => typeof window !== "undefined" && !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

/** Bursts from random positions over ~2.5 s (own birthday: longer and denser). Returns a cancel function. */
function launchFireworks(colors: string[], big: boolean): () => void {
  let stopped = false;
  let timer: number | undefined;
  void (async () => {
    const confetti = (await import("canvas-confetti")).default;
    const end = Date.now() + (big ? 4000 : 2500);
    const burst = () => {
      if (stopped) return;
      const n = big ? 2 : 1;
      for (let i = 0; i < n; i++) {
        confetti({ particleCount: big ? 70 : 45, spread: 360, startVelocity: big ? 32 : 26, ticks: 70, gravity: 0.9, scalar: 0.9,
          origin: { x: 0.1 + Math.random() * 0.8, y: 0.15 + Math.random() * 0.35 }, colors, zIndex: 1500 });
      }
      if (Date.now() < end) timer = window.setTimeout(burst, 280 + Math.random() * 220);
    };
    burst();
  })();
  return () => { stopped = true; if (timer) window.clearTimeout(timer); };
}

/** "Monika & Klaus Hoffmann" when both share the surname, otherwise "Anna Muster & Bernd Beispiel". */
function coupleName(ps: FamilyTodayPerson[]) {
  const names = ps.map((p) => p.name);
  if (names.length !== 2) return names.join(" & ");
  const [a, b] = names.map((n) => n.split(" "));
  if (a.length > 1 && b.length > 1 && a.at(-1) === b.at(-1)) return `${a.slice(0, -1).join(" ")} & ${b.join(" ")}`;
  return names.join(" & ");
}

function EventRow({ ev, selfName }: { ev: FamilyTodayEvent; selfName: string }) {
  const t = useTranslations("family.today");
  const years = ev.years && ev.years > 0 ? ev.years : 0;
  const first = ev.persons[0];
  const name = ev.kind === "wedding" ? coupleName(ev.persons) : first?.name ?? "";
  const text = ev.kind === "birthday"
    ? (ev.self ? t("birthdaySelf", { name: selfName }) : years ? t("birthday", { name, years }) : t("birthdayNoAge", { name }))
    : ev.kind === "wedding"
      ? (ev.self ? (years ? t("weddingSelf", { names: name, years }) : t("weddingSelfNoYears", { names: name }))
        : years ? t("wedding", { names: name, years }) : t("weddingNoYears", { names: name }))
      : years ? t("death", { name, years }) : t("deathNoYears", { name });
  const death = ev.kind === "death";
  const icon = ev.kind === "birthday" ? (ev.self ? <CelebrationRoundedIcon /> : <CakeRoundedIcon />)
    : ev.kind === "wedding" ? <RingsIcon /> : <CandleIcon />;
  return (
    <Stack direction="row" spacing={1.5} data-testid="today-event" data-kind={ev.kind} data-self={ev.self ? "1" : undefined}
      sx={(theme) => ({
        alignItems: "center", p: 1.25, borderRadius: 1, border: "1px solid", // theme radius like the other boxes, never pill-shaped
        ...(ev.kind === "birthday" ? {
          borderColor: "color-mix(in srgb, var(--mui-palette-secondary-main) 35%, transparent)",
          background: "linear-gradient(135deg, color-mix(in srgb, var(--mui-palette-secondary-main) 12%, transparent), color-mix(in srgb, var(--mui-palette-primary-main) 10%, transparent))",
        } : ev.kind === "wedding" ? {
          borderColor: "#d4af37",
          background: "linear-gradient(135deg, rgba(247,231,206,.75), rgba(230,200,122,.35))",
          color: "#3b2f12",
          ...theme.applyStyles("dark", { background: "linear-gradient(135deg, rgba(212,175,55,.22), rgba(120,95,30,.18))", color: "#f7e7ce" }),
        } : {
          borderColor: "#000", background: "#1a1a1c", color: "rgba(255,255,255,.82)",
          ...theme.applyStyles("dark", { borderColor: "rgba(255,255,255,.18)", background: "#0b0b0c" }),
        }),
      })}>
      <Stack direction="row" sx={{ flexShrink: 0 }}>
        {ev.persons.map((p, i) => (
          <Box key={p.id} component={Link} href={`/family/${p.id}`} aria-label={p.name} data-testid="today-person"
            sx={{ ml: i ? 0.5 : 0, borderRadius: "50%", display: "inline-flex", textDecoration: "none",
              outline: "2px solid", outlineColor: ev.kind === "wedding" ? "#d4af37" : death ? "rgba(255,255,255,.25)" : "var(--mui-palette-background-paper)" }}>
            <PersonAvatar name={p.name} photo={p.photo} size={40} sx={death ? { filter: "grayscale(1)", opacity: 0.85 } : undefined} />
          </Box>
        ))}
      </Stack>
      <Box sx={{ flex: 1, minWidth: 0 }}>
        <Typography sx={{ fontWeight: death ? 500 : 700, ...(death ? { fontStyle: "italic" } : {}) }} data-testid="today-text">{text}</Typography>
        {/* death day: age at death and the age they would be today (birth date known) */}
        {death && ev.ageAtDeath != null && ev.ageToday != null && (
          <Typography variant="body2" sx={{ mt: 0.25, opacity: 0.8 }} data-testid="today-death-age">
            {t("deathAge", { ageAtDeath: ev.ageAtDeath, ageToday: ev.ageToday, gender: ev.persons[0]?.gender ?? "x", name: ev.persons[0]?.name.split(" ")[0] ?? "" })}
          </Typography>
        )}
      </Box>
      <Box sx={{ flexShrink: 0, display: "inline-flex", opacity: death ? 0.7 : 1,
        color: ev.kind === "birthday" ? "secondary.main" : ev.kind === "wedding" ? "#b8901f" : "#f3c969" }}>{icon}</Box>
    </Stack>
  );
}

export default function FamilyTodayCard({ today, userId, selfName }: { today?: FamilyToday; userId: string; selfName: string }) {
  const t = useTranslations("family.today");
  const [fired, setFired] = useState(false);
  const started = useRef(false);
  const events = today?.events ?? [];
  const festive = events.filter((e) => e.kind === "birthday" || e.kind === "wedding");
  const ownBirthday = events.some((e) => e.kind === "birthday" && e.self);
  const date = today?.date;

  useEffect(() => {
    if (!date || festive.length === 0 || started.current) return;
    started.current = true;
    const key = `tg_today_fireworks:${date}:${userId}`;
    try {
      if (localStorage.getItem(key)) return;
      localStorage.setItem(key, "1");
    } catch { /* storage blocked → still celebrate */ }
    if (prefersReducedMotion()) return;
    const colors = festive.every((e) => e.kind === "wedding") ? FIREWORK_COLORS.wedding
      : festive.some((e) => e.kind === "wedding") ? [...FIREWORK_COLORS.birthday, ...FIREWORK_COLORS.wedding.slice(0, 2)] : FIREWORK_COLORS.birthday;
    setFired(true);
    return launchFireworks(colors, ownBirthday);
    // festive is derived from today; date + count are enough to decide once per load
  }, [date, festive.length, ownBirthday, userId]); // eslint-disable-line react-hooks/exhaustive-deps

  if (events.length === 0) return null;
  const onlyDeath = festive.length === 0;
  return (
    <Card data-testid="family-today" data-fireworks={fired ? "1" : undefined}>
      <CardContent>
        <Typography variant="h6" sx={{ mb: 1.5, ...(onlyDeath ? { color: "text.secondary" } : {}) }}>{t("title")}</Typography>
        <Stack spacing={1}>
          {events.map((ev, i) => <EventRow key={`${ev.kind}-${ev.persons.map((p) => p.id).join("-")}-${i}`} ev={ev} selfName={selfName} />)}
        </Stack>
      </CardContent>
    </Card>
  );
}
