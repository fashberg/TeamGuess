"use client";
// Hidden easter egg of the org chart (tap on the company logo or a double click / double tap on empty space) and of
// the family tree (triple click / triple tap on empty space; a 🌳 emblem plays the logo); no hint in the UI. What
// differs per chart comes in as an EggGraph (eggGraph.ts). Sequence: the chart has already zoomed to "show all" → the
// faces and the logo grow → lines and department boxes burst (particles), names/labels fade (the chart does that via
// its data-egg attribute, driven by onPhase) → emojis tumble in from the top with confetti → everyone bounces around
// the screen: circle–circle elastic collisions (spatial grid), walls, a cruise speed with inertia; bodies can be
// grabbed and flung. The logo is a pinball bumper (doubles the impact speed, pulses); a tapped emoji turns into
// another one. Hovering a person grows them to the logo's size; a tap keeps them large with their name below, another
// tap makes them small again and the name drops to the floor. Emojis can't be burst: a long-press, right-click or
// double tap makes them "pfffft" and run away at 5× speed for 3 s. A tap on the logo (or Escape, or browser back) ends
// it: everyone flies back home, the chart fades back in.
// Board meeting (hidden too): with all top people (≥ 2) selected – they glow green – a tap on the logo starts a 10 s
// party: gradient ropes to the logo, they orbit it faster and faster, everyone else lines the screen edge and sends
// emojis that a black hole at the logo swallows, applause and SONG_BOARD; then +250 (POST /game/egg-board) and OK.
// Hidden game (no hint anywhere): the enlarged people are a selection; a long-press, right-click or double tap bursts a
// person (gone until the egg ends). A selection of complete teams forming one subtree (eggGame.ts; family tree:
// complete families, familyEgg.ts) wins: everyone else bursts, the winners line up as their little chart, fanfare,
// banner with the points from POST /game/egg-win, "Finish". IDDQD (cheat, see onKey) completes the selection to a
// winning one; a cheated egg books no points. The family tree has no board meeting.
// Rendering: everything (bodies, emojis, names, lines, particles) is drawn on ONE canvas (devicePixelRatio capped);
// avatars, the logo and emojis are pre-rendered once into bitmaps, per frame only drawImage; hit-testing in JS.
// Sound (audio: a context created in the user's tap): eggAudio.ts. ?eggdebug=1 shows frame statistics.
// Touch phones: a camera (pinch / two-finger or zoomed one-finger pan / double tap on empty space; wheel on desktop),
// bigger touch targets, slower movement on small screens, a resting finger slows things down and names the body
// under it. Physics lives in world space (= the screen at zoom 1); nothing is saved. window.__egg exposes the
// bodies for e2e tests.
import { useEffect, useRef, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Box, Button, Paper, Typography } from "@mui/material";
import { mediaUrl } from "@/lib/hooks";
import { avatarFontScale } from "@/components/PersonAvatar";
import { useEggBoardMutation, useEggWinMutation } from "@/lib/orgChartApi";
import { useMeQuery } from "@/lib/api";
import { useSkin } from "@/app/providers";
import { brandGradient, DEFAULT_GRADIENT } from "@/lib/brand";
import { emojiName } from "./eggEmojiNames";
import { eggAudio } from "./eggAudio";
import type { EggGraph } from "./eggGraph";
import { SONG_BPM, SONG_INTRO } from "./eggSong";
import { R } from "./orgLayout";

/** company: the logo body (bigger; a tap on it ends the egg) – shows the logo, else the emoji (family tree: 🌳), else
 *  the name. initials: the label of a person without photo (short code or initials). */
export interface EggBody { id: string; x: number; y: number; r: number; photo?: string | null; initials?: string; company?: boolean; logo?: { light: string; dark: string }; name?: string; emoji?: string;
  /** the app's creator: the first tap in an egg attaches a flag with a message (see startFlag) */ creator?: boolean }
export type EggPhase = "grow" | "explode" | "play" | "exit";

const EMOJIS = ["🎉", "😄", "🥳", "💖", "⭐", "🎈", "🦄", "🍀", "🌈", "✨", "🍕", "🎊", "😎", "🐣", "🌻", "🍩", "🚀", "🎵", "🐙", "🍓", "💫", "🤩", "🐳", "🧁", "🎁", "🌟", "🧑‍🚀", "🐧"];
/** A tapped emoji turns into another one from this larger pool. */
const POOL = [...EMOJIS, "🦊", "🐼", "🐸", "🦋", "🌵", "🍉", "🍒", "🥨", "🎸", "🎮", "🪐", "🌙", "☀️", "⚡", "🔥", "💎", "👑", "🎩", "🦖", "🐢",
  "🦩", "🍿", "🥑", "🍦", "🎯", "🛸", "🏆", "🧸", "🪅", "🐝", "🌸", "🍄", "😺", "🤖", "👾", "🎃"];
const BURST_MS = 300, POP_MS = 380;
// exit: the remaining people fly home calmly (staggered, springy arrival), then the burst ones fade back in, then the
// chart takes over again; the music fades over the return. A second Escape skips to the end.
const EXIT_FLY_MS = 4500, EXIT_STAGGER_MS = 750, EXIT_FADEIN_MS = 400;
/** ease-out with a gentle overshoot (springy arrival) */
const easeOutBack = (u: number) => { const c1 = 1.2, c3 = c1 + 1, v = Math.min(1, Math.max(0, u)) - 1; return 1 + c3 * v * v * v + c1 * v * v; };
// build-up at the start (≈4.5 s): the heads grow in a wave from the logo down the tree; every connector the wave passes
// lights up in the flowing brand gradient (company skin; otherwise the TeamGuess gradient), then burns up (ember front, sparks, ash); boxes char and dissolve; names fade;
// everyone the fire has passed starts moving right away; emojis tumble in at the end
// (≈7.6 s; with sound it is stretched/shrunk so that the emojis arrive when SONG_INTRO ends, everything wave-related
// scales along). The gradient front travels along each line from the parent to the child; the child grows when it
// arrives, then its own lines start; burning follows behind.
const BUILD_MS = 7600, WAVE0 = 500, WAVE_MS = 4400, GROW_EACH = 380, LIT_MS = 350, BURN_MS = 550, BOX_BURN_MS = 700, NAMES_AT = 3200;
const INTRO_MS = (SONG_INTRO.lead.length * 60 * 1000) / SONG_BPM / 4;
const GROW = 1.6, MIN_R = 16, EMOJI_R = 22;
// Speeds in px per 60 Hz frame; the same for any number of bodies (nothing scales with the count).
const MAX_V = 4.2;      // no thundering herd
const CRUISE = 1.6;     // everything keeps moving by itself at about this speed
const DAMP = 0.99;      // per frame above the cruise speed (inertia after a fling or a crash)
const BOUNCE = 0.85;    // restitution (walls and bodies)
const BUMP_V = 8.5;     // speed cap right after the logo (a pinball bumper: it doubles the impact speed)
// Slow field + magnifier around the mouse/pen (not touch): speed factor 5 % at the cursor, ≈30 % at half the radius,
// 100 % at the edge (0.05 + 0.95·u²); inside, bodies are drawn magnified (up to 2×), pushed outward (fisheye) and
// slightly warped; physics and collisions stay unchanged, hit-testing uses what is drawn.
const FIELD_R = 200;
const BUMP_MS = 900;
const FLEE_MS = 3000;   // an emoji that refuses to burst runs away at 5× speed for this long
const FLEE_X = 5;
const LONG_PRESS_MS = 500;
const ROCKET_AWAY_MS = 3500, BOSS_MS = 10000, BOSS_R = 180;
const DOUBLE_MS = 300;  // double click / double tap
const WIN_MS = 900;     // winners fly into their little org chart
const CHEAT_MS = 340;   // IDDQD completes the selection one person at a time (≤ 3/s)
const REVIVE_MS = 450;  // a burst person IDDQD needs pops back in
const MAX_DPR = 1.75;   // canvas resolution cap; lowered step by step while frames stay slow (adaptive quality)
const CONFETTI = ["#f44336", "#ff9800", "#ffeb3b", "#4caf50", "#2196f3", "#9c27b0", "#e91e63", "#00bcd4"];

type Kind = "person" | "logo" | "emoji";
interface B { i: number; id: string; x: number; y: number; vx: number; vy: number; r: number; r0: number; rMax: number; hx: number; hy: number;
  kind: Kind; born: number; drag: boolean; ex: number; ey: number; er: number; big: boolean; hover: boolean; bumped: number;
  gone: number; wx: number; wy: number; wr: number; pop: number; bmp: CanvasImageSource | null; name: string; flee: number; noHover: boolean; slow: boolean; creator: boolean;
  /** swipe specials: up = rocket (launch, gone, parachute back), down = king (crown, boss for 10 s) */
  rocket: { t0: number; stage: "up" | "away" | "chute"; x0: number; land: number } | null; boss: number;
  lab: { x: number; y: number; vy: number; falling: boolean; t: number; shown: boolean };
  /** name label of the person under the mouse (fades in/out) */ la: number;
  /** revived by IDDQD at (reverse burst) */ rev: number }
interface Particle { x: number; y: number; vx: number; vy: number; rot: number; vr: number; w: number; h: number; c: string; life: number; max: number; g: number }

const ease = (u: number) => 1 - Math.pow(1 - Math.min(1, Math.max(0, u)), 3);
const rMaxOf = (b: EggBody) => Math.max(b.r * GROW, b.company ? MIN_R * 2.4 : MIN_R);
const MAX_ZOOM = 4;     // camera inside the egg (pinch / wheel / double tap on empty space)
const TOUCH_HIT = 24;   // min touch target radius in screen px (nearest body wins)

/** A CSS color (vars, color-mix …) resolved to something a canvas understands. */
function resolveColor(css: string) {
  const d = document.createElement("div");
  d.style.color = css; d.style.display = "none";
  document.body.appendChild(d);
  const c = getComputedStyle(d).color;
  d.remove();
  return c || "#888";
}
const canvasOf = (px: number) => { const c = document.createElement("canvas"); c.width = c.height = Math.max(2, Math.ceil(px)); return c; };

/** cheat: IDDQD was used in this egg – nothing is booked, the dialog shows what it would have earned */
type WinState = { pending: boolean; points: number; people: number; round: number; capped: boolean; cheat?: boolean };
type BoardResult = { points: number; capped: boolean; cheat?: boolean };
const WIN_POINTS = 50, BOARD_POINTS = 250; // per person (game.EggPointsPerPerson) / board meeting – shown locally after a cheat
type Stats = { fps: number; p50: number; p95: number; render: number; physics: number; bodies: number; dpr: number };

/** graph: the chart behind the bodies (wave, burning lines, win rule, hint, winners' chart, board meeting – see
 *  eggGraph.ts; org chart or family tree). boxes: the department / family boxes on screen (drawn and burnt by the egg).
 *  songAt: audio time when the song starts (after the start whoosh). */
export default function OrgEasterEgg({ bodies, graph, boxes, songAt = 0, onPhase, onDone, audio }: {
  bodies: EggBody[]; graph: EggGraph; boxes: () => { x: number; y: number; w: number; h: number; ids: string[] }[]; songAt?: number;
  onPhase: (p: EggPhase) => void; onDone: () => void; audio?: AudioContext | null;
}) {
  const t = useTranslations("orgchart");
  const [eggWin] = useEggWinMutation();
  const [eggBoard] = useEggBoardMutation();
  const [boardWin, setBoardWin] = useState<({ pending: boolean } & BoardResult) | null>(null);
  const boardResult = useRef<BoardResult | null>(null);
  const [win, setWin] = useState<WinState | null>(null);
  const [stats, setStats] = useState<Stats | null>(null);
  const rootRef = useRef<HTMLDivElement | null>(null);
  const bgRef = useRef<HTMLDivElement | null>(null);
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const onWin = (personIds: string[], cheat: boolean) => {
    if (cheat) { setWin({ pending: false, points: WIN_POINTS * personIds.length, people: personIds.length, round: 0, capped: false, cheat }); return; }
    setWin({ pending: true, points: 0, people: 0, round: 0, capped: false });
    eggWin({ personIds }).unwrap()
      .then((r) => setWin({ pending: false, points: r.points, people: r.people, round: r.round, capped: r.capped }))
      .catch(() => setWin({ pending: false, points: 0, people: 0, round: 0, capped: false }));
  };
  const onBoard = (personIds: string[], cheat: boolean) => {
    if (cheat) { boardResult.current = { points: BOARD_POINTS, capped: false, cheat }; return; }
    boardResult.current = null;
    eggBoard({ personIds }).unwrap().then((r) => { boardResult.current = r; }).catch(() => { boardResult.current = { points: 0, capped: false }; });
  };
  const showBoard = () => setBoardWin(boardResult.current ? { pending: false, ...boardResult.current } : { pending: true, points: 0, capped: false });
  useEffect(() => { // the result may arrive after the 10 s
    if (!boardWin?.pending) return;
    const id = window.setInterval(() => { if (boardResult.current) setBoardWin({ pending: false, ...boardResult.current }); }, 300);
    return () => window.clearInterval(id);
  }, [boardWin]);
  const [cheater, setCheater] = useState(0);
  useEffect(() => { if (!cheater) return; const id = window.setTimeout(() => setCheater(0), 2500); return () => window.clearTimeout(id); }, [cheater]);
  const flagText = t("eggCreatorFlag");
  const locale = useLocale();
  const { data: me } = useMeQuery();
  const logoText = me?.tenant.name ? `TeamGuess – ${me.tenant.name}` : "TeamGuess";
  // flowing gradient: the brand gradient of the company skin, otherwise the TeamGuess default gradient
  const { skin, brand } = useSkin();
  const gradRef = useRef<string[]>(DEFAULT_GRADIENT);
  gradRef.current = skin === "company" ? brandGradient(brand) : DEFAULT_GRADIENT;
  const cb = useRef({ boxes, onPhase, onDone, onWin, hideWin: () => { setWin(null); setBoardWin(null); }, setStats, flagText, onBoard, showBoard, cheat: () => setCheater(Date.now()), locale, logoText });
  cb.current = { boxes, onPhase, onDone, onWin, hideWin: () => { setWin(null); setBoardWin(null); }, setStats, flagText, onBoard, showBoard, cheat: () => setCheater(Date.now()), locale, logoText };
  const exitRef = useRef<() => void>(() => undefined);
  const pushedRef = useRef(false); // our extra history entry (once per egg, also under StrictMode's double effects)

  useEffect(() => {
    const canvas = canvasRef.current!, root = rootRef.current!;
    const ctx = canvas.getContext("2d")!;
    const debug = new URLSearchParams(window.location.search).has("eggdebug");
    const dpr = Math.min(MAX_DPR, window.devicePixelRatio || 1); // bitmaps are rendered for this
    let cdpr = dpr; // canvas resolution (may drop when frames are slow)
    let W = 0, H = 0;
    const resize = () => {
      W = window.innerWidth; H = window.innerHeight;
      canvas.width = Math.round(W * cdpr); canvas.height = Math.round(H * cdpr);
      canvas.style.width = `${W}px`; canvas.style.height = `${H}px`;
    };
    resize();
    window.addEventListener("resize", resize);

    const col = {
      paper: resolveColor("var(--mui-palette-background-paper)"), text: resolveColor("var(--mui-palette-text-primary)"),
      line: resolveColor("color-mix(in srgb, var(--mui-palette-text-secondary) 60%, transparent)"),
      tint: resolveColor("color-mix(in srgb, var(--mui-palette-primary-main) 16%, var(--mui-palette-background-paper))"),
      grey: ["#9aa4b2", "#c3cad5", "#7d8796"],
    };
    const font = getComputedStyle(document.body).fontFamily || "sans-serif";
    const dark = document.documentElement.classList.contains("dark");

    const t0 = performance.now();
    let phase: EggPhase = "grow", exitAt = 0, raf = 0, last = t0, wonAt = 0, logoPulse = 0, linesAt = 0;
    const logoBody = bodies.find((b) => b.company);
    const bigR = logoBody ? rMaxOf(logoBody) : MIN_R * 2.4;
    // touch phones / small screens: a stronger green ring (and slower movement, see physics)
    const coarse = !!window.matchMedia?.("(pointer: coarse)").matches || Math.min(W, H) < 600;
    const lab = () => ({ x: 0, y: 0, vy: 0, falling: false, t: 0, shown: false });
    const bs: B[] = bodies.map((b, i) => ({ i, id: b.id, x: b.x, y: b.y, vx: 0, vy: 0, r: b.r, r0: b.r, rMax: rMaxOf(b), hx: b.x, hy: b.y,
      kind: b.company ? "logo" : "person", born: t0, drag: false, ex: b.x, ey: b.y, er: b.r, big: false, hover: false, bumped: 0, gone: 0,
      wx: 0, wy: 0, wr: 0, pop: 0, bmp: null, name: b.name ?? "", flee: 0, noHover: false, slow: false, creator: !!b.creator, rocket: null, boss: 0, lab: lab(), la: 0, rev: 0 }));
    const emojis: B[] = EMOJIS.map((e, i) => ({ i, id: `e${i}`, x: 0, y: -100, vx: 0, vy: 0, r: EMOJI_R, r0: EMOJI_R, rMax: EMOJI_R, hx: 0, hy: 0,
      kind: "emoji", born: Infinity, drag: false, ex: 0, ey: 0, er: EMOJI_R, big: false, hover: false, bumped: 0, gone: 0,
      wx: 0, wy: 0, wr: 0, pop: 0, bmp: null, name: e, flee: 0, noHover: false, slow: false, creator: false, rocket: null, boss: 0, lab: lab(), la: 0, rev: 0 }));
    const all = [...bs, ...emojis];
    const persons = bs.filter((b) => b.kind === "person");
    const logo = bs.find((b) => b.kind === "logo") ?? null;

    // ---- bitmaps (once): avatars at their largest egg size, the logo, emojis per glyph ----
    const avatarBitmap = (b: EggBody, size: number, img: HTMLImageElement | null) => {
      const px = size * 2 * dpr, c = canvasOf(px), g = c.getContext("2d")!, h = c.width / 2, ring = 3 * dpr;
      g.beginPath(); g.arc(h, h, h, 0, Math.PI * 2); g.fillStyle = col.paper; g.fill();
      g.save(); g.beginPath(); g.arc(h, h, h - ring, 0, Math.PI * 2); g.clip();
      g.fillStyle = col.tint; g.fillRect(0, 0, c.width, c.height);
      if (img) { const s = Math.max(c.width / img.naturalWidth, c.height / img.naturalHeight); g.drawImage(img, h - (img.naturalWidth * s) / 2, h - (img.naturalHeight * s) / 2, img.naturalWidth * s, img.naturalHeight * s); }
      else { const label = b.initials ?? ""; g.fillStyle = col.text; g.font = `700 ${Math.round(2 * (h - ring) * avatarFontScale(label))}px ${font}`; g.textAlign = "center"; g.textBaseline = "middle"; g.fillText(b.initials ?? "", h, h + h * 0.04); }
      g.restore();
      return c;
    };
    const logoBitmap = (b: EggBody, size: number, img: HTMLImageElement | null) => {
      const pad = 10 * dpr, px = size * 2 * dpr + pad * 2, c = canvasOf(px), g = c.getContext("2d")!, h = c.width / 2, rr = size * dpr;
      g.shadowColor = "rgba(0,0,0,.3)"; g.shadowBlur = 8 * dpr; g.shadowOffsetY = 2 * dpr;
      g.beginPath(); g.arc(h, h, rr, 0, Math.PI * 2); g.fillStyle = col.paper; g.fill();
      g.shadowColor = "transparent";
      if (img) { const box = rr * 1.4, s = Math.min(box / img.naturalWidth, box / img.naturalHeight); g.drawImage(img, h - (img.naturalWidth * s) / 2, h - (img.naturalHeight * s) / 2, img.naturalWidth * s, img.naturalHeight * s); }
      else if (b.emoji) {
        g.font = `${Math.round(rr * 1.25)}px "Apple Color Emoji","Segoe UI Emoji","Noto Color Emoji",${font}`;
        g.textAlign = "center"; g.textBaseline = "middle"; g.fillText(b.emoji, h, h + rr * 0.06);
      } else {
        g.fillStyle = col.text; g.font = `700 ${Math.round(rr * 0.28)}px ${font}`; g.textAlign = "center"; g.textBaseline = "middle";
        const words = (b.name ?? "").split(" "), lines: string[] = [];
        for (const w of words) { const l = lines[lines.length - 1]; if (l && g.measureText(`${l} ${w}`).width < rr * 1.6) lines[lines.length - 1] = `${l} ${w}`; else lines.push(w); }
        lines.slice(0, 3).forEach((l, k, arr) => g.fillText(l, h, h + (k - (arr.length - 1) / 2) * rr * 0.32));
      }
      return { c, pad };
    };
    let logoPad = 0;
    bodies.forEach((b, i) => {
      const body = bs[i];
      if (b.company) {
        const done = (img: HTMLImageElement | null) => { const r = logoBitmap(b, body.rMax, img); body.bmp = r.c; logoPad = r.pad; };
        done(null);
        const src = b.logo ? (dark ? b.logo.dark : b.logo.light) : null;
        if (src) { const img = new Image(); img.onload = () => done(img); img.src = src; }
        return;
      }
      const size = Math.max(body.rMax, bigR);
      body.bmp = avatarBitmap(b, size, null);
      if (b.photo) { const img = new Image(); img.decoding = "async"; img.onload = () => { photos.set(body.i, img); body.bmp = avatarBitmap(b, size, img); }; img.src = mediaUrl(b.photo) ?? ""; }
    });
    // sharper bitmaps for big / magnified people (2× or 4×), rendered lazily from the photo, at most 30 kept (LRU)
    const photos = new Map<number, HTMLImageElement>();
    const hiRes = new Map<string, HTMLCanvasElement>();
    const pickBitmap = (b: B, displayPx: number): CanvasImageSource => {
      const base = b.bmp as HTMLCanvasElement, need = displayPx * dpr;
      if (need <= base.width * 1.05) return base;
      const level = need > base.width * 2.1 ? 4 : 2, key = `${b.i}:${level}`;
      let c = hiRes.get(key);
      if (c) { hiRes.delete(key); hiRes.set(key, c); return c; } // most recently used
      const src = bodies[b.i];
      c = avatarBitmap(src, Math.max(b.rMax, bigR) * level, photos.get(b.i) ?? null);
      hiRes.set(key, c);
      if (hiRes.size > 30) hiRes.delete(hiRes.keys().next().value!);
      return c;
    };
    const emojiCache = new Map<string, HTMLCanvasElement>();
    const emojiBitmap = (e: string) => {
      let c = emojiCache.get(e);
      if (!c) {
        c = canvasOf(EMOJI_R * 2 * dpr * 1.2);
        const g = c.getContext("2d")!;
        g.font = `${Math.round(EMOJI_R * 1.6 * dpr)}px "Apple Color Emoji","Segoe UI Emoji","Noto Color Emoji",${font}`;
        g.textAlign = "center"; g.textBaseline = "middle"; g.fillText(e, c.width / 2, c.width / 2 + dpr * 2);
        emojiCache.set(e, c);
      }
      return c;
    };
    emojis.forEach((e) => { e.bmp = emojiBitmap(e.name); });
    const nameW = new Map<string, number>();

    // ---- particles (confetti and burst puffs) on the same canvas ----
    const parts: Particle[] = [];
    const puff = (x: number, y: number, n: number, colors: string[], speed: number, g = 0.12) => {
      for (let k = 0; k < n && parts.length < 600; k++) {
        const a = Math.random() * Math.PI * 2, v = speed * (0.4 + Math.random() * 0.8);
        parts.push({ x, y, vx: Math.cos(a) * v, vy: Math.sin(a) * v, rot: Math.random() * 6, vr: (Math.random() - 0.5) * 0.4, w: 4 + Math.random() * 4, h: 3 + Math.random() * 3,
          c: colors[k % colors.length] ?? "#888", life: 0, max: 50 + Math.random() * 30, g });
      }
    };
    const rain = (x: number, y: number, n: number, angle: number) => {
      for (let k = 0; k < n && parts.length < 600; k++) {
        const a = angle + (Math.random() - 0.5) * 1.2, v = 8 + Math.random() * 8;
        parts.push({ x, y, vx: Math.cos(a) * v, vy: Math.sin(a) * v, rot: Math.random() * 6, vr: (Math.random() - 0.5) * 0.3, w: 6 + Math.random() * 5, h: 4 + Math.random() * 3,
          c: CONFETTI[k % CONFETTI.length], life: 0, max: 140 + Math.random() * 60, g: 0.18 });
      }
    };

    cb.current.onPhase("grow");
    let sound: ReturnType<typeof eggAudio> | null = null;
    try { if (audio) { audio.resume().catch(() => undefined); sound = eggAudio(audio, songAt); } } catch { sound = null; }
    // build-up length: the emojis arrive when the song's intro ends (without sound: BUILD_MS); the wave scales along
    const build = sound && audio && songAt ? Math.min(9500, Math.max(5500, (songAt - audio.currentTime) * 1000 + INTRO_MS)) : BUILD_MS;
    const tk = build / BUILD_MS;
    const setPhase = (p: EggPhase) => {
      phase = p; cb.current.onPhase(p);
      root.dataset.phase = p;
      if (bgRef.current) bgRef.current.style.opacity = p === "play" ? "1" : "0"; // the egg's own backdrop (covers the header too)
    };
    root.dataset.phase = "grow";
    root.dataset.people = String(persons.length);
    root.dataset.emojis = String(emojis.length);

    // ---- magnifier (render + hit-testing only) ----
    const mouse = { x: 0, y: 0, on: false }; // world coordinates
    // camera: screen = world · k + (x, y); k 1…MAX_ZOOM, the world (the screen at zoom 1) always fills the screen.
    // Physics stays in world space; drawing and hit-testing go through the camera.
    const cam = { k: 1, x: 0, y: 0, anim: null as null | { from: { k: number; x: number; y: number }; to: { k: number; x: number; y: number }; t0: number; dur: number } };
    const clampCam = (c: { k: number; x: number; y: number }) => {
      c.k = Math.min(MAX_ZOOM, Math.max(1, c.k));
      c.x = Math.min(0, Math.max(W - W * c.k, c.x)); c.y = Math.min(0, Math.max(H - H * c.k, c.y));
      return c;
    };
    /** zoom to k keeping the world point under screen (sx, sy) there */
    const zoomed = (k: number, sx: number, sy: number) => {
      const wx = (sx - cam.x) / cam.k, wy = (sy - cam.y) / cam.k, kk = Math.min(MAX_ZOOM, Math.max(1, k));
      return clampCam({ k: kk, x: sx - wx * kk, y: sy - wy * kk });
    };
    const camTo = (to: { k: number; x: number; y: number }, dur = 280) => { cam.anim = { from: { k: cam.k, x: cam.x, y: cam.y }, to, t0: performance.now(), dur }; };
    const camReset = () => { if (cam.k > 1.001 || cam.anim) camTo({ k: 1, x: 0, y: 0 }, 400); };
    const toWorld = (sx: number, sy: number) => ({ x: (sx - cam.x) / cam.k, y: (sy - cam.y) / cam.k });
    const fieldR = () => FIELD_R / cam.k; // the lens / slow field keeps its size on screen
    // touch: a finger resting on empty space slows the bodies near it (like the mouse) and names the body under it
    const touch = { on: false, id: -1, x: 0, y: 0, under: null as B | null, since: 0 };
    type Lens = { x: number; y: number; s: number; ang: number; sr: number; st: number };
    const lens = (b: B): Lens | null => {
      if (!mouse.on || phase === "exit" || wonAt || b.drag) return null;
      const dx = b.x - mouse.x, dy = b.y - mouse.y, d = Math.hypot(dx, dy);
      if (d >= fieldR()) return null;
      const u = d / fieldR(), w = (Math.cos(u * Math.PI) + 1) / 2;   // 1 at the cursor, 0 at the edge
      const g = (2.5 * u) / (1.5 * u + 1);                          // fisheye: pushed outward, g(1) = 1 (seamless edge)
      const ux = d > 0.01 ? dx / d : 0, uy = d > 0.01 ? dy / d : 0;
      return { x: mouse.x + ux * fieldR() * g, y: mouse.y + uy * fieldR() * g, s: 1 + w, ang: Math.atan2(dy, dx), sr: 1 + 0.14 * w, st: 1 - 0.1 * w };
    };
    /** the lens warp: axis-aligned stretch from the radial direction (no rotation, faces stay upright) */
    const warp = (L: Lens) => {
      const cx = Math.cos(L.ang) ** 2, cy = Math.sin(L.ang) ** 2;
      return { fx: L.st + (L.sr - L.st) * cx, fy: L.st + (L.sr - L.st) * cy };
    };
    /** draws img centred at (x,y) with size×size, through the lens when the body is inside it */
    const blit = (img: CanvasImageSource, b: B, size: number, x = b.x, y = b.y) => {
      const L = lens(b);
      if (!L) { ctx.drawImage(img, x - size / 2, y - size / 2, size, size); return; }
      const z = size * L.s, { fx, fy } = warp(L);
      ctx.save(); ctx.translate(L.x + (x - b.x) * L.s, L.y + (y - b.y) * L.s); ctx.scale(fx, fy);
      ctx.drawImage(img, -z / 2, -z / 2, z, z); ctx.restore();
    };
    /** ring path around a body at radius rr (already magnified): bent like the photo inside the lens */
    const ringPath = (L: Lens | null, x: number, y: number, rr: number) => {
      ctx.beginPath();
      if (!L) { ctx.arc(x, y, rr, 0, Math.PI * 2); return; }
      const { fx, fy } = warp(L);
      ctx.ellipse(x, y, rr * fx, rr * fy, 0, 0, Math.PI * 2);
    };
    const dotColor = resolveColor("color-mix(in srgb, var(--mui-palette-text-primary) 9%, transparent)");
    const rimColor = resolveColor("color-mix(in srgb, var(--mui-palette-text-primary) 12%, transparent)");
    const drawLensBackground = () => { // the backdrop's dot grid, warped inside the lens
      if (!mouse.on || phase === "exit" || wonAt) return;
      ctx.save();
      ctx.beginPath(); ctx.arc(mouse.x, mouse.y, fieldR(), 0, Math.PI * 2);
      ctx.fillStyle = col.paper; ctx.fill(); ctx.clip();
      ctx.fillStyle = dotColor;
      const x0 = Math.floor((mouse.x - fieldR() - 11) / 22), x1 = Math.ceil((mouse.x + fieldR() - 11) / 22);
      const y0 = Math.floor((mouse.y - fieldR() - 11) / 22), y1 = Math.ceil((mouse.y + fieldR() - 11) / 22);
      ctx.beginPath();
      for (let gx = x0; gx <= x1; gx++) for (let gy = y0; gy <= y1; gy++) {
        const px = 11 + gx * 22, py = 11 + gy * 22, dx = px - mouse.x, dy = py - mouse.y, d = Math.hypot(dx, dy);
        if (d >= fieldR() + 4) continue;
        const u = Math.min(1, d / fieldR()), g = (2.5 * u) / (1.5 * u + 1), w = (Math.cos(u * Math.PI) + 1) / 2, k = d > 0.01 ? (fieldR() * g) / d : 0;
        const r = 1.1 * (1 + w);
        ctx.moveTo(mouse.x + dx * k + r, mouse.y + dy * k); ctx.arc(mouse.x + dx * k, mouse.y + dy * k, r, 0, Math.PI * 2);
      }
      ctx.fill();
      ctx.restore();
      ctx.strokeStyle = rimColor; ctx.lineWidth = 1;
      ctx.beginPath(); ctx.arc(mouse.x, mouse.y, fieldR() - 0.5, 0, Math.PI * 2); ctx.stroke();
    };

    // ---- the creator's flag: the first tap on the app's creator (once per egg) attaches a waving flag with a message on
    // a short rope; after 30 s the letters burst one by one and the empty cloth blows away ----
    const FLAG_MS = 20000, ROPE_N = 6, ROPE_L = 12, LINE_H = 16;
    const flagBg = resolveColor("var(--mui-palette-primary-main)"), flagFg = resolveColor("var(--mui-palette-primary-contrastText)");
    type Flag = { b: B; t0: number; rope: { x: number; y: number }[]; lines: { text: string; xs: number[] }[]; w: number; h: number;
      hidden: Set<number>; total: number; nextBurst: number; tf: { x: number; y: number; ang: number; x0: number } | null; ending: boolean; pops: number;
      fly: { x: number; y: number; vx: number; vy: number; ang: number; vr: number } | null };
    let flag: Flag | null = null, flagUsed = false, flagStarts = 0;
    const startFlag = (b: B) => {
      flagUsed = true; flagStarts++;
      ctx.font = `700 12px ${font}`;
      const text = cb.current.flagText, words = text.split(" "), half = text.length / 2, lines: string[] = [""];
      for (const w of words) { const l = lines[lines.length - 1]; if (lines.length === 1 && l.length + w.length > half && l) lines.push(w); else lines[lines.length - 1] = l ? `${l} ${w}` : w; }
      const ls = lines.map((line) => ({ text: line, xs: [...line].map((_, k) => ctx.measureText(line.slice(0, k)).width) }));
      const w = Math.max(...lines.map((l) => ctx.measureText(l).width)) + 24;
      flag = { b, t0: performance.now(), rope: Array.from({ length: ROPE_N }, (_, k) => ({ x: b.x - k * ROPE_L, y: b.y })), lines: ls, w, h: lines.length * LINE_H + 12,
        hidden: new Set(), total: ls.reduce((n, l) => n + l.xs.length, 0), nextBurst: 0, tf: null, fly: null, ending: false, pops: 0 };
    };
    const updateFlag = (now: number, f: number) => {
      const F = flag;
      if (!F) return;
      if (F.fly) { // the empty cloth blows away
        const y = F.fly; y.vx += 0.12 * f; y.vy -= 0.04 * f; y.x += y.vx * f; y.y += y.vy * f; y.ang += y.vr * f;
        if (y.x > W + F.w + 100 || y.y < -F.w - 100) flag = null;
        return;
      }
      // the rope starts at the back edge of the avatar (opposite to the motion), so it never crosses the face
      const r = F.rope, b0 = F.b, sp = Math.hypot(b0.vx, b0.vy);
      const bx = sp > 0.2 ? -b0.vx / sp : (r[1].x - b0.x) / (Math.hypot(r[1].x - b0.x, r[1].y - b0.y) || 1), by = sp > 0.2 ? -b0.vy / sp : (r[1].y - b0.y) / (Math.hypot(r[1].x - b0.x, r[1].y - b0.y) || 1);
      r[0].x = b0.x + bx * b0.r * 0.9; r[0].y = b0.y + by * b0.r * 0.9;
      for (let k = 1; k < r.length; k++) { // rope: droops a little, keeps its segment length, lags behind the body
        const p = r[k], q = r[k - 1];
        p.y += 0.6 * f;
        const dx = p.x - q.x, dy = p.y - q.y, d = Math.hypot(dx, dy) || 1;
        p.x = q.x + (dx / d) * ROPE_L; p.y = q.y + (dy / d) * ROPE_L;
      }
      if ((now - F.t0 < FLAG_MS && !F.ending) || !F.tf || now < F.nextBurst) return;
      // letters burst one by one
      const left: number[] = [];
      for (let k = 0; k < F.total; k++) if (!F.hidden.has(k)) left.push(k);
      if (!left.length) { const e = r[r.length - 1]; F.fly = { x: e.x, y: e.y, vx: 5, vy: -3, ang: F.tf.ang, vr: 0.04 }; return; }
      // all letters gone within ≈0.7 s: several per frame, a quiet pop only now and then
      const k = left[Math.floor(Math.random() * left.length)];
      for (let extra = 0; extra < Math.ceil(F.total / 42) - 1 && left.length > 1; extra++) { const j = left[Math.floor(Math.random() * left.length)]; F.hidden.add(j); }
      F.hidden.add(k);
      let li = 0, ci = k;
      while (ci >= F.lines[li].xs.length) { ci -= F.lines[li].xs.length; li++; }
      const lx = F.tf.x0 + 12 + F.lines[li].xs[ci], ly = -F.h / 2 + 6 + LINE_H * (li + 0.5), c = Math.cos(F.tf.ang), s2 = Math.sin(F.tf.ang);
      if (F.lines[li].text[ci] !== " ") { puff(F.tf.x + lx * c - ly * s2, F.tf.y + lx * s2 + ly * c, 3, [flagBg, flagFg], 2, 0.06); if (++F.pops % 4 === 0) sound?.pop(true); }
      F.nextBurst = now + 16;
    };
    /** is (x, y) on the flag cloth? (in the cloth's rotated frame) */
    const flagHit = (x: number, y: number) => {
      const F = flag;
      if (!F || !F.tf || F.fly || F.ending) return false;
      const dx = x - F.tf.x, dy = y - F.tf.y, c = Math.cos(-F.tf.ang), s2 = Math.sin(-F.tf.ang), lx = dx * c - dy * s2, ly = dx * s2 + dy * c;
      return lx >= F.tf.x0 && lx <= F.tf.x0 + F.w && Math.abs(ly) <= F.h / 2 + 4;
    };
    const drawFlag = (now: number) => {
      const F = flag;
      if (!F || phase === "exit") return;
      let x: number, y: number, ang: number, x0: number;
      if (F.fly) { ({ x, y, ang } = F.fly); x0 = 0; }
      else {
        const r = F.rope, e = r[r.length - 1], q = r[r.length - 2];
        ctx.strokeStyle = col.text; ctx.lineWidth = 1.5; ctx.beginPath(); ctx.moveTo(r[0].x, r[0].y);
        for (const p of r) ctx.lineTo(p.x, p.y);
        ctx.stroke();
        const a = Math.atan2(e.y - q.y, e.x - q.x), flip = Math.cos(a) < 0; // the cloth trails behind; text stays readable
        x = e.x; y = e.y; ang = flip ? a + Math.PI : a; x0 = flip ? -F.w : 0;
      }
      F.tf = { x, y, ang, x0 };
      ctx.save(); ctx.translate(x, y); ctx.rotate(ang);
      // cloth with a flutter wave along its length
      const n = 12, wave = (i: number) => Math.sin(i * 0.9 - now / 110) * 3 * (x0 < 0 ? 1 - i / n : i / n);
      ctx.beginPath();
      for (let i = 0; i <= n; i++) ctx.lineTo(x0 + (F.w * i) / n, -F.h / 2 + wave(i));
      for (let i = n; i >= 0; i--) ctx.lineTo(x0 + (F.w * i) / n, F.h / 2 + wave(i));
      ctx.closePath(); ctx.fillStyle = flagBg; ctx.fill();
      ctx.fillStyle = flagFg; ctx.font = `700 12px ${font}`; ctx.textAlign = "left"; ctx.textBaseline = "middle";
      let k = 0;
      F.lines.forEach((l, li) => {
        const ly = -F.h / 2 + 6 + LINE_H * (li + 0.5);
        if (!F.hidden.size) ctx.fillText(l.text, x0 + 12, ly);
        else [...l.text].forEach((ch, ci) => { if (!F.hidden.has(k + ci)) ctx.fillText(ch, x0 + 12 + l.xs[ci], ly); });
        k += l.xs.length;
      });
      ctx.restore();
    };

    // ---- build-up: wave, glowing and burning connectors, charring boxes ----
    const depthOf = graph.depth;
    const maxDepth = Math.max(1, ...depthOf.values());
    /** when a person starts moving during the build-up: once the fire has passed them (grown + their line lit) */
    const freeAt = (b: B) => (b.kind === "person" ? waveAt(depthOf.get(b.id) ?? 1) + GROW_EACH + LIT_MS : b.kind === "logo" ? build : 0);
    const kicked = new Set<B>();
    const kick = (b: B) => { if (kicked.has(b)) return; kicked.add(b); const a = (b.i * 2.399) % (2 * Math.PI); b.vx = Math.cos(a) * (1.5 + (b.i % 3) * 0.6); b.vy = Math.sin(a) * (1.5 + (b.i % 3) * 0.6); };
    /** still in place during the build-up (an obstacle for the ones already moving) */
    const held = (b: B) => (phase === "grow" || phase === "explode") && b.kind !== "emoji" && performance.now() - t0 < freeAt(b);
    const waveAt = (d: number) => (d <= 0 ? 0 : (WAVE0 + ((d - 1) / Math.max(1, maxDepth - 1)) * WAVE_MS) * tk);
    const sc = persons.length ? persons[0].r0 / (R + 3.5) : 1; // camera scale of the chart
    const ember = "#ff8a1f", ash = resolveColor("color-mix(in srgb, var(--mui-palette-text-secondary) 45%, transparent)");
    const boxFill = resolveColor("color-mix(in srgb, var(--mui-palette-text-primary) 3.5%, transparent)");
    const boxStroke = resolveColor("color-mix(in srgb, var(--mui-palette-text-primary) 9%, transparent)");
    // lit: the parent is reached, the glowing front starts; arrive: it reaches the child (who grows then); the burn
    // starts LIT_MS after lit and moves no faster than the glow
    type Edge = { pts: { x: number; y: number }[]; lit: number; arrive: number; burn: number; burnMs: number; grad: CanvasGradient };
    const edges: Edge[] = graph.edges.filter((e) => e.pts.length >= 2).map((e) => {
      const a = e.pts[0], z = e.pts[e.pts.length - 1], grad = ctx.createLinearGradient(a.x, a.y, z.x, z.y);
      const stops = gradRef.current;
      stops.forEach((c, k) => grad.addColorStop(k / (stops.length - 1), c));
      const lit = waveAt(e.depth), to = waveAt(e.toDepth ?? e.depth + 1), arrive = to > lit + 50 ? to : lit + 300;
      return { pts: e.pts, lit, arrive, burn: lit + LIT_MS, burnMs: Math.max(BURN_MS, arrive - lit), grad };
    });
    const buildBoxes = cb.current.boxes().map((r) => {
      const ds = r.ids.map((id) => depthOf.get(id)).filter((d): d is number => d !== undefined);
      return { ...r, burn: waveAt(ds.length ? Math.min(...ds) : 1) + 300 };
    });
    const polyline = (pts: { x: number; y: number }[], from: number, to: number) => {
      ctx.beginPath();
      const a = Math.max(0, from), z = Math.min(pts.length - 1, to);
      const i0 = Math.floor(a), f0 = a - i0;
      ctx.moveTo(pts[i0].x + ((pts[Math.min(i0 + 1, pts.length - 1)].x - pts[i0].x) * f0), pts[i0].y + ((pts[Math.min(i0 + 1, pts.length - 1)].y - pts[i0].y) * f0));
      for (let k = i0 + 1; k <= Math.floor(z); k++) ctx.lineTo(pts[k].x, pts[k].y);
      const iz = Math.floor(z), fz = z - iz;
      if (fz > 0 && iz + 1 < pts.length) ctx.lineTo(pts[iz].x + (pts[iz + 1].x - pts[iz].x) * fz, pts[iz].y + (pts[iz + 1].y - pts[iz].y) * fz);
      ctx.stroke();
    };
    const drawBuild = (tt: number) => {
      // boxes: normal, then the border glows like embers while the box fades away with a few sparks
      for (const r of buildBoxes) {
        const u = (tt - r.burn) / BOX_BURN_MS;
        if (u >= 1) continue;
        ctx.beginPath(); ctx.roundRect(r.x, r.y, r.w, r.h, 20 * sc);
        if (u < 0) { ctx.fillStyle = boxFill; ctx.fill(); ctx.strokeStyle = boxStroke; ctx.lineWidth = 1; ctx.stroke(); continue; }
        ctx.globalAlpha = 1 - u;
        ctx.fillStyle = boxFill; ctx.fill();
        ctx.strokeStyle = ember; ctx.lineWidth = 2 + 3 * (1 - u); ctx.stroke();
        ctx.globalAlpha = 1;
        if (Math.random() < 0.35) { const e = Math.random() * 2 * (r.w + r.h), px = e < r.w ? r.x + e : e < r.w + r.h ? r.x + r.w : e < 2 * r.w + r.h ? r.x + 2 * r.w + r.h - e : r.x, py = e < r.w ? r.y : e < r.w + r.h ? r.y + e - r.w : e < 2 * r.w + r.h ? r.y + r.h : r.y + r.h - (e - 2 * r.w - r.h); puff(px, py, 1, [ember, "#ffd54a"], 1.5, 0.02); }
      }
      ctx.lineCap = "round";
      let burning = false;
      for (const e of edges) {
        const n = e.pts.length - 1;
        if (tt < e.lit) { ctx.strokeStyle = ash; ctx.lineWidth = 1.5; polyline(e.pts, 0, n); continue; }
        const u = Math.min(1, Math.max(0, (tt - e.burn) / e.burnMs));
        if (u >= 1) continue;
        const front = u * n, glow = Math.min(1, (tt - e.lit) / (e.arrive - e.lit)) * n; // burnt up to front, glowing up to glow
        if (glow < n) { ctx.strokeStyle = ash; ctx.lineWidth = 1.5; polyline(e.pts, glow, n); }
        if (u > 0) { ctx.globalAlpha = (1 - u) * 0.6; ctx.strokeStyle = ash; ctx.lineWidth = 1.2; polyline(e.pts, 0, front); ctx.globalAlpha = 1; }
        // the unburnt, reached part glows in the flowing gradient
        ctx.strokeStyle = e.grad;
        ctx.globalAlpha = 0.25; ctx.lineWidth = 7; ctx.setLineDash([]); polyline(e.pts, front, glow);
        ctx.globalAlpha = 1; ctx.lineWidth = 2.4; ctx.setLineDash([10, 8]); ctx.lineDashOffset = -tt / 12; polyline(e.pts, front, glow);
        ctx.setLineDash([]);
        if (glow < n && glow > front) { // the travelling front: a bright spark
          const i = Math.min(n - 1, Math.floor(glow)), f = glow - i, px = e.pts[i].x + (e.pts[i + 1].x - e.pts[i].x) * f, py = e.pts[i].y + (e.pts[i + 1].y - e.pts[i].y) * f;
          ctx.fillStyle = "rgba(109,207,245,.35)"; ctx.beginPath(); ctx.arc(px, py, 5, 0, Math.PI * 2); ctx.fill();
          ctx.fillStyle = "#ffffff"; ctx.beginPath(); ctx.arc(px, py, 1.8, 0, Math.PI * 2); ctx.fill();
        }
        if (u > 0) { // ember front with sparks
          burning = true;
          const i = Math.min(n - 1, Math.floor(front)), f = front - i, px = e.pts[i].x + (e.pts[i + 1].x - e.pts[i].x) * f, py = e.pts[i].y + (e.pts[i + 1].y - e.pts[i].y) * f;
          ctx.fillStyle = "rgba(255,140,30,.35)"; ctx.beginPath(); ctx.arc(px, py, 6, 0, Math.PI * 2); ctx.fill();
          ctx.fillStyle = "#fff3c4"; ctx.beginPath(); ctx.arc(px, py, 2.2, 0, Math.PI * 2); ctx.fill();
          if (Math.random() < 0.3) puff(px, py, 1, [ember, "#ffd54a", "#fff3c4"], 2.2, 0.05);
        }
      }
      if (burning) sound?.crackle();
    };

    // ---- board meeting ----
    const rootIds = new Set(graph.boardRoots ?? []); // none: no board meeting (family tree)
    const roots = persons.filter((b) => rootIds.has(b.id));
    const BOARD_MS = 10000;
    type Swirl = { img: HTMLCanvasElement; a: number; d: number; size: number };
    /** an emoji thrown from a seat on an arc towards the board; it lands near the logo and spirals into the black hole */
    type Throw = { img: HTMLCanvasElement; x0: number; y0: number; qx: number; qy: number; x1: number; y1: number; t0: number; dur: number; rot: number; size: number };
    const THROWN = ["💖", "🎉", "🥳", "🚀", "⭐", "🎈", "🍾", "👏", "🔥", "✨", "🏆", "🎊"];
    const THROW_MEAN_MS = 80, MAX_THROWS = 60, SLOW_RATE = (2 * Math.PI) / 3 / 60, SLOW_MS = 1500;
    // the party never stops by itself: the board orbits faster and faster while SONG_BOARD plays, then eases down to
    // one turn per 3 s and keeps going; the crowd keeps throwing until OK (exit) – also behind the dialog
    let board: { t0: number; spin: number; orbit: number; start: Map<B, { x: number; y: number }>; seats: Map<B, { x: number; y: number }>; swirls: Swirl[]; throws: Throw[];
      nextThrow: number; burst: { b: B; at: number }[]; hop: Map<B, number>; shown: boolean; slowAt: number; rate: number } | null = null;
    let cheated = false; // IDDQD in this egg: no points (neither the game nor the board meeting)
    const startBoard = () => {
      camReset();
      const now = performance.now(), start = new Map<B, { x: number; y: number }>(), seats = new Map<B, { x: number; y: number }>();
      for (const b of bs) { start.set(b, { x: b.x, y: b.y }); b.drag = false; b.vx = 0; b.vy = 0; b.hover = false; }
      // everyone else lines the screen edge
      const others = persons.filter((b) => !b.gone && !roots.includes(b)), m = 26, w = W - 2 * m, h = H - 2 * m, P = 2 * (w + h);
      others.forEach((b, k) => {
        const d = (k / Math.max(1, others.length)) * P;
        seats.set(b, d < w ? { x: m + d, y: m } : d < w + h ? { x: m + w, y: m + d - w } : d < 2 * w + h ? { x: m + w - (d - w - h), y: m + h } : { x: m, y: m + h - (d - 2 * w - h) });
      });
      for (const e of emojis) e.born = Infinity; // the bouncing emojis make room for the swirl
      board = { t0: now, spin: 0, orbit: 0, start, seats, swirls: [], throws: [], nextThrow: now + 900, burst: [], hop: new Map(), shown: false, slowAt: 0, rate: 1 / 60 };
      root.dataset.board = "on";
      sound?.victory(true); sound?.applause(BOARD_MS / 1000);
      cb.current.onBoard(roots.map((b) => b.id), cheated);
    };
    const updateBoard = (now: number, f: number) => {
      const B0 = board!, tb = now - B0.t0, cx = W / 2, cy = H / 2;
      const u = ease(tb / 900), ue = easeOutBack(tb / 1300);
      // faster and faster while the song plays; when it has ended: smoothly down to one turn per 3 s
      if (!B0.slowAt) {
        const st = sound?.state();
        if (st ? st.done && (st.end ?? 0) <= 0 : tb >= BOARD_MS) B0.slowAt = now;
      }
      const fast = (1 + 7 * Math.pow(Math.min(1, tb / BOARD_MS), 2)) / 60;
      if (!B0.slowAt) B0.rate = fast;
      else { const target = fast + (SLOW_RATE - fast) * ease((now - B0.slowAt) / SLOW_MS); B0.rate += (target - B0.rate) * Math.min(1, 0.2 * f); }
      B0.orbit += B0.rate * f;
      B0.spin += (0.02 + 0.2 * Math.min(1, (B0.rate * 60 - 1) / 7)) * f;
      if (logo) { const s0 = B0.start.get(logo)!; logo.x = s0.x + (cx - s0.x) * u; logo.y = s0.y + (cy - s0.y) * u; }
      const ring = (logo ? logo.r : 40) * 2.4;
      roots.forEach((b, k) => {
        if (b.gone) return;
        const a = B0.orbit + (k / roots.length) * Math.PI * 2, s0 = B0.start.get(b)!;
        b.x = s0.x + (cx + Math.cos(a) * ring - s0.x) * u; b.y = s0.y + (cy + Math.sin(a) * ring - s0.y) * u;
      });
      for (const [b, seat] of B0.seats) {
        const s0 = B0.start.get(b)!, bob = Math.sin(now / 160 + b.i) * 3, th = B0.hop.get(b), hop = th && now - th < 280 ? Math.sin(((now - th) / 280) * Math.PI) * 9 : 0;
        // a little hop towards the centre when throwing
        const hx = hop ? ((cx - seat.x) / (Math.hypot(cx - seat.x, cy - seat.y) || 1)) * hop : 0, hy = hop ? ((cy - seat.y) / (Math.hypot(cx - seat.x, cy - seat.y) || 1)) * hop : 0;
        b.x = s0.x + (seat.x - s0.x) * ue + hx; b.y = s0.y + (seat.y - s0.y) * ue + (tb > 1300 ? bob : 0) + hy;
        b.r += (b.rMax - b.r) * 0.1;
      }
      const rim = (logo ? logo.r : 40) * 1.05;
      // the crowd throws emojis at the board: random throwers (some throw 2–3 in a quick burst), random (Poisson-like)
      // intervals, random emoji, arc, speed, spin and size; at most MAX_THROWS in the air
      if (tb > 900 && B0.seats.size) {
        const seats = [...B0.seats.keys()];
        const toss = (from: B) => {
          if (B0.throws.length >= MAX_THROWS) return;
          const a = Math.atan2(from.y - cy, from.x - cx) + (Math.random() - 0.5) * 1.1, d1 = rim * (2.2 + Math.random() * 1.2);
          const x1 = cx + Math.cos(a) * d1, y1 = cy + Math.sin(a) * d1, mx = (from.x + x1) / 2, my = (from.y + y1) / 2;
          const len = Math.hypot(x1 - from.x, y1 - from.y), lift = len * (0.12 + Math.random() * 0.45);
          B0.throws.push({ img: emojiBitmap(THROWN[Math.floor(Math.random() * THROWN.length)]), x0: from.x, y0: from.y, qx: mx, qy: my - lift, x1, y1, t0: now,
            dur: 700 + Math.random() * 800, rot: (Math.random() - 0.5) * 0.5, size: 22 + Math.random() * 10 });
          B0.hop.set(from, now);
        };
        for (let k = B0.burst.length - 1; k >= 0; k--) if (B0.burst[k].at <= now) { toss(B0.burst[k].b); B0.burst.splice(k, 1); }
        for (let guard = 0; now >= B0.nextThrow && guard < 10; guard++) {
          const from = seats[Math.floor(Math.random() * seats.length)];
          toss(from);
          if (Math.random() < 0.25) for (let j = 1; j <= 1 + Math.floor(Math.random() * 2); j++) B0.burst.push({ b: from, at: now + j * (80 + Math.random() * 60) });
          B0.nextThrow += -Math.log(1 - Math.random()) * THROW_MEAN_MS;
        }
        if (now - B0.nextThrow > 1000) B0.nextThrow = now; // after a stall: no catch-up storm
      }
      for (let k = B0.throws.length - 1; k >= 0; k--) { // landed: on into the swirl
        const th = B0.throws[k];
        if (now - th.t0 < th.dur) continue;
        B0.throws.splice(k, 1);
        if (B0.swirls.length < 220) B0.swirls.push({ img: th.img, a: Math.atan2(th.y1 - cy, th.x1 - cx), d: Math.hypot(th.x1 - cx, th.y1 - cy), size: th.size });
      }
      for (let k = B0.swirls.length - 1; k >= 0; k--) {
        const sw = B0.swirls[k];
        sw.d -= (1.6 + 220 / Math.max(30, sw.d)) * f; sw.a += (16 / Math.max(rim, sw.d)) * f;
        if (sw.d <= rim) B0.swirls.splice(k, 1);
      }
      if (!B0.shown && tb >= BOARD_MS) { B0.shown = true; cb.current.showBoard(); }
    };
    const drawThrows = (now: number) => { // in flight: in front of everybody
      for (const th of board!.throws) {
        const u = Math.min(1, (now - th.t0) / th.dur), v = 1 - u, x = v * v * th.x0 + 2 * v * u * th.qx + u * u * th.x1, y = v * v * th.y0 + 2 * v * u * th.qy + u * u * th.y1, z = th.size * (0.8 + 0.4 * Math.sin(u * Math.PI));
        ctx.save(); ctx.translate(x, y); ctx.rotate(th.rot * (now - th.t0) / 16); ctx.drawImage(th.img, -z / 2, -z / 2, z, z); ctx.restore();
      }
    };
    const drawBoardBack = (now: number) => { // ropes, accretion glow and the swirl – all behind the logo and the orbiting board
      const B0 = board!, cx = logo ? logo.x : W / 2, cy = logo ? logo.y : H / 2, rim = (logo ? logo.r : 40) * 1.05;
      const g = ctx.createConicGradient(B0.spin * 0.7, cx, cy);
      gradRef.current.concat(gradRef.current[0]).forEach((c, k, arr) => g.addColorStop(k / (arr.length - 1), c));
      ctx.globalAlpha = 0.28; ctx.strokeStyle = g; ctx.lineWidth = rim * 0.9;
      ctx.beginPath(); ctx.arc(cx, cy, rim * 1.5, 0, Math.PI * 2); ctx.stroke(); ctx.globalAlpha = 1;
      for (const sw of B0.swirls) {
        const k = Math.min(1, (sw.d - rim) / 90), z = sw.size * (0.35 + 0.65 * k);
        ctx.globalAlpha = Math.max(0, k);
        ctx.save(); ctx.translate(cx + Math.cos(sw.a) * sw.d, cy + Math.sin(sw.a) * sw.d); ctx.rotate(sw.a + Math.PI / 2); ctx.scale(1 - 0.4 * (1 - k), 1 + 0.6 * (1 - k));
        ctx.drawImage(sw.img, -z / 2, -z / 2, z, z); ctx.restore();
      }
      ctx.globalAlpha = 1;
      ctx.lineCap = "round";
      for (const b of roots) {
        if (b.gone) continue;
        const gr = ctx.createLinearGradient(b.x, b.y, cx, cy);
        gradRef.current.forEach((c, k, arr) => gr.addColorStop(k / (arr.length - 1), c));
        ctx.strokeStyle = gr; ctx.globalAlpha = 0.3; ctx.lineWidth = 7; ctx.beginPath(); ctx.moveTo(b.x, b.y); ctx.lineTo(cx, cy); ctx.stroke();
        ctx.globalAlpha = 1; ctx.lineWidth = 2.5; ctx.setLineDash([10, 8]); ctx.lineDashOffset = -now / 12; ctx.beginPath(); ctx.moveTo(b.x, b.y); ctx.lineTo(cx, cy); ctx.stroke(); ctx.setLineDash([]);
      }
    };

    // ---- drawing ----
    let green = new Set<string>(); // selected people in a connected group of ≥ 3 (hint rings)
    let winLines: { a: B; c: B }[] = [];
    const drawBody = (b: B, now: number) => {
      if (!b.bmp) return;
      let s = 1, alpha = 1;
      if (b.gone && phase === "exit") { // the burst ones come back after the others are home
        const u = (now - exitAt - EXIT_FLY_MS) / EXIT_FADEIN_MS;
        if (u <= 0) return;
        alpha = Math.min(1, u); s = 0.6 + 0.4 * easeOutBack(u);
        const r = b.r0 * s;
        ctx.globalAlpha = alpha; ctx.drawImage(b.bmp, b.hx - r, b.hy - r, r * 2, r * 2); ctx.globalAlpha = 1;
        return;
      } else if (b.gone) { const u = (now - b.gone) / BURST_MS; if (u >= 1) return; s = 1 + 0.9 * u; alpha = 1 - u; }
      else if (b.rev && now - b.rev < REVIVE_MS) { const u = (now - b.rev) / REVIVE_MS; s = 1.9 - 0.9 * ease(u); alpha = u; } // IDDQD: un-burst
      if (b.kind === "logo") {
        if (logoPulse) s *= 1 + 0.18 * Math.max(0, 1 - (now - logoPulse) / 220);
        if (wonAt) alpha = Math.max(0, 1 - (now - wonAt) / 600);
        if (alpha <= 0) return;
        const r = b.r * s, img = b.bmp as HTMLCanvasElement, full = img.width / dpr, k = (r * 2) / (full - (2 * logoPad) / dpr);
        ctx.globalAlpha = alpha;
        if (board) { // the party: the logo spins and pulses
          const z = full * k * (1 + 0.08 * Math.sin(now / 90));
          ctx.save(); ctx.translate(b.x, b.y); ctx.rotate(board.spin); ctx.drawImage(img, -z / 2, -z / 2, z, z); ctx.restore();
        } else blit(img, b, full * k);
        ctx.globalAlpha = 1;
        return;
      }
      const r = b.r * s, L = lens(b), disp = r * 2 * (L ? L.s : 1);
      ctx.globalAlpha = alpha;
      blit(pickBitmap(b, disp * cam.k), b, r * 2);
      ctx.globalAlpha = 1;
      if (b.kind === "person" && b.pop && now - b.pop < 350 && !b.gone) { // selection flash: an expanding white ring
        const u = (now - b.pop) / 350, x = L ? L.x : b.x, y = L ? L.y : b.y;
        ctx.globalAlpha = 1 - u; ctx.strokeStyle = "#fff"; ctx.lineWidth = 3; ringPath(L, x, y, disp / 2 + 4 + u * 14); ctx.stroke(); ctx.globalAlpha = 1;
      }
      if (green.has(b.id) && !b.gone) { // hint: part of a connected group of ≥ 3 selected people – pulsing green ring
        const x = L ? L.x : b.x, y = L ? L.y : b.y, rr = disp / 2 + 3, pulse = 0.55 + 0.45 * Math.sin(now / 220);
        ctx.strokeStyle = "#3ddc84";
        const lw = (coarse ? 3.5 : 2.5) / Math.sqrt(cam.k); // touch / small screens: a stronger ring
        // inside the lens the ring is bent exactly like the photo (same axis-aligned warp)
        ctx.globalAlpha = 0.3 * pulse; ctx.lineWidth = lw * 3.2; ringPath(L, x, y, rr + 2); ctx.stroke();
        ctx.globalAlpha = 0.9; ctx.lineWidth = lw; ringPath(L, x, y, rr); ctx.stroke();
        ctx.globalAlpha = 1;
      }
    };
    const drawEmoji = (e: B, now: number) => {
      if (e.born > now || !e.bmp) return;
      let alpha = 1;
      if (wonAt) { alpha = Math.max(0, 1 - (now - wonAt) / 800); if (alpha <= 0) return; }
      const img = e.bmp as HTMLCanvasElement, size = (img.width / dpr);
      ctx.globalAlpha = alpha;
      if (e.pop && now - e.pop < POP_MS) {
        const u = (now - e.pop) / POP_MS, sc = u < 0.7 ? 0.3 + (1.25 - 0.3) * (u / 0.7) : 1.25 - 0.25 * ((u - 0.7) / 0.3), rot = (u < 0.7 ? -200 + 215 * (u / 0.7) : 15 - 15 * ((u - 0.7) / 0.3)) * Math.PI / 180;
        ctx.save(); ctx.translate(e.x, e.y); ctx.rotate(rot); ctx.drawImage(img, -(size * sc) / 2, -(size * sc) / 2, size * sc, size * sc); ctx.restore();
      } else if (e.flee && now - e.flee < FLEE_MS) { // fleeing: wobbly squash and stretch
        const ph = (now - e.flee) / 45, sx = 1 + 0.18 * Math.sin(ph), sy = 1 - 0.18 * Math.sin(ph);
        ctx.save(); ctx.translate(e.x, e.y); ctx.rotate(0.25 * Math.sin(ph * 0.7)); ctx.drawImage(img, -(size * sx) / 2, -(size * sy) / 2, size * sx, size * sy); ctx.restore();
      } else blit(img, e, size);
      ctx.globalAlpha = 1;
    };
    // the body under the mouse (hit-tested as drawn, incl. the magnifier) shows its name below – a person's name, an
    // emoji's fun name, "TeamGuess – <tenant>" for the logo; one at a time. The app's creator also gets a small crown
    // (a hint to tap them) until their flag has appeared once in this egg.
    const hoverLabels = new Map<string, { c: HTMLCanvasElement; w: number; h: number }>();
    const hoverLabel = (name: string) => {
      let l = hoverLabels.get(name);
      if (!l) {
        const sc2 = dpr * 2, fs = 12;
        ctx.font = `700 ${fs}px ${font}`;
        const w = ctx.measureText(name).width + 12, h = 18, c = document.createElement("canvas");
        c.width = Math.ceil(w * sc2); c.height = Math.ceil(h * sc2);
        const g = c.getContext("2d")!;
        g.scale(sc2, sc2); g.globalAlpha = 0.9; g.fillStyle = col.paper; g.beginPath(); g.roundRect(0, 0, w, h, 4); g.fill(); g.globalAlpha = 1;
        g.fillStyle = col.text; g.font = `700 ${fs}px ${font}`; g.textAlign = "center"; g.textBaseline = "middle"; g.fillText(name, w / 2, h / 2 + 0.5);
        l = { c, w, h };
        hoverLabels.set(name, l);
      }
      return l;
    };
    const labelText = (b: B) => (b.kind === "person" ? b.name : b.kind === "emoji" ? emojiName(b.name, cb.current.locale) : cb.current.logoText);
    const drawHoverLabel = (b: B, now: number) => {
      if (b.la < 0.02 || b.gone || (b.kind === "person" && b.big) || (b.kind === "emoji" && b.born > now)) return;
      const L = lens(b), rr = b.r * (L ? L.s : 1), x = L ? L.x : b.x, y0 = L ? L.y : b.y;
      if (b.creator && !flagUsed) { // the hint crown, tilted, bobbing a little
        const z = Math.max(16, rr * 0.8), bob = Math.sin(now / 260) * 2;
        ctx.globalAlpha = b.la * (0.85 + 0.15 * Math.sin(now / 120));
        ctx.save(); ctx.translate(x + rr * 0.25, y0 - rr - z * 0.3 + bob); ctx.rotate(0.3); ctx.drawImage(crown, -z / 2, -z / 2, z, z); ctx.restore();
        ctx.globalAlpha = 1;
      }
      const text = labelText(b);
      if (!text) return;
      const l = hoverLabel(text), k = L ? Math.min(1.5, 0.8 + 0.35 * L.s) : 1;
      const y = (L ? L.y + b.r * L.s * L.st : b.y + b.r) + 4;
      ctx.globalAlpha = b.la; ctx.drawImage(l.c, x - (l.w * k) / 2, y, l.w * k, l.h * k); ctx.globalAlpha = 1;
    };
    const drawLabel = (b: B, now: number) => {
      const L = b.lab;
      if (b.big && phase === "play" && !b.gone) {
        const z = lens(b); // below the drawn (maybe magnified) body
        L.x = z ? z.x : b.x; L.y = z ? z.y + b.r * z.s * z.st + 6 : b.y + b.r + 6; L.shown = true; L.falling = false;
      }
      if (!L.shown || phase === "exit") return;
      const op = L.falling ? Math.max(0, 1 - (now - L.t - 2500) / 600) : 1;
      if (op <= 0) { L.shown = false; L.falling = false; return; }
      ctx.font = `700 13px ${font}`;
      let w = nameW.get(b.name);
      if (w === undefined) { w = ctx.measureText(b.name).width; nameW.set(b.name, w); }
      ctx.globalAlpha = op;
      ctx.fillStyle = col.paper;
      ctx.beginPath(); ctx.roundRect(L.x - w / 2 - 6, L.y, w + 12, 20, 4); ctx.fill();
      ctx.fillStyle = col.text; ctx.textAlign = "center"; ctx.textBaseline = "middle";
      ctx.fillText(b.name, L.x, L.y + 10.5);
      ctx.globalAlpha = 1;
    };
    const draw = (now: number) => {
      ctx.setTransform(cdpr, 0, 0, cdpr, 0, 0);
      ctx.imageSmoothingEnabled = true; ctx.imageSmoothingQuality = "high";
      ctx.clearRect(0, 0, W, H);
      ctx.setTransform(cdpr * cam.k, 0, 0, cdpr * cam.k, cdpr * cam.x, cdpr * cam.y);
      drawLensBackground();
      if (winLines.length && linesAt) {
        ctx.globalAlpha = Math.min(1, (now - linesAt) / 500);
        ctx.strokeStyle = col.line; ctx.lineWidth = 1.8; ctx.lineCap = "round";
        ctx.beginPath();
        for (const { a, c } of winLines) {
          const sy = a.y + a.r + 22, ey = c.y - c.r - 2, dy = Math.max(20, ey - sy) * 0.5;
          ctx.moveTo(a.x, sy); ctx.bezierCurveTo(a.x, sy + dy, c.x, ey - dy, c.x, ey);
        }
        ctx.stroke(); ctx.globalAlpha = 1;
      }
      if (phase === "grow" || phase === "explode") drawBuild(now - t0);
      drawFlag(now); // behind the people: the creator stays in front of his rope
      if (board) drawBoardBack(now);
      for (const b of persons) if (!(b.rocket && b.rocket.stage === "away")) drawBody(b, now);
      drawSpecials(now);
      if (logo) drawBody(logo, now);
      if (board) drawThrows(now);
      for (const e of emojis) drawEmoji(e, now);
      for (const b of persons) if (b.lab.shown || b.big) drawLabel(b, now);
      if (phase === "play" && !wonAt && !board) for (const b of all) drawHoverLabel(b, now);
      for (const p of parts) {
        ctx.globalAlpha = Math.max(0, 1 - p.life / p.max);
        ctx.fillStyle = p.c;
        ctx.save(); ctx.translate(p.x, p.y); ctx.rotate(p.rot); ctx.fillRect(-p.w / 2, -p.h / 2, p.w, p.h); ctx.restore();
      }
      ctx.globalAlpha = 1;
    };
    const stepParticles = (f: number) => {
      for (let k = parts.length - 1; k >= 0; k--) {
        const p = parts[k];
        p.vx *= Math.pow(0.97, f); p.vy = p.vy * Math.pow(0.97, f) + p.g * f; p.x += p.vx * f; p.y += p.vy * f; p.rot += p.vr * f; p.life += f;
        if (p.life > p.max || p.y > H + 20) parts.splice(k, 1);
      }
    };

    // ---- physics ----
    const live: B[] = [];
    const grid = new Map<number, number[]>();
    const bosses: B[] = [];
    const physics = (now: number, f: number) => {
      bosses.length = 0;
      for (const b of persons) if (b.boss && now - b.boss < BOSS_MS && !b.gone) bosses.push(b);
      const tempo = sound?.speed() ?? 1; // calm part of the song: half speed (follows the music as heard)
      const vs = Math.min(1, Math.max(0.45, Math.min(W, H) / 800)); // small screens: proportionally slower
      for (const b of all) {
        if (b.born > now || b.drag || b.gone || held(b) || b.rocket) continue;
        if (b.boss && now - b.boss < BOSS_MS) { if (b.y > H * 0.18) b.vy -= 0.12 * f; } // the boss rises to the top area
        for (const o of bosses) { // everyone else makes way respectfully
          if (o === b) continue;
          const dx = b.x - o.x, dy = b.y - o.y, d = Math.hypot(dx, dy);
          if (d > 0.1 && d < BOSS_R) { const a = 0.35 * (1 - d / BOSS_R) * f; b.vx += (dx / d) * a; b.vy += (dy / d) * a; }
        }
        if (b.kind === "emoji" && now - b.born < 1600) b.vy += 0.35 * f; // tumbling in
        let sp = Math.hypot(b.vx, b.vy);
        if (sp < 0.05) { const a = Math.random() * 2 * Math.PI; b.vx = Math.cos(a) * 0.1; b.vy = Math.sin(a) * 0.1; sp = 0.1; }
        // relax towards the cruise speed: slow ones speed up gently, fast ones lose speed (inertia); fleeing emojis run
        // at 5× and ease back over the last second
        const fl = b.flee && now - b.flee < FLEE_MS ? Math.min(1, (FLEE_MS - (now - b.flee)) / 1000) : 0;
        // slow field around the mouse/pen or a finger resting on empty space
        let field = b.slow ? 0.05 : 1;
        const fp = mouse.on ? mouse : touch.on ? touch : null;
        if (fp && !b.slow) { const u = Math.hypot(b.x - fp.x, b.y - fp.y) / fieldR(); if (u < 1) field = 0.05 + 0.95 * u * u; }
        if (fl) field = 1;
        const cruise = CRUISE * vs * tempo * (1 + (FLEE_X - 1) * fl) * field;
        // in the field: strong damping (≈0.2 s down under the cursor); outside it speeds up smoothly again
        const k = sp < cruise ? 1 + (fl ? 0.15 : 0.03) * f : Math.max(cruise / sp, Math.pow(DAMP + (0.78 - DAMP) * (1 - field) / 0.95, f));
        b.vx *= k; b.vy *= k; sp *= k;
        const cap = Math.max((now - b.bumped < BUMP_MS ? BUMP_V : MAX_V) * vs * tempo, cruise * 1.2);
        if (sp > cap) { b.vx *= cap / sp; b.vy *= cap / sp; }
        b.x += b.vx * f; b.y += b.vy * f;
        if (b.x < b.r) { b.x = b.r; b.vx = Math.abs(b.vx) * BOUNCE; }
        if (b.x > W - b.r) { b.x = W - b.r; b.vx = -Math.abs(b.vx) * BOUNCE; }
        if (b.y > H - b.r) { b.y = H - b.r; b.vy = -Math.abs(b.vy) * BOUNCE; }
        if (b.y < b.r && !(b.kind === "emoji" && now - b.born < 1600)) { b.y = b.r; b.vy = Math.abs(b.vy) * BOUNCE; }
      }
      // collisions: spatial grid with cells of the largest diameter
      live.length = 0;
      let maxR = 1;
      for (const b of all) if (b.born <= now && !b.gone && !b.rocket) { live.push(b); if (b.r > maxR) maxR = b.r; }
      const cell = maxR * 2;
      grid.clear();
      const key = (cx: number, cy: number) => cx * 100003 + cy;
      live.forEach((b, i) => { const k = key(Math.floor(b.x / cell), Math.floor(b.y / cell)); const l = grid.get(k); if (l) l.push(i); else grid.set(k, [i]); });
      live.forEach((a, i) => {
        const cx = Math.floor(a.x / cell), cy = Math.floor(a.y / cell);
        for (let ox = -1; ox <= 1; ox++) for (let oy = -1; oy <= 1; oy++) for (const j of grid.get(key(cx + ox, cy + oy)) ?? []) {
          if (j <= i) continue;
          const b = live[j];
          const dx = b.x - a.x, dy = b.y - a.y, d = Math.hypot(dx, dy), min = a.r + b.r;
          if (d >= min || d === 0) continue;
          const nx = dx / d, ny = dy / d;
          if (a.kind === "logo" || b.kind === "logo") { // pinball bumper: the other one bounces off with doubled speed
            const L = a.kind === "logo" ? a : b, O = L === a ? b : a, sx = L === a ? nx : -nx, sy = L === a ? ny : -ny; // s: logo → other
            if (O.drag) continue;
            O.x = L.x + sx * min; O.y = L.y + sy * min;
            const vn = (O.vx - L.vx) * sx + (O.vy - L.vy) * sy;
            if (vn < 0) {
              O.vx += (-vn * 2 - vn) * sx; O.vy += (-vn * 2 - vn) * sy; // relative normal speed -vn → +2·|vn|
              O.bumped = now; logoPulse = now;
              sound?.bumper(Math.min(1, -vn / 6));
            }
            continue;
          }
          const ia = a.drag || held(a) ? 0 : 1 / (a.r * a.r), ib = b.drag || held(b) ? 0 : 1 / (b.r * b.r);
          if (ia + ib === 0) continue;
          const over = min - d;
          a.x -= nx * over * ia / (ia + ib); a.y -= ny * over * ia / (ia + ib);
          b.x += nx * over * ib / (ia + ib); b.y += ny * over * ib / (ia + ib);
          const vn = (b.vx - a.vx) * nx + (b.vy - a.vy) * ny;
          if (vn >= 0) continue;
          if (vn < -2.5) sound?.boing(-vn / 8, (a.r + b.r) / 2);
          const jn = -(1 + BOUNCE) * vn / (ia + ib);
          a.vx -= jn * ia * nx; a.vy -= jn * ia * ny;
          b.vx += jn * ib * nx; b.vy += jn * ib * ny;
        }
      });
    };

    // ---- debug statistics (?eggdebug=1) ----
    const frames: number[] = [];
    let renderMs = 0, physicsMs = 0, statsAt = t0, qualityAt = t0;
    const report = (now: number) => {
      if (!debug || now - statsAt < 500) return;
      statsAt = now;
      const s = [...frames].sort((a, b) => a - b), q = (p: number) => s.length ? s[Math.min(s.length - 1, Math.floor(p * s.length))] : 0;
      const mean = frames.reduce((a, b) => a + b, 0) / Math.max(1, frames.length);
      cb.current.setStats({ fps: 1000 / Math.max(1, mean), p50: q(0.5), p95: q(0.95), render: renderMs, physics: physicsMs, bodies: live.length || all.length, dpr: cdpr });
    };

    // ---- main loop ----
    const pendingBursts: { i: number; at: number }[] = [];
    const tick = (now: number) => {
      const dt = now - last;
      frames.push(dt); if (frames.length > 120) frames.shift();
      // adaptive quality: slow frames for a while → lower canvas resolution (down to 1), never back up during the egg
      if (cdpr > 1 && frames.length >= 60 && now - qualityAt > 1500) {
        let sum = 0; for (let k2 = frames.length - 60; k2 < frames.length; k2++) sum += frames[k2];
        if (sum / 60 > 21) { cdpr = Math.max(1, Math.round((cdpr - 0.25) * 100) / 100); qualityAt = now; resize(); }
      }
      const f = Math.min(1.5, dt / 16.7); // a slow frame is not fully caught up (no jumps)
      if (cam.anim) {
        const A = cam.anim, u = ease((now - A.t0) / A.dur);
        cam.k = A.from.k + (A.to.k - A.from.k) * u; cam.x = A.from.x + (A.to.x - A.from.x) * u; cam.y = A.from.y + (A.to.y - A.from.y) * u;
        if (u >= 1) cam.anim = null;
      }
      last = now;
      const tt = now - t0;
      const p0 = performance.now();
      if (phase === "grow" || phase === "explode") {
        // the wave: logo first, then everyone by depth below it
        for (const b of bs) { const at = b.kind === "logo" ? 0 : waveAt(depthOf.get(b.id) ?? 1); b.r = b.r0 + (b.rMax - b.r0) * ease((tt - at) / GROW_EACH); }
        if (phase === "grow" && tt >= NAMES_AT * tk) setPhase("explode"); // the chart fades the names
        for (const b of persons) if (tt >= freeAt(b)) kick(b); // the fire has passed: off they go
        physics(now, f);
      }
      if ((phase === "grow" || phase === "explode") && tt >= build) {
        setPhase("play");
        emojis.forEach((e, i) => { e.born = now + i * 70; e.x = EMOJI_R + ((i * 7919) % 97) / 97 * (W - 2 * EMOJI_R); e.y = -EMOJI_R; e.vx = (((i * 31) % 11) - 5) * 0.6; e.vy = 2 + (i % 4); });
        bs.forEach((b) => kick(b));
        rain(W * 0.15, 10, 70, Math.PI * 0.3); rain(W * 0.85, 10, 70, Math.PI * 0.7);
      } else if (phase === "play" && board) {
        updateBoard(now, f);
      } else if (phase === "play" && wonAt) {
        while (pendingBursts.length && pendingBursts[0].at <= now) burst(pendingBursts.shift()!.i, true);
        const u = ease((now - wonAt) / WIN_MS);
        for (const b of persons) if (!b.gone) { b.x = b.ex + (b.wx - b.ex) * u; b.y = b.ey + (b.wy - b.ey) * u; b.r = b.er + (b.wr - b.er) * u; }
        if (u >= 1 && !linesAt) linesAt = now;
      } else if (phase === "play") {
        // sub-steps while something is very fast (fleeing emojis, bumper hits): nothing tunnels through the others
        let vmax = 0;
        for (const b of all) { const v = Math.abs(b.vx) + Math.abs(b.vy); if (v > vmax) vmax = v; }
        const sub = vmax * f > 12 ? Math.min(4, Math.ceil((vmax * f) / 12)) : 1;
        for (let k2 = 0; k2 < sub; k2++) physics(now, f / sub);
        const k = 1 - Math.pow(0.8, f); // hover / tapped persons grow to the logo's size, smoothly
        // selected people get an extra boost above the hover size, so selecting under the mouse/lens shows at once
        for (const b of persons) b.r += ((b.big ? bigR * 1.25 : b.hover ? bigR : b.rMax) - b.r) * k;
        const kl = 1 - Math.pow(0.78, f); // the hover name fades in/out
        if (touch.on) { // the body under a resting finger gets its name after a short hold
          const h = hit(touch.x, touch.y, undefined, TOUCH_HIT / cam.k);
          if (h !== touch.under) { touch.under = h; touch.since = now; }
        }
        const named = mouse.on ? slowed : touch.on && touch.under && now - touch.since >= 300 ? touch.under : null;
        for (const b of all) b.la += ((b === named && !(b.kind === "person" && b.big) ? 1 : 0) - b.la) * kl;
        for (const b of persons) { // names of persons made small again drop to the floor
          const L = b.lab;
          if (!L.falling) continue;
          L.vy += 0.5 * f; L.y += L.vy * f;
          if (L.y > H - 24) { L.y = H - 24; L.vy = Math.abs(L.vy) > 2 ? -L.vy * 0.35 : 0; }
        }
      } else if (phase === "exit") {
        const te = now - exitAt;
        for (const b of bs) {
          if (b.gone) continue;
          const d = ((b.i * 7) % 23) / 22 * EXIT_STAGGER_MS, u = easeOutBack((te - d) / (EXIT_FLY_MS - EXIT_STAGGER_MS));
          b.x = b.ex + (b.hx - b.ex) * u; b.y = b.ey + (b.hy - b.ey) * u; b.r = b.er + (b.r0 - b.er) * Math.min(1, Math.max(0, (te - d) / (EXIT_FLY_MS - EXIT_STAGGER_MS)));
        }
        for (const e of emojis) { e.vy -= 0.08 * f; e.y += e.vy * f; e.x += e.vx * f; } // the emojis float away upwards
        if (te >= EXIT_FLY_MS + EXIT_FADEIN_MS) { finish(); return; }
      }
      stepParticles(f);
      if (phase === "play" && !wonAt && !board) while (cheatQueue.length && now >= cheatNext) { // IDDQD: the next missing person
        const b = cheatQueue.shift()!;
        if (b.big && !b.gone) continue;
        if (b.gone) revive(b);
        b.pop = now; select(b);
        cheatNext = now + CHEAT_MS;
        break;
      }
      if (phase === "play" && !wonAt) updateSpecials(now, f);
      if (phase === "play") updateFlag(now, f);
      const p1 = performance.now();
      draw(now);
      const p2 = performance.now();
      physicsMs = physicsMs * 0.9 + (p1 - p0) * 0.1; renderMs = renderMs * 0.9 + (p2 - p1) * 0.1;
      report(now);
      raf = requestAnimationFrame(tick);
    };
    raf = requestAnimationFrame(tick);

    let finished = false;
    const finish = () => { if (finished) return; finished = true; cancelAnimationFrame(raf); draw(performance.now()); cb.current.onDone(); };
    const exit = () => {
      if (phase === "exit") { finish(); return; } // second Escape: straight to the end
      setPhase("exit"); exitAt = performance.now();
      camReset(); touch.on = false;
      if (board) { board = null; root.dataset.board = ""; }
      sound?.stop(EXIT_FLY_MS / 1000);
      cb.current.hideWin();
      winLines = []; pendingBursts.length = 0;
      for (const b of all) { b.drag = false; b.ex = b.x; b.ey = b.y; b.er = b.r; b.vx = 0; }
      for (const e of emojis) e.vy = Math.min(e.vy, -2);
    };
    // browser back ends the egg too: an extra history entry for the same URL (with the router's state) to go back from
    if (!pushedRef.current) { pushedRef.current = true; window.history.pushState(window.history.state, "", window.location.href); }
    const onPop = () => { pushedRef.current = false; if (phase !== "exit") exit(); }; // (our own history.back() after a leave too)
    window.addEventListener("popstate", onPop);
    const leave = () => { exit(); if (pushedRef.current) { pushedRef.current = false; window.history.back(); } };
    exitRef.current = leave;
    /** IDDQD needs a burst person: they pop back in (reverse burst, sparkles) at a random free spot */
    const revive = (b: B) => {
      const now = performance.now();
      let best = { x: W / 2, y: H / 2 }, bestD = -Infinity;
      for (let k = 0; k < 24; k++) {
        const x = b.rMax + Math.random() * Math.max(1, W - 2 * b.rMax), y = b.rMax + 60 + Math.random() * Math.max(1, H - 2 * b.rMax - 60);
        let d = Infinity;
        for (const o of all) if (o !== b && !o.gone && o.born <= now) d = Math.min(d, Math.hypot(o.x - x, o.y - y) - o.r);
        if (d > bestD) { bestD = d; best = { x, y }; }
      }
      b.gone = 0; b.rev = now; b.x = best.x; b.y = best.y; b.vx = 0; b.vy = 0; b.drag = false; b.rocket = null; b.r = b.rMax;
      puff(b.x, b.y, 16, ["#fff3c4", "#ffd54a", "#6dcff5", "#50eb6a"], 2.6, 0.02);
      sound?.pling();
      counts();
    };
    let typed = "";
    let cheatQueue: B[] = [], cheatNext = 0;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") { leave(); return; }
      const el = e.target as HTMLElement | null;
      if (el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName))) return;
      if (e.key.length !== 1) return;
      typed = (typed + e.key.toUpperCase()).slice(-5);
      if (typed === "IDDQD" && phase === "play" && !wonAt && !board) {
        // cheat (no points afterwards): nothing selected → the whole board at once (org chart; a tap on the logo then
        // starts the party); else the selection is completed to a winning one with as few people as possible
        // (graph.complete; family tree without selection: a small complete family), one after another (≤ 3/s)
        typed = "";
        const sel = new Set(persons.filter((b) => b.big && !b.gone).map((b) => b.id));
        if (!sel.size && roots.length) {
          for (const b of roots) { if (b.gone) revive(b); if (!b.big) { b.big = true; b.pop = performance.now(); } }
          counts();
        } else {
          const add = graph.complete(sel); // may need burst people: they are revived in turn
          if (!add) return; // nothing to win here (no cheat either)
          const byBody = new Map(persons.map((b) => [b.id, b]));
          cheatQueue = add.map((id) => byBody.get(id)!).filter(Boolean);
          cheatNext = performance.now() + CHEAT_MS;
        }
        cheated = true;
        sound?.powerup();
        cb.current.cheat();
      }
    };
    window.addEventListener("keydown", onKey);

    // ---- the hidden game ----
    const counts = () => {
      root.dataset.gone = String(persons.filter((b) => b.gone).length);
      root.dataset.big = String(persons.filter((b) => b.big && !b.gone).length);
      updateGreen();
    };
    /** Hint: selected people connected in the chart (graph.groups: org chart – via selected managers/reports or as
     *  siblings; family tree – parent/child, partners, siblings); every such group of ≥ 3 gets green rings. A small
     *  "ding" when a new group reaches 3. */
    function allRootsSelected() { return roots.length >= 2 && roots.every((b) => b.big && !b.gone); }
    function updateGreen() {
      const sel = persons.filter((b) => b.big && !b.gone).map((b) => b.id);
      const comp = graph.groups(sel), find = (x: string) => comp.get(x) ?? x;
      const size = new Map<string, number>();
      for (const id of sel) size.set(find(id), (size.get(find(id)) ?? 0) + 1);
      const next = new Set(sel.filter((id) => (size.get(find(id)) ?? 0) >= 3));
      if (allRootsSelected()) for (const b of roots) next.add(b.id); // the board is complete: a tap on the logo starts the party
      const fresh = [...next].some((id) => !green.has(id) && ![...next].some((o) => green.has(o) && find(o) === find(id)));
      green = next;
      root.dataset.green = String(green.size);
      if (fresh) sound?.ding();
    }
    counts();
    function burst(i: number, quiet = false) {
      const b = bs[i];
      if (!b || b.gone || b.kind !== "person") return;
      b.gone = performance.now(); b.big = false; b.hover = false; b.drag = false; b.lab.shown = false; b.lab.falling = false;
      sound?.pop(quiet);
      if (!quiet) puff(b.x, b.y, 10, CONFETTI, 3.5, 0.08);
      counts();
      if (!wonAt) check();
    }
    // ---- up-swipe specials ----
    const fallingCrowns: { x: number; y: number; vy: number; rot: number }[] = [];
    const launch = (b: B) => {
      b.rocket = { t0: performance.now(), stage: "up", x0: b.x, land: H * (0.35 + Math.random() * 0.4) };
      b.vx = 0; b.vy = -2; b.lab.shown = false;
      sound?.rocket();
    };
    const promote = (b: B) => { b.boss = performance.now(); sound?.promote(); };
    const updateSpecials = (now: number, f: number) => {
      for (const b of persons) {
        const R0 = b.rocket;
        if (R0) {
          if (R0.stage === "up") { // ignited: flames and smoke, accelerating upwards out of the screen
            b.vy -= 0.55 * f; b.y += b.vy * f;
            puff(b.x + (Math.random() - 0.5) * b.r * 0.6, b.y + b.r, 1, ["#ff8a1f", "#ffd54a", "#fff3c4"], 1.5, 0.1);
            puff(b.x + (Math.random() - 0.5) * b.r * 0.6, b.y + b.r * 1.4, 1, ["#9e9e9e", "#bdbdbd"], 1, -0.03);
            if (b.y < -b.r * 3) R0.stage = "away";
          } else if (R0.stage === "away") {
            if (now - R0.t0 > ROCKET_AWAY_MS) { R0.stage = "chute"; b.y = -b.r * 3; b.x = Math.min(W - 60, Math.max(60, R0.x0)); }
          } else { // back on a parachute: gentle descent with sway, "plop" on landing
            b.y += 1.3 * f; b.x = Math.min(W - b.r, Math.max(b.r, R0.x0 + Math.sin((now - R0.t0) / 450) * 22));
            if (b.y >= R0.land) { b.rocket = null; b.vx = 0; b.vy = 0.5; sound?.plop(); }
          }
        }
        if (b.boss && now - b.boss >= BOSS_MS) { // the crown falls off
          b.boss = 0;
          fallingCrowns.push({ x: b.x, y: b.y - b.r - 10, vy: -2, rot: 0 });
          sound?.wahwah();
        }
      }
      for (let k = fallingCrowns.length - 1; k >= 0; k--) { const c = fallingCrowns[k]; c.vy += 0.4 * f; c.y += c.vy * f; c.rot += 0.08 * f; if (c.y > H + 40) fallingCrowns.splice(k, 1); }
    };
    const crown = emojiBitmap("👑"), chute = emojiBitmap("🪂");
    const drawSpecials = (now: number) => {
      for (const b of persons) {
        if (b.gone) continue;
        if (b.rocket?.stage === "chute") { const z = b.r * 2.6; ctx.drawImage(chute, b.x - z / 2, b.y - b.r - z * 0.95, z, z); }
        if (b.boss && now - b.boss < BOSS_MS) { const z = Math.max(26, b.r * 1.5); ctx.drawImage(crown, b.x - z / 2, b.y - b.r - z * 0.75, z, z); }
      }
      for (const c of fallingCrowns) { ctx.save(); ctx.translate(c.x, c.y); ctx.rotate(c.rot); ctx.drawImage(crown, -16, -16, 32, 32); ctx.restore(); }
    };

    /** Emojis refuse to burst: a long "pfffft" and they run away. */
    const flee = (e: B, fromX: number, fromY: number) => {
      const now = performance.now();
      if (e.flee && now - e.flee < 300) return; // touch long-press also fires contextmenu
      e.flee = now; e.drag = false;
      let dx = e.x - fromX, dy = e.y - fromY;
      const d = Math.hypot(dx, dy);
      if (d < 1) { const a = Math.random() * Math.PI * 2; dx = Math.cos(a); dy = Math.sin(a); } else { dx /= d; dy /= d; }
      e.vx = dx * CRUISE * FLEE_X; e.vy = dy * CRUISE * FLEE_X;
      sound?.pfft();
    };
    const check = () => {
      const sel = new Set(persons.filter((b) => b.big && !b.gone).map((b) => b.id));
      if (graph.isWin(sel)) won(sel);
    };
    const won = (sel: Set<string>) => {
      camReset();
      const now = performance.now();
      wonAt = now;
      root.dataset.won = "true";
      // everyone else bursts (staggered); emojis and the logo fade away (see draw)
      const others = persons.filter((b) => !b.gone && !sel.has(b.id)).map((b) => b.i);
      others.forEach((i, k) => pendingBursts.push({ i, at: now + 120 + (k * 900) / Math.max(1, others.length) }));
      // the winners' little org chart, centred below the banner
      const top = 150;
      const C = graph.winChart(sel, W / Math.max(200, H - top));
      const bw = C.box.x1 - C.box.x0, bh = C.box.y1 - C.box.y0;
      const k = Math.min(1.1, (W - 40) / bw, (H - top - 20) / bh);
      const ox = (W - bw * k) / 2 - C.box.x0 * k, oy = top + (H - top - bh * k) / 2 - C.box.y0 * k;
      for (const b of persons) {
        const p = C.at.get(b.id);
        if (!p) continue;
        b.ex = b.x; b.ey = b.y; b.er = b.r; b.wx = ox + p.x * k; b.wy = oy + p.y * k; b.wr = C.r * k; b.drag = false; b.vx = 0; b.vy = 0;
      }
      const byBody = new Map(persons.map((b) => [b.id, b]));
      winLines = C.lines.map(([a, c]) => ({ a: byBody.get(a)!, c: byBody.get(c)! })).filter((x) => x.a && x.c);
      sound?.victory(); // the song stops at once: fanfare, victory song once, then silence
      rain(W * 0.5, H * 0.2, 160, -Math.PI / 2);
      cb.current.onWin([...sel], cheated);
    };

    // ---- pointer: hit-testing against the bodies (emojis on top, then the logo, then persons) ----
    /** x, y: world; tol: minimum hit radius (touch), then the nearest body (to its edge) wins */
    const hit = (x: number, y: number, kinds: Kind[] = ["emoji", "logo", "person"], tol = 0): B | null => {
      const now = performance.now();
      for (const kind of kinds) {
        const list = kind === "emoji" ? emojis : kind === "logo" ? (logo ? [logo] : []) : persons;
        let best: B | null = null, bestQ = Infinity;
        for (let k = list.length - 1; k >= 0; k--) {
          const b = list[k];
          if (b.gone || b.born > now || b.rocket) continue;
          const z = lens(b), bx = z ? z.x : b.x, by = z ? z.y : b.y, br = z ? b.r * z.s : b.r; // what is drawn
          const d2 = (bx - x) ** 2 + (by - y) ** 2;
          // inside a body: the most central one; only touch tolerance around: the nearest edge
          const q = d2 <= br * br || !tol ? d2 / (br * br) - 1 : (Math.sqrt(d2) - br) / tol;
          if (d2 <= Math.max(br + 2, tol) ** 2 && q < bestQ) { best = b; bestQ = q; } // overlapping: the most central hit
        }
        if (best) return best;
      }
      return null;
    };
    // every pointer (mouse, pen, each finger) drags its own body: multi-touch works
    interface Ptr { b: B; lx: number; ly: number; lt: number; sx: number; sy: number; st: number; lp: number; vx: number; vy: number }
    const ptrs = new Map<number, Ptr>();
    /** the last tap (double tap within DOUBLE_MS on the same body = burst / flee; the first tap's effect is undone) */
    let lastTap: { b: B; t: number; big: boolean; name: string } | null = null;
    // gestures – swipes behave like the clicks: right = tap (select / swap), left = right-click (burst / flee)
    const select = (b: B) => {
      if (b.big) return;
      b.big = true; b.lab.falling = false;
      sound?.bling(); counts(); check();
    };
    const swapEmoji = (b: B) => {
      let next = b.name;
      while (next === b.name) next = POOL[Math.floor(Math.random() * POOL.length)];
      b.name = next; b.bmp = emojiBitmap(next); b.pop = performance.now();
      sound?.pling();
    };
    const tapBody = (b: B, x: number, y: number) => {
      const now = performance.now();
      if (lastTap && lastTap.b === b && now - lastTap.t < DOUBLE_MS && b.kind !== "logo") {
        const first = lastTap;
        lastTap = null;
        if (b.kind === "emoji") { b.name = first.name; b.bmp = emojiBitmap(first.name); b.pop = 0; flee(b, x, y); return; }
        b.big = first.big; b.lab.falling = false; b.noHover = false; // undo the first tap's size toggle, then burst
        burst(b.i);
        counts();
        return;
      }
      lastTap = { b, t: now, big: b.big, name: b.name };
      if (b.kind === "logo") { if (allRootsSelected() && !board) startBoard(); else leave(); }
      else if (b.kind === "emoji") swapEmoji(b);
      else {
        if (b.creator && !flagUsed) startFlag(b); // the first tap on the creator in this egg
        b.big = !b.big;
        // shrink right away even though the mouse is still over the person (hover would keep them large)
        if (!b.big) { b.hover = false; b.noHover = true; }
        if (b.big) { sound?.bling(); b.pop = now; } else { sound?.slurp(); b.lab.falling = true; b.lab.vy = 0; b.lab.t = now; }
        counts();
        check();
      }
    };
    // pointers on empty background (screen coordinates): one finger / the mouse pans when zoomed in, two fingers pinch,
    // a double tap zooms (×2 there / back to 1×), a resting finger slows things down; a fast left swipe: wah-wah
    type Empty = { sx: number; sy: number; lx: number; ly: number; lt: number; st: number; vx: number; pan: boolean; pinched: boolean };
    const empty = new Map<number, Empty>();
    const pinch = { on: false, d0: 1, k0: 1, wx: 0, wy: 0 };
    let lastEmptyTap: { t: number; x: number; y: number } | null = null;
    const pinchInfo = () => {
      const [a, b] = [...empty.values()];
      return { d: Math.max(1, Math.hypot(a.lx - b.lx, a.ly - b.ly)), cx: (a.lx + b.lx) / 2, cy: (a.ly + b.ly) / 2 };
    };
    const down = (ev: PointerEvent) => {
      if (phase !== "play" || wonAt || board || ev.button === 2) return;
      const w = toWorld(ev.clientX, ev.clientY);
      if (flagHit(w.x, w.y)) { flag!.ending = true; return; } // a tap on the flag ends it early
      const b = empty.size ? null : hit(w.x, w.y, undefined, ev.pointerType === "touch" ? TOUCH_HIT / cam.k : 0);
      if (!b) {
        const now = performance.now();
        try { canvas.setPointerCapture(ev.pointerId); } catch { /* synthetic pointer */ }
        empty.set(ev.pointerId, { sx: ev.clientX, sy: ev.clientY, lx: ev.clientX, ly: ev.clientY, lt: now, st: now, vx: 0, pan: false, pinched: false });
        if (empty.size === 2) { // pinch: the world point under the fingers' centre stays under it
          const P = pinchInfo();
          for (const e of empty.values()) e.pinched = true;
          pinch.on = true; pinch.d0 = P.d; pinch.k0 = cam.k; pinch.wx = (P.cx - cam.x) / cam.k; pinch.wy = (P.cy - cam.y) / cam.k;
          cam.anim = null; touch.on = false;
        } else if (empty.size === 1 && ev.pointerType === "touch") { touch.on = true; touch.id = ev.pointerId; touch.x = w.x; touch.y = w.y; touch.under = null; }
        return;
      }
      if (b.drag) return; // held by another finger
      if (ev.pointerType === "mouse" || ev.pointerType === "pen") mouse.on = false; // no lens on what is being dragged
      ev.preventDefault();
      try { canvas.setPointerCapture(ev.pointerId); } catch { /* synthetic pointer */ }
      const now = performance.now();
      const p: Ptr = { b, lx: w.x, ly: w.y, lt: now, sx: w.x, sy: w.y, st: now, lp: 0, vx: 0, vy: 0 };
      ptrs.set(ev.pointerId, p);
      b.drag = true; b.vx = 0; b.vy = 0;
      if (b.kind !== "logo") p.lp = window.setTimeout(() => { // long-press bursts a person; an emoji runs away
        if (ptrs.get(ev.pointerId) !== p || Math.hypot(p.lx - p.sx, p.ly - p.sy) * cam.k > 8) return;
        ptrs.delete(ev.pointerId); b.drag = false;
        if (b.kind === "person") burst(b.i); else flee(b, p.lx, p.ly);
      }, LONG_PRESS_MS);
    };
    let hovered: B | null = null, slowed: B | null = null;
    const leaveCanvas = () => { mouse.on = false; if (slowed) slowed.slow = false; slowed = null; if (hovered) { hovered.hover = false; hovered.noHover = false; } hovered = null; };
    const move = (ev: PointerEvent) => {
      const e0 = empty.get(ev.pointerId);
      if (e0) {
        const now = performance.now(), dt = Math.max(1, now - e0.lt) / 16.7, dx = ev.clientX - e0.lx, dy = ev.clientY - e0.ly;
        e0.vx = e0.vx * 0.5 + (dx / dt) * 0.5; e0.lx = ev.clientX; e0.ly = ev.clientY; e0.lt = now;
        if (pinch.on && empty.size >= 2) {
          const P = pinchInfo(), k = Math.min(MAX_ZOOM, Math.max(1, (pinch.k0 * P.d) / pinch.d0));
          Object.assign(cam, clampCam({ k, x: P.cx - pinch.wx * k, y: P.cy - pinch.wy * k })); cam.anim = null;
          return;
        }
        if (!e0.pan && cam.k > 1.001 && Math.hypot(ev.clientX - e0.sx, ev.clientY - e0.sy) > 6) { e0.pan = true; touch.on = false; }
        if (e0.pan) { Object.assign(cam, clampCam({ k: cam.k, x: cam.x + dx, y: cam.y + dy })); cam.anim = null; return; }
        if (touch.on && touch.id === ev.pointerId) { const w = toWorld(ev.clientX, ev.clientY); touch.x = w.x; touch.y = w.y; }
        if (ev.pointerType === "touch") return;
      }
      const p = ptrs.get(ev.pointerId);
      const w = toWorld(ev.clientX, ev.clientY);
      if (!p) { // hover (mouse/pen): the person under the pointer grows, everything near it slows down
        if ((ev.pointerType !== "mouse" && ev.pointerType !== "pen") || phase === "exit" || wonAt) return;
        mouse.x = w.x; mouse.y = w.y; mouse.on = true;
        const h = hit(w.x, w.y);
        if (h !== slowed) { if (slowed) slowed.slow = false; if (h) h.slow = true; slowed = h; }
        const hp = h?.kind === "person" ? h : null;
        if (hp !== hovered) { if (hovered) { hovered.hover = false; hovered.noHover = false; } if (hp && !hp.noHover) hp.hover = true; hovered = hp; }
        canvas.style.cursor = h ? "grab" : "default";
        return;
      }
      const now = performance.now(), dt = Math.max(1, now - p.lt) / 16.7;
      p.vx = p.vx * 0.5 + ((w.x - p.lx) / dt) * 0.5; p.vy = p.vy * 0.5 + ((w.y - p.ly) / dt) * 0.5;
      p.b.x = w.x; p.b.y = w.y;
      p.lx = w.x; p.ly = w.y; p.lt = now;
    };
    const up = (ev: PointerEvent) => {
      const e0 = empty.get(ev.pointerId);
      if (e0) {
        empty.delete(ev.pointerId);
        if (touch.id === ev.pointerId) touch.on = false;
        if (pinch.on && empty.size < 2) { pinch.on = false; for (const e of empty.values()) { e.pan = true; e.sx = e.lx; e.sy = e.ly; } } // the rest just pans
        if (ev.type === "pointercancel" || e0.pinched || e0.pan) return;
        const now = performance.now();
        const fresh = now - e0.lt <= 90;
        if (fresh && e0.vx < -Math.max(12, Math.min(W, H) * 0.022) && ev.clientX - e0.sx < -30) { sound?.wahwah(); return; }
        if (Math.hypot(ev.clientX - e0.sx, ev.clientY - e0.sy) < 10 && now - e0.st < 350) { // a tap on empty space
          const L0 = lastEmptyTap;
          if (L0 && now - L0.t < DOUBLE_MS + 50 && Math.hypot(ev.clientX - L0.x, ev.clientY - L0.y) < 40) { // double tap: zoom
            lastEmptyTap = null;
            camTo(cam.k < 1.5 ? zoomed(cam.k * 2, ev.clientX, ev.clientY) : { k: 1, x: 0, y: 0 });
          } else lastEmptyTap = { t: now, x: ev.clientX, y: ev.clientY };
        }
        return;
      }
      const p = ptrs.get(ev.pointerId);
      if (!p) return;
      ptrs.delete(ev.pointerId);
      window.clearTimeout(p.lp);
      const b = p.b, now = performance.now(), w = toWorld(ev.clientX, ev.clientY);
      b.drag = false;
      if (ev.pointerType === "mouse" || ev.pointerType === "pen") { mouse.x = w.x; mouse.y = w.y; mouse.on = true; } // the lens is back at once
      const fresh = now - p.lt <= 90; // the finger was still moving when released
      const vx = fresh ? p.vx : 0, vy = fresh ? p.vy : 0;
      b.vx = vx; b.vy = vy;
      if (ev.type === "pointercancel") return;
      const moved = Math.hypot(w.x - p.sx, w.y - p.sy) * cam.k; // in screen px
      const tap = moved < 8 && now - p.st < 450;
      if (tap) { tapBody(b, w.x, w.y); return; }
      // a fast, mostly horizontal swipe (threshold in screen px, lower on small screens)
      const speed = Math.hypot(vx, vy) * cam.k, swipeV = Math.max(12, Math.min(W, H) * 0.022), tan35 = Math.tan((35 * Math.PI) / 180);
      if (b.kind === "logo" || speed < swipeV || moved < 30) return;
      if (Math.abs(vx) <= Math.abs(vy) * tan35) { // up = rocket, down = king (persons only; emojis and the logo just fly)
        if (b.kind === "person" && !b.rocket && !wonAt) { if (vy < 0) launch(b); else { b.vx = 0; b.vy = 0; promote(b); } }
        return;
      }
      if (Math.abs(vy) > Math.abs(vx) * tan35) return;
      if (vx < 0) { if (b.kind === "person") burst(b.i); else flee(b, w.x + 1, w.y); }
      else if (b.kind === "person") { b.vx = 0; b.vy = 0; select(b); } // stays where released, ready to be collected
      else swapEmoji(b);
    };
    const context = (ev: MouseEvent) => {
      ev.preventDefault();
      if (phase !== "play" || wonAt) return;
      const w = toWorld(ev.clientX, ev.clientY);
      const b = hit(w.x, w.y, ["emoji", "logo", "person"]);
      if (b?.kind === "person") burst(b.i);
      else if (b?.kind === "emoji") flee(b, w.x, w.y);
      else if (!b) sound?.wahwah(); // nothing there
    };
    const wheel = (ev: WheelEvent) => { // desktop: zoom around the mouse
      ev.preventDefault();
      if (phase !== "play" || wonAt || board) return;
      const dy = ev.deltaMode === 1 ? ev.deltaY * 16 : ev.deltaY;
      Object.assign(cam, zoomed(cam.k * Math.exp(-dy * (ev.ctrlKey ? 0.01 : 0.0015)), ev.clientX, ev.clientY)); cam.anim = null;
      const w = toWorld(ev.clientX, ev.clientY); mouse.x = w.x; mouse.y = w.y;
    };
    canvas.addEventListener("pointerdown", down);
    canvas.addEventListener("pointermove", move);
    canvas.addEventListener("pointerup", up);
    canvas.addEventListener("pointercancel", up);
    canvas.addEventListener("contextmenu", context);
    canvas.addEventListener("pointerleave", leaveCanvas);
    canvas.addEventListener("wheel", wheel, { passive: false });

    // test hook (e2e): current bodies
    const byIdAll = new Map([...bs, ...emojis].map((b) => [b.id, b]));
    const hook = {
      /** a tap / right-click on a body (as the pointer handlers do it; tests – bodies can overlap and move) */
      tap: (id: string) => { const b = byIdAll.get(id); if (b && phase === "play" && !wonAt && !board) tapBody(b, b.x, b.y); },
      context: (id: string) => { const b = byIdAll.get(id); if (!b || phase !== "play" || wonAt || board) return; if (b.kind === "person") burst(b.i); else if (b.kind === "emoji") flee(b, b.x + 1, b.y); },
      board: () => ({ active: !!board, roots: roots.map((b) => b.id) }), throws: () => board?.throws.length ?? 0, orbitRate: () => (board ? board.rate * 60 : 0), green: () => [...green], flag: () => ({ shown: !!flag, starts: flagStarts }), music: () => sound?.state() ?? null, burst: (id: string) => { const b = persons.find((x) => x.id === id); if (b) burst(b.i, true); }, cam: () => ({ k: cam.k, x: cam.x, y: cam.y }), list: () => [...bs, ...emojis].map((b) => ({ id: b.id, kind: b.kind, x: b.x, y: b.y, sx: b.x * cam.k + cam.x, sy: b.y * cam.k + cam.y, r: b.r, big: b.big, gone: !!b.gone, fleeing: !!b.flee && performance.now() - b.flee < FLEE_MS, dr: b.r * (lens(b)?.s ?? 1),
      rocket: b.rocket?.stage ?? null, boss: !!b.boss && performance.now() - b.boss < BOSS_MS })) };
    (window as unknown as { __egg?: typeof hook }).__egg = hook;

    return () => {
      cancelAnimationFrame(raf);
      sound?.stop();
      window.removeEventListener("resize", resize);
      window.removeEventListener("keydown", onKey);
      window.removeEventListener("popstate", onPop);
      canvas.removeEventListener("pointerdown", down);
      canvas.removeEventListener("pointermove", move);
      canvas.removeEventListener("pointerup", up);
      canvas.removeEventListener("pointercancel", up);
      canvas.removeEventListener("contextmenu", context);
      canvas.removeEventListener("pointerleave", leaveCanvas);
      canvas.removeEventListener("wheel", wheel);
      for (const p of ptrs.values()) window.clearTimeout(p.lp);
      const w = window as unknown as { __egg?: typeof hook };
      if (w.__egg === hook) delete w.__egg;
    };
  }, [bodies, audio, graph]);

  return (
    <Box ref={rootRef} data-testid="org-egg" onContextMenu={(e) => e.preventDefault()}
      sx={{ position: "fixed", inset: 0, zIndex: 1500, overflow: "hidden", touchAction: "none", userSelect: "none", WebkitUserSelect: "none",
        WebkitTouchCallout: "none", WebkitTapHighlightColor: "transparent" }}>
      <Box ref={bgRef} sx={{ position: "absolute", inset: 0, opacity: 0, transition: "opacity .45s ease", bgcolor: "background.paper",
        backgroundImage: "radial-gradient(circle, color-mix(in srgb, var(--mui-palette-text-primary) 9%, transparent) 1px, transparent 1.2px)", backgroundSize: "22px 22px" }} />
      <canvas ref={canvasRef} data-testid="org-egg-canvas" style={{ position: "absolute", left: 0, top: 0, display: "block", touchAction: "none" }} />
      {win && (
        <Paper elevation={8} data-testid="org-egg-win" sx={{ position: "absolute", top: 16, left: "50%", transform: "translateX(-50%)", zIndex: 3, width: "min(560px, calc(100% - 32px))",
          p: 2, textAlign: "center" }}>
          <Typography variant="h6" sx={{ fontWeight: 800 }} data-testid="org-egg-win-title">
            {t("eggWin")}{!win.pending && !win.cheat && win.points > 0 ? ` ${t("eggWinPoints", { points: win.points, perPerson: Math.round(win.points / Math.max(1, win.people)) })}` : ""}</Typography>
          {win.cheat && <Typography variant="body2" color="text.secondary" data-testid="org-egg-win-cheat">{t("eggCheatPoints", { points: win.points })}</Typography>}
          {!win.pending && win.round > 0 && (
            <Typography variant="body2" color="text.secondary" data-testid="org-egg-win-note">{win.capped ? t("eggWinCapped") : t("eggWinRounds", { round: win.round })}</Typography>
          )}
          <Button variant="contained" sx={{ mt: 1.5 }} onClick={() => exitRef.current()} data-testid="org-egg-finish">{t("eggFinish")}</Button>
        </Paper>
      )}
      {cheater > 0 && (
        <Paper elevation={6} data-testid="org-egg-cheater" sx={{ position: "absolute", top: 20, left: "50%", transform: "translateX(-50%)", zIndex: 4, px: 2, py: 1,
          fontWeight: 800, fontSize: 18, bgcolor: "error.main", color: "error.contrastText" }}>Cheater!</Paper>
      )}
      {boardWin && (
        // halfway between the top edge and the centre: the logo with the orbiting board stays visible below it
        <Paper elevation={8} data-testid="org-egg-board" sx={{ position: "absolute", top: "25%", left: "50%", transform: "translate(-50%,-50%)", zIndex: 3,
          width: "min(520px, calc(100% - 32px))", p: 2.5, textAlign: "center" }}>
          <Typography variant="h6" sx={{ fontWeight: 800 }} data-testid="org-egg-board-title">
            {t("eggBoardTitle")}{!boardWin.pending && !boardWin.cheat && boardWin.points > 0 ? ` ${t("eggBoardPoints", { points: boardWin.points })}` : ""}</Typography>
          {boardWin.cheat && <Typography variant="body2" color="text.secondary" data-testid="org-egg-board-cheat">{t("eggCheatPoints", { points: boardWin.points })}</Typography>}
          {!boardWin.pending && boardWin.capped && <Typography variant="body2" color="text.secondary">{t("eggBoardCapped")}</Typography>}
          <Button variant="contained" sx={{ mt: 1.5 }} onClick={() => exitRef.current()} data-testid="org-egg-board-ok">{t("eggBoardOk")}</Button>
        </Paper>
      )}
      {stats && (
        <Box data-testid="org-egg-debug" sx={{ position: "absolute", left: 8, bottom: 8, zIndex: 4, px: 1, py: 0.5, borderRadius: 1, bgcolor: "rgba(0,0,0,.65)", color: "#fff",
          font: "12px/1.4 ui-monospace, monospace", pointerEvents: "none", whiteSpace: "pre" }}>
          {`fps ${stats.fps.toFixed(1)}  frame p50 ${stats.p50.toFixed(1)} / p95 ${stats.p95.toFixed(1)} ms\nrender ${stats.render.toFixed(2)} ms  physics ${stats.physics.toFixed(2)} ms\nbodies ${stats.bodies}  dpr ${stats.dpr}`}
        </Box>
      )}
    </Box>
  );
}
