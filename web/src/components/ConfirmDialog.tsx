"use client";
// Simple yes/no confirmation (e.g. before deleting); onConfirm may be async – the dialog closes afterwards.
import { useState } from "react";
import { useTranslations } from "next-intl";
import { Button, Dialog, DialogActions, DialogContent, DialogTitle, Typography } from "@mui/material";

export default function ConfirmDialog({ open, title, text, confirmLabel, onConfirm, onClose, danger = true }: {
  open: boolean; title: string; text?: React.ReactNode; confirmLabel: string;
  onConfirm: () => Promise<unknown> | void; onClose: () => void; danger?: boolean;
}) {
  const tc = useTranslations("common");
  const [busy, setBusy] = useState(false);
  return (
    <Dialog open={open} onClose={() => !busy && onClose()} maxWidth="xs" fullWidth data-testid="confirm-dialog">
      <DialogTitle>{title}</DialogTitle>
      {text && <DialogContent><Typography component="div">{text}</Typography></DialogContent>}
      <DialogActions>
        <Button onClick={onClose} disabled={busy} autoFocus>{tc("cancel")}</Button>
        <Button color={danger ? "error" : "primary"} variant="contained" disabled={busy} data-testid="confirm-ok"
          onClick={async () => { setBusy(true); try { await onConfirm(); onClose(); } finally { setBusy(false); } }}>
          {confirmLabel}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
