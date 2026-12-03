"use client";
// Admin: edit a person's profile in a manual tenant (master data, photo, send login email).
import GuardedDialog from "@/components/GuardedDialog";
import { useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, Box, Button, CircularProgress, DialogContent, DialogTitle, Divider, IconButton, Stack, Typography } from "@mui/material";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import ForwardToInboxRoundedIcon from "@mui/icons-material/ForwardToInboxRounded";
import { errorCode } from "@/lib/api";
import {
  useAdminDeleteUserPhotoMutation, useAdminPutUserPhotoMutation, useAdminPutUserProfileMutation, useAdminSendResetMutation, useAdminUserProfileQuery,
} from "@/lib/manualApi";
import { useErrorMessage } from "@/lib/useSafe";
import ProfileForm, { PhotoEditor, usePhotoError } from "@/components/ProfileForm";

export default function UserProfileDialog({ tenant, user, onClose }: { tenant?: string; user: { id: string; name: string }; onClose: () => void }) {
  const t = useTranslations("profileEdit");
  const tc = useTranslations("common");
  const errMsg = useErrorMessage();
  const photoErr = usePhotoError();
  const { data, error, isLoading } = useAdminUserProfileQuery({ tenant, id: user.id });
  const [put] = useAdminPutUserProfileMutation();
  const [putPhoto] = useAdminPutUserPhotoMutation();
  const [delPhoto] = useAdminDeleteUserPhotoMutation();
  const [sendReset, resetState] = useAdminSendResetMutation();
  const [info, setInfo] = useState<{ ok: boolean; text: string } | null>(null);

  const reset = async () => {
    setInfo(null);
    try {
      const r = await sendReset({ tenant, id: user.id }).unwrap();
      setInfo({ ok: true, text: t("resetSent", { email: r.email, min: Math.round(r.expiresIn / 60) }) });
    } catch (e) {
      const c = errorCode(e);
      setInfo({ ok: false, text: c && t.has(`errors.${c}`) ? t(`errors.${c}`) : errMsg(e) });
    }
  };

  return (
    <GuardedDialog open onClose={onClose} fullWidth maxWidth="sm" data-testid="user-profile-dialog">
      <DialogTitle sx={{ display: "flex", alignItems: "center" }}>
        <Box sx={{ flex: 1 }}>{t("adminTitle", { name: user.name })}</Box>
        <IconButton onClick={onClose} aria-label={tc("close")}><CloseRoundedIcon /></IconButton>
      </DialogTitle>
      <DialogContent>
        {isLoading && <CircularProgress />}
        {error && <Alert severity="error">{(() => { const c = errorCode(error); return c && t.has(`errors.${c}`) ? t(`errors.${c}`) : errMsg(error); })()}</Alert>}
        {data && (
          <Stack spacing={2.5} sx={{ mt: 1 }}>
            <PhotoEditor name={user.name} photo={data.profile.photo} cropTarget={{ base: `/admin/users/${user.id}/photo`, tenant }}
              onUpload={async (b) => { try { await putPhoto({ tenant, id: user.id, photo: b }).unwrap(); } catch (e) { throw photoErr(e); } }}
              onDelete={async () => { try { await delPhoto({ tenant, id: user.id }).unwrap(); } catch (e) { throw photoErr(e); } }} />
            <Divider />
            <ProfileForm key={data.profile.email} profile={data.profile} admin tenant={tenant} submitLabel={tc("save")}
              onSubmit={async (body) => { await put({ tenant, id: user.id, body }).unwrap(); onClose(); }} />
            <Divider />
            <Box>
              <Typography variant="subtitle2">{t("loginTitle")}</Typography>
              <Typography variant="body2" color="text.secondary" sx={{ mb: 1 }}>{t("loginHint")}</Typography>
              <Button variant="outlined" startIcon={resetState.isLoading ? <CircularProgress size={16} /> : <ForwardToInboxRoundedIcon />}
                onClick={reset} disabled={resetState.isLoading} data-testid="send-reset">{t("sendReset")}</Button>
              {info && <Alert severity={info.ok ? "success" : "error"} sx={{ mt: 1 }} data-testid="send-reset-result">{info.text}</Alert>}
            </Box>
          </Stack>
        )}
      </DialogContent>
    </GuardedDialog>
  );
}
