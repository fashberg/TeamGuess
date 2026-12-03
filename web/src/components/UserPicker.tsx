"use client";
import { useEffect, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Autocomplete, Box, Stack, TextField, Typography } from "@mui/material";
import { isRateLimited, useDirectoryPersonsQuery, useDirectoryUsersQuery } from "@/lib/api";
import type { DirectoryPerson, DirectoryUser } from "@/lib/types";
import PersonAvatar from "@/components/PersonAvatar";


/** Family person as picker row: kinship to me · birth year (†) in the secondary line. */
function personRow(p: DirectoryPerson, locale: string): DirectoryUser {
  const rel = locale === "en" ? p.relationEn || p.relation : p.relation || p.relationEn;
  const born = p.birthYear ? `${p.birthYear}${p.deceased ? " †" : ""}` : p.deceased ? "†" : "";
  return { id: p.id, name: p.name, photo: p.photo, department: [rel, born].filter(Boolean).join(" · ") || null };
}

/** Wrong-answer picker: logins via /directory/users (company) or family persons incl. persons without login via
 *  /directory/persons (family tenants – stored as kind "person"). */
export default function UserPicker({ value, onChange, exclude, label, family, testId, hideOptedOut }: { value?: DirectoryUser | null; onChange: (u: DirectoryUser | null) => void; exclude: string[]; label: string; family: boolean; testId?: string; hideOptedOut?: boolean }) {
  const tc = useTranslations("common");
  const locale = useLocale();
  const [input, setInput] = useState("");
  const [q, setQ] = useState("");
  // wait briefly until input settles (directory search is limited per hour), search from 2 characters
  useEffect(() => { const id = setTimeout(() => setQ(input.trim()), 250); return () => clearTimeout(id); }, [input]);
  const tooShort = q.length < 2;
  const users = useDirectoryUsersQuery(q, { skip: tooShort || family });
  const persons = useDirectoryPersonsQuery(q, { skip: tooShort || !family });
  const { isFetching, error } = family ? persons : users;
  const rows = family
    ? (persons.data?.persons ?? []).filter((p) => !hideOptedOut || !p.optedOut).map((p) => personRow(p, locale))
    : (users.data?.users ?? []);
  const options = tooShort ? [] : rows.filter((u) => !exclude.includes(u.id) || u.id === value?.id);
  return (
    <Autocomplete size="small" fullWidth value={value ?? null} options={options} loading={isFetching}
      noOptionsText={tooShort ? tc("minChars") : isRateLimited(error) ? tc("lookupLimited") : undefined}
      onChange={(_, v) => onChange(v)} onInputChange={(_, v) => setInput(v)} filterOptions={(x) => x}
      getOptionLabel={(u) => u.name} isOptionEqualToValue={(a, b) => a.id === b.id}
      renderOption={(props, u) => (
        <li {...props} key={u.id}>
          <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
            <PersonAvatar name={u.name} photo={u.photo} size={28} />
            <Box><Typography variant="body2">{u.name}</Typography><Typography variant="caption" color="text.secondary">{u.department}</Typography></Box>
          </Stack>
        </li>
      )}
      renderInput={(p) => <TextField {...p} label={label}
        slotProps={{ input: { ...p.InputProps, startAdornment: value ? <PersonAvatar name={value.name} photo={value.photo} size={24} sx={{ ml: 0.5 }} /> : p.InputProps.startAdornment },
          htmlInput: { ...p.inputProps, "data-testid": testId } }} />} />
  );
}
