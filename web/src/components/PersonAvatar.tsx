"use client";
import { useState } from "react";
import { Avatar, type AvatarProps } from "@mui/material";
import { mediaUrl } from "@/lib/hooks";
import { PhotoOverlay, peekSx, usePhotoPeek } from "@/components/PhotoPeek";

/**
 * Person avatar. With a photo, a long press shows it enlarged while held (release closes; a short tap keeps the
 * normal behaviour, e.g. links). With `zoom`, a click additionally opens the large view (click/Escape closes).
 * `peek={false}` turns the long press off. Without a photo it shows the short code (`code`, 2–6 characters, only sent when
 * the tenant uses short codes) instead of the initials, with the font shrinking to fit.
 */
export default function PersonAvatar({ name, photo, code, size = 40, zoom, peek = true, ...rest }:
  { name?: string | null; photo?: string | null; code?: string | null; size?: number; zoom?: boolean; peek?: boolean } & AvatarProps) {
  const [open, setOpen] = useState(false);
  const label = code || initialsOf(name);
  const src = mediaUrl(photo);
  const canZoom = zoom && !!src;
  const { bind, overlay } = usePhotoPeek(peek ? src : undefined, name ?? "", { square: true, testId: "avatar-peek" });
  return (
    <>
      <Avatar src={src} alt={name ?? ""} {...rest} {...bind} {...(canZoom ? { "data-testid": "avatar-zoom" } : {})}
        onClick={canZoom ? (e) => { e.preventDefault(); e.stopPropagation(); setOpen(true); } : rest.onClick}
        sx={{ width: size, height: size, fontSize: size * avatarFontScale(label), fontWeight: 700, letterSpacing: label.length > 3 ? "-0.02em" : undefined, ...(src && peek ? peekSx : {}), ...(canZoom ? { cursor: "zoom-in" } : {}), ...rest.sx }}>
        {label}
      </Avatar>
      {overlay}
      {canZoom && open && <PhotoOverlay src={src} alt={name ?? ""} square onClose={() => setOpen(false)} testId="avatar-zoomed" />}
    </>
  );
}

export const initialsOf = (name?: string | null) => (name ?? "?").split(" ").map((p) => p[0]).slice(0, 2).join("");

/** Font size relative to the avatar diameter so 2–6 characters (initials or a short code) fit inside the circle. */
export const avatarFontScale = (label: string) => [0.4, 0.4, 0.4, 0.32, 0.26, 0.22, 0.19][Math.min(label.length, 6)];
