"use client";
// Dialog that asks before it is closed by a click outside or Escape once something was entered in it
// (any input/change inside the dialog marks it as dirty). Explicit buttons (Cancel/Save) call onClose directly.
import { useEffect, useState } from "react";
import { useTranslations } from "next-intl";
import { Button, Dialog, DialogActions, DialogContent, DialogTitle, Typography, type DialogProps } from "@mui/material";

/** cleanKey: change it after a successful save (e.g. a counter) – the dialog counts as untouched again.
 *  dirty: marks the dialog as changed for edits that fire no input events (e.g. dragging a photo crop). */
export default function GuardedDialog({ onClose, children, open, cleanKey, dirty: forcedDirty, ...props }: DialogProps & { cleanKey?: unknown; dirty?: boolean }) {
  const t = useTranslations("common");
  const [dirty, setDirty] = useState(false);
  const [ask, setAsk] = useState(false);
  useEffect(() => { if (!open) { setDirty(false); setAsk(false); } }, [open]);
  useEffect(() => { setDirty(false); }, [cleanKey]);

  const handleClose: DialogProps["onClose"] = (event, reason) => {
    if ((dirty || forcedDirty) && (reason === "backdropClick" || reason === "escapeKeyDown")) {
      setAsk(true);
      return;
    }
    onClose?.(event, reason);
  };
  const markDirty = () => { if (!dirty) setDirty(true); };

  return (
    <>
      <Dialog {...props} open={open} onClose={handleClose} onInputCapture={markDirty} onChangeCapture={markDirty}>
        {children}
      </Dialog>
      <Dialog open={ask} onClose={() => setAsk(false)} maxWidth="xs" data-testid="discard-dialog">
        <DialogTitle>{t("discardTitle")}</DialogTitle>
        <DialogContent><Typography>{t("discardText")}</Typography></DialogContent>
        <DialogActions>
          <Button onClick={() => setAsk(false)} autoFocus data-testid="discard-keep">{t("discardKeep")}</Button>
          <Button color="error" variant="contained" data-testid="discard-confirm"
            onClick={() => { setAsk(false); setDirty(false); onClose?.({}, "backdropClick"); }}>
            {t("discardConfirm")}
          </Button>
        </DialogActions>
      </Dialog>
    </>
  );
}
