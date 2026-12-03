"use client";
// Multi-select person search for group chats (/api/chat/people?group=1): people under 14 and existing members are
// listed but not selectable (with a short reason). Used by "Neue Gruppe" and "Mitglieder hinzufügen".
import { thinScrollbar } from "@/theme";
import { useEffect, useState } from "react";
import { useTranslations } from "next-intl";
import {
  Box, Checkbox, Chip, CircularProgress, InputAdornment, List, ListItemAvatar, ListItemButton, ListItemText, TextField, Typography,
} from "@mui/material";
import SearchRoundedIcon from "@mui/icons-material/SearchRounded";
import { useChatGroupPeopleQuery, type ChatMember } from "@/lib/chatApi";
import PersonAvatar from "@/components/PersonAvatar";
import KidsBadge from "@/components/KidsBadge";

export default function GroupPeoplePicker({ selected, onChange, conversation, open = true }: {
  selected: ChatMember[]; onChange: (next: ChatMember[]) => void; conversation?: string; open?: boolean;
}) {
  const t = useTranslations("chat");
  const [q, setQ] = useState("");
  const [debounced, setDebounced] = useState("");
  useEffect(() => {
    const id = setTimeout(() => setDebounced(q.trim()), 300);
    return () => clearTimeout(id);
  }, [q]);
  const { data: people, isFetching } = useChatGroupPeopleQuery({ q: debounced, conversation }, { skip: !open, refetchOnMountOrArgChange: true });
  const isSel = (id: string) => selected.some((p) => p.userId === id);
  const toggle = (p: ChatMember) => onChange(isSel(p.userId) ? selected.filter((x) => x.userId !== p.userId) : [...selected, p]);
  return (
    <Box>
      {selected.length > 0 && (
        <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.5, px: 3, pb: 1 }} data-testid="group-selected">
          {selected.map((p) => (
            <Chip key={p.userId} size="small" label={p.name} onDelete={() => toggle(p)}
              avatar={<PersonAvatar name={p.name} photo={p.photo} size={24} peek={false} />} />
          ))}
        </Box>
      )}
      <Box sx={{ px: 3, pb: 1 }}>
        <TextField fullWidth size="small" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("searchPeople")}
          slotProps={{
            htmlInput: { "data-testid": "group-people-search" },
            input: { startAdornment: <InputAdornment position="start"><SearchRoundedIcon fontSize="small" /></InputAdornment>,
              endAdornment: isFetching ? <InputAdornment position="end"><CircularProgress size={16} /></InputAdornment> : undefined },
          }} />
      </Box>
      <List dense sx={{ ...thinScrollbar, maxHeight: { xs: "none", sm: "45vh" }, overflowY: "auto" }}>
        {people?.map((p) => {
          const blocked = p.blocked;
          return (
            <ListItemButton key={p.userId} onClick={() => !blocked && toggle(p)} disabled={!!blocked} data-testid="group-person"
              data-blocked={blocked || undefined}>
              <ListItemAvatar sx={{ minWidth: 48 }}><PersonAvatar name={p.name} photo={p.photo} size={36} peek={false} /></ListItemAvatar>
              <ListItemText primary={<>{p.name}<KidsBadge kids={p.kids} /></>}
                secondary={blocked ? t("groups.blockedMember") : undefined} />
              {!blocked && <Checkbox edge="end" checked={isSel(p.userId)} tabIndex={-1} disableRipple />}
            </ListItemButton>
          );
        })}
        {people && people.length === 0 && !isFetching && (
          <Typography color="text.secondary" variant="body2" sx={{ px: 3, py: 2 }}>{debounced ? t("noPeopleFound") : t("noPeople")}</Typography>
        )}
      </List>
    </Box>
  );
}
