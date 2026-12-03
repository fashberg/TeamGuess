"use client";
// Scenes of the lobby screen (LobbyScreen). Everything is laid out on a fixed 1080×1920 canvas that is scaled to the
// display, so sizes are plain pixels. Designed for a 65" portrait screen read from ~4 m: large type (≥ 40 px, bold),
// few rows, big photos, calm animations.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { alpha, Box, Collapse, Stack } from "@mui/material";
import { keyframes } from "@mui/material/styles";
import CheckRoundedIcon from "@mui/icons-material/CheckRounded";
import PersonAvatar from "@/components/PersonAvatar";
import { formatSince } from "@/components/BusinessCard";
import { REVEAL_CORRECT } from "@/components/RevealSheet";
import { mediaUrl, optionLabel } from "@/lib/hooks";
import type { Reveal } from "@/lib/types";
import type { LobbyData, LobbyPerson, LobbyQuestion } from "@/lib/lobbyApi";

/** Colours of the dark lobby canvas (per skin: page background, card, accent). */
export interface LobbyColors { mode: "dark" | "light"; bg: string; card: string; accent: string; fg: string; muted: string;
  /** correct answers as text (facts list, answer card) */ good: string;
  /** gradient for large text (TeamGuess, points) */ grad: string }

export const fadeIn = keyframes`from{opacity:0;transform:translateY(24px)}to{opacity:1;transform:none}`;
const slideIn = keyframes`from{opacity:0;transform:translateX(120px)}to{opacity:1;transform:none}`;
const rise = keyframes`from{opacity:0;transform:translateY(160px)}to{opacity:1;transform:none}`;
const pop = keyframes`0%{opacity:0;transform:scale(.7)}70%{opacity:1;transform:scale(1.06)}100%{transform:scale(1)}`;
const shrink = keyframes`from{transform:scaleX(1)}to{transform:scaleX(0)}`;
const grow = keyframes`from{transform:scaleX(0)}to{transform:scaleX(1)}`;

/** Gradient text in the skin's colours (light mode: a darker gradient for contrast, see LobbyColors.grad). */
const gradText = (c: LobbyColors) => ({ background: c.grad, WebkitBackgroundClip: "text", backgroundClip: "text", color: "transparent" }) as const;
const clamp = (lines: number) => ({ display: "-webkit-box", WebkitLineClamp: lines, WebkitBoxOrient: "vertical" as const, overflow: "hidden" });

/** Counts from 0 to value (ease-out) after delay ms. */
function useCountUp(value: number, delay = 0, duration = 1800) {
  const [shown, setShown] = useState(0);
  useEffect(() => {
    let raf = 0;
    let t0 = 0;
    const step = (t: number) => {
      if (!t0) t0 = t;
      const k = Math.min(1, (t - t0) / duration);
      setShown(Math.round(value * (1 - Math.pow(1 - k, 3))));
      if (k < 1) raf = requestAnimationFrame(step);
    };
    const id = setTimeout(() => { raf = requestAnimationFrame(step); }, delay);
    return () => { clearTimeout(id); cancelAnimationFrame(raf); };
  }, [value, delay, duration]);
  return shown;
}

function Points({ value, delay, size, c }: { value: number; delay: number; size: number; c: LobbyColors }) {
  const t = useTranslations("lobby");
  const shown = useCountUp(value, delay);
  return <Box sx={{ fontSize: size, fontWeight: 800, fontVariantNumeric: "tabular-nums", lineHeight: 1.1, ...gradText(c) }}>
    {t("points", { points: shown })}</Box>;
}

/** Brand logo of the tenant's company skin or the TeamGuess icon. */
const brandLogo = (t: LobbyData["tenant"]) => (t.skin === "company" ? t.brand?.logo : undefined);

export function LobbyLogo({ tenant, height, dark = true }: { tenant: LobbyData["tenant"]; height: number; dark?: boolean }) {
  const logo = brandLogo(tenant);
  if (logo) return <Box component="img" src={dark ? logo.dark : logo.light} alt={tenant.brand?.name ?? ""} sx={{ height, maxWidth: 900, display: "block" }} />;
  return <Box component="img" src="/icon.svg" alt="" sx={{ width: height, height, display: "block" }} />;
}

/** Top bar: logo + "TeamGuess <tenant>" with the skin's gradient line underneath. */
export function LobbyHeader({ data, c }: { data: LobbyData; c: LobbyColors }) {
  return (
    <Box sx={{ height: 200, flex: "none", position: "relative", display: "flex", alignItems: "center", gap: "36px", px: "60px" }}>
      <LobbyLogo tenant={data.tenant} height={brandLogo(data.tenant) ? 72 : 110} dark={c.mode === "dark"} />
      <Box sx={{ minWidth: 0, fontSize: 72, fontWeight: 800, lineHeight: 1.05, letterSpacing: "-0.02em", color: c.fg, ...clamp(1) }}>
        <Box component="span" sx={gradText(c)}>TeamGuess</Box> {data.tenant.name}
      </Box>
      <Box sx={{ position: "absolute", left: 0, right: 0, bottom: 0, height: 10, background: "var(--gw-gradient)" }} />
    </Box>
  );
}

/** Bottom strip (all scenes except the outro): "Join in at" + join URL + QR code. */
export function LobbyStrip({ data, c }: { data: LobbyData; c: LobbyColors }) {
  const t = useTranslations("lobby");
  return (
    // QR code with the same gap (~32 px) to the gradient line above, the bottom and the right edge
    <Box data-testid="lobby-strip" sx={{ height: 320, flex: "none", display: "flex", alignItems: "center", gap: "40px", pl: "60px", pr: "32px",
      bgcolor: c.card, borderTop: "10px solid transparent", borderImage: "var(--gw-gradient) 1" }}>
      <Box sx={{ flex: 1, minWidth: 0 }}>
        <Box sx={{ fontSize: 50, fontWeight: 800, color: c.fg, lineHeight: 1.15 }}>{t("strip")}</Box>
        <Box sx={{ mt: "14px", fontSize: 42, fontWeight: 700, color: c.accent, lineHeight: 1.2 }}><UrlText url={data.joinUrl} /></Box>
      </Box>
      <QrCode src={data.qr} size={224} testId="lobby-qr-small" />
    </Box>
  );
}

export const shortUrl = (u: string) => u.replace(/^https?:\/\//, "").replace(/\/$/, "");

/** URL that wraps only after a slash ("teamguess.example.com/login/" | "acme"), never inside a word. */
function UrlText({ url }: { url: string }) {
  const parts = shortUrl(url).split("/");
  return <>{parts.map((p, i) => <span key={i}>{p}{i < parts.length - 1 && <>/<wbr /></>}</span>)}</>;
}

function QrCode({ src, size, testId }: { src: string; size: number; testId: string }) {
  return (
    <Box sx={{ p: `${Math.round(size * 0.05)}px`, bgcolor: "#fff", borderRadius: 1, flex: "none", lineHeight: 0 }}>
      <Box component="img" src={src} alt="QR" data-testid={testId}
        sx={{ width: size, height: size, imageRendering: "pixelated", display: "block" }} />
    </Box>
  );
}

// ---- Intro ----

export function IntroScene({ data, c }: { data: LobbyData; c: LobbyColors }) {
  const t = useTranslations("lobby");
  return (
    <Stack data-testid="lobby-intro" sx={{ flex: 1, alignItems: "center", justifyContent: "center", textAlign: "center", px: "60px", gap: "48px" }}>
      <Box sx={{ animation: `${pop} 1.2s ease-out both` }}><LobbyLogo tenant={data.tenant} height={brandLogo(data.tenant) ? 150 : 260} dark={c.mode === "dark"} /></Box>
      <Box sx={{ animation: `${fadeIn} 1s .5s ease-out both` }}>
        <Box sx={{ fontSize: 140, fontWeight: 900, lineHeight: 1, letterSpacing: "-0.03em", ...gradText(c) }}>TeamGuess</Box>
        <Box sx={{ mt: "24px", fontSize: 110, fontWeight: 800, lineHeight: 1.05, color: c.fg, overflowWrap: "anywhere" }}>{data.tenant.name}</Box>
      </Box>
      <Box sx={{ width: 360, height: 12, borderRadius: 1, background: "var(--gw-gradient)", animation: `${fadeIn} 1s 1s ease-out both` }} />
      <Box sx={{ fontSize: 64, fontWeight: 700, color: c.fg, lineHeight: 1.2, animation: `${fadeIn} 1s 1.4s ease-out both` }}>{t("tagline")}</Box>
      <Box sx={{ fontSize: 46, fontWeight: 600, color: c.muted, animation: `${fadeIn} 1s 2.2s ease-out both` }}>{t("comingUp")}</Box>
    </Stack>
  );
}

// ---- Leaderboards ----

const MEDAL = ["#f5c518", "#c9d1d9", "#d08a4b"];

export function BoardScene({ period, rows, c }: { period: "week" | "all"; rows: LobbyPerson[]; c: LobbyColors }) {
  const t = useTranslations("lobby");
  const title = t(period === "week" ? "weekTitle" : "allTitle");
  const podium = rows.slice(0, 3);
  const rest = rows.slice(3, 7);
  const lead = Math.max(0, ...rows.map((p) => p.points ?? 0)); // rows 4+: bar = share of the leader's points
  // podium order on screen: 2 – 1 – 3
  const order = [podium[1], podium[0], podium[2]];
  return (
    <Stack data-testid={`lobby-board-${period}`} sx={{ flex: 1, px: "60px", pt: "36px", minHeight: 0 }}>
      <Box sx={{ animation: `${fadeIn} .9s ease-out both` }}>
        <Box sx={{ fontSize: title.length > 20 ? 64 : 72, fontWeight: 900, lineHeight: 1.05, letterSpacing: "-0.02em", color: c.fg,
          whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" }}>{title}</Box>
        <Box sx={{ mt: "8px", fontSize: 36, fontWeight: 700, color: c.muted }}>{t(period === "week" ? "weekSub" : "allSub")}</Box>
      </Box>
      {!rows.length && (
        <Stack data-testid="lobby-board-empty" sx={{ flex: 1, alignItems: "center", justifyContent: "center", textAlign: "center", gap: "28px",
          px: "40px", animation: `${fadeIn} .9s .4s ease-out both` }}>
          <Box sx={{ fontSize: 64, fontWeight: 900, lineHeight: 1.15, color: c.fg }}>{t("weekEmpty")}</Box>
          <Box sx={{ fontSize: 40, fontWeight: 700, color: c.muted }}>{t("weekEmptyHint")}</Box>
        </Stack>
      )}
      <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr 1fr", alignItems: "end", gap: "28px", mt: "32px" }}>
        {order.map((p, i) => {
          if (!p) return <Box key={i} />;
          const rank = p.rank ?? i + 1;
          const first = rank === 1;
          const delay = first ? 1200 : rank === 2 ? 700 : 300;
          return (
            <Stack key={rank + p.name} data-testid="lobby-podium" sx={{ alignItems: "center", textAlign: "center", minWidth: 0,
              animation: `${rise} 1s ${delay}ms cubic-bezier(.2,.8,.2,1) both` }}>
              <PersonAvatar name={p.name} photo={p.photo} size={first ? 200 : 160} peek={false}
                sx={{ border: `8px solid ${MEDAL[rank - 1]}`, boxShadow: "0 12px 40px rgba(0,0,0,.45)", bgcolor: c.accent, color: c.bg }} />
              <Box sx={{ mt: "14px", fontSize: first ? 38 : 34, fontWeight: 800, lineHeight: 1.12, color: c.fg, ...clamp(2), overflowWrap: "anywhere" }}>{p.name}</Box>
              <Box sx={{ mt: "6px", whiteSpace: "nowrap" }}><Points value={p.points ?? 0} delay={delay + 600} size={first ? 40 : 34} c={c} /></Box>
              <Box sx={{ mt: "14px", width: "100%", height: first ? 130 : rank === 2 ? 100 : 76, bgcolor: c.card, borderRadius: 1,
                borderTop: `12px solid ${MEDAL[rank - 1]}`, display: "flex", alignItems: "center", justifyContent: "center",
                fontSize: first ? 80 : 62, fontWeight: 900, color: MEDAL[rank - 1] }}>{rank}</Box>
            </Stack>
          );
        })}
      </Box>
      <Stack sx={{ mt: "32px", gap: "16px" }}>
        {rest.map((p, i) => (
          <Stack key={p.rank + p.name} direction="row" data-testid="lobby-row"
            sx={{ alignItems: "center", gap: "20px", height: 136, flex: "none", px: "20px", bgcolor: c.card, borderRadius: 1,
              animation: `${slideIn} .9s ${1800 + i * 350}ms cubic-bezier(.2,.8,.2,1) both` }}>
            <Box sx={{ width: 64, fontSize: 50, fontWeight: 900, color: c.muted, textAlign: "center", fontVariantNumeric: "tabular-nums" }}>{p.rank}</Box>
            <PersonAvatar name={p.name} photo={p.photo} size={92} peek={false} sx={{ bgcolor: c.accent, color: c.bg }} />
            {/* rank 4+: smaller than the podium so long departments ("Organizational Development") fit on one line */}
            <Stack sx={{ flex: 1, minWidth: 0, gap: "12px" }}>
              <Stack direction="row" sx={{ alignItems: "center", gap: "20px" }}>
                <Box sx={{ flex: 1, minWidth: 0 }}>
                  <Box data-testid="lobby-row-name" sx={{ fontSize: 32, fontWeight: 800, color: c.fg, lineHeight: 1.15, ...clamp(1) }}>{p.name}</Box>
                  {p.department && <Box data-testid="lobby-row-dept" sx={{ fontSize: 26, fontWeight: 600, color: c.muted, lineHeight: 1.25, ...clamp(1) }}>{p.department}</Box>}
                </Box>
                <Box sx={{ whiteSpace: "nowrap" }}><Points value={p.points ?? 0} delay={2400 + i * 350} size={34} c={c} /></Box>
              </Stack>
              <Box data-testid="lobby-row-bar" sx={{ height: 10, borderRadius: 1, overflow: "hidden", bgcolor: alpha(c.muted, 0.18) }}>
                <Box sx={{ height: "100%", width: `${lead > 0 ? Math.min(100, ((p.points ?? 0) / lead) * 100) : 0}%`, borderRadius: 1,
                  bgcolor: c.accent, opacity: 0.75, transformOrigin: "left",
                  animation: `${grow} 1.2s ${2400 + i * 350}ms cubic-bezier(.2,.8,.2,1) both` }} />
              </Box>
            </Stack>
          </Stack>
        ))}
      </Stack>
    </Stack>
  );
}

// ---- Quiz ----

const LETTERS = ["A", "B", "C", "D", "E"];
/** Photo answers (2×2 grid): edge length of the square photo – photo-only answers and answers with a name below. */
const GRID_PHOTO = 340;
const GRID_PHOTO_LABELED = 250;

/** Answers as a 2×2 photo grid – unless the question itself shows a photo ("Who is this?"): then the names as a list
 *  so the question photo can be large. */
const photoGrid = (q: LobbyQuestion) => !q.image && q.options.some((o) => o.image);

/** Question text size on the lobby screen: a bit smaller overall, clearly smaller for long questions (more room for
 *  the answers and the reveal card). */
const questionFontSize = (len: number) => (len <= 40 ? 64 : len <= 70 ? 56 : len <= 100 ? 50 : 44);

/** Answers block that always fits: vertically centred in the space left below the question (and the reveal card);
 *  when the answers are taller than that space (long question + photo grid + reveal), it scales them down instead of
 *  letting them run over the question text. */
function FitAnswers({ grow, children, sx }: { grow: boolean; children: React.ReactNode; sx: object }) {
  const outer = useRef<HTMLDivElement>(null);
  const inner = useRef<HTMLDivElement>(null);
  const [k, setK] = useState(1);
  useLayoutEffect(() => {
    const o = outer.current, i = inner.current;
    if (!o || !i) return;
    const fit = () => {
      const need = i.offsetHeight, avail = o.clientHeight; // layout sizes, unaffected by the canvas scaling
      setK(need > avail && need > 0 ? Math.max(0.5, avail / need) : 1);
    };
    fit();
    const ro = new ResizeObserver(fit);
    ro.observe(o);
    ro.observe(i);
    return () => ro.disconnect();
  }, []);
  return (
    <Box ref={outer} sx={{ flex: grow ? "1 1 0" : "none", minHeight: 0, display: "flex", flexDirection: "column", justifyContent: "center" }}>
      <Box ref={inner} data-testid="lobby-answers" data-scale={k < 1 ? k.toFixed(2) : undefined}
        sx={{ flex: "none", transform: k < 1 ? `scale(${k})` : undefined, transformOrigin: "center", transition: "transform .25s ease-out", ...sx }}>
        {children}
      </Box>
    </Box>
  );
}

/** Countdown: large draining bar + seconds (re-mounted per question, so the CSS animation restarts). */
function Countdown({ ms, c }: { ms: number; c: LobbyColors }) {
  const [left, setLeft] = useState(Math.ceil(ms / 1000));
  useEffect(() => {
    const end = performance.now() + ms;
    const id = setInterval(() => setLeft(Math.max(0, Math.ceil((end - performance.now()) / 1000))), 200);
    return () => clearInterval(id);
  }, [ms]);
  return (
    <Stack direction="row" data-testid="lobby-countdown" sx={{ alignItems: "center", gap: "28px", mt: "28px" }}>
      <Box sx={{ flex: 1, height: 36, borderRadius: 1, bgcolor: c.card, overflow: "hidden" }}>
        <Box sx={{ height: "100%", background: "var(--gw-gradient)", transformOrigin: "left", animation: `${shrink} ${ms}ms linear both` }} />
      </Box>
      <Box sx={{ width: 150, textAlign: "right", fontSize: 96, fontWeight: 900, lineHeight: 1, color: left <= 5 ? "#fbbf24" : c.fg,
        fontVariantNumeric: "tabular-nums" }}>{left}</Box>
    </Stack>
  );
}

/** The fact of the reveal card the question asked about (or the person's role as context). */
function revealFact(rv: Reveal, family: boolean, locale: string, since: (d: string) => string, manager: (name: string) => string): string | undefined {
  const en = locale === "en";
  if (family) {
    switch (rv.highlight) {
      case "relation": return (en ? rv.relationEn || rv.relation : rv.relation) || undefined;
      case "residence": return rv.residence;
      case "profession": return rv.profession;
      case "born": case "age": return rv.born;
      case "died": return rv.died;
      case "maiden": return rv.maidenName;
      case "nickname": return rv.nickname;
      case "middle": return rv.middleName;
      case "partner": return rv.partner;
      case "species": return en ? rv.speciesEn || rv.species : rv.species;
      case "generation": return en ? rv.generationEn || rv.generation : rv.generation;
      case "household": return en ? rv.householdEn || rv.household : rv.household;
    }
    return (en ? rv.kinshipEn || rv.kinship : rv.kinship) || (en ? rv.relationEn || rv.relation : rv.relation) || rv.residence || undefined;
  }
  const depts = (rv.departments?.length ? rv.departments : rv.department ? [rv.department] : []).join(", ");
  switch (rv.highlight) {
    case "department": return depts || undefined;
    case "title": return rv.title;
    case "since": return rv.since ? since(rv.since) : undefined;
    case "manager": return rv.manager ? [depts, manager(rv.manager)].filter(Boolean).join(" · ") : undefined; // X's team + manager
  }
  return [rv.title, depts].filter(Boolean).join(" · ") || rv.location || undefined;
}

/** Proof list delay/lead (ms): scrolling starts this long after the reveal and reaches the end this long before it ends. */
const PROOF_SCROLL_PAD = 2000;

/** Reveal lists with more entries than fit (proof people, facts): a fixed-height window whose content scrolls down
 *  linearly – starting PROOF_SCROLL_PAD after the reveal, reaching the end PROOF_SCROLL_PAD before it ends. */
function AutoScroll({ height, ms, count, testId, sx, children }: {
  height: number; ms: number; count: number; testId: string; sx: object; children: React.ReactNode;
}) {
  const view = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const dist = (list.current?.scrollHeight ?? 0) - (view.current?.clientHeight ?? 0);
    if (dist <= 0 || !list.current?.animate) return;
    const anim = list.current.animate([{ transform: "translateY(0)" }, { transform: `translateY(-${dist}px)` }],
      { delay: PROOF_SCROLL_PAD, duration: Math.max(ms - 2 * PROOF_SCROLL_PAD, 500), easing: "linear", fill: "both" });
    return () => anim.cancel();
  }, [ms, count]); // not on every re-render: the scroll would restart
  return (
    <Box ref={view} data-testid={testId} sx={{ height, overflow: "hidden" }}>
      <Box ref={list} data-testid={`${testId}-list`} sx={sx}>{children}</Box>
    </Box>
  );
}

/** Proof people (3 columns, 2 rows visible; more scroll). */
function ProofGrid({ people, ms, c }: { people: NonNullable<Reveal["people"]>; ms: number; c: LobbyColors }) {
  const ROW = 96, GAP = 16;
  return (
    <AutoScroll height={2 * ROW + GAP} ms={ms} count={people.length} testId="lobby-proof"
      sx={{ display: "grid", gridTemplateColumns: "repeat(3, 1fr)", columnGap: "20px", rowGap: `${GAP}px` }}>
        {people.map((p) => (
          <Stack key={p.name} direction="row" sx={{ alignItems: "center", gap: "14px", minWidth: 0, height: ROW }}>
            <PersonAvatar name={p.name} photo={p.image} size={ROW} peek={false} sx={{ bgcolor: c.accent, color: c.bg, flex: "none" }} />
            <Box sx={{ fontSize: 30, fontWeight: 700, lineHeight: 1.15, color: c.fg, minWidth: 0, ...clamp(2) }}>{p.name}</Box>
          </Stack>
        ))}
    </AutoScroll>
  );
}

function RevealCard({ q, family, ms, c }: { q: LobbyQuestion; family: boolean; ms: number; c: LobbyColors }) {
  const t = useTranslations("lobby");
  const locale = useLocale();
  const rv = q.reveal;
  const correct = q.options[q.correct];
  const card = { bgcolor: c.card, borderRadius: 1, border: `6px solid ${REVEAL_CORRECT}`, p: "24px", animation: `${pop} .8s ease-out both` };
  if (rv?.people?.length) {
    return (
      <Box data-testid="lobby-reveal" sx={card}>
        <Box sx={{ fontSize: 44, fontWeight: 800, color: c.fg, mb: "12px", lineHeight: 1.2 }}>{t("proof", { count: rv.people.length })}</Box>
        {/* 3 columns × 2 rows over the full width: avatar + full name (up to 2 lines); more people scroll */}
        <ProofGrid people={rv.people} ms={ms} c={c} />
      </Box>
    );
  }
  if (rv?.facts?.length) {
    return (
      <Stack data-testid="lobby-reveal" sx={{ ...card, gap: "12px" }}>
        <Box sx={{ fontSize: 42, fontWeight: 800, color: c.muted, lineHeight: 1.2 }}>{t("facts")}</Box>
        {/* 2 × 2 visible (fits next to four list answers); more facts scroll */}
        <AutoScroll height={2 * 60 + 8} ms={ms} count={rv.facts.length} testId="lobby-facts"
          sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", columnGap: "48px", rowGap: "8px" }}>
          {rv.facts.map((f) => (
            <Stack key={f.label} direction="row" sx={{ alignItems: "center", gap: "20px", fontSize: 48, height: 60, lineHeight: 1.25,
              fontWeight: f.correct ? 900 : 700, color: f.correct ? c.good : c.fg, minWidth: 0 }}>
              <Box sx={{ flex: 1, minWidth: 0, ...clamp(1) }}>{f.label}</Box>
              <Box sx={{ fontVariantNumeric: "tabular-nums" }}>{f.count}</Box>
            </Stack>
          ))}
        </AutoScroll>
      </Stack>
    );
  }
  if (rv?.name) {
    const fact = revealFact(rv, family, locale, (d) => t("since", { date: formatSince(d, locale) ?? d }),
      (name) => t("manager", { name }));
    return (
      <Stack direction="row" data-testid="lobby-reveal" sx={{ ...card, alignItems: "center", gap: "36px" }}>
        <PersonAvatar name={rv.name} photo={rv.image} size={170} peek={false}
          sx={{ border: `6px solid ${REVEAL_CORRECT}`, bgcolor: c.accent, color: c.bg, flex: "none" }} />
        <Box sx={{ minWidth: 0 }}>
          <Box sx={{ fontSize: 60, fontWeight: 900, lineHeight: 1.1, color: c.fg, ...clamp(2), overflowWrap: "anywhere" }}>{rv.name}</Box>
          {fact && <Box sx={{ mt: "14px", fontSize: 46, fontWeight: 700, lineHeight: 1.2, color: c.accent, ...clamp(2) }}>{fact}</Box>}
        </Box>
      </Stack>
    );
  }
  // no card for this question type: the correct answer large
  return (
    <Stack data-testid="lobby-reveal" sx={{ ...card, alignItems: "center", textAlign: "center", gap: "12px" }}>
      <Box sx={{ fontSize: 44, fontWeight: 800, color: c.muted }}>{t("correctAnswer")}</Box>
      <Box sx={{ fontSize: 72, fontWeight: 900, color: c.good, lineHeight: 1.1, overflowWrap: "anywhere" }}>{correct ? optionLabel(correct, locale) : ""}</Box>
    </Stack>
  );
}

function OptionTile({ q, i, revealed, c }: { q: LobbyQuestion; i: number; revealed: boolean; c: LobbyColors }) {
  const locale = useLocale();
  const o = q.options[i];
  const right = revealed && i === q.correct;
  const dim = revealed && !right;
  const label = optionLabel(o, locale);
  const grid = photoGrid(q);
  const frame = { position: "relative" as const, bgcolor: right ? REVEAL_CORRECT : c.card, borderRadius: 1,
    border: `6px solid ${right ? "#4ade80" : "transparent"}`, opacity: dim ? 0.3 : 1, transition: "opacity .8s, background-color .8s, border-color .8s",
    animation: `${fadeIn} .7s ${300 + i * 200}ms ease-out both` };
  const check = right && (
    <Box sx={{ position: "absolute", top: -26, right: -26, zIndex: 2, width: 84, height: 84, borderRadius: "50%", bgcolor: "#4ade80", color: "#052e16",
      display: "flex", alignItems: "center", justifyContent: "center", animation: `${pop} .6s ease-out both` }}>
      <CheckRoundedIcon sx={{ fontSize: 64 }} />
    </Box>
  );
  if (grid) {
    // the photo fills the tile: square, cropped like everywhere else (object-fit cover) – no side margins
    const size = q.photoOnly ? GRID_PHOTO : GRID_PHOTO_LABELED;
    return (
      <Stack data-testid="lobby-option" data-correct={right || undefined}
        sx={{ ...frame, alignItems: "stretch", width: size + 12, minWidth: 0, overflow: "visible" }}>
        {o.person || !o.image
          ? <PersonAvatar name={label} photo={o.image} size={size} peek={false} variant="rounded"
              sx={{ bgcolor: c.accent, color: c.bg, borderRadius: 0.5, "& img": { objectFit: "cover" } }} />
          : <Box component="img" src={mediaUrl(o.image)} alt="" sx={{ width: size, height: size, objectFit: "cover", borderRadius: 0.5, display: "block" }} />}
        {!q.photoOnly && <Box sx={{ my: "10px", px: "8px", fontSize: 40, fontWeight: 800, color: right ? "#fff" : c.fg, textAlign: "center", lineHeight: 1.15,
          ...clamp(2), overflowWrap: "anywhere" }}>{label}</Box>}
        {/* newbie (< 6 weeks): a small band tilted by 45° across the bottom left corner of the photo, clipped at its
            edges – never over the face; only with the answer (reveal), not while guessing */}
        {revealed && o.newbie && (() => {
          const fs = size > 300 ? 20 : 16, w = size * 0.8, h = fs * 1.25 + 6, cx = size * 0.2;
          return (
            <Box sx={{ position: "absolute", top: 0, left: 0, width: size, height: size, overflow: "hidden", borderRadius: 0.5, zIndex: 1, pointerEvents: "none" }}>
              <Box data-testid="lobby-newbie" sx={{ animation: `${fadeIn} .8s ease-out both`, position: "absolute", left: cx - w / 2, top: size - cx - h / 2, width: w, height: h,
                transform: "rotate(45deg)", display: "flex", alignItems: "center", justifyContent: "center", boxSizing: "border-box",
                borderTop: "3px solid #16a34a", borderBottom: "3px solid #16a34a", bgcolor: "rgba(255,255,255,.92)", color: "#15803d",
                fontSize: fs, fontWeight: 900, letterSpacing: ".06em", textTransform: "uppercase", whiteSpace: "nowrap",
                boxShadow: "0 3px 10px rgba(0,0,0,.3)" }}>🌱 Newbie</Box>
            </Box>
          );
        })()}
        {/* letter top left (like the list answers), the check mark sits top right */}
        <Box data-testid="lobby-option-letter" sx={{ position: "absolute", top: 4, left: 4, width: 68, height: 68, borderRadius: "50%",
          display: "flex", alignItems: "center", justifyContent: "center", fontSize: 40, fontWeight: 900,
          bgcolor: right ? "#fff" : c.bg, color: right ? REVEAL_CORRECT : c.accent, boxShadow: "0 4px 14px rgba(0,0,0,.45)" }}>{LETTERS[i]}</Box>
        {check}
      </Stack>
    );
  }
  return (
    <Stack direction="row" data-testid="lobby-option" data-correct={right || undefined}
      sx={{ ...frame, alignItems: "center", gap: "28px", minHeight: 124, px: "28px", py: "14px" }}>
      <Box sx={{ width: 86, height: 86, flex: "none", borderRadius: "50%", display: "flex", alignItems: "center", justifyContent: "center",
        fontSize: 50, fontWeight: 900, bgcolor: right ? "#fff" : c.bg, color: right ? REVEAL_CORRECT : c.accent }}>{LETTERS[i]}</Box>
      <Box sx={{ flex: 1, minWidth: 0, fontSize: label.length > 40 ? 46 : 56, fontWeight: 800, lineHeight: 1.15, color: right ? "#fff" : c.fg,
        ...clamp(2), overflowWrap: "anywhere" }}>{label}{revealed && o.newbie && <Box component="span" data-testid="lobby-newbie" sx={{ ml: "14px" }}>🌱</Box>}</Box>
      {check}
    </Stack>
  );
}

export function QuizScene({ q, n, total, revealed, ms, revealMs, family, c }: {
  q: LobbyQuestion; n: number; total: number; revealed: boolean; ms: number; revealMs: number; family: boolean; c: LobbyColors;
}) {
  const t = useTranslations("lobby");
  const locale = useLocale();
  const text = locale === "en" ? q.textEn || q.textDe : q.textDe || q.textEn;
  const grid = photoGrid(q);
  return (
    <Stack data-testid={revealed ? "lobby-reveal-scene" : "lobby-question"} sx={{ flex: 1, px: "60px", pt: "36px", pb: "36px", minHeight: 0 }}>
      <Stack direction="row" sx={{ alignItems: "baseline", justifyContent: "space-between", gap: "28px", animation: `${fadeIn} .8s ease-out both` }}>
        <Box sx={{ fontSize: 64, fontWeight: 900, lineHeight: 1.1, ...gradText(c) }}>{t("quiz")}</Box>
        <Box sx={{ fontSize: 48, fontWeight: 800, color: c.muted, lineHeight: 1.1 }} data-testid="lobby-quiz-count">{t("quizCount", { n, total })}</Box>
      </Stack>
      {/* the countdown folds away at the reveal (smoothly, together with the reveal card unfolding) */}
      <Collapse in={!revealed} timeout={900} sx={{ flex: "none" }}><Countdown ms={ms} c={c} /></Collapse>
      <Box sx={{ mt: "36px", flex: "none", fontSize: questionFontSize(text.length), fontWeight: 800, lineHeight: 1.15, color: c.fg, ...clamp(4),
        animation: `${fadeIn} .8s .15s ease-out both` }} data-testid="lobby-question-text">{text}</Box>
      {/* middle area: question photo (takes the free space), replaced by the reveal card (its own height); the answers
          below take the rest and scale down if they don't fit */}
      {q.image ? (
        <Box data-testid="lobby-middle" sx={{ flex: revealed ? "none" : 1, minHeight: 0, display: "flex", alignItems: "center", justifyContent: "center", py: "20px" }}>
          {revealed ? <Box sx={{ width: "100%" }}><RevealCard q={q} family={family} ms={revealMs} c={c} /></Box>
            : <Box component="img" src={mediaUrl(q.image)} alt="" data-testid="lobby-question-image"
              sx={{ height: "100%", maxHeight: 540, aspectRatio: "1", objectFit: "cover", borderRadius: 1, display: "block",
                boxShadow: "0 16px 50px rgba(0,0,0,.5)", animation: `${pop} .9s .3s ease-out both` }} />}
        </Box>
      ) : (
        // no question photo: the reveal card unfolds below the question; the answers shrink and move down with it
        <Collapse in={revealed} timeout={900} data-testid="lobby-middle" sx={{ flex: "none" }}>
          <Box sx={{ py: "20px" }}>{revealed && <RevealCard q={q} family={family} ms={revealMs} c={c} />}</Box>
        </Collapse>
      )}
      <FitAnswers grow={!q.image || revealed}
        sx={grid ? { display: "grid", gridTemplateColumns: "auto auto", justifyContent: "center", gap: "28px" } : { display: "flex", flexDirection: "column", gap: "22px" }}>
        {q.options.map((_, i) => <OptionTile key={i} q={q} i={i} revealed={revealed} c={c} />)}
      </FitAnswers>
    </Stack>
  );
}

// ---- Outro ----

export function OutroScene({ data, c }: { data: LobbyData; c: LobbyColors }) {
  const t = useTranslations("lobby");
  return (
    <Stack data-testid="lobby-outro" sx={{ flex: 1, alignItems: "center", justifyContent: "center", textAlign: "center", px: "60px", gap: "44px" }}>
      <Box sx={{ fontSize: 100, fontWeight: 900, lineHeight: 1.05, color: c.fg, animation: `${fadeIn} .9s ease-out both` }}>{t("outroTitle")}</Box>
      <Box sx={{ animation: `${pop} 1.1s .4s ease-out both` }}><QrCode src={data.qr} size={760} testId="lobby-qr-large" /></Box>
      <Box sx={{ fontSize: 56, fontWeight: 800, color: c.accent, animation: `${fadeIn} .9s 1s ease-out both` }}><UrlText url={data.joinUrl} /></Box>
      <Box sx={{ fontSize: 48, fontWeight: 700, color: c.muted, animation: `${fadeIn} .9s 1.4s ease-out both` }}>{t("outroSub")}</Box>
    </Stack>
  );
}
