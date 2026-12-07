"use client";
// Admin: lobby screen link (kiosk dashboard /<slug>/dashboard/?authcode=…). The code is stored only as a hash, so the
// full link is shown once, right after creating/rotating; afterwards only its status (active since, last fetched).
import { useEffect, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Button, CircularProgress, Dialog, DialogActions, DialogContent, DialogTitle, Divider, Stack, TextField, Typography } from "@mui/material";
import ContentCopyRoundedIcon from "@mui/icons-material/ContentCopyRounded";
import AutorenewRoundedIcon from "@mui/icons-material/AutorenewRounded";
import DeleteOutlineRoundedIcon from "@mui/icons-material/DeleteOutlineRounded";
import OpenInNewRoundedIcon from "@mui/icons-material/OpenInNewRounded";
import EditionMessages from "@/components/EditionMessages";
import { useCreateLobbyLinkMutation, useDeleteLobbyLinkMutation, useLobbyLinkQuery, useSetLobbyEmbedMutation } from "@/lib/lobbyApi";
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
          {data && <EmbedOriginField tenantId={tenantId} current={data.embedOrigin ?? ""} link={link} />}
        </Stack>
      </DialogContent>
      <DialogActions><Button onClick={onClose}>{tc("close")}</Button></DialogActions>
    </Dialog>
  );
}

/** Origin allowed to embed the dashboard in an iframe (frame-ancestors of /<slug>/dashboard); "" = none. */
function EmbedOriginField({ tenantId, current, link }: { tenantId: string; current: string; link: string | null }) {
  const t = useTranslations("lobbyLink");
  const errMsg = useErrorMessage();
  const [value, setValue] = useState(current);
  const [save, state] = useSetLobbyEmbedMutation();
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  useEffect(() => setValue(current), [current]);
  const doSave = async () => {
    setMsg(null);
    try {
      const r = await save({ tenantId, origin: value }).unwrap();
      setValue(r.embedOrigin); setMsg({ ok: true, text: t("embedSaved") });
    } catch (e) { setMsg({ ok: false, text: errMsg(e) }); }
  };
  const src = link ?? "https://…/dashboard/?authcode=…";
  return (
    <>
      <Divider />
      <Typography variant="subtitle2">{t("embedTitle")}</Typography>
      <Typography variant="body2" color="text.secondary">{t("embedHint")}</Typography>
      <Stack direction={{ xs: "column", sm: "row" }} sx={{ gap: 1, alignItems: { sm: "flex-start" } }}>
        <TextField size="small" fullWidth label={t("embedLabel")} placeholder={t("embedPlaceholder")} value={value}
          onChange={(e) => { setValue(e.target.value); setMsg(null); }} inputProps={{ "data-testid": "lobby-embed-origin", spellCheck: false }} />
        <Button variant="outlined" disabled={state.isLoading || value.trim() === current} onClick={() => void doSave()}
          data-testid="lobby-embed-save" sx={{ flex: "none" }}>{t("embedSave")}</Button>
      </Stack>
      {msg && <Alert severity={msg.ok ? "success" : "error"}>{msg.text}</Alert>}
      {current && (
        <>
          <Typography variant="body2" color="text.secondary">{t("embedSnippet")}</Typography>
          <Box sx={{ p: 1.5, borderRadius: 1, bgcolor: "action.hover", fontFamily: "monospace", fontSize: 12, wordBreak: "break-all" }}
            data-testid="lobby-embed-snippet">
            {`<iframe src="${src}" style="border:0;width:100%;aspect-ratio:9/16" allow="fullscreen" referrerpolicy="no-referrer"></iframe>`}
          </Box>
        </>
      )}
    </>
  );
}
