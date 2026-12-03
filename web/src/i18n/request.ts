import { getRequestConfig } from "next-intl/server";
import { cookies, headers } from "next/headers";

export const locales = ["de", "en"] as const;
export type Locale = (typeof locales)[number];

// Language: explicit user setting (cookie, mirrored from the DB) → browser (Accept-Language) → German.
export default getRequestConfig(async () => {
  const cookie = (await cookies()).get("tg_locale")?.value;
  let locale: Locale = "de";
  if (cookie === "de" || cookie === "en") {
    locale = cookie;
  } else {
    const accept = (await headers()).get("accept-language") ?? "";
    const preferred = accept.split(",").map((p) => p.split(";")[0].trim().slice(0, 2).toLowerCase());
    locale = (preferred.find((l) => l === "de" || l === "en") as Locale) ?? "de";
  }
  return { locale, messages: (await import(`../../messages/${locale}.json`)).default };
});
