// Colour emojis everywhere: the device's colour emoji font first, the self-hosted Noto Color Emoji as fallback (only
// downloaded when a glyph is actually missing – preload off).
import { Noto_Color_Emoji } from "next/font/google";

const notoEmoji = Noto_Color_Emoji({ weight: "400", subsets: ["emoji"], preload: false, display: "swap" });

export const EMOJI_FONT = `"Apple Color Emoji", "Segoe UI Emoji", "Noto Color Emoji", ${notoEmoji.style.fontFamily}, sans-serif`;

/** Forces the colour (emoji) presentation: a single code point without variation selector gets U+FE0F. */
export const colorEmoji = (e: string) => ([...e].length === 1 ? e + "️" : e);
