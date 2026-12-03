"use client";
// "New chat": person search (debounced, /api/chat/people) → POST /api/chat/direct → onOpened(conversationId).
import { thinScrollbar } from "@/theme";
import { useEffect, useState } from "react";
import { useTranslations } from "next-intl";
import {
  Box, CircularProgress, Dialog, DialogContent, DialogTitle, IconButton, InputAdornment, List, ListItemAvatar,
  ListItemButton, ListItemText, TextField, Typography,
} from "@mui/material";
import SearchRoundedIcon from "@mui/icons-material/SearchRounded";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import { errorCode } from "@/lib/api";
import { useChatDirectMutation, useChatPeopleQuery } from "@/lib/chatApi";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import PersonAvatar from "@/components/PersonAvatar";
import KidsBadge from "@/components/KidsBadge";

/** Person search → POST /api/chat/direct → onOpened(conversationId). */
export default function NewChatDialog({ open, onClose, onOpened }: { open: boolean; onClose: () => void; onOpened: (id: string) => void }) {
  const t = useTranslations("chat");
  const dispatch = useAppDispatch();
  const [q, setQ] = useState("");
  const [debounced, setDebounced] = useState("");
  useEffect(() => {
    const id = setTimeout(() => setDebounced(q.trim()), 300);
    return () => clearTimeout(id);
  }, [q]);
  useEffect(() => { if (!open) { setQ(""); setDebounced(""); } }, [open]);
  const { data: people, isFetching } = useChatPeopleQuery(debounced, { skip: !open });
  const [direct, directState] = useChatDirectMutation();
  const pick = async (userId: string) => {
    try {
      const c = await direct(userId).unwrap();
      onClose();
      onOpened(c.id);
    } catch (e) {
      dispatch(pushToast({ message: t(errorCode(e) === "chat_not_available" ? "errors.notAvailable" : "errors.open"), severity: "error" }));
    }
  };
  return (
    <Dialog open={open} onClose={onClose} fullWidth maxWidth="xs" data-testid="chat-new-dialog"
      slotProps={{ paper: { sx: { alignSelf: "flex-start", mt: "10vh" } } }}>
      <DialogTitle sx={{ pr: 6 }}>
        {t("newChat")}
        <IconButton aria-label={t("close")} onClick={onClose} sx={{ position: "absolute", right: 8, top: 8 }}><CloseRoundedIcon /></IconButton>
      </DialogTitle>
      <DialogContent sx={{ px: 0, pb: 1 }}>
        <Box sx={{ px: 3, pb: 1 }}>
          <TextField autoFocus fullWidth size="small" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("searchPeople")}
            slotProps={{
              htmlInput: { "data-testid": "chat-people-search" },
              input: { startAdornment: <InputAdornment position="start"><SearchRoundedIcon fontSize="small" /></InputAdornment>,
                endAdornment: isFetching ? <InputAdornment position="end"><CircularProgress size={16} /></InputAdornment> : undefined },
            }} />
        </Box>
        <List dense sx={{ ...thinScrollbar, maxHeight: "50vh", overflowY: "auto" }}>
          {people?.map((p) => (
            <ListItemButton key={p.userId} onClick={() => void pick(p.userId)} disabled={directState.isLoading} data-testid="chat-person">
              <ListItemAvatar sx={{ minWidth: 48 }}><PersonAvatar name={p.name} photo={p.photo} size={36} peek={false} /></ListItemAvatar>
              <ListItemText primary={<>{p.name}<KidsBadge kids={p.kids} /></>} />
            </ListItemButton>
          ))}
          {people && people.length === 0 && !isFetching && (
            <Typography color="text.secondary" variant="body2" sx={{ px: 3, py: 2 }} data-testid="chat-people-empty">
              {debounced ? t("noPeopleFound") : t("noPeople")}
            </Typography>
          )}
        </List>
      </DialogContent>
    </Dialog>
  );
}
