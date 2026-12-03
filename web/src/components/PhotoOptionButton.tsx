"use client";
import { ButtonBase, type ButtonBaseProps } from "@mui/material";
import { useTranslations } from "next-intl";
import { mediaUrl } from "@/lib/hooks";
import { peekSx, usePhotoPeek } from "@/components/PhotoPeek";

/** Photo answer: a short tap answers, a long press shows the photo enlarged while held (and doesn't answer). */
export default function PhotoOptionButton({ image, label, sx, children, ...props }: { image: string; label: string } & ButtonBaseProps) {
  const tp = useTranslations("photoPeek");
  const { bind, overlay } = usePhotoPeek(mediaUrl(image), label || tp("answerPhoto"), { testId: "option-peek" });
  return (
    <>
      <ButtonBase {...props} {...bind} sx={{ ...peekSx, ...(sx as object) }}>{children}</ButtonBase>
      {overlay}
    </>
  );
}
