"use client";
import { useEffect, useState } from "react";
import { Autocomplete, Box, Stack, TextField, Typography } from "@mui/material";
import { useTranslations } from "next-intl";
import { isRateLimited, useAdminUsersQuery, useDirectoryUsersQuery } from "@/lib/api";
import PersonAvatar from "@/components/PersonAvatar";

export interface PickedUser { id: string; name: string; photo?: string | null; detail?: string | null }

/** Person search via /admin/users – unlike /directory/users it also works for super admins in the selected tenant. */
export default function AdminUserPicker({ tenant, value, onChange, label, exclude = [], size = "small", error, helperText, testId }: {
  tenant?: string; value: PickedUser | null; onChange: (u: PickedUser | null) => void; label: string; exclude?: string[];
  size?: "small" | "medium"; error?: boolean; helperText?: React.ReactNode; testId?: string;
}) {
  const [input, setInput] = useState("");
  const [q, setQ] = useState("");
  useEffect(() => {
    const id = setTimeout(() => setQ(input), 250);
    return () => clearTimeout(id);
  }, [input]);
  const { data, isFetching } = useAdminUsersQuery({ tenant, q, offset: 0 }, { skip: q.length < 2 });
  const options: PickedUser[] = (data?.users ?? [])
    .filter((u) => u.accountEnabled && (!exclude.includes(u.id) || u.id === value?.id))
    .map((u) => ({ id: u.id, name: u.displayName, photo: u.photo, detail: [u.jobTitle, u.departments?.length ? u.departments.join(", ") : u.departmentName].filter(Boolean).join(" · ") || u.email }));
  return (
    <Autocomplete size={size} fullWidth value={value} options={options} loading={isFetching}
      onChange={(_, v) => onChange(v)} onInputChange={(_, v) => setInput(v)} filterOptions={(x) => x}
      getOptionLabel={(u) => u.name} isOptionEqualToValue={(a, b) => a.id === b.id}
      renderOption={(props, u) => (
        <li {...props} key={u.id}>
          <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
            <PersonAvatar name={u.name} photo={u.photo ?? null} size={28} />
            <Box><Typography variant="body2">{u.name}</Typography><Typography variant="caption" color="text.secondary">{u.detail}</Typography></Box>
          </Stack>
        </li>
      )}
      renderInput={(p) => <TextField {...p} label={label} error={error} helperText={helperText}
        slotProps={{ htmlInput: { ...p.inputProps, "data-testid": testId } }} />} />
  );
}

/** Person search via /directory/users (own tenant, excluding oneself) – for players. */
export function DirectoryPicker({ value, onChange, label, exclude = [], size = "medium", testId = "profile-manager" }: {
  value: PickedUser | null; onChange: (u: PickedUser | null) => void; label: string; exclude?: string[]; size?: "small" | "medium"; testId?: string;
}) {
  const [input, setInput] = useState("");
  const [q, setQ] = useState("");
  useEffect(() => { const id = setTimeout(() => setQ(input), 250); return () => clearTimeout(id); }, [input]);
  const tc = useTranslations("common");
  const tooShort = q.trim().length < 2; // server only searches from 2 characters
  const { data, isFetching, error } = useDirectoryUsersQuery(q, { skip: tooShort });
  const options: PickedUser[] = (data?.users ?? []).filter((u) => !exclude.includes(u.id) || u.id === value?.id).map((u) => ({ id: u.id, name: u.name, photo: u.photo, detail: u.department }));
  return (
    <Autocomplete size={size} fullWidth value={value} options={tooShort ? [] : options} loading={isFetching} filterOptions={(x) => x}
      noOptionsText={tooShort ? tc("minChars") : isRateLimited(error) ? tc("lookupLimited") : undefined}
      onChange={(_, v) => onChange(v)} onInputChange={(_, v) => setInput(v)}
      getOptionLabel={(u) => u.name} isOptionEqualToValue={(a, b) => a.id === b.id}
      renderOption={(props, u) => (
        <li {...props} key={u.id}>
          <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
            <PersonAvatar name={u.name} photo={u.photo ?? null} size={28} />
            <Box><Typography variant="body2">{u.name}</Typography><Typography variant="caption" color="text.secondary">{u.detail}</Typography></Box>
          </Stack>
        </li>
      )}
      renderInput={(p) => <TextField {...p} label={label} slotProps={{ htmlInput: { ...p.inputProps, "data-testid": testId } }} />} />
  );
}

