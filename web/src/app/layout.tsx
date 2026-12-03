import type { Metadata, Viewport } from "next";
import { Inter } from "next/font/google";
import { NextIntlClientProvider } from "next-intl";
import { getLocale, getMessages } from "next-intl/server";
import { headers } from "next/headers";
import InitColorSchemeScript from "@mui/material/InitColorSchemeScript";
import Providers from "./providers";
import { skinFontVariables } from "@/lib/skinFonts";

const inter = Inter({ subsets: ["latin"], variable: "--font-inter", display: "swap" });

export const metadata: Metadata = {
  title: "TeamGuess",
  description: "Lerne deine Kolleginnen und Kollegen spielerisch kennen.",
  manifest: "/manifest.webmanifest",
  icons: { icon: `/icon.svg?v=${process.env.NEXT_PUBLIC_BUILD_ID ?? "dev"}`, apple: `/icons/apple-touch-icon.png?v=${process.env.NEXT_PUBLIC_BUILD_ID ?? "dev"}` },
  appleWebApp: { capable: true, title: "TeamGuess", statusBarStyle: "black-translucent" },
};

export const viewport: Viewport = {
  width: "device-width",
  initialScale: 1,
  viewportFit: "cover",
  themeColor: [
    { media: "(prefers-color-scheme: light)", color: "#f5f3ff" },
    { media: "(prefers-color-scheme: dark)", color: "#0f1020" },
  ],
};

export default async function RootLayout({ children }: { children: React.ReactNode }) {
  const locale = await getLocale();
  const messages = await getMessages();
  // CSP nonce from the middleware: our own inline scripts need it (Next.js scripts get it automatically)
  const nonce = (await headers()).get("x-nonce") ?? undefined;
  return (
    <html lang={locale} className={`${inter.variable} ${skinFontVariables}`} suppressHydrationWarning>
      <body>
        <InitColorSchemeScript attribute="class" defaultMode="system" nonce={nonce} />
        <NextIntlClientProvider locale={locale} messages={messages}>
          <Providers>{children}</Providers>
        </NextIntlClientProvider>
      </body>
    </html>
  );
}
