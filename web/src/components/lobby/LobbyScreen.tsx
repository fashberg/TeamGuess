"use client";
// Lobby screen: non-interactive dashboard for a portrait kiosk display (1080×1920 canvas, scaled to the viewport with
// letterboxing). One loop: intro → top scorers this week → top scorers of all time → quiz (question with countdown,
// then the reveal) → join QR code; then it repeats with data fetched fresh during the outro. API errors keep the
// last data (retry later), and the page reloads itself after a deployment or every few hours.
// Authentication is the lobby link's code only (X-Lobby-Code header, exchanged on the first load for an HttpOnly cookie
// scoped to /api/lobby/<slug>, after which ?authcode= is removed from the address bar); no user session is used.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslations } from "next-intl";
import { Box } from "@mui/material";
import { useSkin } from "@/app/providers";
import EditionMessages from "@/components/EditionMessages";
import { SKIN_DEFS } from "@/theme";
import { brandColors, brandPreview, type Brand } from "@/lib/brand";
import { LOBBY_CODE_HEADER, type LobbyData } from "@/lib/lobbyApi";
import { BoardScene, IntroScene, LobbyHeader, LobbyLogo, LobbyStrip, OutroScene, QuizScene, fadeIn, type LobbyColors } from "./LobbyScenes";

export const LOBBY_W = 1080;
export const LOBBY_H = 1920;

/** Scene durations (ms). Loop with 5 questions: 10 + 15 + 15 + 5 × (15 + 5) + 20 = 160 s. */
export const LOBBY_MS = { intro: 10_000, board: 15_000, question: 15_000, reveal: 5_000, outro: 20_000 } as const;
/** Fixed loop length: screens that play the loop as a video segment fade out after 155 s (during the outro), so every
 *  loop must last the same – missing scenes give their time to others (see buildScenes). */
export const LOBBY_LOOP_MS = 160_000;
const RETRY_MS = 30_000;              // first load failed: try again
const INVALID_RETRY_MS = 5 * 60_000;  // invalid/revoked link: check again now and then
const RELOAD_AFTER_MS = 6 * 3600_000; // full page reload (new deployments, memory) at the next loop end
const BUILD = process.env.NEXT_PUBLIC_BUILD_ID ?? "dev";

type Scene =
  | { kind: "intro" } | { kind: "board"; period: "week" | "all" }
  | { kind: "question"; index: number } | { kind: "reveal"; index: number } | { kind: "outro" };

export function buildScenes(d: LobbyData): { scene: Scene; ms: number }[] {
  const out: { scene: Scene; ms: number }[] = [{ scene: { kind: "intro" }, ms: LOBBY_MS.intro }];
  // the week board is shown even when empty ("nobody has played this week yet? Let's go!") – an invitation to play;
  // without an overall board it keeps the screen for both board slots
  out.push({ scene: { kind: "board", period: "week" }, ms: d.all.length ? LOBBY_MS.board : 2 * LOBBY_MS.board });
  if (d.all.length) out.push({ scene: { kind: "board", period: "all" }, ms: LOBBY_MS.board });
  d.quiz.forEach((_, index) => {
    out.push({ scene: { kind: "question", index }, ms: LOBBY_MS.question });
    out.push({ scene: { kind: "reveal", index }, ms: LOBBY_MS.reveal });
  });
  // fewer than 5 questions (too little material) → the outro (join QR code) fills the loop up to LOBBY_LOOP_MS
  const used = out.reduce((sum, s) => sum + s.ms, 0);
  out.push({ scene: { kind: "outro" }, ms: Math.max(LOBBY_MS.outro, LOBBY_LOOP_MS - used) });
  return out;
}

type Fetched = LobbyData | "invalid" | null;

/** Exchanges the link's ?authcode= for an HttpOnly cookie (POST /api/lobby/{slug}/session) and then removes it from the
 *  address bar (other parameters stay). Reloads authenticate with the cookie; on failure the code stays in the URL. */
async function exchangeCode(slug: string, code: string) {
  try {
    const r = await fetch(`/api/lobby/${encodeURIComponent(slug)}/session`, { method: "POST", headers: { [LOBBY_CODE_HEADER]: code }, cache: "no-store" });
    if (!r.ok) return;
    const u = new URL(window.location.href);
    u.searchParams.delete("authcode");
    window.history.replaceState(window.history.state, "", u.pathname + u.search + u.hash);
  } catch { /* offline: keep the code in the URL, try again on the next load */ }
}

async function fetchLobby(slug: string, code: string): Promise<Fetched> {
  try {
    // without a code in memory the HttpOnly lobby cookie authenticates (see exchangeCode)
    const r = await fetch(`/api/lobby/${encodeURIComponent(slug)}`, { headers: code ? { [LOBBY_CODE_HEADER]: code } : {}, cache: "no-store" });
    if (r.status === 401) return "invalid";
    if (!r.ok) return null;
    return (await r.json()) as LobbyData;
  } catch {
    return null;
  }
}

/** Warm the browser cache so photos appear with their scene instead of popping in. */
function preload(d: LobbyData) {
  const urls = new Set<string>();
  for (const p of [...d.week, ...d.all]) if (p.photo) urls.add(p.photo);
  for (const q of d.quiz) {
    [q.image, q.reveal?.image, ...q.options.map((o) => o.image), ...(q.reveal?.people ?? []).map((p) => p.image)]
      .forEach((u) => { if (u) urls.add(u); });
  }
  urls.forEach((u) => { const img = new Image(); img.src = u; });
}

/** Deployment changed since this page was loaded? (same check as useVersionCheck) */
async function outdated(): Promise<boolean> {
  if (BUILD === "dev") return false;
  try {
    const r = await fetch("/version", { cache: "no-store" });
    const { build } = await r.json();
    return !!build && build !== BUILD;
  } catch {
    return false;
  }
}

function colorsFor(skin: string, mode: "dark" | "light", brand?: Brand | null): LobbyColors {
  const p = skin === "company" && brand ? brandPreview(brand)[mode] : (SKIN_DEFS.find((d) => d.id === skin) ?? SKIN_DEFS[0]).preview[mode];
  const textGrad = skin === "company" && brand ? brandColors(brand, "light").textGradient ?? brand.gradient : undefined;
  if (mode === "light") { // white cards on the light page get a visible edge through a slightly darker page
    return { mode, bg: p.bg === "#ffffff" ? "#f3f4f6" : p.bg, card: p.card.startsWith("rgba") ? "rgba(255,255,255,.7)" : p.card, accent: p.accent,
      fg: p.fg, muted: "rgba(0,0,0,.62)", good: "#15803d",
      grad: `linear-gradient(90deg, ${(textGrad ?? [p.accent, p.btn]).join(", ")})` };
  }
  // glass: the preview background is a gradient – fine as page background, cards get a solid tone
  return { mode, bg: p.bg, card: p.card.startsWith("rgba") ? "rgba(255,255,255,.12)" : p.card, accent: p.accent, fg: p.fg,
    muted: "rgba(255,255,255,.72)", good: "#4ade80", grad: "var(--gw-gradient)" };
}

/** Fit the 9:16 canvas into the viewport (letterbox). */
function useScale() {
  const [scale, setScale] = useState(0);
  useEffect(() => {
    const fit = () => setScale(Math.min(window.innerWidth / LOBBY_W, window.innerHeight / LOBBY_H));
    fit();
    window.addEventListener("resize", fit);
    return () => window.removeEventListener("resize", fit);
  }, []);
  return scale;
}

export default function LobbyScreen({ slug, theme }: { slug: string; theme: "dark" | "light" }) {
  const t = useTranslations("lobby");
  const { setSkin } = useSkin();
  const scale = useScale();
  const [data, setData] = useState<LobbyData | null>(null);
  const [state, setState] = useState<"loading" | "invalid" | "ready">("loading");
  const [step, setStep] = useState(0);
  const [loop, setLoop] = useState(0); // remounts scenes per loop (animations restart)
  const pending = useRef<LobbyData | null>(null);
  const started = useRef(Date.now());
  const params = useRef<{ code: string; hold: boolean; scene: number } | null>(null);
  if (params.current === null && typeof window !== "undefined") {
    const q = new URLSearchParams(window.location.search);
    // scene/hold: start at a scene and stay there (previews, screenshots); the screen itself never needs them
    params.current = { code: q.get("authcode") ?? "", hold: q.get("hold") === "1", scene: Number(q.get("scene") ?? 0) || 0 };
  }

  const apply = useCallback((d: LobbyData) => {
    preload(d);
    setData(d);
    setSkin(d.tenant.skin, d.tenant.brand ?? null);
    setState("ready");
  }, [setSkin]);

  // first load (retries until it works)
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout>;
    let cancelled = false;
    const run = async () => {
      if (params.current?.code && new URLSearchParams(window.location.search).has("authcode")) await exchangeCode(slug, params.current.code);
      const r = await fetchLobby(slug, params.current?.code ?? "");
      if (cancelled) return;
      if (r && r !== "invalid") {
        apply(r);
        setStep(Math.max(0, params.current?.scene ?? 0));
        return;
      }
      if (r === "invalid") setState("invalid");
      timer = setTimeout(run, r === "invalid" ? INVALID_RETRY_MS : RETRY_MS);
    };
    void run();
    return () => { cancelled = true; clearTimeout(timer); };
  }, [slug, apply]);

  const scenes = useMemo(() => (data ? buildScenes(data) : []), [data]);
  const current = scenes[Math.min(step, scenes.length - 1)];

  // advance; prefetch the next loop's data during the outro; swap it in at the loop end
  useEffect(() => {
    if (!current || params.current?.hold) return;
    if (current.scene.kind === "outro") {
      void fetchLobby(slug, params.current?.code ?? "").then((r) => {
        if (r === "invalid") setState("invalid"); // link revoked: stop showing the tenant's data
        else if (r) pending.current = r;          // error → keep the current data for another loop
      });
    }
    const id = setTimeout(async () => {
      if (step + 1 < scenes.length) {
        setStep(step + 1);
        return;
      }
      if (Date.now() - started.current > RELOAD_AFTER_MS || (await outdated())) {
        window.location.reload();
        return;
      }
      if (pending.current) {
        apply(pending.current);
        pending.current = null;
      }
      setStep(0);
      setLoop((n) => n + 1);
    }, current.ms);
    return () => clearTimeout(id);
  }, [current, step, scenes.length, slug, apply]);

  const c = colorsFor(data?.tenant.skin ?? "default", theme, data?.tenant.brand);
  const family = data?.tenant.edition === "family";
  const kind = current?.scene.kind;

  let body: React.ReactNode = null;
  if (state !== "ready" || !data || !current) {
    body = (
      <Box data-testid={state === "invalid" ? "lobby-invalid" : "lobby-loading"}
        sx={{ flex: 1, display: "flex", flexDirection: "column", alignItems: "center", justifyContent: "center", gap: "48px", px: "80px", textAlign: "center" }}>
        <LobbyLogo tenant={{ name: "", slug: "", edition: "company", skin: "default" }} height={220} dark={theme === "dark"} />
        <Box sx={{ fontSize: 56, fontWeight: 700, color: c.fg }}>{state === "invalid" ? t("invalid") : t("connecting")}</Box>
      </Box>
    );
  } else {
    const s = current.scene;
    body = (
      <>
        {s.kind !== "intro" && <LobbyHeader data={data} c={c} />}
        {/* question → reveal keeps the same element (key per question), so the reveal animates in place */}
        <Box key={s.kind === "question" || s.kind === "reveal" ? `${loop}-q${s.index}` : `${loop}-${step}`} sx={{ flex: 1, minHeight: 0, overflow: "hidden", display: "flex", flexDirection: "column", animation: `${fadeIn} .8s ease-out both` }}>
          {s.kind === "intro" && <IntroScene data={data} c={c} />}
          {s.kind === "board" && <BoardScene period={s.period} rows={s.period === "week" ? data.week : data.all} c={c} />}
          {(s.kind === "question" || s.kind === "reveal") && (
            <QuizScene q={data.quiz[s.index]} n={s.index + 1} total={data.quiz.length} revealed={s.kind === "reveal"}
              ms={LOBBY_MS.question} revealMs={LOBBY_MS.reveal} family={family} c={c} />
          )}
          {s.kind === "outro" && <OutroScene data={data} c={c} />}
        </Box>
        {s.kind !== "outro" && <LobbyStrip data={data} c={c} />}
      </>
    );
  }

  return (
    <EditionMessages family={family}>
      {/* dark by default (independent of the system preference and the app's mode; ?theme=light): fixed skin colours on
          the canvas, MUI's variables of that mode for the subtree (.dark/.light = colorSchemeSelector), matching color-scheme */}
      <Box data-testid="lobby-viewport" className={theme}
        sx={{ position: "fixed", inset: 0, bgcolor: theme === "dark" ? "#000" : "#d1d5db", colorScheme: theme, overflow: "hidden", cursor: "none", userSelect: "none", "& *": { cursor: "none" } }}>
        {scale > 0 && (
          <Box data-testid="lobby-canvas" data-scene={kind ?? state} data-skin={data?.tenant.skin}
            sx={{ position: "absolute", left: "50%", top: "50%", width: LOBBY_W, height: LOBBY_H, transform: `translate(-50%, -50%) scale(${scale})`,
              background: c.bg, color: c.fg, display: "flex", flexDirection: "column", overflow: "hidden", fontWeight: 700 }}>
            {body}
          </Box>
        )}
      </Box>
    </EditionMessages>
  );
}
