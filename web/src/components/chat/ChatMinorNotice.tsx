"use client";
// Family players under 14: no chat list/conversations – only the short chat on the 1:1 duel result screen.
import { useTranslations } from "next-intl";
import { Box, Card, CardContent, Typography } from "@mui/material";

export default function ChatMinorNotice() {
  const t = useTranslations("chat");
  return (
    <Card data-testid="chat-minor">
      <CardContent sx={{ textAlign: "center", py: 4 }}>
        <Box component="span" role="img" aria-hidden sx={{ fontSize: 56, lineHeight: 1, display: "block", mb: 1.5 }}>🧸</Box>
        <Typography variant="h6" sx={{ mb: 1 }}>{t("title")}</Typography>
        <Typography color="text.secondary">{t("minorText")}</Typography>
      </CardContent>
    </Card>
  );
}
