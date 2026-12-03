"use client";
// Enlarged photo views shared by all photos in the app:
// - PhotoOverlay: full-screen backdrop with the contained photo (zoom-in animation), rendered via portal
// - usePhotoPeek: long press (touch + mouse) shows the overlay while held, releasing closes it; the click that
//   follows a long press is swallowed so it never triggers the element's normal action (answering, links …)
import { useCallback, useEffect, useRef, useState, type CSSProperties, type MouseEvent, type PointerEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { Box } from "@mui/material";
import { keyframes } from "@mui/material/styles";
import { useTranslations } from "next-intl";

const zoomIn = keyframes`from{opacity:0;transform:scale(.6)}to{opacity:1;transform:scale(1)}`;
const fadeIn = keyframes`from{opacity:0}to{opacity:1}`;

export const LONG_PRESS_MS = 350;
const MOVE_TOLERANCE = 10; // px – more movement before the timer fires = scrolling, no peek

/** Styles for long-press targets: no iOS callout, no text selection, no native image drag. */
export const peekSx = {
  WebkitTouchCallout: "none", userSelect: "none", WebkitUserSelect: "none",
  "& img": { WebkitUserDrag: "none", WebkitTouchCallout: "none", pointerEvents: "none" },
} as const;

export interface PhotoOverlayProps {
  src: string;
  alt: string;
  /** Click/tap anywhere, Escape or Enter closes; without it the overlay is a passive peek (no pointer events). */
  onClose?: () => void;
  /** Square crop (profile photos) instead of the photo's natural aspect ratio. */
  square?: boolean;
  testId?: string;
}

export function PhotoOverlay({ src, alt, onClose, square, testId = "photo-overlay" }: PhotoOverlayProps) {
  const t = useTranslations("photoPeek");
  const ref = useRef<HTMLDivElement>(null);
  const [mounted, setMounted] = useState(false);
  useEffect(() => setMounted(true), []);
  const interactive = !!onClose;
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  useEffect(() => {
    if (!interactive || !mounted) return;
    const prev = document.activeElement as HTMLElement | null;
    ref.current?.focus({ preventScroll: true });
    const key = (e: KeyboardEvent) => {
      if (e.key === "Escape" || e.key === "Enter" || e.key === " ") { e.preventDefault(); e.stopPropagation(); closeRef.current?.(); }
    };
    window.addEventListener("keydown", key, true);
    return () => { window.removeEventListener("keydown", key, true); prev?.focus?.({ preventScroll: true }); };
  }, [interactive, mounted]);
  if (!mounted) return null;
  // Events must not bubble (React portals propagate to the React parent, e.g. an answer button)
  const stop = (e: { stopPropagation: () => void }) => e.stopPropagation();
  return createPortal(
    <Box ref={ref} role="dialog" aria-modal="true" aria-label={alt || t("photo")} tabIndex={-1} data-testid={testId} data-photo-peek
      onClick={(e: MouseEvent) => { stop(e); e.preventDefault(); onClose?.(); }}
      onPointerDown={stop} onPointerUp={stop} onContextMenu={(e: MouseEvent) => { stop(e); e.preventDefault(); }}
      sx={{ position: "fixed", inset: 0, zIndex: 1600, display: "grid", placeItems: "center", bgcolor: "rgba(0,0,0,.82)",
        animation: `${fadeIn} .18s ease-out`, outline: "none", touchAction: "none", ...peekSx,
        pointerEvents: interactive ? "auto" : "none", cursor: interactive ? "zoom-out" : undefined }}>
      <Box component="img" src={src} alt={alt} draggable={false} data-testid={`${testId}-img`}
        sx={{ display: "block", maxWidth: "90vw", maxHeight: "80vh", borderRadius: 4, boxShadow: "0 12px 48px rgba(0,0,0,.5)",
          animation: `${zoomIn} .22s cubic-bezier(.2,.9,.3,1.2)`,
          ...(square ? { width: "min(90vw, 80vh, 640px)", aspectRatio: "1 / 1", objectFit: "cover" } : { objectFit: "contain" }) }} />
    </Box>,
    document.body,
  );
}

export interface PhotoPeekBind {
  onPointerDown: (e: PointerEvent) => void;
  onPointerMove: (e: PointerEvent) => void;
  onPointerUp: () => void;
  onPointerCancel: () => void;
  onPointerLeave: () => void;
  onContextMenu: (e: MouseEvent) => void;
  onClickCapture: (e: MouseEvent) => void;
  style?: CSSProperties;
}

/**
 * Long press (~350 ms) on the bound element shows `src` enlarged while held; pointerup/cancel/leave closes it.
 * A short tap keeps the element's normal behaviour. Spread `bind` on the element and render `overlay`.
 */
export function usePhotoPeek(src: string | undefined, alt: string, opts: { square?: boolean; testId?: string } = {}) {
  const [open, setOpen] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const start = useRef<{ x: number; y: number } | null>(null);
  const fired = useRef(false); // long press happened → swallow the next click
  const clear = () => { if (timer.current) clearTimeout(timer.current); timer.current = null; start.current = null; };
  const release = useCallback(() => { clear(); setOpen(false); }, []);
  useEffect(() => () => clear(), []);
  // Safety net: a release outside the element (or losing the window) also closes the peek
  useEffect(() => {
    if (!open) return;
    window.addEventListener("pointerup", release);
    window.addEventListener("pointercancel", release);
    window.addEventListener("blur", release);
    return () => {
      window.removeEventListener("pointerup", release);
      window.removeEventListener("pointercancel", release);
      window.removeEventListener("blur", release);
    };
  }, [open, release]);

  const enabled = !!src;
  const bind: PhotoPeekBind | Record<string, never> = enabled ? {
    onPointerDown: (e) => {
      fired.current = false;
      if (e.button !== 0 || !e.isPrimary) return;
      clear();
      start.current = { x: e.clientX, y: e.clientY };
      timer.current = setTimeout(() => { timer.current = null; fired.current = true; setOpen(true); }, LONG_PRESS_MS);
    },
    onPointerMove: (e) => {
      const s = start.current;
      if (s && timer.current && Math.hypot(e.clientX - s.x, e.clientY - s.y) > MOVE_TOLERANCE) clear();
    },
    onPointerUp: release,
    onPointerCancel: release,
    onPointerLeave: release,
    onContextMenu: (e) => e.preventDefault(), // Android/desktop: no native image menu on long press
    onClickCapture: (e) => {
      if (!fired.current) return;
      fired.current = false;
      e.preventDefault();
      e.stopPropagation();
    },
  } : {};
  const overlay: ReactNode = open && src ? <PhotoOverlay src={src} alt={alt} square={opts.square} testId={opts.testId ?? "photo-peek"} /> : null;
  return { bind, overlay, peeking: open, enabled };
}

/** Plain <img> with long-press peek (e.g. the correct image answer in the result sheet). */
export function PeekImg({ src, alt, sx, testId, ...rest }: { src: string; alt: string; sx?: object; testId?: string } & Record<string, unknown>) {
  const { bind, overlay } = usePhotoPeek(src, alt);
  return (
    <>
      <Box component="img" src={src} alt={alt} draggable={false} data-testid={testId} {...rest} {...bind} sx={{ ...peekSx, ...sx }} />
      {overlay}
    </>
  );
}
