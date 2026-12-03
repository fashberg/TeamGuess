"use client";
// Drag & drop (and paste from clipboard) for file/image uploads – the same drop zone everywhere.
// Pasting works without clicking the zone first: the most recently mounted, enabled drop zone (e.g. the one in an open
// dialog) takes clipboard files pasted anywhere on the page.
import { useEffect, useRef, useState } from "react";

/** mounted drop zones, newest last – only the last one handles document-wide paste */
const pasteStack: symbol[] = [];
import { useTranslations } from "next-intl";
import { Box, type SxProps, type Theme } from "@mui/material";

export default function FileDrop({ onFile, accept = "image/", disabled, children, sx, testId }: {
  onFile: (f: File) => void;
  /** MIME prefix or file extensions (e.g. "image/" or ".xlsx") */
  accept?: string;
  disabled?: boolean;
  children: React.ReactNode;
  sx?: SxProps<Theme>;
  testId?: string;
}) {
  const t = useTranslations("common");
  const [over, setOver] = useState(false);
  const ok = (f: File) => accept.split(",").some((a) => (a.startsWith(".") ? f.name.toLowerCase().endsWith(a.trim()) : f.type.startsWith(a.trim())));
  const take = (files: FileList | null | undefined) => {
    const f = files && Array.from(files).find(ok);
    if (f && !disabled) onFile(f);
    return !!f;
  };
  // document-wide paste (Ctrl+V / Cmd+V) for the topmost zone; latest props via ref
  const takeRef = useRef(take);
  takeRef.current = take;
  useEffect(() => {
    if (disabled) return;
    const id = Symbol("filedrop");
    pasteStack.push(id);
    const onPaste = (e: ClipboardEvent) => {
      if (pasteStack[pasteStack.length - 1] !== id || e.defaultPrevented) return;
      if (takeRef.current(e.clipboardData?.files)) e.preventDefault(); // only files – text pastes into inputs stay untouched
    };
    document.addEventListener("paste", onPaste);
    return () => {
      document.removeEventListener("paste", onPaste);
      const i = pasteStack.indexOf(id);
      if (i >= 0) pasteStack.splice(i, 1);
    };
  }, [disabled]);
  return (
    <Box data-testid={testId}
      onDragOver={(e) => { if (disabled) return; e.preventDefault(); e.dataTransfer.dropEffect = "copy"; setOver(true); }}
      onDragLeave={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node)) setOver(false); }}
      onDrop={(e) => { e.preventDefault(); setOver(false); take(e.dataTransfer.files); }}
      sx={{ position: "relative", borderRadius: 3, outline: over ? "2px dashed" : "2px dashed transparent", outlineColor: over ? "primary.main" : "transparent",
        outlineOffset: 4, transition: "outline-color .15s", ...sx }}>
      {children}
      {over && (
        <Box sx={{ position: "absolute", inset: 0, borderRadius: 3, bgcolor: "rgba(var(--mui-palette-primary-mainChannel) / 0.08)", display: "grid",
          placeItems: "center", pointerEvents: "none", fontWeight: 700, color: "primary.main" }}>
          {t("dropHere")}
        </Box>
      )}
    </Box>
  );
}
