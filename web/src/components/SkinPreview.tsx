"use client";
// Mini preview of a skin (page, bar, card, accent, button) in the current light/dark mode – for skin pickers.
import { Box } from "@mui/material";
import { useColorScheme } from "@mui/material/styles";
import { SKIN_DEFS, type Skin } from "@/theme";
import { useSkin } from "@/app/providers";
import { brandPreview, type Brand } from "@/lib/brand";

/** brand: the company skin's brand package (default: the one of the current tenant). */
export default function SkinPreview({ skin, width = 64, brand }: { skin: Skin; width?: number; brand?: Brand | null }) {
  const { mode, systemMode } = useColorScheme();
  const ctx = useSkin();
  const dark = (mode === "system" ? systemMode : mode) === "dark";
  const def = SKIN_DEFS.find((d) => d.id === skin) ?? SKIN_DEFS[0];
  const b = brand === undefined ? ctx.brand : brand;
  const c = (skin === "company" && b ? brandPreview(b) : def.preview)[dark ? "dark" : "light"];
  const h = Math.round(width * 0.72);
  return (
    <Box aria-hidden sx={{ width, height: h, borderRadius: "6px", overflow: "hidden", flexShrink: 0, background: c.bg,
      border: "1px solid", borderColor: "divider", display: "flex", flexDirection: "column" }}>
      <Box sx={{ height: h * 0.2, background: c.bar, display: "flex", alignItems: "center", justifyContent: "flex-end", px: "4px",
        borderBottom: "1px solid rgba(127,127,127,.25)" }}>
        <Box sx={{ width: width * 0.18, height: h * 0.09, borderRadius: "2px", background: c.accent }} />
      </Box>
      <Box sx={{ flex: 1, p: "4px", display: "flex", flexDirection: "column", gap: "3px" }}>
        <Box sx={{ flex: 1, borderRadius: "3px", background: c.card, border: "1px solid rgba(127,127,127,.25)", display: "flex",
          alignItems: "center", justifyContent: "center" }}>
          <Box sx={{ width: "55%", height: 3, borderRadius: "2px", background: c.fg, opacity: 0.7 }} />
        </Box>
        <Box sx={{ height: h * 0.16, borderRadius: "3px", background: c.btn }} />
      </Box>
    </Box>
  );
}
