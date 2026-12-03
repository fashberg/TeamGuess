"use client";
import { useEffect, useRef, useState } from "react";
import { Typography } from "@mui/material";

const DURATION_MS = 700; // count-up/down
const FLASH_MS = 1200; // green (more) / red (less)

/** Points in the header: changes count up/down and flash briefly green (gain) or red (loss). */
export default function AnimatedPoints({ value, locale }: { value: number; locale: string }) {
  const [shown, setShown] = useState(value);
  const [flash, setFlash] = useState<"up" | "down" | null>(null);
  const from = useRef(value);
  useEffect(() => {
    const start = from.current;
    if (start === value) return;
    setFlash(value > start ? "up" : "down");
    const t0 = performance.now();
    let raf = 0;
    const step = (t: number) => {
      const k = Math.min(1, (t - t0) / DURATION_MS);
      const eased = 1 - Math.pow(1 - k, 3);
      setShown(Math.round(start + (value - start) * eased));
      if (k < 1) raf = requestAnimationFrame(step);
    };
    raf = requestAnimationFrame(step);
    from.current = value;
    const id = setTimeout(() => setFlash(null), FLASH_MS);
    return () => { cancelAnimationFrame(raf); clearTimeout(id); setShown(value); };
  }, [value]);
  return (
    <Typography variant="body2" data-testid="points" data-flash={flash ?? undefined}
      sx={{ fontWeight: 700, transition: "color .3s, transform .3s", display: "inline-block",
        color: flash === "up" ? "success.main" : flash === "down" ? "error.main" : "inherit",
        transform: flash ? "scale(1.15)" : "none" }}>
      {shown.toLocaleString(locale)}
    </Typography>
  );
}
