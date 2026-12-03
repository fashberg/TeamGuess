"use client";
// Global person search on the "/" key (every page except the trees, which open their own search): company → the
// person's business card (/people/{id}), family → the person in the family tree (/family/tree?select={id}).
import { useEffect, useMemo, useState } from "react";
import { usePathname, useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { Autocomplete, Box, Dialog, TextField, Typography } from "@mui/material";
import PersonAvatar from "@/components/PersonAvatar";
import { useOrgChartQuery } from "@/lib/orgChartApi";
import { useFamilyPersonsQuery } from "@/lib/familyApi";

interface Hit { id: string; name: string; photo: string | null; code?: string; sub?: string | null }

const typing = (t: EventTarget | null) => {
  const el = t as HTMLElement | null;
  return !!el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName));
};

export default function PersonSearchDialog({ family }: { family: boolean }) {
  const t = useTranslations("common");
  const router = useRouter();
  const pathname = usePathname();
  const [open, setOpen] = useState(false);
  // the trees and the game handle "/" themselves (or not at all)
  const own = pathname.startsWith("/family/tree") || pathname.startsWith("/people/chart") || pathname.startsWith("/play");
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "/" || own || e.ctrlKey || e.metaKey || e.altKey || typing(e.target)) return;
      e.preventDefault();
      setOpen(true);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [own]);
  // data only once the dialog was opened (cached afterwards)
  const { data: chart } = useOrgChartQuery(undefined, { skip: !open || family });
  const { data: fam } = useFamilyPersonsQuery(undefined, { skip: !open || !family });
  const hits = useMemo<Hit[]>(() => family
    ? (fam?.persons ?? []).filter((p) => p.kind === "person").map((p) => ({ id: p.id, name: p.displayName, photo: p.photo }))
    : (chart?.people ?? []).map((p) => ({ id: p.id, name: p.name, photo: p.photo, code: p.code, sub: p.title ?? p.department })), [family, fam, chart]);
  const go = (h: Hit) => {
    setOpen(false);
    router.push(family ? `/family/tree?select=${h.id}` : `/people/${h.id}`);
  };
  return (
    <Dialog open={open} onClose={() => setOpen(false)} fullWidth maxWidth="xs" data-testid="person-search-dialog"
      slotProps={{ paper: { sx: { alignSelf: "flex-start", mt: "12vh" } } }}>
      <Autocomplete size="small" openOnFocus autoHighlight options={hits} loading={!hits.length}
        getOptionLabel={(o) => (o.code ? `${o.name} (${o.code})` : o.name)}
        onChange={(_, v) => { if (v) go(v); }}
        renderOption={({ key, ...props }, o) => (
          <Box component="li" key={key} {...props} sx={{ display: "flex", gap: 1, alignItems: "center" }}>
            <PersonAvatar name={o.name} photo={o.photo} code={o.code} size={28} peek={false} />
            <Box sx={{ minWidth: 0 }}>
              <Typography variant="body2" noWrap>{o.name}</Typography>
              {o.sub && <Typography variant="caption" color="text.secondary" noWrap component="div">{o.sub}</Typography>}
            </Box>
          </Box>
        )}
        renderInput={(p) => <TextField {...p} autoFocus placeholder={t("personSearch")}
          slotProps={{ htmlInput: { ...p.inputProps, "data-testid": "person-search" } }} />}
        sx={{ p: 1.5 }} />
    </Dialog>
  );
}
