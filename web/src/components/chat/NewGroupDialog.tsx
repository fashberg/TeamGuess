"use client";
// "Neue Gruppe": 1. pick members (GroupPeoplePicker) → 2. name + optional picture (PhotoCropper: crop/zoom) →
// POST /api/chat/groups, then PUT …/group/photo → onCreated(conversationId).
import { useEffect, useState } from "react";
import { useTranslations } from "next-intl";
import {
  Alert, Avatar, Box, Button, CircularProgress, DialogActions, DialogContent, DialogTitle, IconButton, Stack, TextField, useMediaQuery, type Theme,
} from "@mui/material";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import AddAPhotoRoundedIcon from "@mui/icons-material/AddAPhotoRounded";
import { errorCode } from "@/lib/api";
import { photoForm, type UploadPhoto } from "@/lib/photoApi";
import { useCreateChatGroupMutation, useSetChatGroupPhotoMutation, type ChatMember } from "@/lib/chatApi";
import GuardedDialog from "@/components/GuardedDialog";
import PhotoCropper from "@/components/PhotoCropper";
import PersonAvatar from "@/components/PersonAvatar";
import GroupPeoplePicker from "./GroupPeoplePicker";

export const GROUP_TITLE_MAX = 60;

/** Translated message of a group endpoint error. */
export function useGroupError() {
  const t = useTranslations("chat.groups.errors");
  return (e: unknown) => {
    const c = errorCode(e);
    return c && t.has(c) ? t(c) : t("generic");
  };
}

export default function NewGroupDialog({ open, onClose, onCreated }: { open: boolean; onClose: () => void; onCreated: (id: string) => void }) {
  const t = useTranslations("chat");
  const phone = useMediaQuery((th: Theme) => th.breakpoints.down("sm"));
  const [step, setStep] = useState<"members" | "details">("members");
  const [members, setMembers] = useState<ChatMember[]>([]);
  const [title, setTitle] = useState("");
  const [photo, setPhoto] = useState<UploadPhoto | null>(null);
  const [preview, setPreview] = useState<string | null>(null);
  const [cropOpen, setCropOpen] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [create, createState] = useCreateChatGroupMutation();
  const [setGroupPhoto, photoState] = useSetChatGroupPhotoMutation();
  const groupError = useGroupError();
  const busy = createState.isLoading || photoState.isLoading;

  useEffect(() => {
    if (!open) { setStep("members"); setMembers([]); setTitle(""); setPhoto(null); setErr(null); }
  }, [open]);
  useEffect(() => {
    if (!photo) { setPreview(null); return; }
    const url = URL.createObjectURL(photo.square);
    setPreview(url);
    return () => URL.revokeObjectURL(url);
  }, [photo]);

  const submit = async () => {
    setErr(null);
    try {
      const c = await create({ title: title.trim(), memberIds: members.map((m) => m.userId) }).unwrap();
      if (photo) {
        try { await setGroupPhoto({ id: c.id, body: photoForm(photo) }).unwrap(); } catch { /* the group exists – the picture can be set in the group info */ }
      }
      onClose();
      onCreated(c.id);
    } catch (e) {
      setErr(groupError(e));
    }
  };

  return (
    <GuardedDialog open={open} onClose={busy ? undefined : onClose} fullWidth maxWidth="xs" fullScreen={phone} data-testid="group-new-dialog"
      dirty={members.length > 0}>
      <DialogTitle sx={{ pr: 6 }}>
        {step === "members" ? t("groups.pickMembers") : t("groups.newGroup")}
        <IconButton aria-label={t("close")} onClick={onClose} disabled={busy} sx={{ position: "absolute", right: 8, top: 8 }}><CloseRoundedIcon /></IconButton>
      </DialogTitle>
      <DialogContent sx={{ px: 0, pb: 1 }}>
        {step === "members" ? (
          <GroupPeoplePicker selected={members} onChange={setMembers} open={open} />
        ) : (
          <Stack spacing={2} sx={{ px: 3, pt: 1, alignItems: "center" }}>
            {preview
              ? <Avatar src={preview} alt="" sx={{ width: 96, height: 96 }} data-testid="group-photo-preview" />
              : <PersonAvatar name={title.trim() || "?"} size={96} peek={false} />}
            <Stack direction="row" spacing={1}>
              <Button size="small" startIcon={<AddAPhotoRoundedIcon />} onClick={() => setCropOpen(true)} data-testid="group-photo-add">
                {photo ? t("groups.photoChange") : t("groups.photoAdd")}
              </Button>
              {photo && <Button size="small" color="inherit" onClick={() => setPhoto(null)}>{t("groups.photoRemove")}</Button>}
            </Stack>
            <TextField fullWidth autoFocus label={t("groups.nameLabel")} value={title}
              onChange={(e) => setTitle(e.target.value.slice(0, GROUP_TITLE_MAX))}
              onKeyDown={(e) => { if (e.key === "Enter" && title.trim() && !busy) void submit(); }}
              slotProps={{ htmlInput: { maxLength: GROUP_TITLE_MAX, "data-testid": "group-name" } }}
              helperText={t("groups.members", { count: members.length + 1 })} />
            {err && <Alert severity="error" sx={{ width: "100%" }} data-testid="group-error">{err}</Alert>}
          </Stack>
        )}
      </DialogContent>
      <DialogActions>
        {step === "details" && <Button onClick={() => setStep("members")} disabled={busy}>{t("groups.back")}</Button>}
        <Box sx={{ flex: 1 }} />
        {step === "members" ? (
          <Button variant="contained" disabled={members.length === 0} onClick={() => setStep("details")} data-testid="group-next">
            {t("groups.next")}{members.length > 0 ? ` (${members.length})` : ""}
          </Button>
        ) : (
          <Button variant="contained" disabled={!title.trim() || busy} onClick={() => void submit()} data-testid="group-create"
            startIcon={busy ? <CircularProgress size={16} color="inherit" /> : undefined}>
            {t("groups.create")}
          </Button>
        )}
      </DialogActions>
      <PhotoCropper open={cropOpen} onClose={() => setCropOpen(false)} onSave={async (p) => { setPhoto(p); }} />
    </GuardedDialog>
  );
}
