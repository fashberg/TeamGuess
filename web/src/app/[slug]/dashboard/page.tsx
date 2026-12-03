// Lobby screen: /<slug>/dashboard/?authcode=<code> (link created by tenant admins, see components/admin/LobbyLinkDialog).
// Outside the (app) group: no AppShell, no navigation, no session needed. Defaults: English and dark (hardcoded,
// independent of the browser language, the tg_locale cookie and the colour scheme preference); the URL parameters
// lang=de|en and theme=dark|light (same name as the app's theme setting) override them, invalid values are ignored.
// Only the messages the page uses are sent to the client.
import { NextIntlClientProvider } from "next-intl";
import { getTimeZone } from "next-intl/server";
import de from "../../../../messages/de.json";
import en from "../../../../messages/en.json";
import LobbyScreen from "@/components/lobby/LobbyScreen";

const pick = (m: typeof en) => ({ lobby: m.lobby, familyOverrides: { lobby: m.familyOverrides.lobby } });

export default async function LobbyPage({ params, searchParams }: {
  params: Promise<{ slug: string }>; searchParams: Promise<Record<string, string | string[] | undefined>>;
}) {
  const [{ slug }, sp] = await Promise.all([params, searchParams]);
  const lang = sp.lang === "de" ? "de" : "en";
  const theme = sp.theme === "light" ? "light" : "dark";
  return (
    <NextIntlClientProvider locale={lang} messages={pick(lang === "de" ? (de as typeof en) : en)} timeZone={await getTimeZone()}>
      <LobbyScreen slug={slug} theme={theme} />
    </NextIntlClientProvider>
  );
}
