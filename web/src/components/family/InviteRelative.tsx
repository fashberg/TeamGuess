"use client";
// Family tenants: players invite relatives within 2 kinship steps (without a login yet) by email. The server mails a
// personal invitation link to that address – the link is never shown to the inviter (it would allow taking over the
// identity). Building blocks: useInvitable (GET /family/invitable), the email dialog, a button for one person and the
// "Wen kannst du einladen?" card listing everyone the caller may invite.
import { useMemo, useState } from "react";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import {
  Alert, Box, Button, Card, CardContent, DialogActions, DialogContent, DialogTitle, Stack, TextField, Typography, type ButtonProps, type SxProps, type Theme,
  IconButton,
} from "@mui/material";
import ForwardToInboxRoundedIcon from "@mui/icons-material/ForwardToInboxRounded";
import MarkEmailReadRoundedIcon from "@mui/icons-material/MarkEmailReadRounded";
import ContentCopyRoundedIcon from "@mui/icons-material/ContentCopyRounded";
import GuardedDialog from "@/components/GuardedDialog";
import PersonAvatar from "@/components/PersonAvatar";
import { errorCode, useMeQuery } from "@/lib/api";
import { hasAdminAccess } from "@/lib/types";
import { useFamilyInvitableQuery, useInviteFamilyPersonMutation, type FamilyInvitable } from "@/lib/familyApi";
import { useIsFamily } from "@/lib/useEdition";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { kinLabel, useFamilyError } from "./common";

export const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

/** Persons the logged-in player may invite (empty for guests, company tenants, players without an own person and
 *  older backends without the endpoint). */
export function useInvitable(opts?: { skip?: boolean }) {
  const family = useIsFamily();
  const locale = useLocale();
  const { data: me } = useMeQuery();
  const skip = !!opts?.skip || !family || !me || !!me.user.guest || !!me.tenant.demo || !me.family?.personId; // demo: nobody is invited
  const { data, isLoading } = useFamilyInvitableQuery(locale, { skip });
  return useMemo(() => {
    const persons = (!skip && data?.persons) || [];
    return { persons, isLoading: !skip && isLoading, byId: (id?: string | null) => (id ? persons.find((p) => p.personId === id) : undefined) };
  }, [data, isLoading, skip]);
}

/** "eingeladen am 3. Nov." (pending invitation) – empty without one. */
function useInvitedLine() {
  const t = useTranslations("family.inviteRelative");
  const locale = useLocale();
  return (iso?: string | null) => (iso ? t("invitedAt", { date: new Date(iso).toLocaleDateString(locale, { day: "numeric", month: "short", year: "numeric" }) }) : "");
}

/** Email dialog for one relative; resending replaces a pending invitation. */
export function InviteRelativeDialog({ person, open, onClose }: {
  person: Pick<FamilyInvitable, "personId" | "name" | "invitedAt">; open: boolean; onClose: () => void;
}) {
  const t = useTranslations("family.inviteRelative");
  const tc = useTranslations("common");
  const locale = useLocale();
  const dispatch = useAppDispatch();
  const familyError = useFamilyError();
  const invitedLine = useInvitedLine();
  const [invite, { isLoading }] = useInviteFamilyPersonMutation();
  const [email, setEmail] = useState("");
  const [error, setError] = useState("");
  const valid = EMAIL_RE.test(email.trim());

  const [emailError, setEmailError] = useState(false);
  // staff: copy the personal link instead of mailing it (when the mail doesn't arrive)
  const { data: me } = useMeQuery();
  const staff = !!me && hasAdminAccess(me.user.role);
  const [link, setLink] = useState("");
  const submit = async (copyLink = false) => {
    if (!valid || isLoading) return;
    setError("");
    setEmailError(false);
    try {
      const r = await invite({ id: person.personId, email: email.trim(), lang: locale, ...(copyLink && { copyLink: true }) }).unwrap();
      if (copyLink && r.link) {
        setLink(r.link);
        void navigator.clipboard?.writeText(r.link).catch(() => undefined);
        return;
      }
      dispatch(pushToast({ message: t("sent", { name: person.name }), severity: "success" }));
      setEmail("");
      onClose();
    } catch (e) {
      const c = errorCode(e);
      setError(c && t.has(`errors.${c}`) ? t(`errors.${c}`, { name: person.name }) : familyError(e));
      setEmailError(c === "invalid_email" || c === "email_in_use");
    }
  };

  return (
    <GuardedDialog open={open} onClose={onClose} fullWidth maxWidth="xs" data-testid="invite-relative-dialog">
      <DialogTitle>{t("title", { name: person.name })}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ pt: 0.5 }} component="form" noValidate onSubmit={(e: React.FormEvent) => { e.preventDefault(); void submit(); }}>
          <Typography>{t("text", { name: person.name })}</Typography>
          {person.invitedAt && <Alert severity="info" data-testid="invite-relative-pending">{`${invitedLine(person.invitedAt)} – ${t("resendHint")}`}</Alert>}
          <TextField type="email" label={t("email")} value={email} autoFocus fullWidth autoComplete="off"
            onChange={(e) => { setEmail(e.target.value); setError(""); }}
            error={emailError} /* only address problems mark the field */
            helperText={t("emailHint")} slotProps={{ htmlInput: { "data-testid": "invite-relative-email", inputMode: "email" } }} />
          {error && <Alert severity="error" data-testid="invite-relative-error">{error}</Alert>}
          {link && (
            <Alert severity="success" data-testid="invite-relative-link"
              action={<IconButton size="small" aria-label={t("copyLink")} onClick={() => void navigator.clipboard?.writeText(link).catch(() => undefined)}><ContentCopyRoundedIcon fontSize="small" /></IconButton>}>
              {t("linkCopied", { name: person.name })}
              <Typography sx={{ fontFamily: "monospace", fontSize: 12, wordBreak: "break-all", mt: 0.5 }}>{link}</Typography>
            </Alert>
          )}
          {!link && <Typography variant="caption" color="text.secondary">{t("privacyHint", { name: person.name })}</Typography>}
          <button type="submit" hidden />
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>{link ? tc("close") : tc("cancel")}</Button>
        {staff && !link && <Button startIcon={<ContentCopyRoundedIcon />} disabled={!valid || isLoading} onClick={() => void submit(true)}
          data-testid="invite-relative-copy">{t("copyLink")}</Button>}
        {!link && <Button variant="contained" startIcon={<ForwardToInboxRoundedIcon />} disabled={!valid || isLoading} onClick={() => void submit()}
          data-testid="invite-relative-send">{person.invitedAt ? t("resend") : t("send")}</Button>}
      </DialogActions>
    </GuardedDialog>
  );
}

/** "Einladen" for one person – renders nothing unless the caller may invite them. */
export function InviteRelativeButton({ personId, variant = "outlined", size, sx, showPending = true, staffFallback }: {
  personId?: string | null; variant?: ButtonProps["variant"]; size?: ButtonProps["size"]; sx?: SxProps<Theme>; showPending?: boolean;
  /** staff may invite anyone: used when the person isn't in the caller's invitable list (the server checks the rest) */
  staffFallback?: { personId: string; name: string } | null;
}) {
  const t = useTranslations("family.inviteRelative");
  const invitedLine = useInvitedLine();
  const { data: me } = useMeQuery();
  const staff = !!me && hasAdminAccess(me.user.role);
  const { byId } = useInvitable({ skip: !personId });
  const person = byId(personId) ?? (staff && staffFallback && !me?.tenant.demo ? { ...staffFallback, photo: null, relation: "", invitedAt: null } : undefined);
  const [open, setOpen] = useState(false);
  if (!person) return null;
  return (
    <Stack spacing={0.5} sx={{ alignItems: "flex-start", ...((sx ?? {}) as object) }}>
      <Button variant={variant} size={size} startIcon={person.invitedAt ? <MarkEmailReadRoundedIcon /> : <ForwardToInboxRoundedIcon />}
        onClick={() => setOpen(true)} data-testid="invite-relative">{person.invitedAt ? t("resend") : t("button")}</Button>
      {showPending && person.invitedAt && <Typography variant="caption" color="text.secondary" data-testid="invite-relative-invited">{invitedLine(person.invitedAt)}</Typography>}
      {open && <InviteRelativeDialog person={person} open onClose={() => setOpen(false)} />}
    </Stack>
  );
}

/** "Wen kannst du einladen?": everyone within reach without a login, each with the email dialog. Hidden when empty. */
export function InvitableRelativesCard({ limit = 5 }: { limit?: number }) {
  const t = useTranslations("family.inviteRelative");
  const locale = useLocale();
  const invitedLine = useInvitedLine();
  const { persons } = useInvitable();
  const [open, setOpen] = useState<FamilyInvitable | null>(null);
  const [all, setAll] = useState(false);
  if (!persons.length) return null;
  // not yet invited first, so the card leads with what is still open
  const sorted = [...persons].sort((a, b) => Number(!!a.invitedAt) - Number(!!b.invitedAt) || a.name.localeCompare(b.name));
  const shown = all ? sorted : sorted.slice(0, limit);
  return (
    <Card data-testid="invitable-relatives">
      <CardContent>
        <Typography variant="h6">{t("listTitle")}</Typography>
        <Typography variant="body2" color="text.secondary" sx={{ mb: 1.5 }}>{t("listText")}</Typography>
        <Stack spacing={1.25}>
          {shown.map((p) => (
            <Stack key={p.personId} direction="row" spacing={1.25} sx={{ alignItems: "center" }} data-testid="invitable-row">
              <PersonAvatar name={p.name} photo={p.photo} size={36} />
              <Box sx={{ flex: 1, minWidth: 0 }}>
                <Box component={Link} href={`/family/${p.personId}`} sx={{ fontWeight: 700, color: "inherit", textDecoration: "none" }}>{p.name}</Box>
                <Typography variant="caption" color="text.secondary" component="div" noWrap>
                  {[kinLabel(p.relation, locale), invitedLine(p.invitedAt)].filter(Boolean).join(" · ")}
                </Typography>
              </Box>
              <Button size="small" variant={p.invitedAt ? "text" : "outlined"} onClick={() => setOpen(p)} data-testid="invitable-invite"
                startIcon={<ForwardToInboxRoundedIcon />}>{p.invitedAt ? t("resendShort") : t("button")}</Button>
            </Stack>
          ))}
        </Stack>
        {sorted.length > limit && !all && (
          <Button size="small" sx={{ mt: 1, px: 0 }} onClick={() => setAll(true)} data-testid="invitable-all">{t("showAll", { count: sorted.length })}</Button>
        )}
      </CardContent>
      {open && <InviteRelativeDialog person={open} open onClose={() => setOpen(null)} />}
    </Card>
  );
}
