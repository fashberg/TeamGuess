"use client";
// Change history of a family person (admins only: tenant_admin / super admin; moderators never see it).
// Collapsible; loads only when opened, newest first, "Mehr laden" pages via `before` = `at` of the last loaded entry.
import { useState } from "react";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Button, ButtonBase, Chip, CircularProgress, Collapse, Stack, Typography } from "@mui/material";
import ExpandMoreRoundedIcon from "@mui/icons-material/ExpandMoreRounded";
import HistoryRoundedIcon from "@mui/icons-material/HistoryRounded";
import { formatPartialDate, partialDatePrecision } from "@/lib/partialDate";
import { useMeQuery } from "@/lib/api";
import { isAdminRole } from "@/lib/types";
import { useFamilyPersonAuditQuery, type FamilyAuditEntry } from "@/lib/familyAuditApi";

const DATE = /^\d{4}-\d{2}-\d{2}$/;
const DAY_MONTH = /^--\d{2}-\d{2}$/;
const PARTIAL_FIELD = /(^|\.)(birth|death)Date$/;

function useFormat() {
  const t = useTranslations("family");
  const ta = useTranslations("family.audit");
  const locale = useLocale();
  const fieldLabel = (f: string): string => {
    // per-aspect marks, e.g. notRecorded.birthDate / complete.children
    const aspect = /^(notRecorded|complete)\.(.+)$/.exec(f);
    if (aspect) return ta(aspect[1] as "notRecorded" | "complete", { field: fieldLabel(aspect[2]) });
    const key = f.replace(/\./g, "_"); // next-intl keys must not contain dots
    if (ta.has(`fields.${key}`)) return ta(`fields.${key}`);
    if (!f.includes(".") && t.has(`fields.${f}`)) return t(`fields.${f}`);
    return f;
  };
  const value = (field: string | null, v: string | null) => {
    if (v == null || v === "") return null;
    if (v === "true") return ta("yes");
    if (v === "false") return ta("no");
    // full dates anywhere; partial birth/death dates ("--03-14" → "14. März", "1982")
    if (DATE.test(v) || DAY_MONTH.test(v) || (PARTIAL_FIELD.test(field ?? "") && partialDatePrecision(v))) return formatPartialDate(v, locale, "short");
    const f = field?.replace(/^relation\./, "") ?? "";
    if (f === "gender" && ["m", "f", "x"].includes(v)) return v === "x" ? ta("emptyValue") : t(`gender.${v}`);
    if (field === "relation.kind" && ta.has(`roles.${v}`)) return ta(`roles.${v}`); // this person's role towards the other one
    if (f === "kind" && t.has(`relKind.${v}`)) return t(`relKind.${v}`);
    if (f === "privateFields") return v.split(",").map((x) => x.trim()).filter(Boolean)
      .map((x) => (t.has(`privacy.${x}`) ? t(`privacy.${x}`) : x)).join(", ") || null;
    return v;
  };
  const action = (e: FamilyAuditEntry) => {
    if (e.action === "field_changed") return ta("actions.field_changed", { field: e.field ? fieldLabel(e.field) : "?" });
    const label = ta.has(`actions.${e.action}`) ? ta(`actions.${e.action}`) : e.action;
    // moderation entries name what was moderated (person / relation / claim)
    return e.action.startsWith("moderation_") && e.field ? `${label} (${fieldLabel(e.field)})` : label;
  };
  // note: "; "-joined machine codes (pending_moderation, impersonated_by: <name>, key=value details) or a free-text rejection reason
  const note = (e: FamilyAuditEntry) => e.action === "moderation_rejected" ? e.note : e.note?.split("; ").map((part) => {
    const imp = /^impersonated_by: (.*)$/.exec(part);
    if (imp) return ta("notes.impersonated_by", { name: imp[1] });
    return ta.has(`notes.${part}`) ? ta(`notes.${part}`) : part;
  }).join(" · ");
  const when = (at: string) => new Date(at).toLocaleString(locale, { day: "2-digit", month: "2-digit", year: "numeric", hour: "2-digit", minute: "2-digit" });
  return { fieldLabel, value, action, note, when };
}

function Entry({ e, linkPersons }: { e: FamilyAuditEntry; linkPersons: boolean }) {
  const ta = useTranslations("family.audit");
  const f = useFormat();
  const oldV = f.value(e.field, e.old);
  const newV = f.value(e.field, e.new);
  const showChange = e.old != null || e.new != null;
  const empty = <Box component="span" sx={{ fontStyle: "italic", color: "text.secondary" }}>{ta("emptyValue")}</Box>;
  return (
    <Box sx={{ py: 1.25, borderBottom: 1, borderColor: "divider", "&:last-of-type": { borderBottom: 0 } }} data-testid="family-audit-entry">
      <Stack direction="row" spacing={1} sx={{ alignItems: "baseline", flexWrap: "wrap", rowGap: 0.5 }}>
        <Typography variant="body2" sx={{ fontWeight: 600 }}>
          {f.action(e)}
          {e.otherPerson && (<>{" · "}
            {linkPersons
              ? <Box component={Link} href={`/family/${e.otherPerson.id}`} sx={{ color: "inherit" }}>{e.otherPerson.name}</Box>
              : e.otherPerson.name}
          </>)}
        </Typography>
        <Chip size="small" variant="outlined" label={ta.has(`sources.${e.source}`) ? ta(`sources.${e.source}`) : e.source} sx={{ height: 18, fontSize: 11 }} />
      </Stack>
      {showChange && (
        <Typography variant="body2" sx={{ mt: 0.25, wordBreak: "break-word" }} data-testid="family-audit-change">
          {e.field && e.action !== "field_changed" && !e.action.startsWith("moderation_") && <Box component="span" sx={{ color: "text.secondary" }}>{f.fieldLabel(e.field)}: </Box>}
          {e.old != null && <>{oldV ?? empty} → </>}
          {newV ?? empty}
        </Typography>
      )}
      {e.note && <Typography variant="body2" color="text.secondary" sx={{ mt: 0.25, wordBreak: "break-word" }}>{f.note(e)}</Typography>}
      <Typography variant="caption" color="text.secondary" component="div" sx={{ mt: 0.25 }}>
        {f.when(e.at)} · {e.actor.name || (e.source === "system" ? ta("systemActor") : ta("unknownActor"))}
        {e.actor.superAdmin && <Chip size="small" color="secondary" variant="outlined" label={ta("superAdmin")} sx={{ ml: 0.75, height: 16, fontSize: 10 }} />}
      </Typography>
    </Box>
  );
}

function Page({ id, tenant, before, last, first, linkPersons, onMore }: {
  id: string; tenant?: string; before?: string; last: boolean; first: boolean; linkPersons: boolean; onMore: (before: string) => void;
}) {
  const ta = useTranslations("family.audit");
  const { data, isLoading, isError } = useFamilyPersonAuditQuery({ tenant, id, before });
  if (isLoading) return <CircularProgress size={24} sx={{ my: 1.5 }} />;
  if (isError || !data) return <Alert severity="error" sx={{ my: 1 }}>{ta("loadError")}</Alert>;
  if (first && data.entries.length === 0) return <Typography color="text.secondary" sx={{ py: 1 }} data-testid="family-audit-empty">{ta("empty")}</Typography>;
  const lastAt = data.entries[data.entries.length - 1]?.at;
  return (<>
    {data.entries.map((e) => <Entry key={e.id} e={e} linkPersons={linkPersons} />)}
    {last && data.hasMore && lastAt && (
      <Button size="small" onClick={() => onMore(lastAt)} sx={{ mt: 1 }} data-testid="family-audit-more">{ta("more")}</Button>
    )}
  </>);
}

/** Collapsible "Änderungsverlauf" of one family person; renders nothing for non-admins. */
export default function FamilyPersonAudit({ id, tenant, defaultOpen = false }: { id: string; tenant?: string; defaultOpen?: boolean }) {
  const ta = useTranslations("family.audit");
  const { data: me } = useMeQuery();
  const [open, setOpen] = useState(defaultOpen);
  const [cursors, setCursors] = useState<(string | undefined)[]>([undefined]);
  if (!isAdminRole(me?.user.role)) return null;
  // links to /family/<id> only work in the admin's own tenant (platform admins may manage another one via ?tenant=)
  const linkPersons = !tenant;
  return (
    <Box data-testid="family-audit">
      <ButtonBase onClick={() => setOpen((o) => !o)} aria-expanded={open} data-testid="family-audit-toggle"
        sx={{ width: "100%", justifyContent: "flex-start", textAlign: "left", borderRadius: 1, py: 0.5, gap: 1 }}>
        <HistoryRoundedIcon fontSize="small" color="action" />
        <Typography variant="h6" sx={{ flex: 1, fontSize: "1.05rem" }}>{ta("title")}</Typography>
        <ExpandMoreRoundedIcon sx={{ transition: "transform .2s", transform: open ? "rotate(180deg)" : "none" }} />
      </ButtonBase>
      <Collapse in={open} unmountOnExit>
        <Typography variant="caption" color="text.secondary" component="div" sx={{ mb: 0.5 }}>{ta("hint")}</Typography>
        {cursors.map((c, i) => (
          <Page key={c ?? "first"} id={id} tenant={tenant} before={c} first={i === 0} last={i === cursors.length - 1} linkPersons={linkPersons}
            onMore={(b) => setCursors((cs) => (cs.includes(b) ? cs : [...cs, b]))} />
        ))}
      </Collapse>
    </Box>
  );
}
