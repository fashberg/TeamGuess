"use client";
// "1:1" badge – the symbol of the 1:1 duel. The text is cut out of the rounded square (mask), so the icon works on
// any background and follows color/fontSize like MUI icons.
import { useId } from "react";
import { SvgIcon, type SvgIconProps } from "@mui/material";

export default function DuelIcon(props: SvgIconProps) {
  const mask = `duel-icon-${useId().replace(/:/g, "")}`;
  return (
    <SvgIcon {...props} viewBox="0 0 24 24">
      <defs>
        <mask id={mask}>
          <rect x="0" y="0" width="24" height="24" fill="#fff" />
          <text x="11.85" y="12" textAnchor="middle" dominantBaseline="central" fontSize="11.5" fontWeight={900} fill="#000"
            style={{ fontFamily: "inherit", letterSpacing: "-0.02em" }}>1:1</text>
        </mask>
      </defs>
      <rect x="1.5" y="4" width="21" height="16" rx="3" fill="currentColor" mask={`url(#${mask})`} />
    </SvgIcon>
  );
}
