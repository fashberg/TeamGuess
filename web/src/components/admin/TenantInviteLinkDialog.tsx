"use client";
// Admin: tenant-wide invite link (company-wide mail/Teams post). Unlocks like a personal invitation but never
// credits referral points. Regenerating revokes the old link.
import { useState } from "react";
import { useTranslations } from "next-intl";
import {
  Alert, Box, Button, CircularProgress, Dialog, DialogActions, DialogContent, DialogTitle, Stack, Typography,
} from "@mui/material";
import ContentCopyRoundedIcon from "@mui/icons-material/ContentCopyRounded";
import AutorenewRoundedIcon from "@mui/icons-material/AutorenewRounded";
import LinkOffRoundedIcon from "@mui/icons-material/LinkOffRounded";
import { useCreateInviteLinkMutation, useDeleteInviteLinkMutation, useInviteLinkQuery } from "@/lib/userDataApi";
import { useErrorMessage } from "@/lib/useSafe";

export default function TenantInviteLinkDialog({ tenantId, tenantName, onClose }: { tenantId: string; tenantName: string; onClose: () => void }) {
  const t = useTranslations("inviteLink");
  const tc = useTranslations("common");
  const errMsg = useErrorMessage();
  const { data, isLoading, error } = useInviteLinkQuery(tenantId);
  const [create, createState] = useCreateInviteLinkMutation();
  const [del, delState] = useDeleteInviteLinkMutation();
  const [confirm, setConfirm] = useState<"regenerate" | "revoke" | null>(null);
  const [copied, setCopied] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const run = async (fn: () => Promise<unknown>) => { setErr(null); setConfirm(null); try { await fn(); } catch (e) { setErr(errMsg(e)); } };
  const busy = createState.isLoading || delState.isLoading;

  return (
    <Dialog open onClose={onClose} fullWidth maxWidth="sm" data-testid="invite-link-dialog">
      <DialogTitle>{t("title", { tenant: tenantName })}</DialogTitle>
      <DialogContent>
        <Stack spacing={2}>
          <Typography variant="body2" color="text.secondary">{t("hint")}</Typography>
          {isLoading && <CircularProgress />}
          {error && <Alert severity="error">{errMsg(error)}</Alert>}
          {data && !data.link && (
            <Button variant="contained" sx={{ alignSelf: "flex-start" }} disabled={busy} data-testid="invite-link-create"
              onClick={() => run(() => create(tenantId).unwrap())}>{t("create")}</Button>
          )}
          {data?.link && (
            <>
              <Box sx={{ p: 1.5, borderRadius: 1, bgcolor: "action.hover", fontFamily: "monospace", fontSize: 13, wordBreak: "break-all" }}
                data-testid="invite-link-url">{data.link}</Box>
              <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", gap: 1, "& > *": { m: "0 !important" } }}>
                <Button variant="contained" startIcon={<ContentCopyRoundedIcon />} data-testid="invite-link-copy"
                  onClick={() => { void navigator.clipboard?.writeText(data.link!); setCopied(true); }}>{copied ? t("copied") : t("copy")}</Button>
                <Button variant="outlined" startIcon={<AutorenewRoundedIcon />} disabled={busy} onClick={() => setConfirm("regenerate")}
                  data-testid="invite-link-regenerate">{t("regenerate")}</Button>
                <Button color="error" startIcon={<LinkOffRoundedIcon />} disabled={busy} onClick={() => setConfirm("revoke")}
                  data-testid="invite-link-revoke">{t("revoke")}</Button>
              </Stack>
              {data.qr && <Box component="img" src={data.qr} alt="" sx={{ width: 180, height: 180, alignSelf: "center", borderRadius: 1, bgcolor: "#fff" }} />}
            </>
          )}
          {confirm && (
            <Alert severity="warning" action={<>
              <Button color="inherit" size="small" onClick={() => setConfirm(null)}>{tc("cancel")}</Button>
              <Button color="inherit" size="small" data-testid="invite-link-confirm"
                onClick={() => run(() => (confirm === "revoke" ? del(tenantId) : create(tenantId)).unwrap())}>{t(confirm)}</Button>
            </>}>{t(`${confirm}Confirm`)}</Alert>
          )}
          {err && <Alert severity="error">{err}</Alert>}
        </Stack>
      </DialogContent>
      <DialogActions><Button onClick={onClose}>{tc("close")}</Button></DialogActions>
    </Dialog>
  );
}
