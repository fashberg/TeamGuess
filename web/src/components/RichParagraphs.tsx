"use client";
// Simple formatting for admin texts (e.g. privacy notice): blank line = new paragraph with spacing,
// paragraph start up to the first colon in bold ("Löschung: …"), **…** bold. No HTML – text nodes only.
import { Box, Typography } from "@mui/material";

function inline(text: string, keyBase: string) {
  return text.split(/(\*\*[^*]+\*\*)/g).map((part, i) =>
    part.startsWith("**") && part.endsWith("**") && part.length > 4
      ? <strong key={`${keyBase}-${i}`}>{part.slice(2, -2)}</strong>
      : <span key={`${keyBase}-${i}`}>{part}</span>);
}

export default function RichParagraphs({ text, skipHeading }: { text: string; skipHeading?: string }) {
  let paras = text.replace(/\r\n/g, "\n").split(/\n\s*\n/).map((p) => p.trim()).filter(Boolean);
  // First line = card heading (e.g. "Datenschutz") → don't show it twice
  if (skipHeading && paras[0] && paras[0].replace(/\*/g, "").trim().toLowerCase() === skipHeading.toLowerCase()) paras = paras.slice(1);
  return (
    <Box>
      {paras.map((p, i) => {
        const plain = p.replace(/^\*\*([^*]+)\*\*/, "$1"); // start already marked bold
        const m = plain.match(/^([^:\n]{2,60}):\s+([\s\S]*)$/); // "Label: rest" → label bold (not for "Kolleg:innen")
        return (
          <Typography key={i} sx={{ whiteSpace: "pre-line", overflowWrap: "anywhere", mb: i < paras.length - 1 ? 1.75 : 0 }}>
            {m ? <><strong>{m[1].replace(/\*/g, "")}:</strong> {inline(m[2], `p${i}`)}</> : inline(p, `p${i}`)}
          </Typography>
        );
      })}
    </Box>
  );
}
