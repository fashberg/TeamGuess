"use client";
// Settings → "Verbundene KI-Assistenten" (family members, company staff – lib/mcp.ts): the MCP URL to add in Claude & co. and the active
// connections with revoke (backend: internal/api/oauth.go). Hidden where MCP isn't available.
import { useState } from "react";
import { useFormatter, useTranslations } from "next-intl";
import { Box, Button, Card, CardContent, IconButton, List, ListItem, ListItemText, Stack, TextField, Tooltip, Typography } from "@mui/material";
import ContentCopyRoundedIcon from "@mui/icons-material/ContentCopyRounded";
import { useAiConnectionsQuery, useRevokeAIConnectionMutation } from "@/lib/aiConnectionsApi";

export default function AiConnections() {
  const t = useTranslations("settings");
  const format = useFormatter();
  const { data } = useAiConnectionsQuery();
  const [revoke, { isLoading: revoking }] = useRevokeAIConnectionMutation();
  const [copied, setCopied] = useState(false);
  if (!data?.available || !data.mcpUrl) return null;
  const url = data.mcpUrl;
  const copy = () => {
    navigator.clipboard?.writeText(url).then(() => { setCopied(true); setTimeout(() => setCopied(false), 2000); }).catch(() => undefined);
  };
  const date = (s: string) => format.dateTime(new Date(s), { dateStyle: "medium" });

  return (
    <Card id="ai-assistants" sx={{ scrollMarginTop: 80 }} data-testid="ai-connections">
      <CardContent>
        <Stack spacing={1.5}>
          <Typography variant="h6">{t("aiTitle")}</Typography>
          <Typography variant="body2" color="text.secondary">{t("aiHint")}</Typography>
          <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
            <TextField size="small" fullWidth value={url} slotProps={{ htmlInput: { readOnly: true, "data-testid": "ai-mcp-url" } }}
              onFocus={(e) => e.target.select()} />
            <Tooltip title={copied ? t("aiCopied") : t("aiCopy")}>
              <IconButton onClick={copy} aria-label={t("aiCopy")}><ContentCopyRoundedIcon /></IconButton>
            </Tooltip>
          </Stack>
          <Typography variant="caption" color="text.secondary" component="div" sx={{ wordBreak: "break-word" }}>
            {t("aiClaudeCode")} <Box component="code" sx={{ fontSize: "0.85em" }}>claude mcp add --transport http teamguess {url}</Box>
          </Typography>
          {data.connections.length === 0 ? (
            <Typography variant="body2" color="text.secondary" data-testid="ai-none">{t("aiNone")}</Typography>
          ) : (
            <List dense disablePadding>
              {data.connections.map((c) => (
                <ListItem key={c.id} disableGutters data-testid="ai-connection"
                  secondaryAction={<Button size="small" color="error" disabled={revoking} onClick={() => revoke(c.id)}
                    data-testid="ai-revoke">{t("aiRevoke")}</Button>}>
                  <ListItemText primary={c.clientName}
                    secondary={[t("aiConnected", { date: date(c.createdAt) }), c.lastUsedAt ? t("aiLastUsed", { date: date(c.lastUsedAt) }) : null]
                      .filter(Boolean).join(" · ")} />
                </ListItem>
              ))}
            </List>
          )}
        </Stack>
      </CardContent>
    </Card>
  );
}
