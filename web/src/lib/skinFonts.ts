// Fonts of individual skins (self-hosted by next/font, so the CSP's font-src 'self' holds). preload is off: a font
// file is only downloaded when an element actually uses it, i.e. when the skin is active.
import { Fredoka, Manrope } from "next/font/google";

/** Rocket skin: soft rounded geometric sans */
const fredoka = Fredoka({ subsets: ["latin"], variable: "--font-fredoka", display: "swap", preload: false });
/** Slate skin: modern grotesque */
const manrope = Manrope({ subsets: ["latin"], variable: "--font-manrope", display: "swap", preload: false });

/** CSS variable classes for <html> */
export const skinFontVariables = `${fredoka.variable} ${manrope.variable}`;
