"use client";
import { useEffect } from "react";
import { useRouter } from "next/navigation";
import { useMeQuery } from "@/lib/api";

/** Login pages: someone who is already signed in (in `slug`, if given) goes straight to the start page.
 *  Returns true while redirecting or still checking the session (don't auto-start an SSO login meanwhile). */
export function useRedirectSignedIn(enabled = true, slug?: string) {
  const router = useRouter();
  const { data: me, isLoading } = useMeQuery(undefined, { skip: !enabled });
  const signedIn = !!me && (!slug || me.tenant.slug === slug);
  useEffect(() => { if (enabled && signedIn) router.replace("/"); }, [enabled, signedIn, router]);
  return enabled && (signedIn || isLoading);
}
