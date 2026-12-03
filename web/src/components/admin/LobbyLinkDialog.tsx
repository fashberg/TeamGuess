"use client";
// Admin: lobby screen link (kiosk dashboard /<slug>/dashboard/?authcode=…). The code is stored only as a hash, so the
// full link is shown once, right after creating/rotating; afterwards only its status (active since, last fetched).
import { useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Button, CircularProgress, Dialog, DialogActions, DialogContent, DialogTitle, Stack, Typography } from "@mui/material";
import ContentCopyRoundedIcon from "@mui/icons-material/ContentCopyRounded";
import AutorenewRoundedIcon from "@mui/icons-material/AutorenewRounded";
import DeleteOutlineRoundedIcon from "@mui/icons-material/DeleteOutlineRounded";
import OpenInNewRoundedIcon from "@mui/icons-material/OpenInNewRounded";
import EditionMessages from "@/components/EditionMessages";
import { useCreateLobbyLinkMutation, useDeleteLobbyLinkMutation, useLobbyLinkQuery } from "@/lib/lobbyApi";
import { useErrorMessage } from "@/lib/useSafe";

export default function LobbyLinkDialog({ tenantId, tenantName, family, onClose }: {
  tenantId: string; tenantName: string; family: boolean; onClose: () => void;
}) {
  return (
    <EditionMessages family={family}>
      <LobbyLinkDialogInner tenantId={tenantId} tenantName={tenantName} onClose={onClose} />
    </EditionMessages>
  );
}

function LobbyLinkDialogInner({ tenantId, tenantName, onClose }: { tenantId: string; tenantName: string; onClose: () => void }) {
  const t = useTranslations("lobbyLink");
  const tc = useTranslations("common");
  const locale = useLocale();
  const errMsg = useErrorMessage();
  const { data, isLoading, error } = useLobbyLinkQuery(tenantId);
  const [create, createState] = useCreateLobbyLinkMutation();
  const [del, delState] = useDeleteLobbyLinkMutation();
  const [link, setLink] = useState<string | null>(null); // only known right after creating/rotating
  const [confirm, setConfirm] = useState<"rotate" | "revoke" | null>(null);
  const [copied, setCopied] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const busy = createState.isLoading || delState.isLoading;
  const fmt = (iso?: string | null) => (iso ? new Date(iso).toLocaleString(locale, { dateStyle: "medium", timeStyle: "short" }) : "");

  const doCreate = async () => {
    setErr(null); setConfirm(null); setCopied(false);
    try { setLink((await create(tenantId).unwrap()).link ?? null); } catch (e) { setErr(errMsg(e)); }
  };
  const doDelete = async () => {
    setErr(null); setConfirm(null);
    try { await del(tenantId).unwrap(); setLink(null); } catch (e) { setErr(errMsg(e)); }
  };

  return (
    <Dialog open onClose={onClose} fullWidth maxWidth="sm" data-testid="lobby-link-dialog">
      <DialogTitle>{t("title", { tenant: tenantName })}</DialogTitle>
      <DialogContent>
        <Stack spacing={2}>
          <Typography variant="body2" color="text.secondary">{t("hint")}</Typography>
          {isLoading && <CircularProgress />}
          {error && <Alert severity="error">{errMsg(error)}</Alert>}
          {data && !data.active && (
            <Button variant="contained" sx={{ alignSelf: "flex-start" }} disabled={busy} data-testid="lobby-link-create" onClick={() => void doCreate()}>
              {t("create")}
            </Button>
          )}
          {data?.active && (
            <>
              <Typography variant="body2" data-testid="lobby-link-status">
                {t("activeSince", { date: fmt(data.createdAt) })} · {data.lastUsedAt ? t("lastUsed", { date: fmt(data.lastUsedAt) }) : t("neverUsed")}
              </Typography>
              {link ? (
                <>
                  <Alert severity="warning">{t("onlyNow")}</Alert>
                  <Box sx={{ p: 1.5, borderRadius: 1, bgcolor: "action.hover", fontFamily: "monospace", fontSize: 13, wordBreak: "break-all" }}
                    data-testid="lobby-link-url">{link}</Box>
                  <Stack direction="row" sx={{ flexWrap: "wrap", gap: 1 }}>
                    <Button variant="contained" startIcon={<ContentCopyRoundedIcon />} data-testid="lobby-link-copy"
                      onClick={() => { void navigator.clipboard?.writeText(link); setCopied(true); }}>{copied ? t("copied") : t("copy")}</Button>
                    <Button variant="outlined" startIcon={<OpenInNewRoundedIcon />} href={link} target="_blank" rel="noopener noreferrer"
                      data-testid="lobby-link-preview">{t("preview")}</Button>
                  </Stack>
                </>
              ) : <Typography variant="body2" color="text.secondary">{t("lost")}</Typography>}
              <Stack direction="row" sx={{ flexWrap: "wrap", gap: 1 }}>
                <Button variant="outlined" startIcon={<AutorenewRoundedIcon />} disabled={busy} onClick={() => setConfirm("rotate")}
                  data-testid="lobby-link-rotate">{t("rotate")}</Button>
                <Button color="error" startIcon={<DeleteOutlineRoundedIcon />} disabled={busy} onClick={() => setConfirm("revoke")}
                  data-testid="lobby-link-revoke">{t("revoke")}</Button>
              </Stack>
            </>
          )}
          {confirm && (
            <Alert severity="warning" action={<>
              <Button color="inherit" size="small" onClick={() => setConfirm(null)}>{tc("cancel")}</Button>
              <Button color="inherit" size="small" data-testid="lobby-link-confirm"
                onClick={() => void (confirm === "revoke" ? doDelete() : doCreate())}>{t(confirm)}</Button>
            </>}>{t(`${confirm}Confirm`)}</Alert>
          )}
          {err && <Alert severity="error">{err}</Alert>}
        </Stack>
      </DialogContent>
      <DialogActions><Button onClick={onClose}>{tc("close")}</Button></DialogActions>
    </Dialog>
  );
}
