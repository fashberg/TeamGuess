"use client";
// Live password strength (weak / medium / strong) for every "set password" form. The server classifies the
// password for real (the class decides whether sign-in asks for an extra email code); the client estimate only
// bridges the debounce and backends without the check endpoint.
import { useEffect, useRef, useState } from "react";
import { useTranslations } from "next-intl";
import { Box, Stack, Typography } from "@mui/material";
import { type PasswordStrength, usePasswordCheckMutation } from "@/lib/authApi";

const COMMON = [
  "passwort", "password", "qwertz", "qwerty", "asdf", "hallo", "hello", "sommer", "summer", "winter", "teamguess", "welcome",
  "willkommen", "iloveyou", "admin", "letmein", "geheim", "secret", "familie", "family", "monkey", "dragon", "football", "fussball",
];

/** Rough zxcvbn-like estimate with the same mapping as the backend (weak = score ≤ 1 or < 10 chars, strong = 4 and ≥ 12). */
export function estimateStrength(pw: string, context: string[] = []): PasswordStrength {
  const len = [...pw].length;
  if (len < 10) return "weak";
  let rest = pw.toLowerCase();
  let tokens = 0; // dictionary/context words count like a single guess-able token each
  const words = [...COMMON, ...context.map((c) => c.toLowerCase().trim()).filter((c) => c.length >= 3)];
  for (const w of words) {
    while (rest.includes(w)) { rest = rest.replace(w, " "); tokens++; }
  }
  rest = rest.replace(/(.)\1+/g, "$1"); // "aaaa" → "a"
  // ascending/descending runs ("abcd", "4321") → one character each
  let out = "";
  for (let i = 0; i < rest.length; i++) {
    const d1 = i > 0 ? rest.charCodeAt(i) - rest.charCodeAt(i - 1) : 0;
    if (i > 1 && Math.abs(d1) === 1 && rest.charCodeAt(i - 1) - rest.charCodeAt(i - 2) === d1) continue;
    out += rest[i];
  }
  const pool = (/[a-z]/.test(pw) ? 26 : 0) + (/[A-Z]/.test(pw) ? 26 : 0) + (/\d/.test(pw) ? 10 : 0) + (/[^A-Za-z0-9]/.test(pw) ? 33 : 0);
  const bits = Math.log2(Math.max(pool, 10)) * out.replace(/\s/g, "").length + tokens * 10;
  const score = bits < 28 ? 0 : bits < 36 ? 1 : bits < 60 ? 2 : bits < 80 ? 3 : 4;
  if (score <= 1) return "weak";
  return score === 4 && len >= 12 ? "strong" : "medium";
}

let serverCheck = true; // switched off after a 404/405 (backend without the check endpoint)

/**
 * Strength of `password`: the client estimate right away, the server's class after a short pause.
 * invite/setup: token for the public check before a session exists (otherwise the signed-in endpoint).
 */
export function usePasswordStrength(password: string, { invite, setup, context, min = 10 }: { invite?: string; setup?: string; context?: string[]; min?: number } = {}) {
  const [check] = usePasswordCheckMutation();
  const [server, setServer] = useState<{ pw: string; strength: PasswordStrength } | null>(null);
  const ctxKey = (context ?? []).join("\u0000");
  const seq = useRef(0);
  useEffect(() => {
    if (!serverCheck || [...password].length < min) return;
    const n = ++seq.current;
    const id = setTimeout(() => {
      check({ password, invite, setup }).unwrap()
        .then((r) => { if (n === seq.current && r?.strength) setServer({ pw: password, strength: r.strength }); })
        .catch((e: { status?: number | string }) => { if (e?.status === 404 || e?.status === 405) serverCheck = false; });
    }, 450);
    return () => clearTimeout(id);
  }, [password, invite, setup, min, check]);
  if (!password) return null;
  if (server && server.pw === password) return server.strength;
  return estimateStrength(password, ctxKey ? ctxKey.split("\u0000") : []);
}

const COLOR: Record<PasswordStrength, string> = { weak: "error.main", medium: "warning.main", strong: "success.main" };
const FILLED: Record<PasswordStrength, number> = { weak: 1, medium: 2, strong: 3 };

/** Three-part meter + one sentence what the class means for signing in. */
export function PasswordMeter({ strength, tooShort, testId = "password-strength" }: { strength: PasswordStrength | null; tooShort?: boolean; testId?: string }) {
  const t = useTranslations("loginLevels.strength");
  if (!strength) return null;
  return (
    <Stack spacing={0.5} data-testid={testId} data-strength={strength} aria-live="polite">
      <Stack direction="row" spacing={0.5}>
        {[1, 2, 3].map((i) => (
          <Box key={i} sx={{ flex: 1, height: 6, borderRadius: 1, bgcolor: i <= FILLED[strength] ? COLOR[strength] : "action.hover", transition: "background-color .2s" }} />
        ))}
      </Stack>
      <Typography variant="caption" color="text.secondary">
        <Box component="span" sx={{ fontWeight: 700, color: COLOR[strength] }}>{t(strength)}</Box>
        {" – "}{tooShort ? t("tooShort") : t(`${strength}Hint`)}
      </Typography>
    </Stack>
  );
}
