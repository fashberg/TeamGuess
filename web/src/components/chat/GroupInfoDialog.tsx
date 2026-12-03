"use client";
// Group info (opened from the group conversation header): picture and name (moderators: change), members with roles
// (moderators: add with the history question, appoint/withdraw moderators – max. 4 –, remove), leave the group.
import { useEffect, useState } from "react";
import { useTranslations } from "next-intl";
import {
  Alert, Box, Button, Chip, CircularProgress, Dialog, DialogActions, DialogContent, DialogTitle, Divider, FormControlLabel, IconButton,
  List, ListItem, ListItemAvatar, ListItemText, Menu, MenuItem, Radio, RadioGroup, Stack, TextField, Typography, useMediaQuery, type Theme,
} from "@mui/material";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import EditRoundedIcon from "@mui/icons-material/EditRounded";
import GroupAddRoundedIcon from "@mui/icons-material/GroupAddRounded";
import MoreVertRoundedIcon from "@mui/icons-material/MoreVertRounded";
import LogoutRoundedIcon from "@mui/icons-material/LogoutRounded";
import AddAPhotoRoundedIcon from "@mui/icons-material/AddAPhotoRounded";
import { photoForm } from "@/lib/photoApi";
import {
  useAddChatGroupMembersMutation, useChatGroupInfoQuery, useDeleteChatGroupPhotoMutation, useLeaveChatGroupMutation,
  useRemoveChatGroupMemberMutation, useRenameChatGroupMutation, useSetChatGroupModeratorMutation, useSetChatGroupPhotoMutation,
  type ChatGroupInfo, type ChatGroupMember, type ChatHistory, type ChatMember,
} from "@/lib/chatApi";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import PersonAvatar from "@/components/PersonAvatar";
import KidsBadge from "@/components/KidsBadge";
import ConfirmDialog from "@/components/ConfirmDialog";
import PhotoCropper from "@/components/PhotoCropper";
import GroupPeoplePicker from "./GroupPeoplePicker";
import { GROUP_TITLE_MAX, useGroupError } from "./NewGroupDialog";

export default function GroupInfoDialog({ conversationId, open, onClose, onLeft }: {
  conversationId: string; open: boolean; onClose: () => void; onLeft: () => void;
}) {
  const t = useTranslations("chat");
  const phone = useMediaQuery((th: Theme) => th.breakpoints.down("sm"));
  const dispatch = useAppDispatch();
  const groupError = useGroupError();
  const { data: info, isLoading, isError } = useChatGroupInfoQuery(conversationId, { skip: !open, refetchOnMountOrArgChange: true });
  const [rename, renameState] = useRenameChatGroupMutation();
  const [setPhoto] = useSetChatGroupPhotoMutation();
  const [deletePhoto] = useDeleteChatGroupPhotoMutation();
  const [setModerator] = useSetChatGroupModeratorMutation();
  const [removeMember] = useRemoveChatGroupMemberMutation();
  const [leave] = useLeaveChatGroupMutation();
  const [editing, setEditing] = useState(false);
  const [title, setTitle] = useState("");
  const [cropOpen, setCropOpen] = useState(false);
  const [addOpen, setAddOpen] = useState(false);
  const [menu, setMenu] = useState<{ el: HTMLElement; m: ChatGroupMember } | null>(null);
  const [confirmRemove, setConfirmRemove] = useState<ChatGroupMember | null>(null);
  const [confirmLeave, setConfirmLeave] = useState(false);
  useEffect(() => { if (!open) { setEditing(false); setMenu(null); } }, [open]);

  const fail = (e: unknown) => dispatch(pushToast({ message: groupError(e), severity: "error" }));
  const mod = info?.role === "moderator";
  const mods = info?.members.filter((m) => m.role === "moderator").length ?? 0;
  const me = info?.members.find((m) => m.me);

  const saveTitle = async () => {
    try { await rename({ id: conversationId, title: title.trim() }).unwrap(); setEditing(false); } catch (e) { fail(e); }
  };
  const leaveText = !info ? "" : info.members.length <= 1 ? t("groups.leaveLastMember")
    : me?.role === "moderator" && mods <= 1 ? t("groups.leaveLastModerator") : undefined;

  return (
    <Dialog open={open} onClose={onClose} fullWidth maxWidth="xs" fullScreen={phone} data-testid="group-info">
      <DialogTitle sx={{ pr: 6 }}>
        {t("groups.info")}
        <IconButton aria-label={t("close")} onClick={onClose} sx={{ position: "absolute", right: 8, top: 8 }} data-testid="group-info-close"><CloseRoundedIcon /></IconButton>
      </DialogTitle>
      <DialogContent sx={{ px: 0 }}>
        {isLoading && <Box sx={{ display: "grid", placeItems: "center", py: 4 }}><CircularProgress /></Box>}
        {isError && <Alert severity="info" sx={{ mx: 3 }}>{t("groups.left")}</Alert>}
        {info && (
          <Stack spacing={1.5}>
            <Stack spacing={1} sx={{ alignItems: "center", px: 3 }}>
              <PersonAvatar name={info.title ?? ""} photo={info.photo} size={96} zoom />
              {mod && (
                <Stack direction="row" spacing={1}>
                  <Button size="small" startIcon={<AddAPhotoRoundedIcon />} onClick={() => setCropOpen(true)} data-testid="group-photo-change">
                    {info.photo ? t("groups.photoChange") : t("groups.photoAdd")}
                  </Button>
                  {info.photo && (
                    <Button size="small" color="inherit" onClick={() => deletePhoto(conversationId).unwrap().catch(fail)}>{t("groups.photoRemove")}</Button>
                  )}
                </Stack>
              )}
              {editing ? (
                <Stack direction="row" spacing={1} sx={{ width: "100%", alignItems: "center" }}>
                  <TextField fullWidth size="small" autoFocus value={title} label={t("groups.nameLabel")}
                    onChange={(e) => setTitle(e.target.value.slice(0, GROUP_TITLE_MAX))}
                    onKeyDown={(e) => { if (e.key === "Enter" && title.trim()) void saveTitle(); if (e.key === "Escape") setEditing(false); }}
                    slotProps={{ htmlInput: { maxLength: GROUP_TITLE_MAX, "data-testid": "group-rename-input" } }} />
                  <Button variant="contained" size="small" disabled={!title.trim() || renameState.isLoading} onClick={() => void saveTitle()}
                    data-testid="group-rename-save">{t("groups.save")}</Button>
                </Stack>
              ) : (
                <Stack direction="row" spacing={0.5} sx={{ alignItems: "center", maxWidth: "100%" }}>
                  <Typography variant="h6" sx={{ fontWeight: 700, overflowWrap: "anywhere", textAlign: "center" }} data-testid="group-info-title">{info.title}</Typography>
                  {mod && (
                    <IconButton size="small" aria-label={t("groups.rename")} onClick={() => { setTitle(info.title ?? ""); setEditing(true); }} data-testid="group-rename">
                      <EditRoundedIcon fontSize="small" />
                    </IconButton>
                  )}
                </Stack>
              )}
              <Typography variant="body2" color="text.secondary">{t("groups.members", { count: info.members.length })}</Typography>
            </Stack>
            <Divider />
            {mod && (
              <Box sx={{ px: 2 }}>
                <Button startIcon={<GroupAddRoundedIcon />} onClick={() => setAddOpen(true)} disabled={info.members.length >= info.maxMembers}
                  data-testid="group-add-members">{t("groups.addMembers")}</Button>
              </Box>
            )}
            <List dense disablePadding data-testid="group-members">
              {info.members.map((m) => {
                const canAct = mod && (!m.me || (m.role === "moderator" && mods > 1));
                return (
                  <ListItem key={m.userId} data-testid="group-member" data-role={m.role}
                    secondaryAction={canAct ? (
                      <IconButton edge="end" aria-label={t("groups.memberActions", { name: m.name })} onClick={(e) => setMenu({ el: e.currentTarget, m })}
                        data-testid="group-member-menu"><MoreVertRoundedIcon /></IconButton>
                    ) : undefined}>
                    <ListItemAvatar sx={{ minWidth: 52 }}><PersonAvatar name={m.name} photo={m.photo} size={40} /></ListItemAvatar>
                    <ListItemText primary={<>{m.me ? t("groups.you") : m.name}<KidsBadge kids={m.kids} /></>}
                      secondary={m.role === "moderator" ? <Chip component="span" size="small" label={t("groups.moderator")} sx={{ mt: 0.25 }} /> : undefined}
                      slotProps={{ secondary: { component: "span" } }} />
                  </ListItem>
                );
              })}
            </List>
            {mod && <Typography variant="caption" color="text.secondary" sx={{ px: 3 }}>{t("groups.moderatorHint")}</Typography>}
            <Divider />
            <Box sx={{ px: 2 }}>
              <Button color="error" startIcon={<LogoutRoundedIcon />} onClick={() => setConfirmLeave(true)} data-testid="group-leave">{t("groups.leave")}</Button>
            </Box>
          </Stack>
        )}
      </DialogContent>
      <Menu anchorEl={menu?.el} open={!!menu} onClose={() => setMenu(null)}>
        {menu && menu.m.role === "member" && (
          <MenuItem disabled={mods >= (info?.maxModerators ?? 4)} data-testid="group-make-moderator"
            onClick={() => { const m = menu.m; setMenu(null); setModerator({ id: conversationId, userId: m.userId, moderator: true }).unwrap().catch(fail); }}>
            {t("groups.makeModerator")}
          </MenuItem>
        )}
        {menu && menu.m.role === "member" && mods >= (info?.maxModerators ?? 4) && (
          <Typography variant="caption" color="text.secondary" sx={{ display: "block", px: 2, pb: 1, maxWidth: 260 }}>
            {t("groups.moderatorLimit", { max: info?.maxModerators ?? 4 })}
          </Typography>
        )}
        {menu && menu.m.role === "moderator" && (
          <MenuItem disabled={mods <= 1} data-testid="group-remove-moderator"
            onClick={() => { const m = menu.m; setMenu(null); setModerator({ id: conversationId, userId: m.userId, moderator: false }).unwrap().catch(fail); }}>
            {t("groups.removeModerator")}
          </MenuItem>
        )}
        {menu && !menu.m.me && (
          <MenuItem sx={{ color: "error.main" }} data-testid="group-remove-member" onClick={() => { setConfirmRemove(menu.m); setMenu(null); }}>
            {t("groups.remove")}
          </MenuItem>
        )}
      </Menu>
      <ConfirmDialog open={!!confirmRemove} title={t("groups.removeConfirm", { name: confirmRemove?.name ?? "" })} confirmLabel={t("groups.remove")}
        onClose={() => setConfirmRemove(null)}
        onConfirm={async () => { if (confirmRemove) await removeMember({ id: conversationId, userId: confirmRemove.userId }).unwrap().catch(fail); }} />
      <ConfirmDialog open={confirmLeave} title={t("groups.leaveConfirm", { name: info?.title ?? "" })} text={leaveText} confirmLabel={t("groups.leave")}
        onClose={() => setConfirmLeave(false)}
        onConfirm={async () => {
          try {
            const r = await leave(conversationId).unwrap();
            dispatch(pushToast({ message: r.deleted ? t("groups.deleted") : t("groups.left"), severity: "info" }));
            onClose();
            onLeft();
          } catch (e) { fail(e); }
        }} />
      <PhotoCropper open={cropOpen} onClose={() => setCropOpen(false)}
        onSave={async (p) => {
          try { await setPhoto({ id: conversationId, body: photoForm(p) }).unwrap(); } catch (e) { throw new Error(groupError(e)); }
        }} />
      {info && <AddMembersDialog open={addOpen} onClose={() => setAddOpen(false)} info={info} />}
    </Dialog>
  );
}

/** Pick people → (group with messages) how much history they see → POST …/members. */
function AddMembersDialog({ open, onClose, info }: { open: boolean; onClose: () => void; info: ChatGroupInfo }) {
  const t = useTranslations("chat");
  const phone = useMediaQuery((th: Theme) => th.breakpoints.down("sm"));
  const dispatch = useAppDispatch();
  const groupError = useGroupError();
  const [picked, setPicked] = useState<ChatMember[]>([]);
  const [step, setStep] = useState<"pick" | "history">("pick");
  const [history, setHistory] = useState<"none" | "days" | "all">("none");
  const [days, setDays] = useState("7");
  const [add, addState] = useAddChatGroupMembersMutation();
  useEffect(() => { if (!open) { setPicked([]); setStep("pick"); setHistory("none"); setDays("7"); } }, [open]);
  const dayCount = Math.min(365, Math.max(1, Number.parseInt(days, 10) || 0));

  const submit = async () => {
    const h: ChatHistory = history === "days" ? { history: "days", days: dayCount } : { history };
    try {
      await add({ id: info.id, userIds: picked.map((p) => p.userId), ...h }).unwrap();
      onClose();
    } catch (e) {
      dispatch(pushToast({ message: groupError(e), severity: "error" }));
    }
  };
  const next = () => (info.hasMessages ? setStep("history") : void submit());

  return (
    <Dialog open={open} onClose={addState.isLoading ? undefined : onClose} fullWidth maxWidth="xs" fullScreen={phone} data-testid="group-add-dialog">
      <DialogTitle>{step === "pick" ? t("groups.addMembers") : t("groups.historyTitle")}</DialogTitle>
      <DialogContent sx={{ px: step === "pick" ? 0 : 3 }}>
        {step === "pick" ? (
          <GroupPeoplePicker selected={picked} onChange={setPicked} conversation={info.id} open={open} />
        ) : (
          <Stack spacing={1}>
            <Typography variant="body2" color="text.secondary">{t("groups.historyText")}</Typography>
            <RadioGroup value={history} onChange={(e) => setHistory(e.target.value as typeof history)} data-testid="group-history">
              <FormControlLabel value="none" control={<Radio />} label={t("groups.historyNone")} data-testid="group-history-none" />
              <FormControlLabel value="days" control={<Radio />} label={t("groups.historyDays")} data-testid="group-history-days" />
              {history === "days" && (
                <TextField size="small" type="number" label={t("groups.historyDaysLabel")} value={days} onChange={(e) => setDays(e.target.value)}
                  sx={{ ml: 4, maxWidth: 160 }} slotProps={{ htmlInput: { min: 1, max: 365, "data-testid": "group-history-days-input" } }} />
              )}
              <FormControlLabel value="all" control={<Radio />} label={t("groups.historyAll")} data-testid="group-history-all" />
            </RadioGroup>
          </Stack>
        )}
      </DialogContent>
      <DialogActions>
        <Button onClick={step === "history" ? () => setStep("pick") : onClose} disabled={addState.isLoading}>
          {step === "history" ? t("groups.back") : t("groups.cancel")}
        </Button>
        <Button variant="contained" disabled={picked.length === 0 || addState.isLoading} data-testid="group-add-submit"
          onClick={step === "pick" ? next : () => void submit()}
          startIcon={addState.isLoading ? <CircularProgress size={16} color="inherit" /> : undefined}>
          {step === "pick" && info.hasMessages ? t("groups.next") : t("groups.add")}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
