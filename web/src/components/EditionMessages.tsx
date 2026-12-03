"use client";
// Family edition wording: messages/<locale>.json has a "familyOverrides" tree with the same structure as the
// normal messages; in family tenants it is deep-merged over them, so components keep using the usual keys
// ("Kolleg:innen" → "Familienmitglieder" etc.) without passing the edition around.
import { useMemo } from "react";
import { NextIntlClientProvider, useLocale, useMessages, useNow, useTimeZone } from "next-intl";

type Tree = { [key: string]: unknown };

function deepMerge(base: Tree, over: Tree): Tree {
  const out: Tree = { ...base };
  for (const [k, v] of Object.entries(over)) {
    const b = out[k];
    out[k] = v && typeof v === "object" && !Array.isArray(v) && b && typeof b === "object" ? deepMerge(b as Tree, v as Tree) : v;
  }
  return out;
}

export default function EditionMessages({ family, children }: { family: boolean; children: React.ReactNode }) {
  const messages = useMessages() as Tree;
  const locale = useLocale();
  const timeZone = useTimeZone();
  const now = useNow();
  const merged = useMemo(() => {
    const over = messages.familyOverrides as Tree | undefined;
    return family && over ? deepMerge(messages, over) : null;
  }, [family, messages]);
  if (!merged) return <>{children}</>;
  return <NextIntlClientProvider locale={locale} messages={merged as never} timeZone={timeZone} now={now}>{children}</NextIntlClientProvider>;
}
