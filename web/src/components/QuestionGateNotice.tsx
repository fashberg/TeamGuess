"use client";
// Level gate: from level 5/7/10/15 you need 1/2/3/5 own questions – until then the game is locked.
import Link from "next/link";
import { useTranslations } from "next-intl";
import { Button, Card, CardContent, Stack, Typography } from "@mui/material";
import EditNoteRoundedIcon from "@mui/icons-material/EditNoteRounded";
import type { QuestionGate } from "@/lib/types";

export default function QuestionGateNotice({ gate }: { gate: QuestionGate; credits?: number }) {
  const t = useTranslations("gate");
  const missing = Math.max(0, gate.needed - gate.have);
  return (
    <Stack spacing={2} data-testid="question-gate">
      <Card sx={{ borderColor: "warning.main", borderWidth: 2 }}>
        <CardContent>
          <Typography variant="h3" sx={{ mb: 1 }}>✍️</Typography>
          <Typography variant="h5">{t("title")}</Typography>
          <Typography sx={{ mt: 1 }}>{t("text", { level: gate.level, needed: gate.needed, have: gate.have, missing })}</Typography>
          <Typography variant="body2" color="text.secondary" sx={{ mt: 1 }}>{t("queuedCounts")}</Typography>
          {/* required questions can always be created – no credit needed (no deadlock); suggestions don't count here */}
          <Button component={Link} href="/create" variant="contained" size="large" startIcon={<EditNoteRoundedIcon />} sx={{ mt: 2 }} fullWidth
            data-testid="gate-create">
            {t("create")}
          </Button>
        </CardContent>
      </Card>
    </Stack>
  );
}
