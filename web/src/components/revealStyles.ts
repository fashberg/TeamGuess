import type { SxProps, Theme } from "@mui/material";

// Yellow highlight marker for the fact a question asked about – readable in light and dark mode and independent
// of the skin's palette (result sheet pills, family fact lines).
export const revealHlSx: SxProps<Theme> = [
  { bgcolor: "#fff4c2", color: "#5b4300", border: "2px solid #f5c518" },
  (theme) => theme.applyStyles("dark", { bgcolor: "#4a3b00", color: "#ffe68a" }),
];
