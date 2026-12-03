"use client";
import { Box, Typography } from "@mui/material";
import { keyframes } from "@mui/material/styles";
import { FLIP_LEAVE_MS, useCountUp, type FlipMove } from "@/lib/useFlip";

// Visual bits for animated ranked lists (see useFlip): rank-change arrow, row glow, count-up points, leaving rows.

const glowUp = keyframes`0%{background-color:rgba(var(--mui-palette-success-mainChannel) / .28);box-shadow:inset 0 0 0 2px rgba(var(--mui-palette-success-mainChannel) / .7)}100%{background-color:transparent;box-shadow:inset 0 0 0 2px transparent}`;
const glowDown = keyframes`0%{background-color:rgba(var(--mui-palette-error-mainChannel) / .12)}100%{background-color:transparent}`;
const markFade = keyframes`0%{opacity:0;transform:translateY(4px)}15%{opacity:1;transform:none}70%{opacity:1}100%{opacity:0}`;
const leave = keyframes`from{opacity:1;max-height:80px}to{opacity:0;max-height:0;padding-top:0;padding-bottom:0}`;

/** Row styles: position for z-index while moving, a short glow after overtaking (green) or being overtaken. */
export const flipRowSx = {
  position: "relative",
  "&[data-moved=up]": { animation: `${glowUp} 2s ease-out` },
  "&[data-moved=down]": { animation: `${glowDown} 1.6s ease-out` },
  "@media (prefers-reduced-motion: reduce)": { animation: "none !important" },
};

/** ▲ (overtook someone, success colour) / ▼ (was overtaken) – fades out on its own. Reserves no space when idle. */
export function MoveMark({ dir }: { dir: FlipMove | null | undefined }) {
  if (!dir) return null;
  return (
    <Typography component="span" aria-hidden data-testid={`move-mark-${dir}`}
      sx={{ fontSize: 12, fontWeight: 800, lineHeight: 1, color: dir === "up" ? "success.main" : "error.main",
        animation: `${markFade} 2.2s ease-out forwards`, "@media (prefers-reduced-motion: reduce)": { animation: "none" } }}>
      {dir === "up" ? "▲" : "▼"}
    </Typography>
  );
}

/** Points that count up/down to the new value. */
export function CountUp({ value, locale }: { value: number; locale: string }) {
  return <>{useCountUp(value).toLocaleString(locale)}</>;
}

/** Wrapper for a row that just left the list: fades out and collapses. */
export function Leaving({ children }: { children: React.ReactNode }) {
  return (
    <Box aria-hidden data-testid="flip-leaving" sx={{ overflow: "hidden", pointerEvents: "none",
      animation: `${leave} ${FLIP_LEAVE_MS}ms ease-in forwards`, "@media (prefers-reduced-motion: reduce)": { display: "none" } }}>
      {children}
    </Box>
  );
}
