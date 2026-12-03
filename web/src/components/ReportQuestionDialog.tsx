"use client";
// "Report question" on the result sheet: small text button + dialog (reason + comment).
// Uses an MUI Dialog on purpose: the play page ignores keys/swipes while a dialog is open,
// so typing a comment never triggers "next".
// Family tenants: choosing "wrong" for a question about a known person expands the dialog with what the answer was
// computed from and offers to add a missing relative instead (MissingPersonCheck); reporting stays possible.
import GuardedDialog from "@/components/GuardedDialog";
import { useState } from "react";
import { useTranslations } from "next-intl";
import {
  Alert, Button, DialogActions, DialogContent, DialogTitle, FormControlLabel, Radio, RadioGroup, TextField, Typography, useMediaQuery, useTheme,
} from "@mui/material";
import OutlinedFlagRoundedIcon from "@mui/icons-material/OutlinedFlagRounded";
import FlagRoundedIcon from "@mui/icons-material/FlagRounded";
import { errorCode } from "@/lib/api";
import MissingPersonCheck, { MISSING_RELATIONS } from "@/components/family/MissingPersonCheck";
import AddPersonDialog from "@/components/family/AddPersonDialog";
import { REPORT_COMMENT_MAX, REPORT_REASONS, useReportQuestionMutation, type ReportReason } from "@/lib/reportsApi";

type Done = { offline: boolean; already: boolean; added?: boolean };

/** familyPerson: subject person of a family question (family tenants only) – enables the "is someone missing?" check. */
/** involved: the persons the question is about – each gets a "correct" button in the check. */
export default function ReportQuestionButton({ instanceId, familyPerson, template, involved }: {
  instanceId: string; familyPerson?: { id: string; name: string } | null; template?: string; involved?: { id: string; name: string }[];
}) {
  const t = useTranslations("report");
  const phone = useMediaQuery(useTheme().breakpoints.down("sm"));
  const [open, setOpen] = useState(false);
  const [adding, setAdding] = useState(false);
  const [added, setAdded] = useState(false);
  const [reason, setReason] = useState<ReportReason | null>(null);
  const [comment, setComment] = useState("");
  const [done, setDone] = useState<Done | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [report, state] = useReportQuestionMutation();

  const trimmed = comment.trim();
  const needsComment = reason === "other" && !trimmed;
  const check = reason === "wrong" && !!familyPerson && !done;
  const canSend = !!reason && !needsComment && comment.length <= REPORT_COMMENT_MAX && !state.isLoading;

  const send = async () => {
    if (!reason || !canSend) return;
    setError(null);
    try {
      const r = await report({ instanceId, reason, comment: trimmed }).unwrap();
      setDone({ offline: r.offline, already: false });
    } catch (e) {
      const code = errorCode(e);
      if (code === "already_reported") setDone({ offline: false, already: true });
      else if (code === "rate_limited") setError(t("rateLimited"));
      else if (code === "comment_required") setError(t("commentRequired"));
      else if (code === "comment_too_long") setError(t("commentTooLong", { max: REPORT_COMMENT_MAX }));
      else if (code === "not_answered") setError(t("notAnswered"));
      else setError(t("error"));
    }
  };

  return (
    <>
      <Button size="small" color="inherit" disabled={!!done} onClick={() => setOpen(true)} data-testid="report-question"
        startIcon={done ? <FlagRoundedIcon sx={{ fontSize: "0.95rem !important" }} /> : <OutlinedFlagRoundedIcon sx={{ fontSize: "0.95rem !important" }} />}
        sx={{ color: "text.secondary", fontSize: "0.72rem", fontWeight: 500, textTransform: "none", minHeight: 0, py: 0.25, px: 1,
          "& .MuiButton-startIcon": { mr: 0.5 } }}>
        {done ? (done.added ? t("check.added") : t("reported")) : t("button")}
      </Button>
      <GuardedDialog open={open} onClose={() => setOpen(false)} fullWidth maxWidth={check ? "sm" : "xs"}
        fullScreen={check && phone} data-testid="report-dialog">
        <DialogTitle>{t("title")}</DialogTitle>
        {done ? (
          <DialogContent>
            <Alert severity={done.already ? "info" : "success"} data-testid="report-done">
              {done.added ? t("check.thanks") : done.already ? t("already") : t("thanks")}
              {done.offline && <><br />{t("offline")}</>}
            </Alert>
          </DialogContent>
        ) : (
          <DialogContent>
            <Typography variant="body2" color="text.secondary" sx={{ mb: 1 }}>{t("intro")}</Typography>
            <RadioGroup value={reason ?? ""} onChange={(e) => { setReason(e.target.value as ReportReason); setError(null); }}>
              {REPORT_REASONS.map((r) => (
                <FormControlLabel key={r} value={r} label={t(`reasons.${r}`)}
                  control={<Radio inputProps={{ "data-testid": `report-reason-${r}` } as React.InputHTMLAttributes<HTMLInputElement>} />} />
              ))}
            </RadioGroup>
            {check && <MissingPersonCheck personId={familyPerson.id} name={familyPerson.name} template={template} involved={involved}
              onAdd={() => { setAdded(false); setAdding(true); }} />}
            <TextField multiline minRows={3} maxRows={8} fullWidth sx={{ mt: 1.5 }} value={comment}
              label={reason === "other" ? t("comment") : t("commentOptional")} required={reason === "other"}
              onChange={(e) => setComment(e.target.value.slice(0, REPORT_COMMENT_MAX))}
              helperText={`${comment.length} / ${REPORT_COMMENT_MAX}`}
              slotProps={{ htmlInput: { maxLength: REPORT_COMMENT_MAX, "data-testid": "report-comment" }, formHelperText: { sx: { textAlign: "right" } } }} />
            {error && <Alert severity="error" sx={{ mt: 1.5 }} data-testid="report-error">{error}</Alert>}
          </DialogContent>
        )}
        <DialogActions>
          {done ? (
            <Button onClick={() => setOpen(false)} autoFocus data-testid="report-close">{t("close")}</Button>
          ) : (<>
            <Button onClick={() => setOpen(false)} color="inherit">{t("cancel")}</Button>
            <Button variant={check ? "outlined" : "contained"} onClick={send} disabled={!canSend} data-testid="report-submit">
              {check ? t("check.reportAnyway") : t("send")}</Button>
          </>)}
        </DialogActions>
      </GuardedDialog>
      {familyPerson && adding && (
        <AddPersonDialog open onCreated={() => setAdded(true)}
          preset={{ ofPersonId: familyPerson.id, ofPersonName: familyPerson.name, relations: template ? MISSING_RELATIONS[template] : undefined }}
          onClose={() => {
            setAdding(false);
            // someone was added: no report – the question was most likely right for the data it had
            if (added) setDone({ offline: false, already: false, added: true });
          }} />
      )}
    </>
  );
}
